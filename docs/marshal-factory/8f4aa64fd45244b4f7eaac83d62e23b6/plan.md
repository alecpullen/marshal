# Plan: Closed/merged work items showing step `plan` and lingering in Waiting for me

## Task 1 — Map effect kinds and completion state in `work_item_model.dart`
File: `app/lib/src/model/work_item_model.dart`
1. In `_endStage(FactoryItem item)`:
   - If `completionReceiptOf(item)?.merged == true` or `item.completion?.status == 'complete'`, return `Stage.ready`.
   - Map known effect kinds alongside stage names:
     - `'ready' || 'set_ready'` -> `Stage.ready`
     - `'review' || 'spawn' || 'park'` -> `Stage.review` (if `item.rounds.isNotEmpty`, else `Stage.implement`)
     - `'checks'` -> `Stage.checks`
     - `'implement' || 'resume' || 'restack' || 'create_pr'` -> `Stage.implement`
     - Keep `_ => Stage.plan` only when there is no completion, PR, or round evidence.
2. Apply the same effect-kind mapping helper in `_interruptedStage(FactoryItem item)`.
3. Short-circuit terminal states in `statusOfItem` and `matches(ItemFilter.needsYou)`:
   - When `item.state == 'closed' || item.state == 'discarded'`, `statusOfItem` returns `ThreadStatus.idle` (never `ThreadStatus.needsYou`), and `matches(ItemFilter.needsYou)` returns `false`.
4. Add unit tests in `app/test/model/work_item_model_test.dart` covering:
   - `closed` item with `stage: 'set_ready'` and merged completion batch -> `Stage.ready` and `ThreadStatus.idle`.
   - `closed` item with stale `waiting: 'person'` or stale `decision` -> `ThreadStatus.idle` and excluded from `ItemFilter.needsYou`.
   - `closed` item with `stage: 'park'` / `'restack'` / `'resume'` -> never falls back to `Stage.plan` when rounds/PR exist.

## Task 2 — Stop offering merge actions on closed/merged items in `web/bridge`
Files: `web/bridge/factory_actions.go`
1. In the `merge_pr` / `merge_and_complete` action probe (`web/bridge/factory_actions.go`), refuse/omit both actions when `item.State == "closed"` or `item.Completion` already shows a confirmed merge for every linked PR.
2. Keep existing journal bytes untouched (do not rewrite historical `outcome.pr`); derive merged state from `completion` / `item.PRs`.
3. Add a Go unit test asserting a `closed` item with a confirmed merged batch only offers `reopen`, not `merge_pr` or `merge_and_complete`.

## Verification
- `cd app && flutter test test/model/work_item_model_test.dart`
- `go test ./web/bridge -run 'Test.*Actions|Test.*Completion'`
- Confirm `144632c8` renders in Merged/History at stage `Ready` (not `Plan` and not `Waiting for me`), with only `reopen` in its actions.
