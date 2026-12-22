# Factory store hot set and fast clone — spec

## Context

`FactoryStore.List()` (`web/bridge/factory_store.go`) returns a deep copy of
every item, made by `factoryCopy`. That copy is a JSON marshal and unmarshal
of each item, and it runs while `s.mu` is held.

On 2026-12-21 the store held 282 items, 246 of them closed: about 89 MB of
JSON. One `List()` took about 0.73s, measured by round-tripping the served list
through `contract.FactoryItem`.

There are 41 call sites:
- about a dozen run in every scheduler pass (`tick`, `queueContextFor`, the
  revision passes, the completion batches and others);
- one runs in every single-item HTTP read (`factorySubmissionSizes(a.store.List())`
  in `factory_http.go`);
- one runs in every status read (`factory_status.go`).

Every writer waits on `s.mu` behind these copies. A goroutine dump taken at
15:55Z on 2026-12-21, during a pass that had been running for 7 minutes,
confirmed this:
- the pass goroutine was parked on `s.mu` in `advanceRevisionPauses →
  FactoryStore.Get`;
- the one running goroutine was an HTTP health read
  (`factoryAPI.Health → FactoryController.providerPoolStatus → FactoryStore.List
  → factoryCopy → json.Unmarshal`);
- more HTTP reads (`HostSettings`, `Get`) were queued on the same mutex.

Studio and health polling keep the lock busy, and the scheduler starves. This fits what we saw: passes
holding for minutes, a health read taking 39s, and the bridge burning about 1.2
cores while idle.

## Design

- **D1 — a fast clone.** `factoryCopy` keeps its signature. Its body becomes a
  reflection-based deep copy, `factoryDeepCopy`:
  - structs: shallow-assign the whole struct, then deep-copy each exported
    field that holds a reference;
  - pointers, slices, maps and interfaces: newly allocated, recursively;
  - `json.RawMessage` and other `[]byte`: copied;
  - `time.Time`: copied by value.

  It must give the same JSON as the old round trip for every journal item. An
  equivalence test over fixtures and generated items enforces that, so nil
  versus empty slices and `omitempty` fields behave as before.
- **D2 — the hot set.** An item is *archived* when its state is `closed` or
  `discarded` and `UpdatedAt` is more than `factoryArchiveAfter` (24h) before
  the store's clock. This is computed when read; nothing is journalled and no
  file format changes.
  - `List()` returns only non-archived items. `ListAll()` returns every item,
    which is the old behaviour.
  - `Get(id)` answers any item.
- **D3 — callers that must see the archive.**
  - The HTTP list: `factoryList` uses `ListAll()` only when `?closed=1`, or
    when `includeDiscarded` is set. Its default answer drops archived items.
  - Submission sizes: the store keeps a `submissionSizes map[string]int`, kept
    up to date on replay and on every append. `SubmissionSizes()` returns a
    copy, so the size of a submission's set still counts its closed and
    discarded members, and no item is copied for it.
  - Need lookups: `factoryQueueContext.item(id)` falls back to
    `c.store.Get(id)` when the id isn't in the hot snapshot. A need on an item
    that merged weeks ago still resolves.
  - `ChangedSince` (cursor reads) and recovery at start-up keep reading every
    item.

  Every other caller moves to the hot `List()`. The plan lists them one by one.
- **D4 — the Studio and MCP.** The Studio's Done or history views that show
  closed items ask with `?closed=1`. `factory_list` gains an optional
  `includeClosed` flag.

## Decisions and trade-offs

- Shared immutable items were rejected: Go can't stop a caller mutating a
  returned item, and there are 41 call sites.
- A generated clone was rejected: the types change often, and reflection plus
  an equivalence test can't drift.
- A computed archive was chosen over an archive state or file: no journal
  change, and nothing to migrate.

## Assumptions

- No pass step needs to act on an item closed more than 24h ago. Retirement of
  checkouts (`factory_retire.go`) happens at closure; the plan checks it and
  keeps it on `ListAll()` if it sweeps old items.
- The clone is at least 10× faster than the JSON round trip. Task 1's benchmark
  checks this.

## Non-goals

- Changing what one item stores. That is `factory-round-records-trim`.
- The journal's record format. That is `factory-journal-deltas`.
- The list endpoint's response shape (summaries). That is
  `factory-list-summaries`.

## Acceptance

- `factoryDeepCopy` matches the JSON round trip on every fixture, and
  `BenchmarkFactoryCopy` shows at least 10× less time.
- With 246 archived and 36 live items, `List()` returns 36, `Get()` answers an
  archived one, and a need on an archived item resolves.
- An item read no longer lists the journal: a test counts the store's list
  calls.
