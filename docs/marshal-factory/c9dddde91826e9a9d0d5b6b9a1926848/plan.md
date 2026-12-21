# Implementation Plan: Bots & Review Drafts Live Updates, Full Finding Editor, and CI Fixer Actions

Follow `AGENTS.md` and `docs/studio-flutter/design-system.md`. Keep `web/` standard-library only (`TestWebIsStdlibOnly`) and keep `app/lib/src/ui/` strictly on `../kit/kit.dart` and `../tokens.dart` (no Material/Cupertino, no `client/` imports). Note the exact generated Dart field names in `app/lib/src/client/contract.g.dart`: `ReviewDraft.prurl`, `ReviewDraft.reviewURL`, `ReviewDraft.agentID`, `CIHistory.prurl`, `CIHistory.agentID`, `CIHistory.costUSD`, `CIHistory.pushed`.

---

### Task 1: Emit live automation deltas on manual review draft actions

**Files:**
- `web/bridge/reviewbot.go`
- `web/bridge/reviewbot_test.go`

**Changes:**
1. In `web/bridge/reviewbot.go`:
   - In `EditReviewDraft` (lines 302-322): capture `d, err := f.reviewDrafts().update(...)`; when `err == nil`, call:
     ```go
     f.emitAutomation("review_draft", d.ID, d.AgentID, d.Status,
         fmt.Sprintf("Review updated: PR #%d", d.Number),
         fmt.Sprintf("The review of PR #%d (%s) now has %d finding(s).", d.Number, d.Title, len(d.Findings)))
     ```
   - In `DiscardReviewDraft` (lines 325-337): when `err == nil`, call:
     ```go
     f.emitAutomation("review_draft", d.ID, d.AgentID, d.Status,
         fmt.Sprintf("Review discarded: PR #%d", d.Number),
         fmt.Sprintf("The review of PR #%d (%s) was discarded.", d.Number, d.Title))
     ```
   - In `PostReviewDraft` (lines 390-433): after recording `draftStatusPosted` and calling `f.auditf(...)`, call:
     ```go
     f.emitAutomation("review_draft", d.ID, d.AgentID, d.Status,
         fmt.Sprintf("Review posted: PR #%d", d.Number),
         fmt.Sprintf("The review of PR #%d (%s) was posted.", d.Number, d.Title))
     ```
2. In `web/bridge/reviewbot_test.go`:
   - Add a test (`TestReviewDraftMutationsEmitAutomationDeltas`) using the existing `automationDeltas(e.f)` helper in `web/bridge/reviewbot_test.go` to verify that `EditReviewDraft`, `PostReviewDraft`, and `DiscardReviewDraft` each emit an `"automation"` delta with `type == "review_draft"`, the draft's `id`, and the expected `status` (`draft`, `posted`, `discarded`).

**Verify:**
```bash
go test ./web/bridge -run "TestReview|TestWebIsStdlibOnly" -v
```

---

### Task 2: Notify signals on `BotsModel.editDraft` and replace stale snapshot in `_BotDetail`

**Files:**
- `app/lib/src/model/bots_model.dart`
- `app/lib/src/ui/automations/bots_tab.dart`

**Changes:**
1. In `app/lib/src/model/bots_model.dart`:
   - In `editDraft(...)` (lines 478-490): call `onWrote?.call();` after `_replaceDraft(edited);`.
2. In `app/lib/src/ui/automations/bots_tab.dart`:
   - Add optional `final ValueChanged<String>? onOpenAgent;` to `BotsTab` and `_BotDetail`.
   - In `_BotDetailState`:
     - Replace `ReviewDraft? _open;` with `String? _openDraftID;` and add `String? _openRunID;`.
     - On `build`, look up `_openDraftID` in `widget.bot.drafts` (matching `draft.id == _openDraftID`). If found, render `ReviewDraftView(model: widget.model, draft: liveDraft, onOpenAgent: widget.onOpenAgent, onClose: () => setState(() => _openDraftID = null))`. If not found (e.g. discarded or gone), treat as closed and render the bot detail.
     - Similarly, look up `_openRunID` in `widget.bot.history` (matching `run.id == _openRunID`). If found, render `_CIRunDetail(model: widget.model, run: liveRun, onOpenAgent: widget.onOpenAgent, onClose: () => setState(() => _openRunID = null))`.
   - In `_history(BuildContext context, List<CIHistory> history)` (lines 131-152):
     - Include formatted cost in the row description when `run.costUSD > 0` (e.g. `'\$${run.costUSD.toStringAsFixed(2)}'`).
     - Wire `onTap: () => setState(() => _openRunID = run.id)` on each `RowItem`.
   - Implement `_CIRunDetail` (pure `kit.dart` + `tokens.dart` widgets, matching `ReviewDraftView`'s in-place Back header style):
     - Header with `Btn('Back to the bot', onTap: onClose)` (matching `ReviewDraftView`) and title `${run.check} · ${run.status}`.
     - Structured facts for `Repository` (`run.repoID`), `Branch` (`run.branch ?? run.sha`), `Commit` (`run.sha`), `Status` (`run.status`), `Reason` (if non-empty), `Delivery` (`Pushed to branch` if `run.pushed == true`, else `run.prurl` if non-empty), `Cost` (`\$${run.costUSD.toStringAsFixed(2)}` if `run.costUSD > 0`), and `Ran` (`'${model.ageLabel(run.createdAt)} ago'`).
     - When `run.agentID != null && run.agentID!.isNotEmpty && onOpenAgent != null`, render `Btn('Open agent', onTap: () => onOpenAgent!(run.agentID!))`.

**Verify:**
```bash
cd app && flutter test test/boundary_test.dart
```

---

### Task 3: Expand `ReviewDraftView` finding editor, live sync, settled state, and `main.dart` wiring

**Files:**
- `app/lib/src/ui/automations/review_draft_sheet.dart`
- `app/lib/main.dart`

**Changes:**
1. In `app/lib/src/ui/automations/review_draft_sheet.dart`:
   - Add optional `final ValueChanged<String>? onOpenAgent;` to `ReviewDraftView`.
   - Maintain structured per-finding editable state (a small private `_EditableFinding` holding `id`, `path`, `line`, `stepNode`, `severity`, `TextEditingController title`, `TextEditingController body`) alongside `_summary` (`TextEditingController`), initialized from `widget.draft` and properly disposed in `dispose()` and when findings are removed or reset.
   - Implement `didUpdateWidget(ReviewDraftView oldWidget)`: if `!_editing` and `widget.draft` changed (different summary, status, reviewURL, or findings), rebuild `_summary` and `_editableFindings` from the new `widget.draft` so live updates from `_BotDetail` immediately appear.
   - Add `_enterEdit()` (snapshots current `widget.draft` into `_summary` and `_editableFindings`, clears `_note`/`_error`, sets `_editing = true`) and `_cancelEdit()` (re-syncs from `widget.draft`, sets `_editing = false`, clears `_error`).
   - In edit mode:
     - Render each editable finding with:
       - Location metadata (`path:line` in `monoSmall` if present).
       - `Field(label: 'Title', controller: entry.title)`.
       - `Field.multiline(label: 'Body', controller: entry.body)`.
       - Severity selector (`Blocking`, `Should fix`, `Nit`) as a `Wrap` of `Btn.primary` (selected) / `Btn` (unselected).
       - `Btn('Remove finding', onTap: ...)` that removes the finding from `_editableFindings` and disposes its controllers.
     - If all findings have been removed, show `'All findings removed. Save to keep only the summary.'`.
     - Action bar while `_editing`: `Btn.primary('Save the edit', onTap: _saving ? null : _saveEdit)` and `Btn('Cancel', onTap: _saving ? null : _cancelEdit)`.
   - In `_saveEdit()`:
     - Validate that every remaining finding has a non-empty trimmed title; if not, set `_error = 'Every finding needs a title.'` and return without calling the bridge.
     - Send `findings` with the edited `title`, `body` (null if empty), `severity`, and preserved `id`/`path`/`line`/`stepNode` plus `_summary.text` to `widget.model.editDraft(...)`.
   - In view mode (`!_editing`):
     - Display `draft.prurl` (if non-empty) and `draft.reviewURL` (if non-empty) as clean metadata lines.
     - Check `final settled = draft.status != 'draft';`. Only offer `Post`, `Edit`, and `Discard` when `!settled` (or show them disabled when settled, keeping `Send to the author’s agent` and `Open agent` available when applicable).
     - Show `Btn('Open agent', onTap: () => widget.onOpenAgent!(draft.agentID!))` when `draft.agentID != null && draft.agentID!.isNotEmpty && widget.onOpenAgent != null`.
2. In `app/lib/main.dart`:
   - In `_Sections.automations(...)`, pass `onOpenAgent: (id) => _open?.call(Place(PlaceKind.thread, host: host, id: id))` to `BotsTab`.

**Verify:**
```bash
cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/boundary_test.dart
```

---

### Task 4: Add widget and model tests for live review drafts, full finding editor, and CI fixer actions

**Files:**
- `app/test/ui/bots_test.dart`

**Changes:**
1. Add widget tests in `app/test/ui/bots_test.dart` covering:
   - Opening a held review draft, entering Edit mode, changing the summary, changing a finding's title, body, and severity, removing a second finding, and tapping `Save the edit`:
     - Asserts `PUT /api/automations/review/drafts/{id}` carries the updated summary, updated finding body/title/severity, and omits the removed finding.
     - Asserts `ReviewDraftView` immediately renders the updated summary, updated body/severity, and removed finding without leaving or reopening the draft (verifying `_openDraftID` live lookup + `didUpdateWidget` sync).
     - Asserts `onWrote` was called.
   - Entering Edit mode, making changes, and tapping `Cancel` restores the original view with zero `PUT` requests.
   - Posting a draft updates the in-place `ReviewDraftView` to status `posted` and hides/disables `Post`, `Edit`, and `Discard`.
   - Tapping a CI fixer history row opens the in-place run detail showing cost (`$0.42`), PR URL, and invokes `onOpenAgent` with `run.agentID` when `Open agent` is tapped, and `Back to the bot` returns to the CI fixer detail.

**Verify:**
```bash
go test ./web/bridge/...
cd app && flutter test
```
