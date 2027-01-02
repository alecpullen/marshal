# TUI Floor 3: the item detail and its actions

**Goal**: in the Floor layout, the right panel shows the selected item the way the Studio's item modal does: its stop card or finish ask, its Now, its stage, its pull request and checks, and its recent history. The person can act on it from the keyboard: approve, answer, retry, merge and complete, reopen, stop.

**Base**: `aa0bb312c`. Runs after [plan 2](2026-12-15-02-floor-list-plan.md) and the Studio's Floor attention 4 (the item modal). **Design**: [The Factory Floor in the TUI](../design.md), D2 and D5.

**Scope and assumptions**:

- **Code:** `internal/app/tui/fleet/` and tests.
- **What to copy:** the Studio's item modal (`app/lib/src/ui/floor/floor_item_view.dart`, from Floor attention 4) and the asks in `app/lib/src/model/work_item_model.dart`. Copy their sections, wording and actions, not their layout.
- **How it acts:** every action is an item command through plan 1's seam. The bridge applies every rule, including merge order for a stacked item, and its refusal is shown in its own words. The TUI checks nothing the bridge checks.

## Task 1: the detail panel

**Files**: a new detail view file and the right panel's switch in `view.go`.

- [ ] On selection, read the full item through the seam once, and again when its summary changes.
- [ ] Sections, in the Studio modal's order: the ask (the stop card or finish ask with its actions numbered), Now, the stage strip, the pull request (number, state, checks), and the last ten history events with their times. A stacked item says which need merges first, as the Studio's finish ask does.
- [ ] `z` zooms the panel to full width, as the fleet's other panels do.

## Task 2: the actions

**Files**: the fleet's key handling and the existing answer and finish flows (`answer.go`, `finish.go`) where they can be reused.

- [ ] Each of the ask's actions is on its number key. In the agents layout `1`, `2` and `3` choose the right panel's tab. The Floor layout's right panel has no tabs, so there the number keys mean the ask's actions, and the footer and help overlay say so for each layout. An action that changes something asks for a confirmation in the status line first, as the fleet's merge and discard do.
- [ ] A question's answer is typed in the fleet's existing answer input, with the worker's recommended choice preselected when the ask has one.
- [ ] Approving a draft sends no expected checks or acknowledgement of its own. A draft the bridge refuses for missing checks shows that refusal and points to the Studio to set them.
- [ ] After a command, the panel and the list refresh from plan 1's immediate poll. A refusal stays in the status line until the next key.

## Task 3: tests

- [ ] Golden-text tests for a question, a stop card with a retry, a ready item's finish ask, a stacked ready item, and a draft.
- [ ] Action tests against the fake fleet: the right command, kind and expected version are sent, a confirmation is required, and a refusal is shown.

## Verify

- Run `go test ./internal/app/tui/...` and `go vet`.
- Against strix, answer a real question and retry a real stop from `marshal fleet --host strix`, and record both in the pull request.
- Commit each task separately.
