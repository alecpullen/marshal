# Bots & Review Drafts: Live Updates, Full Finding Editor, and CI Fixer Actions

## Problem

The Review Bot and CI Fixer views in Studio (`web/bridge/reviewbot.go`, `app/lib/src/model/bots_model.dart`, `app/lib/src/ui/automations/bots_tab.dart`, `app/lib/src/ui/automations/review_draft_sheet.dart`) have four concrete UX and live-state gaps:

1. **Stale held-review snapshot in `_BotDetail` (`bots_tab.dart:66-76`).** `_BotDetailState` caches `ReviewDraft? _open` as a value snapshot instead of tracking the draft's ID and reading the latest `ReviewDraft` from `widget.bot.drafts`. After editing or posting a draft inside `ReviewDraftView`, the view keeps rendering the pre-edit/pre-post snapshot (old titles, old summary, old status `'draft'`) until the user closes and reopens it.
2. **Incomplete finding editor (`review_draft_sheet.dart:39-140, 226-262`).** Edit mode only exposes `summary` and each finding's `title`. Users cannot edit a finding's `body`, change its `severity` (`blocking` / `should-fix` / `nit`), remove a false-positive finding before posting, or cancel an in-progress edit without closing the whole sheet. In addition, `Post`, `Edit`, and `Discard` remain enabled even after `draft.status` becomes `'posted'`.
3. **Unactionable CI fixer history (`bots_tab.dart:131-152`).** CI fixer history rows only show `check`, `branch`/`sha`, `status`, `reason`, and age. They omit `costUSD`, provide no tap detail, and give no way to inspect `prurl` or open the fixer agent (`agentID`).
4. **Missing live automation deltas on manual draft actions (`web/bridge/reviewbot.go:302-433`).** Creating a draft calls `f.emitAutomation("review_draft", ...)`, but `EditReviewDraft`, `DiscardReviewDraft`, and `PostReviewDraft` never emit an automation delta, leaving other open Studio tabs and listeners stale until the next poll. Similarly, `BotsModel.editDraft` (`bots_model.dart:478-490`) omits `onWrote?.call()`.

## Goals & Decisions

1. **Backend live deltas (`web/bridge/reviewbot.go`):**
   - Call `f.emitAutomation("review_draft", d.ID, d.AgentID, d.Status, title, text)` after successful updates in `EditReviewDraft`, `DiscardReviewDraft`, and `PostReviewDraft` (with concise human-readable `title` and `text`, matching line 242's format).
2. **BotsModel consistency (`app/lib/src/model/bots_model.dart`):**
   - Call `onWrote?.call()` in `editDraft(...)` after `_replaceDraft(edited)` so Inbox / Overview signals reflect the edited draft immediately.
3. **Live draft lookup & full finding editor (`bots_tab.dart`, `review_draft_sheet.dart`):**
   - In `_BotDetailState`, store `String? _openDraftID` instead of `ReviewDraft? _open`, looking up the matching `ReviewDraft` in `widget.bot.drafts` on every build (if the draft was removed, e.g. discarded, return cleanly to the bot detail).
   - In `ReviewDraftView`:
     - Keep local editing state cleanly separated from `widget.draft`, and sync controllers in `didUpdateWidget` whenever `widget.draft` changes while `_editing == false`.
     - In edit mode (`_editing == true`):
       - Render editable `Title` (`Field`), `Body` (`Field.multiline`), `Severity` selector (`Blocking` / `Should fix` / `Nit` buttons using `Btn.primary` for the selected severity and `Btn` for the others), and a `Remove finding` `Btn` for every finding (keeping at least an empty-findings state message if all findings are removed).
       - Render `Save the edit` (`Btn.primary`) and `Cancel` (`Btn`) buttons; `Cancel` discards local edit changes and exits edit mode without sending a `PUT`.
       - Validate that every remaining finding has a non-empty trimmed title before submitting (matching `EditReviewDraft`'s server check).
     - When `draft.status != 'draft'` (e.g. `'posted'` or `'discarded'`), hide or disable `Post`, `Edit`, and `Discard` so settled drafts cannot be double-posted or edited.
     - When `draft.prurl` or `draft.reviewURL` is non-empty, display it as a read-only fact (`monoSmall`).
     - When `draft.agentID` is non-empty and `onOpenAgent != null`, show a `Btn('Open agent', onTap: () => onOpenAgent!(draft.agentID!))`.
4. **Actionable CI fixer history (`bots_tab.dart`, `app/lib/main.dart`):**
   - Strictly kit-only (`kit.dart` + `tokens.dart`) and single-sheet-per-screen (`design-system.md §5`): tapping a CI fixer history row opens an inline `_CIRunDetail` view inside `_BotDetail` (mirroring how tapping a held review opens `ReviewDraftView` in place, tracked via `String? _openRunID`).
   - In `_history` list rows, include cost when `run.costUSD > 0` (formatted as `\$${run.costUSD.toStringAsFixed(2)}`) alongside branch/status/reason.
   - In `_CIRunDetail`, display a `Back to the bot` button returning to the bot detail plus clear facts for `Check`, `Repository`, `Branch` / `Commit`, `Status`, `Reason` (if non-empty), `Delivery` (`Pushed straight to branch` if `run.pushed == true`, else `Pull request` with `run.prurl` if non-empty), `Cost` (formatted USD when `> 0`), `Ran` (`ageLabel`), and a `Btn('Open agent', ...)` when `run.agentID` is non-empty and `onOpenAgent != null`.
   - Add optional `ValueChanged<String>? onOpenAgent` to `BotsTab`, `_BotDetail`, and `ReviewDraftView`, wired in `app/lib/main.dart` to `_open?.call(Place(PlaceKind.thread, host: host, id: id))`.

## Non-Goals

- Changing `web/bridge/contract/automations.go` or regenerating `contract.g.dart` (all required fields — `Finding.body`, `Finding.severity`, `ReviewDraft.prurl`, `ReviewDraft.reviewURL`, `ReviewDraft.agentID`, `CIHistory.costUSD`, `CIHistory.prurl`, `CIHistory.agentID`, `CIHistory.pushed` — already exist in `contract.g.dart`). Note that generated Dart fields use `prurl` (lowercase `url`), `reviewURL`, `agentID`, and `costUSD`.
- Adding a second modal sheet on top of the section detail sheet (`design-system.md §5` keeps one sheet per screen).

## Verification

- `go test ./web/bridge/...` passes, including new tests asserting `EditReviewDraft`, `DiscardReviewDraft`, and `PostReviewDraft` emit `"automation"` deltas with `type: "review_draft"` and the updated status.
- `cd app && flutter test` passes, including new tests in `test/ui/bots_test.dart` and all Studio enforcement tests (`design_rules_test.dart`, `tooltips_test.dart`, `states_test.dart`, `overflow_test.dart`, `boundary_test.dart`).
