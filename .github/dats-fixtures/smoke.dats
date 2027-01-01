# The smoke suite. A single file, run unchanged by every leg of the smoke job
# (.github/workflows/ci.yml), because a single APE is what every host downloads and
# the question. Is the same on all of them: does the published artifact boot, report
# the host it is actually on, and drive a whole pipeline here.
#
# Every leg runs it SANDBOXED, like every other suite. Turning isolation off is
# not available here and must not be reintroduced: the run-starter owns that
# decision. The suites exist to prove the shipped artifact behaves under the
# isolation a consumer gets.
#
# The APE is copied under an .exe name on every host. NT needs the suffix, a
# posix host does not care, and a single name is what keeps this file host-agnostic.

shared:
	copy:
		gt-ape.exe: ../../dist/go-toolchain

setup:
	- chmod +x {shared.gt-ape.exe}

tests:
	- desc: the shipped artifact carries the APE magic
	  cmd: 'head -c 6 {shared.gt-ape.exe}'
	  timeout: 30s
	  outputs:
		stdout:
			- "MZqFpD"

	# An APE is a valid PE, a valid ELF and a valid Mach-O at the same time, so the
	# payload each host selects has. To start here rather than in theory.
	- desc: the APE's payload runs on this host
	  cmd: '{shared.gt-ape.exe} version'
	  timeout: 60s
	  inputs:
		env:
			GO_TOOLCHAIN_BUILDHOST_URL: "http://127.0.0.1:1"
	  outputs:
		stdout:
			- "Version:"

	- desc: the APE prints usage under --help
	  cmd: '{shared.gt-ape.exe} --help'
	  timeout: 60s
	  inputs:
		env:
			GO_TOOLCHAIN_BUILDHOST_URL: "http://127.0.0.1:1"
	  outputs:
		stdout:
			- "Usage:"

	# What the APE detects decides every host-specific choice it makes: the
	# buildhost slot and the fork's bin/go suffix among them. GUESSED
	# means the measurement failed and the fallback answered, which reads
	# identically until something breaks. The pattern accepts only an answer
	# that agrees with the shell's own name for this host.
	- desc: the APE detects this host by measurement, and names the host the shell names
	  cmd: 'printf "%s|%s\n" "$({shared.gt-ape.exe} version host | head -1)" "$(uname -s)"'
	  timeout: 60s
	  inputs:
		env:
			GO_TOOLCHAIN_BUILDHOST_URL: "http://127.0.0.1:1"
	  outputs:
		stdout:
			0: "^host: (linux.*\\|Linux|darwin.*\\|Darwin|windows.*\\|(MINGW|MSYS|CYGWIN))"
		"!stdout":
			- "GUESSED"

	# The whole pipeline, driven by the APE, in a synthetic consumer module:
	# tidy resolves testify, vet type-checks, the test runs. The build writes a
	# binary.
	- desc: the full pipeline runs in a tiny module on this host
	  cmd: 'mkdir -p "$HOME"; cd "$(dirname {inputs.go.mod})"; chmod +x ./gt-under-test.exe; {shared.gt-ape.exe}'
	  timeout: 20m
	  inputs:
		env:
			# The pipeline caches the fork under $HOME, and the sandbox makes only this
			# test's own directory writable. Named here rather than inherited: bwrap
			# takes the host's home out of the mount namespace so the APE falls back to
			# somewhere writable, while seatbelt. Leaves the path visible and
			# read-only. The same command works on linux and is denied on darwin.
			HOME: "{outputs.home}"
			# The fork refuses to run any go command with CI set and no shared
			# cache configured. This is because a real CI build's cache decides
			# whether every other CI run recompiles. This build is a throwaway
			# module in a sandbox with no credentials and no network. It has no
			# cache to contribute and the refusal only says the runner is a
			# runner.
			CI: ""
			# The job's GITHUB_OUTPUT names a file outside the sandbox, and only the
			# job's own go-toolchain publishes the release this build is stamped with.
			GITHUB_OUTPUT: ""
		copy:
			gt-under-test.exe: ../../dist/go-toolchain
		files:
			go.mod: |
				module example.com/apesmoke

				go 1.24

				require github.com/stretchr/testify v1.11.1
			main.go: |
				// Package main is a tiny module used to smoke-test the
				// published APE on this runner's OS.
				package main

				import "fmt"

				// Greeting returns the smoke-test greeting.
				func Greeting(name string) string {
					return "hello, " + name
				}

				func main() {
					fmt.Println(Greeting("cosmo"))
				}
			main_test.go: |
				package main

				import (
					"testing"

					"github.com/stretchr/testify/require"
				)

				func TestGreeting(t *testing.T) {
					require.Equal(t, "hello, cosmo", Greeting("cosmo"))
				}
	  outputs:
		stdout:
			- "Build successful"
			# The module requires a testify release that newer ones follow, so the outdated check has to name it.
			- "outdated dependency: github.com/stretchr/testify is required at v1.11.1, and the newest version is "

	# A module that requires a dependency at a version a published advisory
	# covers. The pipeline raises the require, and the linked go command's tidy
	# writes go.sum for the raised version. The fork mark and the org require
	# come out as they went in.
	- desc: the pipeline raises a dependency past a published advisory
	  cmd: |
		set -eu
		mkdir -p "$HOME"
		cd "$(dirname {inputs.go.mod})"
		{shared.gt-ape.exe}
		cat go.mod
		ver=$(sed -n "s|^.*github.com/klauspost/compress \(v[0-9.]*\).*$|\1|p" go.mod | head -1)
		echo "required: $ver"
		cat go.sum
		grep -Eq "^github.com/klauspost/compress $ver (h1|git):[^[:space:]]+$" go.sum
		grep -Eq "^github.com/klauspost/compress $ver/go.mod (h1|git):[^[:space:]]+$" go.sum
		echo "go.sum holds the required version"
		if grep -Eq "^github.com/klauspost/compress v1\.19\.1[ /]" go.sum; then echo "go.sum still holds the vulnerable version"; fi
	  timeout: 20m
	  inputs:
		env:
			HOME: "{outputs.home}"
			CI: ""
			GITHUB_OUTPUT: ""
		files:
			go.mod: |
				module example.com/advisorysmoke

				go 1.24

				require (
					github.com/klauspost/compress v1.19.1
					github.com/stretchr/testify v1.11.1
					github.com/wow-look-at-my/go-containers v0.0.0 // go-toolchain:branch=master
				)

				godebug requires-go-toolchain=1
			main.go: |
				// Package main frames a word it knows, on a dependency a published advisory covers.
				package main

				import (
					"fmt"

					"github.com/klauspost/compress/s2"
					"github.com/wow-look-at-my/go-containers/set"
				)

				// Frame returns the s2 block of word when words holds it.
				func Frame(word string, words ...string) []byte {
					if !set.Of(words...).Contains(word) {
						return nil
					}
					return s2.Encode(nil, []byte(word))
				}

				func main() {
					fmt.Println(len(Frame("cosmo", "cosmo")))
				}
			main_test.go: |
				package main

				import (
					"testing"

					"github.com/stretchr/testify/require"
				)

				func TestFrame(t *testing.T) {
					require.NotEmpty(t, Frame("cosmo", "cosmo"))
					require.Nil(t, Frame("other", "cosmo"))
				}
	  outputs:
		stdout:
			- "advisories: raised github.com/klauspost/compress from v1.19.1 to "
			- "godebug requires-go-toolchain=1"
			- "github.com/wow-look-at-my/go-containers v0.0.0 // go-toolchain:branch=master"
			- "go.sum holds the required version"
			- "Build successful"
		"!stdout":
			- "required: v1.19.1"
			- "go.sum still holds the vulnerable version"

	# cgo through the shipped APE: the standard library it carries holds
	# runtime/cgo for both architectures, and cosmocc on this host compiles the
	# module's C. The built APE runs here and answers from C.
	- desc: a cgo module builds as a fat APE on this host and runs
	  cmd: 'mkdir -p "$HOME"; cd "$(dirname {inputs.go.mod})"; export PATH="/opt/cosmocc/bin:$PATH"; {shared.gt-ape.exe} matrix --cgo --no-benchmark && ./build/cgosmoke'
	  timeout: 20m
	  inputs:
		env:
			HOME: "{outputs.home}"
			CI: ""
			GITHUB_OUTPUT: ""
		files:
			go.mod: |
				module example.com/cgosmoke

				go 1.24
			main.go: |
				// Package main answers from C through cgo.
				package main

				/*
				static int triple(int n) { return 3 * n; }
				*/
				import "C"

				import "fmt"

				func main() {
					fmt.Println("c says", int(C.triple(14)))
				}
	  outputs:
		stdout:
			- "c says 42"

	# A directory that is neither a module nor a suite tree is the shipped
	# artifact's own refusal, and it has to arrive before any toolchain.
	# Is fetched for it. Pairing with uname keeps this test on every host.
	- desc: the APE names both halves where there is nothing to build
	  cmd: 'mkdir -p {outputs.rundir}; cd {outputs.rundir}; out=$({shared.gt-ape.exe} 2>&1); printf "%s|%s\n" "$(uname -s)" "$(printf "%s" "$out" | tr "\n" " ")"'
	  timeout: 5m
	  inputs:
		env:
			GO_TOOLCHAIN_BUILDHOST_URL: "http://127.0.0.1:1"
	  outputs:
		stdout:
			0: "^(Linux|Darwin|MINGW|MSYS|CYGWIN).*\\|.*no go.mod and no dats/ suites found"
