# B1 — Rollover, session resume & live reload integrity

- **Goal:** Eliminate conversation history wipes on config reload and session resume when rollover is enabled, make live `Runner.CopyFrom` race-free, fix rollover archival cursor and turn-count accounting, prevent post-error message ID collisions in `session.State`, and enforce the documented `WatchManager`-before-`JobManager` shutdown order in `newSessionLocked`.
- **Non-goals:**
  - Do **not** alter rollover policy defaults (`SmallWindowRolloverMaxTokens`, `TurnCountThreshold`) or SQLite schema.
  - Do **not** touch `internal/agent/execute.go`, `chat.go`, or `finalize.go` (owned by B3).
  - Do **not** touch `internal/sandbox/`, `internal/permissions/`, or `internal/tools/mcp/` (owned by B2).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Every new test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B1

## Contracts

### `internal/rollover`

```go
// internal/rollover/controller.go
// Resume attaches the controller to an existing generation row loaded from SQLite
// instead of inserting a duplicate seq=0 row.
func (c *Controller) Resume(genID string, seq int, seedDigest string, turnsInGen int)
```

### `internal/app/session`

```go
// internal/app/session/session.go
// RestoreGeneration restores the active generation metadata loaded from SQLite
// on session resume, setting StartMsgID from the generation's boundary rather
// than advancing it past already-loaded messages.
func (s *State) RestoreGeneration(genID string, seq int, seedDigest string, startMsgID int)
```

### `internal/agent`

```go
// internal/agent/runner.go
// reloadMu sync.RWMutex guards reloadable Runner fields copied by CopyFrom
// and snapshotted at RunTaskWithImages entry.
//
// turnConfigSnapshot holds the turn-scoped dependencies copied once under
// r.reloadMu.RLock() at the start of RunTaskWithImages so concurrent
// reloadAgentRuntime -> CopyFrom cannot race with an active turn or its
// parallel tool goroutines.
```

---

## Task 1: Fix rollover history wipes on session resume (`WithExistingSession`) and config reload (`reloadAgentRuntime`)

- **Goal:** Ensure resuming a session or reloading config with rollover enabled preserves all prior conversation history and generation rows instead of resetting `seq=0` with `StartMsgID = lastMsg` and `SeedDigest = ""`.
- **Files:**
  - `internal/rollover/controller.go`
  - `internal/rollover/controller_test.go`
  - `internal/app/session/session.go`
  - `internal/app/session/messages.go`
  - `internal/app/session/session_test.go`
  - `internal/app/app.go`
  - `internal/app/runtime.go`
  - `internal/app/rollover_wiring_test.go`
- **Steps:**
  1. In `internal/rollover/controller.go`:
     - Add `func (c *Controller) Resume(genID string, seq int, seedDigest string, turnsInGen int)` setting `c.genID`, `c.seq`, `c.seedDigest`, `c.turnsInGen`, and `c.started = true` under `c.mu` without inserting a new row in SQLite.
  2. In `internal/app/session/session.go`:
     - Add `func (s *State) RestoreGeneration(genID string, seq int, seedDigest string, startMsgID int)` setting `s.generation = GenerationState{ID: genID, Seq: seq, SeedDigest: seedDigest, StartMsgID: startMsgID}` under `s.mu`.
  3. In `internal/app/app.go` (`buildAgentRunnerWithLock`, `L1591-1607`, and `reloadAgentRuntime`, `L2975-3029`):
     - Distinguish a **fresh session** from an **existing/reloaded `State`** (check whether `state.Generation().ID != ""` or `database.GenerationsForSession(state.SessionID())` returns existing rows, or accept a `reloading bool` flag in `buildAgentRunnerWithLock`):
       - **On reload (`reloading == true`)**: If the live runner already has a `Rollover` and rollover remains enabled, preserve the current generation ID/seq/seedDigest via `rolloverCtrl.Resume(...)` without calling `rolloverCtrl.Start(ctx)` or `state.BeginGeneration(...)`! If rollover was previously disabled and is now newly enabled during a reload, start generation 0 with `StartMsgID = 0` (NOT `lastMsg.ID`) so existing messages stay in history until the first real rollover triggers. Also close `newRunner.Rollover` on error rollback at `app.go:2994-3010`.
       - **On session resume (`WithExistingSession` in `runtime.go:1829-1954`)**: Query `database.GenerationsForSession(sessionID)`. If rows exist, pick the latest row (`last`), determine `startMsgID` as the last loaded message ID strictly before `last.StartedAt` (or `0` when `last.Seq == 0`), call `rolloverCtrl.Resume(last.ID, last.Seq, last.SeedDigest, 0)` and `state.RestoreGeneration(last.ID, last.Seq, last.SeedDigest, startMsgID)`. If no generation rows exist yet for a resumed session (e.g., rollover newly enabled on an older session), start generation 0 with `StartMsgID = 0` so all loaded messages remain visible to `buildHistoryMessages`.
  4. In `internal/app/rollover_wiring_test.go`, add tests:
     - `TestReloadPreservesHistoryAndGenerationWithRolloverEnabled`: starts a session with rollover enabled, adds messages, calls `reloadAgentRuntime`, asserts `State.Generation()` keeps its original `ID`/`StartMsgID`/`SeedDigest`, `buildHistoryMessages` retains all prior messages, and no duplicate `seq=0` row is inserted in `session_generations`.
     - `TestResumeExistingSessionRestoresGenerationAndHistory`: persists messages and a generation row, resumes via `WithExistingSession`, asserts `State.Generation()` restores `Seq`/`SeedDigest`/`StartMsgID` and prior history is preserved (not dropped).
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/rollover/... ./internal/app/session/... ./internal/app -run 'Rollover|Resume|Reload'` — all pass.
- **Commit:** `bh-1: task 1 — preserve rollover generation and history across reload and session resume`

---

## Task 2: Fix `Rollover.Cursor` reset and `Controller.Archive` / `EndTurn` turn-count accounting

- **Goal:** Stop `Rollover.Cursor` from skipping archival on Turn 2+ and post-rollover generations, and count user turns via `EndTurn()` instead of inflating `turnsInGen` by `len(msgs)` inside `Archive`.
- **Files:**
  - `internal/rollover/controller.go`
  - `internal/rollover/controller_test.go`
  - `internal/agent/rollover.go`
  - `internal/agent/runner.go`
  - `internal/agent/rollover_test.go`
- **Steps:**
  1. In `internal/rollover/controller.go`:
     - In `(*Controller).Archive` (`L85-89`), remove `c.turnsInGen += len(msgs)` (archiving wire messages is not completing user turns).
     - Verify `(*Controller).EndTurn()` (`L106-110`) increments `c.turnsInGen++` under `c.mu`.
     - Update any unit test in `internal/rollover/controller_test.go` that relied on `Archive` bumping `turnsInGen` and add `TestControllerArchiveDoesNotInflateTurnsInGen`.
  2. In `internal/agent/rollover.go` and `internal/agent/runner.go`:
     - Reset `r.Rollover.Cursor = 0` at the start of `RunTaskWithImages` when `messages` is freshly constructed (`runner.go:1407-1431`, setting the initial cursor to the index immediately after replayed history so `flushArchive` archives only newly produced turn messages, not duplicates of replayed history).
     - Reset `r.Rollover.Cursor = 0` inside `rolloverAndContinue` (`rollover.go:145-160`) and `summarizeAndContinue` whenever `messages` is replaced with a rebuilt short slice.
     - In `RunTaskWithImages`'s end-of-turn defer (`runner.go:1460-1474`), call `r.Rollover.Controller.EndTurn()` once per completed turn before calling `maybeRollover`.
  3. In `internal/agent/rollover_test.go`, add tests:
     - `TestRolloverArchivesAcrossMultipleTurnsAndPostRollover`: runs Turn 1 (20 wire messages), Turn 2 (6 wire messages), triggers a mid-turn rollover, runs subsequent steps, and asserts `archived_turns` contains Turn 2's messages and the new generation's messages.
     - `TestSingleTurnWithManyToolCallsDoesNotTripTurnCountRollover`: runs a 1-turn interaction with 20 tool calls (>40 wire messages) with `TurnCountThreshold = 40` and asserts `TurnsInGeneration == 1` and no turn-count rollover fires.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/rollover/... ./internal/agent -run 'Rollover|Archive|TurnCount'` — all pass.
- **Commit:** `bh-1: task 2 — reset Rollover.Cursor per wire and count turns via EndTurn`

---

## Task 3: Make `Runner.CopyFrom` race-free, fix `appendMessageStepped` ID collision, and fix `newSessionLocked` shutdown order

- **Goal:** Eliminate the live `CopyFrom` data race on `Runner` (and copy all reloadable fields including `Rollover`), guarantee monotonic in-memory message IDs after failed DB inserts, and close `WatchManager` before `JobManager` in `newSessionLocked`.
- **Files:**
  - `internal/agent/runner.go`
  - `internal/agent/runner_reload_race_test.go` (new)
  - `internal/app/session/messages.go`
  - `internal/app/session/messages_test.go`
  - `internal/app/runtime.go`
  - `internal/app/app.go`
- **Steps:**
  1. In `internal/agent/runner.go`:
     - Add `reloadMu sync.RWMutex` to `Runner`.
     - In `(*Runner).CopyFrom(other *Runner)` (`L707-775`): acquire `r.reloadMu.Lock()` (and `defer r.reloadMu.Unlock()`), take `r.forceClassMu.Lock()` around `r.ForceClass = other.ForceClass`, and also copy the previously omitted reloadable fields (`Rollover`, `VisionOverrides`, `SaveVisionOverrides`, `ProviderConfigHash`, `ImageSource`, `SuppressParseRepairFeedback`, `TemperatureOverride`, `ThinkingOverride`) when non-nil / reloaded.
     - Add helper `r.snapshotReloadable()` under `r.reloadMu.RLock()` called at `RunTaskWithImages` entry so active turn execution and parallel tool goroutines read immutable turn-local values (or guard live reads via `r.reloadMu.RLock()`).
  2. In `internal/agent/runner_reload_race_test.go`:
     - Add `TestRunnerCopyFromConcurrentWithRunTask`: runs `RunTask` with parallel tool execution in one goroutine while calling `Runner.CopyFrom(rebuilt)` repeatedly from another goroutine under `-race`, asserting zero data races and clean completion.
  3. In `internal/app/session/messages.go` (`appendMessageStepped`, `L354-432`):
     - When `persisted == true`, guard against `dbID` colliding with a prior unpersisted in-memory ID: `if id < s.nextMsgID { id = s.nextMsgID }` (keeping `DBID = dbID` for database references) and always advance `if s.nextMsgID <= id { s.nextMsgID = id + 1 }`, asserting `parent != id`.
     - Add `TestAppendMessageSteppedNoCollisionAfterDBFailure` in `internal/app/session/messages_test.go`: simulates a failed `SaveMessageWithImages` followed by a successful one returning the same SQLite rowid, asserting distinct `ID`s and acyclic `parentOf`.
  4. In `internal/app/runtime.go` (`newSessionLocked`, `L2732-2741`, and `L1340`) and `internal/app/app.go` (`L3101-3106`):
     - Swap shutdown order in `newSessionLocked` so `oldWatchMgr.Close(sc)` executes **before** `oldCommandService.manager.Shutdown(sc)`.
     - Call `cancel()` explicitly immediately after each `Close`/`Shutdown` call instead of `defer cancel()` inside conditional blocks.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/agent/... ./internal/app/session/... ./internal/app/...` — all pass with zero `-race` reports.
- **Commit:** `bh-1: task 3 — synchronize Runner.CopyFrom, fix message ID collision, and fix newSessionLocked shutdown order`

---

## Final Verification

```bash
go vet ./internal/rollover/... ./internal/app/... ./internal/agent/...
CGO_ENABLED=1 go test -race -short -count=1 ./internal/rollover/... ./internal/app/session/... ./internal/agent/... ./internal/app/...
```

Expected outcome: zero vet warnings, zero data races, and all rollover, reload, resume, and session tests pass.
