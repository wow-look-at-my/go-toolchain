// forkMarkKey is the go.mod godebug key that only the fork's go command accepts.

package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"

	"github.com/wow-look-at-my/go-toolchain/src/gomod"
	"github.com/wow-look-at-my/go-toolchain/src/logger"
)

// forkMarkKey is the go.mod godebug key that only the fork's go command accepts.
const forkMarkKey = "requires-go-toolchain"

// forkMarkNote is the comment on the marked line, for the reader that an upstream go error sends to it.
const forkMarkNote = "// upstream go cannot build this module: run go-toolchain"

// markBuiltModule marks the module this run builds.
func markBuiltModule() error {
	root := moduleRoot()
	if gomod.ReadModulePath(root) == ownModulePath {
		return nil
	}
	return markForkModule(root)
}

// markForkModule writes the fork mark into the go.mod under root when it is
// not there, and says so.
func markForkModule(root string) error {
	path := filepath.Join(root, "go.mod")
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	marked, changed, err := withForkMark(path, data)
	if err != nil || !changed {
		return err
	}
	if err := os.WriteFile(path, marked, info.Mode().Perm()); err != nil {
		return fmt.Errorf("mark go.mod: %w", err)
	}
	logger.Output("⇒ go.mod: added godebug %s=1, which upstream go refuses", forkMarkKey)
	return nil
}

// withForkMark answers the go.mod text with the fork mark set to a set
// limit, and whether that differs from data.
func withForkMark(name string, data []byte) ([]byte, bool, error) {
	file, err := modfile.Parse(name, data, nil)
	if err != nil {
		return nil, false, fmt.Errorf("mark go.mod: %w", err)
	}
	for _, line := range file.Godebug {
		if line.Key == forkMarkKey && line.Value == "1" {
			return data, false, nil
		}
	}
	if err := file.AddGodebug(forkMarkKey, "1"); err != nil {
		return nil, false, fmt.Errorf("mark go.mod: %w", err)
	}
	for _, line := range file.Godebug {
		if line.Key == forkMarkKey && len(line.Syntax.Suffix) == 0 {
			line.Syntax.Suffix = []modfile.Comment{{Token: forkMarkNote, Suffix: true}}
		}
	}
	file.Cleanup()
	marked, err := file.Format()
	if err != nil {
		return nil, false, fmt.Errorf("mark go.mod: %w", err)
	}
	return marked, true, nil
}
