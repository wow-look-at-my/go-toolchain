package cmd

import (
	"os"
	"strings"
	"testing"
)

// TestMain keeps every mock build off buildhost. A test of the release itself
// calls ensureReleaseEnv directly.
func TestMain(m *testing.M) {
	ensureReleaseEnvFunc = func(string) error { return nil }
	// A mock build asks no advisory list and no module origin. A test of either restores the real one.
	advisoryLookupFunc = func([]string) ([]advisory, error) { return nil, nil }
	latestVersionsFunc = reportNoUpdates
	// No test writes the dependency cache under the user's cache directory.
	cacheHome, err := os.MkdirTemp("", "go-toolchain-test-cache-")
	if err != nil {
		panic(err)
	}
	depsCacheDirFunc = func() (string, error) { return cacheHome, nil }
	os.Unsetenv(gosmoReleaseEnv)
	os.Unsetenv(gosmoReleaseRevisionEnv)
	code := m.Run()
	os.RemoveAll(cacheHome)
	os.Exit(code)
}

// reportNoUpdates answers every module asked about as reported with no update.
func reportNoUpdates(_ string, paths []string) (map[string]moduleAnswer, error) {
	answer := map[string]moduleAnswer{}
	for _, query := range paths {
		name, _, _ := strings.Cut(query, "@")
		answer[name] = moduleAnswer{}
	}
	return answer, nil
}
