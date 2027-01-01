// WaitWithProgress waits for the check to complete, showing progress if it takes too long.

package cmd

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/go-toolchain/src/logger"
)

// WaitWithProgress waits for the check to complete, showing progress if it takes too long.
// Returns the list of outdated dependencies.
func (dc *DepChecker) WaitWithProgress() []OutdatedDep {
	if dc == nil {
		return nil
	}

	// Set up Ctrl+C handler to skip
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)

	go func() {
		select {
		case <-sigCh:
			dc.Cancel()
			cancel()
		case <-ctx.Done():
		}
	}()

	// Wait with progress display (throttled, no reprints if unchanged)
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	showProgress := false
	lastPct := -1
	startWait := time.Now()

	for {
		select {
		case <-dc.doneCh:
			elapsed := time.Since(startWait)
			if showProgress {
				logger.Info(" %sdone.%s %s", colorGreen, colorReset, fmtDuration(elapsed))
			}
			dc.mu.Lock()
			result := dc.results
			listTime := dc.listDepsTime
			liveChecks := dc.liveChecks
			checked := dc.checked
			total := dc.total
			dc.mu.Unlock()
			if showProgress && elapsed > 5*time.Second {
				logger.Info("    deps: list=%s, checked=%d/%d (%d live)",
					fmtDuration(listTime), checked, total, liveChecks)
			}
			return result
		case <-ticker.C:
			// Show progress if waiting more than 500ms
			if time.Since(startWait) > 500*time.Millisecond {
				checked, total := dc.Progress()
				pct := 0
				if total > 0 {
					pct = checked * 100 / total
				}
				// Only print if progress changed
				if pct != lastPct {
					if !showProgress {
						showProgress = true
						logger.Info("Checking for dependency updates... %d%%", pct)
					} else {
						logger.Info(" %d%%", pct)
					}
					lastPct = pct
				}
			}
		case <-ctx.Done():
			if showProgress {
				logger.Info(" skipped")
			}
			return nil
		}
	}
}

// warnOutdatedDeps emits a warning of its own for each outdated direct
// dependency, so each counts toward the warnings budget.
func warnOutdatedDeps(deps []OutdatedDep) {
	for _, dep := range deps {
		if dep.ReplaceOf != "" {
			logger.Warn("⇒ outdated dependency: the replace of %s on go.mod line %d builds %s at %s, and the newest version is %s", dep.ReplaceOf, dep.ReplaceLine, dep.Path, dep.Version, dep.Update)
			continue
		}
		logger.Warn("⇒ outdated dependency: %s is required at %s, and the newest version is %s", dep.Path, dep.Version, dep.Update)
	}
}

// WaitForOutdatedDeps waits for the dependency check to complete and warns
// about what it found. It changes no file: each outdated dependency is a
// warning, and so is each dependency the go command could not answer for.
func WaitForOutdatedDeps(dc *DepChecker) {
	if dc == nil {
		return
	}
	deps := dc.WaitWithProgress()
	dc.mu.Lock()
	checkErr := dc.err
	failed := dc.failed
	dc.mu.Unlock()

	// Record to the pipeline timeline
	if pipelineTimeline != nil {
		pipelineTimeline.Record("Dependency check", "deps", dc.start, time.Now(), checkErr != nil)
	}
	if checkErr != nil {
		logger.Warn("⇒ dependency update check failed, so not every direct dependency was checked for a newer version: %v", checkErr)
	}
	for _, f := range failed {
		logger.Warn("⇒ dependency update check failed for %s, so it was not checked for a newer version: %s", f.Path, f.Err)
	}
	warnOutdatedDeps(deps)
}

// outdatedChecked holds the module roots this process checked, so a second pass over a module adds no second check.
var outdatedChecked = set.New[string]()

// warnOutdatedDirectDeps checks the direct dependencies of the go.mod under
// root for newer versions, once in a process.
func warnOutdatedDirectDeps(root string) {
	abs, err := filepath.Abs(root)
	if err != nil {
		logger.Warn("⇒ dependency update check failed, so not every direct dependency was checked for a newer version: %v", err)
		return
	}
	if outdatedChecked.Contains(abs) {
		return
	}
	outdatedChecked.Add(abs)
	skip := func(path string) bool { return raisedByAdvisory.Contains(path) }
	WaitForOutdatedDeps(CheckOutdatedDeps(abs, skip))
}
