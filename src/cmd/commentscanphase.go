// commentScan is the slopfix repair of the tree, running beside phases that do not read it.

package cmd

import (
	"path/filepath"
	"time"

	"github.com/wow-look-at-my/go-toolchain/src/logger"
	"github.com/wow-look-at-my/slopfix"
	"github.com/wow-look-at-my/slopfix/forkscope"
	"github.com/wow-look-at-my/slopfix/tombstones"
)

// commentScan is the slopfix repair of the tree, running beside phases that
// do not read it. Depth: docs/COMMENT-SCAN.md
type commentScan struct {
	root   string
	done   chan struct{}
	result slopfix.TreeRepair
	// skipped says why the run wrote nothing. It is empty when it ran.
	skipped string
	took    time.Duration
}

// relative answers path from the swept root, the way an author types it.
func (c *commentScan) relative(path string) string {
	rel, err := filepath.Rel(c.root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

// activeCommentScan is the sweep this run started, if it reached a module.
var activeCommentScan *commentScan

// startCommentScan runs what `slopfix fix` runs over root, on a goroutine, and
// answers a handle. The caller must have found a go.mod: a repair is a write.
// The sweep is safe beside tidy and generate, but NOT beside vet.
func startCommentScan(root string) *commentScan {
	scan := &commentScan{root: root, done: make(chan struct{})}
	start := time.Now()
	go func() {
		defer close(scan.done)
		defer func() { scan.took = time.Since(start) }()
		own, err := forkscope.Resolver{}.Lines(root)
		if err != nil {
			scan.skipped = "slopfix wrote nothing: " + err.Error()
			return
		}
		request := slopfix.Request{MaxCommentLines: tombstones.DefaultMaxCommentLines, Fork: own}
		scan.result = slopfix.FixTreeWith(root, request).Within(own, root)
	}()
	return scan
}

// waitForCommentScan joins the sweep this run started and reports what it did.
// With no sweep running it returns straight away.
func waitForCommentScan() {
	scan := activeCommentScan
	activeCommentScan = nil
	if scan == nil {
		return
	}
	<-scan.done
	scan.report()
}

// report prints what the sweep did after the fact. The phase ran beside other
// output and cannot narrate itself while it works.
func (c *commentScan) report() {
	result := c.result
	if c.skipped != "" {
		logger.Output("⇒ slopfix: %s", c.skipped)
	}
	if len(result.Repaired) > 0 {
		logger.Output("⇒ slopfix: repaired %d of %d files %s",
			len(result.Repaired), result.Read, fmtDuration(c.took))
	}
	for _, path := range result.Repaired {
		logger.Output("   fixed: %s", c.relative(path))
	}
	// A cut sentence is gone from the tree, so this is the only record of it.
	for _, removal := range result.Removed {
		logger.Output("   %s: slopfix cut %q", c.relative(removal.Path), removal.Text)
	}
	// What slopfix repairs, it repaired above. These are what its own check still reports.
	for _, finding := range result.Findings {
		path := c.relative(finding.Path)
		logger.WarnFile(path, "%s:%s", path, finding.Finding)
	}
	for _, kept := range result.Kept {
		path := c.relative(kept.Path)
		logger.WarnFile(path, "%s:%d: [%s] %s: %q", path, kept.LineNo, kept.ID, kept.Tell, kept.Phrase)
	}
	for _, unmet := range result.Unmet {
		logger.WarnFile(c.relative(unmet.Path), "%s", unmet.Error())
	}
	if tl := GetTimeline(); tl != nil {
		end := time.Now()
		tl.Record("comment scan", "comment-scan", end.Add(-c.took), end, false)
	}
}
