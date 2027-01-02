# TUI Floor 5: the Timeline view

**Goal**: a Timeline view in the Floor layout that shows each item's last twelve hours as a row of spans in block characters, grouped by programme, as the Studio's Timeline view does.

**Base**: `aa0bb312c`. Runs after [plan 2](2026-12-15-02-floor-list-plan.md) and the Studio's Floor attention 5. **Design**: [The Factory Floor in the TUI](../design.md), D5.

**Scope and assumptions**:

- **Code:** `internal/app/tui/fleet/`, plan 1's seam for the timeline route, and tests.
- **What to copy:** the Studio's Timeline view and the `TimeTrack` component (Floor attention 2 and 5) on `main` when this item starts. Copy the span kinds, colours by kind, the window and the grouping.

## Task 1: read the timeline

**Files**: `internal/acpclient/fleet.go`, `internal/fleetclient/`, and tests.

- [ ] Add the item timeline read that Floor attention 5's bridge route serves, read only while the Timeline view is shown, and refreshed with the summaries.

## Task 2: draw it

**Files**: a new view file and `keys.go`.

- [ ] `t` switches between the list and the timeline within the Floor layout.
- [ ] One row per item: the title cut to fit on the left, then the span track to the right edge. Each span is drawn in its kind's theme colour, with a lighter block for running time and a gap for none, and a time scale header every three hours.
- [ ] The cursor moves by item. The right panel shows the selected item's detail from plan 3, and the span under a second cursor (`←` and `→`) shows its kind and times in the status line.
- [ ] Below the narrow width, the title sits above its track.

## Task 3: tests

- [ ] Golden-text tests for a factory with mixed spans at both widths, an item with no spans, and the span cursor.

## Verify

- Run `go test ./internal/app/tui/...` and `go vet`.
- Capture the view against strix in the pull request.
- Commit each task separately.
