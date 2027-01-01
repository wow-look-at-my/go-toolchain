package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/go-toolchain/src/logger"
	"github.com/wow-look-at-my/go-toolchain/src/runner"
	"github.com/wow-look-at-my/go-toolchain/src/summary"
)

const (
	pipelineVulnModule = "github.com/acme-fixture/vuln"
	pipelineOldModule  = "github.com/acme-fixture/old"
	pipelineOldWarning = "outdated dependency: github.com/acme-fixture/old is required at v1.0.0, and the newest version is v1.9.0"
)

// depRuleCalls counts what the pipeline asked each dependency rule.
type depRuleCalls struct {
	advisory int
	latest   int
}

// stubDepRules answers both dependency rules for the fixture modules: an
// advisory covers the vulnerable one below its patched version. The one has
// a newer version. It counts each lookup the pipeline makes.
func stubDepRules(t *testing.T) *depRuleCalls {
	t.Helper()
	calls := &depRuleCalls{}
	cacheHome := t.TempDir()
	oldDir, oldAdvisory, oldLatest := depsCacheDirFunc, advisoryLookupFunc, latestVersionsFunc
	depsCacheDirFunc = func() (string, error) { return cacheHome, nil }
	advisoryLookupFunc = func([]string) ([]advisory, error) {
		calls.advisory++
		return []advisory{{ID: "GHSA-pipe", Module: pipelineVulnModule, Range: "< 1.2.0", Patched: "1.2.0"}}, nil
	}
	latestVersionsFunc = func(_ string, queries []string) (map[string]moduleAnswer, error) {
		calls.latest++
		reported := map[string]moduleAnswer{}
		for _, query := range queries {
			name, _, _ := strings.Cut(query, "@")
			reported[name] = moduleAnswer{}
		}
		if _, asked := reported[pipelineOldModule]; asked {
			reported[pipelineOldModule] = moduleAnswer{Update: "v1.9.0"}
		}
		return reported, nil
	}
	t.Cleanup(func() {
		depsCacheDirFunc, advisoryLookupFunc, latestVersionsFunc = oldDir, oldAdvisory, oldLatest
	})
	logger.ResetWarnCount()
	t.Cleanup(logger.ResetWarnCount)
	return calls
}

// requireFixtureModules adds the fixture requires to the go.mod in the current directory.
func requireFixtureModules(t *testing.T, modules ...string) {
	t.Helper()
	data, err := os.ReadFile("go.mod")
	require.NoError(t, err)
	text := string(data) + "\nrequire (\n"
	for _, module := range modules {
		text += "\t" + module + " v1.0.0\n"
	}
	text += ")\n"
	require.NoError(t, os.WriteFile("go.mod", []byte(text), 0o644))
}

// markFixtureModule writes the fork mark into the go.mod in the current
// directory, which is the line a module under this pipeline has committed
// (docs/FORK-MARK.md).
func markFixtureModule(t *testing.T) {
	t.Helper()
	text := goModText(t) + "\ngodebug " + forkMarkKey + "=1 " + forkMarkNote + "\n"
	require.NoError(t, os.WriteFile("go.mod", []byte(text), 0o644))
}

func goModText(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("go.mod")
	require.NoError(t, err)
	return string(data)
}

// testPassMockCounting is newTestPassMock, and counts the test runs it served.
func testPassMockCounting() (*runner.Mock, *int) {
	mock := newTestPassMock(0)
	tests := new(int)
	inner := mock.Handler
	mock.Handler = func(cfg runner.Config) (runner.IProcess, error) {
		if cfg.IsCmd("go", "test") {
			*tests++
		}
		return inner(cfg)
	}
	return mock, tests
}

// rootPipelineFixture is a mock project in a directory of its own, with its build output there too.
func rootPipelineFixture(t *testing.T, modules ...string) *depRuleCalls {
	t.Helper()
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)
	setupMockProject(t)
	requireFixtureModules(t, modules...)
	oldOutput, oldUnchanged := outputDir, treeUnchanged
	outputDir = tmpDir
	t.Cleanup(func() { outputDir, treeUnchanged = oldOutput, oldUnchanged })
	return stubDepRules(t)
}

func TestTheRootPipelineRunsBothDependencyRules(t *testing.T) {
	t.Serial()
	calls := rootPipelineFixture(t, pipelineOldModule, pipelineVulnModule)
	treeUnchanged = false
	mock, tests := testPassMockCounting()

	require.NoError(t, runWithRunner(mock, nil))

	assert.Contains(t, goModText(t), pipelineVulnModule+" v1.2.0", "the advisory rule raised the covered require")
	assert.Equal(t, 1, calls.advisory, "the advisory list is asked a single time in a run")
	assert.Equal(t, 1, calls.latest, "the outdated check runs a single time in a run")
	assert.Contains(t, warningTexts(), pipelineOldWarning)
	assert.NotContains(t, warningTexts(), "outdated dependency: "+pipelineVulnModule, "a module the run raised is not also warned about")
	assert.Equal(t, 1, *tests)
}

func TestAnUnchangedTreeWithANewlyCoveredDependencyIsRaisedAndTested(t *testing.T) {
	t.Serial()
	calls := rootPipelineFixture(t, pipelineOldModule, pipelineVulnModule)
	treeUnchanged = true
	mock, tests := testPassMockCounting()

	require.NoError(t, runWithRunner(mock, nil))

	assert.Contains(t, goModText(t), pipelineVulnModule+" v1.2.0")
	assert.False(t, treeUnchanged, "a raised go.mod is not the tree the last green run answered for")
	assert.Equal(t, 1, *tests, "the tests run on the raised go.mod")
	assert.Equal(t, 1, calls.advisory)
	assert.Equal(t, 1, calls.latest)
	assert.Contains(t, warningTexts(), pipelineOldWarning)
}

func TestAnUnchangedTreeWithAnOutdatedDependencyWarnsAndSkipsTheTests(t *testing.T) {
	t.Serial()
	calls := rootPipelineFixture(t, pipelineOldModule)
	treeUnchanged = true
	mock, tests := testPassMockCounting()

	require.NoError(t, runWithRunner(mock, nil))

	assert.True(t, treeUnchanged, "nothing was raised, so the tree is still the one the last green run answered for")
	assert.Equal(t, 0, *tests, "the unchanged tree skips the tests")
	assert.Equal(t, 1, calls.advisory, "the advisory list is asked on the unchanged tree too")
	assert.Equal(t, 1, calls.latest)
	assert.Contains(t, warningTexts(), pipelineOldWarning)
}

func TestAnUnchangedTreeWithAnOutdatedDependencyOfTheSameOwnerLeavesGoModAsItIs(t *testing.T) {
	t.Serial()
	calls := rootPipelineFixture(t)
	require.NoError(t, os.WriteFile("go.mod", []byte("module github.com/acme-fixture/app\n\ngo 1.21\n"), 0o644))
	requireFixtureModules(t, pipelineOldModule)
	markFixtureModule(t)
	before := goModText(t)
	linked := stubLinkedGo(t, "")
	treeUnchanged = true
	mock, tests := testPassMockCounting()

	require.NoError(t, runWithRunner(mock, nil))

	assert.Equal(t, before, goModText(t), "the module arrives marked, and no rule rewrote it, so the tree is the one the last green run tested")
	assert.Empty(t, *linked, "the outdated check starts no go command that raises a dependency")
	assert.True(t, treeUnchanged)
	assert.Equal(t, 0, *tests)
	assert.Equal(t, 1, calls.latest)
	assert.Contains(t, warningTexts(), pipelineOldWarning)
}

func TestTheRootPipelineSkipsTheOutdatedCheckUnderJSON(t *testing.T) {
	t.Serial()
	calls := rootPipelineFixture(t, pipelineOldModule, pipelineVulnModule)
	treeUnchanged = false
	jsonOutput = true
	defer func() { jsonOutput = false }()
	mock, _ := testPassMockCounting()

	require.NoError(t, runWithRunner(mock, nil))

	assert.Contains(t, goModText(t), pipelineVulnModule+" v1.2.0", "the advisory rule runs under --json")
	assert.Equal(t, 1, calls.advisory)
	assert.Equal(t, 0, calls.latest, "the outdated check does not run under --json")
}

func TestTheMatrixPipelineRunsBothDependencyRules(t *testing.T) {
	t.Serial()
	fakeGoroot, _ := setupCosmoMatrixTest(t, []string{"wasm/js"})
	stubVetPhase(t)
	requireFixtureModules(t, pipelineOldModule, pipelineVulnModule)
	calls := stubDepRules(t)
	mock, _ := testPassMockCounting()
	inner := mock.Handler
	mock.Handler = func(cfg runner.Config) (runner.IProcess, error) {
		if isForkBuild(cfg, fakeGoroot) {
			writeBuildOutput(t, cfg, "WASM")
			return runner.MockProcess(nil, nil), nil
		}
		return inner(cfg)
	}

	var sd summary.SummaryData
	require.NoError(t, runReleaseInto(mock, &sd))

	assert.Contains(t, goModText(t), pipelineVulnModule+" v1.2.0")
	assert.Equal(t, 1, calls.advisory)
	assert.Equal(t, 1, calls.latest)
	assert.Contains(t, warningTexts(), pipelineOldWarning)
}
