# Tests for .github/scripts/build-from-github.sh, which the action runs to
# build the generators. A stub stands in for the go command and records its
# arguments, so no test here needs a network or a compiler.

tests:
	- desc: each build passes -trimpath, so the temporary checkout directory stays out of the build cache keys
	  cmd: |
		set -eu
		t=$(mktemp -d)
		git init --quiet "$t/repo"
		touch "$t/repo/go.mod"
		git -C "$t/repo" add go.mod
		git -C "$t/repo" -c user.name=test -c user.email=test@example.com commit --quiet -m init
		printf '%s\n' '#!/usr/bin/env bash' 'case "$*" in *"mod edit -json"*) echo "{}" ;; *) echo "$*" >> "$STUB_LOG" ;; esac' > "$t/go"
		chmod +x "$t/go"
		export STUB_LOG="$t/log" RUNNER_TEMP="$t"
		bash .github/scripts/build-from-github.sh "$t/go" "file://$t/repo" "" "$t/out" cmd/one cmd/two
		sed -e "s#$t#TMP#g" -e 's#build-from-github\.[A-Za-z0-9]*#CHECKOUT#' "$t/log"
	  outputs:
		stdout:
			- "-C TMP/CHECKOUT build -trimpath -o TMP/out/one ./cmd/one"
			- "-C TMP/CHECKOUT build -trimpath -o TMP/out/two ./cmd/two"

	- desc: a clone that fails is tried again, and the build goes on when it works
	  inputs:
		files:
			git.sh: |
				#!/usr/bin/env bash
				if [[ "$1" == clone ]]; then
					echo x >> "$STUB_FAILS"
					if [[ $(wc -l < "$STUB_FAILS") -le 2 ]]; then
						echo "fatal: unable to access the repository: Connection timed out" >&2
						exit 128
					fi
				fi
				exec "$REAL_GIT" "$@"
	  cmd: |
		set -eu
		t=$(mktemp -d)
		git init --quiet "$t/repo"
		touch "$t/repo/go.mod"
		git -C "$t/repo" add go.mod
		git -C "$t/repo" -c user.name=test -c user.email=test@example.com commit --quiet -m init
		printf '%s\n' '#!/usr/bin/env bash' 'case "$*" in *"mod edit -json"*) echo "{}" ;; *) echo "$*" >> "$STUB_LOG" ;; esac' > "$t/go"
		chmod +x "$t/go"
		REAL_GIT=$(command -v git)
		mkdir "$t/bin"
		cp {inputs.git.sh} "$t/bin/git"
		chmod +x "$t/bin/git"
		export STUB_LOG="$t/log" RUNNER_TEMP="$t" STUB_FAILS="$t/fails" REAL_GIT BUILD_FROM_GITHUB_RETRY=0
		PATH="$t/bin:$PATH" bash .github/scripts/build-from-github.sh "$t/go" "file://$t/repo" "" "$t/out" cmd/one 2> "$t/err"
		echo "clones: $(wc -l < "$t/fails" | tr -d ' ')"
		echo "said: $(grep -c 'failed. The next try is in 0 seconds.' "$t/err")"
		sed -e "s#$t#TMP#g" -e 's#build-from-github\.[A-Za-z0-9]*#CHECKOUT#' "$t/log"
	  outputs:
		stdout:
			- "clones: 3"
			- "said: 2"
			- "-C TMP/CHECKOUT build -trimpath -o TMP/out/one ./cmd/one"

	- desc: a ref the repository does not have ends the clone at once
	  cmd: |
		set -u
		t=$(mktemp -d)
		git init --quiet "$t/repo"
		touch "$t/repo/go.mod"
		git -C "$t/repo" add go.mod
		git -C "$t/repo" -c user.name=test -c user.email=test@example.com commit --quiet -m init
		export RUNNER_TEMP="$t" BUILD_FROM_GITHUB_RETRY=0
		bash .github/scripts/build-from-github.sh "$t/go" "file://$t/repo" v9.9.9 "$t/out" cmd/one 2>&1 | grep -c "has no ref v9.9.9"
	  outputs:
		stdout:
			- "1"
