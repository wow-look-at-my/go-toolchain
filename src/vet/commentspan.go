// CommentSpanAnalyzer reports a comment bigger than the code it documents, by lines or by chars past commentSpanCharFloor.

package vet

import (
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/wow-look-at-my/go-toolchain/src/gomod"
	"github.com/wow-look-at-my/slopfix/ste"
	"golang.org/x/tools/go/analysis"
)

// CommentSpanAnalyzer reports a comment bigger than the code it documents, by
// lines or by chars past commentSpanCharFloor. A directive line, and the
// package doc, are never measured.
var CommentSpanAnalyzer = &analysis.Analyzer{
	Name:       "commentspan",
	Doc:        "reports a comment longer than the code it documents",
	Run:        runCommentSpan,
	ResultType: reflect.TypeOf([]*CommentCuts{}),
}

// commentSpanCharFloor is the char allowance every comment gets, regardless of code size.
const commentSpanCharFloor = 120

// commentSpanWarned dedupes warnings per file:line, since every package variant walks the same file. Reset per run.
var commentSpanWarned sync.Map

func resetCommentSpanWarnings() { commentSpanWarned.Clear() }

// Duplicates filelength.go's generated-file marker: src/cmd imports src/vet, so the reverse import would cycle.
var commentSpanGeneratedRe = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)

func runCommentSpan(pass *analysis.Pass) (any, error) {
	var out []*CommentCuts
	for _, file := range pass.Files {
		filename := pass.Fset.Position(file.Pos()).Filename
		if commentSpanForeign(filepath.Dir(filename)) {
			continue
		}
		src, err := os.ReadFile(filename)
		if err != nil {
			continue
		}
		if hits := commentSpanHits(pass.Fset, file, src); len(hits) > 0 {
			out = append(out, &CommentCuts{Filename: filename, Hits: hits})
		}
	}
	return out, nil
}

// commentSpanForeign reports a directory whose text belongs to another module.
// The module root holds a go.mod too, and vet runs from it, so it is never foreign.
func commentSpanForeign(dir string) bool {
	if cwd, err := os.Getwd(); err == nil {
		here, errHere := filepath.EvalSymlinks(cwd)
		there, errThere := filepath.EvalSymlinks(dir)
		if errHere == nil && errThere == nil && here == there {
			return false
		}
	}
	return gomod.IsNestedModule(dir)
}

// commentSpanHit is a comment group bigger than its code, with the budget it broke.
type commentSpanHit struct {
	group     *ast.CommentGroup
	line      int
	maxLines  int
	charLimit int
	message   string
}

// commentSpanHits measures every comment group in file against the node
// ast.NewCommentMap associates it with.
func commentSpanHits(fset *token.FileSet, file *ast.File, src []byte) []commentSpanHit {
	if len(file.Comments) == 0 || commentSpanIsGenerated(file) {
		return nil
	}
	nodeOf := make(map[*ast.CommentGroup]ast.Node, len(file.Comments))
	for node, groups := range ast.NewCommentMap(fset, file, file.Comments) {
		for _, g := range groups {
			nodeOf[g] = node
		}
	}

	var hits []commentSpanHit
	for _, g := range file.Comments {
		if g == file.Doc {
			continue
		}
		if hit, over := checkCommentGroup(fset, src, g, nodeOf[g]); over {
			hits = append(hits, hit)
		}
	}
	return hits
}

// commentSpanIsGenerated reports whether file's header carries the canonical
// generated-file marker.
func commentSpanIsGenerated(file *ast.File) bool {
	for _, g := range file.Comments {
		if g.Pos() > file.Package {
			return false
		}
		for _, c := range g.List {
			if commentSpanGeneratedRe.MatchString(c.Text) {
				return true
			}
		}
	}
	return false
}

// checkCommentGroup answers a hit when g is bigger than node, the thing it documents.
func checkCommentGroup(fset *token.FileSet, src []byte, g *ast.CommentGroup, node ast.Node) (commentSpanHit, bool) {
	if node == nil {
		return commentSpanHit{}, false
	}
	commentText, ok := commentSpanText(g)
	if !ok {
		return commentSpanHit{}, false // every line was a directive
	}
	start := fset.Position(node.Pos())
	end := fset.Position(node.End())
	if start.Offset < 0 || end.Offset > len(src) || start.Offset > end.Offset {
		return commentSpanHit{}, false
	}
	thingText := string(src[start.Offset:end.Offset])

	cLines, cChars := commentSpanMeasure(commentText)
	tLines, tChars := commentSpanMeasure(thingText)
	charLimit := max(commentSpanCharFloor, tChars)

	var msg strings.Builder
	if cLines > tLines {
		fmt.Fprintf(&msg, "\n  %d comment lines > %d code lines = %d lines too long", cLines, tLines, cLines-tLines)
	}
	if cChars > charLimit && !commentSpanOneSentence(commentText) {
		fmt.Fprintf(&msg, "\n %d comment chars > %d code chars = %d chars too long", cChars, charLimit, cChars-charLimit)
	}
	if msg.Len() == 0 {
		return commentSpanHit{}, false
	}
	return commentSpanHit{
		group:     g,
		line:      fset.Position(g.Pos()).Line,
		maxLines:  tLines,
		charLimit: charLimit,
		message:   "comment is longer than the code it documents." + msg.String(),
	}, true
}

// commentSpanText joins a comment group's non-directive lines, so a //go:build
// or //go:generate line inside an otherwise-prose group is never measured.
func commentSpanText(g *ast.CommentGroup) (string, bool) {
	var sb strings.Builder
	kept := false
	for _, c := range g.List {
		if _, isDirective := ast.ParseDirective(c.Slash, c.Text); isDirective {
			continue
		}
		if kept {
			sb.WriteByte('\n')
		}
		sb.WriteString(c.Text)
		kept = true
	}
	return sb.String(), kept
}

// commentSpanOneSentence mirrors slopfix's one-sentence rule: one sentence of at most
// the STE word cap, and no banner line, is never too long by characters.
func commentSpanOneSentence(text string) bool {
	var words []string
	for _, line := range strings.Split(text, "\n") {
		body := strings.TrimSpace(line)
		for _, marker := range []string{"//", "/*"} {
			body = strings.TrimPrefix(body, marker)
		}
		body = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), "*/"))
		if body == "" {
			continue
		}
		if strings.IndexFunc(body, unicode.IsLetter) < 0 {
			if strings.IndexFunc(body, unicode.IsDigit) < 0 {
				return false // a banner line
			}
			continue
		}
		words = append(words, body)
	}
	joined := strings.Join(words, " ")
	if joined == "" {
		return false
	}
	found := ste.Sentences(joined)
	return len(found) == 1 && ste.WordCount(found[0]) <= ste.SentenceWordCap
}

// commentSpanMeasure counts non-blank lines and non-whitespace chars in s, so
// indentation carries no cost. Used on both a comment and its code, so the
// counts are directly comparable.
func commentSpanMeasure(s string) (lines, chars int) {
	for _, line := range strings.Split(s, "\n") {
		hasContent := false
		for _, r := range line {
			if unicode.IsSpace(r) {
				continue
			}
			hasContent = true
			chars++
		}
		if hasContent {
			lines++
		}
	}
	return lines, chars
}
