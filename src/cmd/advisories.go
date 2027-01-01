// advisory is a vulnerable range that a published advisory names for a Go module.

package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// advisory is a vulnerable range that a published advisory names for a Go module.
type advisory struct {
	// ID is the GHSA identifier.
	ID string
	// Module is the module path the advisory names.
	Module string
	// Range is the vulnerable_version_range, such as ">= 1.2.0, < 1.4.1".
	Range string
	// Patched is the first_patched_version, empty when the advisory names none.
	Patched string
}

// advisoryLookupFunc answers the published advisories for module paths, as a seam.
var advisoryLookupFunc = lookupAdvisories

// A request names as many modules as the list accepts in one affects parameter, inside a URL a server still reads.
const (
	// advisoryBatchEntries is the most packages the list accepts in one affects parameter.
	advisoryBatchEntries = 1000
	// advisoryBatchBytes bounds the affects value of one request, which keeps its URL short.
	advisoryBatchBytes = 4000
)

// advisoryBatches splits affects into the fewest runs that each fit one request.
func advisoryBatches(affects []string) [][]string {
	var batches [][]string
	start, size := 0, 0
	for i, entry := range affects {
		grown := size + len(entry) + 1
		if i > start && (i-start == advisoryBatchEntries || grown > advisoryBatchBytes) {
			batches = append(batches, affects[start:i])
			start, grown = i, len(entry)+1
		}
		size = grown
	}
	if start < len(affects) {
		batches = append(batches, affects[start:])
	}
	return batches
}

// advisoryRecord is an entry of GitHub's global advisories list.
type advisoryRecord struct {
	ID              string  `json:"ghsa_id"`
	WithdrawnAt     *string `json:"withdrawn_at"`
	Vulnerabilities []struct {
		Package *struct {
			Ecosystem string  `json:"ecosystem"`
			Name      *string `json:"name"`
		} `json:"package"`
		Range   *string `json:"vulnerable_version_range"`
		Patched *string `json:"first_patched_version"`
	} `json:"vulnerabilities"`
}

// lookupAdvisories asks GitHub's global advisories list for every reviewed Go
// advisory that names one of paths. The list is public, so a run with no token
// asks as an anonymous caller.
func lookupAdvisories(paths []string) ([]advisory, error) {
	var found []advisory
	for _, batch := range advisoryBatches(paths) {
		chunk, err := advisoriesNaming(batch)
		if err != nil {
			return nil, err
		}
		found = append(found, chunk...)
	}
	return found, nil
}

// advisoriesNaming reads every page of the list for one chunk of module paths.
func advisoriesNaming(paths []string) ([]advisory, error) {
	var found []advisory
	next := fmt.Sprintf("%s/advisories?ecosystem=go&per_page=100&affects=%s", githubAPIBase, url.QueryEscape(strings.Join(paths, ",")))
	for next != "" {
		page, following, err := advisoryPage(next)
		if err != nil {
			return nil, err
		}
		found = append(found, page...)
		next = following
	}
	return found, nil
}

// advisoryToken is the token the snapshot submission sends, or "" for an anonymous caller.
func advisoryToken() string {
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		return token
	}
	return os.Getenv("GH_TOKEN")
}

// advisoryPage reads one page of the list, and answers the URL of the page after it.
func advisoryPage(pageURL string) ([]advisory, string, error) {
	req, err := http.NewRequest("GET", pageURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("advisory request %s: %w", pageURL, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	token := advisoryToken()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("advisory request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("advisory response from %s: %w", pageURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("GET %s answered HTTP %d: %s%s", pageURL, resp.StatusCode, strings.TrimSpace(string(body)), rateLimitNote(resp, string(body), token))
	}
	var records []advisoryRecord
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, "", fmt.Errorf("advisory response from %s is not the advisory list: %w", pageURL, err)
	}
	following, err := nextAdvisoryPage(resp.Header.Get("Link"))
	if err != nil {
		return nil, "", err
	}
	return advisoriesIn(records), following, nil
}

// rateLimitNote names GitHub's rate limit when it is why the list refused the
// request, and whether the request carried a token. A refusal for another
// reason gets no note.
func rateLimitNote(resp *http.Response, body, token string) string {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return ""
	}
	exhausted := resp.Header.Get("X-RateLimit-Remaining") == "0"
	if !exhausted && resp.Header.Get("Retry-After") == "" && !strings.Contains(strings.ToLower(body), "rate limit") {
		return ""
	}
	note := " (rate limited by GitHub"
	if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
		note += ", and the limit resets at epoch second " + reset
	}
	if token == "" {
		return note + "; the request carried no token, and an anonymous caller shares a low limit with its address: set GITHUB_TOKEN or GH_TOKEN)"
	}
	return note + "; the request carried the token of this run)"
}

// nextAdvisoryPage reads the rel="next" URL out of a Link header. A next page on
// another host is refused, because the request carries the token.
func nextAdvisoryPage(link string) (string, error) {
	for _, part := range strings.Split(link, ",") {
		target, params, ok := strings.Cut(strings.TrimSpace(part), ";")
		if !ok || !strings.Contains(params, `rel="next"`) {
			continue
		}
		next := strings.Trim(strings.TrimSpace(target), "<>")
		if !strings.HasPrefix(next, githubAPIBase+"/") {
			return "", fmt.Errorf("advisory list names a next page off %s: %s", githubAPIBase, next)
		}
		return next, nil
	}
	return "", nil
}

// advisoriesIn flattens the records into a range per Go module. A withdrawn
// advisory contributes nothing.
func advisoriesIn(records []advisoryRecord) []advisory {
	var found []advisory
	for _, record := range records {
		if record.WithdrawnAt != nil {
			continue
		}
		found = append(found, record.goRanges()...)
	}
	return found
}

// goRanges answers the ranges the record names for Go modules.
func (record advisoryRecord) goRanges() []advisory {
	var found []advisory
	for _, v := range record.Vulnerabilities {
		if v.Package == nil || v.Package.Ecosystem != "go" || v.Package.Name == nil || v.Range == nil {
			continue
		}
		a := advisory{ID: record.ID, Module: *v.Package.Name, Range: *v.Range}
		if v.Patched != nil {
			a.Patched = *v.Patched
		}
		found = append(found, a)
	}
	return found
}

// canonicalVersion spells an advisory or go.mod version the way semver compares it.
func canonicalVersion(v string) (string, error) {
	c := "v" + strings.TrimPrefix(strings.TrimSpace(v), "v")
	if !semver.IsValid(c) {
		return "", fmt.Errorf("%q is not a version", v)
	}
	return c, nil
}

// inVulnerableRange reports whether version meets every comparator of a
// vulnerable_version_range.
func inVulnerableRange(rng, version string) (bool, error) {
	for _, part := range strings.Split(rng, ",") {
		fields := strings.Fields(part)
		if len(fields) != 2 {
			return false, fmt.Errorf("vulnerable range %q: %q is not an operator and a version", rng, strings.TrimSpace(part))
		}
		bound, err := canonicalVersion(fields[1])
		if err != nil {
			return false, fmt.Errorf("vulnerable range %q: %w", rng, err)
		}
		holds, err := comparatorHolds(fields[0], semver.Compare(version, bound))
		if err != nil {
			return false, fmt.Errorf("vulnerable range %q: %w", rng, err)
		}
		if !holds {
			return false, nil
		}
	}
	return true, nil
}

// comparatorHolds reports whether a comparison result satisfies an operator of a range.
func comparatorHolds(op string, cmp int) (bool, error) {
	switch op {
	case "<":
		return cmp < 0, nil
	case "<=":
		return cmp <= 0, nil
	case ">":
		return cmp > 0, nil
	case ">=":
		return cmp >= 0, nil
	case "=":
		return cmp == 0, nil
	}
	return false, fmt.Errorf("unknown operator %q", op)
}

// raisePlan is what the advisories ask of a required module.
type raisePlan struct {
	Module string
	// From is the version go.mod requires.
	From string
	// To is the lowest version no patched advisory covers, empty when From is already that.
	To string
	// Fixed names the advisories the raise leaves behind.
	Fixed []string
	// Unfixed names the advisories that still cover the module and name no version it can move to.
	Unfixed []string
	// ReplaceLine is the go.mod line of the replace whose target Module is, zero for a required module.
	ReplaceLine int
}

// planRaise walks module up from version until no advisory with a usable
// patched version covers it. The version only ever moves up.
func planRaise(mod, version string, advs []advisory) (raisePlan, error) {
	plan := raisePlan{Module: mod, From: version}
	current, err := canonicalVersion(version)
	if err != nil {
		return plan, fmt.Errorf("%s: %w", mod, err)
	}
	target := current
	for {
		next, ids, err := nextPatched(mod, target, advs)
		if err != nil {
			return plan, err
		}
		if next == target {
			break
		}
		// A line that is already incompatible stays so: the version it moves to keeps the suffix.
		if semver.Build(target) == incompatibleBuild {
			next += incompatibleBuild
		}
		target = next
		plan.Fixed = append(plan.Fixed, ids...)
	}
	if plan.Unfixed, err = coveringAdvisories(mod, target, advs); err != nil {
		return plan, err
	}
	if target != current {
		plan.To = target
	}
	return plan, nil
}

// incompatibleBuild ends the version of a release above the first major version that a module path with no major suffix carries.
const incompatibleBuild = "+incompatible"

// nextPatched answers the highest usable patched version among the advisories
// that cover target, and those advisories. It answers target when none moves
// it. usablePatch alone decides that a patched version is above target.
func nextPatched(mod, target string, advs []advisory) (string, []string, error) {
	highest := ""
	var ids []string
	for _, a := range advs {
		patched, covers, err := usablePatch(a, mod, target)
		if err != nil {
			return "", nil, err
		}
		if !covers || patched == "" {
			continue
		}
		ids = append(ids, a.ID)
		if highest == "" || semver.Compare(patched, highest) > 0 {
			highest = patched
		}
	}
	if highest == "" {
		return target, nil, nil
	}
	return highest, ids, nil
}

// usablePatch reports whether a covers mod at target, and the patched version
// mod can move to from there. The patched version is empty when the advisory
// names none, when it is not above target. The patched version also is when
// the require line of mod cannot carry it (pathCarries).
func usablePatch(a advisory, mod, target string) (patched string, covers bool, err error) {
	if a.Module != mod {
		return "", false, nil
	}
	covers, err = inVulnerableRange(a.Range, target)
	if err != nil {
		return "", false, fmt.Errorf("%s in %s: %w", a.ID, mod, err)
	}
	if !covers || a.Patched == "" {
		return "", covers, nil
	}
	patched, err = canonicalVersion(a.Patched)
	if err != nil {
		return "", false, fmt.Errorf("%s in %s: patched version: %w", a.ID, mod, err)
	}
	if semver.Compare(patched, target) <= 0 || !pathCarries(mod, target, patched) {
		return "", true, nil
	}
	return patched, true, nil
}

// coveringAdvisories names the advisories that cover mod at target. An
// advisory whose patched version the require line cannot carry is named with
// that version.
func coveringAdvisories(mod, target string, advs []advisory) ([]string, error) {
	var ids []string
	for _, a := range advs {
		_, covers, err := usablePatch(a, mod, target)
		if err != nil {
			return nil, err
		}
		if covers {
			ids = append(ids, a.ID+uncarriedPatchNote(a, mod, target))
		}
	}
	return ids, nil
}

// uncarriedPatchNote names the patched version of an advisory that covers
// target when that version is above target and the require line cannot carry it.
func uncarriedPatchNote(a advisory, mod, target string) string {
	patched, err := canonicalVersion(a.Patched)
	if err != nil || semver.Compare(patched, target) <= 0 || pathCarries(mod, target, patched) {
		return ""
	}
	return " (patched in " + patched + ", which this require line cannot move to)"
}

// pathCarries reports whether the require line of mod, now at version, can
// carry patched. A module path carries the major versions its suffix names. A
// path with no suffix carries the versions before the first major version and
// that one, and a /vN path carries major version N.
func pathCarries(mod, version, patched string) bool {
	if semver.Build(version) == incompatibleBuild {
		return semver.Major(patched) == semver.Major(version)
	}
	_, pathMajor, ok := module.SplitPathVersion(mod)
	return ok && module.CheckPathMajor(patched, pathMajor) == nil
}
