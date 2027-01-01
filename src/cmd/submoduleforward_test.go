package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/go-toolchain/src/runner"
)

// pinGit runs git in dir with a fixed identity and no user config, and answers stdout.
func pinGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %s: %s", strings.Join(args, " "), out)
	return strings.TrimSpace(string(out))
}

// pinFixture is a submodule remote with a line of history and a side branch,
// and a superproject remote whose master pins the middle commit.
type pinFixture struct {
	super, work      string
	old, mid, latest string
	side             string

	squash, afterSquash string

	superFormat string
}

func newPinFixture(t *testing.T) pinFixture {
	return newPinFixtureIn(t, "sha1", "sha1")
}

// gitlink spells a commit of the submodule as git stores it in the
// superproject. Zeros after a shorter name, and the start of a longer one.
func (f pinFixture) gitlink(commit string) string {
	digits := hexDigits[f.superFormat]
	if len(commit) >= digits {
		return commit[:digits]
	}
	return commit + strings.Repeat("0", digits-len(commit))
}

// newPinFixtureIn makes the fixture with each repository in its own object format.
func newPinFixtureIn(t *testing.T, superFormat, subFormat string) pinFixture {
	root := t.TempDir()
	f := pinFixture{superFormat: superFormat}
	superInit, subInit := "--object-format="+superFormat, "--object-format="+subFormat

	subRemote := filepath.Join(root, "sub.git")
	pinGit(t, root, "init", "--quiet", "--bare", subInit, "-b", "master", subRemote)
	sub := filepath.Join(root, "sub")
	pinGit(t, root, "init", "--quiet", subInit, "-b", "master", sub)
	commit := func(msg string) string {
		require.NoError(t, os.WriteFile(filepath.Join(sub, msg), []byte(msg), 0o644))
		pinGit(t, sub, "add", msg)
		pinGit(t, sub, "commit", "--quiet", "-m", msg)
		return pinGit(t, sub, "rev-parse", "HEAD")
	}
	f.old = commit("old")
	f.mid = commit("mid")
	f.latest = commit("latest")
	pinGit(t, sub, "checkout", "--quiet", "-b", "side", f.old)
	f.side = commit("side")
	// The squash holds the files of mid in one commit that does not descend from it.
	pinGit(t, sub, "checkout", "--quiet", "-b", "squashed", f.old)
	pinGit(t, sub, "merge", "--quiet", "--squash", f.mid)
	pinGit(t, sub, "commit", "--quiet", "-m", "squash of mid")
	f.squash = pinGit(t, sub, "rev-parse", "HEAD")
	f.afterSquash = commit("after")
	pinGit(t, sub, "push", "--quiet", subRemote, "master", "side", "squashed")

	f.super = filepath.Join(root, "super.git")
	pinGit(t, root, "init", "--quiet", "--bare", superInit, "-b", "master", f.super)
	f.work = filepath.Join(root, "work")
	pinGit(t, root, "init", "--quiet", superInit, "-b", "master", f.work)
	gitmodules := "[submodule \"dep\"]\n\tpath = dep\n\turl = file://" + filepath.ToSlash(subRemote) + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(f.work, ".gitmodules"), []byte(gitmodules), 0o644))
	pinGit(t, f.work, "add", ".gitmodules")
	pinGit(t, f.work, "update-index", "--add", "--cacheinfo", "160000,"+f.gitlink(f.mid)+",dep")
	pinGit(t, f.work, "commit", "--quiet", "-m", "pin mid")
	pinGit(t, f.work, "push", "--quiet", f.super, "master")
	return f
}

// branchPinning clones the superproject shallowly and commits a pin of dep on a branch.
func (f pinFixture) branchPinning(t *testing.T, commit string) string {
	clone := filepath.Join(t.TempDir(), "clone")
	pinGit(t, filepath.Dir(clone), "clone", "--quiet", "--depth=1", "file://"+filepath.ToSlash(f.super), clone)
	pinGit(t, clone, "checkout", "--quiet", "-b", "feature")
	pinGit(t, clone, "update-index", "--cacheinfo", "160000,"+f.gitlink(commit)+",dep")
	pinGit(t, clone, "commit", "--quiet", "--allow-empty", "-m", "pin")
	return clone
}

func TestSubmodulePinMayMoveForward(t *testing.T) {
	f := newPinFixture(t)
	assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.latest)))
}

func TestSubmodulePinMayMoveForwardPastASquashMerge(t *testing.T) {
	f := newPinFixture(t)
	assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.squash)))
	assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.afterSquash)))
}

func TestSubmodulePinMayStay(t *testing.T) {
	f := newPinFixture(t)
	assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.mid)))
}

func TestSubmodulePinMayNotMoveBack(t *testing.T) {
	f := newPinFixture(t)
	err := checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.old))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dep: "+f.old+" is older than "+f.mid)
}

// A CI container checks the tree out as another user. The guard must still see
// the repository there, or it skips the check.
func TestSubmodulePinMayNotMoveBackInATreeAnotherUserOwns(t *testing.T) {
	f := newPinFixture(t)
	clone := f.branchPinning(t, f.old)
	// In CI origin is a network remote. Only the checkout belongs to another user.
	global := filepath.Join(t.TempDir(), "gitconfig")
	trusted := "[safe]\n\tdirectory = " + f.super + "\n\tdirectory = " + filepath.Join(filepath.Dir(f.super), "sub.git") + "\n"
	require.NoError(t, os.WriteFile(global, []byte(trusted), 0o644))
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	refused, err := exec.Command("git", "-C", clone, "rev-parse", "--show-toplevel").CombinedOutput()
	require.Error(t, err, "the fixture must make a bare git refuse the tree")
	require.Contains(t, string(refused), "dubious ownership")
	err = checkSubmodulesForwardIn(runner.New(), clone)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dep: "+f.old+" is older than "+f.mid)
}

func TestSubmodulePinMayNotLeaveTheLine(t *testing.T) {
	f := newPinFixture(t)
	err := checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.side))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dep: "+f.side+" does not descend from "+f.mid)
}

// The default branch moves after the clone, so its tree is not local and a scratch fetch reads it.
func TestSubmodulePinReadsADefaultBranchTheCloneLacks(t *testing.T) {
	f := newPinFixture(t)
	clone := f.branchPinning(t, f.old)
	pinGit(t, f.work, "commit", "--quiet", "--allow-empty", "-m", "later")
	pinGit(t, f.work, "push", "--quiet", f.super, "master")
	err := checkSubmodulesForwardIn(runner.New(), clone)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is older than "+f.mid)
}

// The object formats a superproject and its submodule can hold, as super/sub.
var pinFormats = [][2]string{{"sha256", "sha256"}, {"sha256", "sha1"}}

func TestSubmodulePinInEachObjectFormat(t *testing.T) {
	for _, formats := range pinFormats {
		t.Run(formats[0]+"/"+formats[1], func(t *testing.T) {
			f := newPinFixtureIn(t, formats[0], formats[1])
			assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.latest)))
			assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.squash)))
			assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.mid)))

			err := checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.old))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "dep: "+f.old+" is older than "+f.mid)

			err = checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.side))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "dep: "+f.side+" does not descend from "+f.mid)
		})
	}
}

// The scratch fetch names the default branch commit, so the scratch repository takes the format of origin.
func TestSubmodulePinReadsADefaultBranchTheCloneLacksInEachObjectFormat(t *testing.T) {
	for _, formats := range pinFormats {
		t.Run(formats[0]+"/"+formats[1], func(t *testing.T) {
			f := newPinFixtureIn(t, formats[0], formats[1])
			clone := f.branchPinning(t, f.old)
			pinGit(t, f.work, "commit", "--quiet", "--allow-empty", "-m", "later")
			pinGit(t, f.work, "push", "--quiet", f.super, "master")
			err := checkSubmodulesForwardIn(runner.New(), clone)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "is older than "+f.mid)
		})
	}
}

// A SHA-1 superproject holds the start of a SHA-256 commit name, and no fetch can name that commit.
func TestSubmodulePinOfASHA256CommitInASHA1Superproject(t *testing.T) {
	f := newPinFixtureIn(t, "sha1", "sha256")
	err := checkSubmodulesForwardIn(runner.New(), f.branchPinning(t, f.latest))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dep: the pin "+f.gitlink(f.mid)+" is not the name of a commit in a sha256 repository")
}

func TestPinIn(t *testing.T) {
	sha1 := strings.Repeat("a", 40)
	sha256 := strings.Repeat("b", 64)
	padded := sha1 + strings.Repeat("0", 24)

	got, err := pinIn(sha1, "sha1")
	require.NoError(t, err)
	assert.Equal(t, sha1, got)

	got, err = pinIn(sha256, "sha256")
	require.NoError(t, err)
	assert.Equal(t, sha256, got)

	got, err = pinIn(padded, "sha1")
	require.NoError(t, err)
	assert.Equal(t, sha1, got)

	_, err = pinIn(sha256, "sha1")
	assert.Error(t, err)
	_, err = pinIn(sha1, "sha256")
	assert.Error(t, err)
}

func TestSubmodulePinWithNoOriginHasNothingToCompare(t *testing.T) {
	f := newPinFixture(t)
	assert.NoError(t, checkSubmodulesForwardIn(runner.New(), f.work))
}

func TestResolveSubmoduleURL(t *testing.T) {
	assert.Equal(t, "https://github.com/o/dep.git", resolveSubmoduleURL("../dep.git", "https://github.com/o/super.git"))
	assert.Equal(t, "https://github.com/o/super.git/dep", resolveSubmoduleURL("./dep", "https://github.com/o/super.git"))
	assert.Equal(t, "https://example.com/x.git", resolveSubmoduleURL("https://example.com/x.git", "https://github.com/o/super.git"))
}
