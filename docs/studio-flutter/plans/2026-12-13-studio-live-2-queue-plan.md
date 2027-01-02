---
key: studio-live-2
needs: []
---

# Studio live updates 2 · Bound the queue refresh delay

**Goal** — Bound the time from an item change to the next authoritative queue request.

**Non-goals** — Changing ranks, admission, edge semantics or optimistic command handling.

**Assumptions** — The existing 400 ms trailing debounce can continually move its deadline under a stream of changes.

**Base** — `main` at `15121bda`. Read the [shared specification](../studio-live-updates.md) and apply decision 2. No prerequisite item.
Run commands from the repository root. Commit each verified task as `studio-live-2: task N — <task title>` so the Factory can count it.

## Contracts

Keep the injected `Duration rereadAfter`. In the QueueModel constructor replace `this.rereadAfter = const Duration(milliseconds: 400)` with `this.rereadAfter = const Duration(milliseconds: 100)`. The first change opens a fixed window.

## Task 1: Coalesce without starvation

**Goal** — One queue read starts per nonempty window even under continuous changes.

**Files** — `app/lib/src/model/queue_model.dart`, `app/test/model/queue_model_test.dart`.

**Steps**

1. Add `continuous changes cannot starve the queue` beside the existing burst test. Use fake time and update the fixture version every 20 ms through 190 ms. Expect reads at 100 and 200 ms after the initial load.
2. Apply the constructor change. In `_scheduleReread`, keep `_stamp` and the equality guard, update `_seen` and keep an already armed timer. Clear `_reread` on firing before calling `refresh`. Cancel it during disposal.
3. Add `unchanged and other-host notifications stay quiet`. Check additions, removals and state-only transitions still invalidate the correct host.

**Verify**

```sh
(cd app && flutter test test/model/queue_model_test.dart)
```

The first request does not wait for the last event. Existing single-burst and unchanged-store tests pass.

## Task 2: Retain the latest queue while busy

**Goal** — A change during a pending read gets exactly one follow-up.

**Files** — `app/lib/src/model/queue_model.dart`, `app/test/model/queue_model_test.dart`, `app/test/ui/floor/floor_queue_test.dart`.

**Steps**

1. Add `busy queue reads the final stamp` using a delayed first response and several elapsed windows. Count concurrent requests and check the newest returned held count and ordering.
2. Use `refresh` and `_read` to retain one pending read while busy. Consume a pending timer when an explicit refresh already covers its stamp. Preserve the per-item acknowledgements in `_itemsChanged` and move errors from `_send`.
3. Add `failed refresh retains last queue` and `dispose cancels waiting window`. Verify an older failed read cannot clear a newer move receipt or fire after disposal.

**Verify**

```sh
(cd app && flutter test test/model/queue_model_test.dart test/ui/floor/floor_queue_test.dart)
```

At most one request is in flight. The last response wins, and the UI keeps rows on failure.

## Final verification and integration

From `app/`, run `dart format --output=none --set-exit-if-changed` with the changed Dart paths, then `flutter analyze` and `flutter test`. Build with `flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Use the current release flags if the project has since adopted WASM. Repeat the queue burst with the Queue tab open and a move pending.
