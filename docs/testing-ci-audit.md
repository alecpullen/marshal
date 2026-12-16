# Testing and CI audit

## What runs

Pull requests and pushes to `main` run ten GitHub Actions jobs
(`.github/workflows/go-checks.yml`). The Go job, the app's three test shards,
the Studio build and the remote-operator job wait for the first — *What this
change affects* — and follow the flags it sets; the other four start at once
and run as before. A pull request runs only what its diff can reach; a push to
`main` and the release run everything. See *What a pull request runs* below.

- **What this change affects** — `scripts/ci/changes.sh` reads the changed
  files and sets the `go`, `app` and `all` flags the other jobs follow. Its own
  test and the app shard selector's test run before it decides anything.
- **Go tests and vet** — the Go suite, without the Go test result cache, with
  four packages tested at a time and the serial group alone after them,
  followed by `go vet`. CI excludes the 12 named wall-clock latency budget
  tests listed below. It includes `test/daemon`, bridge and ACP integration
  tests, architectural boundaries, and security-related behavior.
- **The update helper's fixture** — `scripts/dev-daemon-drain_test.sh` against
  fake tools in a throwaway checkout; no service, no network, no C toolchain.
- **Scripted usability** — scenarios against a freshly built Marshal binary and
  a test-owned provider. A missing binary is an error; reports are uploaded
  even when a test fails.
- **App tests, shard 1/2/3 of 3** — a matrix job: one shard's share of the
  app's pure-Dart tests, chosen by `scripts/ci/app_test_shard.sh` and run with
  `flutter test --reporter json`, whose per-file times and failures the job
  summary records (`scripts/ci/flutter_test_times.py`). See *The app's Dart
  tests in shards* below.
- **Studio build and app checks** — `flutter analyze`, the Studio's client
  against a real bridge, the drain journey on a GTK desktop build, the Studio's
  web build, the check that its CanvasKit engine is local rather than a CDN,
  the `studio-web-appjob` artifact, the Svelte guard, a smoke test that has a
  real daemon serve the build, and the format check. It runs beside the shards.
- **App tests and Studio build** — the gate over the shards and the build
  above, and the check name branch protection and the factory's expected checks
  use. It reports once and passes only when both passed, or when the change has
  no app work and both were skipped.
- **Remote operator acceptance** — `scripts/e2e` group J against two real
  daemons and an SSH forward; it consumes the Studio `Studio build and app
  checks` built.
- **Installer and release config** — the installer's uninstall gate,
  `goreleaser check`, and an archive packed from a stand-in Studio.

A version tag calls the same checks before GoReleaser creates a **draft**
release. Publishing the draft remains a manual step; container publishing is
not configured. CI does not configure GitHub branch protection: require the
check jobs on `main` in repository settings if merges must be gated.

## What a pull request runs

A factory pull request used to wait 12–19 minutes for two jobs it could not
fail: the whole `-p=1` Go suite for a diff that changed no Go, and eight
runner-minutes of Flutter for a diff that changed no Dart. The first job of
every run now decides what the rest run. The rules are
`docs/ci-speed/design.md` C1; the selector is `scripts/ci/changes.sh` and its
test is `scripts/ci/changes_test.sh`.

- **Run everything** (`all=true`) when a module file at the repository root
  (`go.mod`, `go.sum`, `go.work`, `go.work.sum`), anything under `.github/`,
  `scripts/test.sh` or `scripts/ci/` changed, and on a push to `main` and on
  `workflow_call` (the release). A *nested* module — the two usability
  fixtures — is Go work but does not redraw the build: nothing outside its own
  directory imports it.
- **Go work** when a changed file is one a Go package owns: walking up from it
  reaches a directory that holds a tracked `*.go` file. That deliberately
  covers `testdata/`, `//go:embed` sources, cgo files and the package's own
  non-Go fixtures, and it does not classify by suffix alone. It also covers the
  files a package's *tests read without owning* — `docs/tools/*.md`, read by
  `internal/app`'s `TestToolsDocumentationDrift`, `.marshal/skills/*.md`, read
  by `internal/skills`'s project-skill tests, and the generated
  `app/lib/src/client/contract.g.dart`, read by
  `web/bridge/contract/dartgen`'s currency test. No walk-up reaches those, so
  `scripts/ci/changes.sh` names them and `scripts/test.sh`'s
  `packages_for_files` maps them back to the package whose test reads them; a
  change to any of them otherwise passes the Go job without running the test
  that can fail on it. The Go job then
  runs `scripts/test.sh changed --base <the pull request's merge base>`, so the
  packages tested are the ones the mode already selects — changed packages
  plus every package that imports them, test variants included.
- **App work** when `app/`, `web/bridge/`, `cmd/webbridge/`, `share/marshal/`,
  the workflow, `scripts/ui-shots.sh`, `scripts/studio-smoke.sh`,
  `scripts/compress-studio.sh` or `scripts/e2e/` changed — the webbridge trees
  and the last four because the app and acceptance jobs build or execute them:
  `Studio build and app checks` compiles `./cmd/webbridge` and serves the Studio
  through it, and the acceptance job boots both binaries as real daemons. The
  remote operator job follows `Studio build and app checks`, because it serves
  the Studio that job builds; it does not wait for the gate, which would only
  delay it.
- **Every check still reports.** A job with nothing to run executes one step
  that says why and passes. A required check that never reports holds the
  factory's item in `checking` forever, so "skip the job" is not an option;
  "run the job and skip its steps" is. `go vet ./...` (16 seconds) runs on
  every pull request, so a diff no package can reach still compiles.

The selector is a shell script over `git`, with no marketplace action and no
toolchain: it reads paths on stdin and prints three `$GITHUB_OUTPUT` lines. It
takes well under a second here (five runs, `git diff | changes.sh`, each
reported 0.00s), and its 27-case test takes 0.20s, so the decision costs less
than starting a runner step. Both scripts are `shellcheck`-clean and run under
dash, which is what the runner's `sh` is. The `changes` job needs `fetch-depth: 0` — a
pull request is diffed against its base, and `git merge-base` needs the history
that joins the two — and so does the Go job, which hands that base to
`scripts/test.sh changed`. That is the trade: one full-history checkout per job
instead of a file list threaded between jobs through `scripts/test.sh`'s
contract.

What this does **not** yet record is the effect measured on real pull requests.
The design's expectations — a Go-only pull request down from about 22
runner-minutes to a few, each job's own time — are unverified on CI. Task 5 of
plan 1 would have observed three proof pull requests (docs-only, Go-only, app);
the operator waived it, so none is opened and the numbers stay the target, not
the result. **The first real pull requests after this merges are the
measurement**: each runs this workflow from its own head, so the `changes` job
and the gating are live for it. Their per-job times and the four required
checks belong here when they land.

## Suite size and local feedback

The checkout contains 1,086 Go `*_test.go` files, approximately 9,700
named top-level tests and benchmarks, and 88 web test files. A run in the
cloud environment passed 933 UI tests in 134 seconds, including 56 seconds of
jsdom environment setup; the Go `internal/app/tui` package took 53.7 seconds
in the same uncached, serialized run. A subsequent run measured 86.6 seconds
for `web/bridge`, and 49.5 seconds for `internal/app/tui`. These measurements were made with other
work running and are not laptop benchmarks. These counts are
not a measure of redundant coverage. Many Go package tests exercise multiple
components, HTTP, subprocesses, persistence, or security boundaries; they cannot
safely be classified as unit tests from their paths or names. The existing
`integration` build tag includes tests requiring live providers and is not a
synonym for the deterministic integration coverage in the default suite.

Use the smallest relevant package during development, then the full suite
before a broad change or release. Go caches successful package results when
inputs are unchanged; `-count=1`, as used in CI, intentionally disables that
cache. A practical system-oriented local pass is:

```sh
go test ./test/daemon/...
CGO_ENABLED=1 go build ./cmd/marshal
USABILITY_REQUIRE_BINARY=1 go test ./test/usability/... -run TestScripted -timeout 5m
(cd app && flutter analyze && flutter test)
```

These commands are a fast feedback option, **not** a replacement for all
package tests: for example, policy, sandbox, database migrations, and wire
contracts also have important checks outside those directories. Do not delete
unit tests by category alone. First collect package and individual test timing
on the target laptop, identify duplicated assertions and slow sleeps/fixtures,
and remove or consolidate tests only after checking the behavior they protect.
For a cold and warm comparison, run `time go test ./...` twice; for uncached
package timings use `go test ./... -count=1 -json > test-results.json` and
inspect package `Elapsed` values. Do not compare parallel package elapsed
values by summing them as wall-clock time. Results depend on hardware, caches,
services and the Go version.

### `scripts/test.sh`

`scripts/test.sh` wraps the choices below so nobody has to retype them. It
always exports `CGO_ENABLED=1` and passes anything that is not its own flag
through to `go test`. Naming a package narrows the mode rather than widening it,
so `scripts/test.sh quick ./internal/acp -run TestStack` runs that package's
short tests and nothing else; name no package and `quick`/`full` cover `./...`
while `budgets` covers its own two. Its own flags are `--base REF` (the
changed-mode base, defaulting to `origin/main` or `BASE_REF`; a base you name
explicitly must resolve, and a typo exits 2 instead of reporting an empty green
run) and `--go-only` (CI mode, Go job and vet only).

| Mode | Runs | Measured here |
| --- | --- | ---: |
| `changed` (default) | the packages the diff touches, plus every package that imports them, with `-count=1` | 2m22 for a test-only change in two packages |
| `quick` | `go test -short ./...`, cache enabled | 2m09 for 123 packages with a warm cache |
| `full` | `go test -count=1`, in the same two phases as `ci` | 2m50 warm, ~9m cold |
| `budgets` | only the 12 named latency budgets, `-p=1` | under a minute when the machine is idle |
| `ci` | the CI jobs in workflow order | Go job ~2m at `-p=4` on a 4-vCPU emulation (6m at `-p=1`), plus usability and the app/Studio job |

`changed` is the default because most edits touch one or two packages. It maps
each changed file to its nearest package ancestor (`testdata/` and `//go:embed`
directories are inputs to that package), then walks `go list -test -deps` to
include transitive dependents, test variants included, so a package whose test
imports something you changed is still tested. A rename counts on both sides:
the package that lost the file is as affected as the one that gained it. A diff
that touches no package runs nothing and says so; one whose files sit under no
Go package at all (`app/lib/src`) says that a Go run cannot cover it and that
`ci` can. It uses `-count=1` deliberately: the
point of the mode is a real result for the cone, not a cached report for the
one package whose inputs changed. Go's own cache already makes an unchanged
`go test ./...` cheap, so the cone pays off by removing *uncached* runs of
unaffected packages, not by removing cached ones.

In the full Go run, `TestExitAnalysisAutomaticallyGrantsAndRestoresSystemAccess`
panicked in `act/success` at `internal/app/interaction_test.go:327`; the same
test passed alone and the full app package passed with a private temporary
directory and umask 022. Its cause and order dependence remain unconfirmed and need investigation before the suite can be treated as green.
The same run inherited umask 077: daemon service-file and pipeline mode
assertions expected 0644 and 0755 respectively and failed; both targeted tests
passed with a private temporary directory and umask 022. The scripted approval
deny scenario also failed when its fixture used shared `/tmp`; the approval
scenario passed when rerun with a private temporary directory and umask 022.
The two changes were made together, so the cause is not isolated.
A later full run also saw three `TestStartRuntime...` database-open failures;
all three passed when rerun together in isolation. Their cause remains unknown.
Four snapshot process-lifecycle tests also failed when the container's PID 1
left killed descendants as zombies. All four passed under a child-subreaper,
which reaped those descendants. The production fail-closed behavior is intact.

The TUI frame-invariant sweep renders every state across 24 size/theme
combinations. Its `-short` mode now keeps every state and both themes but uses
two widths at one height (four combinations); the default and CI retain all
24. In this cloud environment, isolated uncached runs took 23.8 seconds for
the full sweep and 1.2 seconds for the short sweep, with other work running.
Use `go test -short ./internal/app/tui` for quicker TUI feedback. Short mode
also skips other tests, including performance budgets; it is not a replacement
for the full suite.

32 Go test locations check `testing.Short()`, including some tagged live tests,
so `-short` is not a comprehensive fast-suite switch. (The text here previously
said 24; that was accurate for the tree before this change, which adds eight.)
It is, however, enough to make `scripts/test.sh quick` usable: short mode now
skips the scenarios that dominate the two slowest packages — in the bridge
`TestFactoryEndToEndInterrupted` (fifteen interruption scenarios against real
Git) and `TestChildStopDuringRestartReturns` (a deliberately widened two-second
respawn window), leaving `TestFactoryEndToEnd` ungated so `quick` still
exercises real Git delivery end to end; and in `internal/snapshot` the
multi-process tiny-budget run, crash recovery at every durable boundary, the
crash-in-one-workspace case, the closure walk larger than one batch, and the
migration restart at every boundary. Every one of those still runs in `full` and
in CI; `quick` trades them for wall-clock time, not for a category of test. CI no
longer serializes packages: the Go job tests four at a time and then the serial
group alone, and both modes the Go job runs — `scripts/test.sh full` on `main`
and `changed --base` on a pull request — are that same run. "Parallel package
measurement (2026-12-13)" below has the measurement and the twelve tests it
found.

The first GitHub run exposed a race in `TestASecondEmbeddingWaitsAndTakesOver`:
its first runtime retried at the production 30-second interval after a probe
won the lease, but the test waited only two seconds. Both runtimes now retry
within the test deadline; the corrected test passed 20 consecutive runs.

The full suite omits real-provider tests and real keyring access by default;
see `AGENTS.md` for their explicit opt-in requirements. The ordinary suite
also skips usability scenarios when no binary exists, which is why CI has a
separate required-binary job.

## Laptop bridge investigation (2026-11-14)

After merging main at `fcebaa8b` into this branch, an uncached
`go test ./web/bridge -count=1 -json -timeout 10m` on darwin/arm64 with
Go 1.26.1 took 116.7 seconds. It reported 1,151 top-level test outcomes:
1,146 passed and five socket tests failed because the default macOS temporary
directory plus `t.TempDir`'s test-name component exceeded the Unix socket path
limit. The socket fixture now uses a short, unique `MkdirTemp` directory with
cleanup. The directory-creation test still starts with its nested directory
absent, and permission and peer-identity assertions are unchanged. The socket
subset passed three repeats with the original temporary-directory environment.

The slowest top-level groups in that baseline were:

| Test | Seconds | Investigation |
| --- | ---: | --- |
| `TestFactoryEndToEndInterrupted` | 17.03 | Fifteen independent real-Git interruption scenarios, originally serialized. |
| `TestChildStopDuringRestartReturns` | 2.47 | Intentionally widens the restart window to two seconds to exercise a stop/respawn race. |
| `TestFactoryEndToEnd` | 2.37 | Real Git delivery, repair, review and journal replay. |
| `TestScheduleHistoryWritesDoNotUndoAConcurrentEdit` | 1.78 | Thirty HTTP updates competing with background persisted history writes. |
| `TestFleetSpawnsChildLazilyPerProject` | 1.60 | Multiple real helper-process lifecycles. |

A separate runtime trace of the interruption group took 16.9 seconds;
13.5 seconds of its recorded syscall delay was process waiting, and
10.9 seconds passed through the production Git runner. Fixture repository
creation accounted for only about 1.2 seconds of recorded syscall delay.
These are cumulative trace attribution values, not additive wall-clock phases.
Replacing the Git layer with a fake or deleting recovery cases would weaken
the behavior being checked; optimizing seed setup alone has limited upside.

Each interruption scenario owns its repository, HTTP server, journal, fleet
and controller, so those subtests now use `t.Parallel`. Three focused runs
took 4.25, 4.50 and 4.45 seconds from the parent test's `run` event to its
`pass` event, roughly 74% less elapsed time than the serial trace run. All 15
scenarios and their assertions remain. Go's `-parallel` flag controls their
concurrency; package serialization with `-p=1` does not serialize subtests.
The parent's reported `Elapsed` field excludes time waiting for parallel
children and can be zero: use event timestamps or focused package elapsed
time when comparing this group. These laptop results do not predict the
speedup on a smaller shared runner.

The first race-detector attempt with Go 1.26.1 stalled in a forked child at
full CPU and was stopped. This is consistent with the documented
[Darwin race-runtime fork bug](https://github.com/golang/go/issues/79804),
whose [Go 1.26 backport](https://github.com/golang/go/issues/79806) targets
1.26.5. Retrying with the already installed Go 1.27.0 exposed two real
races: the lost-response HTTP fixture read its handler's draft/mutation
state without synchronization, and `Registry.lookup` exposed a live session
entry after releasing its mutex while the fleet inbox read `Busy`.
The fixture now snapshots its HTTP state under its mutex; registry lookups
copy entries under the registry mutex. A deterministic regression test failed
before the registry fix because beginning a turn changed a previously returned
entry. Both factory groups and that regression passed three race-detector
repeats after the fixes (28.8 seconds total):

```sh
GOTOOLCHAIN=go1.27.0 CGO_ENABLED=1 go test -race ./web/bridge \
  -run '^Test(FactoryEndToEnd|FactoryEndToEndInterrupted|RegistryLookupKeepsSessionStateSnapshot)$' \
  -count=3 -timeout 3m
```

This uses a newer toolchain for verification only; the module's Go requirement
and CI configuration are unchanged.

The subsequent full-suite timing pass identified
`TestEscapeCancelsSkillEditorBeforeLeavingFrame` as another avoidable delay:
10.62 seconds, almost all of the skills panel package's 11.25 seconds.
Its input helpers executed the cursor's 530 ms blink command synchronously
after each of 19 characters and one paste. Typing and paste already update the
text synchronously, so these helpers now deliver those same events without
waiting for cursor ticks. Action commands still execute through `press`, and
the edit, paste, cancellation, committed-value, picker and navigation
assertions are unchanged. All three repeats reported the test below the
JSON log's 0.01-second elapsed precision; the entire skills package passed
three repeats in 0.86 seconds:

```sh
CGO_ENABLED=1 go test ./internal/app/tui/skills -count=3 -json -timeout 2m
```

The full Go 1.26.1 pass used a freshly built binary, required the scripted
usability tests to run, and used a private short temporary directory. It ran
`go test -p=1 ./... -count=1 -json -timeout 20m` without the CI latency-test
exclusions: 123 test packages passed, six packages had no tests, and 9,825
top-level tests passed with ten skips. Its first-to-last JSON event interval
was 478.3 seconds, excluding the preceding binary build. The skills-helper
change was made after that package had completed and was verified separately
by the three full-package repeats above.

The largest package times in that pass were:

| Package | Seconds |
| --- | ---: |
| `web/bridge` | 104.35 |
| `internal/snapshot` | 83.31 |
| `test/usability` | 47.89 |
| `internal/app/tui` | 32.46 |
| `internal/acp` | 22.09 |
| `internal/tools/native` | 18.31 |
| `test/usability/scenario` | 16.86 |

The bridge interruption group took 4.60 seconds including its parallel
children in this full pass. Compared with the initial bridge baseline, the
package saved about 12 seconds, with the socket failures repaired rather
than skipped. This is a single-run comparison, not a regression threshold.
The remaining snapshot costs are spread across real Git and persistence
fixtures: its slowest cases were multiprocess workspaces under tiny budgets
(8.30 seconds), creating 100,001 files to exercise the production entry bound
(7.60 seconds), and crash recovery preserving every published hash
(7.23 seconds). Those are explicit safety scenarios; further work should
profile their common fixtures before deciding on scheduling or coverage
changes. The large capture-bound test already skips under `-short`.

Final checks also passed `go vet ./...` and three interruption-group repeats
with `-parallel=2` (9.44–10.32 seconds each). The smaller concurrency limit
preserves all scenarios and models a shared runner more closely, but it is
still a laptop measurement rather than a hosted result.

## Parallel package measurement (2026-12-13)

The Go job ran `go test -p=1 ./...`, one package at a time. `-p=1` went in with
PR 57 to keep package load off the laptop latency budgets, and CI now skips
those budgets by name (`docs/ci-speed/design.md`, C2), so the serialization
buys nothing it was added for. The plan asked for the measurement on GitHub
Actions first, twenty times, before the step changed. That run needs a push the
delivery branch did not have. The reviewer accepted the 4-vCPU emulation below
as Decision 1's measurement, on the record, and runs the hosted twenty-run
measurement after merge; the numbers here are what that run should be compared
against, and a hosted figure far outside them is worth a look before the step is
trusted.

The emulation is the runner the job gets, not this machine's 32 cores: the
whole suite under `taskset -c 0-3`, with `GOMAXPROCS=4` and `-p=4`, uncached,
with the 12 latency budgets skipped exactly as CI skips them. The last batch
ran the same two phases the Go job runs, through `scripts/test.sh ci --go-only`,
under the same pin:

```sh
taskset -c 0-3 env GOMAXPROCS=4 scripts/test.sh ci --go-only
```

The same suite serialized on the same four CPUs (`-p=1`) took **365 s**. At
`-p=4` the runs below took **118–156 s**, so the Go job is about 2.5–3× faster
on the runner it gets.

Thirty-eight runs at `-p=4`, in five batches:

| Batch | Runs | Wall time | Failed |
| --- | ---: | ---: | --- |
| before fixes | 5 | 122–156 s | 4 of 5 |
| with the step, mid-fix | 10 | 118–139 s | 3 of 10 |
| after the nine test fixes | 10 | 116–130 s | 1 of 10 |
| after all eleven fixes | 10 | 117–137 s | 2 of 10 |
| with `./test/daemon` in the serial group | 3 | 129–145 s | 0 of 3 |

The last row is the step as it ships: 144 packages at `-p=4`, then the serial
group alone. It costs 10–15 s of wall time against the batch before it — the
price of running that package beside nothing — and it is the first batch of the
measurement with no failure at all.

Twelve tests failed at least once and each has an outcome. Ten were the test's
own setup. The eleventh is worth reading twice: it was a product race that the
test exists to catch, and only the second reproduction named it. The twelfth is
a pair of failures in one package, which is why that package is now serial. Each
fix was verified by repeating the test alone on two CPUs — which is how a
failure that only appears under load is reproduced on demand:

| Test | Seen | Cause, and what changed |
| --- | --- | --- |
| `internal/app/tui` `TestAcceptEndErrorDoesNotDeadlockActiveWorkModal` | 2 of 5 | Its refusal was a cancelled context. The call is on the wire before the caller notices the cancellation, so the test agent answers it anyway: the RPC's select takes whichever case is ready, and a loaded machine schedules the reply first. The refusal is now a session stub hook. |
| `web/bridge` `TestFactoryItemOnARestartRefusalRecoversOnACheck` (`parked=false`) | 3 of 5 | It sampled "at least two effects ran" and required the last two to be resume then implement. How many effects precede the implement depends on the recovery path, and an effect's kind is recorded before it runs. It now waits for the implement. |
| `internal/app` `TestTheHelperReleasesWhenNoProviderIsLeft` | 1 of 5 | It waited on the second *built* worker. A config that changes while it is read is rebuilt and the build it replaced is dropped unrun, so the second build can be a worker no one starts. It now waits for a worker that started. |
| `web/bridge` `TestCoordinatorLostReplyAfterRemoteAcceptReconcilesToOneWorker` | 2 of 10 | It required the assignment to read dispatching right after its answer was cut, but the observation that follows can already see the destination's worker. It now accepts dispatching or running and still refuses a failure. |
| `web/bridge` `TestCoordinatorRemoteWithoutTheInterfaceIsUnavailableWhileSiblingsProceed` | 1 of 10 | It required one of the two messages that write the destination record; which probe lands last is scheduling. It now requires a record that explains the host, either message. |
| `internal/agent` `TestParallelAgentRunDispatchesConcurrently` | 1 of 10 | It read the subagent report queue once, after `WaitSubagent`; the completion goroutine pushes the report afterwards. It now polls the queue. |
| `web/bridge` `TestTheViewersHearTheDaemonRestart` | 1 of 10 | It swept for a self-restart after attaching a viewer, but the attach counts the viewer before it starts the relay goroutine, and the announcement reaches only tracked relays. It now waits for the relay. 3 of 20 failed alone on two CPUs, which is what proved it was not load. |
| `internal/tools/native` `TestManagedCommandRejectedCapacityDoesNotExecute` | 1 of 10 | It read the runner's run count before the occupying command's goroutine reached the runner. It now waits for that run. |
| `internal/app` `TestRuntimeCommandLifecycleSurvivesReloadAndSettlesOnce` | 1 of 10 | It read the running-job count before the completion path decremented it. It now waits for zero. |
| `web/bridge` `TestDrainOwnerInventory` | 1 of 10 | It asserted the destination stopped being a blocker the instant `d.finish` returned, and the controller's status still said `Installing`. Releasing the transfer and the controller's view of it are two steps. It now polls for the status to settle, and reports the blocker it saw if it does not. |
| `web/bridge` `TestConcurrentSpawnsSurviveConcurrentPrunes` | 2 of 20 | **A product race, and the second reproduction named it.** `Prune` took its in-flight snapshot and then walked: mirrors first, then work trees. A spawn that registered after the snapshot still had its tree on disk by the time the walk reached it, so the prune removed a tree a live `git clone` was writing — `prune work dir …: unlinkat …/.git: directory not empty`, then `create workspace: git clone …: exit status 128` for every spawn in the batch. The first sighting showed only the clone failing, which is why it read as resource pressure. `Prune` now re-asks the in-flight set per directory, at the moment it deletes (`isProvisioning`, `isProvisioningMirror`). |
| `test/daemon` `TestAPinnedProjectIndexesWithNoSession` | 1 of 10 | **Not fixed; the package is serial.** The pin's startup scan indexed `main.go`, and `later.go` never arrived in sixty seconds — the watcher lost the create rather than being slow, so the window is between the scan and the watcher starting, which sharing four CPUs with the whole suite widens. |
| `test/daemon` `TestTheFleetCancelsAViewersTurn` | 1 of 10 | **Not fixed; the package is serial.** The fixture provider read the body of the request the fleet had just cancelled and reported `unreadable request body` as a provider failure, so the cancelled prompt came back with no error to show. A cancelled caller's body is expected to be unreadable; the fixture treats it as a fault. |

The serial group holds one package, and it earned the place: `./test/daemon`
runs a real daemon child per test and times its viewer turns against a fixture
provider, and beside the whole suite on four CPUs it failed twice in ten runs,
once per test above. `scripts/test.sh` carries the reason beside the entry so
the entry cannot become a reflex. `web/bridge` stays parallel: what it found was
a product race, now fixed, and isolating the package would have hidden it.

With `./test/daemon` alone in the second phase the step passed all three runs of
the shipping configuration, at 129–145 s against 116–146 s for the batches where
it ran beside everything. Three clean runs prove less than thirty-eight, which
is the acceptance this measurement was given: an emulation of the runner,
agreed as Decision 1's measurement, with the hosted twenty-run measurement
running after merge. If either `test/daemon` cause shows up there, the fix
belongs in that fixture, not in a longer serial list.

### The first hosted run of the step (2026-12-14)

The pull request's first hosted run of the Go step (then `scripts/test.sh ci
--go-only`; the job now reaches the same two phases through `full` and
`changed`)
([job 151442910355](https://github.com/alecpullen/marshal/actions/runs/49227376644/job/151442910355),
on the merge of the branch into `3c66f908c`) reached the step and failed on two
tests. Both are in packages this work does not touch, and neither had failed in
the thirty-eight emulated runs above.

The suite phase took **5 m 46 s** (346 s) before failing, down from the 533 s
the serialized step took, but less of a gain than the emulation's 2.5–3×. The
difference is the hosted runner's build: the emulation reused a warm `GOCACHE`
and measured test time, while the runner compiles the whole tree with cgo
first. `ci` runs `go vet ./...` after the suite, so a run that fails the suite
never reaches vet; a warm-cache run is what the twenty-run measurement will
report.

| Test | Cause, and what changed |
| --- | --- |
| `internal/tools/native` `TestExecRunnerRetainOutputTailTimeoutStillApplies` | **Fixed.** Its 50 ms deadline bounds a `bash -lc 'printf started; sleep 30'`, and it asserts the observer saw `started` before the kill. A login shell reaches its first command in a few milliseconds idle, but the same wrapper measured p90 79 ms and a worst case of 88 ms with four CPUs saturated, so under load the deadline fired before `printf` ran at all and the observer correctly saw nothing. The deadline is now 2 s: the timeout still kills the 30-second sleep, the kill is still reported as a timeout, and the elapsed assertion still proves the bound is enforced. Ten of ten runs pass with four CPUs saturated. |
| `internal/app/tui` `TestSendNowComposerRoutesSuspendedAsyncResultsOnce` | **Open, not reproduced, and accepted — the package stays parallel.** In its expiry section the model opens the composer over an open access panel, and the composer did not open because the dock was already empty — the reconcile that runs on every update had closed the panel. That reconcile closes the panel when `ReconcileAccess` reports no pending request, and this seam reports a failed or not-yet-settled mirror read the same way (`acpclient/rpc` returns `(AccessRequest{}, false)` on a read error, and the first `session/pending` read is a call that can fail when the runner is at capacity). If that is the mechanism, a transient read failure closes a pending approval, which is a product weakness rather than a test's. Not reproduced locally: ten runs under four saturated CPUs, and twelve runs of every `SendNow` test beside a whole `web/bridge` package, all green. |
| `internal/agent` `TestRunnerCopyFromConcurrentWithRunTask` | **Fixed.** Not in the hosted log: re-running the same step locally during this repair failed it. The test starts a reload goroutine and then runs three turns, asserting afterwards that at least one install was handed over. On a saturated machine the goroutine can go unscheduled until after the turns finish and `stop` closes, so nothing races and the count is zero — the failure names the reload, but it is the harness. It now waits for the loop's first install (10 s deadline) before the turns start, which is what makes the race the test is named for actually happen. 40 of 40 runs pass on four saturated CPUs, against 5 of 30 failing before. |

Both fixes above are in this measurement section's own terms: a test that asserted a deadline shorter than its subject's start-up, and a test that assumed a goroutine had run. Neither weakens what it checks — one still proves the timeout kills the command and forwards its output, the other still races a real reload against real turns.

The serial group is unchanged by this run: both failures were in the parallel
phase, so the second phase never started, and neither failing package is a
candidate for it on this evidence. Serializing `internal/app/tui` would cost the
package's own duration on every run — 38 s in the pinned local run, 192 s on the
first hosted one — and could still miss a cause that lives inside the package's
own scheduling. **The reviewer took that trade as the wrong one:** one failure
in one hosted run, unreproduced in twenty-two local runs, does not buy an entry
that spends the package's duration on every run and may still miss the cause.
`internal/app/tui` stays in the parallel phase, and a second hosted sighting of
that test reopens the decision rather than being explained away.

## The app's Dart tests in shards (2026-12-17)

The app check became the longest required one: 14 minutes on pull request #545
on 16 December, 9 m 28 s of it `flutter test`, against 4 m 47 s four days
earlier. `docs/ci-speed/design.md` C5 splits that into shards beside the build
and keeps one check name over both.

### What the jobs are now

- `app-tests` — a matrix of three, named `App tests, shard 1 of 3` and so on.
  Each runs `flutter pub get` and its own files through `flutter test`. The
  names are deliberately not `App tests and Studio build (n)`: a suffixed name
  is not the check branch protection and the factory expect.
- `app-build` — named `Studio build and app checks`: `flutter analyze`, the
  Studio's client against a real bridge, the drain journey, the Studio's web
  build and CDN check, the `studio-web-appjob` artifact, the Svelte guard, the
  smoke test and the format check, in that order, beside the shards.
- `app` — still named **App tests and Studio build**. It is the gate: `needs`
  the selector, the shards and the build, runs with `if: always()`, and passes
  only when both halves passed, or when the change has no app work and both
  were skipped. A shard that failed, was cancelled or timed out fails it, and so
  does a `changes` job that did not finish — its empty `app` output would
  otherwise read as "no app work" and pass the gate over an untested app.
  `remote-operator` needs `app-build`, not the gate, so it is not delayed.

### How the shards were chosen

Measured on 17 December 2026 on a 32-core Linux box with the pinned Flutter
3.50.0, against this checkout, with `flutter test --reporter json` and
`python3 scripts/ci/flutter_test_times.py` — not on the runner, because the
branch that makes the change cannot start a CI run. The reporter's `time` is
milliseconds since the run began, so a file spans its first `testStart` to its
last `testDone`.

| | Files | Time |
| --- | --- | --- |
| Ran | 293 of 297 `*_test.dart` | 921.7 s of per-file time, 171.5 s wall |
| Loading/compiling a file | 293 | 384.2 s (42%) |
| Running the tests | 293 | 533.8 s (58%) |

The four that did not run are the browser-only suites (`@TestOn('browser')`),
which a bare `flutter test` skips on the VM; `docs/ci-speed/design.md` keeps the
browser tests out of CI. Naming one explicitly is a hard failure (`No tests were
found.`, exit 79), so the shard selector leaves them out exactly as a bare run
does.

The slow files are not the ones the plan expected: `test/gallery_test.dart` is
8.7 s here. Two files carry a quarter of the suite.

| File | Time | Share |
| --- | --- | --- |
| `test/overflow_test.dart` | 152.8 s | 17% |
| `test/tooltips_test.dart` | 83.6 s | 9% |
| `test/states_test.dart` | 29.2 s | 3% |
| `test/ui/thread/performance_test.dart` | 13.9 s | 2% |
| `test/ui/shell_test.dart` | 13.3 s | 1% |

**`--total-shards` splits tests, not files.** `flutter test` passes the flag
straight to `package:test`, whose `_shardSuite` filters the tests *within* each
already-loaded suite: every shard still loads and compiles every file, and then
runs a slice of each one. Measured: `flutter test --total-shards 3 --shard-index
0` over `test/kit test/model` (127 files) took 181 s, of which 154 s was compile
— 80% of the full run's 192 s compile time for those files — and 27 s was test
execution (52% of 52 s, against the third it should have been). With compile at
42% of the suite, three shards would each pay all of it: about 1150 s of compile
work where there is 384 s today.

So `scripts/ci/app_test_shard.sh` gives each shard its own files, which splits
both halves. Per-shard totals over the sorted file list dealt round robin (local
per-file compile + test time):

| Shards | Shard totals (s) | Slowest (s) |
| --- | --- | --- |
| 2 | 400, 522 | 522 |
| 3 | 368, 212, 341 | 368 |
| 4 | 238, 213, 162, 309 | 309 |
| 5 | 143, 164, 147, 114, 354 | 354 |

**Three is the count.** It brings the slowest shard to 40% of the suite's work,
against a build job that took about 4–5 minutes of the 14; four buys 16% more on
the slowest shard for another shard's setup (about half a minute of Flutter
per shard, per the design), and beyond three the deal is set by the two big
files, which stay whole in one shard each. Round robin over sorted paths is the
deal because it needs no table to maintain and is as balanced as the
alternatives: file size does not track test time here (correlation 0.02), and
even dealing by measured time only moves the slowest shard of three from 368 s
to 375 s.

Running the workflow's own step for shard 3 of 3 here confirms the mechanism
end to end: `scripts/ci/app_test_shard.sh` named 97 files, every test in them
passed, the job summary was written, and the step reported `flutter test`'s own
exit status — 403 s of per-file time on that run, against the 341 s the table
projects, which is the run-to-run spread of a widget-heavy suite rather than a
different set of files.

`test/overflow_test.dart` is the floor: whichever shard it is in cannot finish
sooner than the file itself, which is 17% of the suite's work and, on the
runner, likely about half of the app check's wall time. Splitting or speeding
that file up is a separate change, and the non-goal this plan named. Every
shard's job summary records its 25 slowest files, so the runner's own per-file
times, the app check's wall time and its total runner-minutes can be recorded
here from the first real factory pull requests that touch the app, as task 4 of
the plan asks. Until then the numbers above are the local measurement, and the
effect on the runner is the design's expectation, not a result.

## The Studio's client against a real bridge

`app/test/client` and the app's other tests answer from
`test/support/fake_bridge.dart`, which scripts a reply per path. That catches a
decoded type changing; it cannot catch a path, a method, a query key, an
envelope or a status, because the fake answers what the client expects rather
than what the bridge serves. Every recent Studio fault was one of those: a
`root` query where the handler reads `projectRoot`, two lists read bare where
the bridge wraps them (`{"drafts"}`, `{"history"}`), a `{"model"}` where the
bridge takes `{"profile"}`.

Two layers check that, in this order:

1. **Every request reaches a route.** `app/test/client/requests_test.dart`
   calls every `BridgeClient` method once through a recording transport and
   writes each request to `web/bridge/testdata/studio_requests.json`. The Go
   test `TestStudioRequestsReachARoute` replays that record against the server
   `webbridge` serves and fails on a 405, or on the mux's own `404 page not
   found`. It is cheap, it is complete, and it needs no daemon, no Flutter and
   no environment variable. Regenerate the record with:

   ```sh
   cd app && UPDATE_STUDIO_REQUESTS=1 flutter test test/client/requests_test.dart
   ```

   Only regenerate it once the client and the bridge agree: the diff is a list
   of routes the bridge must still accept.

2. **Seeded round trips.** `web/bridge/studio_live_test.go` builds the whole
   bridge in-process (the same fixture the offline factory tests use — only the
   agent behind it is scripted), seeds it, serves it on a unix socket and runs
   `flutter test test/live` against it, passing the socket and the seed file as
   `--dart-defines`. The Dart side uses the production `BridgeClient` over the
   production unix transport. Each read asserts the seeded project is there and
   each write reads back.

Run it locally with Go and Flutter both installed:

```sh
MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge -count=1 -v
```

Without `MARSHAL_STUDIO_LIVE=1` the Go test skips, so `go test ./...` and
`scripts/test.sh` stay green on a machine with no Flutter, and each live test
file marks its tests `skip` when it finds no bridge. The `app` CI job sets the
variable, which is what makes it a required check rather than an optional one.

### A new client call

`app/test/client/client_calls.dart` lists every `BridgeClient` method with how
the live suite covers it: the live test file that calls it, or a reason
beginning `requests only: `. Three tests hold that table to the client, so a new
call cannot arrive unaccounted for:

- `every client method is listed` reads `bridge_client.dart` and fails on a
  method in no entry, and on an entry naming no method.
- `a live claim names a file that makes the call` fails when an entry claims a
  live file that does not exist or does not call the method.
- `every call is covered or explained` fails on an empty or malformed value.

Adding a method therefore means regenerating the request record, adding the
entry, and — if the entry claims live coverage — writing the live test that
makes the call. A changed path, method or body shows up in the record diff,
which is the reviewable artifact.

The live suite stops short of a browser: the listener guard in front of the
Studio is `scripts/studio-smoke.sh`'s subject, and the real-agent chain is the
first-run plan's, not this one's.

## Performance and security

The default Go suite already contains wall-clock performance budgets. In one
shared cloud run with concurrent work, `TestStackBusyFlipBudget`,
`TestStackPatchApplyBudget`, and `TestStackRoundTripBudget` exceeded their
10 ms, 2 ms, and 50 ms median budgets respectively. This is an observed
failure, not proof of a regression: runner load was uncontrolled. On the first
GitHub Actions run all three also failed (10.73 ms, 2.57 ms and 69.09 ms).
The 12 named latency-budget tests are excluded from CI and remain available
on the developer laptop. Run them without `-short` and with other intensive
work stopped:

```sh
CGO_ENABLED=1 go test -p=1 ./internal/acp ./internal/app/tui -count=1 -timeout 20m \
  -run '^Test(NoticeCallBudget|ControlCallBudget|AnswerCallBudget|ResponseBarrierBudget|SettingsCallBudget|NoteCallBudget|BrowserCallBudget|EndCallBudget|StackBusyFlipBudget|StackPatchApplyBudget|StackRoundTripBudget|AKeyPressOverThePipeBudget)$'
```

Results vary with the laptop, power mode and load. These tests retain their
existing absolute budgets; a failure warrants investigation and comparison
with a repeatable local baseline. The default `go test ./...` still runs them.

Existing ACP benchmarks (`go test ./internal/acp -run '^$' -bench .`) can
track trends on a controlled machine. Shared runners vary in load and CPU, so
absolute latency thresholds there would be noisy rather than deterministic.
Before making performance a merge gate, establish a representative workload,
a dedicated runner, repeated baselines, and an agreed regression budget.

Deterministic security behavior belongs in the ordinary suite: retain tests for
permission rules, sandbox boundaries, authentication, and secret handling.
`go vet` adds static checks but is not a security audit. Dependency advisory
scans such as `govulncheck` or `npm audit` change as vulnerability databases
change; run them separately on a schedule and triage findings, rather than
claiming they are reproducible offline or silently making them release gates.
A future security job should pin scanner versions, define severity and
exception policy, and consider private dependency and fork permissions.
