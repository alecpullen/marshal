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
# Three rules keep the selection honest:
#
#   - A Go package owns its directory *and everything under it*, because
#     `//go:embed` and `testdata/` are inputs to that package's test result. A
#     changed file is Go-relevant when walking up from it reaches a directory
#     that holds a tracked `*.go` file — or the repository root does, since a
#     root-level package owns everything below it. Nothing here guesses at
#     suffixes.
#   - A file a package's *tests read* is Go-relevant even though no package
#     owns it: `docs/tools/*.md` is read by `internal/app`'s drift test,
#     `.marshal/skills/*.md` by `internal/skills`'s, and the generated Dart
#     module `app/lib/src/client/contract.g.dart` by
#     `web/bridge/contract/dartgen`'s currency test. No walk-up from those
#     reaches a `.go` file, so they are named here and mapped to their package
#     in `scripts/test.sh`'s `packages_for_files` — one rule, both ends. This
#     is not covered by the suffix rule or the walk-up, and a change to one of
#     them would otherwise pass the Go job without running the test that reads
#     it.
#   - Everything that changes what is built or how it is tested asks for
#     everything: the root module file, the workflow, `scripts/test.sh`, and
#     this selector itself. Over-running costs a few minutes; under-running
#     reports a green check that proved nothing.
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
# Single-quoted so the trap reads `scratch` when it fires rather than now, and
# guarded so an empty value never becomes `rm -rf ""`.
trap '[ -z "$scratch" ] || rm -rf "$scratch"' EXIT INT TERM

# The directories that hold a Go package, which is where the walk-up starts.
git -C "$root" ls-files '*.go' >"$scratch/go-files"
cat >"$scratch/paths"

awk -v gofiles="$scratch/go-files" '
	function tf(v) { return v ? "true" : "false" }

	BEGIN {
		while ((getline line < gofiles) > 0) {
			# A root-level `main.go` has no directory to strip: it owns the
			# root, which is the empty prefix. Keying it by its file name would
			# register a directory no ancestor can ever match.
			if (!sub(/\/[^\/]*$/, "", line)) line = ""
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
		# ships and serves, and the scripts those steps run. The webbridge
		# trees are app work too, because the app step "The Studio is served"
		# builds `./cmd/webbridge` and serves the Studio through it, and the
		# acceptance job boots a real deployment of both binaries — those are
		# the only steps that exercise that binary at runtime.
		if (path == "app" || path ~ /^app\//) a = 1
		if (path == "web/bridge" || path ~ /^web\/bridge\//) a = 1
		if (path == "cmd/webbridge" || path ~ /^cmd\/webbridge\//) a = 1
		if (path == "share/marshal" || path ~ /^share\/marshal\//) a = 1
		if (path == "scripts/ui-shots.sh") a = 1
		if (path == "scripts/studio-smoke.sh") a = 1
		if (path == "scripts/compress-studio.sh") a = 1
		if (path == "scripts/e2e" || path ~ /^scripts\/e2e\//) a = 1

		# Files that a package tests read but no package owns: no walk-up from
		# them reaches a .go file, so they are named here. `scripts/test.sh`
		# maps the same paths to the packages whose tests read them.
		if (path == "docs/tools" || path ~ /^docs\/tools\//) g = 1
		if (path == ".marshal/skills" || path ~ /^\.marshal\/skills\//) g = 1
		# The generated Dart module: `dartgen_test.go` regenerates it and fails
		# when the committed copy is stale. It sits under app/, which is app
		# work only, and no Go package owns it.
		if (path == "app/lib/src/client/contract.g.dart") g = 1

		# A Go package owns its directory and everything below it.
		if (path ~ /\.go$/) g = 1
		dir = path
		while (sub(/\/[^\/]*$/, "", dir)) {
			if (dir in godir) {
				g = 1
				break
			}
		}
		if (("" in godir)) g = 1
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
