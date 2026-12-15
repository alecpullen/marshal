# Faster checks for factory pull requests

Draft design, 12 December 2026.

## Order

| Plan | Milestone | Needs |
| --- | --- | --- |
| [1. Check what a change can affect](plans/2026-12-12-ci-speed-1-affected-checks-plan.md) | A pull request runs the Go packages and app work its diff can affect, and every required check still reports. | — |
| [2. Go packages in parallel](plans/2026-12-12-ci-speed-2-parallel-go-plan.md) | The Go job runs packages in parallel, after measuring that it does not bring back flakes. | — (not beside 1) |
| [3. Review while CI runs](plans/2026-12-12-ci-speed-3-review-beside-ci-plan.md) | The factory starts the reviewer when it pushes, not when CI finishes. | — |
| [4. Check before pushing](plans/2026-12-12-ci-speed-4-prepush-check-plan.md) | The factory runs a project's own quick check on the host before it pushes, and sends a failure straight back to the implementer. | — (not beside 3) |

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
  - `docs/testing-ci-audit.md` records why `-p=1` went in: to reduce load on
    the latency-budget tests, which CI now skips by name.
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

### C1. Check what a change can affect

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

### C2. Go packages in parallel

- Measure first. Run the whole suite in parallel on a branch, many times on
  CI, and record any test that fails only in parallel.
- Then set `-p` to what the runner holds, fix or name what failed, and keep
  `-p=1` only for packages that need it.

### C3. Review while CI runs

- When the factory pushes a round, it starts the reviewer on that head at
  once.
- The repair turn starts when both the review and CI have reported, and gets
  both, as it does today.
- A round is ready only when both pass, as today.

### C4. Check before pushing

- A project may name a quick check command in its factory configuration. For
  Marshal that is `scripts/test.sh changed --base <target>`, plus the app's
  analyzer and tests when the diff touches `app/`.
- The factory runs it in the item's checkout before it pushes.
  - **On failure:** the output goes straight back to the implementer, in the
    same round, and nothing is pushed.
  - **On success:** it pushes as today.
- The command is bounded by a timeout. A timeout is reported, never treated
  as a pass.

**Status: done.** The check runs before both of the factory's pushes — a round's
publish and an update's target merge — and a failure undoes the merge and
resumes the implementer in the same round. The setting is
`contract.FactoryConfig.PrePushCheck`; the implementation and its description
are `web/bridge/factory_prepush.go` and
`docs/studio-fleet-factory/factory-prepush-check-spec.md`.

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
