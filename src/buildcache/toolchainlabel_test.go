package buildcache

import (
	"errors"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The label is the one the linked go command sends: the version without a
// publish stamp, and the compiler ID.
func TestLabelFromCompilerLine(t *testing.T) {
	for line, want := range map[string]string{
		"compile version go1.27.0-cosmo.r999 buildID=lLIMj2AImW7yq1EywbdR\n":       "go1.27.0-cosmo compile=lLIMj2AImW7yq1EywbdR",
		"compile version go1.27.0-cosmo.r999.r4088 buildID=abc\n":                  "go1.27.0-cosmo compile=abc",
		"compile version go1.27.0-cosmo X:loopvar buildID=action/main/x/content\n": "go1.27.0-cosmo compile=content",
	} {
		got, ok := labelFromCompilerLine(line)
		assert.True(t, ok, line)
		assert.Equal(t, want, got, line)
	}
}

// A line that names no compiler ID gives no label. A label without the ID is
// the same for every compiler.
func TestLabelFromCompilerLineRefusesALineWithNoID(t *testing.T) {
	for _, line := range []string{
		"",
		"compile version go1.27.0",
		"compile version go1.27.0-cosmo buildID=",
		"link version go1.27.0-cosmo buildID=abc",
	} {
		_, ok := labelFromCompilerLine(line)
		assert.False(t, ok, line)
	}
}

func TestToolchainLabelReadsTheLinkedCompiler(t *testing.T) {
	t.Serial()
	saved := compilerLine
	defer func() { compilerLine = saved }()

	compilerLine = func() (string, error) {
		return "compile version go1.27.0-cosmo.r999 buildID=newcompiler\n", nil
	}
	assert.Equal(t, "go1.27.0-cosmo compile=newcompiler", toolchainLabel())

	compilerLine = func() (string, error) { return "", errors.New("no compiler") }
	assert.Equal(t, runtime.Version(), toolchainLabel())
}
