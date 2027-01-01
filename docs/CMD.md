# The `src/cmd` package

CLI commands (root, matrix, bench, lint, install, version, release, ignore/unignore, cacheprog) using Cobra, plus the phases they drive.

## Dependency graph submission

`dependabot.go` submits a dependency-graph snapshot to GitHub in CI. **A failed snapshot or submission is fatal to the build.**

There is deliberately opt-out env var (NO). Submission is part of building in CI, and a knob that turned it off will eventually be set and left set.

Nor is "build somewhere else" a way out. `insideWorkspace()` checks the working directory against `GITHUB_WORKSPACE`, and a build outside it is a hard ERROR for every repository except `selfRepository` (`wow-look-at-my/go-toolchain`), whose smoke jobs. That carve-out is pinned to an exact repository name accurately so it cannot become a general opt-out. `TestMaybeSubmitDeps_OtherRepoCannotSkipByBuildingElsewhere` pins the refusal.

## What the pipeline does about a dependency's version

Each rule reads the `require` lines of the module's `go.mod`. They run in `RunTestsWithCoverage` (`testphase.go`), which the root pipeline and `matrix` share. The root pipeline also runs them on a tree that has not changed since the last green run (`runWithRunnerOnce`, `root.go`), which reaches no test phase. An advisory can be published after that run. A raise there makes the tree a changed one, so the tests and the build run on the raised `go.mod`. Each rule runs a single time for a module in a run.

| The run | The raise past an advisory | The outdated warning |
| --- | --- | --- |
| Root pipeline or `matrix`, tree changed | Runs | Runs |
| Root pipeline, tree unchanged, outputs missing | Runs | Runs |
| Root pipeline, tree unchanged, outputs present ("Up to date, nothing to do") | Does not run: the run ends ahead of every phase | Does not run |
| `--json` | Runs | Does not run |
| The second pass after vet rewrote files | Already ran | Already ran |

| The dependency | What the run does | Where |
| --- | --- | --- |
| Is required at a version that a published advisory covers, and the advisory names a patched version | Raises the `require` line to the lowest version that no patched advisory covers, and logs the raise | `advisoryraise.go`, ahead of `go mod tidy` |
| Is a direct dependency, and a newer version exists | Emits a warning of its own that names the module, the required version and the newest version. Each counts toward the warnings budget ([WARNINGS-GATE.md](WARNINGS-GATE.md)) | `deps.go` and `depsreport.go`, after `go mod tidy` |
| Is an indirect dependency, and a newer version exists | Nothing | |

Both rules judge the module version the build compiles for a `require` line (`builtModule`, `replaces.go`). A `replace` line applies to a require when its old side names the required version, or names no version. A `replace` for another version does not apply. The required module is judged as any other. When a `replace` applies, its target is judged in place of the required module:

| The target of the `replace` | Advisory | Outdated |
| --- | --- | --- |
| A module path with a version | Asked about at that version. A covered target is a warning that names the `replace` line, the advisories and the lowest version no advisory covers. The line is not rewritten: the run raises `require` lines only | Asked about at that version. A newer version is a warning that names the `replace` line |
| A directory | Not asked about | Not asked about |

An org module follows a branch head ([ORG-PINS.md](ORG-PINS.md)), as a required module or as the target of a `replace`. No version describes it and neither rule judges it. A module the run raised is not also warned about.

### The raise past an advisory

`raiseVulnerableDeps` asks GitHub's global advisories list (`GET /advisories?ecosystem=go&affects=...`, `advisories.go`) for the reviewed Go advisories that cover a required module at the version `go.mod` requires. The list is public. The request carries `GITHUB_TOKEN` or `GH_TOKEN` when the run has one, which the go-toolchain action always passes, and is anonymous otherwise. It needs no grant in the workflow's `permissions` block.

A request names as many modules as fit: the list accepts a bounded count of packages in an `affects` parameter. `advisoryBatches` also keeps the URL short. A module list of ordinary size is a single request, plus a request for each further page of the answer. GitHub limits requests by the hour, for a token and far lower for an anonymous caller. A refusal for that reason says so in the error.

An advisory names a vulnerable range and the first patched version. `planRaise` walks the required version up: while an advisory covers it, the version moves to that advisory's patched version. The version never moves down. A withdrawn advisory is ignored. A raise goes to a patched version that the same module path carries (`pathCarries`):

| The `require` line | The patched versions it can move to |
| --- | --- |
| A path with no major suffix | `v0` and `v1` versions, so a `v0` line can move to a `v1` version |
| A path that ends in `/vN` | Versions of major version `N` |
| A line that is already `+incompatible` | Versions of the major version it is on, and it stays `+incompatible` |

A patched version in any other major version has another module path, and a move there changes the imports. The run does not make that move. It is a warning that names the advisory and the patched version. It leaves the line as it is. An advisory that names no patched version is the same warning with no version.

The raise rewrites the version token on the `require` line and nothing else, the way the org pin repair does. The `go mod tidy` that follows is the linked go command, and it resolves the raise and writes `go.sum`. Locally the tree is left rewritten for the developer to commit. In CI the dirty-tree gate then fails the build and prints the diff to commit.

**A failed lookup follows the snapshot rule.** In the run that submits a snapshot (`inSnapshotRun`) it is fatal to the build. In every other run it is a warning, and no dependency is checked.

### The outdated warning

`DepChecker` reads the direct dependencies from `go.mod`. It asks the go command this binary links for the newest version of each, in a single `go list -e -m -u -json` (`linkedGoOutput`, `linkedgocmd.go`). That command is the go link `EnsureGoVersion` set up. Nothing here starts a `go` found on `PATH`, and with no link the check fails.

The check rewrites no file. Every outdated direct dependency is a warning, whoever owns it, so the tree the check reads is the tree the run tests and builds.

| What failed | What the run does |
| --- | --- |
| The whole command: it did not start, it exited with an error, or its output cannot be read | A warning that says not every direct dependency was checked. No answer is recorded |
| A single module: the go command reported an error for it, or reported nothing for it | A warning of its own that names the module and the error. Every other module's answer is used and recorded |

The persistent cache (`depscache_file.go`) answers ahead of the go command. An outdated answer never expires. An up-to-date answer holds for `upToDateCacheDuration`. Only a module the go command answered for is recorded: a module that failed is recorded nowhere, and the next run asks about it again.

## No self-update, but a passive update check

The binary does not self-update: it is installed and updated from buildhost (the GitHub Action downloads it with `curl`. End users use a package manager such as Homebrew/npm/APT).

It does run a passive **background update check** (`updatecheck.go`). `main.go`'s `StartUpdateCheck` starts a goroutine on every invocation except `version` (which reports its own staleness) and the `cacheprog` subprocess.

`ReportUpdateCheck`, called on every exit path — after `Execute`, before the bootstrap-failure exit, and before the "Up to date, nothing to do" fast-exit. The check never blocks the build and is silent on any error. It always runs — there is no opt-out. Override the buildhost base URL (self-hosted) with `GO_TOOLCHAIN_BUILDHOST_URL`. `version` reports its own staleness instead, from GitHub's commit API. `GO_TOOLCHAIN_GITHUB_API_URL` overrides that base.

## The up-to-date fingerprint

`uptodate.go`: the root `PersistentPreRunE` exits 0 with "Up to date, nothing to do" when the stored fingerprint matches and every build output still exists. The fingerprint is a SHA-256 over the Go version, this binary's version, `outputDir`, the run's flags, the run's environment.

Two of those inputs are not files, and both are there because leaving them out made the skip lie:

- **The environment.** An env-gated test or benchmark switched on between runs is a pipeline the stored fingerprint never described. Skipping it reported a green run that never executed the thing that was turned on. Which variables a project's tests read cannot be known from here. So the whole environment is folded in except `volatileEnv` — `_`, `OLDPWD`. `captureRunEnv` at the top of `PersistentPreRunE` takes the snapshot, ahead of both `isUpToDate` and `saveFingerprint`. The pipeline sets variables of its own as it goes (the cacheprog's socket paths carry the PID). So hashing `os.Environ()` at save time will stamp a fingerprint no later run can match, silently disabling the skip forever.
- **The flags.** `--generate` executes go:generate directives, `--cgo` changes what gets built, `--count-generated` changes what the file-length check fails on. `flagFingerprint` folds in every root flag rather than a chosen subset, so a flag added later is covered without anyone remembering to.

There is deliberately no flag that bypasses the check. A skip that fires when something real changed is a bug in the fingerprint. And the fix is to track the input it missed.

Still untracked: a file a test reads at run time that lives outside `testdata` and under no `//go:embed` directive.

## cacheprog installs its logger first

`runCacheProg` (`cacheprog.go`) installs the stderr-only logger (`logger.InitSubprocess`) as its FIRST action, BEFORE config parsing. This is because the subprocess's stdout is the GOCACHEPROG protocol channel cmd/go parses.

## GOOS=cosmo splits

Fat APE builds use the gosmopolitan fork, whose `unix` build tag matches cosmo while `golang.org/x/sys/unix` and `modernc.org/libc` have no cosmo port. Things split:

- **The output watchdog** is mirrored via stdlib `syscall` (`watchdog_cosmo.go`. `watchdog_unix.go` is `unix && !cosmo`). Both honor `GO_TOOLCHAIN_NO_WATCHDOG=1` via `watchdogDisabled()` in `watchdog.go` — the supported off-switch that keeps the build on its real stdio.
- **The GOCACHEPROG self-exec** goes through `cacheProgCommand` (`cacheprog.go`). On cosmo+darwin hosts it writes a `#!/bin/sh` wrapper that re-execs the APE. On ARM64 macOS the APE never self-assimilates (shell header + compiled loader) and keeps its MZ magic. Every other platform keeps the bare `<exe> cacheprog` byte-identically.
- **The persistent outdated-deps cache** is behind the `depsCache` interface, implemented in `depscache_file.go` over a JSON file under the user cache dir. It carries a check result per dependency and version, which needs no query engine. And it is compiled into every binary. `close` merges onto the file before rewriting it atomically, so a go-toolchain running alongside keeps its entries. Keep the backend free of third-party packages. The APE carries a payload per platform, and a package init that fails on any of them kills that platform's binary before `main` runs (a sqlite backend did exactly that on Windows, through `modernc.org/libc`).

## The matrix cosmo target

`targets.go` + `cosmotargets.go`. `matrix` resolves its platforms in cases:

- **No target flags — the default.** ONE `GOOS=cosmo` fat APE built with the gosmopolitan fork (artifact `<name>`, no `.exe`), covering `--cosmo-platforms`. One file, platforms, one published artifact.
- **`--targets`.** An exact, validated list containing `cosmo` and/or the wasm targets (`wasm/js`, `wasm/wasip1`) — nothing else. The fat APE is the command's only native output. So a native `os/arch` pair is rejected with a pointer to `--cosmo-platforms`, which is how the APE's own host coverage is chosen.

### --cosmo-platforms

The host platforms the APE must cover, exported to the fork as `GOCOSMOPLATFORMS` so it skips building and merging the payloads nothing in the set. Default `linux/amd64,darwin/arm64,windows/amd64`. `all` leaves the variable unset, which is the fork's own everything-default.

Do not read this as a size knob. Payloads are per ARCHITECTURE, and the default set spans both — darwin/arm64 boots the arm64 image, linux/amd64 and windows/amd64 the amd64. Only a single-architecture set drops a payload (-46.9%). What the default buys is one artifact instead of six.

`cosmoRuntimeStatus` is the accepted set. And it is deliberately narrower than what the fork can emit. `darwin/amd64` (Intel-mac runtime never executed on real hardware) and `windows/arm64` (amd64-only PE payload, and WoA x86-64 emulation fails to boot it) are refused with their reason. The published platform set is what tells a consumer where the binary runs, so a platform whose runtime was never proven cannot be in it.

An older fork ignores an unknown `GOCOSMO*` variable silently, which will emit a full-coverage APE while the run reported a slimmed one. `cosmoPlatformsEnvValue` (`cosmoplatforms.go`) therefore probes support first — `go env GOCOSMOPLATFORMS` with a sentinel value, which only an aware toolchain echoes back. The artifact is still correct there: a superset APE runs on every platform claimed, and for the default set it is not even larger.

The compiler is this binary. `EnsureGoVersion` (`toolchain.go`) links a `go` name to the executable, puts that directory ahead of `PATH`, and sets `GOROOT` and `GOTOOLCHAIN=local`. Outside this module `GOROOT` is the executable, which carries the fork's standard library. Inside it `GOROOT` is the `gosmopolitan` submodule (`forksource.go`). The submodule is at the head of the fork branch that matches this checkout's branch name. If no such branch exists, it uses the default branch.

`go-toolchain version` names the fork commit the binary links. The APEs `identical` compares (`go-toolchain verify-identical`, `src/cmd/apeidentity.go`) come from one compiler because each host runs the same binary.

The cosmo build runs the go command with `CGO_ENABLED` assigned from `--cgo` (`1` under the flag, else `0`), and `GOARCH`/`GOCOSMOFAT` cleared (fat is the fork default). The same value is set in the pipeline's own environment, so the vet and test phases see the cgo files a build will compile.

## Fork-build cache isolation

`cosmonamespace.go`: every fork-toolchain job (cosmo AND wasm) also exports `GO_TOOLCHAIN_CACHE_NAMESPACE` = `forkToolchainCacheNamespace(goroot)` — hex chars of a SHA-256 over the toolchain's VERSION + `bin/` + `pkg/tool/` tool binaries.

The fork stamps a constant version, which gives DIFFERENT fork builds colliding tool/action IDs. A shared cache then serves one build's objects into another's links (the 2026-07-20 SIGSEGV-APE cross-build poisoning). The job's cacheprog scopes every cache key to that namespace (see `docs/CACHE.md`). A fingerprint failure fails the matrix run, and `runBuild` refuses a fork job whose `buildJob.cacheNamespace` is empty (last-chokepoint guard). Normal targets set no namespace and keep byte-identical cache behavior.

## Publishing one APE: the buildhost manifest

Depth: `docs/BUILDHOST-MANIFEST.md` — the wire contract, and why the filename grammar cannot carry a platform set.

With no slots (the default), `apemanifest.go` writes `buildhost-artifacts.json` next to the APE, naming the file, its platform set.

The manifest is an artifact of the build, not a survivor of it: `isOutputArtifact` matches it, so `clearBuildOutputs` and `discardBuildOutputs` delete it with the binaries. `apeManifestEntries` refuses to name a file that is not on disk, or an empty platform set.

## One APE is one file, by construction

A cosmo build writes the APE and nothing else. There is no flag, no default and no code path that copies it onto per-platform names. The copier, its `--cosmo-slots` flag and the symlink/drop machinery that hid the APE's old `_cosmo_fat` name from a publish pipeline are all gone. The behavior is not a policy CI checks after the fact — a duplicate is unreachable, so there is nothing to check.

What the deleted machinery existed for is gone too. It replaced the fat name because buildhost 400-rejected `os=cosmo` in the per-platform filename grammar. The manifest above is how the APE publishes now, under its own name, as one row.

`release --build` registers the same flags.

## The host-runnable artifact

`hostRunnableArtifact` (`matrixbuild.go`) resolves what the dats phase and the local convenience symlinks point at: the native `<name>_<hostos>_<hostarch>` build when one exists, else the APE. Without the fallback a default run — one APE, no per-platform copies — will leave both with nothing to point at.

> **APEs self-assimilate on exec.** Never execute matrix artifacts in `build/`
> in place. The bench phase never execs artifacts, so the pipeline is safe.
> smoke tests use throwaway copies only.

---

*Provenance: merged from near-duplicate `src/cmd/` bullets that accumulated in CLAUDE.md. Unlike `docs/ACTION.md` and `docs/CI.md`, these two did. Both are above.*
