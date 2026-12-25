package vet

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFixFileTestifyImports verifies the per-file rewrite flips the in-house
// fork back to upstream stretchr/testify (no module/network work involved).
func TestFixFileTestifyImports(t *testing.T) {
	t.Serial()
	dir := t.TempDir()
	content := `package example

import (
	"testing"

	"github.com/wow-look-at-my/testify/assert"
	"github.com/wow-look-at-my/testify/require"
)

func TestFoo(t *testing.T) {
	t.Serial()
	assert.True(t, true)
	require.True(t, true)
}
`
	filePath := filepath.Join(dir, "example_test.go")
	require.NoError(t, os.WriteFile(filePath, []byte(content), 0644))

	newSrc, changes, err := renderTestifyImports(filePath)
	require.NoError(t, err)
	assert.Len(t, changes, 2)

	s := string(newSrc)
	assert.Contains(t, s, `"github.com/stretchr/testify/assert"`)
	assert.Contains(t, s, `"github.com/stretchr/testify/require"`)
	assert.NotContains(t, s, `"github.com/wow-look-at-my/testify/assert"`)
	assert.NotContains(t, s, `"github.com/wow-look-at-my/testify/require"`)
}

// TestFixFileTestifyImports_AliasPreserved checks that an import alias survives
// the path rewrite (only the path string changes, not the local name).
func TestFixFileTestifyImports_AliasPreserved(t *testing.T) {
	t.Serial()
	dir := t.TempDir()
	content := `package example

import (
	"testing"

	tassert "github.com/wow-look-at-my/testify/assert"
)

func TestFoo(t *testing.T) {
	t.Serial()
	tassert.True(t, true)
}
`
	filePath := filepath.Join(dir, "example_test.go")
	require.NoError(t, os.WriteFile(filePath, []byte(content), 0644))

	newSrc, changes, err := renderTestifyImports(filePath)
	require.NoError(t, err)
	assert.Len(t, changes, 1)

	assert.Contains(t, string(newSrc), `tassert "github.com/stretchr/testify/assert"`)
}

// TestFixFileTestifyImports_NoChanges verifies a file already on upstream is
// left untouched.
func TestFixFileTestifyImports_NoChanges(t *testing.T) {
	t.Serial()
	dir := t.TempDir()
	content := `package example

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFoo(t *testing.T) {
	t.Serial()
	assert.True(t, true)
}
`
	filePath := filepath.Join(dir, "example_test.go")
	require.NoError(t, os.WriteFile(filePath, []byte(content), 0644))

	newSrc, changes, err := renderTestifyImports(filePath)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Nil(t, newSrc)
}

// TestFixTestifyImports_CheckModeRejectsFork is the CI-enforcement regression
// guard. In check mode (fix=false, the CI path) a file importing the fork must
// be reported as a hard error and must NOT be rewritten. This is the behavior
// that was missing — CI used to skip the migration entirely and pass green on
// the fork.
func TestFixTestifyImports_CheckModeRejectsFork(t *testing.T) {
	t.Serial()
	dir := t.TempDir()
	content := `package example

import (
	"testing"

	"github.com/wow-look-at-my/testify/assert"
)

func TestFoo(t *testing.T) {
	t.Serial()
	assert.True(t, true)
}
`
	filePath := filepath.Join(dir, "example_test.go")
	require.NoError(t, os.WriteFile(filePath, []byte(content), 0644))

	t.Chdir(dir)

	ed := NewEditor(false)
	wrote, err := FixTestifyImports(ed)
	require.NoError(t, err)
	assert.False(t, wrote)
	require.Error(t, ed.Err())
	assert.Contains(t, ed.Err().Error(), "example_test.go")
	assert.Contains(t, ed.Err().Error(), "wow-look-at-my/testify")

	// Check mode must not write: the fork import is still present, untouched.
	got, readErr := os.ReadFile(filePath)
	require.NoError(t, readErr)
	assert.Contains(t, string(got), "github.com/wow-look-at-my/testify/assert")
	assert.NotContains(t, string(got), "github.com/stretchr/testify/assert")
}

// TestFixTestifyImports_CheckModeCleanPasses verifies check mode is a quiet
// no-op (no error, nothing changed) when no file imports the fork.
func TestFixTestifyImports_CheckModeCleanPasses(t *testing.T) {
	t.Serial()
	dir := t.TempDir()
	content := `package example

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFoo(t *testing.T) {
	t.Serial()
	assert.True(t, true)
}
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "example_test.go"), []byte(content), 0644))

	t.Chdir(dir)

	ed := NewEditor(false)
	wrote, err := FixTestifyImports(ed)
	require.NoError(t, err)
	assert.False(t, wrote)
	require.NoError(t, ed.Err())
}

// TestFixTestifyImports_Orchestration exercises the full walk + module sync on a
// temp module: a fork import becomes upstream and go.mod ends up requiring
// stretchr/testify. The rewrite runs before any go mod tidy, so upstream
// testify is resolved via a local stub replace (no network needed).
func TestFixTestifyImports_Orchestration(t *testing.T) {
	t.Serial()
	stub, err := filepath.Abs(filepath.Join("testdata", "src", "testifystub"))
	require.NoError(t, err)

	dir := t.TempDir()
	gomodContent := "module example\n\ngo 1.21\n\nrequire github.com/stretchr/testify v1.9.0\n\nreplace github.com/stretchr/testify => " + stub + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomodContent), 0644))

	content := `package example

import (
	"testing"

	"github.com/wow-look-at-my/testify/assert"
)

func TestFoo(t *testing.T) {
	t.Serial()
	assert.True(t, true)
}
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "example_test.go"), []byte(content), 0644))

	t.Chdir(dir)

	wrote, err := FixTestifyImports(NewEditor(true))
	require.NoError(t, err)
	assert.True(t, wrote)

	src, _ := os.ReadFile(filepath.Join(dir, "example_test.go"))
	assert.Contains(t, string(src), `"github.com/stretchr/testify/assert"`)

	gomod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	assert.Contains(t, string(gomod), "github.com/stretchr/testify")
	assert.NotContains(t, string(gomod), "wow-look-at-my/testify")
}

// TestFixTestifyImports_MigratedModuleBuilds puts a module on the fork, runs the
// rewriter, and builds and vets the result on upstream testify. Local stubs
// stand in for both modules, so the test asks no network.
func TestFixTestifyImports_MigratedModuleBuilds(t *testing.T) {
	t.Serial()
	forkStub, err := filepath.Abs(filepath.Join("testdata", "src", "forkstub"))
	require.NoError(t, err)
	upstreamStub, err := filepath.Abs(filepath.Join("testdata", "src", "testifystub"))
	require.NoError(t, err)

	dir := t.TempDir()
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0644))
	}
	write("go.mod", "module migratedexample\n\ngo 1.21\n\n"+
		"require github.com/wow-look-at-my/testify v1.9.0\n\n"+
		"replace github.com/wow-look-at-my/testify => "+forkStub+"\n\n"+
		"replace github.com/stretchr/testify => "+upstreamStub+"\n")
	write("foo.go", "package migratedexample\n\n// Foo exists so the package has a non-test file to build.\nfunc Foo() int { return 1 }\n")
	write("foo_test.go", `package migratedexample

import (
	"testing"

	"github.com/wow-look-at-my/testify/assert"
)

func TestFoo(t *testing.T) {
	t.Serial()
	assert.Equal(t, 1, Foo())
}
`)

	t.Chdir(dir)

	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "go %v:\n%s", args, out)
	}
	run("mod", "tidy")

	wrote, err := FixTestifyImports(NewEditor(true))
	require.NoError(t, err)
	assert.True(t, wrote)

	src, _ := os.ReadFile(filepath.Join(dir, "foo_test.go"))
	assert.Contains(t, string(src), "github.com/stretchr/testify/assert")
	assert.NotContains(t, string(src), "wow-look-at-my/testify")
	gomod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	assert.Contains(t, string(gomod), "require github.com/stretchr/testify")
	assert.NotContains(t, string(gomod), "require github.com/wow-look-at-my/testify")

	run("build", "./...")
	run("vet", "./...")
}
