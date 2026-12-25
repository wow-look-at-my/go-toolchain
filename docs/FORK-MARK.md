# The fork mark (`src/cmd/forkmark.go`)

Depth for the "Fork mark" line in the [README](../README.md#features).

A module this pipeline builds is built by the gosmopolitan fork: `GOOS=cosmo`, org dependencies at a placeholder version, the fork's language additions. Upstream go builds it incorrect or not at all. The pipeline therefore makes upstream go refuse the module by name.

Before `go mod tidy`, the pipeline writes one line into the module's `go.mod` when it is missing, and logs that it did:

```
godebug requires-go-toolchain=1 // upstream go cannot build this module: run go-toolchain
```

Upstream go knows no `godebug` setting of that name. Every upstream go command in the module, `go build` and `go test` included, then ends with:

```
go: error loading go.mod:
go.mod:5: unknown godebug "requires-go-toolchain"
```

The fork's go command accepts the line and puts it in no binary. See `docs/FORK-MARK.md` in gosmopolitan.

## `go test` under the name go (`src/cmd/testgate.go`)

This binary is the go command when it runs under the name go. That command accepts the mark, so it refuses `go test` in a marked module itself:

```
go: go test does not run in a module that go-toolchain builds (/src/m/go.mod has godebug requires-go-toolchain=1): run go-toolchain
```

A bare `go test` skips vet, the coverage gate and the dats suites. The pipeline names itself to the go command for its own test and benchmark phases: `runner.GoTest` sets `GO_TOOLCHAIN_PIPELINE_TEST`. The standalone go command of gosmopolitan refuses in the same way and reads the same variable (`cmd/go/internal/test/forkmark.go` there). A new name for it goes into both repositories, or the fork refuses the tests of this pipeline. Every other go command, and `go test` in a module with no mark, runs as before.

## Rules

- There is no flag that leaves the line out.
- In CI a missing line is a dirty tree. The run fails as it does for any other repair. Run `go-toolchain` locally and commit the line.
- The line marks the main module. A module that depends on a marked module is not refused for it.
- No test here runs an upstream go. `src/cmd/forkmark_test.go` holds down the line the pipeline writes, and the fork's `godebug_fork_only.txt` holds down that the fork accepts it.
