# Idle-slot backfill lane

**Factory key** `factory-queue-parallelism-5-idle-backfill`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

When the highest-priority chain is blocked on `needs_input`, CI checks, or a
`notAlongside` lease, worker capacity sits completely idle unless another
approved item happens to rank right behind it with no unmet dependencies.

## Decisions

### D1 — Auto-pull approved, zero-dependency items into idle slots

During each scheduler pass, after scheduling normal priority-ordered runnable
items:
- If active workers < configured concurrency cap (and admission is open, not
  paused, and the item's provider is not held), scan remaining `queued` items
  for **backfill-eligible** candidates:
  - already **approved** (`state == "queued"`) — **never auto-approve drafts**
  - zero unmet `needs` (all dependencies `closed`, or start-satisfied if Plan 3
    is enabled)
  - no active `notAlongside` / path-lease holder
- Start eligible candidates in existing priority order (then FIFO `approvedAt`)
  until either capacity is filled or no eligible items remain.

### D2 — Never starve higher-priority items

- A backfill item uses the existing worker slot pool; when a higher-priority
  item later becomes runnable and the pool is full, normal priority scheduling
  queues it next without pre-empting running turns.
- Optional host setting `reserveSlotsForPriority int` (default `0`) keeps N
  slots free for high-priority items when desired.

### D3 — Observability

- Journal `backfill_started` on the item's history (or tag the existing
  `spawn` event) so operators can see why a lower-priority item started while a
  higher-priority chain was blocked.
- In the Floor health bar / queue summary, show `Idle slots: N` when capacity
  is available and no queued items are eligible.

## Constraints

- **Never** auto-approve drafts or promote backlog items.
- Respect `factoryPaused`, provider holds (`providerHolds`), and drain mode.
- `web/` stays standard library only; old journals remain byte-stable.
