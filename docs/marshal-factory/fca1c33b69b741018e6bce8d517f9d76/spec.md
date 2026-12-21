# Watches & Poller: Shutdown Cancellation, Atomic Reroute, and Studio UX

## Problem

The bridge's forge poller and watch-reroute runtime (`web/bridge/poller.go`, `web/bridge/watches.go`, `web/bridge/workspace.go`) and Studio's Watches UI (`app/lib/src/model/watches_model.dart`, `app/lib/src/ui/automations/watch_form.dart`, `app/lib/src/ui/automations/watches_tab.dart`) contain concurrency, shutdown, and UX defects:

1. **`StartPoller` ignores `f.done` during in-flight polls (`web/bridge/poller.go:37`).** The doc comment at lines 18-20 explicitly states that the poller derives its context from `f.done` so an in-flight HTTP call is cancelled at shutdown, but line 37 calls `context.WithTimeout(context.Background(), interval)` (default 5 minutes). A hung forge HTTP call blocks poller shutdown until the full interval expires.
2. **Non-atomic watch reroute spend and uncancellable context (`web/bridge/watches.go:206-254`).**
   - `applyReroute` reads the watch rule via `f.ws.WatchRule(watchID)` and clears `Reroute` via `f.ws.PutWatchRule(watchID, spent)` in two separate lock acquisitions. Because `onControlNotification` spawns `go f.applyReroute(...)` for each `"fired"` notification, rapid duplicate fire events can both observe a non-nil `rule.Reroute` and execute `rerouteSlot` twice (recording two reroutes and potentially overwriting `From`).
   - `rerouteSlot` (`watches.go:230`) calls `context.WithTimeout(context.Background(), 15*time.Second)` instead of deriving from `f.autoContext()` (`f.done`), keeping RPCs alive past daemon shutdown.
   - When `rerouteSlot` fails, `applyReroute` restores `stored` with `PutWatchRule`, which can resurrect a watch rule that was deleted while the RPC was in flight.
3. **`WatchForm` usability and broken reroute-availability logic (`app/lib/src/ui/automations/watch_form.dart`).**
   - The `Agent` field forces typing a raw agent ID instead of choosing `Studio (bridge)` or picking from the host's live agents.
   - `On trip` always renders `'Resume the agent'` even when `_isStudio` is true, and `_request` sends `resume: _resume` for Studio watches even though Studio's control session has no agent to resume.
   - `WatchChoices.isEmpty` (`watches_model.dart:117`) checks `slots.isEmpty && models.isEmpty`, which is always `false` because `slots` defaults to `['default', 'fast', 'reviewer']`. Worse, `watch_form.dart:210-213` passes `unavailable: widget.choices.isEmpty ? ... : null` onto the `On trip` `_Choice` widget (which would disable `Notify` and `Resume the agent` if `isEmpty` were ever true!), while line 215 still renders the Reroute toggle even when `choices.models` is empty.
4. **Stale Watches detail, stale Overview signals, and missing agent navigation (`watches_model.dart`, `watches_tab.dart`).**
   - `WatchesModel.stop` (`watches_model.dart:212-215`) omits `onWrote?.call()` (unlike `create` at line 204), leaving Overview's tripped-watch card stale after stopping a watch.
   - `WatchesModel.undoReroute` (`watches_model.dart:195-196`) neither calls `onWrote?.call()` nor calls `await load()`, leaving the watch row and open detail showing stale `lastReroute` data.
   - `WatchesModel` does not override `followsRows => true`, so an open watch detail sheet never refreshes its readings, fire count, state, or cleared `lastReroute` when `load()` runs.
   - `_WatchDetail` offers no way to open the owning agent thread when `watch.agentID != 'studio'`.

## Goals & Decisions

1. **Poller shutdown cancellation (`web/bridge/poller.go`):**
   - Derive the poller's root context via `rootCtx, rootCancel := f.autoContext()` (from `web/bridge/automation.go:186`, which cancels immediately when `f.done` closes) with `defer rootCancel()`, and derive each tick's timeout from `rootCtx`: `ctx, cancel := context.WithTimeout(rootCtx, interval)`.
2. **Atomic reroute claim/restore and cancellable `rerouteSlot` (`web/bridge/workspace.go`, `web/bridge/watches.go`):**
   - Add `SpendWatchReroute(watchID string) (RerouteRule, bool, error)` to `Workspace`: under `w.mu.Lock()`, look up `w.watchRules[watchID]`; if absent or `r.Reroute == nil`, return `(RerouteRule{}, false, nil)`. Otherwise copy `*r.Reroute`, set `r.Reroute = nil`, update `w.watchRules[watchID] = r`, call `w.save()`, and return `(claimed, true, err)`.
   - Add `RestoreWatchReroute(watchID string, rule RerouteRule) error` to `Workspace`: under `w.mu.Lock()`, if `r, ok := w.watchRules[watchID]; ok && r.Reroute == nil`, set `cp := rule; r.Reroute = &cp`, save `w.watchRules[watchID] = r`, and persist. If the watch rule was deleted in the meantime, do nothing (no resurrection).
   - Update `applyReroute` to claim via `f.ws.SpendWatchReroute(watchID)` before calling `rerouteSlot` — returning early when `claimed == false` — and restoring via `f.ws.RestoreWatchReroute(watchID, claimed)` on `rerouteSlot` failure.
   - Update `rerouteSlot` to derive its 15-second timeout from `f.autoContext()` so shutdown cancels in-flight routing RPCs immediately.
3. **WatchesModel live updates & agent choices (`app/lib/src/model/watches_model.dart`):**
   - Override `@override bool get followsRows => true;`.
   - Call `onWrote?.call()` in `stop(...)` right after `stopWatch` succeeds (before `await load()`).
   - Update `undoReroute(String rerouteID)` to call `onWrote?.call()` and `await load()` after `bridge.undoReroute(rerouteID)` succeeds.
   - Add an immutable `WatchAgentChoice` (`id`, `label`, `detail`) and `List<WatchAgentChoice> agents = const []` on `WatchChoices`. Have `WatchesModel.choices()` fetch `bridge.models()` and `bridge.agents()` independently (catching each failure on its own so neither breaks the other), populating `agents` with non-empty agent choices sorted deterministically.
4. **WatchForm & WatchesTab UX (`app/lib/src/ui/automations/watch_form.dart`, `watches_tab.dart`, `app/lib/main.dart`):**
   - Strictly kit-only (`kit.dart` + `tokens.dart`).
   - In `_WatchForm`:
     - Replace the raw-ID-only `Agent` field with a `Menu` picker offering `'Studio'` (`The bridge’s own control session`), every agent in `widget.choices.agents`, and `'Another agent id'` (which reveals the manual `Field` for typing an arbitrary ID when needed or when no agents were loaded). Default to `Studio`.
     - In `On trip`: when `_isStudio` is true, show only `['Notify']` and send `resume: false`; when targeting an agent, show `['Notify', 'Resume the agent']`.
     - Remove `unavailable` from `On trip` (Notify/Resume never depend on model discovery). For the Reroute section (shown only when `_isStudio`): offer the `Reroute` toggle when `widget.choices.models.isNotEmpty`; when `widget.choices.models.isEmpty`, show the muted notice `'The bridge could not list the models, so a reroute is not offered.'` instead of offering an unusable toggle.
   - In `WatchesTab` and `_WatchDetail`:
     - Add optional `ValueChanged<String>? onOpenAgent`.
     - When `watch.agentID.isNotEmpty && watch.agentID != 'studio'` and `onOpenAgent != null`, show a `Btn('Open agent', onTap: () => onOpenAgent!(watch.agentID))`.
     - Because `WatchesModel.followsRows` is `true`, ensure `_WatchDetail` reads the live `widget.watch` cleanly (and resets `_undone` if `widget.watch.lastReroute == null` or changes).
   - Wire `onOpenAgent: (id) => _open?.call(Place(PlaceKind.thread, host: host, id: id))` in `app/lib/main.dart`.

## Non-Goals

- Changing the SSE stream contract (`web/bridge/contract/stream.go`) or `FleetStore`.
- Allowing reroute rules on non-Studio (agent-owned) watches (reroutes rewrite user-global config and remain Studio-only).

## Verification

- `go test ./web/bridge/...` passes, including new tests for poller cancellation on `f.Close()`, single-execution guarantee under concurrent `applyReroute`, non-resurrection on restore after delete, and `rerouteSlot` cancellation on `f.Close()`.
- `cd app && flutter test` passes, including `test/ui/watches_test.dart`, `test/ui/automations_test.dart`, `test/boundary_test.dart`, `test/design_rules_test.dart`, `test/tooltips_test.dart`, `test/states_test.dart`, and `test/overflow_test.dart`.
