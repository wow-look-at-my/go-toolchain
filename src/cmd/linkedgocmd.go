// linkedGoOutputFunc runs the go command this binary links and answers what it printed, as a seam.

package cmd

import (
	"fmt"
	"os/exec"
	"strings"
)

// linkedGoOutputFunc runs the go command this binary links and answers what it printed, as a seam.
var linkedGoOutputFunc = linkedGoOutput

// linkedGoOutput starts the go link to this executable in dir. It never looks
// a go command up on PATH: with no link set up it fails.
func linkedGoOutput(dir string, args ...string) ([]byte, error) {
	if len(activeGoCmd) == 0 {
		return nil, fmt.Errorf("no go command is set up for this run: EnsureGoVersion has to run first")
	}
	argv := append(append([]string{}, activeGoCmd[1:]...), args...)
	cmd := exec.Command(activeGoCmd[0], argv...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("go %s: %w", strings.Join(args, " "), withChildStderr(err))
	}
	return out, nil
}
