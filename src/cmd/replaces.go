// appliedReplace answers the replace line of file that applies to mod.

package cmd

import (
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// appliedReplace answers the replace line of file that applies to mod. A line
// whose old side names mod's version applies ahead of a line whose old side
// names no version. A line whose old side names another version does not apply.
func appliedReplace(file *modfile.File, mod module.Version) (*modfile.Replace, bool) {
	var anyVersion *modfile.Replace
	for _, r := range file.Replace {
		if r.Old.Path != mod.Path {
			continue
		}
		if r.Old.Version == mod.Version {
			return r, true
		}
		if r.Old.Version == "" {
			anyVersion = r
		}
	}
	return anyVersion, anyVersion != nil
}

// builtModule answers the module version the build compiles for a require
// line: the required module, or the target of the replace that applies to it.
// replaceLine is the go.mod line of that replace, zero when none applies. ok is
// false for what no published version describes: an org module, which follows a
// branch head, and a replace target that is a directory.
func builtModule(file *modfile.File, req *modfile.Require) (built module.Version, replaceLine int, ok bool) {
	r, replaced := appliedReplace(file, req.Mod)
	if !replaced {
		return req.Mod, 0, !isOrgModulePath(req.Mod.Path)
	}
	if r.New.Version == "" || isOrgModulePath(r.New.Path) {
		return module.Version{}, 0, false
	}
	return r.New, r.Syntax.Start.Line, true
}
