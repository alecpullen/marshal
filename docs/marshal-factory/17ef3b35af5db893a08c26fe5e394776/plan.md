# Studio round cause labels — implementation plan

**Factory key** `studio-round-cause-labels`
**Needs** None.
**Spec** [feature-spec.md](feature-spec.md).
**Authored against** `origin/main` at `bc79ac9cf`.
**Executed as** one commit per task, `studio-round-cause-labels: task N — <title>`.

**Goal** Work item cards on both the Floor and Work Item screens show clear
round labels (`initial implementation`, `repair after review`, `repair after CI
failure`) instead of labeling Round 1 as `repair` and subsequent repair rounds
as `review`.

## Task 1 — Update `roundCauseWords` and its tests

**Files**
- `app/lib/src/model/work_item_model.dart`
- `app/test/model/round_counts_test.dart`
- `app/test/ui/factory/work_item_rounds_test.dart`

- [ ] Update `roundCauseWords` in `app/lib/src/model/work_item_model.dart:1582`:
  - `'first' => 'initial implementation'`
  - `'ci' => 'repair after CI failure'`
  - `'review' => 'repair after review'`
  and update the doc comment on `WorkItemRound.causes` (`:1565`).
- [ ] Update expectations in `app/test/model/round_counts_test.dart:217-248` to
  match the new labels.
- [ ] Check `app/test/ui/factory/work_item_rounds_test.dart` and
  `app/test/overflow_test.dart` pass with the slightly longer labels on both
  `work_item_screen.dart:656` and `floor_item_view.dart:457`.
- **Verify** `cd app && flutter test test/model/round_counts_test.dart test/ui/factory/work_item_rounds_test.dart test/overflow_test.dart`
