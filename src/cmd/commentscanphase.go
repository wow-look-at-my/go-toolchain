// commentScan is the comment repair, running beside phases that do not read it.

package cmd

import (
	"os"
	"path/filepath"
	"time"

	"github.com/wow-look-at-my/go-toolchain/src/logger"
	"github.com/wow-look-at-my/slopfix/commentfix"
)

// commentScan is the comment repair, running beside phases that do not
// read it. Depth: docs/COMMENT-SCAN.md
type commentScan struct {
	root   string
	done   chan struct{}
	result commentfix.TreeResult
	took   time.Duration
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

// startCommentScan sweeps root on a goroutine and answers a handle. The
// caller must have found a go.mod: a repair is a write. The sweep is safe
// beside tidy and generate, but NOT beside vet.
func startCommentScan(root string) *commentScan {
	scan := &commentScan{root: root, done: make(chan struct{})}
	start := time.Now()
	go func() {
		defer close(scan.done)
		scan.result = commentfix.FixTree(root)
		scan.took = time.Since(start)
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

// writeHeader writes the header slopfix names for the file, and prints the diff under its rule.
func writeHeader(full, shown string) bool {
	src, err := os.ReadFile(full)
	if err != nil {
		return false
	}
	fixed := commentfix.WriteHeader(full, string(src))
	if fixed == string(src) || commentfix.WriteFile(full, fixed) != nil {
		return false
	}
	logger.Output("   [%s] %s\n%s", commentfix.IDHeader, shown, commentfix.UnifiedDiff(shown, string(src), fixed))
	return true
}

// report prints what the sweep did after the fact. The phase ran beside other
// output and cannot narrate itself while it works.
func (c *commentScan) report() {
	result := c.result
	if result.Skipped != "" {
		logger.Output("⇒ comment scan: %s", result.Skipped)
	}
	if len(result.Repaired) > 0 {
		logger.Output("⇒ comment scan: repaired %d of %d files %s",
			len(result.Repaired), result.Read, fmtDuration(c.took))
	}
	// Each rewrite prints as a diff under its rule, so the author sees every edit.
	for _, rewrite := range result.Rewrites {
		logger.Output("   [%s] %s\n%s", rewrite.Rule, rewrite.Path, rewrite.Diff)
	}
	for _, rejected := range result.Rejected {
		logger.WarnFile(rejected.Path, "%s", rejected)
	}
	// A cut sentence is gone from the tree, so this is the only record of it.
	for _, removal := range result.Removed {
		logger.Output("   %s: the comment repair cut %q", removal.Path, removal.Text)
	}
	// An ste finding has no repair by design. These are what the sweep leaves
	// for the author rather than a sign the rule and its repair parted.
	for _, finding := range result.Findings {
		logger.WarnFile(finding.Path, "%s:%d:%d: %q is a number in a comment: %s",
			finding.Path, finding.Line, finding.Col, finding.Number, commentfix.Remedy)
	}
	// The sweep writes only what the branch changed. A header it left is written here, and warns only when no write lands.
	for _, header := range result.Headers {
		path := c.relative(header.Path)
		if writeHeader(header.Path, path) {
			continue
		}
		logger.WarnFile(path, "%s:%d: %s: the file opens with no header comment. `slopfix fix %s` writes the header %q",
			path, header.Line, commentfix.IDHeader, path, header.Sentence)
	}
	if tl := GetTimeline(); tl != nil {
		end := time.Now()
		tl.Record("comment scan", "comment-scan", end.Add(-c.took), end, false)
	}
}
