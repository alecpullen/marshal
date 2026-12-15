#!/bin/sh
#
# scripts/ci/changes_test.sh — the selector's own test.
#
# Feeds fixture file lists to scripts/ci/changes.sh and asserts the flags it
# prints. The `changes` job runs this before it decides anything, so a selector
# that has stopped selecting fails the pull request instead of quietly running
# less than it must — the one failure a narrowed CI run must not have.
#
# The fixture paths are this repository's own, so the cases exercise the
# walk-up over the tree's actual Go package directories rather than a list of
# suffixes. A file moving house fails the case that names it, which is the
# point: the case is a claim about what this repository's diff can reach. The
# one exception is the built Studio, which no checkout tracks: it is generated
# by the app job and shipped by every install, so the case names where it is
# written rather than where it is committed.

set -eu

here=$(cd -P "$(dirname "$0")" && pwd -P)
selector="$here/changes.sh"
runner="$here/../test.sh"

passed=0
failed=0

# expect <go> <app> <all>: the selector's output for those flags.
expect() {
	printf 'go=%s\napp=%s\nall=%s\n' "$1" "$2" "$3"
}

report() {
	_name=$1
	_want=$2
	_got=$3
	if [ "$_got" = "$_want" ]; then
		passed=$((passed + 1))
		return 0
	fi
	failed=$((failed + 1))
	printf 'FAIL  %s\n' "$_name" >&2
	printf '  expected:\n' >&2
	printf '%s\n' "$_want" | sed 's/^/    /' >&2
	printf '  got:\n' >&2
	printf '%s\n' "$_got" | sed 's/^/    /' >&2
}

# check <name> <expected> <changed path>...
check() {
	_name=$1
	_want=$2
	shift 2
	_got=$(printf '%s\n' "$@" | sh "$selector") || _got="(the selector exited $?)"
	report "$_name" "$_want" "$_got"
}

# pin_mapping <the path as scripts/test.sh spells it> <the package it maps to>
#
# The other half of the "a file a test reads" rule is `packages_for_files` in
# scripts/test.sh, which is awk inside a shell script, so only a grep can pin
# it. It needs pinning: any touch of scripts/test.sh asks for the whole suite,
# so a dropped mapping passes its own pull request and then under-runs every
# later one that changes just that path.
pin_mapping() {
	if grep -F "$1" "$runner" | grep -qF "$2"; then
		passed=$((passed + 1))
		return 0
	fi
	failed=$((failed + 1))
	printf 'FAIL  scripts/test.sh maps %s to %s\n' "$1" "$2" >&2
}

# A Go-only change: the Go job tests the affected packages, the app job has
# nothing to do. Both still report.
check 'a Go-only change' "$(expect true false false)" \
	internal/agent/runner.go

# An app-only change: the app job runs, the Go suite cannot be affected.
check 'an app-only change' "$(expect false true false)" \
	app/lib/src/ui/tokens.dart app/pubspec.lock

# The wire contract: its generated Dart module is app work, the Go packages
# that read it are Go work.
check 'a contract change' "$(expect true true false)" \
	web/bridge/contract/agents.go

# The bridge and the command that serves the Studio through it: the app job's
# "The Studio is served" step builds `./cmd/webbridge` and runs the smoke script
# against it, and the acceptance job boots both binaries as real daemons. Those
# are the only steps that exercise webbridge at runtime, so a change to either
# tree must run them.
check 'a bridge change' "$(expect true true false)" web/bridge/webguard.go
check 'a webbridge command change' "$(expect true true false)" cmd/webbridge/main.go

# What is built or how it is tested changed: everything.
check 'go.mod' "$(expect true true true)" go.mod
check 'go.sum' "$(expect true true true)" go.sum
check 'the workflow' "$(expect true true true)" .github/workflows/go-checks.yml
check 'the test runner' "$(expect true true true)" scripts/test.sh
check 'the selector' "$(expect true true true)" scripts/ci/changes.sh

# Docs: no Go package and no app job can be affected, so the Go job has nothing
# to test and says so rather than skipping its check.
check 'a docs-only change' "$(expect false false false)" \
	docs/testing-ci-audit.md README.md

# A file a Go package embeds: the package's own tests read it, so it is Go work
# even though it is not a .go file.
check 'an embedded file' "$(expect true false false)" \
	internal/skills/builtin/brainstorming.md

# A file a package's tests read that no package owns. Neither the suffix rule
# nor the walk-up reaches these — no directory above them holds a .go file — so
# the selector names them, and `scripts/test.sh` maps them to the package whose
# test reads them. Without both halves the Go job would pass without running
# the drift test that can fail on the change.
check 'the tools documentation' "$(expect true false false)" \
	docs/tools/git.md
check 'a project skill' "$(expect true false false)" \
	.marshal/skills/marshal-reviewing-work.md
# The generated Dart module `dartgen_test.go` regenerates and compares. It is
# tracked, and it is app work too, so both jobs run.
check 'the generated Dart contract' "$(expect true true false)" \
	app/lib/src/client/contract.g.dart

# Both ends of the rule above: each path the selector names as Go work must
# still be mapped onto the package whose test reads it.
pin_mapping 'docs\/tools\/' 'internal/app/'
pin_mapping '\.marshal\/skills\/' 'internal/skills/'
pin_mapping 'app/lib/src/client/contract.g.dart' 'web/bridge/contract/dartgen/'

# A script the app job and the acceptance job run.
check 'the Studio smoke script' "$(expect false true false)" scripts/studio-smoke.sh
check 'the Studio compression step' "$(expect false true false)" scripts/compress-studio.sh
check 'an e2e script' "$(expect false true false)" scripts/e2e/run_e2e.py
check 'a screenshot script' "$(expect false true false)" scripts/ui-shots.sh

# The built Studio every install ships.
check 'the built Studio' "$(expect false true false)" share/marshal/studio/index.html

# One Go change among docs is still a Go change.
check 'a mixed change' "$(expect true false false)" \
	docs/testing-ci-audit.md internal/agent/runner.go

# Nothing changed at all: nothing to run, and both jobs pass saying so.
check 'no changed files' "$(expect false false false)"

# A push to main and the release ask for everything without reading stdin.
_all=$(sh "$selector" --all) || _all="(the selector exited $?)"
report '--all (a push to main, or the release)' "$(expect true true true)" "$_all"

# An argument it does not know is refused, not silently treated as "nothing".
if sh "$selector" --nonsense >/dev/null 2>&1; then
	failed=$((failed + 1))
	printf 'FAIL  an unknown argument is refused\n' >&2
else
	passed=$((passed + 1))
fi

printf 'changes_test.sh: %s passed, %s failed\n' "$passed" "$failed"
[ "$failed" -eq 0 ] || exit 1
