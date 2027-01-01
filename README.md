# go-toolchain

A GitHub Action and CLI that builds Go projects with test coverage enforcement. Builds are gated on a minimum coverage threshold, so coverage cannot regress.

## Features

- **Coverage enforcement** — the build fails below 80% coverage. And the failure is annotated in the GitHub Actions run UI.
- **Coverage watermarking** — optionally locks in a coverage floor (with a 2.5% grace period) so it can only go up.
- **Warnings budget** — more than distinct warnings in a run fails the build, with a numbered recap. A repeated warning counts once. See [docs/WARNINGS-GATE.md](docs/WARNINGS-GATE.md).
- **One binary, every platform** — `matrix` builds a single fat APE that runs natively on Linux x64, macOS ARM64 and Windows x64. It is the org's only native output. See [docs/MATRIX.md](docs/MATRIX.md).
- **WebAssembly targets** — `wasm/js` and `wasm/wasip1`, opted into alongside (or instead of) the APE. See [docs/WASM.md](docs/WASM.md).
- **Benchmarks** — run automatically after builds, compared against previous results stored in git notes.
- **CLI test suites** — `*.dats` suites under `dats/` run against the freshly built binaries. A failure fails the build. See [docs/DATS-PHASE.md](docs/DATS-PHASE.md).
- **Near-duplicate detection** — finds structurally similar functions by comparing ASTs.
- **File length checks** — warns at lines, fails at 750. Generated files are exempt unless `--count-generated` is passed.
- **Auto-fix, or CI check** — locally the linter fixes violations in place. On CI the same checks run read-only, and a non-canonical tree fails the build with a diff of the fix.
- **testify migration** — rewrites fork and `gotest.tools` imports to upstream `stretchr/testify`, adding the type conversions upstream's strict comparisons need. See [docs/VET.md](docs/VET.md).
- See [docs/VET.md](docs/VET.md).
- **Comment scan** — runs slopfix's own fix over the tree: an overlong comment and a number in a comment. This also covers a missing file header and every other slopfix rule. It runs beside the dependency work and lands ahead of vet. slopfix owns each rule, the walk and the repair. See [docs/COMMENT-SCAN.md](docs/COMMENT-SCAN.md).
- **Go generate** — detects and runs `//go:generate` directives with hash-based approval.
- **Dependency handling** — raises a dependency past a published advisory to its lowest patched version, warns once for each outdated direct dependency. It submits a dependency snapshot ([docs/CMD.md](docs/CMD.md#what-the-pipeline-does-about-a-dependencys-version)). A `github.com/wow-look-at-my/` dependency carries no version this repo records. The `cmd/go` in gosmopolitan resolves it to the head of a branch, so the token on its go.mod line is a placeholder. A frozen one is rewritten to the placeholder ([docs/ORG-PINS.md](docs/ORG-PINS.md)).
- **Fork mark** — writes `godebug requires-go-toolchain=1` into `go.mod`, so an upstream `go build` or `go test` fails in the module by name. This binary under the name `go` refuses `go test` there too: only `go-toolchain` runs the tests. See [docs/FORK-MARK.md](docs/FORK-MARK.md).
- **Dependency graph submission** — submits a dependency snapshot to GitHub in CI, feeding the repo's dependency graph. No opt-out. A failed submission fails the build.
- **Automatic GOMEMLIMIT** — the compiler's runtime caps every binary's Go heap at the container's cgroup limit instead of being OOM-killed. `GOMEMLIMIT=off` opts out at run time.
- **Revision stamping** — declare `var gitHash string` in a main package and the build fills it, covering the container builds where Go's own `vcs.revision` finds no `.git`. A `-ldflags` set in `GOFLAGS` is honored rather than replaced. See [docs/VCS-STAMP.md](docs/VCS-STAMP.md).
- **Release stamping** — a release build fills a `Version` variable in the main package, or in a package of the module it imports, with `<release> (<commit>)`. See [docs/RELEASE-STAMP.md](docs/RELEASE-STAMP.md).
- **Output stall watchdog** — prints a loud `STALLED: no output for Ns` warning when the pipeline goes silent for 5+ seconds. Disable with `GO_TOOLCHAIN_NO_WATCHDOG=1`.
- **CPU profiling** — run benchmarks under pprof via the `profile` subcommand.
- **Local install** — `install` puts the binary in `~/.local/bin`.
- **Coverage impact metrics** — each package, file and function shows how many percentage points it costs the total. So it is obvious what to test next.
- **Colorized output** — coverage percentages on a red-to-green gradient.
- **CI summary** — writes a GitHub Step Summary with test results, source links, coverage, benchmark deltas and a Gantt chart of the pipeline.
- **One toolchain, one output shape** — every phase compiles with the gosmopolitan fork. And the only outputs are the fat APE and wasm. See [docs/MATRIX.md](docs/MATRIX.md).
- **The toolchain is built in** — the binary links the fork's go command, compiler, linker and standard library at one commit. Nothing is downloaded or extracted. See [docs/CI.md](docs/CI.md).
- **Web-backed build cache** — the gosmopolitan fork's `cmd/go` shares a build cache across CI runs on its own. See [docs/CACHE.md](docs/CACHE.md).
- **Build profile** — per-action timings: what the build spent its time on. See [docs/PROFILE.md](docs/PROFILE.md).
- **Vanity URL resolution** — resolves vanity-URL module dependencies via the Go proxy or go-import meta tags.
- **Go proxy/sumdb support** — honors `GOPROXY` and `GOSUMDB`, and fetches direct with sumdb off when neither is set. `GO_PROXY_CONFIG` is ignored.
- **No contact with golang.org** — neither go-toolchain nor the go command it embeds ever contacts golang.org or a host under it. A `golang.org/x` or `google.golang.org` module comes from its GitHub repository. See [docs/GOLANG-ORG.md](docs/GOLANG-ORG.md).
- **Generated code exclusion** — files carrying the standard `DO NOT EDIT.` marker are excluded from tests and coverage.
- **Release management** — `release` creates a GitHub release with checksums, structured notes and rolling tags.
- **Buildhost publishing** — CI publishes binaries to [buildhost](https://pazer.build) over OIDC, downloadable as raw binary, tar.gz, deb, Homebrew, npm or OCI.
- **Background update check** — a non-blocking check warns once when this binary is behind the latest published release. It never updates itself.
- **Build outputs only survive a green run** — `build/<target>` is deleted before the run, and again if it fails. See [docs/BUILD-OUTPUTS.md](docs/BUILD-OUTPUTS.md).

## GitHub Action Usage

Use the composite action in any `wow-look-at-my` org repo. Secrets come from [secret-server](https://github.com/wow-look-at-my/actions/tree/secret-server) over OIDC. So nothing is passed in:

```yaml
permissions:
  contents: write          # dependency-graph submission
  id-token: write          # secret-server and buildhost autorelease
  security-events: write   # CodeQL SARIF upload
  actions: read            # the all-builds guard scans the run's jobs
  checks: read             # the same guard, the head commit's check runs
  deployments: write       # autorelease registers a GitHub Deployment
  artifact-metadata: write # autorelease posts an artifact storage record

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: wow-look-at-my/go-toolchain@lkgb
```

The action fetches secrets, configures the Go proxy and private repo access, and wires up the web build cache. It then runs `go-toolchain matrix`, with a CodeQL `security-and-quality` analysis around the build. Every permission above is required. And the build fails without it — [docs/ACTION.md](docs/ACTION.md) says what each one is for.

**CodeQL** needs `security-events: write`. And the repo must have GitHub's *default* CodeQL setup disabled (*Settings → Code security → Code scanning → CodeQL → Default setup*). Opt out with `codeql: 'false'`.

**Autorelease.** Every executable binary the build produces publishes to buildhost on that branch. There is no switch. A build with no executable binary, such as a library module, publishes nothing and needs no publish grants.

**APE binfmt.** On a Linux runner the action registers a `binfmt_misc` entry. So the kernel starts a fat APE through `/bin/sh`. That is what makes a bare exec of one work. A runner that will not allow it gets a warning and builds as before — see [docs/ACTION.md](docs/ACTION.md).

### Inputs

| Input               | Type     | Default    | Description                                              |
|---------------------|----------|------------|----------------------------------------------------------|
| `json`              | string   | `false`    | Output coverage report as JSON                           |
| `generate`          | string   | `''`       | Run `go:generate` directives matching this hash          |
| `working-directory` | string   | `.`        | Working directory for the build. A run builds every module below its directory, except a nested module that a go-toolchain step in any workflow names as its working-directory: that step builds it, with its own inputs |
| `binary`            | string   | `''`       | Path to a pre-built go-toolchain binary (skips release download) |
| `targets`           | string   | `''`       | Comma-separated wasm targets to add (`wasm/js`, `wasm/wasip1`), plus the special value `cosmo`. Empty (the default) builds the APE alone |
| `cosmo-platforms`   | string   | `linux/amd64,darwin/arm64,windows/amd64` | Platforms the one fat APE covers. `all` covers everything the fork can emit |
| `cgo`               | string   | `false`    | Enable cgo: the fat APE's C compiles with cosmocc, which the action installs |
| `autorelease_args`  | string   | `''`       | Extra publish options as `key=value` pairs. Unknown keys fail the build |
| `service-args`      | string   | `''`       | Arguments the service starts the binary with, one on each line. Use with `create_service=true` |
| `install-args`      | string   | `''`       | Arguments the Debian package runs the binary with, as root, at install. One on each line |
| `remove-args`       | string   | `''`       | Arguments the Debian package runs the binary with, as root, at removal. One on each line |
| `allow-source-build` | string  | `false`    | Build go-toolchain from source when the buildhost binary is unavailable, instead of failing fast |
| `timeout`           | string   | `10`       | Timeout in minutes for the go-toolchain build step       |
| `codeql`            | string   | `true`     | Run CodeQL `security-and-quality` analysis around the build |

### Build-output hand-off

Every run hands `build/` off to later jobs in the same workflow run. Downstream jobs download it without naming it:

```yaml
- uses: wow-look-at-my/actions@cache-download#latest
  with:
    path: dist   # no name: self-discovers this run's hand-off
```

A run that saves several hand-offs needs an explicit `name: go-build-<uploader job id>`. See [docs/ACTION.md](docs/ACTION.md).

## CLI Usage

```bash
# Install
go install github.com/wow-look-at-my/go-toolchain@latest

# Run tests and build (default workflow)
go-toolchain

# A single fat APE covering Linux x64, macOS ARM64 and Windows x64 (the default)
go-toolchain matrix

# Pick the platforms this binary covers
go-toolchain matrix --cosmo-platforms linux/amd64,linux/arm64

# WebAssembly builds (browser/Node.js and WASI) alongside the APE
go-toolchain matrix --targets wasm/js,wasm/wasip1,cosmo

# WebAssembly alone, no APE
go-toolchain matrix --targets wasm/js,wasm/wasip1

# Run benchmarks independently
go-toolchain bench run --benchtime 5s --count 3

# Save benchmark results to git notes
go-toolchain bench save

# Compare benchmarks between commits
go-toolchain bench compare HEAD~3 HEAD

# Detect near-duplicate code
go-toolchain lint ./...

# Install binary to ~/.local/bin
go-toolchain install

# Show version and staleness info
go-toolchain version

# Print just the version number
go-toolchain version raw

# Print version info as JSON
go-toolchain version json


# Fail unless every named file is byte-identical to the earliest (CI's cross-host APE identity check)
go-toolchain verify-identical linux=ape/linux/go-toolchain darwin=ape/darwin/go-toolchain

# Create a GitHub release with checksums
go-toolchain release --tag v1.0.0
```

### Flags

#### Persistent flags (shared across subcommands)

| Flag             | Default     | Description                                          |
|------------------|-------------|------------------------------------------------------|
| `--json`         | `false`     | Output coverage as JSON                              |
| `-v`, `--verbose` | `false`    | Verbose output: debug log level, plus per-test output lines |
| `--generate`     | `''`        | Run `go:generate` directives matching this hash, for one run. A repo records its approvals in `go.mod` instead, as `go-toolchain:generate=<hash>` markers |
| `--threshold`    | `0.75`      | Similarity threshold for duplicate detection (0.0-1.0) |
| `--min-nodes`    | varies      | Minimum AST node count for duplicate detection       |
| `--cgo`          | `false`     | Enable cgo: the APE's C compiles with the cosmocc compiler of each architecture, which must be on PATH |
| `--count-generated` | `false`  | Count generated files in the file length check instead of skipping them |
| `--no-profile`   | `false`     | Skip the per-action build profile                    |

Debug output goes to stderr and info to stdout. Warnings and errors become `::warning`/`::error` annotations in GitHub Actions, and go to stderr everywhere else.

#### Root command flags

| Flag              | Default | Description                                                    |
|-------------------|---------|----------------------------------------------------------------|
| `--no-benchmark`  | `false` | Skip benchmarks after build                                    |
| `--benchtime`     | `''`    | Duration or count for each benchmark (e.g. `5s`, `1000x`)     |
| `-n`, `--count`   | `1`     | Number of times to run each benchmark                          |
| `--cpu`           | `''`    | GOMAXPROCS values to test with (comma-separated)               |

### Subcommands

- **`matrix`** — build the release APE, plus optional wasm targets
- **`bench`** — run and manage benchmarks
  - `run` — run benchmarks and show deltas vs stored results
  - `save` — run benchmarks and store results in git notes
  - `show [commit]` — show stored benchmark results (default: HEAD)
  - `compare <commit1> <commit2>` — compare benchmark results between commits
- **`lint`** — detect near-duplicate code blocks using AST comparison
- **`install`** — install the binary to `~/.local/bin`
- **`release`** — create a GitHub release with checksums and structured release notes
- **`version`** — show build version, the gosmopolitan commit this binary links, and staleness information
  - `raw` — print just the version number
  - `json` — print version info as JSON (version, commit, gosmopolitan commit, dates, staleness)
- **`verify-identical`** — fail unless every `<name>=<path>` argument names a byte-identical file

## Documentation

- [docs/PIPELINE.md](docs/PIPELINE.md) — what the default workflow does, step by step
- [docs/MATRIX.md](docs/MATRIX.md) — the one-binary APE build, and per-platform cross-compilation
- [docs/WASM.md](docs/WASM.md) — the `wasm/js` and `wasm/wasip1` targets
- [docs/CACHE.md](docs/CACHE.md) — build caching (now in gosmopolitan's cmd/go), and what this repo still checks
- [docs/PROFILE.md](docs/PROFILE.md) — the per-action build profile
- [docs/VET.md](docs/VET.md) — the custom vet analyzers
- [docs/DATS-PHASE.md](docs/DATS-PHASE.md) — CLI test suites
- [docs/VCS-STAMP.md](docs/VCS-STAMP.md) — the revision stamp, and the `GOFLAGS` `-ldflags` a build used to discard
- [docs/BUILD-OUTPUTS.md](docs/BUILD-OUTPUTS.md) — when `build/` artifacts are deleted
- [docs/ACTION.md](docs/ACTION.md) — the composite GitHub Action
- [docs/ORG-PINS.md](docs/ORG-PINS.md) — org dependencies: the pin check, and the buildhost run lock
- [docs/CMD.md](docs/CMD.md) — the commands and their phases: the snapshot, the raise past an advisory, and the outdated warning
- [docs/CI.md](docs/CI.md) — this repo's own CI workflow
- [docs/WARNINGS-GATE.md](docs/WARNINGS-GATE.md), [docs/BUILDHOST-MANIFEST.md](docs/BUILDHOST-MANIFEST.md)

## Development

```bash
# Run the tool on itself
go run ./src

# Build and test (runs mod tidy, vet, tests with coverage, then builds)
go-toolchain
```

## License

See repository for license details.
