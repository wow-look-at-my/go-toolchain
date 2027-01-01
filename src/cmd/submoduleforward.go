// A submodule pin only moves forward.

package cmd

import (
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/wow-look-at-my/go-toolchain/src/logger"
	"github.com/wow-look-at-my/go-toolchain/src/runner"
)

// A submodule pin only moves forward. A gitlink on HEAD must be the pin on the
// default branch of origin, or a commit that descends from it.

// trustedGit runs git with every directory trusted. A CI container checks the
// tree out as another user, and a bare git refuses that tree.
//
// A "-C dir" anywhere in args becomes the working directory of git instead.
// On Windows this binary spells a path /d/a/..., which git.exe cannot read in
// an argument. The runtime converts the working directory for it.
func trustedGit(r runner.CommandRunner, args ...string) ([]byte, error) {
	dir := ""
	rest := []string{"-c", "safe.directory=*"}
	for idx := 0; idx < len(args); idx++ {
		if args[idx] == "-C" && idx+1 < len(args) && dir == "" {
			dir = args[idx+1]
			idx++
			continue
		}
		rest = append(rest, args[idx])
	}
	proc, err := runner.Cmd("git", rest...).WithDir(dir).WithQuiet().Run(r)
	if err != nil {
		return nil, err
	}
	out, _ := io.ReadAll(proc.Stdout())
	stderr, _ := io.ReadAll(proc.Stderr())
	if err := withGitStderr(proc.Wait(), stderr); err != nil {
		return nil, err
	}
	return out, nil
}

var submodulesForwardOnce struct {
	sync.Once
	err error
}

// checkSubmodulesForward runs checkSubmodulesForwardIn once per process, on
// the repository that holds root.
func checkSubmodulesForward(r runner.CommandRunner, root string) error {
	submodulesForwardOnce.Do(func() {
		submodulesForwardOnce.err = checkSubmodulesForwardIn(r, root)
	})
	return submodulesForwardOnce.err
}

// checkSubmodulesForwardIn fails when a gitlink on HEAD does not descend from
// the gitlink at the same path on the default branch of origin.
func checkSubmodulesForwardIn(r runner.CommandRunner, root string) error {
	out, err := trustedGit(r, "-C", root, "rev-parse", "--show-toplevel")
	if err != nil {
		if !strings.Contains(err.Error(), "not a git repository") {
			return fmt.Errorf("submodule pins: find the repository of %s: %w", root, err)
		}
		logger.Output("⇒ submodule pins: %s is not in a git repository, so there are no pins", root)
		return nil
	}
	top := strings.TrimSpace(string(out))
	if _, err := trustedGit(r, "-C", top, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		logger.Output("⇒ submodule pins: HEAD has no commit yet, so there are no pins")
		return nil
	}
	head, err := gitlinks(r, top, "HEAD")
	if err != nil {
		return fmt.Errorf("submodule pins: read HEAD: %w", err)
	}
	if len(head) == 0 {
		return nil
	}
	originURL, err := trustedGit(r, "-C", top, "remote", "get-url", "origin")
	if err != nil {
		logger.Output("⇒ submodule pins: no origin remote, so no default branch to compare with")
		return nil
	}
	origin := strings.TrimSpace(string(originURL))
	lsOut, err := trustedGit(r, "-C", top, "ls-remote", "--symref", "origin", "HEAD")
	if err != nil {
		return fmt.Errorf("submodule pins: read the default branch of %s: %w", origin, err)
	}
	refs, branch := parseLsRemoteRefs(lsOut)
	baseCommit := refs["HEAD"]
	if baseCommit == "" {
		return fmt.Errorf("submodule pins: %s names no HEAD", origin)
	}
	auth, err := gitAuthArgs(r, top)
	if err != nil {
		return err
	}
	base, err := baseGitlinks(r, top, origin, baseCommit, auth)
	if err != nil {
		return fmt.Errorf("submodule pins: read %s at %s: %w", branch, baseCommit, err)
	}
	var problems []string
	for p, commit := range head {
		was, ok := base[p]
		if !ok || was == commit {
			continue
		}
		url, err := submoduleURL(r, top, p, origin)
		if err != nil {
			return err
		}
		if err := requireDescendant(r, url, was, commit, auth); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p, err))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("submodule pins move backward:\n  %s\n\n"+
		"A submodule pin only moves forward. Point each one at the pin on %s, or at a commit that descends from it",
		strings.Join(problems, "\n  "), branch)
}

// gitlinks maps each submodule path in the tree of commit to its pinned commit.
func gitlinks(r runner.CommandRunner, dir, commit string) (map[string]string, error) {
	out, err := trustedGit(r, "-C", dir, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		meta, p, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		if fields := strings.Fields(meta); len(fields) == 3 && fields[1] == "commit" {
			links[p] = fields[2]
		}
	}
	return links, nil
}

// baseGitlinks reads the gitlinks of commit from top when top holds it, and
// from a scratch fetch of origin otherwise. The scratch fetch leaves top as it was.
func baseGitlinks(r runner.CommandRunner, top, origin, commit string, auth []string) (map[string]string, error) {
	if _, err := trustedGit(r, "-C", top, "cat-file", "-e", commit+"^{commit}"); err == nil {
		return gitlinks(r, top, commit)
	}
	out, err := trustedGit(r, "-C", top, "rev-parse", "--show-object-format")
	if err != nil {
		return nil, err
	}
	scratch, err := scratchRepo(r, origin, "blob:none", strings.TrimSpace(string(out)))
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	if _, err := trustedGit(r, append(auth, "-C", scratch, "fetch", "--quiet", "--no-tags", "--depth=1", "origin", commit)...); err != nil {
		return nil, err
	}
	return gitlinks(r, scratch, commit)
}

// carriesTree reports whether a commit in the history of commit holds exactly the files of base.
// A squash merge gives a pull request's files a new commit, so only the tree still matches.
func carriesTree(r runner.CommandRunner, dir, base, commit string) (bool, error) {
	want, err := trustedGit(r, "-C", dir, "log", "-1", "--format=%T", base)
	if err != nil {
		return false, err
	}
	trees, err := trustedGit(r, "-C", dir, "log", "--format=%T", commit)
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Fields(string(trees)), strings.TrimSpace(string(want))), nil
}

// requireDescendant fails unless commit descends from base in the repository at url, or
// carries the files of base through a squash merge.
func requireDescendant(r runner.CommandRunner, url, base, commit string, auth []string) error {
	format, err := remoteObjectFormat(r, url, auth)
	if err != nil {
		return err
	}
	if base, err = pinIn(base, format); err != nil {
		return err
	}
	if commit, err = pinIn(commit, format); err != nil {
		return err
	}
	scratch, err := scratchRepo(r, url, "tree:0", format)
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	if _, err := trustedGit(r, append(auth, "-C", scratch, "fetch", "--quiet", "--no-tags", "origin", base, commit)...); err != nil {
		return fmt.Errorf("fetch %s and %s from %s: %w", base, commit, url, err)
	}
	if _, err := trustedGit(r, "-C", scratch, "merge-base", "--is-ancestor", base, commit); err == nil {
		return nil
	}
	if _, err := trustedGit(r, "-C", scratch, "merge-base", "--is-ancestor", commit, base); err == nil {
		return fmt.Errorf("%s is older than %s, the pin on the default branch", commit, base)
	}
	carried, err := carriesTree(r, scratch, base, commit)
	if err != nil {
		return fmt.Errorf("read the history of %s: %w", commit, err)
	}
	if carried {
		return nil
	}
	return fmt.Errorf("%s does not descend from %s, the pin on the default branch", commit, base)
}

// hexDigits is the length of a commit name in each object format.
var hexDigits = map[string]int{"sha1": 40, "sha256": 64}

// remoteObjectFormat reads the object format of the repository at url from the
// length of the commit name it advertises for HEAD.
func remoteObjectFormat(r runner.CommandRunner, url string, auth []string) (string, error) {
	out, err := trustedGit(r, append(auth, "ls-remote", url, "HEAD")...)
	if err != nil {
		return "", fmt.Errorf("read the object format of %s: %w", url, err)
	}
	name, _, _ := strings.Cut(string(out), "\t")
	for format, digits := range hexDigits {
		if len(name) == digits {
			return format, nil
		}
	}
	return "", fmt.Errorf("read the object format of %s: HEAD is %q, which is not a commit name", url, name)
}

// pinIn spells a gitlink as the submodule repository names the commit. A
// SHA-256 superproject stores a SHA-1 commit name with zeros after it. A SHA-1
// superproject stores the start of a SHA-256 commit name, which names no commit.
func pinIn(pin, format string) (string, error) {
	digits := hexDigits[format]
	if len(pin) == digits {
		return pin, nil
	}
	if len(pin) > digits && strings.Trim(pin[digits:], "0") == "" {
		return pin[:digits], nil
	}
	return "", fmt.Errorf("the pin %s is not the name of a commit in a %s repository", pin, format)
}

// scratchRepo makes a bare repository in a temporary directory whose origin is
// url, set to fetch with the given object filter. format is the object format
// of the repository at url: a fetch of a commit by name needs both to agree.
func scratchRepo(r runner.CommandRunner, url, filter, format string) (string, error) {
	dir, err := os.MkdirTemp("", "go-toolchain-pins-")
	if err != nil {
		return "", err
	}
	steps := [][]string{
		{"init", "--quiet", "--bare", "--object-format=" + format},
		{"config", "core.repositoryformatversion", "1"},
		{"config", "extensions.partialClone", "origin"},
		{"config", "remote.origin.url", url},
		{"config", "remote.origin.promisor", "true"},
		{"config", "remote.origin.partialclonefilter", filter},
	}
	for _, args := range steps {
		if _, err := trustedGit(r, append([]string{"-C", dir}, args...)...); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// gitAuthArgs carries the http.*.extraheader entries of top to a scratch fetch.
// actions/checkout writes its token there, in the local config of the checkout.
func gitAuthArgs(r runner.CommandRunner, top string) ([]string, error) {
	out, err := trustedGit(r, "-C", top, "config", "--local", "--get-regexp", `^http\..*\.extraheader$`)
	if err != nil {
		return nil, nil
	}
	var args []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		key, value, ok := strings.Cut(line, " ")
		if ok {
			args = append(args, "-c", key+"="+value)
		}
	}
	return args, nil
}

// submoduleURL is the url .gitmodules gives the submodule at p. A relative url
// is resolved against origin, as git does.
func submoduleURL(r runner.CommandRunner, top, p, origin string) (string, error) {
	out, err := trustedGit(r, "-C", top, "config", "-f", ".gitmodules", "--get-regexp", `^submodule\..*\.path$`)
	if err != nil {
		return "", fmt.Errorf("submodule pins: %s has no entry in .gitmodules: %w", p, err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		key, value, ok := strings.Cut(line, " ")
		if !ok || value != p {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(key, "submodule."), ".path")
		url, err := trustedGit(r, "-C", top, "config", "-f", ".gitmodules", "--get", "submodule."+name+".url")
		if err != nil {
			return "", fmt.Errorf("submodule pins: %s has no url in .gitmodules: %w", p, err)
		}
		return resolveSubmoduleURL(strings.TrimSpace(string(url)), origin), nil
	}
	return "", fmt.Errorf("submodule pins: %s has no entry in .gitmodules", p)
}

// resolveSubmoduleURL resolves a ./ or ../ url against the origin url.
func resolveSubmoduleURL(url, origin string) string {
	if !strings.HasPrefix(url, "./") && !strings.HasPrefix(url, "../") {
		return url
	}
	scheme, rest, ok := strings.Cut(origin, "://")
	if !ok {
		return path.Join(origin, url)
	}
	return scheme + "://" + path.Join(rest, url)
}
