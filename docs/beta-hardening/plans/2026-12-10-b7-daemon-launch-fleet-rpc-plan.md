# B7 — Daemon launch, reconnect, RPC sheet & `/fleet` hardening

- **Goal:** Track the active session ID across `/new` in `daemonLoop.sessionStep`, eliminate the 60-second `SIGTERM`/exit hang in `daemonLoop.reconnect`, fix `pumpFleetChanged` goroutine leaks and cancelled-context relaunches, make concurrent `rpc.Session.Sheet` / `RefreshSheet` calls race-free, and fix `/fleet` duplicate final-question answers, stale finish modal clobbering, approval `Pending.ID` binding, help overlay key interception, Diff retry lockouts, and nil-client guards.
- **Non-goals:**
  - Do **not** change `web/bridge/` or `web/bridge/contract/` wire schemas.
  - Do **not** touch `internal/app/tui/` panels or root modal logic (owned by B6, except the tiny `SessionID() string` / `pumpFleetChanged` context plumbing in `internal/app/tui/model.go` and `pump.go`).
  - Do **not** break `TestTUIStaysOnTheClientSeam`.
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Every new test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B7

## Contracts

### `internal/launch`

```go
// internal/launch/launch.go
// ProgramResult carries the final active SessionID from the TUI so daemonLoop
// keys drafts, reconnects, and /fleet selection by the post-/new session rather
// than the retired initial session.
type ProgramResult struct {
	Err           error
	SessionID     string       // active session ID when the program ended (may differ after /new)
	ResumeSession string
	Detached      string
	ToFleet       bool
	Open          fleet.Target
	Draft         tui.Draft
	GaveUp        bool
}
```

### `internal/app/tui`

```go
// internal/app/tui/model.go
// SessionID returns the session ID the model is currently attached to (empty
// if m.sess is nil). Read by launch.runProgram after tea.Program exits.
func (m Model) SessionID() string
```

### `internal/acpclient/rpc`

```go
// internal/acpclient/rpc/transcript.go
// sheetEntry coordinates concurrent Sheet and RefreshSheet RPCs without
// returning empty placeholder sheets or letting stale responses overwrite
// fresher updates.
type sheetEntry struct {
	sheet   acpwire.SessionSheet
	gen     uint64        // monotonically bumped on every push notification or RefreshSheet commit
	ready   chan struct{} // closed once the initial Sheet fetch finishes (success or failure)
	failed  bool          // true if the initial Sheet fetch failed before any refresh succeeded
}
```

---

## Task 1: Fix `daemonLoop` stale `sessionID` after `/new`, 60s reconnect hang, and `pumpFleetChanged` goroutine leak

- **Goal:** Ensure `daemonLoop` tracks the current session ID after `/new`, cancels reconnect dials immediately whenever `programRunner` exits (not only on `GaveUp`), stops launching extra screens after `ctx` cancellation, and leaks zero `pumpFleetChanged` goroutines across reconnects.
- **Files:**
  - `internal/app/tui/model.go`
  - `internal/app/tui/pump.go`
  - `internal/app/tui/pump_test.go`
  - `internal/launch/launch.go`
  - `internal/launch/daemon.go`
  - `internal/launch/daemon_test.go`
- **Steps:**
  1. **Active `SessionID` propagation (`tui/model.go`, `launch/launch.go`, `launch/daemon.go`):**
     - Add `func (m Model) SessionID() string` in `internal/app/tui/model.go` returning `m.sess.ID()` when `m.sess != nil`, else `""`.
     - Add `SessionID string` to `launch.ProgramResult` (`internal/launch/launch.go:27-35`) and populate it in `runProgram` (`launch.go:255-274`) via `if s, ok := finalModel.(interface{ SessionID() string }); ok { res.SessionID = s.SessionID() }`.
     - In `(*daemonLoop).sessionStep` (`internal/launch/daemon.go:423-526`): after `progResult := l.opts.programRunner(...)`, if `progResult.SessionID != ""`, update `sessionID = progResult.SessionID` before `l.keepDraft(sessionID, ...)`, `resume.sessionID = sessionID`, `lost := fmt.Errorf(...)`, `step.selection(sessionID)`, etc.
  2. **Unconditional `stopDials()` & signal handling in `Attach`/`AttachAgent`/`reconnect` (`launch/daemon.go`):**
     - In `(*daemonLoop).reconnect` (`daemon.go:571-585`): call `stopDials()` unconditionally immediately after `l.opts.programRunner(...)` returns (before `res := <-outcome`), and if `!progResult.GaveUp && progResult.Err != nil`, close any late `res.conn` and return `progResult.Err` rather than resuming a dead terminal.
     - In `Attach` (`daemon.go:191-222`) and `AttachAgent` (`daemon.go:228-260`): wrap `ctx` with `signal.NotifyContext(ctx, syscall.SIGTERM)` (matching `Run` in `launch.go`) with `defer stop()` so `SIGTERM` cancels both the TUI and reconnect dials cleanly.
  3. **Eliminate `pumpFleetChanged` leak & cancelled-ctx relaunch (`launch/daemon.go`, `tui/pump.go`, `launch/launch.go`):**
     - In `(*daemonLoop).sessionStep` (`daemon.go:452`): pass `progCtx` (not outer `ctx`) to `daemonTUIOptions(...)` so the TUI's `m.ctx` is cancelled when `conn.lost()` fires.
     - In `internal/app/tui/pump.go` (`pumpFleetChanged`, `L60-75`): also accept `ctx context.Context` (or wire `m.ctx` so `select` exits on `<-ctx.Done()` as well as `<-done`), AND ensure `runProgram` releases the model's `fleetQuitGate` on exit (`if closer, ok := finalModel.(interface{ Close() }); ok { closer.Close() }` or `defer`) so `pumpFleetChanged` exits deterministically even when Bubble Tea terminates via `tea.WithContext(progCtx)`.
     - In `(*daemonLoop).run` (`daemon.go:349-360`): check `if err := ctx.Err(); err != nil { return err }` at the top of the `for step != nil` loop so a cancelled context never starts another fleet or session screen.
  4. In `internal/launch/daemon_test.go` and `internal/app/tui/pump_test.go`, add:
     - `TestSessionStepUsesPostNewSessionIDForDraftReconnectAndFleet`: fake `programRunner` returns `ProgramResult{SessionID: "sess-new", Draft: ...}` on disconnect and asserts `keepDraft` and `reconnect` use `"sess-new"`, not initial `"sess-old"`.
     - `TestReconnectStopsDialsWhenProgramExitsWithoutGaveUp`: fake `programRunner` returns immediately with `GaveUp: false, Err: context.Canceled` while `dialUntilAttached` would otherwise retry for 60s; asserts `reconnect` returns in `<1s`.
     - `TestDaemonLoopStopsWhenContextCancelled`: verifies `daemonLoop.run` does not launch a second step after `ctx` is cancelled.
     - `TestPumpFleetChangedExitsOnContextCancel`: verifies `pumpFleetChanged` unblocks and returns `nil` when `ctx` is cancelled without `done` closing.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/launch/... ./internal/app/tui -run 'Pump|Fleet|SessionID'` — all pass.
- **Commit:** `bh-7: task 1 — fix daemonLoop sessionID after /new, reconnect hang, and pumpFleetChanged leak`

---

## Task 2: Fix concurrent `rpc.Session.Sheet` and `RefreshSheet` race

- **Goal:** Prevent concurrent `Sheet` and `RefreshSheet` RPCs from returning empty placeholder sheets, deleting another caller's live entry, overwriting fresh refreshes with stale initial fetches, or dropping change signals.
- **Files:**
  - `internal/acpclient/rpc/transcript.go`
  - `internal/acpclient/rpc/transcript_test.go`
- **Steps:**
  1. In `internal/acpclient/rpc/transcript.go` (`Sheet` `L103-139`, `RefreshSheet` `L144-172`, and the push-notification handler that updates `s.sheets[subagentID]`):
     - Update `sheetEntry` to carry `gen uint64`, `ready chan struct{}`, and `failed bool` (per Contracts).
     - In `Sheet(subagentID)`:
       - Under `s.mu`, if `entry, ok := s.sheets[subagentID]` exists:
         - If `entry.ready != nil`: capture `ch := entry.ready`, unlock, wait on `<-ch`, then re-lock and return `entry.sheet` (or fall through to retry if `entry.failed` and the entry was removed).
         - Otherwise return `entry.sheet` immediately.
       - If missing, create `entry := &sheetEntry{ready: make(chan struct{})}`, insert into `s.sheets[subagentID]`, capture `startGen := entry.gen`, and unlock.
       - After `s.conn.Call(...)`:
         - Re-lock `s.mu`, `close(entry.ready)`, set `entry.ready = nil`.
         - On `err != nil`: only delete `s.sheets[subagentID]` if `s.sheets[subagentID] == entry && entry.gen == startGen` (if a `RefreshSheet` or push notification already populated it with `entry.gen > startGen`, keep the populated entry and return `entry.sheet`!). Mark `entry.failed = true` if deleting.
         - On `err == nil`: only assign `entry.sheet = sheet` if `entry.gen == startGen` (do not overwrite a newer push or `RefreshSheet`!), bump `entry.gen++`, call `s.signalLocked()`, and return `entry.sheet`.
     - In `RefreshSheet(ctx, req)`:
       - Under `s.mu`, ensure `entry := s.sheets[0]` exists (if newly created, leave `ready == nil` because `RefreshSheet` is explicitly fetching). Capture `startGen := entry.gen` (do **not** reset a boolean `updated = false` flag that races with `Sheet(0)`).
       - After `s.conn.Call(...)`:
         - On `err != nil`: only delete `s.sheets[0]` if we created it AND `entry.gen == startGen`.
         - On `err == nil`: under `s.mu`, if `s.sheets[0] == entry && entry.gen == startGen` (or if `entry.gen` wasn't superseded by a push notification that arrived *after* `RefreshSheet` started — bump `entry.gen++` on both push notifications and `RefreshSheet` commit!), update `entry.sheet = sheet` and bump `entry.gen++`, then call `s.signalLocked()`.
     - Update the push-notification handler in `transcript.go` to bump `entry.gen++` whenever it writes a pushed sheet update.
  2. In `internal/acpclient/rpc/transcript_test.go`, add:
     - `TestSheetConcurrentCallersWaitForInitialFetch`: launches two concurrent `Sheet(0)` calls against a gated fake server and asserts neither returns an empty `SessionSheet{}`.
     - `TestSheetDoesNotOverwriteOrDeleteConcurrentRefreshSheet`: starts `Sheet(0)` (blocked), completes `RefreshSheet` with fresh data, then lets `Sheet(0)` complete (both success-with-stale-data and error cases) and asserts `Sheet(0)` preserves the fresher `RefreshSheet` result.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/acpclient/rpc/...` — all pass.
- **Commit:** `bh-7: task 2 — make rpc.Session Sheet and RefreshSheet concurrency-safe`

---

## Task 3: Harden `/fleet` screen modals, approvals, help overlay, Diff retry, and nil-client guard

- **Goal:** Fix duplicate final answers in `/fleet` `questionModal`, correlate `finishDoneMsg` to the exact modal instance, bind inline approvals to `Pending.ID` and clear stale approvals on reconcile, make the `?` help overlay capture keys, allow Diff tab retries after transient errors, and guard `fleet.New(nil, ...)`.
- **Files:**
  - `internal/app/tui/fleet/answer.go`
  - `internal/app/tui/fleet/answer_test.go`
  - `internal/app/tui/fleet/finish.go`
  - `internal/app/tui/fleet/finish_test.go`
  - `internal/app/tui/fleet/model.go`
  - `internal/app/tui/fleet/keys.go`
  - `internal/app/tui/fleet/diff.go`
  - `internal/app/tui/fleet/diff_test.go`
  - `internal/app/tui/fleet/fleet_test.go`
- **Steps:**
  1. **Duplicate final answer (`fleet/answer.go:375-390`):**
     - In `(*questionModal).pick`: when `q.at+1 < len(q.qs)`, append to `q.answers` and advance `q.at++` as before. On the final question (`q.at+1 == len(q.qs)`), build `all := append(slices.Clone(q.answers), contract.Answer{Question: cur.text, Answer: q.chosen(cur)})` and pass `all` to `q.answer(m, contract.Answers{Answers: all})` without mutating `q.answers` so retrying after a transient failure never duplicates the last answer.
  2. **Stale `finishDoneMsg` correlation (`fleet/finish.go:300-333`):**
     - Add a monotonic `id uint64` (or pointer `modal *finishModal`) onto `finishModal` and `finishDoneMsg`.
     - In `handleFinishDone` (`L300-317`), match `f.id == msg.modalID` (not just `f.agent == msg.agentID`) so a late completion from an `Esc`-dismissed modal routes to the closed-modal Events path instead of clobbering a freshly opened `finishModal` for the same agent.
  3. **Inline approval `Pending.ID` binding (`fleet/model.go:82, 361-381`, `fleet/answer.go:110-112, 151-167`):**
     - Track `answerPendingID string` alongside `m.answer` (the agent ID) when opening inline approval.
     - In `reconcile()` (`model.go:361-381`): clear `m.answer` and `m.answerPendingID` if the agent is gone or its current pending approval ID no longer matches `m.answerPendingID`.
     - Verify `m.answerPendingID` matches before submitting `y`/`n` in `answerKey`.
  4. **Help overlay key capture (`fleet/keys.go:13-119`):**
     - In `handleKey` (right after `ctrl+c`), when `m.help` is true: close help on `?`, `esc`, or `q` (returning `m, nil`), and swallow all other keys so hidden modals/actions cannot trigger behind the help overlay.
  5. **Diff tab transient error retry (`fleet/diff.go:85-163`):**
     - When `m.diff.err != nil` (either list error where `!m.diff.loaded` or file error), allow `syncDiff()` / `diffFileCmd()` (or switching back to Diff / pressing `r`) to re-issue the RPC by clearing `m.diff.path = ""` on file-read error (`L157-162`) and re-fetching the file list in `syncDiff()` when `m.diff.err != nil && !m.diff.loaded` (guarded against tight-loop spam on state ticks by retrying on explicit user navigation or explicit retry key `r`).
  6. **Nil-client guard (`fleet/model.go:268-282`):**
     - In `waitForChange()`: return `nil` immediately if `m.fleet == nil`.
  7. Add targeted tests:
     - `fleet/answer_test.go`: `TestQuestionModalFinalRetryDoesNotDuplicateAnswer`, `TestInlineApprovalClearedWhenPendingIDChanges`.
     - `fleet/finish_test.go`: `TestStaleFinishDoneDoesNotClobberReopenedModal`.
     - `fleet/diff_test.go`: `TestDiffTransientErrorCanRetry`.
     - `fleet/fleet_test.go`: `TestHelpOverlayInterceptsKeys`, `TestWaitForChangeNilFleetDoesNotPanic`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/app/tui/fleet/...` — all pass.
- **Commit:** `bh-7: task 3 — harden fleet modals, approval identity, help overlay, diff retry, and nil guard`

---

## Final verification

```bash
CGO_ENABLED=1 go build ./cmd/marshal
CGO_ENABLED=1 go test -race -count=1 \
  ./internal/acpclient/rpc/... \
  ./internal/launch/... \
  ./internal/app/tui/fleet/... \
  ./internal/app/tui -run 'TestTUIStaysOnTheClientSeam|Pump'
go vet ./internal/acpclient/rpc/... ./internal/launch/... ./internal/app/tui/fleet/...
gofmt -l internal/acpclient/rpc internal/launch internal/app/tui/fleet internal/app/tui/pump.go internal/app/tui/model.go
```

Expected: build succeeds, zero race reports, `TestTUIStaysOnTheClientSeam` passes, `go vet` prints nothing, `gofmt -l` prints nothing.
