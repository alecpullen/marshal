# Hooks in Studio

Goal: review project commands at folder trust, manage hooks and recover a blocked thread.
Spec: docs/hooks/feature-spec.md §§2, 6–10
Key: studio
Needs: bridge
Checked against: 59eee7ddc

## Assumptions and non-goals

Only Dart client, model, composition, UI and tests under app (commands relative to app). No generated contract edits, backend, policy, local execution or new storage. Use bridge's generated types. At base Project Health reports trust but Dart lacks the owner's review: use existing GET/POST `/api/projects/trust` (web/bridge/trustowner.go), not a permission ask or another approval. The endpoint accepts permanent and don't-trust only; session-only stays terminal-local as in management. Never turn it into permanent consent.

## Contracts

- BridgeClient: `Future<HooksReply> hooks(String agentId, HooksRequest request)`, `Future<Map<String,dynamic>> projectTrust(String root)`, `Future<Map<String,dynamic>> decideProjectTrust(HookTrustDecision answer)`. Return review JSON (including stale review on 409), otherwise propagate transport/decode errors.
- `class HooksModel extends ChangeNotifier`: `HooksModel(BridgeClient client, String agentId)`, `Future<void> send(HooksRequest request)`, `void dispose()`. Expose `HooksReply? listing, detail, result`, `bool busy, stale, unavailable`, `String? error`. Re-export generated hook types through model like stack_store.dart exports WireNode.
- ProjectModel optional named `Future<Map<String,dynamic>> Function()? readTrust`, `Future<Map<String,dynamic>> Function(HookTrustDecision)? writeTrust`; `Future<void> loadTrust()`, `Future<void> decideTrust(bool permanent, List<HookSelection> selections)`, `Map<String,dynamic>? trustReview`, `List<HookInfo> trustHooks`, `bool trustBusy`, `String? trustError`. Both models absorb errors into state.
- Optional named `HooksModel Function(String host, String agentId)? hooksFor` beside shareFor in services and thread place; `HooksModel? hooks` on ThreadScreen and Transcript. Add `HooksPane({super.key, required HooksModel model})` StatefulWidget, `State<HooksPane> createState()` returning `_HooksPaneState extends State<HooksPane>`, and `HookTurn({super.key, required WireNode turn, required HooksModel? hooks})` StatelessWidget. Both views use `Widget build(BuildContext context)`.

```text
Folder trust · files   2 commands: lint/completion · guard/before tool
□ Enable this project's executable hooks   ▸ Choose and inspect
[Trust permanently] [Don't trust]    Session only: use terminal

Thread                                      [Hooks · 1 review]
Search…   New   Activity   Visibility | project:lint · Changed
Needs review (1)                     | Old → new definition / script
Built-in / Global / Project          | Approve  Decline  Preview  Test…

Answer …   ▸ Checks passed · 2 checks
Blocked · project:lint timed out · changes kept   ▸ Draft
[Retry check] [View hook] [Manage hooks]
```

## Task 1: Transport

Goal: bind both calls to the chosen host.

Files: lib/src/client/bridge_client.dart, test/hooks_client_test.dart (new).

Steps: Follow encoded agent path beside `/merge`: POST `/api/agents/{id}/hooks` with generated JSON codecs via bound transport. GET owner review with encoded project query, POST generated decision once; distinguish stale review from foreign-daemon conflict. No replay.

Tests: Use test/support/fake_bridge.dart FakeBridge. `hooks round trip` asserts escaped slash, verb, body and decoded result; `restricted hooks` propagates refusal once; `owner stale` returns replacement review without resubmitting.

Verify: `flutter test test/hooks_client_test.dart`.

## Task 2: Model the two lifetimes

Goal: keep agent actions independent of folder review.

Files: lib/src/model/hooks_model.dart (new), project_model.dart, lib/main.dart, test/hooks_model_test.dart (new).

Steps: Keep one in-flight action per instance; ignore duplicates and late completion after disposal. Use source and ID, current revision on writes, generated fields for sample JSON on preview/test and turn ID on retry (wire keys eventJson and turnId). Treat nonempty errorCode as failure even on HTTP 200; display reason/diagnostics, distinguish unavailable/denied from empty and busy, retain stale data but inhibit writes until refresh on changed or transport loss. Reload list and inspected item after save/toggle/review, never replay writes. Preserve execution result on test error. No sample/draft logging. Beside ProjectModel.loadHealth bind readTrust/writeTrust through main's readHealth client. Decode hooks, send reviewed project, daemon, fingerprint, trust_permanent or dont_trust and hookSelections together once. Strip selections on decline. Replace stale review, require fresh choices; refresh health on success.

Tests: Script FakeBridge. `independent hosts` same ID never shares approvals; `late reply` disposal suppresses notification; `stale list` changed prevents toggle; `retry once` double submit issues one call; `folder subset` sends one approval and one explicit decline with both fingerprints, no selections on folder refusal.

Verify: `flutter test test/hooks_model_test.dart`.

## Task 3: Integrate review and management

Goal: complete consent and administration without a second trust prompt.

Files: lib/src/ui/{project/health_tab,scope/services,shell/shell,places/thread_place,thread/thread_screen,thread/hooks_pane}.dart (pane new), lib/main.dart, test/support/screens.dart, test/hooks_ui_test.dart (new).

Steps: Read repository docs/studio-flutter/design-system.md and .marshal/skills/marshal-building-screens.md first. Use kit, tokens and model imports only. In HealthTab._health beside Folder trust offer owner review with files and decision controls. Only with executable entries add unchecked master, names/events/count and inline select all/none, individual choices, command, script, scope, access and transitive dependency warning. Reset on refreshed review. Send source/ID/fingerprint for each displayed entry with approve for selected and decline for unselected on permanent trust; no implicit approval. Explain unavailable owner routes, never fall back to another host.

Mirror shareFor from main through services and shell to `_share` creation/disposal with thread.host and thread.id, not sessionId. Replace on target change. Beside ThreadHeader show Hooks and one nonblocking review count per pending set. Load `list` on attach and pending changes. Open HooksPane inline; pass model to Transcript. No parent actions on child/parked views.

Search names/IDs, review first then built-in/global/project. `inspect` shows configured/effective, all six HookInfo states, reason, preference source, approval, last result, trigger/silence, limits, capabilities, settings, side effects, filters, source, cwd, command/script, timeout, policy, access and compatibility. `review` individual/bulk approve or decline including revisions, previous definition and script diff or digest fallback. `toggle` independent settings/personal overrides. Global `save` for master, visibility and maxContinuations. New/edit: scope, ID, event, tools, paths/exclusions, command, timeout, failure policy, access (summary default), `validate`, review, explicit `save` separate from consent. Sample `preview` explains filters/trust/state without execution. Require explicit real side-effects confirmation before `test`; show duration, exit, parsing, decision, feedback, finding vs execution error. Never submit to composer.

Use StateMessage for loading, empty, stale, unavailable and error. Register ScreenCase fixtures for these and populated. Narrow: replace list with detail, wrap actions, scroll, restore focus on Back/Esc. Label semantics, keyboard focus and tooltips.

Tests: `trust subset` verifies unchecked defaults and 409 reset; `no commands` hides controls; `review changed` checks diff and bulk decline; `edit invalid` prevents save; `sample cancel` never executes; `keyboard narrow` returns focus after search/detail.

Verify: `flutter test test/hooks_ui_test.dart`.

## Task 4: Transcript and recovery

Goal: preserve evidence and blocked answers on reconnect.

Files: lib/src/ui/thread/{transcript,hook_turn,hooks_pane}.dart (hook_turn new), test/hooks_ui_test.dart.

Steps: In `_TranscriptState` place HookTurn once per root adjacent to its report, including roots without final answers and both reading orders. Leave thread_screen.dart finalAnswerOf restricted to actual finals. From hookEvidence show failed/unverified/Checks passed/not applicable, expandable ordered safe check details, unknown vs zero, incomplete/superseded attempts, stale failures, subsequent changes and interventions. For hookActivity minimal retains warnings, enforcement and interventions with management links; normal adds compact expandable automation successes, detailed adds execution details; hide silent native passes ordinarily. Pane `activity` shows §8 retained fields and totals including budgets, timeouts and later verification, never raw streams, arguments or drafts. blockedCompletion shows failed hooks/cause, preserved changes, collapsed draft, inspect/list links and explicit `retry` only if canRetry. Disable pending; follow authoritative stack updates including changed/unknown freshness and reapproval, never infer success or auto-retry.

Tests: `stale failed check` retains failure after unrelated success; `visibility` compares modes; `blocked reconnect` restores draft without publishing or retrying; `retry denied` keeps card and reason.

Verify: `flutter test test/hooks_ui_test.dart`.

## Final verification

Run `dart format lib test`, `flutter analyze`, `flutter test` including boundary, design rules, states, tooltips, overflow, contrast and Linux gallery goldens; `flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Compare rendered fixture screenshots at phone and desktop widths for trust, review, editor, evidence and blocked recovery against mock-ups. Fix clipping, unreadable state, focus loss or hidden actions and rerun affected tests.
