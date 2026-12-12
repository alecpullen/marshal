# Multi-host factory 2: the factory host seam

Factory: `key: multi-host-factory-2`, `needs: [fast-restart-2]`, `notAlongside: [fast-restart-3, fast-restart-4]`.

Every worker and checkout operation the factory performs goes through one host
interface, and the only implementation is the local one: today's code behind
the seam. The journal records which host each worker is on, and every
existing item reads as `local`. Behaviour does not change.

- **Design:** [design.md](../design.md), H1 and H2.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `multi-host-factory-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.
Fast-restart plan 2 has merged before this one. Read how it starts turns and
collects outcomes (`TurnID`, `PreTurn`), because the seam must carry that
model.

## Findings

1. **The effects.** `executeEffect` (`web/bridge/factory_effects.go`, cases
   from line 377) calls the fleet and `factoryGit` directly:
   - `SpawnFactoryWorker`, `ParkFactoryWorker`, `Resume`,
     `ResumeFactoryWorkerFresh`, `commitSession` and `runtimeForAgent`;
   - `factoryGit`'s `Seed`, `Publish`, `PublishLease`, `Restack`,
     `ReviewCarried` and `MakeIntegrationBase`.
2. **Checkouts.** `factoryGit.checkout` (`factory_git.go:42`) checks that the
   agent belongs to the item, role and spawn effect, and reads its runtime.
   `state` reads head, tree, branch and dirtiness from the agent's project
   directory.
3. **Observation and turns.** The controller reads worker state through the
   fleet (look for `OwnsAgent`, the restart-lost path in
   `factory_restart_worker.go`, and fast-restart 2's outcome collection).
4. **Integration bases** (`MakeIntegrationBase`) are made in a temporary
   directory from the mirror, with no worker (`FactoryWorker{}`). They belong
   to the home, not a host.
5. **The host id.** `FactoryConfig.HostID` exists and is forced to `local`
   (`factory_store.go:660–664`). `FactoryWorker` has no host field.

## Decisions

1. **The interface.** `factoryHost` names each operation the factory performs
   on a worker or its checkout, with inputs and outputs that are plain data:
   - spawn;
   - observe, including the turn outcome as fast-restart 2 defines it;
   - park, resume, fresh resume and stop;
   - settle lost;
   - seed;
   - commit the session;
   - read the checkout's state;
   - restack;
   - carried review;
   - produce the result: head and tree, and in plan 3 a bundle;
   - release.

   No operation takes a path, a command or arbitrary git arguments.
2. **What stays home.** Publishing to the forge, pull requests, integration
   bases and conflict confirmation stay outside the seam, on the home's
   mirror.
   - `publish` becomes two steps: the host produces the result, and the home
     pushes it.
   - Locally, the home's push is today's push from the checkout, because the
     checkout and the home are the same machine. Plan 3 changes only the
     transport.
3. **The local implementation** wraps today's code unchanged, and is the
   only implementation in this plan. The controller and the effect executor
   hold a map from host id to `factoryHost`, with `local` in it.
4. **Recording the host.** `FactoryWorker` gains `Host`. A journal without it
   reads as `local`. The approval's `HostID` remains `local` and is still
   refused otherwise. Plan 5 lifts that.
5. **Tests are unchanged.** The factory's existing tests pass without edits,
   apart from constructors. A new test drives every effect through a
   recording `factoryHost`, to prove nothing bypasses the seam.

## Non-goals

- A second implementation (plan 4), bundles (plan 3) and placement (plan 5).

## Contracts

- `factoryHost` and its operation types: Go only, unexported.
- `FactoryWorker.Host` on the wire, read-only. Regenerate the Dart contract.

## Tasks

1. **The interface and the local host.** Implement Decisions 1 and 3.
2. **Route the effects.** Move every call in Finding 1 behind the seam,
   effect by effect, one commit each, with the existing tests green after
   each.
3. **The publish split.** Implement Decision 2.
   - Test: `TestPublishProducesThenPushes`.
4. **The host on the worker.** Implement Decision 4.
   - Test: `TestJournalWithoutHostReadsLocal`.
5. **Nothing bypasses the seam.** Implement Decision 5's recording test, and
   a test that greps `factory_effects.go` and `factory_controller.go` for
   direct fleet worker calls. Name the allowed exceptions in the test, each
   with its reason.
6. **Documentation.** Mark H2 done in `docs/multi-host-factory/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/...` with no factory test edited beyond
construction, `go vet ./web/...`, `gofmt -l web`, and the Dart contract
currency test.
