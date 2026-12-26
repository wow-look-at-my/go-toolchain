// refuseGoTest answers why the linked go command must not run args.

package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/wow-look-at-my/go-toolchain/src/runner"
)

// refuseGoTest answers an error when args ask for go test in a module with
// the fork mark and the pipeline did not start this command. A bare go test
// skips vet, the coverage gate and the dats suites.
func refuseGoTest(args []string) error {
	dir, command := goSubcommand(args)
	if command != "test" || os.Getenv(runner.PipelineTestEnv) != "" {
		return nil
	}
	path, marked, err := enclosingForkMark(dir)
	if err != nil {
		return err
	}
	if !marked {
		return nil
	}
	return fmt.Errorf("go test does not run in a module that go-toolchain builds (%s has godebug %s=1): run go-toolchain", path, forkMarkKey)
}

// goSubcommand answers the directory a go command line runs in and the name
// of its command. The go command takes -C only as its first flag.
func goSubcommand(args []string) (dir, command string) {
	dir = "."
	if len(args) == 0 {
		return dir, ""
	}
	name, value, joined := strings.Cut(args[0], "=")
	if name == "-C" || name == "--C" {
		args = args[1:]
		if !joined && len(args) > 0 {
			value, args = args[0], args[1:]
		}
		dir = value
	}
	if len(args) == 0 {
		return dir, ""
	}
	return dir, args[0]
}

// enclosingForkMark answers the go.mod that governs dir, and whether it has
// the fork mark. A go.mod that does not parse has none here: the go command
// reports what is wrong with it.
func enclosingForkMark(dir string) (string, bool, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", false, err
	}
	for {
		path := filepath.Join(dir, "go.mod")
		data, err := os.ReadFile(path)
		if err == nil {
			file, err := modfile.Parse(path, data, nil)
			return path, err == nil && hasForkMark(file), nil
		}
		if !os.IsNotExist(err) {
			return "", false, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false, nil
		}
		dir = parent
	}
}

// hasForkMark reports that a go.mod has the fork mark.
func hasForkMark(file *modfile.File) bool {
	for _, line := range file.Godebug {
		if line.Key == forkMarkKey && line.Value == "1" {
			return true
		}
	}
	return false
}
