# Faster checks for factory pull requests

Design, 12 December 2026. C1's **behaviour is implemented** (`ci-speed-1`,
13 December 2026) and its effect on real pull requests is **not yet measured**;
C2–C4 are not started.

Task 5 of plan 1 — the three proof pull requests — is waived by the operator's
decision of 13 December 2026: nothing is pushed to open them. The timings are
therefore measured from the **first real pull requests after this merges** (a
pull request opened from this head runs this workflow from the head, so the
`changes` job and the gating are live for it), and are written into
[`docs/testing-ci-audit.md`](../testing-ci-audit.md) and into the *Expected
effect* section below when they land.

## Order

| Plan | Milestone | Needs |
| --- | --- | --- |
| [1. Check what a change can affect](../marshal-factory/ea19cd7f3a0db1f7ad81d898a6ce7d1b/plan.md) | A pull request runs the Go packages and app work its diff can affect, and every required check still reports. | — |
| 2. Go packages in parallel | The Go job runs packages in parallel, after measuring that it does not bring back flakes. | — (not beside 1) |
| 3. Review while CI runs | The factory starts the reviewer when it pushes, not when CI finishes. | — |
| 4. Check before pushing | The factory runs a project's own quick check on the host before it pushes, and sends a failure straight back to the implementer. | — (not beside 3) |

## What a factory pull request waits for

Measured on the dozen `checks` runs of 12 December, 11:58–12:00 UTC, all
factory pull requests:

- **Wall time per run:** 12–19 minutes.
- **Waiting for a runner:** a job waited up to 12–13 minutes before it
  started.
  - The factory pushed 12 pull requests in two minutes, and each run has six
    jobs.
  - A free GitHub account runs 20 jobs at once.
- **Go tests and vet:** 9½–10½ minutes.
  - Almost all of it is one step: `go test -p=1 ./...`, which runs
    packages one at a time.
  - This document records why `-p=1` went in: to reduce load on the
    latency-budget tests, which CI now skips by name.
  - The whole suite runs in parallel locally in 2m50 warm.
- **App tests and Studio build:** about 8 minutes, on every pull request,
  including those that change no Dart.
  - `flutter test` is 4m47.
  - Setting up Flutter is 1½ minutes.
  - The drain journey and the web build are 1½ minutes together.
- **The other jobs:** 1–2 minutes each.

That is about 22 runner-minutes per run. During a burst of factory pull
requests, most of the wall time is the queue.

The factory adds its own serial waits on top:

- it starts the reviewer only after CI finishes;
- a failure CI finds costs a whole round: push, wait, fail, repair.

## Decisions

### C1. Check what a change can affect — implemented, measurement pending

- **A first job decides what to run.** It reads the pull request's changed
  files and says which areas they touch.
- **Every required check still reports.** A job with nothing to check runs one
  step that says so and passes, so the factory's expected checks still arrive.
- **Changes that mean "run everything":** `go.mod`, `go.sum`, the workflow,
  `scripts/test.sh`, and anything under `.github/`.
- **Go tests on a pull request** run the packages `scripts/test.sh changed
  --base <the PR's base>` selects. A push to `main` runs the whole suite.
- **The app job** runs when `app/`, `web/bridge/contract/`,
  `share/marshal/studio` or the workflow changed. The remote operator job
  needs its Studio build, so it follows the app job.

**As built:**

- `scripts/ci/changes.sh` is the selector. It reads changed paths on stdin
  (`git diff --name-only --no-renames`) and prints `go=`, `app=`, `all=` for
  `$GITHUB_OUTPUT`; `--all` answers a push to `main` or a `workflow_call`
  without reading stdin. It needs only the standard library and `git` — no
  marketplace action, no toolchain.
- A changed file is **Go work** when walking up from it reaches a directory
  that holds a tracked `*.go` file, because a package owns its directory and
  everything under it: `testdata/`, `//go:embed` sources and cgo files are
  inputs to that package's result. Nothing is classified by suffix alone.
- The **app work** rule is the design's list plus what the app and acceptance
  jobs build or execute (`web/bridge/`, `cmd/webbridge/`,
  `scripts/studio-smoke.sh`, `scripts/compress-studio.sh`, `scripts/e2e/`): a
  change to any of those must run the job that runs it. The webbridge trees
  widen the design's `web/bridge/contract/`, because the app job builds
  `./cmd/webbridge` and serves the Studio through it, and the acceptance job
  boots a real two-daemon deployment of both binaries — the only steps that
  exercise webbridge at runtime, and the ones a `web/bridge/*.go` or
  `cmd/webbridge/**` change would otherwise leave silently skipped.
- A third rule covers **a file a test reads that no package owns**. Walking up
  from `docs/tools/*.md`, `.marshal/skills/*.md` or the generated
  `app/lib/src/client/contract.g.dart` reaches no `.go` file, yet
  `internal/app`'s drift test, `internal/skills`'s project-skill tests and
  `web/bridge/contract/dartgen`'s currency test read them. The selector names
  those paths as Go work and `scripts/test.sh`'s `packages_for_files` maps the
  same paths onto the owning package, so the dependency cone is tested and the
  "nothing to test" pass cannot hide a real failure. Both halves are required:
  naming the path alone would select no package.
- `scripts/ci/changes_test.sh` is the selector's test — a Go-only change, an
  app-only change, a contract change, a bridge change, a webbridge command
  change, `go.mod`, `go.sum`, the workflow, the test runner, the selector
  itself, a docs-only change, an embedded file, the tools documentation, a
  project skill, the generated Dart contract, the app's scripts, the built
  Studio, a mixed change, an empty diff, `--all`, an unknown argument, and the
  three `packages_for_files` mappings the other half of the "a file a test
  reads" rule needs (a grep, since that half is awk inside a shell script). The
  `changes` job runs it before the selector decides anything, so a selector
  that has stopped selecting fails the pull request instead of quietly running
  less than it must.
- The job outputs are `needs.changes.outputs.{go,app,all,base}`; `base` is the
  merge base of the pull request's base branch and its head, which the Go job
  hands to `scripts/test.sh changed --base`.
- The jobs are wired as the decisions say: the Go job runs the whole suite on
  `all`, the selected packages otherwise, and `go vet ./...` either way; the
  app job and the remote operator job run their steps only for `app`, and each
  otherwise runs one step that says why and passes.
- `docs/testing-ci-audit.md` records the selection rules. The effect is
  **not yet measured**: task 5 of the plan would have observed three pull
  requests (a docs-only change, a Go-only change and an app change, with each
  job's time and all four required checks reported), and the operator waived
  it — nothing is pushed to open them. The first real pull requests after this
  merges are the measurement, and their numbers belong in the audit document
  and in *Expected effect* below.

### C2. Go packages in parallel — not started

- Measure first. Run the whole suite in parallel on a branch, many times on
  CI, and record any test that fails only in parallel.
- Then set `-p` to what the runner holds, fix or name what failed, and keep
  `-p=1` only for packages that need it.

### C3. Review while CI runs — not started

- When the factory pushes a round, it starts the reviewer on that head at
  once.
- The repair turn starts when both the review and CI have reported, and gets
  both, as it does today.
- A round is ready only when both pass, as today.

### C4. Check before pushing — not started

- A project may name a quick check command in its factory configuration. For
  Marshal that is `scripts/test.sh changed --base <target>`, plus the app's
  analyzer and tests when the diff touches `app/`.
- The factory runs it in the item's checkout before it pushes.
  - **On failure:** the output goes straight back to the implementer, in the
    same round, and nothing is pushed.
  - **On success:** it pushes as today.
- The command is bounded by a timeout. A timeout is reported, never treated
  as a pass.

## Non-goals

- **More runners.** A self-hosted runner, or moving development to a forge
  where one is safe, is a separate decision.
- **Changing what CI proves on `main`.** Pushes to `main` still run
  everything.

## Expected effect

- **A Go-only factory pull request:** from about 22 runner-minutes to a few,
  so the queue shrinks for every other run too.
- **A run of the whole Go suite:** from 10 minutes to about 3–4.
- **Each round:** the review's time no longer adds to CI's. A failure the
  host can find costs minutes, not a 15–20 minute round.
