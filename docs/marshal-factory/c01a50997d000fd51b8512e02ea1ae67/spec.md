# Release `notAlongside` during wait-only states

**Factory key** `factory-queue-parallelism-2-not-alongside-wait`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

`notAlongside` currently holds an exclusive lane in
`web/bridge/factory_queue_context.go` (`notAlongsideLaneHeld` /
`notAlongsideBlocked`) across the entire lifetime of an active item — including
states where no worker is running and no code is being edited (`checking`,
`ready`, `needs_input`, `recovering`). When a PR spends 30–60 minutes waiting on
CI checks or human review/merge, every item marked `notAlongside` it sits idle
even though both could safely edit code concurrently.

## Decisions

### D1 — Wait-only states do not hold an exclusive `notAlongside` lane

An item holds its `notAlongside` lane only while it is actively mutating or
executing a worker turn:
- **Holds lane:** `preparing`, `implementing`, `repairing`, `reviewing`, or any
  item with an effect in `prepared` / `dispatched` / `uncertain` status for
  `spawn`, `resume`, `seed`, `implement`, `restack`, `publish`, `review`,
  `describe`.
- **Does NOT hold lane (released):** `queued`, `checking`, `ready`,
  `needs_input`, `stopped`, `closed` (when no mutating effect is in flight).

### D2 — Preserve merge-conflict safety at `publish` and `restack`

Releasing `notAlongside` during `checking` / `ready` means two items may run
their implementation turns concurrently. Before a `publish` or `restack` runs,
the existing ownership and conflict checks still apply — and a `notAlongside`
peer that transitions back from `checking` → `repairing` simply waits for the
current active holder to finish its turn (or enter `checking`/`ready`).

### D3 — Explain released vs. held lanes in queue diagnostics

Update queue status/blocking reasons so an item waiting on `notAlongside` names
the active holder — the queue entry's `waiting` is `not_alongside` and `on`
names the holder's id — and its state is read from the holder's own item
record (a list or get of the items, or a queue read that carries items with
their own state). A `checking` or `ready` item is named as holding the lane
only while one of its mutating effects is in flight (`prepared`, `dispatched`
or `uncertain`).

## Constraints

- `web/` stays standard library only; no wire change required.
- Old journals remain byte-stable.
- Keep `notAlongside` symmetry intact (an edge on A→B blocks both directions
  when either holds an active lane).
- Never release the lane while a mutating effect is in flight (`prepared`,
  `dispatched`, or `uncertain`).
