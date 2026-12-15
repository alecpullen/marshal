# Fast factory statuses: the Floor regroups in seconds

Status: draft, 2026-12-15.

## Why

On strix (about 230 items, 8 lanes), when an item stopped for the person its dot went yellow at once, but the row took over a minute to move into *Waiting on you*. The same happened in reverse after Retry.

The dot comes from the item, read whole after its `factory_item` stream frame. The section comes from the item's status (`waitingOn`), and the Studio has no way to read one item's status. After every item read it reads `GET /api/factory/statuses` for every item (`FactoryStore._applyItemDetail`). Measured on strix on 15 December:

| Route | Time |
|---|---|
| `GET /api/factory/items?view=summary` | 0.7 s |
| `GET /api/factory/statuses` | 26.7 s |
| `GET /api/factory/queue` | 9.9 s |

Because reads coalesce, a change made while one statuses read is in flight waits for that read, then for the next, so it takes a minute or more.

What `Statuses` (`web/bridge/factory_status.go`) does per item, one item after another:
- **Two git processes** in the implementer's retained checkout (`factoryWorkerFacts`: `rev-parse HEAD` and `rev-list --count`).
- **A fleet lookup per worker.**
- **`factoryWaitingOn`**, which for most items asks `factoryQueueWaiting`. That reads the queue's own derived state, and `GET /api/factory/queue` alone takes ten seconds.

Where those ten seconds go is not yet known. It may be the scheduler's long pass holding locks the read needs, or work repeated per item.

## Decisions

**D1. One item's status has its own route.** `GET /api/factory/items/{id}/status` answers the same `FactoryItemStatus` the full route gives for that item, computed by the same function. The two can never disagree.

**D2. The Studio reads one item's status when the item changes.** On a `factory_item` frame for an item it holds, the store reads that item and that item's status, not every status. The full statuses read stays on the poll (every 5 s while anything is live, every minute otherwise) to catch what no frame announced: a fleet ask, a provider pause, a lane freeing. A bridge without the new route answers 404, and the store falls back to the full read, as today.

**D3. The full read does no per-item process work.**
- **HEAD from git's own files:** the checkout's HEAD is read from its git directory, following a symbolic ref and the packed refs, with no process started.
- **Unpushed count cached:** the count is kept per checkout and recomputed only when that HEAD or the pull request's head changes.
- **Queue context once per read:** the context `factoryWaitingOn` needs (queue order, lane wants, provider holds) is built once per read and shared, not rebuilt per item.

**D4. Measure before changing the lock structure.** Profile the queue and statuses routes on a busy host: where the time goes, and whether they wait on locks the scheduler holds through its pass.
- **Route reads:** if a route waits on the scheduler, it reads from a snapshot the scheduler publishes at the end of each pass, plus the journal, not from inside the pass's locks.
- **Unresolved causes:** the plan says what it found and fixes only what it measured.

**Targets.** On strix's journal, or a fixture of the same size:
- one item's status in under 100 ms;
- the full statuses read in under 2 s;
- the queue in under 1 s.

## Plans

1. [Fast statuses in the bridge](plans/2026-12-15-01-bridge-fast-statuses-plan.md)
2. [The Floor reads one item's status](plans/2026-12-15-02-studio-item-status-plan.md), after plan 1
