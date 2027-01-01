package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/go-toolchain/src/logger"
)

// advisoryJSON is an entry of the advisory list as GitHub writes it.
func advisoryJSON(id, ecosystem, name, rng string, patched, withdrawn any) map[string]any {
	return map[string]any{
		"ghsa_id":      id,
		"withdrawn_at": withdrawn,
		"vulnerabilities": []map[string]any{{
			"package":                  map[string]any{"ecosystem": ecosystem, "name": name},
			"vulnerable_version_range": rng,
			"first_patched_version":    patched,
		}},
	}
}

// advisoryServer serves the advisory list from handler, and points the real lookup at it.
func advisoryServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	oldBase, oldClient, oldLookup := githubAPIBase, httpClient, advisoryLookupFunc
	setGithubAPIBase(srv.URL)
	httpClient = srv.Client()
	advisoryLookupFunc = lookupAdvisories
	t.Cleanup(func() {
		setGithubAPIBase(oldBase)
		httpClient = oldClient
		advisoryLookupFunc = oldLookup
	})
	return srv
}

func writeAdvisories(t *testing.T, w http.ResponseWriter, entries ...map[string]any) {
	t.Helper()
	if entries == nil {
		entries = []map[string]any{}
	}
	require.NoError(t, json.NewEncoder(w).Encode(entries))
}

func TestLookupAdvisoriesReadsEveryPageOfTheList(t *testing.T) {
	t.Serial()
	t.Setenv("GITHUB_TOKEN", "test-token")
	var requests []*http.Request
	var srv *httptest.Server
	srv = advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r)
		if r.URL.Query().Get("after") == "" {
			w.Header().Set("Link", `<`+srv.URL+`/advisories?after=cursor>; rel="next"`)
			writeAdvisories(t, w,
				advisoryJSON("GHSA-aaaa", "go", "example.com/a", "< 1.2.0", "1.2.0", nil),
				advisoryJSON("GHSA-gone", "go", "example.com/a", "< 9.0.0", "9.0.0", "2026-01-02T03:04:05Z"),
				advisoryJSON("GHSA-npmx", "npm", "example.com/a", "< 9.0.0", "9.0.0", nil),
			)
			return
		}
		writeAdvisories(t, w, advisoryJSON("GHSA-bbbb", "go", "example.com/b", "<= 1.8.0", nil, nil))
	})

	found, err := lookupAdvisories([]string{"example.com/a", "example.com/b"})

	require.NoError(t, err)
	assert.Equal(t, []advisory{
		{ID: "GHSA-aaaa", Module: "example.com/a", Range: "< 1.2.0", Patched: "1.2.0"},
		{ID: "GHSA-bbbb", Module: "example.com/b", Range: "<= 1.8.0"},
	}, found, "a withdrawn advisory and another ecosystem's contribute nothing")
	require.Len(t, requests, 2)
	first := requests[0]
	assert.Equal(t, "/advisories", first.URL.Path)
	assert.Equal(t, "go", first.URL.Query().Get("ecosystem"))
	assert.Equal(t, "example.com/a,example.com/b", first.URL.Query().Get("affects"))
	assert.Equal(t, "100", first.URL.Query().Get("per_page"))
	assert.Equal(t, "Bearer test-token", first.Header.Get("Authorization"))
	assert.Equal(t, "cursor", requests[1].URL.Query().Get("after"))
}

func TestLookupAdvisoriesAsksAboutAModuleListInOneRequest(t *testing.T) {
	t.Serial()
	var asked []string
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("affects"))
		writeAdvisories(t, w)
	})
	var affects []string
	for i := 0; i < 120; i++ {
		affects = append(affects, fmt.Sprintf("example.com/module-%03d@1.%d.0", i, i))
	}

	_, err := lookupAdvisories(affects)

	require.NoError(t, err)
	assert.Equal(t, []string{strings.Join(affects, ",")}, asked, "a module list that fits one URL is one request")
}

func TestLookupAdvisoriesSplitsAListThatOverflowsARequest(t *testing.T) {
	t.Serial()
	var asked [][]string
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, strings.Split(r.URL.Query().Get("affects"), ","))
		writeAdvisories(t, w, advisoryJSON(fmt.Sprintf("GHSA-%d", len(asked)), "go", "example.com/a", "< 1.2.0", "1.2.0", nil))
	})
	var affects []string
	for i := 0; i < 2500; i++ {
		affects = append(affects, fmt.Sprintf("m.example/%04d@1.0.0", i))
	}

	found, err := lookupAdvisories(affects)

	require.NoError(t, err)
	var rejoined []string
	for _, batch := range asked {
		assert.LessOrEqual(t, len(batch), advisoryBatchEntries)
		assert.LessOrEqual(t, len(strings.Join(batch, ",")), advisoryBatchBytes)
		rejoined = append(rejoined, batch...)
	}
	assert.Equal(t, affects, rejoined, "every module is asked about, in order, in a single batch")
	assert.Len(t, asked, 14, "the fewest requests the URL bound allows")
	assert.Len(t, found, len(asked), "each batch's advisories are in the answer")
}

func TestAdvisoryBatchesHoldNoMoreEntriesThanTheListAccepts(t *testing.T) {
	t.Serial()
	var affects []string
	for i := 0; i < 2001; i++ {
		affects = append(affects, "a")
	}

	batches := advisoryBatches(affects)

	require.Len(t, batches, 3)
	assert.Len(t, batches[0], advisoryBatchEntries)
	assert.Len(t, batches[1], advisoryBatchEntries)
	assert.Len(t, batches[2], 1)
	assert.Empty(t, advisoryBatches(nil))
}

func TestLookupAdvisoriesAsksAnonymouslyWithNoToken(t *testing.T) {
	t.Serial()
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	var auth []string
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		writeAdvisories(t, w)
	})

	found, err := lookupAdvisories([]string{"example.com/a"})

	require.NoError(t, err)
	assert.Empty(t, found)
	assert.Equal(t, []string{""}, auth)
}

func TestLookupAdvisoriesNamesARefusedRequest(t *testing.T) {
	t.Serial()
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	})

	_, err := lookupAdvisories([]string{"example.com/a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 403")
	assert.Contains(t, err.Error(), "API rate limit exceeded")
	assert.Contains(t, err.Error(), "rate limited by GitHub")
	assert.Contains(t, err.Error(), "set GITHUB_TOKEN or GH_TOKEN")
}

func TestLookupAdvisoriesNamesTheRateLimitOfARunWithAToken(t *testing.T) {
	t.Serial()
	t.Setenv("GITHUB_TOKEN", "test-token")
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1798807417")
		w.WriteHeader(http.StatusTooManyRequests)
	})

	_, err := lookupAdvisories([]string{"example.com/a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 429")
	assert.Contains(t, err.Error(), "rate limited by GitHub, and the limit resets at epoch second 1798807417")
	assert.Contains(t, err.Error(), "the request carried the token of this run")
}

func TestLookupAdvisoriesAddsNoRateLimitNoteToAnotherRefusal(t *testing.T) {
	t.Serial()
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"Resource not accessible"}`))
	})

	_, err := lookupAdvisories([]string{"example.com/a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 403")
	assert.NotContains(t, err.Error(), "rate limited")
}

func TestLookupAdvisoriesFailsOnAServerItCannotReach(t *testing.T) {
	t.Serial()
	srv := advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {})
	srv.Close()

	_, err := lookupAdvisories([]string{"example.com/a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "advisory request")
}

func TestLookupAdvisoriesRefusesANextPageOnAnotherHost(t *testing.T) {
	t.Serial()
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<https://elsewhere.example/advisories?after=x>; rel="next"`)
		writeAdvisories(t, w)
	})

	_, err := lookupAdvisories([]string{"example.com/a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "elsewhere.example")
}

func TestPlanRaiseChoosesTheLowestVersionNoAdvisoryCovers(t *testing.T) {
	t.Serial()
	cases := []struct {
		name    string
		module  string
		version string
		advs    []advisory
		to      string
		fixed   []string
		unfixed []string
	}{
		{
			name: "the lowest patched version", module: "example.com/a", version: "v1.19.1",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "< 1.20.2", Patched: "1.20.2"}},
			to:   "v1.20.2", fixed: []string{"A"},
		},
		{
			name: "a patched version that a second advisory covers moves on to its patch", module: "example.com/a", version: "v1.0.0",
			advs: []advisory{
				{ID: "A", Module: "example.com/a", Range: "< 1.2.0", Patched: "1.2.0"},
				{ID: "B", Module: "example.com/a", Range: ">= 1.1.0, < 1.3.5", Patched: "1.3.5"},
			},
			to: "v1.3.5", fixed: []string{"A", "B"},
		},
		{
			name: "a version above the vulnerable range is not covered", module: "example.com/a", version: "v1.5.0",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "< 1.2.0", Patched: "1.2.0"}},
		},
		{
			name: "no downgrade: a covering advisory patched below the required version moves nothing", module: "example.com/a", version: "v1.5.0",
			advs:    []advisory{{ID: "A", Module: "example.com/a", Range: ">= 1.4.0, < 1.6.0", Patched: "1.2.0"}},
			unfixed: []string{"A"},
		},
		{
			name: "a covering advisory patched at the required version is reported and moves nothing", module: "example.com/a", version: "v1.5.0",
			advs:    []advisory{{ID: "A", Module: "example.com/a", Range: ">= 1.4.0, < 1.6.0", Patched: "1.5.0"}},
			unfixed: []string{"A"},
		},
		{
			name: "no downgrade: beside an advisory that raises, one patched below the required version fixes nothing", module: "example.com/a", version: "v1.5.0",
			advs: []advisory{
				{ID: "A", Module: "example.com/a", Range: ">= 1.4.0, < 1.6.0", Patched: "1.2.0"},
				{ID: "B", Module: "example.com/a", Range: "< 1.6.0", Patched: "1.7.0"},
			},
			to: "v1.7.0", fixed: []string{"B"},
		},
		{
			name: "a range of a single version covers that version", module: "example.com/a", version: "v1.3.0",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "= 1.3.0", Patched: "1.3.1"}},
			to:   "v1.3.1", fixed: []string{"A"},
		},
		{
			name: "a range of a single version does not cover the next one", module: "example.com/a", version: "v1.3.1",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "= 1.3.0", Patched: "1.3.2"}},
		},
		{
			name: "an exclusive lower bound does not cover the bound itself", module: "example.com/a", version: "v1.0.0",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "> 1.0.0, < 1.5.0", Patched: "1.5.0"}},
		},
		{
			name: "an exclusive lower bound covers the version above it", module: "example.com/a", version: "v1.0.1",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "> 1.0.0, < 1.5.0", Patched: "1.5.0"}},
			to:   "v1.5.0", fixed: []string{"A"},
		},
		{
			name: "an inclusive upper bound covers the bound itself", module: "example.com/a", version: "v1.8.0",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "<= 1.8.0", Patched: "1.8.1"}},
			to:   "v1.8.1", fixed: []string{"A"},
		},
		{
			name: "already patched is left alone", module: "example.com/a", version: "v1.20.2",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "< 1.20.2", Patched: "1.20.2"}},
		},
		{
			name: "no patched version is reported and not changed", module: "example.com/a", version: "v1.0.0",
			advs:    []advisory{{ID: "A", Module: "example.com/a", Range: "<= 1.8.0"}},
			unfixed: []string{"A"},
		},
		{
			name: "another module's advisory", module: "example.com/a", version: "v1.0.0",
			advs: []advisory{{ID: "A", Module: "example.com/other", Range: "< 2.0.0", Patched: "2.0.0"}},
		},
		{
			name: "a path with a major suffix, patched only in the next major version", module: "example.com/a/v2", version: "v2.1.0",
			advs:    []advisory{{ID: "A", Module: "example.com/a/v2", Range: "< 3.0.0", Patched: "3.0.0"}},
			unfixed: []string{"A (patched in v3.0.0, which this require line cannot move to)"},
		},
		{
			name: "a path with a major suffix, patched in its own major version", module: "example.com/a/v2", version: "v2.1.0",
			advs: []advisory{{ID: "A", Module: "example.com/a/v2", Range: "< 2.4.0", Patched: "2.4.0"}},
			to:   "v2.4.0", fixed: []string{"A"},
		},
		{
			name: "a path with no major suffix, patched only in a higher major version", module: "example.com/a", version: "v1.0.0",
			advs:    []advisory{{ID: "A", Module: "example.com/a", Range: "< 2.0.0", Patched: "2.0.0"}},
			unfixed: []string{"A (patched in v2.0.0, which this require line cannot move to)"},
		},
		{
			name: "a version before the first major one moves into it, on the same module path", module: "example.com/a", version: "v0.9.0",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "< 1.0.0", Patched: "1.0.0"}},
			to:   "v1.0.0", fixed: []string{"A"},
		},
		{
			name: "a path with a major suffix does not move to the path of another major version", module: "example.com/a/v3", version: "v3.0.0",
			advs:    []advisory{{ID: "A", Module: "example.com/a/v3", Range: "< 4.1.0", Patched: "4.1.0"}},
			unfixed: []string{"A (patched in v4.1.0, which this require line cannot move to)"},
		},
		{
			name: "a require that is already incompatible moves inside its major version", module: "example.com/a", version: "v2.1.0+incompatible",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "< 2.3.0", Patched: "2.3.0"}},
			to:   "v2.3.0+incompatible", fixed: []string{"A"},
		},
		{
			name: "a require that is already incompatible, patched only in a higher major version", module: "example.com/a", version: "v2.1.0+incompatible",
			advs:    []advisory{{ID: "A", Module: "example.com/a", Range: "< 3.0.0", Patched: "3.0.0"}},
			unfixed: []string{"A (patched in v3.0.0, which this require line cannot move to)"},
		},
		{
			name: "a patch in the same major version wins over one in a higher major version", module: "example.com/a", version: "v1.0.0",
			advs: []advisory{
				{ID: "A", Module: "example.com/a", Range: "< 1.4.0", Patched: "1.4.0"},
				{ID: "B", Module: "example.com/a", Range: "< 2.0.0", Patched: "2.0.0"},
			},
			to: "v1.4.0", fixed: []string{"A"}, unfixed: []string{"B (patched in v2.0.0, which this require line cannot move to)"},
		},
		{
			name: "a pseudo-version below the patch", module: "example.com/a", version: "v0.0.0-20240101120000-abc123def456",
			advs: []advisory{{ID: "A", Module: "example.com/a", Range: "< 0.3.1", Patched: "0.3.1"}},
			to:   "v0.3.1", fixed: []string{"A"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan, err := planRaise(c.module, c.version, c.advs)

			require.NoError(t, err)
			assert.Equal(t, c.to, plan.To)
			assert.Equal(t, c.fixed, plan.Fixed)
			assert.Equal(t, c.unfixed, plan.Unfixed)
			assert.Equal(t, c.version, plan.From)
		})
	}
}

func TestPlanRaiseRefusesARangeItCannotRead(t *testing.T) {
	t.Serial()
	_, err := planRaise("example.com/a", "v1.0.0", []advisory{{ID: "A", Module: "example.com/a", Range: "~> 1.0", Patched: "1.2.0"}})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown operator")
	assert.Contains(t, err.Error(), "A in example.com/a")
}

const advisoryGoMod = `module example.com/m

go 1.27

require (
	example.com/stuck v1.0.0
	example.com/withdrawn v1.0.0
	github.com/klauspost/compress v1.19.1
	github.com/wow-look-at-my/go-containers v0.0.0 // go-toolchain:branch=master
)

require example.com/deep v0.3.0 // indirect

godebug requires-go-toolchain=1 // upstream go cannot build this module: run go-toolchain
`

const advisoryGoModRaised = `module example.com/m

go 1.27

require (
	example.com/stuck v1.0.0
	example.com/withdrawn v1.0.0
	github.com/klauspost/compress v1.20.2
	github.com/wow-look-at-my/go-containers v0.0.0 // go-toolchain:branch=master
)

require example.com/deep v0.3.4 // indirect

godebug requires-go-toolchain=1 // upstream go cannot build this module: run go-toolchain
`

func TestRaiseVulnerableDepsRewritesOnlyTheCoveredRequires(t *testing.T) {
	t.Serial()
	logger.ResetWarnCount()
	defer logger.ResetWarnCount()
	var asked []string
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("affects"))
		writeAdvisories(t, w,
			advisoryJSON("GHSA-comp", "go", "github.com/klauspost/compress", "< 1.20.2", "1.20.2", nil),
			advisoryJSON("GHSA-deep", "go", "example.com/deep", ">= 0.3.0, < 0.3.4", "0.3.4", nil),
			advisoryJSON("GHSA-stuk", "go", "example.com/stuck", "<= 1.8.0", nil, nil),
			advisoryJSON("GHSA-gone", "go", "example.com/withdrawn", "< 2.0.0", "2.0.0", "2026-01-02T03:04:05Z"),
		)
	})
	root := writeOrgPinFiles(t, map[string]string{"go.mod": advisoryGoMod})

	require.NoError(t, raiseVulnerableDeps(root))

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	assert.Equal(t, advisoryGoModRaised, string(data), "the fork mark, the org require and its branch name stay as they were")
	assert.Equal(t, []string{"example.com/stuck@1.0.0,example.com/withdrawn@1.0.0,github.com/klauspost/compress@1.19.1,example.com/deep@0.3.0"}, asked, "an org module is not asked about")
	assert.True(t, raisedByAdvisory.Contains("github.com/klauspost/compress"))
	assert.True(t, raisedByAdvisory.Contains("example.com/deep"))
	assert.False(t, raisedByAdvisory.Contains("example.com/stuck"))
	assert.Equal(t, int64(1), logger.WarnCount(), "the module with no patched version is a warning")
	assert.Contains(t, logger.EmittedWarnings()[0].Message, "example.com/stuck v1.0.0 is covered by GHSA-stuk")

	require.NoError(t, raiseVulnerableDeps(root))
	assert.Len(t, asked, 1, "a second pass over the raised go.mod asks nothing again")
}

func TestRaiseVulnerableDepsJudgesWhatEachReplaceBuilds(t *testing.T) {
	t.Serial()
	logger.ResetWarnCount()
	defer logger.ResetWarnCount()
	var asked []string
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("affects"))
		writeAdvisories(t, w,
			advisoryJSON("GHSA-orig", "go", "example.com/applies", "< 9.0.0", "9.0.0", nil),
			advisoryJSON("GHSA-fork", "go", "example.com/applies-fork", "< 1.0.8", "1.0.8", nil),
			advisoryJSON("GHSA-othr", "go", "example.com/other", "< 1.1.5", "1.1.5", nil),
			advisoryJSON("GHSA-whol", "go", "example.com/whole-fork", "<= 2.0.0", nil, nil),
			advisoryJSON("GHSA-locl", "go", "example.com/local", "< 9.0.0", "9.0.0", nil),
		)
	})
	root := writeOrgPinFiles(t, map[string]string{"go.mod": replaceGoMod})

	require.NoError(t, raiseVulnerableDeps(root))

	assert.Equal(t, []string{"example.com/applies-fork@1.0.5,example.com/other@1.1.0,example.com/whole-fork@1.3.0"}, asked,
		"a replace that applies is asked about by its target, a replace for another version leaves the required module, and a directory is not asked about")
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	assert.Equal(t, strings.Replace(replaceGoMod, "example.com/other v1.1.0", "example.com/other v1.1.5", 1), string(data),
		"only the require no replace applies to is raised, and no replace line is rewritten")
	assert.True(t, raisedByAdvisory.Contains("example.com/other"))
	assert.False(t, raisedByAdvisory.Contains("example.com/applies-fork"))
	assert.Equal(t, int64(2), logger.WarnCount())
	texts := warningTexts()
	assert.Contains(t, texts, "the replace on go.mod line 12 builds example.com/applies-fork v1.0.5, which GHSA-fork covers; the lowest version no advisory covers is v1.0.8")
	assert.Contains(t, texts, "the replace on go.mod line 16 builds example.com/whole-fork v1.3.0, which GHSA-whol covers, and no advisory names a patched version it can move to")
	assert.NotContains(t, texts, "GHSA-orig")
	assert.NotContains(t, texts, "GHSA-locl")
}

func TestRaiseVulnerableDepsLeavesACleanModuleUnwritten(t *testing.T) {
	t.Serial()
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) { writeAdvisories(t, w) })
	root := writeOrgPinFiles(t, map[string]string{"go.mod": advisoryGoMod})
	path := filepath.Join(root, "go.mod")
	before, err := os.Stat(path)
	require.NoError(t, err)

	require.NoError(t, raiseVulnerableDeps(root))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, advisoryGoMod, string(data))
	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, before.ModTime(), after.ModTime(), "a go.mod with nothing to raise is not written again")
}

func TestRaiseVulnerableDepsWithNoGoModDoesNothing(t *testing.T) {
	t.Serial()
	require.NoError(t, raiseVulnerableDeps(t.TempDir()))
}

func TestAFailedAdvisoryLookupFailsTheRunThatSubmitsASnapshot(t *testing.T) {
	t.Serial()
	t.Setenv("CI", "true")
	t.Setenv("GITHUB_REPOSITORY", "owner/repo")
	t.Setenv("GITHUB_SHA", "abc123")
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("boom"))
	})
	root := writeOrgPinFiles(t, map[string]string{"go.mod": advisoryGoMod})

	err := raiseVulnerableDeps(root)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "advisory lookup failed")
	assert.Contains(t, err.Error(), "HTTP 500")
	data, readErr := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, readErr)
	assert.Equal(t, advisoryGoMod, string(data))
}

func TestAFailedAdvisoryLookupIsAWarningOutsideThatRun(t *testing.T) {
	t.Serial()
	t.Setenv("CI", "")
	logger.ResetWarnCount()
	defer logger.ResetWarnCount()
	advisoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("boom"))
	})
	root := writeOrgPinFiles(t, map[string]string{"go.mod": advisoryGoMod})

	require.NoError(t, raiseVulnerableDeps(root))

	assert.Equal(t, int64(1), logger.WarnCount())
	assert.Contains(t, logger.EmittedWarnings()[0].Message, "advisory lookup failed")
}
