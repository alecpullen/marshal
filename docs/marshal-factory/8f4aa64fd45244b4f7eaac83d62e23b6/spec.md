# Spec: Closed/merged work items showing step `plan` and lingering in Waiting for me

## Observed bug (`144632c8` — PR #617)
After PR #617 merged (`state: "closed"`, `waitingOn: "none"`, `completion.status: "complete"`, `completion.batch.steps[0]: {number: 617, state: "confirmed", result: "merged"}`), Studio displayed step `plan` and kept the item in Waiting for me; `factory_status` still offered `merge_pr` and `merge_and_complete`.

## Root causes
1. `web/bridge/factory_controller.go:3672` assigns `i.Stage = e.Kind` (effect kinds like `set_ready`, `park`, `restack`, `resume`, `spawn`, `create_pr`). Studio's `_endStage` (`app/lib/src/model/work_item_model.dart:85-91`) only matches `'implement' | 'checks' | 'review' | 'ready'` and defaults everything else to `Stage.plan`. The same mismatch exists in `_interruptedStage` (lines 72-81).
2. `web/bridge/factory_actions.go:195-213` still offers `merge_pr` and `merge_and_complete` on a `closed` item with a confirmed merged batch, and Studio's `statusOfItem` / `matches(ItemFilter.needsYou)` (`work_item_model.dart:206-271`) do not short-circuit `closed`/`discarded` before checking stale `decision` or `waitsOnPerson`.

## Constraints
- No wire contract changes (`contract.g.dart` unchanged).
- No journal format changes (old journals remain byte-stable).
- `web/` remains standard library only.
