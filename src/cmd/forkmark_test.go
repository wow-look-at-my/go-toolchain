package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
)

const forkMarkLine = "godebug requires-go-toolchain=1 // upstream go cannot build this module: run go-toolchain\n"

func TestMarkForkModuleAddsTheLineUpstreamGoRefuses(t *testing.T) {
	root := writeOrgPinFiles(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n\nrequire github.com/pierrec/lz4/v4 v4.1.27\n",
	})

	require.NoError(t, markForkModule(root))

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	assert.Equal(t, "module example.com/m\n\ngo 1.27\n\nrequire github.com/pierrec/lz4/v4 v4.1.27\n\n"+forkMarkLine, string(data))
}

func TestMarkForkModuleLeavesAMarkedFileAsItIs(t *testing.T) {
	text := "module example.com/m\n\ngo   1.27\n\ngodebug requires-go-toolchain=1\n"
	root := writeOrgPinFiles(t, map[string]string{"go.mod": text})

	require.NoError(t, markForkModule(root))

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	assert.Equal(t, text, string(data), "a marked go.mod is not written again")
}

func TestMarkForkModuleSetsAnotherValueToOne(t *testing.T) {
	root := writeOrgPinFiles(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n\ngodebug requires-go-toolchain=0\n",
	})

	require.NoError(t, markForkModule(root))

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	file, err := modfile.Parse("go.mod", data, nil)
	require.NoError(t, err)
	require.Len(t, file.Godebug, 1)
	assert.Equal(t, "1", file.Godebug[0].Value)
}

func TestMarkForkModuleKeepsTheOtherGodebugLines(t *testing.T) {
	root := writeOrgPinFiles(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n\ngodebug panicnil=1\n",
	})

	require.NoError(t, markForkModule(root))

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "panicnil=1")
	assert.Contains(t, string(data), "requires-go-toolchain=1")
}

func TestMarkBuiltModuleLeavesThisPipelinesOwnGoModPlain(t *testing.T) {
	require.NoError(t, markBuiltModule())

	data, err := os.ReadFile(findGoMod())
	require.NoError(t, err)
	assert.NotContains(t, string(data), forkMarkKey, "the release that starts this build must load this go.mod")
}

func TestMarkForkModuleWithNoGoModDoesNothing(t *testing.T) {
	require.NoError(t, markForkModule(t.TempDir()))
}

func TestMarkForkModuleNamesAFileItCannotRead(t *testing.T) {
	root := writeOrgPinFiles(t, map[string]string{"go.mod": "module\n"})

	err := markForkModule(root)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "mark go.mod")
}
