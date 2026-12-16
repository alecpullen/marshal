#!/bin/sh
#
# scripts/ci/app_test_shard_test.sh — the app shard selector's own test.
#
# scripts/ci/app_test_shard.sh decides which Dart tests run in which shard, so
# a bug in it skips tests silently — the one failure sharded CI must not have
# (docs/ci-speed/design.md C5: nothing inside the app is skipped by path). The
# `changes` job runs this before anything else is decided, as it does the
# change selector's test.
#
# The cases assert the two properties that matter — every file lands in exactly
# one shard, and no file is dropped — over a fixture tree of the shapes this
# repository has (a top-level test, a nested one, a name with a space, and the
# two browser-only forms), and then over this repository's own `app/test`, so a
# change to the default directory or the file pattern fails here.

set -eu

here=$(cd -P "$(dirname "$0")" && pwd -P)
sharder="$here/app_test_shard.sh"
root=$(cd -P "$here/../.." && pwd -P)

passed=0
failed=0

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

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# A tree with the shapes the real one has. `@TestOn('browser')` marks the
# suites a bare `flutter test` skips on the VM; `@TestOn('vm')` and a mention of
# browser in a comment or a string are ordinary files that must still run.
mkdir -p "$work/test/ui" "$work/test/kit" "$work/test/client"
printf '@TestOn("vm")\nvoid main() {}\n' >"$work/test/top_test.dart"
printf 'void main() {}\n' >"$work/test/kit/field_test.dart"
printf 'void main() {}\n' >"$work/test/kit/name with space_test.dart"
printf 'void main() {}\n' >"$work/test/ui/nested_test.dart"
printf '// a browser-only suite\n@TestOn('"'"'browser'"'"')\nvoid main() {}\n' \
	>"$work/test/client/web_only_test.dart"
printf '// mentions @TestOn('"'"'browser'"'"') in a comment only\nvoid main() {}\n' \
	>"$work/test/client/mentions_browser_test.dart"
# Not a test file: `flutter test` does not run it and neither does a shard.
printf 'void main() {}\n' >"$work/test/client/helper.dart"

all_expected='test/client/mentions_browser_test.dart
test/kit/field_test.dart
test/kit/name with space_test.dart
test/top_test.dart
test/ui/nested_test.dart'

# shard <index> <total>: the paths that shard prints.
shard() {
	sh "$sharder" "$1" "$2" "$work"
}

# Every file in exactly one shard, and every file somewhere: the union over the
# shards is the whole list, in order, with nothing repeated or missing.
union=$(for i in 0 1 2 3; do shard "$i" 4; done | LC_ALL=C sort)
report 'the shards together are every runnable file, once' "$all_expected" "$union"

report 'shard 0 of 1 is everything' "$all_expected" "$(shard 0 1)"

# The deal is by sorted position: the first file to shard 0, the second to
# shard 1, and so on. It is stated as its own case because a change to the
# order would move files between shards without dropping any.
report 'shard 0 of 3' 'test/client/mentions_browser_test.dart
test/top_test.dart' "$(shard 0 3)"
report 'shard 1 of 3' 'test/kit/field_test.dart
test/ui/nested_test.dart' "$(shard 1 3)"
report 'shard 2 of 3' 'test/kit/name with space_test.dart' "$(shard 2 3)"

# The browser-only suite is in no shard: naming it explicitly fails the run.
report 'a browser-only suite is in no shard' '' \
	"$(for i in 0 1 2 3; do shard "$i" 4; done | grep 'web_only' || true)"

# The shard index and the total are checked rather than trusted: a typo that
# silently ran nothing would leave the gate green over an untested app.
status_of() {
	if sh "$sharder" "$@" >/dev/null 2>&1; then
		echo 'exit 0'
	else
		echo "exit $?"
	fi
}
report 'an index past the last shard is an error' 'exit 2' "$(status_of 3 3 "$work")"
report 'a non-numeric index is an error' 'exit 2' "$(status_of x 3 "$work")"
report 'zero shards is an error' 'exit 2' "$(status_of 0 0 "$work")"

# And over this repository's own app: every test file lands in exactly one
# shard of three, and the count is the number of `*_test.dart` files under
# test/ minus the browser-only suites a bare `flutter test` skips.
if [ -d "$root/app/test" ]; then
	all=$(cd "$root/app" && find test -name '*_test.dart' -print | LC_ALL=C sort)
	expected_n=$(printf '%s\n' "$all" | grep -c . || true)
	union=$(for i in 0 1 2; do sh "$sharder" "$i" 3 "$root/app"; done | LC_ALL=C sort)
	got_n=$(printf '%s\n' "$union" | grep -c . || true)
	unique_n=$(printf '%s\n' "$union" | sort -u | grep -c . || true)
	browser_n=$(cd "$root/app" && grep -rl -F "@TestOn('browser')" test |
		grep -c '_test\.dart$' || true)
	report 'the app: every test file in exactly one shard of three' \
		"$((expected_n - browser_n)) files, $((expected_n - browser_n)) unique" \
		"$got_n files, $unique_n unique"
else
	printf 'SKIP  the app tree is not here: %s/app/test\n' "$root" >&2
fi

printf '%d passed, %d failed\n' "$passed" "$failed"
[ "$failed" -eq 0 ]
