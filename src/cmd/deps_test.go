package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShortenVersion(t *testing.T) {
	t.Serial()
	tests := []struct {
		version string
		want    string
	}{
		// Pseudo-versions get shortened to the hash's short prefix
		{"v0.0.0-20240101120000-abc123def456", "abc123d"},
		{"v1.2.3-0.20240101120000-1234567890ab", "1234567"},

		// Regular versions pass through unchanged
		{"v1.0.0", "v1.0.0"},
		{"v2.3.4", "v2.3.4"},

		// A hash already shorter than that prefix stays as-is
		{"v0.0.0-20240101-abc", "abc"},
	}

	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			got := shortenVersion(tt.version)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestWaitForOutdatedDeps_Nil(t *testing.T) {
	t.Serial()
	// Should not panic with nil DepChecker
	WaitForOutdatedDeps(nil)
}

func TestDepChecker_Progress(t *testing.T) {
	t.Serial()
	dc := &DepChecker{
		checked: 5,
		total:   10,
	}
	checked, total := dc.Progress()
	assert.False(t, checked != 5 || total != 10)
}

func TestDepChecker_Done(t *testing.T) {
	t.Serial()
	dc := &DepChecker{done: false}
	assert.False(t, dc.Done())
	dc.done = true
	assert.True(t, dc.Done())
}

func TestDepChecker_Cancel(t *testing.T) {
	t.Serial()
	dc := &DepChecker{}
	assert.False(t, dc.canceled)
	dc.Cancel()
	assert.True(t, dc.canceled)
}

func TestCheckOutdatedDeps(t *testing.T) {
	t.Serial()
	// Cancel immediately rather than waiting: live checks need network access and can time out.
	root, _ := outdatedFixture(t, nil, nil)
	dc := CheckOutdatedDeps(root, nil)
	assert.NotNil(t, dc)
	dc.Cancel()
	<-dc.doneCh
	assert.True(t, dc.Done())
}

func TestOpenDepsCache(t *testing.T) {
	t.Serial()
	c, err := openDepsCache()
	require.Nil(t, err)
	defer c.close()

	// Verify the backing store works with a store+lookup round-trip
	c.store("test/module", "v1.0.0", "", 12345)

	update, checkedAt, found := c.lookup("test/module", "v1.0.0")
	assert.True(t, found)
	assert.Equal(t, "", update)
	assert.Equal(t, int64(12345), checkedAt)
}

func TestListDirectDeps(t *testing.T) {
	t.Serial()
	// This runs in a real Go module, so it should return deps
	deps, err := listDirectDeps(moduleRoot())
	require.Nil(t, err)
	// We should have at least some deps (cobra, testify, etc.)
	assert.NotEqual(t, 0, len(deps))

	// Check that we got expected deps
	found := false
	for _, d := range deps {
		if d.Path == "github.com/spf13/cobra" {
			found = true
			break
		}
	}
	assert.True(t, found)
}

func TestDepChecker_WaitWithProgress_AlreadyDone(t *testing.T) {
	t.Serial()
	// Create a DepChecker that's already done
	dc := &DepChecker{
		doneCh: make(chan struct{}),
		done:   true,
		results: []OutdatedDep{
			{Path: "test/pkg", Version: "v0.0.0-20240101-abc123def456", Update: "v1.0.0"},
		},
	}
	close(dc.doneCh)

	result := dc.WaitWithProgress()
	assert.Equal(t, 1, len(result))
}

func TestDepChecker_run_Canceled(t *testing.T) {
	t.Serial()
	dc := &DepChecker{
		doneCh:   make(chan struct{}),
		canceled: true, // pre-cancel
	}

	// Run should exit early due to cancellation
	dc.run()

	assert.True(t, dc.done)
}

func TestDepChecker_WaitWithProgress_Nil(t *testing.T) {
	t.Serial()
	var dc *DepChecker
	result := dc.WaitWithProgress()
	assert.Nil(t, result)
}

func TestOpenDepsCache_CreatesDir(t *testing.T) {
	t.Serial()
	// This test verifies openDepsCache works when the cache dir needs creation
	c, err := openDepsCache()
	require.Nil(t, err)
	c.close()
}

func TestDepChecker_run_DBOpenError(t *testing.T) {
	t.Serial()
	// Test when we can't open the DB (by using a bad HOME env)
	blocker := filepath.Join(t.TempDir(), "a-file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o644))
	old := depsCacheDirFunc
	depsCacheDirFunc = func() (string, error) { return blocker, nil }
	defer func() { depsCacheDirFunc = old }()

	dc := &DepChecker{
		doneCh: make(chan struct{}),
	}
	dc.run()

	// Should complete (done=true) with an error
	assert.True(t, dc.done)
	assert.Error(t, dc.err, "a cache directory that cannot be made is the check's error")
}
