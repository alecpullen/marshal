# Merge finishes a reviewed item

**Goal**: pressing Merge on a reviewed item in the Studio merges it and closes it, unless the person chose to keep the run going. A merged item never reappears as implementing with an error.

**Base**: `c4fa8588fdca142db96d179eaec03b2481490ad2`. **Design**: [Factory reliability](../README.md), finding 3.

**Scope and assumptions**: the Studio's merge request, the item page's presentation of a delivery decision, and the bridge's notion of an active run. The bridge's refusal of a batch that leaves an active run undecided (`web/bridge/factory_completion_batch.go`) stays.

## Background

`app/lib/src/model/factory_store.dart` sends `runChoice: continue` with every `merge_and_complete` while `runActiveOfItem` (`app/lib/src/model/merge_target.dart`) is true. That function treats any unparked worker, and any effect that is `prepared` or `dispatched`, as an active run. On December 14, item eee4f40c had just finished its review, park and set_ready steps when the person pressed Merge. The batch recorded `continue`, merged #324, and the closure pass (`factoryBeginClosure` in `web/bridge/factory_controller.go`) then parked the item on a `delivery_decision` asking whether to finish, open a new pull request or hand over. The Studio showed that as the item back in implementing with an error. Answering `finish` closed it.

## Task 1: an active run means a worker is mid-turn

**Files**: `app/lib/src/model/merge_target.dart`, its tests.

- [ ] Write the failing model test first: an item whose workers are all parked and whose only open effect is a prepared park or set_ready is not an active run.
- [ ] Count a run as active only when a worker is unparked and in a turn, or an effect that starts or continues a turn (spawn, resume, implement, review) is dispatched. Name the effect kinds in one place with a comment.

## Task 2: ask, rather than choose, when a run is genuinely active

**Files**: the merge control on the item page under `app/lib/src/ui/factory/` (search for `merge_and_complete` and `mergeRunChoice`), `app/lib/src/model/factory_store.dart`, the screen registry fixtures.

- [ ] When the run is active at the moment of Merge, the confirmation asks whether to stop the run after merging or keep it going, with stopping first. Send `continue` only when the person picked it.
- [ ] Remove the comment that says the app never asks; replace it with what the control now does.
- [ ] Add a fixture for the confirmation with an active run.

## Task 3: a delivery decision reads as a question, not an error

**Files**: the item page's ask rendering (`app/lib/src/ui/factory/item_asks.dart`), the work item model's stage and state wording (`app/lib/src/model/work_item_model.dart`).

- [ ] An item whose decision is `delivery_decision` shows the existing ask card for that decision with the three choices, and its stage reads as waiting on the person after a merge, not as implementing. Read `docs/studio-flutter/design-system.md` before changing anything under `app/lib/src/ui/`, and reuse `AskCard`.
- [ ] Add a screen fixture for a merged item waiting on its delivery choice.

## Verify

Run `flutter analyze` and `flutter test` in `app/`. Commit each task separately.
