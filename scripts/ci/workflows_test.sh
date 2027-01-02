#!/bin/sh
#
# scripts/ci/workflows_test.sh — the rules of docs/home-gitea/feature-spec.md
# on the workflow files.
#
# Usage: sh scripts/ci/workflows_test.sh [DIR], DIR being .github/workflows.
# Exit 0 when they hold, 1 with one line for each fault.
#
# A step or job that only GitHub can run says so with
# `github.server_url == 'https://github.com'`. This checks that the jobs on
# GitHub-hosted desktop images, every artifact step, and every job of
# release.yaml carry that condition; that the six required checks exist and are
# not GitHub-only; and that every Flutter step names the same version. It then
# checks itself against one small faulty fixture per rule, so a rule that stops
# firing fails here rather than passing quietly.

set -eu

here=$(cd -P "$(dirname "$0")" && pwd -P)
root=$(cd -P "$here/../.." && pwd -P)

check_dir() {
    python3 - "$1" <<'PY'
import glob
import os
import re
import sys

import yaml

GH = re.compile(r"github\.server_url\s*==\s*'https://github\.com'")
REQUIRED = (
    "Go tests and vet",
    "App tests and Studio build",
    "Installer and release config",
    "Scripted usability",
    "The update helper's fixture",
    "Remote operator acceptance (plan 7)",
)

faults = []
named = {}
flutter = []


def has_gh(cond):
    return isinstance(cond, str) and bool(GH.search(cond))


def strings(node):
    if isinstance(node, str):
        yield node
    elif isinstance(node, bool):
        return
    elif isinstance(node, (int, float)):
        yield str(node)
    elif isinstance(node, list):
        for item in node:
            yield from strings(item)
    elif isinstance(node, dict):
        for key, value in node.items():
            yield from strings(key)
            yield from strings(value)


def desktop_platforms(job):
    """Runs-on and matrix values naming a macOS or Windows runner."""
    values = list(strings(job.get("runs-on")))
    matrix = (job.get("strategy") or {}).get("matrix")
    if matrix:
        values += list(strings(matrix))
    return [v for v in values if re.search(r"macos|windows", v, re.I)]


directory = sys.argv[1]
files = sorted(
    glob.glob(os.path.join(directory, "*.yml"))
    + glob.glob(os.path.join(directory, "*.yaml"))
)
if not files:
    faults.append(f"{directory}: no workflow files found")

for path in files:
    base = os.path.basename(path)
    try:
        with open(path, encoding="utf-8") as handle:
            doc = yaml.safe_load(handle)
    except Exception as exc:  # noqa: BLE001 - report any parse failure
        faults.append(f"{base}: cannot parse: {exc}")
        continue
    if not isinstance(doc, dict) or not isinstance(doc.get("jobs"), dict):
        faults.append(f"{base}: has no jobs mapping")
        continue
    for job_id, job in doc["jobs"].items():
        if not isinstance(job, dict):
            continue
        cond = job.get("if")
        name = job.get("name")
        if not isinstance(name, str) or not name:
            name = str(job_id)
        named.setdefault(name, []).append((base, job_id, job))
        if base == "release.yaml" and not has_gh(cond):
            faults.append(f"{base}: job '{job_id}' has no GitHub condition")
        platforms = desktop_platforms(job)
        if platforms and not has_gh(cond):
            faults.append(
                f"{base}: job '{job_id}' runs on {', '.join(platforms)} "
                "without the GitHub condition"
            )
        steps = job.get("steps")
        if not isinstance(steps, list):
            steps = []
        for index, step in enumerate(steps, 1):
            if not isinstance(step, dict):
                continue
            uses = step.get("uses")
            uses = uses if isinstance(uses, str) else ""
            where = f"{base}: job '{job_id}' step {index}"
            if uses.startswith("actions/upload-artifact") or uses.startswith(
                "actions/download-artifact"
            ):
                if not has_gh(step.get("if")):
                    faults.append(
                        f"{where} uses {uses} without the GitHub condition"
                    )
            with_ = step.get("with")
            if isinstance(with_, dict) and "flutter-version" in with_:
                flutter.append((str(with_["flutter-version"]), where))

for required in REQUIRED:
    hits = named.get(required, [])
    if not hits:
        faults.append(f"required check '{required}' names no job")
        continue
    for base, job_id, job in hits:
        if has_gh(job.get("if")):
            faults.append(
                f"required check '{required}' is job '{job_id}' in {base}, "
                "which has the GitHub condition"
            )

versions = sorted({version for version, _ in flutter})
if len(versions) > 1:
    detail = ", ".join(f"{version} at {where}" for version, where in flutter)
    faults.append(f"Flutter versions differ between steps: {detail}")

if faults:
    for fault in faults:
        print(fault, file=sys.stderr)
    sys.exit(1)
PY
}

# selftest runs this script against one small faulty fixture per rule, and
# against a clean baseline that must pass. A faulty fixture that passes is a
# rule that has stopped firing.
selftest() {
    tmp=$(mktemp -d)
    # Single-quoted so the trap reads `tmp` when it fires.
    # shellcheck disable=SC2064
    trap "rm -rf '$tmp'" EXIT INT TERM

    base="$tmp/base"
    mkdir -p "$base"
    cat >"$base/go-checks.yml" <<'YAML'
name: checks
on: push
jobs:
  go:
    name: Go tests and vet
    runs-on: ubuntu-latest
    steps:
      - run: "true"
  app:
    name: App tests and Studio build
    runs-on: ubuntu-latest
    steps:
      - uses: actions/upload-artifact@v4
        if: github.server_url == 'https://github.com'
        with:
          name: fixture
          path: fixture
      - uses: subosito/flutter-action@v2
        with:
          channel: stable
          flutter-version: '3.50.0'
  release-config:
    name: Installer and release config
    runs-on: ubuntu-latest
    steps:
      - run: "true"
  usability:
    name: Scripted usability
    runs-on: ubuntu-latest
    steps:
      - run: "true"
  drain-fixture:
    name: The update helper's fixture
    runs-on: ubuntu-latest
    steps:
      - run: "true"
  remote-operator:
    name: Remote operator acceptance (plan 7)
    runs-on: ubuntu-latest
    steps:
      - uses: subosito/flutter-action@v2
        with:
          channel: stable
          flutter-version: '3.50.0'
YAML

    bad=0

    if ! WORKFLOWS_TEST_SELF=1 sh "$0" "$base" >/dev/null 2>&1; then
        printf 'selftest: the clean baseline failed\n' >&2
        bad=1
    fi

    # A job on a macOS runner without the condition, named directly.
    d="$tmp/direct-desktop"
    mkdir -p "$d"
    cp "$base/go-checks.yml" "$d/go-checks.yml"
    cat >>"$d/go-checks.yml" <<'YAML'
  mac:
    name: Mac job
    runs-on: macos-latest
    steps:
      - run: "true"
YAML
    if WORKFLOWS_TEST_SELF=1 sh "$0" "$d" >/dev/null 2>&1; then
        printf 'selftest: a direct macos job without the condition passed\n' >&2
        bad=1
    fi

    # The same reached through the matrix.
    d="$tmp/matrix-desktop"
    mkdir -p "$d"
    cp "$base/go-checks.yml" "$d/go-checks.yml"
    cat >>"$d/go-checks.yml" <<'YAML'
  matrixed:
    name: Matrix job
    runs-on: ${{ matrix.os }}
    strategy:
      matrix:
        os: [ubuntu-latest, macos-latest]
    steps:
      - run: "true"
YAML
    if WORKFLOWS_TEST_SELF=1 sh "$0" "$d" >/dev/null 2>&1; then
        printf 'selftest: a matrix macos job without the condition passed\n' >&2
        bad=1
    fi

    # An artifact step without the condition.
    d="$tmp/artifact"
    mkdir -p "$d"
    grep -v "if: github.server_url" "$base/go-checks.yml" >"$d/go-checks.yml"
    if WORKFLOWS_TEST_SELF=1 sh "$0" "$d" >/dev/null 2>&1; then
        printf 'selftest: an artifact step without the condition passed\n' >&2
        bad=1
    fi

    # A release.yaml job without the condition.
    d="$tmp/release-job"
    mkdir -p "$d"
    cp "$base/go-checks.yml" "$d/go-checks.yml"
    cat >"$d/release.yaml" <<'YAML'
name: release
on: push
jobs:
  release:
    runs-on: ubuntu-latest
    steps:
      - run: "true"
YAML
    if WORKFLOWS_TEST_SELF=1 sh "$0" "$d" >/dev/null 2>&1; then
        printf 'selftest: a release.yaml job without the condition passed\n' >&2
        bad=1
    fi

    # A required check that no job has.
    d="$tmp/missing-check"
    mkdir -p "$d"
    sed "s/name: Remote operator acceptance (plan 7)/name: Some other job/" \
        "$base/go-checks.yml" >"$d/go-checks.yml"
    if WORKFLOWS_TEST_SELF=1 sh "$0" "$d" >/dev/null 2>&1; then
        printf 'selftest: a missing required check passed\n' >&2
        bad=1
    fi

    # A required check whose job is GitHub-only.
    d="$tmp/gated-check"
    mkdir -p "$d"
    sed "s/^    name: Go tests and vet$/    name: Go tests and vet\n    if: github.server_url == 'https:\/\/github.com'/" \
        "$base/go-checks.yml" >"$d/go-checks.yml"
    if WORKFLOWS_TEST_SELF=1 sh "$0" "$d" >/dev/null 2>&1; then
        printf 'selftest: a GitHub-only required check passed\n' >&2
        bad=1
    fi

    # Two Flutter versions.
    d="$tmp/flutter-version"
    mkdir -p "$d"
    sed "0,/flutter-version: '3.50.0'/s//flutter-version: '3.49.0'/" \
        "$base/go-checks.yml" >"$d/go-checks.yml"
    if WORKFLOWS_TEST_SELF=1 sh "$0" "$d" >/dev/null 2>&1; then
        printf 'selftest: mismatched Flutter versions passed\n' >&2
        bad=1
    fi

    rm -rf "$tmp"
    trap - EXIT INT TERM
    return "$bad"
}

if [ "${WORKFLOWS_TEST_SELF:-0}" = "1" ]; then
    check_dir "${1:?a workflow directory is required}"
    exit $?
fi

dir=${1:-"$root/.github/workflows"}
status=0
check_dir "$dir" || status=1
selftest || status=1
exit "$status"
