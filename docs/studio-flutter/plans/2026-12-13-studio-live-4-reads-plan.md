---
key: studio-live-4
needs:
  - key: studio-live-1
---

# Studio live updates 4 · Decouple item reads from status and health

**Goal** — Display each host’s item list as soon as it arrives, independently of Git-backed statuses and health.

**Non-goals** — Protocol changes, stream subscriptions, queue scheduling and changing the meaning of a missing status.

**Assumptions** — Start with plan 1’s timer ownership. The current global read loop awaits three routes in sequence per host.

**Base** — `main` at `15121bda`. Read the [shared specification](../studio-live-updates.md) and apply decision 4. Start after studio-live-1.
Run commands from the repository root. Commit each verified task as `studio-live-4: task N — <task title>` so the Factory can count it.

## Contracts

Keep `Future<void> refresh([String? host])`. Internally associate in-flight work with the actual Host object, partitioned by this private enum in factory_store.dart.

```dart
enum _FactoryRead { items, statuses, health }
```

One active operation and one pending rerun per host and route. The public refresh future covers the requested pass, including auxiliary reads. The recovery timer follows completion of item reads independently of that future.

## Task 1: Let hosts and routes progress independently

**Goal** — A slow auxiliary response cannot hold the next item poll or another host behind it.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`, `app/test/model/support.dart`.

**Steps**

1. Add `slow statuses do not block items or health` and `host B completes while A waits` using ModelFixture.serve with a delayed status or blocked response. Observe the fast list and health before releasing the slow response.
2. Replace the global `_reading` and `_again` loop and sequential `_read` with host-scoped flights keyed by route. Launch the three reads independently, cap active host batches at four per route and keep a dirty flag for at most one follow-up per flight. A targeted request must stay targeted.
3. Apply items, ownership, failures and lastReadAt as soon as the list completes. Drive the timer from plan 1 with the list pass only. Continue progress reads off that pass. Keep successful previous statuses on transport failure and preserve the existing older-bridge 404 semantics.
4. Add `repeat refresh is bounded` and hold a status request through two item ticks. Verify the second item change appears while status requests stay single-flight.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart)
```

Both hosts advance, blocked status does not defer subsequent item ticks and repeated refreshes do not fan out.

## Task 2: Reject stale completions

**Goal** — An old response cannot undo a command or repopulate a removed host.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`.

**Steps**

1. Add `late list loses to command`, `host name reused while reading` and `failed health keeps last success`. Exercise an older snapshot, removal followed by rediscovery under the same name and partial failure.
2. Capture owner identity and per-route generation when issuing reads. Apply only if still current. Keep the item version and command generation guards around `_apply`. If a command invalidates an in-flight list, queue one fresh list to include unrelated changes. Protect status and health against obsolete results separately.
3. Clear flight ownership at `_hostsChanged` and disposal. Deliver accepted changes without a final unconditional duplicate notification. Verify a waiting caller completes even if its host disappears.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart test/model/queue_model_test.dart)
```

No stale data, false empty state, post-dispose notification or waiting future survives.

## Final verification and integration

From `app/`, run `dart format --output=none --set-exit-if-changed` with the changed Dart paths, then `flutter analyze` and `flutter test`. Build with `flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Use the current release flags if the project has since adopted WASM. Delay one host while watching another advance.
