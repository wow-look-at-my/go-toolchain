package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/go-toolchain/src/logger"
)

const outdatedGoMod = `module example.com/m

go 1.27

require (
	example.com/direct-a v1.0.0
	example.com/direct-b v1.4.0
	example.com/indirect v1.0.0 // indirect
	example.com/replaced v1.0.0
	github.com/wow-look-at-my/go-containers v0.0.0 // go-toolchain:branch=master
)

replace example.com/replaced => ../replaced
`

// replaceGoMod requires a module for each way a replace line meets a require:
// a line for the required version, a line for another version. A line for
// every version, and a line whose target is a directory.
const replaceGoMod = `module example.com/m

go 1.27

require (
	example.com/applies v1.0.0
	example.com/local v1.0.0
	example.com/other v1.1.0
	example.com/whole v1.0.0
)

replace example.com/applies v1.0.0 => example.com/applies-fork v1.0.5

replace example.com/other v1.0.0 => example.com/other-fork v1.0.0

replace example.com/whole => example.com/whole-fork v1.3.0

replace example.com/local => ../local
`

// outdatedFixture writes a module, gives the check a cache of its own, and
// answers the paths each live check asked about.
func outdatedFixture(t *testing.T, answers map[string]string, liveErr error) (root string, asked *[][]string) {
	t.Helper()
	return outdatedFixtureOf(t, outdatedGoMod, answers, liveErr)
}

// outdatedFixtureOf is outdatedFixture over a go.mod text.
func outdatedFixtureOf(t *testing.T, goMod string, answers map[string]string, liveErr error) (root string, asked *[][]string) {
	t.Helper()
	cacheHome := t.TempDir()
	oldDir := depsCacheDirFunc
	depsCacheDirFunc = func() (string, error) { return cacheHome, nil }
	t.Cleanup(func() { depsCacheDirFunc = oldDir })
	root = writeOrgPinFiles(t, map[string]string{"go.mod": goMod})
	asked = &[][]string{}
	old := latestVersionsFunc
	latestVersionsFunc = func(dir string, paths []string) (map[string]moduleAnswer, error) {
		*asked = append(*asked, append([]string{}, paths...))
		if liveErr != nil {
			return nil, liveErr
		}
		// Every module asked about is reported, with its newer version when answers names one.
		reported := map[string]moduleAnswer{}
		for _, query := range paths {
			name, _, _ := strings.Cut(query, "@")
			reported[name] = moduleAnswer{Update: answers[name]}
		}
		return reported, nil
	}
	t.Cleanup(func() { latestVersionsFunc = old })
	logger.ResetWarnCount()
	t.Cleanup(logger.ResetWarnCount)
	return root, asked
}

func warningTexts() string {
	var b strings.Builder
	for _, w := range logger.EmittedWarnings() {
		b.WriteString(w.Message)
		b.WriteString("\n")
	}
	return b.String()
}

func TestListDirectDepsLeavesOutIndirectOrgAndReplaced(t *testing.T) {
	t.Serial()
	root := writeOrgPinFiles(t, map[string]string{"go.mod": outdatedGoMod})

	deps, err := listDirectDeps(root)

	require.NoError(t, err)
	assert.Equal(t, []depInfo{
		{Path: "example.com/direct-a", Version: "v1.0.0"},
		{Path: "example.com/direct-b", Version: "v1.4.0"},
	}, deps)
}

func TestListDirectDepsAnswersWhatEachReplaceBuilds(t *testing.T) {
	t.Serial()
	root := writeOrgPinFiles(t, map[string]string{"go.mod": replaceGoMod})

	deps, err := listDirectDeps(root)

	require.NoError(t, err)
	assert.Equal(t, []depInfo{
		{Path: "example.com/applies-fork", Version: "v1.0.5", ReplaceOf: "example.com/applies", ReplaceLine: 12},
		{Path: "example.com/other", Version: "v1.1.0"},
		{Path: "example.com/whole-fork", Version: "v1.3.0", ReplaceOf: "example.com/whole", ReplaceLine: 16},
	}, deps, "a replace for another version leaves the required module, and a directory target is left out")
}

func TestTheOutdatedCheckAsksAboutWhatAReplaceBuilds(t *testing.T) {
	t.Serial()
	root, asked := outdatedFixtureOf(t, replaceGoMod, map[string]string{
		"example.com/applies-fork": "v1.0.9",
		"example.com/other":        "v1.2.0",
		"example.com/local":        "v9.0.0",
	}, nil)

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	require.Equal(t, [][]string{{"example.com/applies-fork@v1.0.5", "example.com/other", "example.com/whole-fork@v1.3.0"}}, *asked)
	assert.Equal(t, int64(2), logger.WarnCount())
	texts := warningTexts()
	assert.Contains(t, texts, "the replace of example.com/applies on go.mod line 12 builds example.com/applies-fork at v1.0.5, and the newest version is v1.0.9")
	assert.Contains(t, texts, "example.com/other is required at v1.1.0, and the newest version is v1.2.0")
	assert.NotContains(t, texts, "example.com/local")
	assert.NotContains(t, texts, "example.com/whole")
}

func TestEachOutdatedDirectDepIsADistinctWarning(t *testing.T) {
	t.Serial()
	root, asked := outdatedFixture(t, map[string]string{
		"example.com/direct-a": "v1.2.0",
		"example.com/direct-b": "v2.0.0",
		"example.com/indirect": "v9.0.0",
	}, nil)

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	require.Equal(t, [][]string{{"example.com/direct-a", "example.com/direct-b"}}, *asked, "only the direct dependencies are asked about")
	assert.Equal(t, int64(2), logger.WarnCount(), "the gate reads a distinct warning for each outdated direct dependency")
	texts := warningTexts()
	assert.Contains(t, texts, "example.com/direct-a is required at v1.0.0, and the newest version is v1.2.0")
	assert.Contains(t, texts, "example.com/direct-b is required at v1.4.0, and the newest version is v2.0.0")
	assert.NotContains(t, texts, "example.com/indirect")
}

func TestAnOutdatedIndirectDepIsNoWarning(t *testing.T) {
	t.Serial()
	root, _ := outdatedFixture(t, map[string]string{"example.com/indirect": "v9.0.0"}, nil)

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	assert.Equal(t, int64(0), logger.WarnCount())
}

func TestADepTheRunRaisedIsNoWarning(t *testing.T) {
	t.Serial()
	root, asked := outdatedFixture(t, map[string]string{
		"example.com/direct-a": "v1.2.0",
		"example.com/direct-b": "v2.0.0",
	}, nil)
	raised := func(path string) bool { return path == "example.com/direct-a" }

	WaitForOutdatedDeps(CheckOutdatedDeps(root, raised))

	require.Equal(t, [][]string{{"example.com/direct-b"}}, *asked)
	assert.Equal(t, int64(1), logger.WarnCount())
	assert.NotContains(t, warningTexts(), "example.com/direct-a")
}

func TestTheOutdatedCheckReusesItsCache(t *testing.T) {
	t.Serial()
	root, asked := outdatedFixture(t, map[string]string{"example.com/direct-a": "v1.2.0"}, nil)

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))
	require.Len(t, *asked, 1)
	require.Equal(t, int64(1), logger.WarnCount())

	logger.ResetWarnCount()
	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	assert.Len(t, *asked, 1, "the second check answers both dependencies from the cache")
	assert.Equal(t, int64(1), logger.WarnCount(), "a cached outdated answer is still a warning")
	assert.Contains(t, warningTexts(), "example.com/direct-a is required at v1.0.0, and the newest version is v1.2.0")
}

func TestAFailedOutdatedCheckIsAWarning(t *testing.T) {
	t.Serial()
	root, _ := outdatedFixture(t, nil, errors.New("origin unreachable"))

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	assert.Equal(t, int64(1), logger.WarnCount())
	assert.Contains(t, warningTexts(), "dependency update check failed")
	assert.Contains(t, warningTexts(), "origin unreachable")
}

func TestParseModuleUpdatesReadsTheStream(t *testing.T) {
	t.Serial()
	out := `{"Path":"example.com/a","Version":"v1.0.0","Update":{"Path":"example.com/a","Version":"v1.2.0"}}
{"Path":"example.com/b","Version":"v1.4.0"}
`

	updates, err := parseModuleUpdates([]byte(out))

	require.NoError(t, err)
	assert.Equal(t, map[string]moduleAnswer{"example.com/a": {Update: "v1.2.0"}, "example.com/b": {}}, updates, "a module reported with no update is in the answer")
}

func TestParseModuleUpdatesFailsOnAStreamItCannotRead(t *testing.T) {
	t.Serial()
	_, err := parseModuleUpdates([]byte(`{"Path":"example.com/a"} not json`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "reading go list -m -u")
}

// sameOwnerGoMod requires a module under the host and owner of the module itself.
const sameOwnerGoMod = `module github.com/acme-fixture/app

go 1.27

require github.com/acme-fixture/lib v1.0.0
`

func TestAnOutdatedDepUnderTheModulesOwnOwnerIsAWarningAndGoModStays(t *testing.T) {
	t.Serial()
	root, asked := outdatedFixtureOf(t, sameOwnerGoMod, map[string]string{"github.com/acme-fixture/lib": "v1.3.0"}, nil)
	linked := stubLinkedGo(t, "")

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	require.Equal(t, [][]string{{"github.com/acme-fixture/lib"}}, *asked)
	assert.Equal(t, int64(1), logger.WarnCount())
	assert.Contains(t, warningTexts(), "outdated dependency: github.com/acme-fixture/lib is required at v1.0.0, and the newest version is v1.3.0")
	assert.Empty(t, *linked, "the check starts no go command that rewrites go.mod")
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	assert.Equal(t, sameOwnerGoMod, string(data), "the outdated check leaves go.mod as it is")
}

func TestAModuleThatFailsIsItsOwnWarningAndTheOthersStand(t *testing.T) {
	t.Serial()
	root, _ := outdatedFixtureOf(t, threeDirectGoMod, nil, nil)
	var asked [][]string
	latestVersionsFunc = func(dir string, paths []string) (map[string]moduleAnswer, error) {
		asked = append(asked, append([]string{}, paths...))
		return map[string]moduleAnswer{
			"example.com/direct-a": {Update: "v1.2.0"},
			"example.com/direct-b": {Update: "v2.0.0"},
			"example.com/direct-c": {Err: "unknown revision v1.0.0"},
		}, nil
	}

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	assert.Equal(t, int64(3), logger.WarnCount(), "two outdated dependencies and the one that failed are a warning each")
	texts := warningTexts()
	assert.Contains(t, texts, "example.com/direct-a is required at v1.0.0, and the newest version is v1.2.0")
	assert.Contains(t, texts, "example.com/direct-b is required at v1.4.0, and the newest version is v2.0.0")
	assert.Contains(t, texts, "dependency update check failed for example.com/direct-c, so it was not checked for a newer version: unknown revision v1.0.0")
	cache, err := openDepsCache()
	require.NoError(t, err)
	update, _, found := cache.lookup("example.com/direct-a", "v1.0.0")
	assert.True(t, found)
	assert.Equal(t, "v1.2.0", update)
	update, _, found = cache.lookup("example.com/direct-b", "v1.4.0")
	assert.True(t, found)
	assert.Equal(t, "v2.0.0", update)
	_, _, found = cache.lookup("example.com/direct-c", "v1.0.0")
	assert.False(t, found, "the module that failed is recorded nowhere")
	cache.close()

	logger.ResetWarnCount()
	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	require.Len(t, asked, 2)
	assert.Equal(t, []string{"example.com/direct-c"}, asked[1], "only the module that failed is asked about again")
	assert.Equal(t, int64(3), logger.WarnCount(), "the cached answers are still warnings beside the failure")
}

// threeDirectGoMod requires direct dependencies.
const threeDirectGoMod = `module example.com/m

go 1.27

require (
	example.com/direct-a v1.0.0
	example.com/direct-b v1.4.0
	example.com/direct-c v1.0.0
)
`

func TestAnExpiredUpToDateAnswerIsCheckedAgain(t *testing.T) {
	t.Serial()
	root, asked := outdatedFixture(t, nil, nil)
	now := time.Now().Unix()
	cache, err := openDepsCache()
	require.NoError(t, err)
	cache.store("example.com/direct-a", "v1.0.0", "", now-int64(upToDateCacheDuration.Seconds())-1)
	cache.store("example.com/direct-b", "v1.4.0", "", now)
	cache.close()

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	require.Equal(t, [][]string{{"example.com/direct-a"}}, *asked, "the expired answer is asked about again, and the fresh one is not")
	reopened, err := openDepsCache()
	require.NoError(t, err)
	defer reopened.close()
	update, checkedAt, found := reopened.lookup("example.com/direct-a", "v1.0.0")
	require.True(t, found)
	assert.Equal(t, "", update)
	assert.GreaterOrEqual(t, checkedAt, now, "the rechecked answer carries a fresh time")
	assert.Equal(t, int64(0), logger.WarnCount())
}

func TestAModuleTheGoCommandDidNotReportIsNotCachedAsCurrent(t *testing.T) {
	t.Serial()
	root, _ := outdatedFixture(t, nil, nil)
	var asked [][]string
	latestVersionsFunc = func(dir string, paths []string) (map[string]moduleAnswer, error) {
		asked = append(asked, append([]string{}, paths...))
		return map[string]moduleAnswer{"example.com/direct-a": {}}, nil
	}

	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	assert.Equal(t, int64(1), logger.WarnCount())
	assert.Contains(t, warningTexts(), "dependency update check failed for example.com/direct-b, so it was not checked for a newer version: the go command reported nothing for it")
	cache, err := openDepsCache()
	require.NoError(t, err)
	_, _, found := cache.lookup("example.com/direct-b", "v1.4.0")
	assert.False(t, found, "a module missing from the answer is recorded nowhere")
	_, _, found = cache.lookup("example.com/direct-a", "v1.0.0")
	assert.True(t, found, "a module the go command reported is recorded")
	cache.close()

	logger.ResetWarnCount()
	WaitForOutdatedDeps(CheckOutdatedDeps(root, nil))

	require.Len(t, asked, 2)
	assert.Equal(t, []string{"example.com/direct-b"}, asked[1], "the unreported module is asked about again")
}

func TestLatestVersionsFailsWhenTheLinkedGoCommandFails(t *testing.T) {
	t.Serial()
	old := linkedGoOutputFunc
	linkedGoOutputFunc = func(dir string, args ...string) ([]byte, error) {
		return nil, errors.New("go list: exit status 1")
	}
	defer func() { linkedGoOutputFunc = old }()

	_, err := latestVersions("/module", []string{"example.com/a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "exit status 1")
}

func TestParseModuleUpdatesKeepsAModulesErrorBesideTheOtherAnswers(t *testing.T) {
	t.Serial()
	out := `{"Path":"example.com/a","Error":{"Err":"unknown revision"}}
{"Path":"example.com/b","Version":"v1.0.0","Update":{"Version":"v1.1.0"}}
`

	answers, err := parseModuleUpdates([]byte(out))

	require.NoError(t, err)
	assert.Equal(t, map[string]moduleAnswer{
		"example.com/a": {Err: "unknown revision"},
		"example.com/b": {Update: "v1.1.0"},
	}, answers)
}

// stubLinkedGo records each go command line the code under test starts.
func stubLinkedGo(t *testing.T, out string) *[][]string {
	t.Helper()
	calls := &[][]string{}
	old := linkedGoOutputFunc
	linkedGoOutputFunc = func(dir string, args ...string) ([]byte, error) {
		*calls = append(*calls, append([]string{dir}, args...))
		return []byte(out), nil
	}
	t.Cleanup(func() { linkedGoOutputFunc = old })
	return calls
}

func TestLatestVersionsAsksTheLinkedGoCommand(t *testing.T) {
	t.Serial()
	calls := stubLinkedGo(t, `{"Path":"example.com/a","Version":"v1.0.0","Update":{"Version":"v1.2.0"}}`)

	updates, err := latestVersions("/module", []string{"example.com/a", "example.com/b"})

	require.NoError(t, err)
	assert.Equal(t, map[string]moduleAnswer{"example.com/a": {Update: "v1.2.0"}}, updates)
	assert.Equal(t, [][]string{{"/module", "list", "-e", "-m", "-u", "-json", "example.com/a", "example.com/b"}}, *calls, "-e keeps a module that fails in the answer")
}

func TestLinkedGoOutputFailsWithNoLinkSetUp(t *testing.T) {
	t.Serial()
	old := activeGoCmd
	activeGoCmd = nil
	defer func() { activeGoCmd = old }()

	_, err := linkedGoOutput(t.TempDir(), "version")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "no go command is set up")
}
