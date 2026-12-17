# Fast statuses 1: the bridge

**Goal**: one item's status has its own route. The full statuses read starts no git process per item and builds the queue's context once. The queue and statuses routes are profiled on a busy host, and what the profile finds is fixed.

**Base**: current `origin/main`. **Design**: [Fast factory statuses](../design.md), D1, D3 and D4.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_status.go` (`Statuses`, `factoryWorkerFacts`);
  - `web/bridge/factory_controller.go` (`Queue`, `factoryQueueWaiting`, `factoryWaitingOn`, the tick's locking);
  - the factory HTTP routes, and the request-record test if a client route is added later;
  - tests and a benchmark.
- **Unchanged:** the route answers exactly the `FactoryItemStatus` the full route answers for the item. `web/` stays standard library only.

## Task 1: measure

- [ ] Write benchmarks for `Statuses` and `Queue` over a journal of 250 items, shaped like a busy factory:
  - most items have an implementer checkout with a real git repository on disk;
  - a quarter are stacked on needs;
  - eight hold lanes;
  - several have parked workers.

  Record the numbers in the pull request.
- [ ] Profile both on the benchmark (CPU and blocking profiles). Also run each route on a daemon while its controller runs a scheduler pass over the same journal, and measure how long the route waits for locks. Write down where the time goes before changing anything.

## Task 2: one item's status

- [ ] Write the failing tests first:
  - `GET /api/factory/items/{id}/status` answers the same status as the full route's entry for that item, for a queued, a running, a stopped, a ready and a discarded item;
  - an unknown id answers 404.
- [ ] Pull the per-item body of `Statuses` into one function both routes call, and register the route beside the item's other reads.

## Task 3: no process per item

- [ ] Write the failing tests first:
  - the checkout's HEAD is read correctly for a branch ref, a packed ref, a detached HEAD and a worktree's `.git` file;
  - the unpushed count is recomputed only when the checkout's HEAD or the pull request's head changes (count the git calls through the fake runner);
  - the full read over 250 items starts no git process when nothing changed since the last read.
- [ ] Read HEAD from git's files, following `.git` files and packed refs. Fall back to `git rev-parse` only when the files cannot be read.
- [ ] Cache the unpushed count per checkout, keyed on the two heads.

## Task 4: the queue's context once per read

- [ ] Write the failing test first: one full statuses read builds the queue's derived context once. Count it through a seam, and keep the result identical to the per-item answer.
- [ ] Build what `factoryQueueWaiting` needs once per read and pass it through. `Queue()` uses the same.

## Task 5: what the profile found

- [ ] Fix only what Task 1 measured. If the routes wait on the scheduler's pass, the scheduler publishes a snapshot of what the routes read at the end of each pass, and the routes read the snapshot and the journal without taking the pass's locks.
- [ ] Re-run the benchmarks. The targets on the 250-item benchmark are:
  - one item's status under 100 ms;
  - the full read under 2 s;
  - the queue under 1 s.

  Say in the pull request which were met, and if one was not, why.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/`, `TestWebIsStdlibOnly`, and the benchmarks with their before and after numbers.
- Commit each task separately.
