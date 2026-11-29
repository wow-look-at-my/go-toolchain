package vet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/go-toolchain/src/logger"
)

// cutFixture writes src to a file and answers its cuts, as the analyzer reports them.
func cutFixture(t *testing.T, src string) *CommentCuts {
	t.Helper()
	t.Serial()
	resetCommentSpanWarnings()
	logger.ResetWarnCount()
	t.Cleanup(logger.ResetWarnCount)
	path := filepath.Join(t.TempDir(), "fixture.go")
	require.NoError(t, os.WriteFile(path, []byte(src), 0o644))
	_, hits, err := parseCommentSpanHits(path, []byte(src))
	require.NoError(t, err)
	require.NotEmpty(t, hits, "the fixture must hold an overlong comment")
	return &CommentCuts{Filename: path, Hits: hits}
}

// applyCut runs the fix editor over the fixture and answers the file it left.
func applyCut(t *testing.T, src string) string {
	t.Helper()
	cuts := cutFixture(t, src)
	wrote, err := cuts.Apply(NewEditor(true))
	require.NoError(t, err)
	require.True(t, wrote, "the fix editor writes the cut")
	got, err := os.ReadFile(cuts.Filename)
	require.NoError(t, err)
	_, hits, err := parseCommentSpanHits(cuts.Filename, got)
	require.NoError(t, err, "the cut file still parses:\n%s", got)
	assert.Empty(t, hits, "no comment is overlong after the cut:\n%s", got)
	assert.Empty(t, logger.EmittedWarnings(), "a repaired comment spends no warning")
	return string(got)
}

func TestCommentCutKeepsTheOpeningSentence(t *testing.T) {
	const src = `package p

// beta is the second value. The loader reads it after alpha. The
// workers read it on every pass. Nothing writes it after startup.
var beta = 2
`
	got := applyCut(t, src)
	assert.Contains(t, got, "// beta is the second value.")
	assert.Contains(t, got, "var beta = 2")
}

func TestCommentCutJoinsOneSentenceOverManyLines(t *testing.T) {
	const src = `package p

// alpha holds the value the loader reads from the file on
// the disk when the process starts
// and no worker runs.
var alpha = 1
`
	got := applyCut(t, src)
	assert.Contains(t, got, "// alpha holds the value")
	assert.Equal(t, 1, strings.Count(got, "//"), "the comment is one line:\n%s", got)
}

func TestCommentCutTruncatesWhatNoSentenceCutFits(t *testing.T) {
	long := strings.Repeat("word ", 80)
	src := "package p\n\nfunc f() {\n\t// " + long + "\n\tx := 1\n\t_ = x\n}\n"
	got := applyCut(t, src)
	assert.Contains(t, got, "word word")
	assert.Contains(t, got, "\tx := 1")
}

// truncateFixture answers the fixture's first overlong comment as truncatedComment writes it.
func truncateFixture(t *testing.T, src string) string {
	t.Helper()
	fset, hits, err := parseCommentSpanHits("fixture.go", []byte(src))
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	got, ok := truncatedComment([]byte(src), fset.Position(hits[0].group.Pos()).Offset, hits[0])
	require.True(t, ok)
	return got
}

func TestTruncatedCommentIsOneLineInsideTheBudget(t *testing.T) {
	src := "package p\n\nfunc f() {\n\t// " + strings.Repeat("One two. ", 40) + "\n\t// more, here\n\tx := 1\n\t_ = x\n}\n"
	got := truncateFixture(t, src)
	assert.NotContains(t, got, "\n")
	assert.True(t, strings.HasPrefix(got, "// One two. One two."), got)
	assert.True(t, strings.HasSuffix(got, "."), got)
	_, chars := commentSpanMeasure(got)
	assert.LessOrEqual(t, chars, commentSpanCharFloor)
}

func TestTruncatedCommentKeepsBlockMarkersAndDirectives(t *testing.T) {
	block := truncateFixture(t, "package p\n\n/*\n * "+strings.Repeat("One two. ", 40)+"\n */\nvar x = 1\n")
	assert.True(t, strings.HasPrefix(block, "/* One two."), block)
	assert.True(t, strings.HasSuffix(block, " */"), block)

	line := truncateFixture(t, "package p\n\n// "+strings.Repeat("One two. ", 40)+"\n//\n//go:noinline\nfunc f() {}\n")
	assert.True(t, strings.HasSuffix(line, "\n//go:noinline"), line)
}
func TestCommentCutTruncatesABlockComment(t *testing.T) {
	long := strings.Repeat("word ", 80)
	src := "package p\n\n/*\n * " + long + "\n * " + long + "\n */\nvar x = 1\n"
	got := applyCut(t, src)
	assert.Contains(t, got, "word word")
	assert.Contains(t, got, "*/\nvar x = 1")
}

func TestCommentCutKeepsADirective(t *testing.T) {
	long := strings.Repeat("word ", 80)
	src := "package p\n\n// " + long + "\n//\n//go:noinline\nfunc f() {}\n"
	got := applyCut(t, src)
	assert.Contains(t, got, "\n//go:noinline\nfunc f() {}")
}

// The whole vet run repairs the comment and spends no warning on it, in a
// file with uncommitted changes too.
func TestVetCutsAnOverlongCommentAndWarnsNothing(t *testing.T) {
	t.Serial()
	logger.ResetWarnCount()
	t.Cleanup(logger.ResetWarnCount)
	dir := t.TempDir()
	const code = `package main

func main() {
	// The loop reads each value from the input. It adds
	// the value to the total. It then checks the total against the
	// limit that the caller set, and stops the loop when it is over it.
	run()
}

func run() {}
`
	path := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(path, []byte("package main\n\nfunc main() { run() }\n\nfunc run() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module testmod\n\ngo 1.21\n"), 0o644))
	t.Chdir(dir)
	initGitRepo(t, dir)
	require.NoError(t, os.WriteFile(path, []byte(code), 0o644))

	changed, err := vetSemantic("./...", NewEditor(true), nil)
	require.NoError(t, err)
	assert.True(t, changed)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	_, hits, err := parseCommentSpanHits(path, got)
	require.NoError(t, err)
	assert.Empty(t, hits, "the comment fits its code after the run:\n%s", got)
	assert.Contains(t, string(got), "// The loop reads each value from the input.")
	for _, w := range logger.EmittedWarnings() {
		assert.NotContains(t, w.Message, "comment is longer than the code")
	}
}

func TestCommentCutWarnsWhereTheEditorDoesNotWrite(t *testing.T) {
	const src = `package p

// line one. Line two is here.
// line three.
const x = 1
`
	cuts := cutFixture(t, src)
	wrote, err := cuts.Apply(NewEditor(false))
	require.NoError(t, err)
	assert.False(t, wrote)
	got, err := os.ReadFile(cuts.Filename)
	require.NoError(t, err)
	assert.Equal(t, src, string(got), "a check editor leaves the file alone")
	require.Len(t, logger.EmittedWarnings(), 1)
}

func TestCommentCutIsStableOnASecondPass(t *testing.T) {
	const src = `package p

// line one. Line two is here.
// line three.
const x = 1
`
	got := applyCut(t, src)
	again, remaining := cutOverlongComments("fixture.go", []byte(got))
	assert.Equal(t, got, string(again))
	assert.Empty(t, remaining)
}
