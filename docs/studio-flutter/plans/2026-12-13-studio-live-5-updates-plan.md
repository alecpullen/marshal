---
key: studio-live-5
needs:
  - key: studio-live-3
  - key: studio-live-4
---

# Studio live updates 5 · Move work items on live events and recover gaps

**Goal** — Move the affected card from a host-scoped event without downloading every work item.

**Non-goals** — New sockets, removing recovery polls, changing daemon command semantics or treating transport failure as deletion.

**Assumptions** — Plan 3 provides the generated delta. Plan 4 makes full reads host-scoped. Old bridges may never send this event.

**Base** — `main` at `15121bda`. Read the [shared specification](../studio-live-updates.md) and apply decision 5. Start after studio-live-3, studio-live-4.
Run commands from the repository root. Commit each verified task as `studio-live-5: task N — <task title>` so the Factory can count it.

## Contracts

Consume `{"kind":"factory_item","itemId":"abc","version":9}` or `{"kind":"factory_item","resync":true}`. Use `BridgeClient.factoryItem(String id)` and the existing host-scoped `refresh`. Add these private fields on the Dart FactoryStore. Key by host lifetime and item, never bare item ID.

```dart
final _wanted = <(Host, String), int>{};
final _fetching = <(Host, String)>{};
```

Maintain at most four simultaneous item reads per host. Collapse a burst beyond 32 distinct queued IDs into one host snapshot.

## Task 1: Consume host changes and recover missing events

**Goal** — A live frame wakes only its owner, and a gap reconciles the owner’s list.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`, `app/lib/src/model/fleet_store.dart`, `app/test/model/fleet_store_test.dart`.

**Steps**

1. Add `one host receives factory change` and `factory gap resyncs just once` with ModelFixture.delta and overflow. Include equal IDs on two hosts, malformed input and an unrelated kind.
2. In `_hostsChanged`, attach to each Host.fleet events, gaps and state once, following PullsStore._follow in app/lib/src/model/pulls_store.dart. Use the generated FactoryItemDelta decoder. At this step route accepted, newer changes to a coalesced host refresh. Ignore missing IDs, invalid versions, duplicates and unrelated frames. Explicit resync, replay gaps and return to live after disconnect trigger reconciliation. Deduplicate the first live handshake against discovery without dropping changes.
3. In FleetStore._applyDelta ignore factory_item before generic FleetDelta parsing to avoid waking unrelated listeners. Cancel subscriptions, scheduled retries and pending state when removed or disposed. Add `reconnect and replaced host` and `legacy bridge still polls`.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart test/model/fleet_store_test.dart)
```

The stream is shared, the other host stays quiet, and polling still converges without events.

## Task 2: Read only the newest changed item

**Goal** — One ordinary version advance uses one detail request and zero list requests.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`, `app/test/ui/floor/floor_screen_test.dart`.

**Steps**

1. Add `single transition reads one detail`, `newer event during detail wins` and `discard cannot resurrect`. Inject 9, 9, 8 while holding version 9, then 10. Require at most one follow-up, no regression and no unrelated list requests during the ordinary case.
2. Replace the normal frame refresh with the bounded maps above. Ignore already held versions. Fetch a known ID immediately and merge only a current-owner result at or above the requested and held versions. Update the timer cadence. A late command, list or detail must not overwrite a newer version. Serialize membership changes against older reads with a host generation fence.
3. Use one coalesced host reconciliation for unknown IDs, discarded records, missing detail, a lagging response, overflow or a gap. Keep last-good rows until authoritative reconciliation. Refresh derived statuses separately when affected. Preserve submission counts when membership changes. Clear pending work after errors and rely on recovery polling without an immediate retry loop.
4. Add `selected order moves from Implement to Review` to the floor tests. Send a real-shaped event through a fake stream, wait for the response, pump a frame and assert one card, the new bay and the updated inspector. Hold status and verify it does not gate the card.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart test/ui/floor/floor_screen_test.dart test/model/queue_model_test.dart)
```

An ordinary transition is visible without advancing the poll clock. Duplicate, reordered and dropped frames converge.

## Final verification and integration

From `app/`, run `dart format --output=none --set-exit-if-changed` with the changed Dart paths, then `flutter analyze` and `flutter test`. Build with `flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Use the current release flags if the project has since adopted WASM. Run the shared two-host release scenario and report transition timing and request counts.
