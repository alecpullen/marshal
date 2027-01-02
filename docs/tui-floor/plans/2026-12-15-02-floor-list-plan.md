# TUI Floor 2: the Floor list

**Goal**: `F` in `marshal fleet` switches to a Floor layout whose left column is the factory's attention list. It has the Studio's groups and order and its three groupings, and the health line sits in the status line. The grouping rules are ported to Go and held to the Studio's Dart rules by shared cases.

**Base**: `aa0bb312c`. Runs after [plan 1](2026-12-15-01-factory-seam-plan.md), and after the Studio's Floor attention 4 and 5 and its Ready to merge group, so it copies their settled groups and rows. **Design**: [The Factory Floor in the TUI](../design.md), D1, D3 and D5.

**Scope and assumptions**:

- **Code:** `internal/app/tui/fleet/` (model, keys, view and a new file for the Floor), a shared cases directory, the Studio model test that reads it, and tests.
- **The rules to port:** read `app/lib/src/model/floor_list_model.dart` as it stands on `main` when this item starts. That means `floorListGroups`, `_waitGroupOf`, `_ordered`, `compareQueueRank`, the programme and stage groupings, and every `Waiting on`, `Now` and `For` wording. Copy them; do not redesign them.
- **TUI conventions:** `internal/app/tui/` renders only (`AGENTS.md`), so the port is presentation over contract types and holds no policy.

## Task 1: shared cases, then the Go port

**Files**: `testdata/floor-groups/` (new, at the repository root, or wherever both the Go and Dart tests can read it — say which in the pull request), a Dart test in `app/test/model/`, and a new Go file and test in `internal/app/tui/fleet/`.

- [ ] Write the cases from the Dart model's existing tests: one JSON file per case, each with the item summaries, statuses and the clock, and the expected groups, keys, titles, row order and the For words. Cover every grouping and every waiting party, Ready to merge, a stacked item after its need, merged today, and an item with no status.
- [ ] Add a Dart test that runs every case through `floorListGroups` and passes on `main` before any Go is written. If a case shows the Dart rules disagree with what the case says, the case is wrong. Fix the case, not the Dart.
- [ ] Port the rules to Go and run the same cases through them.

## Task 2: the Floor layout

**Files**: `internal/app/tui/fleet/model.go`, `keys.go`, `view.go`, and a new view file for the Floor.

- [ ] `F` switches layouts and is shown in the footer and the help overlay. The choice is kept while the program runs.
- [ ] The left column is the list:
  - group headers with counts, which the cursor never stops on, the way the Agents panel draws its groups;
  - one row per item at the fleet's wide width, and two rows below it. A row shows the title, a five-cell stage strip in block characters, Now, For (in the warning colour when the wait is the person's), and the key hint for the row's action.
- [ ] `g` cycles the grouping: Waiting on, Programme, Stage.
- [ ] The status line carries the health line, worded as the Studio's (factory legibility's `attentionLine`). A host with no factory says so in the list, not as an error.
- [ ] The right panel shows the selected item's title and Now until plan 3 fills it.
- [ ] Dimming while disconnected, focus cycling and zoom behave as in the agents layout.

## Task 3: tests at the screen level

**Files**: the fleet's view tests and `testdata/`.

- [ ] Golden-text tests, as the fleet's existing view tests do, at the wide width, the narrow width and the minimum width, for each grouping. Include an empty factory and a host with no factory.
- [ ] Key tests for `F`, `g`, moving the cursor across group headers, and zoom.

## Verify

- Run `go test ./internal/app/tui/...` and `go vet`, and `flutter test test/model/` in `app/`.
- Run `marshal fleet --host strix` against the real factory and include a text capture of the Floor in the pull request.
- Commit each task separately.
