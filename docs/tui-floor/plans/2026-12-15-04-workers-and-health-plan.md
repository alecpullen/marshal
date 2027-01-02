# TUI Floor 4: workers, lanes and health

**Goal**: under the Floor's list, a workers section that is collapsed to one summary line by default, as the Studio's reworked rack is. Opened, it lists running workers first, then lanes, with parked sessions folded into a count. A health detail opens from the status line.

**Base**: `aa0bb312c`. Runs after [plan 2](2026-12-15-02-floor-list-plan.md) and the Studio's worker rack rework (the "Floor rack collapse" pull request). **Design**: [The Factory Floor in the TUI](../design.md), D1 and D5.

**Scope and assumptions**:

- **Code:** `internal/app/tui/fleet/` and tests.
- **What to copy:** the Studio's reworked rack (`app/lib/src/ui/kit/worker_rack.dart` and `app/lib/src/model/rack_model.dart` on `main` when this item starts). Copy its summary facts, its order, and how it treats parked sessions.
- **The data:** workers are the fleet's own agents, which the fleet screen already has. Lanes and health come from plan 1's factory state.

## Task 1: the section

**Files**: a new view file, `view.go` for the left column's heights, and `keys.go`.

- [ ] Collapsed, the section is one line with the Studio's summary facts, for example "Workers · 8 of 8 lanes busy · 5 running · 31 parked". `w` opens and closes it, and the choice is kept while the program runs.
- [ ] Opened, it takes at most a third of the column's height and scrolls. Running workers come first, each with its item's short ID and how long it has run. Then the lanes, then "31 parked" folded, which opens with `p` and is ordered as the Studio orders it.
- [ ] `⏎` on a worker opens its session, as the Agents panel's `⏎` does today.

## Task 2: health

- [ ] `h` opens the factory's health in the right panel: the scheduler state, the last pass and how long ago it was, failing items, the forge pause, and the lanes setting. Use the Studio's words.
- [ ] The status line's health line turns to the warning colour when the Studio would show a warning.

## Task 3: tests

- [ ] Golden-text tests for collapsed, opened, opened with parked sessions, and the health panel, at the wide and narrow widths.
- [ ] Key tests for `w`, `p`, `h` and `⏎` on a worker.

## Verify

- Run `go test ./internal/app/tui/...` and `go vet`.
- Capture the section against strix in the pull request.
- Commit each task separately.
