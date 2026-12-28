package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/go-toolchain/src/runner"
	"github.com/wow-look-at-my/go-toolchain/src/summary"
)

// A repository root with no go.mod is a tree of modules. matrix has to walk it
// the way the default pipeline does, instead of tidying the root, finding no
// module, and dying on "no go.mod found".

// moduleTree writes one module per name into a fresh working directory. Each
// name in withMain gets a main package, so the module builds a binary; the
// rest are libraries.
func moduleTree(t *testing.T, names []string, withMain ...string) {
	t.Helper()
	dir := t.TempDir()
	old, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))
	t.Cleanup(func() { os.Chdir(old) })

	mains := set.Of(withMain...)
	for _, name := range names {
		require.NoError(t, os.MkdirAll(name, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(name, "go.mod"),
			[]byte("module example.com/"+name+"\n\ngo 1.21\n"), 0o600))
		body := "package " + name + "\n"
		if mains.Contains(name) {
			body = "package main\n\nfunc main() {}\n"
		}
		require.NoError(t, os.WriteFile(filepath.Join(name, name+".go"), []byte(body), 0o600))
	}
}

// matrixTestFlags pins the cosmo target, stubs its toolchain, and puts every
// package-level knob the run touches back afterwards.
func matrixTestFlags(t *testing.T) {
	t.Helper()
	stubForkToolchain(t)
	oldTargets, oldPlatforms, oldOutput := matrixTargets, cosmoPlatforms, outputDir
	oldParallel, oldBench := releaseParallel, noBenchmark
	oldAllowed, oldBuilt := libraryModulesAllowed, matrixBuiltBinaries
	matrixTargets = []string{"cosmo"}
	cosmoPlatforms = DefaultCosmoPlatforms
	outputDir = "dist"
	releaseParallel = 1
	noBenchmark = true
	t.Cleanup(func() {
		matrixTargets, cosmoPlatforms, outputDir = oldTargets, oldPlatforms, oldOutput
		releaseParallel, noBenchmark = oldParallel, oldBench
		libraryModulesAllowed, matrixBuiltBinaries = oldAllowed, oldBuilt
	})
}

// matrixMock passes every test and writes an APE for every build.
func matrixMock(t *testing.T) *runner.Mock {
	mock := newTestPassMock(0)
	origHandler := mock.Handler
	mock.Handler = func(cfg runner.Config) (runner.IProcess, error) {
		if isGoBuild(cfg) {
			writeBuildOutput(t, cfg, fakeAPE)
			return runner.MockProcess(nil, nil), nil
		}
		return origHandler(cfg)
	}
	return mock
}

// builtBinaries reports the file name of every build the run asked for.
func builtBinaries(mock *runner.Mock) []string {
	var built []string
	for _, call := range mock.Calls() {
		if !isGoBuild(call) {
			continue
		}
		for i, arg := range call.Args {
			if arg == "-o" && i+1 < len(call.Args) {
				built = append(built, strings.TrimPrefix(filepath.Base(call.Args[i+1]), ".tmp-"))
			}
		}
	}
	return built
}

func TestMatrixBuildsEveryModuleInTheTree(t *testing.T) {
	t.Serial()
	moduleTree(t, []string{"cli", "tool"}, "cli", "tool")
	matrixTestFlags(t)
	mock := matrixMock(t)

	require.NoError(t, runMatrixModules(mock))

	assert.ElementsMatch(t, []string{"cli", "tool"}, builtBinaries(mock))
	assert.Equal(t, 2, matrixBuiltBinaries)
}

// The action runs matrix, so this is the summary a reader of a CI run sees.
func TestMatrixSummaryListsEveryArtifactSize(t *testing.T) {
	t.Serial()
	moduleTree(t, []string{"cli", "tool"}, "cli", "tool")
	matrixTestFlags(t)
	builtArtifactSizes() // forget what earlier tests recorded

	var sd summary.SummaryData
	require.NoError(t, runMatrixModulesInto(matrixMock(t), &sd))

	var names []string
	for _, artifact := range sd.Artifacts {
		names = append(names, artifact.Name)
	}
	assert.ElementsMatch(t, []string{"cli", "tool"}, names)
}

// A library beside the module that ships the binary is the ordinary shape of
// such a tree. It compiles like any module, and the manifest leaves it out.
func TestMatrixPassesOverALibraryModule(t *testing.T) {
	t.Serial()
	moduleTree(t, []string{"cli", "reader"}, "cli")
	matrixTestFlags(t)
	mock := matrixMock(t)

	require.NoError(t, runMatrixModules(mock))

	assert.ElementsMatch(t, []string{"cli", "reader"}, builtBinaries(mock))
}

// The library module is still gated: only its build had nothing to do.
func TestMatrixStillTestsALibraryModule(t *testing.T) {
	t.Serial()
	moduleTree(t, []string{"cli", "reader"}, "cli")
	matrixTestFlags(t)
	mock := matrixMock(t)

	require.NoError(t, runMatrixModules(mock))

	var tested int
	for _, call := range mock.Calls() {
		if args, ok := goCommandArgs(call); ok && len(args) > 0 && args[0] == "test" {
			tested++
		}
	}
	assert.Equal(t, 2, tested, "both modules run their tests")
}

// The action runs matrix on every repository, so a tree of nothing but
// libraries passes. apeManifestEntries keeps each out of the publish.
func TestMatrixPassesATreeOfLibraries(t *testing.T) {
	t.Serial()
	moduleTree(t, []string{"reader", "writer"})
	matrixTestFlags(t)
	mock := matrixMock(t)

	require.NoError(t, runMatrixModules(mock))

	assert.ElementsMatch(t, []string{"reader", "writer"}, builtBinaries(mock))
}

// One module, at the root: a library repository passes the same way.
func TestMatrixPassesASingleLibraryModule(t *testing.T) {
	t.Serial()
	old, _ := os.Getwd()
	require.NoError(t, os.Chdir(t.TempDir()))
	t.Cleanup(func() { os.Chdir(old) })
	require.NoError(t, os.WriteFile("go.mod", []byte("module example.com/lib\n\ngo 1.21\n"), 0o600))
	require.NoError(t, os.WriteFile("lib.go", []byte("package lib\n"), 0o600))
	matrixTestFlags(t)

	require.NoError(t, runMatrixModules(matrixMock(t)))
}

func TestMatrixReturnsToTheDirectoryItStartedIn(t *testing.T) {
	t.Serial()
	moduleTree(t, []string{"cli"}, "cli")
	matrixTestFlags(t)
	before, err := os.Getwd()
	require.NoError(t, err)

	require.NoError(t, runMatrixModules(matrixMock(t)))

	after, err := os.Getwd()
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

// Nothing to build and no suites to run: the message names both, as the
// default pipeline's does, rather than blaming a missing go.mod alone.
func TestMatrixWithoutAModuleOrSuitesNamesBoth(t *testing.T) {
	t.Serial()
	old, _ := os.Getwd()
	require.NoError(t, os.Chdir(t.TempDir()))
	t.Cleanup(func() { os.Chdir(old) })
	matrixTestFlags(t)

	err := runMatrixModules(runner.NewMock())

	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "no go.mod and no dats/ suites found"), err.Error())
}
