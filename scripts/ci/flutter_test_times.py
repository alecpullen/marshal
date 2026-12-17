#!/usr/bin/env python3
"""Per-file timings and failures from `flutter test --reporter json`.

The app job runs its Dart tests in shards, and `--total-shards` /
`--shard-index` split the test *files* — so the cost of a shard is the cost of
the files it happened to get. Choosing the number of shards
(docs/ci-speed/design.md C5) therefore needs each file's own time, which the
machine-readable reporter carries: `time` is milliseconds since the run began,
so a file spans from its first `testStart` to its last `testDone`.

This reads that stream and prints each file's time, slowest first, and what
failed. It never decides the exit status: the step that runs `flutter test`
keeps that (`$?` before this runs).

Usage: flutter test --reporter json > out.json
       python3 scripts/ci/flutter_test_times.py out.json [--top N]
"""

import argparse
import json
import sys


def label(path):
    """A path the reader recognises: relative to the app directory."""
    marker = "/app/"
    if marker in path:
        return path.rsplit(marker, 1)[1]
    return path


def read(stream):
    """Per-suite spans, failures, and the run's own verdict."""
    suites = {}    # suite id -> label
    tests = {}     # test id -> (suite id, name)
    first = {}     # suite id -> earliest testStart time (ms)
    last = {}      # suite id -> latest testDone time (ms)
    failed = []    # test ids whose result was not success
    errors = {}    # test id -> first line of its error message
    verdict = None

    for line in stream:
        line = line.strip()
        if not line.startswith("{"):
            continue  # the tool prints plain progress lines too
        try:
            event = json.loads(line)
        except ValueError:
            continue
        kind = event.get("type")
        at = event.get("time", 0)
        if kind == "suite":
            suites[event["suite"]["id"]] = label(event["suite"].get("path") or "")
        elif kind == "testStart":
            test = event["test"]
            tests[test["id"]] = (test.get("suiteID"), test.get("name", ""))
            suite = test.get("suiteID")
            if suite not in first or at < first[suite]:
                first[suite] = at
        elif kind == "testDone":
            suite = tests.get(event.get("testID"), (None, ""))[0]
            if suite is not None and at > last.get(suite, 0):
                last[suite] = at
            if event.get("result") not in ("success", None) and not event.get("hidden"):
                failed.append(event.get("testID"))
        elif kind == "error":
            tid = event.get("testID")
            if tid not in errors:
                text = (event.get("error") or "").strip()
                errors[tid] = text.splitlines()[0] if text else ""
        elif kind == "done":
            verdict = bool(event.get("success"))

    spans = []
    for suite, name in suites.items():
        if suite in first and suite in last:
            spans.append((last[suite] - first[suite], name))
    spans.sort(reverse=True)

    failures = []
    for tid in failed:
        suite, name = tests.get(tid, (None, ""))
        failures.append((suites.get(suite, ""), name, errors.get(tid, "")))
    return spans, failures, verdict


def main():
    parser = argparse.ArgumentParser(description="Per-file flutter test timings.")
    parser.add_argument("report", nargs="?", default="-",
                        help="the JSON reporter's output ('-' for stdin)")
    parser.add_argument("--top", type=int, default=0,
                        help="show only the N slowest files (0 = all)")
    args = parser.parse_args()

    stream = sys.stdin if args.report == "-" else open(args.report, encoding="utf-8")
    with stream:
        spans, failures, verdict = read(stream)

    total = sum(ms for ms, _ in spans)
    shown = spans if args.top <= 0 else spans[:args.top]
    print(f"test files: {len(spans)}  test time: {total / 1000:.1f}s")
    if spans:
        print(f"slowest: {spans[0][1]} ({spans[0][0] / 1000:.1f}s)")
    print()
    for ms, path in shown:
        print(f"{ms / 1000:8.1f}s  {path}")
    if args.top > 0 and len(spans) > args.top:
        print(f"  ... and {len(spans) - args.top} faster files")

    if failures or verdict is False:
        print()
        print(f"failed tests: {len(failures)}")
        for path, name, error in failures:
            print(f"  {path}: {name}")
            if error:
                print(f"      {error}")
        return 1
    print()
    print("every test in this run passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
