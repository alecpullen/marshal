# MA-4: the Marshal page — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md) §4.5 (D16–D24)
**Mockup:** <https://claude.ai/artifact/SaDtXsxuKSMCmaRoHidsy5> (private to the
maintainer). The spec's words are the authority; the mockup shows intent.
**Factory key** `marshal-always-on-4-page`
**Needs** `marshal-always-on-3-watching`.
**Not alongside** Studio redesign R2 (72d64be1), R4 (b518cd72) and R5 (5b633d50): they
share the shell, Now and the phone chrome.
**Authored against** `main` at `411fdcf9f`. Re-find each anchor on your base.
**Executed as** one commit per task, `marshal-always-on-4: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

The Marshal page reads as a briefing from a supervisor, beside what it is watching, on a
desktop and on a phone.

## Non-goals

Topics (stage 2), editing limits (stage 3), and changes to Now, Work or the thread
screens.

## Global constraints

- Read `docs/studio-flutter/design-system.md` first. Use the kit and `tokens.dart` only.
- `ui/` never imports `client/`. Every read goes through a model.
- Reuse `AskCard`, `WorkRow`, `ActivityRow`, `Label`, `Sheet`, `Menu`, `StateMessage` and
  `Transcript`. If a piece is missing, extend the design system first (its §10).
- Every new screen case is registered in `app/test/support/screens.dart` with fixtures.

## Assumptions (verified at the base)

- `MarshalPlace` (`ui/marshal/marshal_place.dart`) draws the header, transcript, panel and
  composer. `MarshalPlaceHost` and `_MarshalRegion` (`ui/places/marshal_place.dart`) own the
  session's `StackStore` and `ComposerModel`.
- `SupervisorPanel` (`supervisor_panel.dart`) holds the three tabs and the drill-in stack;
  `SupervisorOverview` draws the factory totals, lanes and hosts.
- `AskCard` takes `kind`, `title`, `body`, `waiting`, `actions` and `placement`.
- `FleetStore` dispatches stream deltas by kind (`fleet_store.dart`, around line 699).

## Contracts

```dart
// app/lib/src/model/marshal_watch_model.dart (new)
enum MarshalPageState {
  loading, firstUse, watching, working, paused, notRunning,
  unreachable, stale, unauthorized,
}
class MarshalWatchModel extends ChangeNotifier {
  MarshalPageState get state;
  String get statusSentence;               // D17's words
  List<MarshalDecisionView> get openDecisions;     // oldest first
  List<MarshalCommitmentView> get commitments;     // Factory first
  List<MarshalActionView> get actions;             // newest first
  String? get quietLine;                   // "Quiet since 14:14 · 5 checks"
  int get othersInNow;                     // asks in Now that are not these
  MarshalUpdateView? updateFor(String messageText); // null for a person's message
  DateTime? get firstUnseen;               // where the "since" rule goes
  Future<void> answer(String decisionId, String optionId);
  Future<void> setPaused(bool paused);
  Future<void> dropCommitment(String id);
  void markSeen(DateTime at);              // kept in the preference store
}
```

Dropping a commitment needs a route: `POST /api/marshal/commitments/{id}/drop`, Studio
only, which settles it as `dropped`. Add it in Task 1 with a bridge test.

## Task 1: the model

**Files:** `web/bridge/marshal_watch_store.go` and its route, `client/bridge_client.dart`,
`model/marshal_watch_model.dart`, `model/fleet_store.dart`, and
`app/test/model/marshal_watch_model_test.dart` (new).

**Steps:**
1. Read `/api/marshal/home` and `/api/marshal/watch`. Read them again on `marshal_watch`
   deltas and on reconnect. Keep the last answer and its age when a read fails.
2. `answer` marks the option as sending until the read shows it settled. A refusal keeps the
   bridge's words on that decision.
3. `updateFor` matches `MarshalUpdatePrefix` **and** an id in `watching.updates`, so a person
   who types the prefix is still shown as themselves.
4. The *Factory* row is derived from the factory store: item, running and stopped counts.

**Tests:** one per state in `MarshalPageState`, plus answer pending, answer refused, a
superseded decision, prefix spoofing, and quiet line wording.

## Task 2: the panel

**Files:** `ui/marshal/watch_panel.dart` (new), `supervisor_panel.dart`,
`supervisor_overview.dart`, `activity_panel.dart`, `work_panel.dart`, and
`app/test/ui/marshal_watch_panel_test.dart` (new).

**Steps:**
1. Build `WatchPanel` with D16's three sections. Rows are title, one sentence and age, with
   no box around each section. A commitment row expands in place. A decision row calls
   `onJumpToDecision`.
2. Below the last section, nothing: no totals, lanes, hosts or tabs.
3. Keep the drill-in stack from `SupervisorPanel` for proposal review, blocker detail and
   worker detail, opened by links.
4. Delete the tab strip, `SupervisorStrip`, the Overview, Work and Activity views, and any
   model code only they used. Move tests that still describe kept behaviour; delete the rest.

**Tests:** section order, empty sections not drawn, the *Now* line, expand and stop watching,
a jump, and a drill-in and back.

## Task 3: the conversation

**Files:** `ui/marshal/marshal_place.dart`, `ui/places/marshal_place.dart`,
`ui/marshal/update_block.dart` (new), `ui/marshal/marshal_entry.dart`,
`ui/thread/transcript.dart`, and tests.

**Steps:**
1. Give `Transcript` one optional builder,
   `Widget? Function(BuildContext, StackNode)? turnHeader`. When it answers a widget for a
   turn's prompt, that widget replaces the prompt bubble. Every other thread passes null and
   does not change.
2. `UpdateBlock` draws the time label, and the *Since you were last here* rule before the
   first unseen update.
3. Draw the quiet line after the last turn when there is one.
4. Draw each decision as an `AskCard` after the turn that raised it, matched by time. Settled
   cards collapse to one line: "Merged #689", or "Superseded: #688 went back to draft".
5. The header is one line with D17's sentence and one overflow menu.
6. Replace `MarshalEntryView` with D21's first-use content. Starters fill the composer; they do
   not send.
7. When an open decision is out of view, show D19's bar above the composer.
8. Composer placeholder: "Ask Marshal, or tell it what to do".
9. Sending exactly "yes" (any case, trimmed) calls `answer` with the recommended option when one
   decision is open and its card is the last thing in the conversation. Otherwise send it as text.

**Tests:** an update is not a person's bubble, the since rule, a settled card, a lapsed card has
no buttons, the bar appears and jumps, starters do not send, "yes" with one, two and an older decision, and other
threads are unchanged.

## Task 4: one way in

**Files:** `ui/shell/shell.dart`, `ui/places/marshal_place.dart`, `model/marshal_model.dart`,
`model/place.dart`, and tests.

**Steps:**
1. `/marshal` opens the primary conversation from `/api/marshal/home`. Remove *New task* and
   *New conversation*.
2. *Ask Marshal* and *Discuss with Marshal* open `/marshal` and attach their reference to its
   composer. An unsent draft there is kept, and the reference is added.
3. `/marshal/<id>` for an older task opens it read-only under *Earlier conversations*, with "This
   conversation never had an agent. Ask Marshal here instead." when it has no transcript.
4. Keep old draft links working: they open the primary conversation.

**Tests:** legacy links, a reference added to an existing draft, and an older task read-only.

## Task 5: phone and states

**Files:** `ui/marshal/marshal_place.dart`, `ui/marshal/watch_panel.dart`,
`app/test/support/screens.dart`, the goldens, and `docs/studio-flutter/design-system.md` if the
kit changed.

**Steps:**
1. Below `Layout.narrow`: the large title, the status sentence, the panel bar, the conversation
   and the composer. The panel opens with `Sheet.showLive`, because its rows change while open.
2. Decision buttons stack, primary first, at `Sizes.touch`. With the keyboard open, the title and
   the bar collapse to one line.
3. Register a screen case for each `MarshalPageState`, plus: an update with a decision, a refused
   answer, a lapsed decision, a quiet stretch, and long titles.
4. Render them with `scripts/ui-shots.sh "marshal"` at 390 and 1440 px, light and dark, and attach
   the images to the pull request.

**Verify:** `cd app && flutter test`

## Final verification

```bash
go test ./web/bridge/... -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
cd app && flutter analyze && flutter test
```

## Review focus

- Nothing on the page repeats a count that Now or Work already shows, except the one Factory row.
- A decision's buttons can never act on facts that have changed.
- A person's own message is never drawn as Marshal's, or the reverse.
