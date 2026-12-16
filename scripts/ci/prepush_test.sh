#!/usr/bin/env bash
#
# scripts/ci/prepush_test.sh — the shell test for scripts/ci/prepush.sh.
#
# It runs the real script against throwaway git checkouts, with a stub
# `scripts/test.sh` and a stub `flutter` standing in for the toolchains, so what
# is asserted is the orchestration: which checks a diff earns, and what the
# script says it ran.
#
#   scripts/ci/prepush_test.sh
#
# The three cases the plan names come first: a Go-only change, an app change, and
# an app change on a host with no flutter. Two more follow: a Go check that
# fails, and a run with no base to diff against.

set -uo pipefail

here=$(cd -P "$(dirname "$0")" && pwd -P)

failures=0
fail() { printf 'FAIL: %s\n' "$*" >&2; failures=$((failures + 1)); }
ok() { printf 'ok: %s\n' "$*" >&2; }

# fixture builds a git checkout holding prepush.sh where the repository holds
# it, plus stubs for the two toolchains. The stubs record how they were called.
fixture() {
	local dir=$1
	mkdir -p "$dir/scripts/ci" "$dir/bin"
	cp "$here/prepush.sh" "$dir/scripts/ci/prepush.sh"
	cat >"$dir/scripts/test.sh" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"${TEST_SH_LOG:?}"
exit "${TEST_SH_EXIT:-0}"
STUB
	cat >"$dir/bin/flutter" <<'STUB'
#!/usr/bin/env bash
printf 'flutter %s\n' "$*" >>"${FLUTTER_LOG:?}"
exit "${FLUTTER_EXIT:-0}"
STUB
	chmod +x "$dir/scripts/test.sh" "$dir/scripts/ci/prepush.sh" "$dir/bin/flutter"
	git -C "$dir" init -q
	git -C "$dir" config user.email test@example.invalid
	git -C "$dir" config user.name test
	printf 'root\n' >"$dir/README.md"
	git -C "$dir" add -A
	git -C "$dir" commit -qm base
}

# tools_only writes a PATH directory holding nothing but the tools prepush.sh
# and its stub need, so a host that happens to have flutter installed cannot
# satisfy the check: the case is about a host that has none.
tools_only() {
	local dir=$1 tool
	mkdir -p "$dir"
	for tool in env bash sh git sort grep dirname cat; do
		target=$(command -v "$tool") || {
			printf 'cannot find %s to build the fixture PATH\n' "$tool" >&2
			exit 1
		}
		ln -s "$target" "$dir/$tool"
	done
}

# commit_change commits path with content into the fixture's repository and
# prints the base the change was made against.
commit_change() {
	local dir=$1 path=$2 content=$3 base
	base=$(git -C "$dir" rev-parse HEAD)
	mkdir -p "$dir/$(dirname "$path")"
	printf '%s\n' "$content" >"$dir/$path"
	git -C "$dir" add -A
	git -C "$dir" commit -qm "$path"
	printf '%s' "$base"
}

# --- a Go-only change: the Go check runs, the app's does not ------------------

dir=$(mktemp -d)
fixture "$dir"
base=$(commit_change "$dir" internal/thing/thing.go 'package thing')
test_log=$dir/test.log
flutter_log=$dir/flutter.log
: >"$test_log"
: >"$flutter_log"
PATH="$dir/bin:$PATH" TEST_SH_LOG="$test_log" FLUTTER_LOG="$flutter_log" \
	MARSHAL_CHECK_BASE="$base" "$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 0 ]; then
	fail "a passing Go-only check exited $status: $(cat "$dir/err")"
else
	ok "a Go-only change passes"
fi
if ! grep -qx "changed --base $base" "$test_log"; then
	fail "the Go check was not run with the base: $(cat "$test_log")"
else
	ok "the Go check runs against the base"
fi
if [ -s "$flutter_log" ]; then
	fail "a Go-only change ran the app's checks: $(cat "$flutter_log")"
else
	ok "a Go-only change runs no app check"
fi
if ! grep -q "scripts/test.sh changed --base $base" "$dir/err"; then
	fail "the script did not say which Go check ran: $(cat "$dir/err")"
else
	ok "the script says which Go check ran"
fi
rm -rf "$dir"

# --- an app change: the app's analyzer and tests run too ----------------------

dir=$(mktemp -d)
fixture "$dir"
base=$(commit_change "$dir" app/lib/thing.dart 'void main() {}')
test_log=$dir/test.log
flutter_log=$dir/flutter.log
: >"$test_log"
: >"$flutter_log"
PATH="$dir/bin:$PATH" TEST_SH_LOG="$test_log" FLUTTER_LOG="$flutter_log" \
	MARSHAL_CHECK_BASE="$base" "$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 0 ]; then
	fail "a passing app change exited $status: $(cat "$dir/err")"
else
	ok "an app change passes"
fi
for want in "flutter analyze" "flutter test"; do
	if ! grep -qx "$want" "$flutter_log"; then
		fail "an app change did not run $want: $(cat "$flutter_log")"
	else
		ok "an app change runs $want"
	fi
done
if ! grep -q "ran: .*flutter analyze" "$dir/err" || ! grep -q "flutter test" "$dir/err"; then
	fail "the script did not say the app checks ran: $(cat "$dir/err")"
else
	ok "the script says the app checks ran"
fi
rm -rf "$dir"

# --- an app change on a host with no flutter: skipped, and said so -----------
#
# Two modes: a legacy configured-command check (no MARSHAL_VERIFY_TYPED) keeps
# the original skip-and-pass behavior, while the isolated verification runner
# sets MARSHAL_VERIFY_TYPED=1 and gets the typed unavailable result.

dir=$(mktemp -d)
fixture "$dir"
base=$(commit_change "$dir" app/lib/thing.dart 'void main() {}')
test_log=$dir/test.log
: >"$test_log"
# The stub flutter is deliberately not on this PATH.
shim=$(mktemp -d)
tools_only "$shim"
PATH="$shim" TEST_SH_LOG="$test_log" FLUTTER_LOG="$dir/flutter.log" \
	MARSHAL_CHECK_BASE="$base" "$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 0 ]; then
	fail "a legacy check without flutter exited $status, want 0 (skipped, passed): $(cat "$dir/err")"
else
	ok "a legacy check without flutter passes with the app checks skipped"
fi
if ! grep -q "skipping flutter analyze and flutter test" "$dir/err"; then
	fail "the legacy skip was not reported: $(cat "$dir/err")"
else
	ok "the legacy skip is reported"
fi
if ! grep -qx "changed --base $base" "$test_log"; then
	fail "the Go check did not run beside the missing toolchain: $(cat "$test_log")"
else
	ok "the Go check still runs"
fi
: >"$test_log"
PATH="$shim" TEST_SH_LOG="$test_log" FLUTTER_LOG="$dir/flutter.log" MARSHAL_VERIFY_TYPED=1 \
	MARSHAL_CHECK_BASE="$base" "$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 3 ]; then
	fail "a typed check without flutter exited $status, want 3 (unavailable): $(cat "$dir/err")"
else
	ok "a typed check without flutter reports the check unavailable"
fi
if ! grep -q "result=unavailable" "$dir/err"; then
	fail "the unavailable result was not typed: $(cat "$dir/err")"
else
	ok "the unavailable result is typed"
fi
if ! grep -qx "changed --base $base" "$test_log"; then
	fail "the Go check did not run beside the missing toolchain: $(cat "$test_log")"
else
	ok "the Go check still runs beside the missing toolchain"
fi
rm -rf "$dir" "$shim"

# --- a failing Go check: the script fails, and says what failed ---------------

dir=$(mktemp -d)
fixture "$dir"
base=$(commit_change "$dir" internal/thing/thing.go 'package thing')
test_log=$dir/test.log
: >"$test_log"
PATH="$dir/bin:$PATH" TEST_SH_LOG="$test_log" TEST_SH_EXIT=1 FLUTTER_LOG="$dir/flutter.log" \
	MARSHAL_VERIFY_TYPED=1 MARSHAL_CHECK_BASE="$base" "$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 1 ]; then
	fail "a failing Go check exited $status, want 1 (test failure)"
else
	ok "a failing Go check fails the script with test_failed"
fi
if ! grep -q "failed: scripts/test.sh changed" "$dir/err"; then
	fail "the script did not name the failing check: $(cat "$dir/err")"
else
	ok "the script names the failing check"
fi
if ! grep -q "result=test_failed" "$dir/err"; then
	fail "the test failure was not typed: $(cat "$dir/err")"
else
	ok "the test failure is typed"
fi
rm -rf "$dir"

# --- no base: the check cannot run, and says why ----------------------------

dir=$(mktemp -d)
fixture "$dir"
PATH="$dir/bin:$PATH" TEST_SH_LOG="$dir/test.log" FLUTTER_LOG="$dir/flutter.log" \
	MARSHAL_VERIFY_TYPED=1 "$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 2 ]; then
	fail "the check with no MARSHAL_CHECK_BASE exited $status, want 2 (setup failure)"
else
	ok "the check refuses to run with no base as a setup failure"
fi
if ! grep -q "MARSHAL_CHECK_BASE is not set" "$dir/err"; then
	fail "the missing base was not explained: $(cat "$dir/err")"
else
	ok "the missing base is explained"
fi
rm -rf "$dir"

# --- a missing test script: typed setup failure, legacy test failure ---------

dir=$(mktemp -d)
fixture "$dir"
base=$(commit_change "$dir" internal/thing/thing.go 'package thing')
rm -f "$dir/scripts/test.sh"
PATH="$dir/bin:$PATH" FLUTTER_LOG="$dir/flutter.log" MARSHAL_CHECK_BASE="$base" \
	"$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 1 ]; then
	fail "a legacy check with a missing test script exited $status, want 1 (test failure): $(cat "$dir/err")"
else
	ok "a legacy check with a missing test script keeps its test failure"
fi
PATH="$dir/bin:$PATH" FLUTTER_LOG="$dir/flutter.log" MARSHAL_VERIFY_TYPED=1 MARSHAL_CHECK_BASE="$base" \
	"$dir/scripts/ci/prepush.sh" 2>"$dir/err"
status=$?
if [ "$status" -ne 2 ]; then
	fail "a typed check with a missing test script exited $status, want 2 (setup failure)"
else
	ok "a typed check with a missing test script is a setup failure"
fi
if ! grep -q "result=setup_failed" "$dir/err"; then
	fail "the setup failure was not typed: $(cat "$dir/err")"
else
	ok "the setup failure carries its typed result"
fi
rm -rf "$dir"

if [ "$failures" -gt 0 ]; then
	printf '\n%d check(s) failed\n' "$failures" >&2
	exit 1
fi
printf '\nall checks passed\n' >&2
