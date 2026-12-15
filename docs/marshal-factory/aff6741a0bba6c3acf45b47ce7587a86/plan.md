# Agent control: subagents, Hold, budgets and deleting a conversation

A plan to give a thread the controls the agent or the bridge already has: open
a subagent's own transcript, steer or cancel it while it runs, hold an agent and
resume it, let an agent that its budget paused continue, and delete a
conversation. The **Findings** section
is the spec.

- **Authored against**: `main` at `b7b238db`.
- **Needs**: `docs/external-agents/` plan 2 merged, because it changes the
  thread header and the composer this plan draws beside. Re-read the files each
  task names against `main` before starting, and treat a line number as a hint.
- **Executed as**: one commit per task, `agent-control: task N — <title>`.
- **Verification runs on Linux.**

## How the findings were gathered

On 2026-12-03, by reading `main` and `docs/studio-flutter/route-parity.md`.

## Findings

**Subagents**

1. **A subagent's transcript cannot be opened.** *(read)* A row that started a
   subagent carries `subagentId` (`contract/stack.go`, `WireRow.SubagentID`).
   The client reads a child's stack (`stack(sessionId, subagentId:)`), and
   `StackStore` filters patches by it. No screen passes a non-zero id:
   `ThreadScreen` says it draws "no child status, no breadcrumb value and no
   back or steer control".
2. **A running subagent cannot be steered or cancelled.** *(read)* `POST
   /api/sessions/{id}/subagents/{subagentId}/steer` takes `{requestId,
   message}` and answers `SubagentSteerResult`. `…/cancel` answers
   `SubagentCancelResult`. The client has neither call, and the steer body is an
   anonymous struct in `http.go`, not a contract type.
3. **"Cancelled" is an acknowledgement, not an end.** *(read)* The handler says
   the child's terminal state arrives as its own completion
   (`WireCompletion.SubagentID`). A screen that showed "stopped" on the answer
   would claim more than the bridge knows.

**Budgets**

4. **An agent paused at its budget cannot be let through.** *(read)* The budget
   report lists each agent's spend with `paused` and `overridden`
   (`contract/budgets.go`). `POST /api/agents/{id}/budget/override` clears the
   pause. The Studio reads the report (`FleetStore.budgets`), sums the day for
   the Overview, and shows no agent as paused. Its next prompt is then refused
   with no explanation in the thread.

**Conversations**

5. **A conversation cannot be deleted.** *(read)* `DELETE /api/sessions/{id}`
   calls the agent's `session/delete`, which cancels a running turn, closes the
   runtime and removes the session from the project's database
   (`internal/acp/session.go`, `Delete`). It is permanent. The parity table
   lists it as "ending a session is not built".
6. **Hold exists in the agent, but only a terminal uses it.** *(read)*
   `session/hold` pauses a session's agent before its next tool or model call,
   and resumes it when sent `on: false` (`internal/acp/hold.go`). The bridge
   sends it only while a person types in the agent's terminal
   (`terminal.go`, `syncHold`), and reports each change as a fleet delta of kind
   `hold`, with `held` and `by: "terminal"`. The bridge has no route for it.
   `ThreadHeader.onHold` is null everywhere (f9-parity decision 2).
7. **A second holder would be released by the first.** *(read)* `syncHold`
   drives the agent toward the terminal's own wanted state. A person's hold made
   while they type would be released when the typing stops.

## Decisions

1. **A subagent opens as a thread of its own**, inside its parent's place. A
   breadcrumb names the parent, and `Back` returns to **the conversation that
   started the subagent** — the parent thread's place, with the child's id
   dropped. The child view is read only except for steering.
   *(Amended 2026-12-15, by the person, from "`Back` returns to the row that
   started the subagent." The transcript is a lazily built list of
   variable-height rows with no row-reveal machinery, so a reveal would need an
   estimated scroll that fights follow-live; in the common case the starting row
   is the turn just left, at the live end where the parent opens anyway. The
   copy and the tooltip say "the conversation that started this subagent", and
   `app/test/ui/shell/subagent_back_test.dart` pins the destination. Recorded
   here rather than left as a divergence between the plan and the code.)*
2. **A child is live while its starting row is running and no completion names
   it.** Steer and Cancel are offered only then. After Cancel, the child shows
   `Stopping` until its completion arrives.
3. **Steering a child uses the thread's composer**, labelled `Steer
   <subagent>`. A steer that is `accepted` says `Queued for the subagent`, not
   `Done`.
4. **A paused agent is a Needs you item and a banner on its thread.** Both
   offer `Continue past the budget`, behind a confirmation that states the
   spend and the cap. The override is per agent and lasts until the bridge
   restarts. The confirmation says so.
5. **Deleting is for an idle conversation, and it is named for what it does.**
   The header menu's `Delete conversation` is disabled while a turn runs, with
   a tooltip saying so. Its confirmation says the history is removed and
   cannot be recovered. An agent with a worktree keeps its existing `Discard`
   and `Exit`. Deleting does not touch its branch, and the confirmation says
   so.
6. **The bridge holds an agent while any holder wants it.** It keeps a
   person's hold beside each terminal's, and sends `session/hold` only when the
   combined answer changes. `POST /api/agents/{id}/hold` sets the person's hold.
   The fleet delta's `by` names who holds it: `person`, `terminal` or both.
   A person's hold lasts until they resume it or the agent's child restarts.
   Nothing else releases it: a watch, an automation or a prompt waits, held,
   like any other call.

## Non-goals

- External agents' own nested subagents (`docs/external-agents/`, non-goals).
- Steering a running parent turn, which the composer already does. Plan 7 of
  `docs/external-agents/` extends it to external agents.
- Raising an agent's cap for the future. The cap is Settings › Models and
  routing.

## Contracts

```go
// web/bridge/contract/viewers.go

// HoldRequest is POST /api/agents/{id}/hold's body: the person's hold.
type HoldRequest struct {
	On bool `json:"on"`
}

// SubagentSteerRequest is POST /api/sessions/{id}/subagents/{subagentId}/steer's
// body. The route names the session and the child.
type SubagentSteerRequest struct {
	RequestID string `json:"requestId"`
	Message   string `json:"message"`
}
```

```dart
// app/lib/src/client/bridge_client.dart
//   Future<SubagentSteerResult> steerSubagent(String sessionId, int subagentId,
//       SubagentSteerRequest request);
//   Future<SubagentCancelResult> cancelSubagent(String sessionId, int subagentId);
//   Future<void> overrideBudget(String agentId);
//   Future<void> deleteSession(String sessionId);
//   Future<void> hold(String agentId, {required bool on});

// app/lib/src/model/child_thread_model.dart (new)

/// Where a subagent stands, as its parent's transcript shows it.
enum ChildState { running, stopping, finished, failed }

class ChildThreadModel extends ChangeNotifier {
  ChildThreadModel({
    required this.sessionId,
    required this.subagentId,
    required this.parent,          // the parent's StackStore
    required this.store,           // StackStore(subagentId: subagentId)
    required Future<SubagentSteerResult> Function(String message, String requestId) steer,
    required Future<SubagentCancelResult> Function() cancel,
  });

  final String sessionId;
  final int subagentId;
  String get label;                // the starting row's display
  ChildState get state;
  bool get canSteer;               // state == running
  String? get notice;              // 'Queued for the subagent', a failure, …
  Future<void> sendSteer(String message);
  Future<void> requestCancel();
}

// app/lib/src/model/inbox_model.dart — AskKind gains `budgetPaused`.
```

## Task 1: The calls are in the client

**Goal.** The four routes have client calls, and the steer body is a contract
type.

**Files.** `web/bridge/contract/viewers.go`, `web/bridge/http.go`,
`web/bridge/contract/factory_tags_test.go` (or the tag test that covers
`viewers.go`), `app/lib/src/client/contract.g.dart` (regenerated),
`app/lib/src/client/bridge_client.dart`, `app/test/client/bridge_client_test.dart`

**Steps.**
1. Add `SubagentSteerRequest` (Contracts). `steerSubagent` decodes into it.
2. Regenerate the Dart module, and add the four calls (Contracts).
3. Tests: one per call, asserting the path, the method and the body.
4. If the real-bridge plan has landed, list the four in its table and cover
   them in its fleet area.

**Verify.** `go test ./web/bridge/... -run 'TestSubagent|TestDartContract' -count=1 && cd app && flutter test test/client`

## Task 2: A subagent opens as its own thread

**Goal.** A row that started a subagent opens that subagent's transcript, with
its state, a breadcrumb and a way back.

**Files.** `app/lib/src/model/child_thread_model.dart` (new),
`app/lib/src/ui/thread/thread_screen.dart`, `app/lib/src/ui/thread/transcript.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/lib/src/model/place.dart`,
`app/test/model/child_thread_model_test.dart` (new),
`app/test/ui/thread/child_thread_test.dart` (new), `app/test/support/screens.dart`

**Steps.**
1. A place for a child: `Place.thread` gains an optional `subagent` number, kept
   in the address as `?subagent=<n>`, so a reload returns to it.
2. `ChildThreadModel.state` is read from the parent's store. `running` while
   the starting row has `running` and no completion names the id. Then
   `finished`, or `failed` when the completion is `failed`. `stopping` is set
   by `requestCancel` until a completion arrives.
3. A transcript row with a `subagentId` gains an `Open` affordance. It is a
   `RowItem` action with the tooltip `Open this subagent's conversation`.
4. The child view draws the parent's `ThreadHeader` with the breadcrumb
   `<parent title> › <child label>`, a `Back` control, the state as words, and
   the child's transcript from its own `StackStore`. The parent's asks are not
   shown there.
5. Register screen cases: running, stopping, finished, failed.
6. Tests: the four states from fixture stacks, `'a row that started a subagent
   opens it'`, `'back returns to the conversation that started the subagent'`
   (decision 1 as amended), and `'the address names the subagent'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/child_thread_model_test.dart test/ui/thread test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`

## Task 3: A running subagent can be steered or cancelled

**Goal.** A live child's view steers it through the composer and cancels it
through the header, and each says what the bridge answered.

**Files.** `app/lib/src/model/child_thread_model.dart`,
`app/lib/src/ui/thread/thread_composer.dart`, `app/lib/src/ui/thread/thread_header.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/test/model/child_thread_model_test.dart`,
`app/test/ui/thread/child_thread_test.dart`

**Steps.**
1. `sendSteer` makes a request id once per message, sends it, and sets
   `notice` from the status: `accepted` → `Queued for the subagent`; any other
   → the status in words. A 502 with code `connection_lost` → `The bridge lost
   the answer. Sending again repeats the same request.`, and the next send
   reuses that request id.
2. The composer in a child view is labelled `Steer <label>`, and is disabled
   with a tooltip when `canSteer` is false.
3. The header menu's `Cancel subagent` calls `requestCancel`. When `cancelled`
   is false, `notice` is `The subagent had already finished.`
4. Tests: `'a steer is queued, not done'`, `'a lost answer is resent with the
   same id'`, `'cancel shows stopping until the completion'`, and `'a finished
   subagent offers neither'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/child_thread_model_test.dart test/ui/thread test/tooltips_test.dart`

## Task 4: A paused agent can continue

**Goal.** An agent paused at its budget is a Needs you item and a banner on its
thread, and either can let it continue.

**Files.** `app/lib/src/model/inbox_model.dart`, `app/lib/src/model/fleet_store.dart`,
`app/lib/src/ui/kit/ask_card.dart`, `app/lib/src/ui/thread/thread_screen.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/test/model/inbox_model_test.dart`,
`app/test/ui/thread/budget_pause_test.dart` (new), `app/test/support/screens.dart`,
`docs/studio-flutter/design-system.md` (§ asks, for the new kind)

**Steps.**
1. Extend the design system first, as its §10 requires: `AskKind.budgetPaused`,
   with the label `Budget` and a non-blocking glyph, in the document, the kit,
   the gallery and its golden.
2. `FleetStore` exposes the paused agents per host: those in the budget report
   with `paused` and not `overridden`.
3. The inbox builds one ask per paused agent: title `<agent> stopped at its
   budget`, body `Spent $<spent> of $<cap> per agent.`, action `Continue past
   the budget`.
4. The thread of a paused agent shows the same words as a banner above the
   composer, with the same action.
5. The action opens a `ConfirmAction` whose loss reads `This agent may spend
   past its cap until the daemon restarts.`, then calls `overrideBudget` and
   re-reads the budget report.
6. Tests: `'a paused agent needs you'`, `'an overridden agent does not'`,
   `'continuing confirms, then overrides'`, and `'the thread says why its
   prompt would be refused'`. Update the gallery golden on macOS, as
   `AGENTS.md` says.

**Verify.** `cd app && flutter analyze && flutter test test/model/inbox_model_test.dart test/ui/thread test/ui/inbox test/states_test.dart test/kit`

## Task 5: A conversation can be deleted

**Goal.** An idle conversation can be deleted from its header after a
confirmation.

**Files.** `app/lib/src/ui/thread/thread_header.dart`, `app/lib/src/ui/thread/thread_screen.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/lib/src/model/fleet_store.dart`,
`app/test/ui/thread/thread_header_test.dart`, `app/test/ui/thread/delete_conversation_test.dart`
(new), `docs/studio-flutter/route-parity.md`

**Steps.**
1. The menu gains `Delete conversation`, disabled with the tooltip `Stop the
   turn first` while it runs.
2. Its `ConfirmAction` reads: loss `The conversation's history is removed from
   this project and cannot be recovered.`; and, for an agent with a worktree,
   `Its branch and worktree are left as they are. Use Discard to remove them.`
3. On success, the shell removes the thread from the fleet store, navigates to
   the project, and shows `Conversation deleted`. A failure is shown in the
   header as the bridge's words.
4. `route-parity.md`: the `DELETE /api/sessions/X` and the two subagent rows,
   and the budget override row, name their callers.
5. Tests: `'delete is disabled while running'`, `'delete confirms, then leaves
   for the project'`, and `'a worktree agent is told its branch stays'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/thread test/tooltips_test.dart test/states_test.dart`

## Task 6: An agent can be held and resumed

**Goal.** A person holds an agent from its thread and resumes it, and a
terminal's hold neither releases nor is released by theirs.

**Files.** `web/bridge/terminal.go`, `web/bridge/fleet.go`, `web/bridge/http.go`,
`web/bridge/contract/viewers.go`, `web/bridge/hold_test.go` (new),
`app/lib/src/client/contract.g.dart` (regenerated), `app/lib/src/client/bridge_client.dart`,
`app/lib/src/model/fleet_store.dart`, `app/lib/src/ui/thread/thread_header.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/test/ui/thread/hold_test.dart` (new)

**Steps.**
1. The fleet keeps, per agent, the person's hold and the set of terminals that
   want one. `syncHold` and the new route both compute the combined want and
   call `session/hold` only when it differs from what was last sent. The fleet
   delta's `by` is `person`, `terminal` or `person,terminal`.
2. `POST /api/agents/{id}/hold` takes `HoldRequest` (Contracts) and answers
   `{"held": bool, "by": string}`. An agent without the method answers 501 with
   `This agent cannot be held.`
3. Go tests: `TestPersonHoldSurvivesTerminalRelease`,
   `TestTerminalHoldSurvivesPersonResume`, `TestHoldSendsOnlyChanges` and
   `TestHoldUnsupported`, with `holdCall` recording the calls.
4. The client gains `hold`. `FleetStore` keeps the latest hold delta per agent.
5. The header menu offers `Hold` (`Pause before its next step. Its work is
   kept.`) or `Resume`, from the store's state. The thread shows `Held by you`,
   `Held while you type in its terminal`, or both, under the header.
6. App tests: `'hold then resume'`, `'a terminal hold is named'`, and `'an agent
   that cannot be held says so'`.

**Verify.** `go test ./web/bridge -run 'TestPersonHold|TestTerminalHold|TestHold|TestTerminal' -count=1 && cd app && flutter analyze && flutter test test/ui/thread test/tooltips_test.dart`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. Revert each of these alone and watch a named test fail: task 2's
   completion check; task 3's request-id reuse; task 4's `overridden`
   filter; task 5's running guard; task 6's combined want.
5. On a throwaway daemon with a model the user names: start a turn that runs a
   subagent, open it, steer it once, and cancel it. Record the answers and the
   completion in the PR.

## Integration notes

- `docs/external-agents/` plan 2 adds the agent's name to the thread header.
  This plan adds the breadcrumb under it. Keep both.
- `docs/external-agents/` plan 7 adds steering for external agents' turns, not
  subagents. No overlap.
