// toolchainlabel.go holds compilerLine.

package buildcache

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// The store files each upload under a toolchain label, and keys this build's
// look-ahead on it. The go command this binary links labels its own uploads
// "<version> compile=<compiler ID>". The pipeline owns the cache for those go
// commands, so it must send the same label. The version of the pipeline
// alone stays the same when the compiler changes.

// compilerLine answers the line the linked compiler prints for -V=full. This
// executable is that compiler when its arguments name the tool.
var compilerLine = func() (string, error) {
	if testing.Testing() {
		// A test binary is no compiler, and it would run its tests again.
		return "", fmt.Errorf("a test binary links no compiler")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	out, err := exec.Command(exe, "tool", "compile", "-V=full").Output()
	if err != nil {
		return "", fmt.Errorf("%s tool compile -V=full: %w", exe, err)
	}
	return string(out), nil
}

// toolchainLabel answers the label of the compiler this binary links. A
// compiler that does not answer leaves the version of this binary. The
// warning says so: the store then cannot tell one compiler from the next.
func toolchainLabel() string {
	line, err := compilerLine()
	if err == nil {
		if label, ok := labelFromCompilerLine(line); ok {
			return label
		}
		err = fmt.Errorf("unexpected output %q", strings.TrimSpace(line))
	}
	if !testing.Testing() {
		cacheLog().Warn("the build cache label names no compiler: %v", err)
	}
	return runtime.Version()
}

// labelFromCompilerLine reads "compile version <version> ... buildID=<id>"
// and answers "<version> compile=<id>", with each publish stamp taken off
// the version. The ID is the content half of the build ID.
func labelFromCompilerLine(line string) (string, bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[0] != "compile" || fields[1] != "version" {
		return "", false
	}
	id, ok := strings.CutPrefix(fields[len(fields)-1], "buildID=")
	if !ok || id == "" {
		return "", false
	}
	if slash := strings.LastIndex(id, "/"); slash >= 0 {
		id = id[slash+1:]
	}
	return stripPublishStamps(fields[2]) + " compile=" + id, true
}

// stripPublishStamps removes every trailing ".r<run>" from version, as the go
// command does for its own label.
func stripPublishStamps(version string) string {
	for {
		dot := strings.LastIndex(version, ".r")
		if dot < 0 || dot+2 == len(version) {
			return version
		}
		for _, digit := range version[dot+2:] {
			if digit < '0' || digit > '9' {
				return version
			}
		}
		version = version[:dot]
	}
}
