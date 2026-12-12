# B15 — Flutter Studio & Tray app hardening

- **Goal:** Eliminate all four P0 crashes/process leaks in `app/lib/` (unguarded `firstWhere`/`keys.first` host lookups, unbounded overlapping tray `DaemonCli` subprocesses without timeouts, unhandled `TypeError` in host discovery, and `_pull!` null-check crash in `_ThreadPlaceState._sendBack`), fix `EventStream` transport cancellation, generation races, and partial-frame corruption, fix `recordsSends()` memoization & `StackStore.reopen()`, add `_disposed` guards and async epoch checks across `ChangeNotifier` models, fix `_MarshalDraftComposerState` listener leaks, catch unhandled UI action futures, and move `_MarshalRegionState` `store.start()` out of `build()`.
- **Non-goals:**
  - Do **not** change `web/bridge/contract/` wire schemas or `app/lib/src/client/contract.g.dart`.
  - Do **not** violate `docs/studio-flutter/design-system.md` or `app/test/boundary_test.dart` (`ui/` never imports `client/`; `model/` imports only `package:flutter/foundation.dart`; `dart:io` only in `daemon/cli.dart` and `client/*_io.dart`; browser APIs only in `client/*_web.dart`; Material/Cupertino only in `ui/kit/`, `ui/tokens.dart`, and tray files).
- **Assumptions:** Flutter SDK 3.50 available (`cd app && flutter test`).
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B15

## Contracts

### `app/lib/src/client/transport.dart`

```dart
// app/lib/src/client/transport.dart
// Optional cancellation token or stream subscription cancel hook so
// EventStream.stop() aborts an in-flight SSE connection immediately on both
// Web (AbortController + reader.cancel()) and IO (client.close(force: true)).
```

### `app/lib/src/model/new_project_model.dart`

```dart
// app/lib/src/model/new_project_model.dart
// NewProjectModel accepts an empty clients map cleanly (String? _host) instead
// of throwing StateError on clients.keys.first.
```

---

## Task 1: Fix `EventStream` cancellation/races/partial-frame corruption, `BridgeClient.recordsSends`, host discovery `TypeError`, and Tray `DaemonCli` timeouts

- **Goal:** Make `EventStream` abort underlying transports on `stop()` and ignore stale generations, reset SSE frame buffers on reconnect, clear transient `recordsSends()` errors, handle `TypeError` in host discovery, and prevent overlapping/hanging tray subprocesses.
- **Files:**
  - `app/lib/src/client/transport.dart`
  - `app/lib/src/client/transport_web.dart`
  - `app/lib/src/client/transport_io.dart`
  - `app/lib/src/client/event_stream.dart`
  - `app/lib/src/client/bridge_client.dart`
  - `app/lib/src/client/host_discovery_io.dart`
  - `app/lib/src/daemon/cli.dart`
  - `app/lib/src/menu/desktop.dart`
  - `app/lib/src/menu/render.dart`
  - `app/test/client/event_stream_test.dart`
  - `app/test/client/bridge_client_test.dart`
  - `app/test/client/host_discovery_io_test.dart`
  - `app/test/daemon_cli_test.dart`
  - `app/test/menu_model_test.dart`
- **Steps:**
  1. **`EventStream` & transports (`event_stream.dart:146-190`, `transport_web.dart:51-78`, `transport_io.dart:91-110`):**
     - Wire cancellation through `StreamSubscription` cancel / `Transport.lines`:
       - In `transport_web.dart:51-78`: create a JS `AbortController`, pass its `signal` to `fetch`, and on stream cancellation / `finally` call `controller.abort()` and `reader.cancel()`.
       - In `transport_io.dart:91-110`: add a connection timeout on `HttpClient` and call `client.close(force: true)` on cancellation/`finally`.
     - In `EventStream._run(int generation)` (`event_stream.dart:156-176`): check `if (generation != _runGeneration) return;` inside `on Unauthorized`, `catch (_)`, and before setting `_state.value = StreamState.connecting`. Store and cancel the active `StreamSubscription<String>` in `stop()` (`L146-153`).
     - In `_consume` (`L180-190`): clear `_data` and `_eventId` at the start (and in `finally`) of each connection so a mid-frame disconnect never corrupts the next connection's first event.
  2. **`BridgeClient.recordsSends` & `_recordedSend` (`bridge_client.dart:1272-1292`):**
     - Clear `_recordsSends = null` in the `catch` block of `_readRecordsSends()` so transient probe failures do not permanently disable idempotent send receipts.
     - Catch `FormatException` around `jsonDecode(response.body)` in `_recordedSend` and throw `BridgeFailure`.
  3. **Host discovery `TypeError` (`host_discovery_io.dart:57-66`, `daemon/cli.dart:55`):**
     - Catch `TypeError` alongside `FormatException` in `_status()` (and validate root JSON object / field types in `DaemonStatus.fromJson`), degrading gracefully to an error/unreachable host status.
  4. **Tray `DaemonCli` & `TrayApp` (`daemon/cli.dart:78-109`, `menu/desktop.dart:53-110`, `menu/render.dart:56`):**
     - In `DaemonCli._spawn`: switch from `Process.run` to `Process.start` with a bounded timeout (e.g. `const Duration(seconds: 10)`), killing (`process.kill()`) on timeout and throwing a `DaemonException`.
     - In `DaemonCli.logPath` (`L101-109`): check `.isNotEmpty` rather than `!= null` for `MARSHAL_DATA_DIR` and `XDG_DATA_HOME`.
     - In `TrayApp._refresh()` (`desktop.dart:61-75`): add a `bool _refreshing` in-flight guard so overlapping 5-second ticks skip while a status command is already running.
     - Wrap `onSelect` / `TrayApp.select` / `DaemonCli.open` in `try/catch` (surface error in tray state / log cleanly) so `ProcessException` never escapes unhandled from `RenderHost._item` (`render.dart:56`).
  5. Add tests:
     - `event_stream_test.dart`: `stop/restart ignores stale unauthorized/error from prior generation`, `reconnect clears partial SSE frame buffer`, `stop cancels underlying line stream`.
     - `bridge_client_test.dart`: `recordsSends retries after transient error`, `recordedSend wraps non-JSON body in BridgeFailure`.
     - `host_discovery_io_test.dart`: `non-object or mistyped JSON status degrades instead of throwing TypeError`.
     - `daemon_cli_test.dart`: `spawn kills timed-out subprocess`, `logPath ignores empty env vars`.
- **Verify:** `cd app && flutter test test/client/event_stream_test.dart test/client/bridge_client_test.dart test/client/host_discovery_io_test.dart test/daemon_cli_test.dart test/menu_model_test.dart test/boundary_test.dart` — all pass.
- **Commit:** `bh-15: task 1 — fix EventStream cancellation/races, recordsSends retry, discovery TypeError, and tray CLI timeouts`

---

## Task 2: Add `_disposed` guards, `StackStore.reopen` restart, and async epoch guards across `app/lib/src/model/`

- **Goal:** Prevent post-dispose `FlutterError` exceptions, orphaned timers/PTYs, and stale async state overwrites across `ChangeNotifier` models, fix `StackStore.reopen()` on stopped streams, and handle empty `clients` in `NewProjectModel`.
- **Files:**
  - `app/lib/src/model/new_project_model.dart`
  - `app/lib/src/model/stack_store.dart`
  - `app/lib/src/model/terminal_session.dart`
  - `app/lib/src/model/agent_registry_model.dart`
  - `app/lib/src/model/files_model.dart`
  - `app/lib/src/model/preview_model.dart`
  - `app/lib/src/model/composer_model.dart`
  - `app/lib/src/model/section_model.dart`
  - `app/lib/src/model/agents_model.dart`
  - `app/lib/src/model/library_model.dart`
  - `app/lib/src/model/connections_model.dart`
  - `app/lib/src/model/bots_model.dart`
  - `app/lib/src/model/project_model.dart`
  - `app/lib/src/model/environment_model.dart`
  - `app/lib/src/model/run_model.dart`
  - `app/lib/src/model/handoff_model.dart`
  - `app/lib/src/model/connect_repo_model.dart`
  - `app/lib/src/model/factory_settings_model.dart`
  - `app/lib/src/model/marshal_model.dart`
  - `app/lib/src/model/inspect_model.dart`
  - `app/lib/src/model/signals_store.dart`
  - `app/lib/src/model/changes_model.dart`
  - `app/lib/src/model/notifications_model.dart`
  - `app/lib/src/model/inbox_model.dart`
  - `app/test/model/new_project_model_test.dart`
  - `app/test/model/stack_store_test.dart`
  - `app/test/model/terminal_session_test.dart`
  - `app/test/model/agent_registry_model_test.dart`
  - `app/test/model/composer_model_test.dart`
  - `app/test/model/marshal_model_test.dart`
  - `app/test/model/inspect_model_test.dart`
  - `app/test/model/section_model_test.dart`
- **Steps:**
  1. **`NewProjectModel` (`new_project_model.dart:53`):** make `_host` nullable (`String? _host = clients.containsKey(host) ? host : (clients.isEmpty ? null : clients.keys.first)`), guarding submit/host operations when `_host == null`.
  2. **`StackStore.reopen()` (`stack_store.dart:178-195, 217-224`):** in `_follow()`, when `_stream != null && _stream!.state.value == StreamState.stopped`, call `_stream!.start()` so reopening after auth recovery resumes live streaming.
  3. **`_disposed` guards & lifecycle cleanup:**
     - `TerminalSession` (`terminal_session.dart:95-107, 197-285`): track `_disposed`; if disposed while `await client.openTerminal` was in flight, immediately call `client.closeTerminal(...)` (ignoring close errors) and return without starting `EventStream` or calling `notifyListeners()`; check `_disposed` in `_onEvent`; catch and surface/log errors in `resize()`, `handBack()`, and `_scheduleIdle()`.
     - `AgentRegistryModel` (`agent_registry_model.dart:450-460, 602-684`): check `if (_disposed || !_visible) return;` in `_startPolling()` and set `_visible = false` in `dispose()`.
     - `ComposerModel` (`composer_model.dart:221-290, 463-489`): add `_disposed` guards after `await` and add an in-flight `_sending` guard in `send()` so rapid double-submits cannot race on `_running` and duplicate prompts.
     - `SectionModel` (`section_model.dart:83-168`): add `bool _disposed = false`, override `dispose()` and `notifyListeners()` (`if (!_disposed) super.notifyListeners()`), and guard post-await callbacks in subclasses (`agents_model`, `library_model`, `connections_model`, `bots_model`).
     - Add `_disposed` guards before post-await `notifyListeners()` in `FilesModel`, `PreviewModel`, `ProjectModel` (also skip `_readAutomations()`/`_readConfiguredAgents()` when `_read()` fails, and do not set `SaveState.dirty` in `reloadAfterStale()` when `load()` failed), `EnvironmentModel`, `RunModel`, `HandoffModel`, `ConnectRepoModel`, `FactorySettingsModel`, and `SignalsStore` (also guard before forwarding to `inbox`).
  4. **Async epoch guards & error wrapping:**
     - `MarshalModel` (`marshal_model.dart:977-1010, 1328-1344`): add a monotonic `_loadSeq` so an older `_tasks()` response cannot clobber a newer `open(draft: ...)`, check `_disposed` before calling `_save?.call(...)`, and pass `host: host` in `MarshalTask.of(answer.task)` inside `_applyStopResult`.
     - `InspectModel` (`inspect_model.dart:102-129`): add `_selectSeq` so a slower earlier `client.node(A)` never overwrites `_facts` after `select(B)`.
     - `ChangesModel` (`changes_model.dart`): add a refresh generation counter and isolate optional sub-reads (`stepDiffs`, `commitDraft`, `gate`) so their failure does not discard the main diff.
     - `NotificationsModel.testDevice` (`notifications_model.dart:453-459`): route through `_deviceAction` / `try/catch` instead of letting errors escape unhandled; in `InboxModel.openLink` (`inbox_model.dart:600-625`), catch `Object` (not only `BridgeFailure`) so `StateError`/transport/`FormatException` surface cleanly.
  5. Add unit tests across the listed `app/test/model/*_test.dart` files verifying empty `NewProjectModel` clients, `StackStore.reopen()` after stopped stream, `TerminalSession` dispose mid-open, `AgentRegistryModel` dispose mid-open no timer leak, `ComposerModel` rapid double-send, `MarshalModel` load-vs-draft epoch & `_applyStopResult` host, `InspectModel` out-of-order `select`, and `SectionModel` post-dispose safety.
- **Verify:** `cd app && flutter test test/model/ test/boundary_test.dart` — all pass.
- **Commit:** `bh-15: task 2 — add disposed guards, StackStore reopen restart, and async epoch guards across models`

---

## Task 3: Fix `main.dart` `firstWhere` crashes, `shell.dart` / `marshal_place.dart` / UI action crashes & lifecycle bugs

- **Goal:** Eliminate all 15 unguarded `firstWhere` host lookup crashes in `main.dart`, fix the `_pull!` crash and unhandled errors in `shell.dart` and settings/inspector actions, fix `_MarshalDraftComposerState` listener leaks, move `_MarshalRegionState`'s `store.start()` out of `build()`, and clean up `shell.dart` / `selection_layer.dart` / `environment_designer.dart` lifecycle bugs.
- **Files:**
  - `app/lib/main.dart`
  - `app/lib/src/ui/shell/shell.dart`
  - `app/lib/src/ui/marshal/marshal_place.dart`
  - `app/lib/src/ui/settings/access_section.dart`
  - `app/lib/src/ui/settings/usage_section.dart`
  - `app/lib/src/ui/settings/environment_designer.dart`
  - `app/lib/src/ui/settings/notifications_section.dart`
  - `app/lib/src/ui/inspector/changes_tab.dart`
  - `app/lib/src/ui/inspector/terminal_tab.dart`
  - `app/lib/src/ui/thread/selection_layer.dart`
  - `app/test/ui/composition_root_test.dart`
  - `app/test/ui/shell_test.dart`
  - `app/test/ui/shell/coordinator_test.dart`
  - `app/test/ui/inspector/changes_test.dart`
  - `app/test/ui/settings_access_test.dart`
  - `app/test/ui/settings_usage_test.dart`
  - `app/test/ui/thread/selection_test.dart`
- **Steps:**
  1. **`app/lib/main.dart` (15 `firstWhere` call sites + `EnvironmentModel` lifetime):**
     - Add a shared helper `BridgeClient _clientFor(String name)` (and nullable `BridgeClient? _maybeClientFor(String name)`) that looks up `hosts.hosts` safely without `firstWhere` throwing `StateError`, throwing a typed `BridgeFailure('Host "$name" is not available')` (or returning `null` / empty state where callers handle unavailable hosts). Replace all 15 `hosts.hosts.firstWhere(...)` sites (`L140, 159, 217, 229, 243, 293, 313, 325, 362, 428, 444, 451, 459, 469, 502`).
     - Cache/dispose `EnvironmentModel` per `(host, name)` in `_Sections` instead of instantiating a brand-new undisposed `EnvironmentModel` inline during `build()` at `main.dart:954`, and add `didUpdateWidget` in `environment_designer.dart:28-46` to rebind listeners when `widget.model` changes.
  2. **`app/lib/src/ui/shell/shell.dart`:**
     - `_ThreadPlaceState._sendBack` (`L3372-3409`): after `await Sheet.show<String>(...)`, check `final pull = _pull; if (!mounted || pull == null) return;` and wrap `await pulls.sendBack(pull, text: text)` in `try/catch` displaying failure feedback instead of throwing unhandled.
     - `_StudioState._reread` / `_rereadReports` (`L1353-1436`): add an epoch counter incremented on every host-scope change (`onHostScope`) and drop stale responses; also prune removed hosts from `_queues` and `_queueReads` (`L1082-1110`) when `HostRegistry` changes.
     - `_MarshalRegionState` (`L3531-3608`): do **not** call `store.start()` synchronously inside `build()`; start/switch sessions from `initState` / `didUpdateWidget` / model listener (or `WidgetsBinding.instance.addPostFrameCallback`).
     - `_ShellState._leave` / `_setHost` (`L478-495`): add an in-flight guard against stacking `guard.confirm(context)` sheets, and call `widget.onHostScope?.call(host)` only *after* `_leave()` confirms leaving.
     - Add `.catchError(...)` to the fire-and-forget `unawaited(read().then(...))` calls at `L3738-3742` and `L4358-4362`.
  3. **`app/lib/src/ui/marshal/marshal_place.dart` (`_MarshalDraftComposerState`, `L886-911`):**
     - In `didUpdateWidget`, when `old.draftId != widget.draftId || old.model != widget.model`, detach `_syncFromView` from `old.model.viewFor(MarshalModel.viewKeyForDraft(old.draftId))`, attach it to the new `_view`, and call `_syncFromView()`.
  4. **Unhandled UI action errors & `SelectionLayer` pointer cancel:**
     - Wrap async UI button actions in `try/catch` (surfacing error state via existing kit notice/banner patterns) in `access_section.dart:154`, `usage_section.dart:202`, `environment_designer.dart:68-70, 262`, `notifications_section.dart:170-174`, `changes_tab.dart:287, 405, 423, 486`, and `terminal_tab.dart:41, 71, 82, 91, 113, 148`.
     - In `app/lib/src/ui/thread/selection_layer.dart:187-194, 277-282`: wire `onPointerCancel` on `Listener` to cancel the `_auto` scroll timer and end drag state cleanly.
  5. Add tests:
     - `composition_root_test.dart`: `unknown or forgotten host does not throw StateError`.
     - `shell_test.dart` / `coordinator_test.dart`: `_sendBack safely no-ops if pull disappears while sheet is open`, `_MarshalRegionState does not notify during build`, `_rereadReports drops stale host-scope response`.
     - `changes_test.dart` / `settings_access_test.dart` / `settings_usage_test.dart`: verify action failures surface cleanly without uncaught zone exceptions.
     - `selection_test.dart`: `pointer cancel stops auto-scroll timer`.
- **Verify:** `cd app && flutter test test/ui/ test/boundary_test.dart test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart` — all pass.
- **Commit:** `bh-15: task 3 — fix main.dart host lookup crashes, shell/marshal lifecycle bugs, and UI error handling`

---

## Final verification

```bash
cd app && flutter test
cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio
```

Expected: full Flutter test suite (including `boundary_test.dart`, `design_rules_test.dart`, `tooltips_test.dart`, `states_test.dart`, `overflow_test.dart`, `contrast_test.dart`, `fonts_test.dart`) passes and web build succeeds without CDN URLs.
