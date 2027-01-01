// depsCache persists dependency-check results across runs, in a JSON file (depscache_file.go).

package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/mod/modfile"
)

// How long to cache "up-to-date" results before rechecking
const upToDateCacheDuration = time.Minute

// depsCache persists dependency-check results across runs, in a JSON file
// (depscache_file.go).
type depsCache interface {
	// lookup returns the cached entry: update != "" means cached outdated (never expires); found=false means no entry.
	lookup(path, version string) (update string, checkedAt int64, found bool)
	// store records a check result at checkedAt (unix seconds); update == "" means up-to-date.
	store(path, version, update string, checkedAt int64)
	close()
}

// OutdatedDep represents a dependency with an available update
type OutdatedDep struct {
	Path    string // module path
	Version string // current version
	Update  string // available update version
	// ReplaceOf is the required module a replace line swaps for Path, empty for a required module.
	ReplaceOf string
	// ReplaceLine is the go.mod line of that replace.
	ReplaceLine int
}

// DepChecker handles async dependency checking with caching
type DepChecker struct {
	cache        depsCache
	results      []OutdatedDep
	total        int
	checked      int
	done         bool
	err          error
	mu           sync.Mutex
	doneCh       chan struct{}
	canceled     bool
	listDepsTime time.Duration // time spent listing direct deps
	liveChecks   int           // number of live (non-cached) checks performed
	start        time.Time     // when the check was started (for timeline)
	root         string        // directory of the go.mod the check reads
	// skip names a module the run raised by itself, which the check leaves alone.
	skip func(path string) bool
	// failed holds each dependency the go command could not answer for.
	failed []depFailure
}

// depFailure is a dependency the go command could not answer for, and what it said.
type depFailure struct {
	Path string
	Err  string
}

// moduleAnswer is what the go command said about a module it was asked about.
type moduleAnswer struct {
	// Update is the newer version that exists, empty when the module is current.
	Update string
	// Err is the go command's error for this module, empty when it answered.
	Err string
}

// CheckOutdatedDeps starts an async check of the direct dependencies of the
// go.mod under root and returns a DepChecker to poll for progress.
func CheckOutdatedDeps(root string, skip func(path string) bool) *DepChecker {
	dc := &DepChecker{
		doneCh: make(chan struct{}),
		start:  time.Now(),
		root:   root,
		skip:   skip,
	}

	go dc.run()
	return dc
}

func (dc *DepChecker) run() {
	defer close(dc.doneCh)

	// Open/create the persistent result cache
	cache, err := openDepsCache()
	if err != nil {
		dc.mu.Lock()
		dc.err = err
		dc.done = true
		dc.mu.Unlock()
		return
	}
	dc.cache = cache
	defer cache.close()

	// Get list of direct dependencies
	listStart := time.Now()
	deps, err := listDirectDeps(dc.root)
	dc.mu.Lock()
	dc.listDepsTime = time.Since(listStart)
	dc.mu.Unlock()
	if err != nil {
		dc.mu.Lock()
		dc.err = err
		dc.done = true
		dc.mu.Unlock()
		return
	}
	deps = dc.withoutSkipped(deps)

	// The cache answers what it can. One go list answers the rest.
	outdated, stale := dc.fromCache(deps, time.Now().Unix())
	dc.mu.Lock()
	dc.total = len(deps)
	dc.checked = len(deps) - len(stale)
	canceled := dc.canceled
	dc.mu.Unlock()

	var liveErr error
	var failed []depFailure
	if !canceled {
		var live []OutdatedDep
		live, failed, liveErr = dc.checkLive(stale)
		outdated = append(outdated, live...)
	}
	sort.Slice(outdated, func(i, j int) bool { return outdated[i].Path < outdated[j].Path })

	dc.mu.Lock()
	dc.results = outdated
	dc.failed = failed
	dc.err = liveErr
	dc.checked = len(deps)
	dc.done = true
	dc.mu.Unlock()
}

// withoutSkipped drops the dependencies the run raised by itself.
func (dc *DepChecker) withoutSkipped(deps []depInfo) []depInfo {
	if dc.skip == nil {
		return deps
	}
	var kept []depInfo
	for _, dep := range deps {
		if !dc.skip(dep.Path) {
			kept = append(kept, dep)
		}
	}
	return kept
}

// fromCache splits deps into the ones the cache knows to be outdated and the
// ones it has no fresh answer for. An outdated answer never expires. An
// up-to-date one holds for upToDateCacheDuration.
func (dc *DepChecker) fromCache(deps []depInfo, now int64) (outdated []OutdatedDep, stale []depInfo) {
	for _, dep := range deps {
		update, checkedAt, found := dc.cache.lookup(dep.Path, dep.Version)
		if found && update != "" {
			outdated = append(outdated, dep.outdated(update))
			continue
		}
		if found && now-checkedAt < int64(upToDateCacheDuration.Seconds()) {
			continue
		}
		stale = append(stale, dep)
	}
	return outdated, stale
}

// checkLive asks the linked go command for the newest version of each stale
// dependency, stores every answer in the cache, and returns the outdated ones.
// A dependency the go command answered with an error, or did not report, is
// returned as a failure and stored nowhere. The other answers stand.
func (dc *DepChecker) checkLive(stale []depInfo) ([]OutdatedDep, []depFailure, error) {
	if len(stale) == 0 {
		return nil, nil, nil
	}
	paths := make([]string, 0, len(stale))
	for _, dep := range stale {
		paths = append(paths, dep.query())
	}
	dc.mu.Lock()
	dc.liveChecks += len(stale)
	dc.mu.Unlock()
	answers, err := latestVersionsFunc(dc.root, paths)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().Unix()
	var outdated []OutdatedDep
	var failed []depFailure
	for _, dep := range stale {
		answer, reported := answers[dep.Path]
		if !reported {
			answer.Err = "the go command reported nothing for it"
		}
		if answer.Err != "" {
			// Nothing said this module is current, so the cache records nothing for it.
			failed = append(failed, depFailure{Path: dep.Path, Err: answer.Err})
			continue
		}
		dc.cache.store(dep.Path, dep.Version, answer.Update, now)
		if answer.Update != "" {
			outdated = append(outdated, dep.outdated(answer.Update))
		}
	}
	return outdated, failed, nil
}

// latestVersionsFunc answers what the go command said about each module: its newer version, or its error.
var latestVersionsFunc = latestVersions

// latestVersions asks the linked go command, which reads each module's origin.
// The -e flag keeps a module that fails in the answer, with its error, beside
// the modules that did not fail.
func latestVersions(root string, paths []string) (map[string]moduleAnswer, error) {
	out, err := linkedGoOutputFunc(root, append([]string{"list", "-e", "-m", "-u", "-json"}, paths...)...)
	if err != nil {
		return nil, err
	}
	return parseModuleUpdates(out)
}

// parseModuleUpdates reads the JSON stream go list -m -u -json prints. It
// fails only on a stream it cannot read: a module's own error is that module's answer.
func parseModuleUpdates(out []byte) (map[string]moduleAnswer, error) {
	answers := map[string]moduleAnswer{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var m struct {
			Path   string
			Update *struct{ Version string }
			Error  *struct{ Err string }
		}
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("reading go list -m -u: %w", err)
		}
		var answer moduleAnswer
		if m.Update != nil {
			answer.Update = m.Update.Version
		}
		if m.Error != nil {
			answer = moduleAnswer{Err: m.Error.Err}
		}
		answers[m.Path] = answer
	}
	return answers, nil
}

// depInfo is a module version the build compiles for a direct require line.
type depInfo struct {
	Path    string
	Version string
	// ReplaceOf is the required module a replace line swaps for Path, empty for the required module itself.
	ReplaceOf string
	// ReplaceLine is the go.mod line of that replace.
	ReplaceLine int
}

// query is how go list is asked about the dependency.
func (d depInfo) query() string {
	if d.ReplaceOf == "" {
		return d.Path
	}
	return d.Path + "@" + d.Version
}

// outdated is the dependency with the newer version that exists.
func (d depInfo) outdated(update string) OutdatedDep {
	return OutdatedDep{Path: d.Path, Version: d.Version, Update: update, ReplaceOf: d.ReplaceOf, ReplaceLine: d.ReplaceLine}
}

// findGoMod walks up from the current directory to find go.mod.
func findGoMod() string {
	dir, err := os.Getwd()
	if err != nil {
		return "go.mod"
	}
	for {
		p := filepath.Join(dir, "go.mod")
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "go.mod"
		}
		dir = parent
	}
}

// listDirectDeps returns, for each line the go.mod under root requires with no
// indirect mark, the module version the build compiles for it (builtModule).
// This also covers the required module, or the target of the replace that
// applies to it.
func listDirectDeps(root string) ([]depInfo, error) {
	goModPath := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(goModPath)
	if err != nil {
		return nil, err
	}

	f, err := modfile.Parse(goModPath, data, nil)
	if err != nil {
		return nil, err
	}

	var deps []depInfo
	for _, req := range f.Require {
		if req.Indirect {
			continue
		}
		built, replaceLine, ok := builtModule(f, req)
		if !ok {
			continue
		}
		dep := depInfo{Path: built.Path, Version: built.Version}
		if replaceLine != 0 {
			dep.ReplaceOf, dep.ReplaceLine = req.Mod.Path, replaceLine
		}
		deps = append(deps, dep)
	}
	return deps, nil
}

// Progress returns current check progress (checked, total)
func (dc *DepChecker) Progress() (checked, total int) {
	dc.mu.Lock()
	defer dc.mu.Unlock()
	return dc.checked, dc.total
}

// Done returns true if the check has completed
func (dc *DepChecker) Done() bool {
	dc.mu.Lock()
	defer dc.mu.Unlock()
	return dc.done
}

// Cancel stops the check early
func (dc *DepChecker) Cancel() {
	dc.mu.Lock()
	dc.canceled = true
	dc.mu.Unlock()
}
