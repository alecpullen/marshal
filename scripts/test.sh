#!/usr/bin/env bash
#
# scripts/test.sh — run the tests that are worth running, at the scope you ask
# for. Modes trade coverage for latency:
#
#   changed   (default) only the packages your diff can affect, uncached
#   quick     the whole suite with -short          (~2 min warm cache, heavy scenarios skipped)
#   full      the whole suite uncached             (2m50 warm, ~9m cold)
#   budgets   the 12 wall-clock latency budgets    (needs an idle laptop)
#   ci        the three CI jobs, in order          (what a PR must pass)
#
# Everything after the mode that is not `--base`/`--go-only` is passed through to
# `go test`. Name a package and the mode covers only that one; name none and
# `quick`/`full` cover ./... while `budgets` covers its own two packages:
#
#   scripts/test.sh                                # what did my working tree touch?
#   scripts/test.sh changed --base origin/main     # ... compared with a specific ref
#   scripts/test.sh quick ./internal/acp           # -short, that package only
#   scripts/test.sh full -run TestSnapshot         # ./..., one test name
#   scripts/test.sh budgets
#   scripts/test.sh ci --go-only                   # skip the web and usability jobs
#
# `quick` leaves Go's test cache on, so a repeat run is only as slow as what
# changed; pass -count=1 to force the whole suite.
#
# The base ref also reads BASE_REF and must resolve: an explicit --base that does
# not is an error, not an empty green run. See docs/testing-ci-audit.md for the
# measurements behind these modes.

set -euo pipefail

# -P: the physical path, so it matches the absolute Dir `go list` reports even
# from a symlinked checkout.
repo_root=$(cd -P "$(dirname "$0")/.." && pwd -P)
cd "$repo_root"

# tree-sitter (internal/repo/symbols.go) links a C library, so every build and
# test in this repository needs cgo.
export CGO_ENABLED=1

# The named wall-clock latency budgets. CI excludes them because a shared runner
# cannot honour an absolute millisecond threshold; `budgets` runs exactly them,
# on a machine that can.
readonly latency_tests='^Test(NoticeCallBudget|ControlCallBudget|AnswerCallBudget|ResponseBarrierBudget|SettingsCallBudget|NoteCallBudget|BrowserCallBudget|EndCallBudget|StackBusyFlipBudget|StackPatchApplyBudget|StackRoundTripBudget|AKeyPressOverThePipeBudget)$'
readonly budget_packages='./internal/acp ./internal/app/tui'

# How many packages `full` and `ci` test at once. The hosted Go job runs on a
# 4-vCPU ubuntu runner, and this number is what that runner holds; a laptop with
# more cores is not a reason to hand CI more, because the point is that local
# and CI runs agree. CI_GO_PARALLELISM overrides it for a measurement.
readonly parallel_packages_limit=${CI_GO_PARALLELISM:-4}

# The packages that keep `-p=1` while everything else runs in parallel: each
# one either shares a scarce resource with its siblings or measures time under
# load, so running it beside another package's tests makes it flaky or wrong.
# Every entry carries the reason it is here — an entry without one is just a
# slower suite. Measured on a 4-vCPU emulation of the hosted runner; see
# docs/testing-ci-audit.md.
serial_packages=(
	# A real daemon child per test, whose viewer turns are timed against a
	# fixture provider. Beside the whole suite on four CPUs it lost a file
	# watcher event once and read a cancelled request's body as a provider
	# failure once, two of ten runs, both here — so it runs alone. About 18s.
	./test/daemon
)

# The header comment is the help text: print it up to the first line that is not
# a comment, so the two cannot drift apart.
usage() {
	awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
}

die() {
	printf 'test.sh: %s\n' "$1" >&2
	exit 2
}

# ---------------------------------------------------------------------------
# changed: the packages the working tree can affect, plus everything that
# imports them.
# ---------------------------------------------------------------------------

# Package directories, one "import/path|/absolute/dir" line each.
list_packages() {
	go list -f '{{.ImportPath}}|{{.Dir}}' ./...
}

# The files this checkout has touched: committed since the base ref, staged,
# unstaged and untracked. Duplicates are removed.
#
# Renames matter in both directions: `--name-only` prints only the new path, so a
# file moved out of a package would leave that package untested — and it is the
# package that just lost a symbol whose tests break. `--name-status -M` names
# both sides of an R/C entry; every other status names one path in $2.
changed_files() {
	local base=${1:-}
	{
		if [ -n "$base" ]; then
			git diff --name-status -M "$base"...HEAD
		fi
		git diff --name-status -M
		git diff --cached --name-status -M
		git ls-files --others --exclude-standard
	} | awk -F'\t' '
		$1 ~ /^[RC][0-9]*$/ { print $2; print $3; next }
		NF >= 2 { print $2; next }
		NF == 1 { print $1 }
	' | sort -u
}

# The package owning each changed file. A file below a package directory
# (`testdata/`, `static/`, `builtin/`) belongs to its nearest package ancestor:
# `//go:embed` and testdata are both inputs to that package's test result. A
# file under no package (docs, scripts) maps to nothing.
packages_for_files() {
	awk -F'|' -v root="$repo_root/" '
		NR == FNR { pkgdir[$2] = $1; next }
		{
			dir = root $0
			sub(/\/[^\/]*$/, "", dir)
			while (dir != "" && !(dir in pkgdir)) {
				if (!sub(/\/[^\/]*$/, "", dir)) break
			}
			if (dir != "" && (dir in pkgdir)) print pkgdir[dir]
		}
	' "$1" "$2" | sort -u
}

# Transitive dependents: a package is affected when it is changed itself or when
# one of its dependencies is. `go list -test -deps` records each package's
# transitive closure and adds its test variants, so a package whose *test*
# imports something you changed is caught too. The synthetic variants
# (`x.test`, `x [x.test]`, `x_test [x.test]`) are attributed to the package they
# test rather than tested as targets of their own.
affected_packages() {
	awk -F'|' -v knownfile="$1" -v hitfile="$2" '
		FILENAME == knownfile { known[$1] = 1; next }
		FILENAME == hitfile { hit[$1] = 1; next }
		{
			name = $1
			sub(/ .*/, "", name)
			sub(/\.test$/, "", name)
			if (!(name in known)) {
				# An external test package (x_test) belongs to x.
				base = name
				sub(/_test$/, "", base)
				if (base == name || !(base in known)) next
				name = base
			}
			if (name in hit) { mark[name] = 1; next }
			n = split($2, deps, " ")
			for (i = 1; i <= n; i++) {
				if (deps[i] in hit) { mark[name] = 1; break }
			}
		}
		END { for (p in mark) print p }
	' "$1" "$2" "$3" | sort -u
}

run_changed() {
	local scratch
	scratch=$(mktemp -d)
	# The path is baked into the trap: a function-local variable would be gone by
	# the time the EXIT trap fires.
	# shellcheck disable=SC2064
	trap "rm -rf '$scratch'" EXIT

	# A base the caller named must resolve. Degrading to "nothing changed" would
	# report a green run that executed no tests at all, which is the one failure a
	# test runner must not have; only the implicit origin/main default may fall
	# back, and it says so.
	if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
		if $base_explicit; then
			die "base ref '$base' is not a commit"
		fi
		printf 'test.sh: base ref %s not found; checking the working tree only\n' "$base" >&2
		base=''
	fi

	list_packages >"$scratch/packages"
	changed_files "$base" >"$scratch/files"
	packages_for_files "$scratch/packages" "$scratch/files" >"$scratch/direct"

	if [ ! -s "$scratch/files" ]; then
		printf 'test.sh: nothing changed against %s\n' "${base:-the working tree}" >&2
		return 0
	fi
	if [ ! -s "$scratch/direct" ]; then
		printf 'test.sh: %s file(s) changed against %s, none of them under a Go package\n' \
			"$(wc -l <"$scratch/files" | tr -d ' ')" "${base:-the working tree}" >&2
		# The backticks are the text a person reads, not a substitution.
		# shellcheck disable=SC2016
		printf 'test.sh: a Go test run cannot cover those; `scripts/test.sh ci` can\n' >&2
		return 0
	fi

	go list -test -deps -f '{{.ImportPath}}|{{join .Deps " "}}' ./... >"$scratch/deps"
	affected_packages "$scratch/packages" "$scratch/direct" "$scratch/deps" >"$scratch/affected"

	printf 'test.sh: %s changed package(s) against %s; testing %s affected\n' \
		"$(wc -l <"$scratch/direct" | tr -d ' ')" "${base:-the working tree}" \
		"$(wc -l <"$scratch/affected" | tr -d ' ')" >&2
	sed 's/^/  /' "$scratch/affected" >&2

	# -count=1 because the point of this mode is a real result for the cone, not
	# a cached report for packages whose inputs changed. The cone is what keeps
	# that honest run cheap.
	# shellcheck disable=SC2046
	go test -count=1 -timeout 20m "$@" $(cat "$scratch/affected")
}

# ---------------------------------------------------------------------------
# The suite, in two phases
# ---------------------------------------------------------------------------

# The suite's two target lists, one import path per line: "$1" receives every
# package in ./... except the serial group, "$2" receives the group.
#
# `go list` writes into a file instead of being piped into the caller's array. A
# process substitution's exit status never reaches `mapfile`, and `go list`
# without -e drops a package it cannot load from its output while printing the
# error to stderr — so a pipe would hand `go test` a short list, or an empty one,
# and report a green run that never tested the package that does not build. That
# is the one failure a test runner must not have (`run_changed` says so too).
# Under `set -e` a redirect into a file makes the failure fatal instead.
list_go_targets() {
	local parallel_out=$1 serial_out=$2
	local scratch dir pkg pkgdir want
	local -a serial_dirs=()
	scratch=$(mktemp)
	# The path is baked into the trap: a function-local variable would be gone by
	# the time the EXIT trap fires.
	# shellcheck disable=SC2064
	trap "rm -f '$scratch'" EXIT

	go list -f '{{.ImportPath}}|{{.Dir}}' ./... >"$scratch"

	for dir in ${serial_packages[@]+"${serial_packages[@]}"}; do
		if [ ! -d "$repo_root/${dir#./}" ]; then
			die "serial package '$dir' is not a directory"
		fi
		# -P: physical, so it matches the absolute Dir `go list` reports.
		serial_dirs+=("$(cd -P "$repo_root/${dir#./}" && pwd -P)")
		# A serial entry that is not a package would match nothing and quietly
		# leave the package it meant to hold in the parallel phase.
		if ! awk -F'|' -v want="$dir" -v root="$repo_root/" '
			index($2, root) == 1 { if ("./" substr($2, length(root) + 1) == want) found = 1 }
			END { exit !found }
		' "$scratch"; then
			die "serial package '$dir' is not a package in ./..."
		fi
	done

	: >"$parallel_out"
	: >"$serial_out"
	while IFS='|' read -r pkg pkgdir; do
		want=false
		for dir in ${serial_dirs[@]+"${serial_dirs[@]}"}; do
			if [ "$pkgdir" = "$dir" ]; then
				want=true
				break
			fi
		done
		if $want; then printf '%s\n' "$pkg" >>"$serial_out"; else printf '%s\n' "$pkg" >>"$parallel_out"; fi
	done <"$scratch"
}

# The whole suite as the Go job runs it: everything the runner holds at once,
# then the serial group alone. "$@" goes to both phases, so -count=1, -timeout,
# -run and the CI latency-test exclusion apply to each. Two `go test`
# invocations means -timeout bounds each phase, not the step: the job's own
# `timeout-minutes` has to cover both.
run_go_suite() {
	local -a parallel=() serial=()
	local scratch pkg
	scratch=$(mktemp -d)
	# shellcheck disable=SC2064
	trap "rm -rf '$scratch'" EXIT

	list_go_targets "$scratch/parallel" "$scratch/serial"
	while IFS= read -r pkg; do parallel+=("$pkg"); done <"$scratch/parallel"
	while IFS= read -r pkg; do serial+=("$pkg"); done <"$scratch/serial"

	# `go test` with no target is an error, but the failure it must never be is
	# an exit 0 that tested nothing.
	if [ "${#parallel[@]}" -eq 0 ]; then
		die 'go list named no package to test'
	fi

	printf 'test.sh: %s package(s) at -p=%s\n' "${#parallel[@]}" "$parallel_packages_limit" >&2
	go test -p="$parallel_packages_limit" "$@" "${parallel[@]}"

	if [ "${#serial[@]}" -gt 0 ]; then
		printf 'test.sh: %s serial package(s) at -p=1\n' "${#serial[@]}" >&2
		go test -p=1 "$@" "${serial[@]}"
	fi
}

# ---------------------------------------------------------------------------
# Modes
# ---------------------------------------------------------------------------

mode=${1:-changed}
if [ "$#" -gt 0 ]; then shift; fi

case "$mode" in
changed | quick | full | budgets | ci) ;;
-h | --help | help) usage; exit 0 ;;
*) die "unknown mode '$mode' (changed, quick, full, budgets, ci)" ;;
esac

# Pull our own flags out; everything else belongs to `go test`. A bare `--` is
# accepted and dropped so `full -- -run X` cannot be mistaken for a go flag.
go_only=false
base=${BASE_REF:-origin/main}
# A base the caller named must resolve, so that a typo cannot turn into a green
# run that tested nothing. The implicit origin/main default is allowed to fall
# back to the working tree.
base_explicit=false
if [ -n "${BASE_REF:-}" ]; then base_explicit=true; fi
args=()
while [ "$#" -gt 0 ]; do
	case "$1" in
	--)
		shift
		;;
	--go-only) go_only=true; shift ;;
	--base | --base=*)
		if [ "$1" = '--base' ]; then
			case "${2-}" in
			'' | -*) die '--base needs a ref' ;;
			esac
			base=$2
			shift 2
		else
			base=${1#--base=}
			[ -n "$base" ] || die '--base needs a ref'
			shift
		fi
		base_explicit=true
		;;
	*)
		args+=("$1")
		shift
		;;
	esac
done
if [ "${#args[@]}" -gt 0 ]; then set -- "${args[@]}"; else set --; fi

# Did the caller name packages, or only pass flags? Appending ./... to a call that
# already named one would silently widen it to the whole suite — the opposite of
# what `quick ./internal/acp` asks for. A flag's value (`-run TestStack`) is a
# bare word, so only path-shaped words count as packages.
names_packages() {
	local arg
	for arg in "$@"; do
		case "$arg" in
		./* | ../* | /* | .) return 0 ;;
		esac
	done
	return 1
}

case "$mode" in
changed)
	run_changed "$@"
	;;
quick)
	# -short keeps every state and theme in the TUI sweep but cuts the size
	# matrix, and skips the heavy Git, crash-recovery and process-integration
	# scenarios listed in docs/testing-ci-audit.md.
	if names_packages "$@"; then
		go test -short -timeout 20m "$@"
	else
		go test -short -timeout 20m "$@" ./...
	fi
	;;
full)
	if names_packages "$@"; then
		go test -count=1 -timeout 20m "$@"
	else
		# The same two phases as `ci`, so a green local run means what the Go
		# job means; a named package is run as given, because the caller asked
		# for exactly that.
		run_go_suite -count=1 -timeout 20m "$@"
	fi
	;;
budgets)
	# Wall-clock thresholds: run these with no other work on the machine.
	if names_packages "$@"; then
		go test -count=1 -p=1 -timeout 20m -run "$latency_tests" "$@"
	else
		# shellcheck disable=SC2086
		go test -count=1 -p=1 -timeout 20m -run "$latency_tests" "$@" $budget_packages
	fi
	;;
ci)
	# The Go job, then vet; the remaining two jobs only with the full run. The
	# Go job is what `.github/workflows/go-checks.yml` runs: `scripts/test.sh ci
	# --go-only` there is this same function, so the packages named serial here
	# are serial in CI too.
	run_go_suite -count=1 -timeout 20m -skip "$latency_tests" "$@"
	go vet ./...
	if $go_only; then
		exit 0
	fi

	go build ./cmd/marshal
	USABILITY_REQUIRE_BINARY=1 go test ./test/usability/... -run TestScripted -v -count=1 -timeout 5m
	;;
esac
