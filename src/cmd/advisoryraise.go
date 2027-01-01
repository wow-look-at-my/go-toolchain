// raisedByAdvisory holds the modules this process raised past an advisory.

package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/go-toolchain/src/logger"
)

// raisedByAdvisory holds the modules this process raised past an advisory. The outdated check leaves them alone.
var raisedByAdvisory = set.New[string]()

// advisoriesChecked holds each go.mod text this process has asked about.
var advisoriesChecked = set.New[string]()

// raiseVulnerableDeps raises every module the go.mod under root requires at a
// version a published advisory covers, to the lowest version no patched
// advisory covers. It rewrites the require line and nothing else: the go mod
// tidy that follows resolves the raise and writes go.sum.
func raiseVulnerableDeps(root string) error {
	path, err := filepath.Abs(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}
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
	if advisoriesChecked.Contains(path + "\x00" + string(data)) {
		return nil
	}
	file, err := modfile.Parse(path, data, nil)
	if err != nil {
		return fmt.Errorf("advisories: %w", err)
	}
	candidates := advisoryCandidates(file)
	if len(candidates) == 0 {
		return nil
	}
	// Each entry names a module at its required version, so the list answers only the advisories that cover it there.
	affects := make([]string, 0, len(candidates))
	for _, subject := range candidates {
		version := strings.TrimSuffix(strings.TrimPrefix(subject.Mod.Version, "v"), "+incompatible")
		affects = append(affects, subject.Mod.Path+"@"+version)
	}
	advs, err := advisoryLookupFunc(affects)
	if err != nil {
		return advisoryLookupFailed(err)
	}
	plans, err := planRaises(candidates, advs)
	if err != nil {
		return fmt.Errorf("advisories: %w", err)
	}
	raised, err := applyRaises(file, plans)
	if err != nil {
		return err
	}
	advisoriesChecked.Add(path + "\x00" + string(data))
	if !raised {
		return nil
	}
	text, err := file.Format()
	if err != nil {
		return fmt.Errorf("advisories: %w", err)
	}
	if err := os.WriteFile(path, text, info.Mode().Perm()); err != nil {
		return fmt.Errorf("advisories: %w", err)
	}
	advisoriesChecked.Add(path + "\x00" + string(text))
	return nil
}

// raisedVulnerableDeps is raiseVulnerableDeps, and reports whether it rewrote
// the go.mod under root.
func raisedVulnerableDeps(root string) (bool, error) {
	path := filepath.Join(root, "go.mod")
	before, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := raiseVulnerableDeps(root); err != nil {
		return false, err
	}
	after, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	return !bytes.Equal(before, after), nil
}

// advisoryLookupFailed fails the run where a failed snapshot submission fails
// it, and warns everywhere else.
func advisoryLookupFailed(err error) error {
	if inSnapshotRun() {
		return fmt.Errorf("advisory lookup failed: %w", err)
	}
	logger.Warn("⇒ advisory lookup failed, so no dependency was checked against published advisories: %v", err)
	return nil
}

// advisorySubject is a module version the build compiles for a require line.
type advisorySubject struct {
	Mod module.Version
	// ReplaceLine is the go.mod line of the replace whose target Mod is, zero for the required module itself.
	ReplaceLine int
}

// advisoryCandidates answers what the advisories are asked about: for each
// require line, the module version the build compiles for it (builtModule).
func advisoryCandidates(file *modfile.File) []advisorySubject {
	var candidates []advisorySubject
	for _, req := range file.Require {
		built, replaceLine, ok := builtModule(file, req)
		if !ok {
			continue
		}
		candidates = append(candidates, advisorySubject{Mod: built, ReplaceLine: replaceLine})
	}
	return candidates
}

// planRaises plans each candidate against the advisories.
func planRaises(candidates []advisorySubject, advs []advisory) ([]raisePlan, error) {
	var plans []raisePlan
	for _, subject := range candidates {
		plan, err := planRaise(subject.Mod.Path, subject.Mod.Version, advs)
		if err != nil {
			return nil, err
		}
		if plan.To == "" && len(plan.Unfixed) == 0 {
			continue
		}
		plan.ReplaceLine = subject.ReplaceLine
		plans = append(plans, plan)
	}
	return plans, nil
}

// warnCoveredReplacement names a replace whose target an advisory covers. The
// run raises require lines only, so the replace line stays as it is.
func warnCoveredReplacement(plan raisePlan) {
	covering := strings.Join(append(append([]string{}, plan.Fixed...), plan.Unfixed...), ", ")
	if plan.To == "" {
		logger.Warn("⇒ advisories: the replace on go.mod line %d builds %s %s, which %s covers, and no advisory names a patched version it can move to", plan.ReplaceLine, plan.Module, plan.From, covering)
		return
	}
	logger.Warn("⇒ advisories: the replace on go.mod line %d builds %s %s, which %s covers; the lowest version no advisory covers is %s", plan.ReplaceLine, plan.Module, plan.From, covering, plan.To)
}

// applyRaises sets each planned version in file and says what it did. An
// advisory that names no version the module can move to is a warning, and the
// require line stays as it is. So is an advisory that covers a replace target.
func applyRaises(file *modfile.File, plans []raisePlan) (bool, error) {
	raised := false
	for _, plan := range plans {
		if plan.ReplaceLine != 0 {
			warnCoveredReplacement(plan)
			continue
		}
		at, err := raiseRequire(file, plan)
		if err != nil {
			return false, err
		}
		raised = raised || at != plan.From
		if len(plan.Unfixed) > 0 {
			logger.Warn("⇒ advisories: %s %s is covered by %s, which names no patched version this require can move to", plan.Module, at, strings.Join(plan.Unfixed, ", "))
		}
	}
	return raised, nil
}

// raiseRequire sets the planned version on the require line of file, and
// answers the version the line carries afterwards.
func raiseRequire(file *modfile.File, plan raisePlan) (string, error) {
	if plan.To == "" {
		return plan.From, nil
	}
	if err := file.AddRequire(plan.Module, plan.To); err != nil {
		return "", fmt.Errorf("advisories: raising %s to %s: %w", plan.Module, plan.To, err)
	}
	raisedByAdvisory.Add(plan.Module)
	logger.Output("⇒ advisories: raised %s from %s to %s (%s)", plan.Module, plan.From, plan.To, strings.Join(plan.Fixed, ", "))
	return plan.To, nil
}
