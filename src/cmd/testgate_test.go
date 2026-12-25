package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/go-toolchain/src/runner"
)

// writeGoMod writes a module with a package directory and answers both.
func writeGoMod(t *testing.T, text string) (root, pkg string) {
	t.Helper()
	root = t.TempDir()
	pkg = filepath.Join(root, "a", "b")
	require.NoError(t, os.MkdirAll(pkg, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte(text), 0o644))
	return root, pkg
}

func TestLinkedGoRefusesTestInAMarkedModule(t *testing.T) {
	t.Setenv(runner.PipelineTestEnv, "")
	root, pkg := writeGoMod(t, "module example.com/m\n\ngo 1.27\n\n"+forkMarkLine)

	for _, args := range [][]string{
		{"-C", root, "test", "./..."},
		{"-C", pkg, "test", "-run", "TestX", "."},
		{"-C=" + root, "test"},
		{"--C=" + root, "test", "-c"},
	} {
		code, linked := RunLinkedGo(append([]string{"/tmp/link/go"}, args...))
		assert.True(t, linked, args)
		assert.Equal(t, 1, code, args)
		assert.ErrorContains(t, refuseGoTest(args), "run go-toolchain", args)
	}

	t.Chdir(pkg)
	assert.ErrorContains(t, refuseGoTest([]string{"test", "./..."}), "run go-toolchain")
}

func TestLinkedGoRunsWhatIsNotABareTest(t *testing.T) {
	t.Setenv(runner.PipelineTestEnv, "")
	marked, _ := writeGoMod(t, "module example.com/m\n\ngo 1.27\n\n"+forkMarkLine)
	plain, _ := writeGoMod(t, "module example.com/m\n\ngo 1.27\n")
	broken, _ := writeGoMod(t, "nonsense\n")

	for _, args := range [][]string{
		nil,
		{"-C"},
		{"-C", marked},
		{"-C", marked, "build", "./..."},
		{"-C", marked, "help", "test"},
		{"-C", plain, "test", "./..."},
		{"-C", broken, "test", "./..."},
	} {
		assert.NoError(t, refuseGoTest(args), args)
	}
}

func TestThePipelineRunsTestInAMarkedModule(t *testing.T) {
	root, _ := writeGoMod(t, "module example.com/m\n\ngo 1.27\n\n"+forkMarkLine)
	value, ok := runner.GoTest("test").Env.Get(runner.PipelineTestEnv)
	require.True(t, ok)
	t.Setenv(runner.PipelineTestEnv, value)
	assert.NoError(t, refuseGoTest([]string{"-C", root, "test", "./..."}))
}
