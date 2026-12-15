# CI speed 1: check what a change can affect

Factory: `key: ci-speed-1`, `needs: []`, `notAlongside: [ci-speed-2]`.

A pull request runs only the Go packages and app work its diff can affect. A
push to `main` still runs everything. Every required check still reports a
result, so the factory's expected checks always arrive.

- **Design:** [design.md](../design.md), C1.
- **Authored against:** `main` at `3b01a687c`.
- **Executed as:** one commit per task, `ci-speed-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The workflow.** `.github/workflows/go-checks.yml` runs on pushes to
   `main`, on every pull request, and as a reusable workflow
   (`workflow_call`, used by the release workflow). Its jobs:
   - `go` ("Go tests and vet");
   - `drain-fixture` ("The update helper's fixture");
   - `usability` ("Scripted usability");
   - `app` ("App tests and Studio build");
   - `remote-operator` ("Remote operator acceptance (plan 7)", which needs
     `go` and `app` and downloads the app job's `studio-web-appjob`
     artifact);
   - `release-config` ("Installer and release config").
2. **The factory's required checks** on strix are the four names "Go tests and
   vet", "Scripted usability", "App tests and Studio build" and "Installer and
   release config", as `check_run`s from GitHub Actions (app 15368). A check
   that never reports holds an item in *checking*.
3. **Affected packages.** `scripts/test.sh changed --base REF` lists changed
   files against the base and maps them to packages. It adds every package
   that depends on one, using `go list -test -deps`, and tests that set. It
   refuses a base that does not resolve.
4. **Timings** are in [design.md](../design.md).

## Decisions

1. **A `changes` job** runs first. It reads the changed files and outputs
   `go`, `app` and `all` flags. Only the standard library and `git` are
   used: a short shell step, with no marketplace action.
   - **On a pull request:** the files changed between the PR's base and its
     head, which needs the base fetched.
   - **On a push to `main` and on `workflow_call`:** `all=true`.
   - **`all=true` also** when `go.mod`, `go.sum`, `.github/**`,
     `scripts/test.sh` or `scripts/ci/**` changed.
2. **`app=true`** when `app/**`, `web/bridge/contract/**`, `share/marshal/**`,
   `scripts/ui-shots.sh` or anything under `.github/` changed, or `all`.
3. **The Go job.**
   - **With `all`:** the whole suite, as today.
   - **Otherwise:** `scripts/test.sh changed --base <base sha>` with the same
     `-skip` list and timeout.
   - **If nothing is affected:** the job passes, saying so.
   - `go vet ./...` still runs on every pull request. It takes 16 seconds.
4. **The app job** runs its steps only when `app=true`. Otherwise it runs
   one step that says no app files changed, and passes. The job always runs,
   so its check always reports.
5. **The remote operator job** runs when `app=true` or `all`. Otherwise it
   passes the same way. It is not one of the factory's required checks.
6. **The other jobs** are short and run as today.
7. **A test of the selector.** `scripts/ci/changes_test.sh` runs the
   selection against fixture file lists and asserts the flags. CI runs it in
   the `changes` job before it decides.

## Non-goals

- Changing `-p=1`, which is plan 2.
- Skipping a job by not running it: a required check must always report.

## Contracts

- `scripts/ci/changes.sh`: reads changed paths on stdin and prints
  `go=…`, `app=…` and `all=…` lines.
- `scripts/ci/changes_test.sh`.
- Job outputs `needs.changes.outputs.{go,app,all}`.

## Tasks

1. **The selector and its test.** Write `scripts/ci/changes.sh` and its test,
   covering:
   - a Go-only change;
   - an app-only change;
   - a contract change (app and Go);
   - a `go.mod` change (all);
   - a workflow change (all);
   - a docs-only change (neither app nor Go, and the Go job passes with
     nothing to test).
2. **The `changes` job** wired into the workflow, with the base fetched.
3. **The Go job** follows the flags (Decision 3).
4. **The app and remote operator jobs** follow the flags (Decisions 4 and 5).
5. **Prove it on three pull requests** opened from this branch's head: a
   docs-only change, a Go-only change and an app change. Record in the PR
   description each job's time and that all four required checks reported.
6. **Documentation.** Update `docs/testing-ci-audit.md` with the selection
   rules and the measured times, and the `ci` mode's description in
   `scripts/test.sh` if it changes. Mark C1 done in `docs/ci-speed/design.md`.

## Verification

`sh scripts/ci/changes_test.sh`, `shellcheck scripts/ci/*.sh`, and the three
pull requests in task 5.
