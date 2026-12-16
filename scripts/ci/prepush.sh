#!/usr/bin/env bash
#
# scripts/ci/prepush.sh — the quick check a factory runs before it pushes.
#
# A work item's project names this command, and the factory runs it in the
# item's checkout after committing the round and before pushing it
# (docs/studio-fleet-factory/factory-prepush-check-spec.md). A failure here costs
# the round minutes: the output goes straight back to the implementer and nothing
# is pushed, instead of a twenty-minute CI round that fails at the end.
#
# It is not CI. It runs the Go packages the diff can affect, and the app's own
# analyzer and tests when the diff touches app/. CI still runs everything on
# every push and still decides whether a pull request is ready.
#
# The base to diff against comes from MARSHAL_CHECK_BASE, which the factory sets
# to the target branch's head. Running it by hand:
#
#   MARSHAL_CHECK_BASE=origin/main scripts/ci/prepush.sh
#
# The repository root is the script's own, so the command runs correctly from
# the checkout the factory hands it.

set -uo pipefail

repo_root=$(cd -P "$(dirname "$0")/../.." && pwd -P)
cd "$repo_root"

base=${MARSHAL_CHECK_BASE:-}
if [ -z "$base" ]; then
	printf 'prepush.sh: MARSHAL_CHECK_BASE is not set; it must name the base to diff against\n' >&2
	if [ "${MARSHAL_VERIFY_TYPED:-0}" = "1" ]; then
		printf 'prepush.sh: result=setup_failed\n' >&2
	fi
	exit 2
fi

# Typed result convention for the isolated verification runner:
#   exit 0 = passed, 1 = test failure, 2 = setup failure, 3 = unavailable.
# The final result= line is informational; the exit status is authoritative.
# The runner sets MARSHAL_VERIFY_TYPED=1 and maps those statuses. A legacy
# configured-command check runs this script without it and keeps the original
# behavior, so existing approvals are unaffected.
typed=${MARSHAL_VERIFY_TYPED:-0}
if [ "$typed" = "1" ] && { [ ! -f scripts/test.sh ] || [ ! -x scripts/test.sh ]; }; then
	printf 'prepush.sh: scripts/test.sh is missing or not executable; the check cannot run\n' >&2
	printf 'prepush.sh: result=setup_failed\n' >&2
	exit 2
fi

ran=()
failed=()

say() { printf 'prepush.sh: %s\n' "$*" >&2; }

# The files this checkout has touched against the base: committed, staged,
# unstaged and untracked, the same set `scripts/test.sh changed` reads.
changed_files() {
	{
		git diff --name-only "$base"...HEAD --
		git diff --name-only --
		git diff --cached --name-only --
		git ls-files --others --exclude-standard --
	} | sort -u
}

changed=$(changed_files)

# The Go packages the diff can affect, and everything that imports them. The Go
# mode refuses a base it cannot resolve, which is the behaviour we want here:
# a base that resolves to nothing would report a green run that proved nothing.
ran+=("scripts/test.sh changed --base $base")
say "running scripts/test.sh changed --base $base"
if ! scripts/test.sh changed --base "$base"; then
	failed+=("scripts/test.sh changed")
fi

# The app's own checks, only when the diff touches app/ and flutter is
# installed. A host without flutter cannot run them, and that is reported rather
# than turned into a failure: the project asked for a quick check, not for a
# toolchain it may not have.
if printf '%s\n' "$changed" | grep -E '^app/' >/dev/null; then
	if command -v flutter >/dev/null 2>&1; then
		ran+=("flutter analyze")
		say "running flutter analyze (app/ changed)"
		if ! (cd app && flutter analyze); then
			failed+=("flutter analyze")
		fi
		ran+=("flutter test")
		say "running flutter test (app/ changed)"
		if ! (cd app && flutter test); then
			failed+=("flutter test")
		fi
	elif [ "$typed" = "1" ]; then
		# The diff requires the app's checks and this host cannot run them: the
		# required portion is incomplete, which is unavailable rather than a
		# failure of the candidate. The runner reports this as unavailable.
		say "app/ changed but flutter is not on PATH; the required app checks cannot run"
		ran+=("(unavailable: flutter not on PATH)")
		unavailable=1
	else
		# A legacy configured-command check keeps the original behavior: the
		# project asked for a quick check, not a toolchain the host may lack.
		say "app/ changed but flutter is not on PATH; skipping flutter analyze and flutter test"
		ran+=("(skipped: flutter not on PATH)")
	fi
fi

if [ "${#ran[@]}" -gt 0 ]; then
	say "ran: ${ran[*]}"
fi
if [ "${#failed[@]}" -gt 0 ]; then
	say "failed: ${failed[*]}"
	if [ "$typed" = "1" ]; then say "result=test_failed"; fi
	exit 1
fi
if [ "${unavailable:-0}" -ne 0 ]; then
	say "result=unavailable"
	exit 3
fi
say "all checks passed"
if [ "$typed" = "1" ]; then say "result=passed"; fi
