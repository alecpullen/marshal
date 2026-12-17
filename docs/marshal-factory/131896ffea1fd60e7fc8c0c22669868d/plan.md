# Multi-host factory 4: factory workers on a peer

Factory: `key: multi-host-factory-4`, `needs: [multi-host-factory-2, multi-host-factory-3]`, `notAlongside: []`.

A home can run a factory worker on another daemon. It calls a factory family
on the existing peer interface, under a grant that daemon's owner issued for
that origin and project. Every operation has a durable receipt written before
its side effect, so a repeated or reconciled request never starts a second
worker.

- **Design:** [design.md](../design.md), H1, H4 and H8 on a peer.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `multi-host-factory-4: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.
Plans 2 and 3 have merged.

## Findings

1. **The peer interface.** `web/bridge/coordinator_peer.go` serves
   `/api/coordinator/peers/…` on the daemon's socket only. The forwarding
   surface refuses the prefix (`socketOnly`), and container viewers never
   name it. Calls carry a destination-issued grant in
   `X-Marshal-Coordinator-Grant`, never in a URL, are bounded at 10 seconds,
   and read at most 1 MiB.
2. **Receipts.** `coordinatorPeerStore` persists a request's fingerprint and
   receipt before any side effect, keyed by (origin, task, assignment).
   - The same payload twice returns the receipt.
   - A different payload is a conflict.
   - A per-key lock serializes resolution.
3. **Grants.** `CoordinatorPeerGrant` (`web/bridge/contract/coordinator.go`,
   around line 649) binds one origin to one project:
   - separate `CreateWorker`, `LinkThread` and `SteerThread` authorities;
   - an `ApprovalAuthority`;
   - a hashed token;
   - revocation.

   Grants are issued over `/api/coordinator/peers/grants` by the
   destination's owner.
4. **Identity.** `hostidentity.go` pins each alias's instance id. The home
   calls a host through its tunnel socket (`<daemon dir>/hosts/<name>.sock`).
5. **Size.** Bundles (plan 3) are far over the 1 MiB answer limit and the
   10-second bound.

## Decisions

1. **The authority.** `CoordinatorPeerGrant` gains `FactoryWorker`, a fourth
   authority, independent of the other three.
   - A grant with it admits the factory family for that origin and project.
   - Issuing and revoking are unchanged.
2. **The factory family.** Routes under `/api/coordinator/peers/factory/`,
   socket-only like the rest, one per `factoryHost` operation.
   - Each request is keyed by (origin, item id, effect id), and fingerprinted.
   - Its receipt is persisted before the side effect, in a store beside the
     coordinator peer store, using the same rules.
   - "Observe" is read-only and keyless.
3. **Bundles over the peer.** Bundle upload to the host and result download
   from it are streamed routes with their own size limit (plan 3's
   `bundleLimit`) and a time limit scaled to it, not the 10-second call
   bound. A partial transfer leaves nothing applied, and is retried from the
   start.
4. **The host's own rules.** A factory spawn on a peer:
   - resolves the project by its id on the host;
   - runs under the host's trust, sandbox, workspaces and slot limit;
   - honours the routes and subagent snapshot the home sent, or refuses as
     the local fleet does.

   The host's agents carry the origin and item, so the host's own Studio can
   show whose work they are.
5. **Revocation.** Revoking a grant with `FactoryWorker` stops that origin's
   running factory workers for the project on the host, and their receipts
   say revoked. Their checkouts follow the release rule.
6. **Release on a peer.** Plan 1's retirement on the home becomes a
   `release` call to the host that holds the checkout. A host also releases,
   after `checkoutGrace`, any factory checkout whose grant was revoked.
7. **The peer implementation of `factoryHost`.** It calls the family through
   the host's tunnel socket, with the grant's token from the home's private
   store.
   - A transport failure is "unreachable".
   - A refusal is a refusal.
   - A lost answer is "uncertain", reconciled by repeating the same key.

## Non-goals

- Choosing a host (plan 5) and losing one (plan 6). Here a test or an
  operator names the host.

## Contracts

- `CoordinatorPeerGrant.FactoryWorker`.
- The factory family's routes, request, receipt and bundle stream types in
  `web/bridge/contract`. Regenerate the Dart contract for the grant field.

## Tasks

1. **The authority.** Implement Decision 1.
   - Tests: `TestFactoryAuthorityIsIndependent`,
     `TestFactoryFamilyRefusesAGrantWithoutIt`.
2. **The family and receipts.** Implement Decision 2.
   - Tests, with two real bridges and fake ACP children, as
     `coordinator_assignments_test.go` does:
     `TestRepeatedFactorySpawnReturnsTheSameWorker`,
     `TestChangedPayloadIsAConflict`,
     `TestWrongHostRefuses`,
     `TestTwoHomesReusingAnItemIDDoNotCollide`.
3. **Bundles.** Implement Decision 3.
   - Tests: `TestBundleUploadPartialLeavesNothing`,
     `TestResultDownloadIsVerifiedAtHome`.
4. **Host rules and revocation.** Implement Decisions 4 and 5.
   - Tests: `TestPeerSpawnRunsUnderTheHostsTrust`,
     `TestRevocationStopsTheOriginsWorkers`.
5. **Release.** Implement Decision 6.
   - Test: `TestRetirementReleasesOnThePeer`.
6. **The peer host.** Implement Decision 7, and run one item end to end
   across two bridges in a test, with the host named by the test:
   seed, implement, publish through the home, review, park and release.
7. **Documentation.** Describe the family in `coordinator_peer.go`'s header
   and in `docs/multi-host-factory/design.md`, marking H4 done.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...`, `gofmt -l web`,
`TestWebIsStdlibOnly`, and the Dart contract currency test.
