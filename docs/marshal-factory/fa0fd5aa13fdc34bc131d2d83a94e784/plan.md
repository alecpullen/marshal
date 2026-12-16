# CI speed 5: Flutter tests in shards

Factory: `key: ci-speed-5`, `needs: []`, `notAlongside: []`.

The app job's Dart tests run in parallel shards, beside the Studio build
instead of before it. "App tests and Studio build" still reports exactly once,
as a gate that passes only when every shard and the build passed, so the
factory's expected checks and main's branch protection do not change.

- **Design:** [design.md](../design.md), C5.
- **Authored against:** `main` at `9554af1e6`.
- **Executed as:** one commit per task, `ci-speed-5: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The app job is the longest required check.** On pull request #545 (16
   December 2026) the job "App tests and Studio build" took about 14 minutes.
   Its steps, in order: set up Go and Flutter (about 40 seconds), `flutter pub
   get`, `flutter analyze` (20 seconds), `flutter test` (9 minutes 28
   seconds), the Studio's client against a real bridge (40 seconds), the Linux
   desktop toolchain and the drain journey (50 seconds), the web build (1
   minute 30 seconds), the CDN check, the artifact upload, the Svelte guard,
   the smoke test that serves the build (11 seconds) and the format check. On
   12 December the design measured `flutter test` at 4 minutes 47 seconds, so
   the suite has roughly doubled in four days.
2. **The workflow.** `.github/workflows/go-checks.yml`, job `app` (named "App
   tests and Studio build"), `needs: changes`, runs its steps only when the
   `changes` job's `app` output is true and otherwise runs one step that says
   so and passes (plan 1). Its timeout is 35 minutes.
3. **Who depends on the app job.**
   - The `remote-operator` job `needs: [changes, go, app]` and downloads the
     artifact `studio-web-appjob`, which the app job uploads.
   - `.github/workflows/release.yaml` calls this workflow as `checks` and
     uploads its own `studio-web` artifact; the app job's artifact name is
     deliberately different so the two never collide (see the comment beside
     the upload step).
   - Main's branch protection requires the check named "App tests and Studio
     build", and so do the factory's expected checks on strix (check run, app
     15368). A check that never reports holds a factory item in *checking*.
4. **The tests.** `app/test` holds about 300 `*_test.dart` files. The gallery
   goldens (`gallery_test.dart`, `app/test/goldens/`) are pinned to Linux and
   skipped elsewhere. Browser-only tests (`@TestOn('browser')`) are not run in
   CI, as the comment beside the Svelte guard explains. `flutter test` takes
   `--total-shards` and `--shard-index`, which split the test files between
   shards.
5. **The Svelte guard** ("No Svelte source, and no Node project under web/")
   is a sub-second file check, not a test run. It stays where it is.

## Decisions

1. **Three jobs instead of one.**
   - **A test job with a shard matrix** runs `flutter pub get` and its share
     of `flutter test`. It runs only when `app` is true, like today's steps.
   - **A build job** runs everything else the app job does today, in the same
     order: analysis, the client against a real bridge, the drain journey, the
     web build, the CDN check, the `studio-web-appjob` upload, the Svelte
     guard, the smoke test and the format check.
   - **The gate job keeps the name "App tests and Studio build".** It needs the
     test and build jobs, always runs, and passes only when both succeeded, or
     when `app` was false and both were skipped. Any failure, cancellation or
     timeout in a shard or the build fails it.
2. **The matrix's job names must not be "App tests and Studio build (n)".** A
   matrix job named after the check would report several checks with
   suffixed names and none with the exact required name. Name them so they
   read as parts, for example "App tests, shard n of N".
3. **The number of shards is measured, not guessed.** Before choosing,
   record each test file's time on CI with the machine-readable reporter. Pick
   the smallest count, starting from three or four, that brings the slowest
   shard under the build job's own time, and record the per-file times and the
   chosen count in `docs/testing-ci-audit.md`. If one file dominates (the
   gallery is the likely one), say so there; splitting that file is a separate
   change.
4. **`remote-operator` follows the build job,** because that is where the
   artifact now comes from. It keeps needing `go`. It must not need the gate,
   which would only delay it.
5. **Nothing inside the app is skipped by path.** Every Dart test still runs
   whenever the app job runs. Plan 1 already decides when that is, and a
   narrower selection would let a model or client change pass without the UI
   tests that read it.
6. **The release workflow keeps working.** It calls this workflow; its
   required jobs and its own `studio-web` upload must behave as before.

## Non-goals

- Self-hosted runners, or caching the Flutter SDK differently.
- Running the browser-only tests in CI.
- Splitting or speeding up individual test files.
- Changing what runs on a push to `main`: the app job still runs everything
  there, now in shards.

## Tasks

1. **Measure.** On a branch, run the app job's `flutter test` with the
   machine-readable reporter and collect every file's duration from a few CI
   runs. Write the numbers and the shard count they lead to into
   `docs/testing-ci-audit.md`.
2. **Split the job.** Restructure the app job into the test matrix, the build
   job and the gate, as the decisions say, keeping every existing step's
   comment beside the step it explains, the 35-minute timeouts per job, the
   `app` gating, and the pinned Flutter version. Point `remote-operator` at the
   build job.
3. **Prove the gate.** On the branch, show in the pull request that: a passing
   run reports "App tests and Studio build" once and green; a deliberately
   failing test in one shard fails the gate; a change with no app files skips
   the shards and the build and the gate still passes; and the release
   workflow's call still validates. Revert the deliberate failure before
   merging.
4. **Record the effect.** After merge, from the first real factory pull
   requests that touch the app, record the app check's wall time and total
   runner-minutes before and after in `docs/testing-ci-audit.md`, and mark C5
   done in the design.

## Verification

- The workflow parses and the release workflow still calls it (task 3).
- `cd app && flutter analyze && flutter test` locally still passes, unchanged.
- On the pull request: one "App tests and Studio build" check, the shard jobs
  beside the build job, and a wall time for the check close to the slower of
  the build and the slowest shard.
