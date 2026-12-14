# Multi-host factory 1: checkouts are reclaimed

Factory: `key: multi-host-factory-1`, `needs: []`, `notAlongside: [fast-restart-1]`.

When an item closes or is discarded, its workers' checkouts are removed after
a grace period, along with the parked agents that held them. Their transcripts
stay. Each host also keeps a disk floor below which no new worker starts, and
reports what factory checkouts use.

- **Design:** [design.md](../design.md), H8.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `multi-host-factory-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move. This
plan is useful on one host, and the later plans build on its floor and its
report.

## Findings

1. **Removing an agent.** `releaseAgent` (`web/bridge/fleet.go:2755`)
   returns early for a factory worker whose item still controls it
   (`factoryControlsAgent`, `factory_ownership.go:91`), keeping the tree.
   Otherwise, it removes a git-sourced tree with `f.git.RemoveTree`.
2. **After an item closes.** `factoryControlsAgent` turns false once the item
   is closed or stopped. Nothing then removes the agent, so its record stays
   in `fleet.json` and its tree in `state/work/<agent>`.
3. **Pruning.** `Fleet.Prune` (`disk.go:234`) removes only work directories
   no agent owns, so it never reaches these. `measureDisk` (`disk.go`) sums
   `repos` and `work`.
4. **Strix on 13 December:**
   - 138 kept agents, 112 of them for closed items;
   - `state/work` at 19 GB;
   - the root filesystem with plenty free, but the planned NearArc host
     would not have it.
5. **Transcripts.** A closed item's worker transcripts are read from the
   project database (`marshal transcript <session>`), not from the checkout.
   Confirm that the Studio's item timeline and the factory's report synthesis
   read nothing from the tree after close.
6. **A discarded item** (factory authoring 1, if merged) also stops
   controlling its workers.

## Decisions

1. **Retirement.** When an item's state becomes closed or discarded, the
   controller journals a `retire` effect for each worker it ever recorded,
   due after `checkoutGrace`. That is a host setting, 24 hours by default; 0
   retires at once.
   - Running the effect stops the agent if it is somehow running, removes the
     agent's record, and removes its tree through the ordinary path.
   - It is idempotent: an agent already gone is a success.
2. **Reopening.** If a retired item is reopened (retry from closed, if any
   such path exists), its workers start fresh from the published head as
   #331 does. Read the code to confirm that path, and test it.
3. **Retiring what is already closed.** At startup, a closed item whose
   workers still exist and that has no `retire` effect gets them, due at
   once if the item closed longer ago than the grace. This is what clears
   strix's 112.
4. **The disk floor.** A host setting, `diskFloor`: the larger of 10% of the
   state directory's filesystem and 5 GiB, unless set.
   - A factory `spawn` is not dispatched while free space is below it; the
     item waits for a lane, as plan #356's gate does, and its status says
     why.
   - An ordinary agent spawn is not affected.
5. **The report.** The host's disk report (the existing usage endpoint)
   gains:
   - what factory checkouts use, split into live and awaiting retirement;
   - the floor;
   - the free space.

   The Studio shows it where it shows disk use today.

## Non-goals

- Other hosts. This is the one-host form, and plan 4 carries it to peers.
- Shared dependency stores (design H8).
- Retiring a running item's parked reviewers between rounds.

## Contracts

- The `retire` effect kind.
- Host settings `checkoutGrace` (seconds) and `diskFloor` (bytes or a
  percentage).
- The usage report's new fields. Regenerate the Dart contract.

## Tasks

1. **Retirement.** Implement Decision 1.
   - Tests: `TestClosedItemRetiresItsWorkersAfterTheGrace`,
     `TestRetireIsIdempotent`, `TestRetiredWorkerTranscriptStillReads`.
2. **Reopening.** Implement Decision 2.
   - Test: `TestReopenedItemStartsFreshAfterRetirement`.
3. **Retiring what is already closed.** Implement Decision 3.
   - Test: `TestStartupRetiresWorkersOfLongClosedItems`.
4. **The floor.** Implement Decision 4.
   - Tests: `TestFactorySpawnWaitsBelowTheDiskFloor`,
     `TestOrdinarySpawnIgnoresTheFactoryFloor`.
5. **The report and the Studio.** Implement Decision 5, with a widget test
   and fixtures.
6. **Documentation.** Describe retirement and the floor in
   `docs/studio-fleet-factory/README.md`, and mark H8 done in
   `docs/multi-host-factory/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...`, `gofmt -l web`, the
Dart contract currency test, and `cd app && flutter test`.
