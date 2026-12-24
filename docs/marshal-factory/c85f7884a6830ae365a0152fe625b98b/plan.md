# Two causes of checks that fail for no good reason: implementation plan

**Goal.** A recovering daemon no longer fails the restart test, and workers format Dart code before they push it.

**Spec.** `docs/steady-checks-2/feature-spec.md` (C1, C2).

**Base commit.** `2559e0f38` on `main`.

**Non-goals.** No change to the daemon, to what it answers while it recovers, or to CI.

**Assumptions.** `daemon.NewClient(socket).Attach` returns an error whose text holds the daemon's own words,
"the daemon is recovering Factory work; try again shortly" (`startupRecoveryBody` in `cmd/webbridge/main.go`).

## Task 1 — The restart test waits for recovery

**Goal.** C1.

**Files.** `cmd/webbridge/drain_e2e_test.go`.

**Steps.**

1. In `(d *e2eDrain) attach`, put the `Attach` call in a loop. When it fails and the error's text contains
   "try again shortly", wait 200 ms and call it again.
2. Any other error fails the test at once, with the message it has today.
3. Stop when the function's existing 60 second context ends, and fail with the last error.
4. Say in the function's comment why it tries again.

**Tests.** The change is to a test. `TestDurableDrainEndToEnd` must pass three times in a row.

**Verify.** `go test ./cmd/webbridge/ -run 'TestDurableDrainEndToEnd$' -count=3`

**Commit.** `Steady checks: Task 1 — the restart test waits for recovery`, ending with the line `Plan-step: 1`

## Task 2 — Workers are told to format Dart code

**Goal.** C2.

**Files.** `AGENTS.md`.

**Steps.**

1. In the first code block under "Commands", add this line directly after `gofmt -w .`:

   ```
   (cd app && dart format lib test)   # format the Studio's Dart code; CI fails on unformatted code
   ```

2. In the section "The Studio's UI", add this bullet at the end of its first list:

   ```
   - Run `dart format lib test` in `app/` before you commit a Dart change, generated files and tests
     included. CI runs the same command and fails when it would change anything.
   ```

**Tests.** None: this is a document.

**Verify.** `git diff --check`

**Commit.** `Steady checks: Task 2 — format Dart code before a commit`, ending with the line `Plan-step: 2`

## Final verification

- `go vet ./cmd/webbridge/`, `gofmt -l cmd`, `git diff --check`

**Integration note.** Nothing depends on this.
