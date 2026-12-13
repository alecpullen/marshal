---
key: studio-live-3
needs: []
---

# Studio live updates 3 · Publish durable work item changes on the fleet stream

**Goal** — Emit one small invalidation for each committed Factory item version on the existing fleet SSE stream.

**Non-goals** — Sending plans, evidence or whole item records, creating a second connection, changing journal bytes or implementing the Studio subscriber.

**Assumptions** — The shared commit point is FactoryStore.append. Bulk discard also uses it. Replayed journal records bypass it.

**Base** — `main` at `15121bda`. Read the [shared specification](../studio-live-updates.md) and apply decision 3. No prerequisite item.
Run commands from the repository root. Commit each verified task as `studio-live-3: task N — <task title>` so the Factory can count it.

## Contracts

Add these declarations in `web/bridge/contract/stream.go` beside SessionsDelta.

```go
const DeltaFactoryItem DeltaKind = "factory_item"

type FactoryItemDelta struct {
    Kind DeltaKind `json:"kind"`
    ItemID string `json:"itemId,omitempty"`
    Version uint64 `json:"version,omitempty"`
    Resync bool `json:"resync,omitempty"`
}
```

A normal event carries a nonempty itemId and positive version. Overflow sends only kind and resync=true. The existing stream identifies the host. Add the following fields to the Go FactoryStore and initialize the channel only when a fleet sink attaches.

```go
liveWake chan struct{}
livePending map[string]uint64
liveResync bool
```

Use a capacity-one wake channel, a maximum of 256 distinct pending IDs and one draining goroutine per attached store. Multiple undelivered updates for the same item may collapse to the highest version.

## Task 1: Define and generate the stream contract

**Goal** — The two wire shapes round-trip and older delta kinds retain their names.

**Files** — `web/bridge/contract/stream.go`, `web/bridge/contract/factory_tags_test.go`, `app/lib/src/client/contract.g.dart`.

**Steps**

1. Add `TestFactoryLiveWire` in the contract tests. Pin the exact JSON for version 9 of item abc and the resync form. Check absence of payload fields beyond the four declared keys.
2. Apply the contract above and regenerate the Dart module with the first command below. Keep the generated enum and decoder, including handling of omitted fields. Never edit the generated file manually.

**Verify**

```sh
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update
go test ./web/bridge/contract/... -count=1
(cd app && flutter analyze)
```

Both wire shapes pass and regeneration leaves no drift.

## Task 2: Publish only durable changes

**Goal** — Slow readers cannot stall journal writes or silently lose convergence.

**Files** — `web/bridge/factory_store.go`, `web/bridge/factory_store_test.go`, `web/bridge/factory_http.go`, `web/bridge/factory_http_test.go`, `web/bridge/factory_discard_test.go`.

**Steps**

1. Add `TestFactoryLiveDurability` using the existing write and sync seams. Assert creation, controller update and committed discard publish, while stale refusal, request replay, reopen and failed sync produce no new event. Include a partially successful batch and expect only its committed prefix.
2. In `NewFactoryAPI`, attach a single sink when both store and fleet exist. In `append`, enqueue under the mutex only after sync succeeds and items and request records are installed. Coalesce by item ID and maximum version. At capacity replace pending detail with one resync. Wake via a nonblocking send. Skip enqueue when unattached or closed.
3. Drain by swapping pending state while locked and invoking `Fleet.emit` after unlocking. Close the wake channel under the same mutex in `Close`, guard repeated registration and terminate the drain on closure. No per-write goroutines or unbounded queues.
4. Add `TestFactoryLiveSlowConsumer` with a blocked sink, over 256 distinct changes, eventual resync and a subsequent delivered change. Add `TestFactoryLiveFleet` to observe the normal frame on the actual fleet log and prove shutdown releases the drain.

**Verify**

```sh
CGO_ENABLED=1 go test ./web/bridge -count=1 -run TestFactoryLive
CGO_ENABLED=1 go test -race ./web/bridge -run TestFactoryLive -count=1
```

The stalled consumer does not block writes. No races, leaked drains, duplicate replays or sensitive fields.

## Final verification and integration

Run `gofmt -l` on changed Go files and expect no output. Run `CGO_ENABLED=1 go build ./cmd/marshal ./cmd/webbridge`, `scripts/test.sh quick`, `go vet ./...` and `(cd app && flutter analyze && flutter test)`. Confirm contract generation is current. Exercise a new bridge with a client that ignores the new event.
