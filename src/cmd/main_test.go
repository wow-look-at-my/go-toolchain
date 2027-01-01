package cmd

import (
	"os"
	"testing"
)

// TestMain keeps every mock build off buildhost. A test of the release itself
// calls ensureReleaseEnv directly.
func TestMain(m *testing.M) {
	ensureReleaseEnvFunc = func(string) error { return nil }
	// A mock build asks no advisory list and no module origin. A test of either restores the real one.
	advisoryLookupFunc = func([]string) ([]advisory, error) { return nil, nil }
	latestVersionsFunc = func(string, []string) (map[string]string, error) { return nil, nil }
	os.Unsetenv(gosmoReleaseEnv)
	os.Unsetenv(gosmoReleaseRevisionEnv)
	os.Exit(m.Run())
}
