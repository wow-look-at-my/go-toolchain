// CommentCuts repairs the comments CommentSpanAnalyzer reports, with slopfix's cut.

package vet

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wow-look-at-my/go-toolchain/src/logger"
	"github.com/wow-look-at-my/slopfix/commentfix"
)

// CommentCuts are the overlong comments of one file.
type CommentCuts struct {
	Filename string
	Hits     []commentSpanHit
}

// Warn spends one warning per hit. Every package variant walks the same file, so a line warns once.
func (c *CommentCuts) Warn() { warnCommentSpan(c.Filename, c.Hits) }

func warnCommentSpan(filename string, hits []commentSpanHit) {
	for _, hit := range hits {
		if _, dup := commentSpanWarned.LoadOrStore(fmt.Sprintf("%s:%d", filename, hit.line), true); dup {
			continue
		}
		logger.WarnFile(filename, "%s:%d: %s", filename, hit.line, hit.message)
	}
}

// Apply cuts every overlong comment of the file and writes it through ed. An
// editor that does not write gets the warnings instead, as does a hit no cut fits.
func (c *CommentCuts) Apply(ed Editor) (bool, error) {
	if !ed.Writes() {
		c.Warn()
		return false, nil
	}
	src, err := os.ReadFile(c.Filename)
	if err != nil {
		return false, err
	}
	want, remaining := cutOverlongComments(c.Filename, src)
	wrote, err := ed.Apply(c.Filename, want)
	if err != nil {
		return false, err
	}
	if wrote {
		logger.Output("   [%s] %s\n%s", commentfix.IDLength, c.Filename, commentfix.UnifiedDiff(c.Filename, string(src), string(want)))
		return true, nil
	}
	warnCommentSpan(c.Filename, remaining)
	return false, nil
}

// cutOverlongComments answers src with every overlong comment inside its
// budget, and the hits it could not cut. slopfix cuts first, on a sentence
// end. What it leaves is truncated to one line.
func cutOverlongComments(filename string, src []byte) ([]byte, []commentSpanHit) {
	text := src
	if fixed, changed := commentfix.FixLength(filename, string(src)); changed {
		text = []byte(fixed)
	}
	fset, hits, err := parseCommentSpanHits(filename, text)
	if err != nil {
		// The slopfix cut left a file that does not parse, so the truncation starts from src.
		text = src
		if fset, hits, err = parseCommentSpanHits(filename, text); err != nil {
			return src, nil
		}
	}
	if len(hits) == 0 {
		return text, nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].group.Pos() > hits[j].group.Pos() })
	for _, hit := range hits {
		start, end := fset.Position(hit.group.Pos()).Offset, fset.Position(hit.group.End()).Offset
		if short, ok := truncatedComment(text, start, hit); ok {
			text = append(append(append([]byte{}, text[:start]...), short...), text[end:]...)
		}
	}
	_, remaining, err := parseCommentSpanHits(filename, text)
	if err != nil {
		return src, nil
	}
	return text, remaining
}

func parseCommentSpanHits(filename string, src []byte) (*token.FileSet, []commentSpanHit, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return nil, nil, err
	}
	return fset, commentSpanHits(fset, file, src), nil
}

// truncatedComment answers the group of hit as one prose line inside its
// budget, with the group's directive lines after it.
func truncatedComment(src []byte, start int, hit commentSpanHit) (string, bool) {
	lineStart := strings.LastIndexByte(string(src[:start]), '\n') + 1
	indent := string(src[lineStart:start])
	trailing := strings.TrimSpace(indent) != ""

	var words, directives []string
	open, closer := "// ", ""
	for _, c := range hit.group.List {
		if _, isDirective := ast.ParseDirective(c.Slash, c.Text); isDirective {
			directives = append(directives, c.Text)
			continue
		}
		if strings.HasPrefix(c.Text, "/*") && len(words) == 0 {
			open, closer = "/* ", " */"
		}
		words = append(words, commentWords(c.Text)...)
	}
	// A directive needs a line of its own, and a comment after code has none to give.
	if len(words) == 0 || hit.maxLines < 1 || (trailing && len(directives) > 0) {
		return "", false
	}

	fits := func(line string) bool {
		_, chars := commentSpanMeasure(line)
		return chars <= hit.charLimit || commentSpanOneSentence(line)
	}
	line := open + strings.Join(words, " ") + closer
	for kept := len(words) - 1; !fits(line) && kept >= 1; kept-- {
		line = open + endSentence(strings.Join(words[:kept], " ")) + closer
	}
	if !fits(line) {
		_, markerChars := commentSpanMeasure(open + closer)
		line = open + firstRunes(words[0], hit.charLimit-markerChars) + closer
	}
	return strings.Join(append([]string{line}, directives...), "\n"+indent), true
}

// commentWords answers the prose words of one comment, without its markers.
func commentWords(text string) []string {
	if body, ok := strings.CutPrefix(text, "//"); ok {
		return strings.Fields(body)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
	var words []string
	for _, line := range strings.Split(body, "\n") {
		words = append(words, strings.Fields(strings.TrimLeft(strings.TrimSpace(line), "*"))...)
	}
	return words
}

// endSentence closes a cut sentence with a full stop.
func endSentence(s string) string {
	s = strings.TrimRightFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(",;:-(", r) })
	if s == "" || strings.ContainsRune(".!?", rune(s[len(s)-1])) {
		return s
	}
	return s + "."
}

func firstRunes(s string, n int) string {
	if n < 1 {
		n = 1
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
