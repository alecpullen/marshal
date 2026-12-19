# Multi-host factory 7: hosts in the Studio

Factory: `key: multi-host-factory-7`, `needs: [multi-host-factory-5, multi-host-factory-6]`, `notAlongside: []`.

The Floor shows:
- where each item runs;
- each host's lanes, capacity and reachability;
- a lost host's items, with what was lost.

A worker's session opens on its host. A host's owner grants and revokes
factory work from that host's Settings. The home's operator sets lanes per
host and moves an item.

- **Design:** [design.md](../design.md), H9.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `multi-host-factory-7: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.
Plans 5 and 6 have merged. Read `docs/studio-flutter/design-system.md` first:
it is normative under `app/lib/src/ui/`.

## Findings

1. **The Floor.** `app/lib/src/model/floor_model.dart` draws one host's
   queue: `queueHost`, lanes numbered "as the host counts them", and
   messages naming `$host`.
2. **Federation in the Studio.**
   - The Studio already merges sessions across hosts (federation plans 2 and
     4).
   - It opens a remote session through `/api/hosts/<name>/…`
     (`app/lib/src/client/relayed_transport.dart`).
   - It shows owner hosts on decision cards.
3. **Grants.** Federation's grant issuing has an owner-facing surface. Find
   it in the Studio's Settings or hosts screens, and extend it for the new
   authority.
4. **Wire.** Plans 5 and 6 added placement, capacity, per-host lanes,
   reachability, `move` and `host_lost` to the contract.

## Decisions

1. **The rack by host.**
   - The Floor's lanes are grouped by host, each group headed by the host's
     name, reachability, and capacity: free slots, disk above floor and
     memory.
   - A single-host factory looks as it does today, with no group heading.
2. **Items say where.**
   - An item's row and its modal show its host.
   - A waiting item says which host it waits for, or why no host is
     eligible.
   - A lost host's items show the loss, and what was unpublished.
3. **Sessions.** Opening a worker's session goes to its host through the
   relay. An unreachable host's session shows the last transcript the home
   can read, and says it is stale.
4. **Grants.** In a host's own Settings, its owner sees, per origin and
   project, whether factory work is granted, and can grant or revoke it, with
   a confirmation that says revocation stops running work.
5. **Operator controls.**
   - Host settings on the home edit lanes per host.
   - An item's modal offers "Move to…" when the item can move, listing
     eligible hosts.
6. **States.** Each new or changed screen handles loading, empty, stale,
   error and unavailable, and is registered with fixtures in
   `app/test/support/screens.dart`, including two hosts with one unreachable.

## Non-goals

- Enrolling hosts. `fleet.toml` and the existing hosts screen do that.

## Contracts

None new: this plan renders plans 4–6's wire.

## Tasks

1. **The rack by host.** Implement Decision 1, with model and widget tests.
2. **Items say where.** Implement Decision 2.
3. **Sessions.** Implement Decision 3.
4. **Grants.** Implement Decision 4, with a widget test of revoke's
   confirmation.
5. **Operator controls.** Implement Decision 5.
6. **States, goldens and shots.** Implement Decision 6. Update goldens on
   Linux if the kit changed, and render the Floor with two hosts with
   `scripts/ui-shots.sh` for the PR description.
7. **Documentation.** Mark H9 done in `docs/multi-host-factory/design.md`,
   and describe the by-hand acceptance in the PR description.

## Verification

`cd app && flutter analyze && flutter test`, and the screenshots.
