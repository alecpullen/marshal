# Implementation Plan: Watches & Poller Shutdown Cancellation, Atomic Reroute, and Studio UX

Follow `AGENTS.md` and `docs/studio-flutter/design-system.md`. Keep `web/` standard-library only (`TestWebIsStdlibOnly`) and keep `app/lib/src/ui/` strictly on `../kit/kit.dart` and `../tokens.dart`.

---

### Task 1: Cancel `StartPoller` in-flight polls immediately on `f.done`

**Files:**
- `web/bridge/poller.go`
- `web/bridge/poller_test.go`

**Changes:**
1. In `web/bridge/poller.go` (`StartPoller`, lines 21-47):
   - Inside the goroutine, derive `rootCtx, rootCancel := f.autoContext()` with `defer rootCancel()`.
   - On each `<-t.C` tick, derive the tick context from `rootCtx`: `ctx, cancel := context.WithTimeout(rootCtx, interval)` instead of `context.Background()`.
2. In `web/bridge/poller_test.go`:
   - Add a test (`TestStartPollerCancelsInFlightPollOnClose`) using an `httptest.Server` handler that signals when the forge request arrives and blocks on `<-r.Context().Done()`. Start `f.StartPoller(20 * time.Millisecond)` with a watching repo pointing at `srv.URL`, wait for the request to arrive, call `f.Close()`, and assert the handler observes `r.Context().Done()` promptly (well below a long poll interval, e.g. within 1s while `interval` is 30s — or kick off via a short ticker and verify `Close()` cancels an in-flight request whose timeout is much larger).
   - Tip for deterministic fast test: start `StartPoller(50 * time.Millisecond)` where the handler blocks until `<-r.Context().Done()`, OR test with `interval = 10 * time.Second`? With `50 * time.Millisecond`, wait — if `interval` is `50ms`, the timeout itself would expire in 50ms! Better: use `interval = 30 * time.Millisecond`? No, if `timeout == interval`, `timeout` would also fire in 30ms. Instead, add a small internal `pollLoop(interval, timeout time.Duration)` or test `StartPoller` with `interval = 5 * time.Second`? No, we don't want a 5s test! Look at `StartPoller`: if `StartPoller` uses `pollRoot, stop := f.autoContext()` and calls `pollOnce(ctx)`, we can expose a tiny package-private helper `f.runPollerTick(rootCtx, timeout)` or `f.startPollerWithTick(tickCh <-chan time.Time, timeout time.Duration)` called by `StartPoller` (with `t.C` and `interval`), so the unit test feeds a manual tick with a 30-second timeout, observes the HTTP request start, calls `f.Close()`, and asserts `r.Context().Done()` fires in <500ms! That is 100% deterministic and instant.

**Verify:**
```bash
go test ./web/bridge -run "TestPoll|TestStartPoller" -v
```

---

### Task 2: Make watch reroute claim/restore atomic and cancel `rerouteSlot` on `f.done`

**Files:**
- `web/bridge/workspace.go`
- `web/bridge/watches.go`
- `web/bridge/watches_test.go`

**Changes:**
1. In `web/bridge/workspace.go`:
   - Add `SpendWatchReroute(watchID string) (RerouteRule, bool, error)`:
     - Under `w.mu.Lock()`, look up `r, ok := w.watchRules[watchID]`.
     - If `!ok || r.Reroute == nil`, return `RerouteRule{}, false, nil`.
     - Copy `claimed := *r.Reroute`, set `r.Reroute = nil`, assign `w.watchRules[watchID] = r`, and persist via `w.save()`.
     - Return `claimed, true, err` (if `save()` fails, still return the error; caller logs it, and `r.Reroute` in memory is already cleared so no duplicate fire runs concurrently).
   - Add `RestoreWatchReroute(watchID string, rule RerouteRule) error`:
     - Under `w.mu.Lock()`, look up `r, ok := w.watchRules[watchID]`.
     - If `!ok || r.Reroute != nil`, return `nil` (never resurrect a deleted rule or overwrite a newer rule).
     - Copy `cp := rule`, set `r.Reroute = &cp`, assign `w.watchRules[watchID] = r`, and return `w.save()`.
2. In `web/bridge/watches.go`:
   - In `applyReroute(watchID, watchName string, rule RerouteRule)` (lines 206-227):
     - Call `claimed, ok, err := f.ws.SpendWatchReroute(watchID)`.
     - If `err != nil`, log `"webbridge: drop watch rule failed"`.
     - If `!ok`, return immediately (another concurrent event already claimed/spent this reroute, or the watch rule was deleted).
     - Call `f.rerouteSlot(watchID, watchName, claimed)`. On error, log and call `f.ws.RestoreWatchReroute(watchID, claimed)` plus `f.auditf(AuditEvent{Event: AuditRerouteFailed, ...})`.
   - In `rerouteSlot` (line 230):
     - Replace `context.WithTimeout(context.Background(), 15*time.Second)` with:
       ```go
       parent, stop := f.autoContext()
       defer stop()
       ctx, cancel := context.WithTimeout(parent, 15*time.Second)
       defer cancel()
       ```
3. In `web/bridge/watches_test.go`:
   - Add `TestApplyRerouteConcurrentFireRunsOnce`: store a watch rule with a reroute, launch multiple goroutines calling `f.applyReroute(...)` concurrently (synchronized with a start barrier), and verify `config/set_routing` is called exactly once and exactly one reroute record is stored.
   - Add `TestRestoreWatchRerouteDoesNotResurrectDeletedRule`: spend a reroute, call `DeleteWatchRule`, call `RestoreWatchReroute`, and verify `WatchRule` still returns `ok == false`.
   - Add `TestRerouteSlotCancelsOnFleetClose`: use a fake control transport that blocks on `ctx.Done()`, call `f.Close()`, and assert `rerouteSlot` returns `context.Canceled` promptly.

**Verify:**
```bash
go test -race ./web/bridge -run "TestWatch|TestApplyReroute|TestRestoreWatchReroute|TestRerouteSlot|TestWebIsStdlibOnly" -v
```

---

### Task 3: Fix `WatchesModel` live updates, `onWrote` signals, and agent choices

**Files:**
- `app/lib/src/model/watches_model.dart`

**Changes:**
1. Add an immutable `WatchAgentChoice` class:
   ```dart
   @immutable
   class WatchAgentChoice {
     const WatchAgentChoice({
       required this.id,
       required this.label,
       required this.detail,
     });
     final String id;
     final String label;
     final String detail;
   }
   ```
   Add `this.agents = const []` to `WatchChoices`, and add `bool get hasModels => models.isNotEmpty;` (keep `isEmpty` as `slots.isEmpty && models.isEmpty` or update doc so callers check `models.isEmpty` explicitly).
2. In `WatchesModel`:
   - Override `@override bool get followsRows => true;` so open watch details refresh automatically whenever `load()` updates rows.
   - In `stop(WatchInfo watch)` (lines 212-215): call `onWrote?.call();` immediately after `await _requireBridge().stopWatch(watch.agentID, watch.id);` and before `await load();`.
   - In `undoReroute(String rerouteID)` (lines 195-196): await `_requireBridge().undoReroute(rerouteID)`, then call `onWrote?.call();` and `await load();`.
   - In `choices()` (lines 220-225): fetch `bridge.models()` and `bridge.agents()` independently (wrapping each in its own `try/catch` so a failure in one still returns the other). Build `WatchAgentChoice` entries from each `AgentStatus` (label from non-empty `title`/`name` else `id`, detail from `id` and `status.wire`).

**Verify:**
```bash
cd app && flutter test test/boundary_test.dart
```

---

### Task 4: Fix `WatchForm` owner picker / On-trip logic and add `Open agent` to `WatchesTab`

**Files:**
- `app/lib/src/ui/automations/watch_form.dart`
- `app/lib/src/ui/automations/watches_tab.dart`
- `app/lib/main.dart`
- `app/test/ui/watches_test.dart`

**Changes:**
1. In `app/lib/src/ui/automations/watch_form.dart`:
   - Add owner selection state: default to Studio (`_customAgent = false`, `_selectedAgent = ''`).
   - Render a `Menu` picker under a `'Target'` / `'Agent'` label offering:
     - `'Studio'` (`'The bridge’s own control session'`) → sets Studio (`_selectedAgent = ''`, `_customAgent = false`)
     - One `MenuChoice` per `agent` in `widget.choices.agents` → selects `agent.id` (`_customAgent = false`)
     - `'Another agent id'` (`'Type an agent id directly'`) → sets `_customAgent = true` and shows the `Field(label: 'Agent id', controller: _owner, ...)`.
   - Update `_agent` getter to return `_customAgent ? _owner.text.trim() : _selectedAgent`.
   - In `On trip`:
     - Pass `options: _isStudio ? const ['Notify'] : const ['Notify', 'Resume the agent']`.
     - Remove `unavailable:` from `On trip` (so `Notify` and `Resume the agent` are never disabled when models fail to load).
     - In `_request`, set `resume: !_isStudio && _resume`.
   - For the Reroute section (shown whenever `_isStudio`):
     - If `widget.choices.models.isNotEmpty`, show the `Reroute` toggle, `Slot`, and `_ModelChoice` picker.
     - Else, show the muted text `'The bridge could not list the models, so a reroute is not offered.'` (and keep `_reroute` false so `_valid` is unaffected).
2. In `app/lib/src/ui/automations/watches_tab.dart`:
   - Add optional `final ValueChanged<String>? onOpenAgent;` to `WatchesTab` and `_WatchDetail`.
   - In `_WatchDetail`:
     - When `watch.agentID.isNotEmpty && watch.agentID != 'studio'` and `widget.onOpenAgent != null`, show a `Btn('Open agent', onTap: () => widget.onOpenAgent!(watch.agentID))`.
     - In `didUpdateWidget`: only reset `_undone = false` when `oldWidget.watch.lastReroute?.id != widget.watch.lastReroute?.id` (leaving `_note` intact so both live reloads that clear `lastReroute` and existing scripted tests in `watches_test.dart:133-191` where `GET /api/watches` still returns `rr-1` stay consistent).
3. In `app/lib/main.dart`:
   - Pass `onOpenAgent: (id) => _open?.call(Place(PlaceKind.thread, host: host, id: id))` to `WatchesTab` in `_Sections.automations(...)`.
4. In `app/test/ui/watches_test.dart`:
   - Update any existing `WatchForm` test affected by the new owner picker (checking how existing tests interact with `showWatchForm`).
   - Add tests verifying:
     - `WatchesModel.stop` calls `onWrote` and reloads.
     - `WatchesModel.undoReroute` calls `onWrote`, reloads, and updates an open detail sheet via `followsRows`.
     - `WatchForm` hides `'Resume the agent'` for Studio watches, reveals it when an agent is picked from the picker, sends `resume: false` for Studio watches, and keeps `'Notify'` enabled even when `choices.models` is empty while showing the reroute-unavailable note.
     - `_WatchDetail` shows `'Open agent'` for an agent-owned watch and invokes `onOpenAgent(watch.agentID)`, and omits it for `'studio'` watches.

**Verify:**
```bash
go test ./web/bridge/...
cd app && flutter test
```
