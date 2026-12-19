# A multi-host factory

Draft design, 13 December 2026.

One daemon, the factory's **home**, holds a factory:
- its journal, queue and decisions;
- the forge and its credentials;
- every merge.

Its workers run on other daemons, its **worker hosts**, that the home reaches
through the tunnels it already keeps.

A small VPS can be the home and serve the Studio, while machines with room run
the agents. The home's own machine stays a worker host too, so a single-machine
factory is the same thing with one host.

## Order

| Plan | Milestone | Needs |
| --- | --- | --- |
| [1. Checkouts are reclaimed](plans/2026-12-13-multi-host-factory-1-checkout-cleanup-plan.md) | A closed or discarded item's checkouts are removed after a grace period. Each host keeps a disk floor and reports what checkouts use. | — |
| [2. The factory host seam](plans/2026-12-13-multi-host-factory-2-host-seam-plan.md) | Every worker and checkout operation the factory performs goes through one host interface, and the journal records each worker's host. Nothing moves yet. | fast-restart 2 |
| [3. Repositories travel as bundles](plans/2026-12-13-multi-host-factory-3-bundles-plan.md) | A worker host's mirror is fed by git bundles from the home, and a worker's commits come back as bundles. No forge credential leaves the home. | 2 |
| [4. Factory workers on a peer](plans/2026-12-13-multi-host-factory-4-peer-workers-plan.md) | A home runs a factory worker on another daemon through the peer interface, under a grant that daemon's owner issued. | 2, 3 |
| [5. Placement and lanes per host](plans/2026-12-13-multi-host-factory-5-placement-plan.md) | The home places each item on an eligible host with a free lane, from each host's own capacity report. | 1, 4 |
| [6. Losing a host](plans/2026-12-13-multi-host-factory-6-host-loss-plan.md) | A host that disappears costs only its unpublished work. Its items are placed elsewhere from their published heads, and never run twice. | 5 |
| [7. Hosts in the Studio](plans/2026-12-13-multi-host-factory-7-studio-plan.md) | The Floor shows where each item runs, each host's lanes and capacity, and an unreachable host. A worker host's owner grants and revokes factory work from Settings. | 5, 6 |

Plans 2–7 depend on fast-restart plan 2, which changes how the factory starts
turns and collects their outcomes (`TurnID`, `PreTurn`). A remote worker uses
the same model, so the seam is cut after it, not before.

## Findings

1. **One host by rule.**
   - The store refuses any `config.hostId` but `local`, with "factory
     requires local host" (`web/bridge/factory_store.go:663`). Factory
     defaults do the same (`factory_defaults.go:507`).
   - The bootstrap scope deferred "multiple hosts and adaptive placement".
2. **Where work happens.**
   - `SpawnFactoryWorker` (`factory_workers.go:61`) spawns on this daemon's
     fleet from the repository's mirror (`factoryFetchBase`, using the
     forge credential).
   - The effects (`factory_effects.go`, `executeEffect`'s cases from line
     377) call the fleet and `factoryGit` directly:
     - `spawn`, `seed`, `publish`, `restack`, `park` and `resume`;
     - `commitSession`, `ReviewCarried`, `MakeIntegrationBase` and the
       ownership checks in `factoryGit.checkout`.
3. **Checkouts are never retired.**
   - `releaseAgent` (`fleet.go:2755`) keeps a factory worker's tree while its
     item controls it.
   - After the item closes, nothing removes the worker. Its agent record
     stays, so `Prune` (`disk.go:234`) treats its tree as live.
   - On strix on 13 December, 112 of 138 kept agents belonged to closed
     items. Their trees are most of `state/work`'s 19 GB. A tree is 140 MB
     on average and up to 410 MB for Marshal, and a Node project's
     `node_modules` adds to that.
4. **Federation already built the trust and the transport.**
   - `docs/remote-studio/plans/04-federation.md` shipped a home that owns a
     task ledger, and destinations that own runtime, checkout, approvals and
     durable receipts.
   - Requests are keyed by (origin instance, task, assignment): the same
     payload twice is one assignment, and a changed payload is a conflict.
   - Grants are issued by the destination's owner per origin and project,
     stored hashed, and revocable. They carry separate authorities
     (`CoordinatorPeerGrant`, `web/bridge/contract/coordinator.go:649`).
   - Peer routes are served only on the daemon's socket, never on the
     browser's forwarding surface (`coordinator_peer.go`).
   - Instance identities are pinned per host alias (`hostidentity.go`).
   - The home reaches hosts through `fleet.toml`'s SSH tunnels
     (`internal/tunnels`, `hostforward.go`).
5. **Lanes.**
   - Lanes are one number per factory, capped by the daemon's slot limit
     (`factory_controller.go`, `slotLimit`).
   - Since #356, started items take lanes before queued ones
     (`factory_lanes.go`).
6. **A lost worker.** Since #331, a worker lost to a restart is settled and
   started fresh from the published head (`factory_restart_worker.go`,
   `ResumeFactoryWorkerFresh`). A lost host is the same event, for every
   worker on it.

## Decisions

### H1. A home and its hosts

- A factory has one home: the daemon whose journal holds it.
- Its hosts are the home itself (`local`) and the daemons in its
  `fleet.toml` whose owners granted it factory work.
- The home alone decides, publishes, opens pull requests and merges. A host
  runs workers and holds their checkouts.
- A host can serve several homes, each under its own grant. A home never
  forwards work to a host's hosts.

### H2. One seam for every host — done

Plan 2 implemented this decision with the local host behind the seam.

- The factory performs every worker and checkout operation through one host
  interface:
  - spawn, observe, park, resume, fresh resume and stop;
  - settle a lost worker;
  - the named git operations: seed, commit, state, restack, carried review
    and produce result;
  - release a checkout.
- The local implementation is today's code. The peer implementation calls
  another daemon.
- There is no generic "run git" or "run command" over the seam. Each
  operation is named, bounded and checked on the host.

### H3. Credentials stay home — done

- Hosts never hold a forge credential.
- **To a host:** the home feeds the host's mirror of a repository with git
  bundles from its own mirror. The first bundle is full, and each later one
  holds only what the host lacks.
- **Back from a host:** a worker's result is a bundle of the commits since
  the base the home named. The home verifies that it descends from that base
  and contains the claimed head, then publishes from its own mirror.

  This also means a host needs no network route to the forge, and the home
  needs no route from the host back to itself.

### H4. Factory work under a grant — done

Plan 4 implemented this decision: the peer and the peer implementation of the
host seam now exist.

- Factory work on a peer is a new authority on the existing grant,
  `FactoryWorker`, beside `CreateWorker`, `LinkThread` and `SteerThread`. The
  host's owner issues it for one origin and one project.
- Each operation is keyed by (origin, item, effect). Its receipt is written
  before any side effect, so a repeated request reads the receipt, never a
  second worker.
- **What runs under the host's own rules:**
  - the host's own trust for the project;
  - its sandbox and workspace images;
  - its slot limit.
- **What the home sends:** the routes and subagent snapshot its approval
  froze. A host that cannot honour them refuses, just as the local fleet
  refuses today.
- **Revoking the grant** stops new work and stops the origin's running
  workers on that host. The home treats their workers as lost (H7).

How it is built:

- The authority is `CoordinatorPeerGrant.FactoryWorker`
  (`web/bridge/contract/coordinator.go`), issued and revoked as the other
  three already were. The host admits the family through
  `coordinatorPeerStore.AuthorizeFactory`, and the host's owner revokes it
  unchanged.
- The family is `web/bridge/coordinator_peer_factory.go`: one route per
  `factoryHost` operation under `CoordinatorPeerFactoryPrefix`, socket-only
  like the assignment family. Each side-effecting request is keyed by
  (origin, item, effect) and fingerprinted in `web/bridge/contract`'s
  `CoordinatorPeerFactoryRequest` and `CoordinatorPeerFactoryReceipt`; its
  receipt is written before the operation runs, in a store beside the peer
  store (`coordinator_peer_factory_store.go`). `observe` is read-only and
  keyless, and so are the other reads and the controls that are idempotent
  under their own identity (`stop`, `cancel`, `cancel-children`).
  `reattach` and `settle-lost` write no receipt either, but they change
  the host: they are serialized by their item, and each ignores a state
  that already satisfies it — reattach a worker whose runtime is live or
  that is parked, and settle-lost a worker that is already parked.
- Bundles travel on two streamed routes of the same family
  (`coordinator_peer_factory_bundle.go`): `receive-bundle` uploads to the
  host's mirror, and `produce-result` downloads a worker's result. Each
  header (`CoordinatorPeerFactoryBundle`) is one line of JSON followed by
  the bundle's bytes in the same stream; the host's `bundleLimit` bounds
  the transfer and the time bound is scaled to it. A partial transfer fails
  the length or checksum check and fetches nothing, and a retry starts
  from the start. Both sides bound the header line while it is read and
  close the bundle on every exit, so an aborted transfer leaves no
  temporary file and a stream that never ends its line is refused before
  it is buffered.
- On the host, the operations run on the host's own fleet behind the host
  seam (`factoryLocalHost`), so the host's trust, sandbox, workspaces and
  slot limit apply; the grant's project ID resolves the project root and
  repository, and the approval the home sent carries its routes and
  subagent snapshot. The host's agents carry the origin
  (`Agent.FactoryOrigin`), so its own Studio shows whose work they are,
  and the spawn-recovery scan matches both the origin and the host id the
  item names.
  Revoking the grant stops the origin's running workers in the grant's
  project and marks their receipts revoked, and a release pass after
  `checkoutGrace` reclaims their checkouts. Another project of the same
  home keeps running: both sweeps are scoped by the items the project's
  receipts name, because a factory worker's record holds its checkout.
- On the home, `web/bridge/factory_host_peer.go` implements `factoryHost`
  by calling the family through the host's tunnel socket with the
  credential the home's private store holds. A dial that never opened is
  `ErrFactoryUnreachable`, a refusal is a refusal, and an answer that was
  lost is `ErrFactoryUncertain`, reconciled by repeating the same key.
  The streamed bundle transfers classify the same way, and a host's
  `no_slot` refusal stays in the error chain so the receipt records the
  machine-readable reason rather than `refused`.

### H5. Placement — done

- An item is placed on one host at its first spawn. The placement is
  journalled, and all its workers and its checkout stay there.
- **Eligible hosts:**
  - the item's project is registered there;
  - a grant covers it;
  - the approved workspace, or native mode, is available there;
  - the host's capacity report admits one more lane.
- **Choosing among eligible hosts:**
  1. a host already holding the item's or a need's checkout;
  2. then the most free lanes;
  3. then the host the operator listed first.
- **Moving an item:**
  - between rounds, when its latest head is published, by an operator's
    command;
  - automatically only after its host is lost (H7).

### H6. Lanes and capacity per host — done

- Each host has its own lanes, set on the home per host. They are capped by
  what the host reports: its free slots, its disk headroom above its floor
  (plan 1), and its memory headroom.
- The factory's lane count is the sum.
- **The priority rule from #356 holds within each host,** so a started item
  never waits behind a queued one on the host it is placed on.
- **A queued item takes a lane on any eligible host.**

### H7. A host that disappears — done

- **Unreachable:** a host is unreachable when its tunnel is down or its
  peer interface does not answer. Its items wait, and the Floor says why.
- **Uncertain effects:** an effect whose answer was lost is reconciled from
  the host's receipt when it returns.
- **After a grace period** (`hostLossGrace`, 30 minutes by default):
  - the home records each item's workers on that host as lost;
  - it places the item elsewhere, starting fresh from its published head, as
    #331 does after a restart;
  - work not yet published is lost, and the journal says so.
- **When the host returns:**
  - the home tells it to stop and release every worker it recorded lost;
  - the host's receipts then say abandoned;
  - an item never has two live implementers.

### H8. Checkouts are reclaimed

- When an item closes or is discarded, each host holding its checkouts
  releases them after a grace period (`checkoutGrace`, 24 hours by default,
  so a person can still look).
- Transcripts stay, because they live in the project's database, not the
  checkout.
- **A disk floor per host:** no new worker starts while the state
  directory's filesystem has less free space than `diskFloor` (10% or 5 GiB,
  whichever is larger, by default), and the host's capacity report says so.
- **A shared dependency store** belongs to a host's environment, not the
  factory. For example, a pnpm store a project's workspace sets. The host's
  setup notes describe it.

### H9. The Studio — done

- **The Floor shows:**
  - the host each item runs on;
  - each host's lanes, capacity and reachability;
  - a lost host's items, with how much was lost.
- A worker's session opens on its host through the existing relay
  (`/api/hosts/<name>/…`).
- A host's owner grants and revokes factory work in that host's Settings.
- The home's operator sets lanes per host, and moves an item.

How it is built:

- The Floor's queue rack is grouped by host when the factory runs more
  than one, each group headed by the host's name and reachability, its last
  capacity report (free slots, disk above its floor and memory) and its lanes
  in the host's own numbering. A single-host factory's rack is unchanged and
  has no group heading. Each host's last report reaches the Studio on
  `GET /api/factory/hosts/capacity`, and the lanes the home stores per host
  on `GET /api/factory/host-settings`, both read beside the host's health.
- An item's row and modal name the host its work runs on (its placement),
  say when the home cannot reach that host, and a lost host's item says what
  was lost and what stayed unpublished. A waiting item names the host it
  waits for, or the hosts that are not eligible and what each lacks.
- A worker's session resolves to the host the item was placed on, so the
  existing relay opens it there. A host the home cannot reach shows the last
  transcript the home can read, marked stale.
- Settings › Factory, on a worker host, lists the factory work its owner has
  granted other homes, per origin and project, and grants or revokes it; the
  revocation is confirmed and says it stops the origin's running work.
- Settings › Factory, on the home, edits lanes per host; the item modal
  offers *Move to…* with the hosts the home admits the item on.
- The gates are the granted projects: plans 4–6's wire carries the
  placement, the capacity report, the per-host lanes, the reachability, the
  loss record and the `move` command, and no contract was added.

## Non-goals

- More than one home for one factory, or a factory that moves its home.
- Hosts that reach the home rather than the home reaching them. Connectivity
  stays the home's `fleet.toml` tunnels.
- Scheduling by CPU load. Capacity is slots, disk and memory headroom, and
  lanes the operator sets.

## Acceptance (by hand, after plan 7)

1. Strix as a worker host, with this Mac or the VPS as home.
2. Run one item end to end on strix: draft, CI, review, merge.
3. Stop strix's daemon mid-round, and watch the item wait, then move to the
   home's own host after the grace period, and finish there.
4. Start strix again, and see its abandoned worker released.
5. Revoke the grant, and see strix's running worker stop.
