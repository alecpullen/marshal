# Faster checks for factory pull requests

Draft design, 12 December 2026.

## Order

| Plan | Milestone | Needs |
| --- | --- | --- |
| 1. Check what a change can affect | A pull request runs the Go packages and app work its diff can affect, and every required check still reports. | — |
| 2. Go packages in parallel | The Go job runs packages in parallel, after measuring that it does not bring back flakes. | — (not beside 1) |
| 3. Review while CI runs | The factory starts the reviewer when it pushes, not when CI finishes. | — |
| 4. Check before pushing | The factory runs a project's own quick check on the host before it pushes, and sends a failure straight back to the implementer. | — (not beside 3) |

Each plan is executed as its own factory operation, so its executable plan file
lives in that operation's seed under `docs/marshal-factory/<operation>/` rather
than in this directory. Plan 2 is the one this change implements; C2 records
what it found.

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

**Done. Measured on an emulation of the runner, accepted as such, with the
hosted run after merge.** The Go job runs `scripts/test.sh ci --go-only`:
`go test -p=4` over every package, then `-p=1` over the serial group
`scripts/test.sh` names. Twelve tests failed only under parallel load. Ten were
the test's own setup and were fixed. One was a product race worth the name:
`Prune` deleted a work tree a live spawn was cloning into, because its
in-flight snapshot was older than its walk, and it now re-asks per directory.
The twelfth is a pair of failures in `./test/daemon`, a
real-daemon suite whose viewer turns are timed against a fixture provider, so
that package is the serial group's one entry, with the reason beside it in
`scripts/test.sh`. `web/bridge` stays parallel: isolating it would have hidden
the prune race instead of fixing it.

The first hosted run of the step found two more of the same kinds, and its
outcomes follow the same rule. `internal/tools/native`'s tail-mode timeout
asserted a deadline shorter than its subject's start-up and was fixed.
`internal/app/tui`'s suspended-result test failed once and did not reproduce in
twenty-two local runs; **it is accepted rather than serialised**, because one
sighting does not buy an entry that spends the package's own duration on every
run (38 s pinned locally, 192 s hosted) and may still miss a cause inside the
package's own scheduling. A second hosted sighting reopens that decision.

A limit is recorded rather than assumed away. The measurement is a 4-vCPU pin
(`taskset -c 0-3`, `GOMAXPROCS=4`) on a larger machine, because this branch
cannot push and so cannot run the hand-triggered twenty-run workflow this
decision asked for. **The reviewer accepted that emulation as Decision 1's
measurement and runs the hosted twenty-run measurement after merge**, so C2's
"done" means "measured on the runner's shape", not "measured on the runner".
`docs/testing-ci-audit.md` records the runs, the causes and the job times, and
is the table the hosted run is compared against.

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
