# Rounds that count 6: the Studio shows what rounds were for

**Goal**: the Studio shows what an item's rounds were spent on.
- **The Floor's rows and the item panel:** read "Repair 2 of 5 · 3 merges · 1 question" instead of a bare round count.
- **The item's round list:** names each round's causes.
- **A stop for rounds:** says which limit ran out, the repair allowance or the merge cap, and its grant adds to that one.

**Base**: current `origin/main`, after [plan 2](2026-12-15-02-round-causes-plan.md) and [plan 3](2026-12-15-03-conflict-merges-plan.md). **Design**: [Rounds that count](../design.md), D7.

**Scope and assumptions**:

- **Code:**
  - `app/lib/src/model/` (the Floor's item models and the item view);
  - `app/lib/src/ui/floor/` and the item panel;
  - the stop card for `exhausted` and the merge-cap decision;
  - fixtures in `app/test/support/screens.dart`;
  - tests.
- **Design system:** read `docs/studio-flutter/design-system.md` first. Use the kit and tokens only. A new piece goes through its §10 with the gallery and goldens.
- **Data:** the counts come from the rounds' causes in the item and its summary. If the summary has no causes, the bridge adds them to the summary in this plan.

## Task 1: the counts

- [ ] Write the failing tests first:
  - a row's round line reads repairs of the allowance, then merges, questions and resumes, each shown only when non-zero;
  - an item whose rounds have no causes, from an older daemon, reads as today.
- [ ] Compute the line in the model, not in the widget.

## Task 2: the round list

- [ ] Write the failing tests first: each round in the item's rounds names its causes in words (repair, CI failure, review, merge with main, answered question, resumed). Each wording has a fixture.
- [ ] Render it with the kit's existing row pieces.

## Task 3: which limit ran out

- [ ] Write the failing tests first:
  - the `exhausted` card says the repair allowance ran out, and its grant adds repair rounds;
  - the merge-cap card says how many merges main has cost, and its grant adds merges;
  - each card has loading, error and refused states, as the other stop cards do.
- [ ] Register the fixtures in `app/test/support/screens.dart`.

## Verify

- Run `flutter analyze` and `flutter test --exclude-tags=chrome` in `app/`.
- If the bridge's summary changed, run `go test ./web/bridge/...` and the Dart contract currency test.
- Include `scripts/ui-shots.sh` renders of a row and the item panel in the pull request.
- Commit each task separately.
