#!/bin/sh
#
# scripts/ci/app_test_shard.sh — one shard's share of the app's Dart tests.
#
#   app_test_shard.sh INDEX TOTAL [APP_DIR]
#
# Prints the files for that shard, one path per line, relative to APP_DIR (the
# app directory by default) so a `flutter test` run from there can take them.
# INDEX is 0-based, TOTAL is the number of shards.
#
# The list is the one a bare `flutter test` runs: every `*_test.dart` under
# test/, minus the browser-only suites `@TestOn('browser')` marks. A bare run
# skips those on the VM, but naming one explicitly is a hard "No tests were
# found." failure (exit 79), which would fail a shard over a file that must not
# run. Nothing else is left out: every Dart test runs whenever the app job
# runs (docs/ci-speed/design.md C5).
#
# This splits *files* between shards rather than using `flutter test`'s own
# `--total-shards`/`--shard-index`. Those shard the tests *within* each file:
# every shard still loads (compiles) every file, and the runner then runs a
# slice of each suite's tests. Compiling is 42% of this suite's work, measured
# locally, and a third-shard run that got a third of the tests still paid 80%
# of the compile time (docs/testing-ci-audit.md). Handing each shard its own
# files splits the compile work too, so more shards cost only their own setup.
#
# Sorted-path round robin is the deal: deterministic, no timing table to keep
# current, and as balanced as the alternatives measured — file size does not
# track test time here (correlation 0.02).
set -eu

index=${1:-}
total=${2:-}
dir=${3:-app}

case "$index" in
'' | *[!0-9]*)
	printf 'shard index must be a number, got "%s"\n' "$index" >&2
	exit 2
	;;
esac
case "$total" in
'' | *[!0-9]*)
	printf 'shard total must be a number, got "%s"\n' "$total" >&2
	exit 2
	;;
esac
if [ "$total" -lt 1 ]; then
	printf 'there must be at least one shard, got %s\n' "$total" >&2
	exit 2
fi
if [ "$index" -ge "$total" ]; then
	printf 'shard index %s is not in 0..%s\n' "$index" "$((total - 1))" >&2
	exit 2
fi

# Every file `flutter test` would run, sorted by path, minus the browser-only
# suites. The path is relative to the app directory, which is what the caller
# runs `flutter test` from. The annotation is matched as an annotation — at the
# start of a line, quoted either way — so a file that only mentions it in a
# comment or a string still runs.
files=$(
	cd "$dir"
	find test -name '*_test.dart' -print | LC_ALL=C sort |
		while read -r file; do
			grep -q -E "^[[:space:]]*@TestOn\(['\"]browser['\"]\)" "$file" ||
				printf '%s\n' "$file"
		done
)

printf '%s\n' "$files" | awk -v shard="$index" -v shards="$total" '
	$0 != "" { if (count % shards == shard) print; count++ }
'
