# CI speed 2: Go packages in parallel

Factory: `key: ci-speed-2`, `needs: []`, `notAlongside: [ci-speed-1]`.

The Go job runs test packages in parallel instead of one at a time. First
measure which tests fail only under parallel load, and fix or name them.

- **Design:** [design.md](../design.md), C2.
- **Authored against:** `main` at `3b01a687c`.
- **Executed as:** one commit per task, `ci-speed-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The step.** `.github/workflows/go-checks.yml`, job `go`, runs
   `CGO_ENABLED=1 go test -p=1 ./... -count=1 -timeout 20m` with a `-skip`
   list of the 12 latency-budget tests. It took 533 seconds on 12 December.
2. **Why `-p=1`.** Commits `a5a501b53` and `433bfb703` (PR 57) added and
   discussed it to keep package load off the ACP latency budgets.
   `docs/testing-ci-audit.md` says the serialized command "trades speed for
   reduced concurrency".
   - The budgets that motivated it are now skipped by name in CI.
   - `scripts/test.sh full` runs the suite in parallel locally in 2m50 warm.
3. **Known parallel-sensitive tests.** The audit doc names tests that were
   flaky under load, such as `TestASecondEmbeddingWaitsAndTakesOver`, which was
   fixed. `web/bridge` takes about 100 seconds alone.
4. **The runner.** `ubuntu-latest` for a public repository has 4 vCPUs.

## Decisions

1. **Measure before changing.**
   - On a branch, add a temporary workflow, triggered by hand, that runs the
     whole suite with `-p=4`, twenty times across parallel jobs.
   - Collect every failure with its package and test.
   - Record the results in `docs/testing-ci-audit.md`.
2. **Fix what fails only in parallel** where the cause is the test's own
   setup, for example a fixed port, a shared temporary path, or a global
   environment variable. A test whose subject is timing under load gets the
   `-short`-style guard the audit already uses for heavy scenarios, or joins a
   small serial group.
3. **The new step.**
   - `go test -p=4` over every package except a named serial group.
   - Then `go test -p=1` over that group, if it is not empty.
   - The serial group is a list in `scripts/test.sh`, so local and CI runs
     share it. Each entry carries the reason it is serial.
4. **Remove the temporary workflow** before the pull request is ready.

## Non-goals

- Sharding across jobs. More jobs make the runner queue worse.
- The latency budgets, which stay skipped in CI.

## Contracts

- `scripts/test.sh`: a `serial_packages` list, used by `full` and `ci`.

## Tasks

1. **Measure.** Implement Decision 1, and record the failure table.
2. **Fix or group.** Implement Decision 2, one commit per test fixed, each
   naming the cause.
3. **The new step.** Implement Decision 3. Run the suite ten more times with
   it, and record the job times and that nothing failed.
4. **Documentation.** Update `docs/testing-ci-audit.md` (the `-p` paragraph and
   the timings) and mark C2 done in `docs/ci-speed/design.md`.

## Verification

The measurement runs in tasks 1 and 3, `scripts/test.sh full` locally, and
`shellcheck scripts/test.sh`.
