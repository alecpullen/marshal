#!/bin/sh
#
# scripts/ci/changes.sh — what can this change affect?
#
# Reads changed paths, one per line, on stdin — `git diff --name-only
# --no-renames <base>...HEAD` is what the workflow feeds it — and prints the
# three lines `$GITHUB_OUTPUT` takes:
#
#   go=true      a Go test run can be affected by this diff
#   app=true     the app/Studio job can be affected by this diff
#   all=true     the whole Go suite and the whole app job must run
#
# `--all` answers for a push to `main` or a `workflow_call` (the release)
# without reading stdin. Any other argument is an error.
#
# Why: docs/ci-speed/design.md C1. A pull request runs only what its diff can
# reach, a push to `main` still runs everything, and every required check still
# reports, because a check that never reports holds the factory's item in
# "checking" forever.
#
# Two rules keep the selection honest:
#
#   - A Go package owns its directory *and everything under it*, because
#     `//go:embed` and `testdata/` are inputs to that package's test result. A
#     changed file is Go-relevant when walking up from it reaches a directory
#     that holds a tracked `*.go` file. Nothing here guesses at suffixes.
#   - Everything that changes what is built or how it is tested asks for
#     everything: a module file, the workflow, `scripts/test.sh`, and this
#     selector itself. Over-running costs a few minutes; under-running reports
#     a green check that proved nothing.
#
# Only the standard library and `git` are used: this runs first, on every pull
# request, and must not need a marketplace action or a toolchain.

set -eu

root=$(cd -P "$(dirname "$0")/../.." && pwd -P)

forced=false
for arg in "$@"; do
	case "$arg" in
	--all) forced=true ;;
	*)
		printf 'changes.sh: unknown argument %s (--all)\n' "$arg" >&2
		exit 2
		;;
	esac
done

if [ "$forced" = true ]; then
	printf 'go=true\napp=true\nall=true\n'
	exit 0
fi

scratch=$(mktemp -d)
# The path is baked into the trap: a variable would be gone by the time the
# EXIT trap fires.
trap "rm -rf '$scratch'" EXIT INT TERM

# The directories that hold a Go package, which is where the walk-up starts.
git -C "$root" ls-files '*.go' >"$scratch/go-files"
cat >"$scratch/paths"

awk -v gofiles="$scratch/go-files" '
	function tf(v) { return v ? "true" : "false" }

	BEGIN {
		while ((getline line < gofiles) > 0) {
			sub(/\/[^\/]*$/, "", line)
			godir[line] = 1
		}
		close(gofiles)
		all = 0
		g = 0
		a = 0
	}

	{
		path = $0
		sub(/\r$/, "", path)
		if (path == "") next

		name = path
		sub(/.*\//, "", name)

		# What is built, or how it is tested, changed: nothing the selection
		# could narrow. A nested module file (a fixture) only needs the Go
		# suite; the root one redraws the whole build.
		if (name == "go.mod" || name == "go.sum" || name == "go.work" ||
		    name == "go.work.sum") {
			g = 1
			if (path == name) all = 1
		}
		if (path == ".github" || path ~ /^\.github\//) all = 1
		if (path == "scripts/test.sh" || path ~ /^scripts\/ci\//) all = 1

		# The app job builds and tests the Studio: the Flutter app, the wire
		# contract its generated Dart module comes from, the built Studio it
		# ships and serves, and the scripts those steps run.
		if (path == "app" || path ~ /^app\//) a = 1
		if (path == "web/bridge/contract" || path ~ /^web\/bridge\/contract\//) a = 1
		if (path == "share/marshal" || path ~ /^share\/marshal\//) a = 1
		if (path == "scripts/ui-shots.sh") a = 1
		if (path == "scripts/studio-smoke.sh") a = 1
		if (path == "scripts/e2e" || path ~ /^scripts\/e2e\//) a = 1

		# A Go package owns its directory and everything below it.
		if (path ~ /\.go$/) g = 1
		dir = path
		while (sub(/\/[^\/]*$/, "", dir)) {
			if (dir in godir) {
				g = 1
				break
			}
		}
	}

	END {
		# The whole suite and the whole app job travel together: a change that
		# means "run everything" is one nothing may narrow.
		if (all) {
			g = 1
			a = 1
		}
		printf "go=%s\napp=%s\nall=%s\n", tf(g), tf(a), tf(all)
	}
' "$scratch/paths"
