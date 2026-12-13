---
key: studio-live-1
needs: []
---

# Studio live updates 1 · Restore active polling after host discovery

**Goal** — An active item discovered after startup gets its next poll in five seconds.

**Non-goals** — Changing activity classification, speeding up idle traffic or adding stream support.

**Assumptions** — The initial zero-delay tick may finish before discovery. The existing late-host test covers only the first read.

**Base** — `main` at `15121bda`. Read the [shared specification](../studio-live-updates.md) and apply decision 1. No prerequisite item.
Run commands from the repository root. Commit each verified task as `studio-live-1: task N — <task title>` so the Factory can count it.

## Contracts

Keep `start()`, `stop()`, `refresh([String? host])`, `isActiveItem` and the injectable durations. Add this private field to FactoryStore to invalidate callbacks across stop and restart.

```dart
int _pollEpoch = 0;
```

## Task 1: Re-arm from the completed read

**Goal** — Late discovery and a manual refresh both correct a pending idle deadline.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`.

**Steps**

1. Extend the existing “a host that appears after start is read at once” fixture with a separate fake-time test named `late active discovery gets the next active tick`. Use an empty registry, finish the initial tick, discover an implementing item, then serve reviewing at version 2. Assert no second read at 4,999 ms and one at 5,000 ms. Run it before the fix.
2. In `refresh`, after the outermost coalesced item read, recalculate cadence using `hasActiveItems`. Move the responsibility for scheduling the next tick out of the async timer callback. Keep one timer and do not postpone an already earlier deadline on repeated refreshes. Retain the immediate read in `_hostsChanged`.
3. Add `last active item closes` and `command wakes idle store`. After one final active tick at most, a closed-only store uses 60 seconds. An active command result must wake an idle store. Keep existing ready/merge classification.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart)
```

The first change is observed on the active tick, and idle traffic settles to one read per minute.

## Task 2: Cancel and restart safely

**Goal** — A stopped store cannot restart itself from an old response.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`.

**Steps**

1. Add `stop during refresh stays stopped` and `restart during blocked refresh owns one timer`. Hold the list response with a completer, stop the store, release it and advance fake time past both deadlines. Repeat with a restart before release.
2. Make `start` idempotent. In `stop`, clear `_started`, advance `_pollEpoch`, cancel and clear the timer. Guard timer callbacks and scheduling against stale epochs and disposal. A new start during a read must get one fresh pass through the coalescing loop.
3. Add `stopped host addition does not poll`. Allow explicit refresh while stopped to update data without arming timers.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart)
```

Stopped and disposed instances issue zero later reads. Restart produces exactly one continuing cadence.

## Final verification and integration

From `app/`, run `dart format --output=none --set-exit-if-changed` with the changed Dart paths, then `flutter analyze` and `flutter test`. Build with `flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Use the current release flags if the project has since adopted WASM. Rehearse the late-discovery case with an older bridge.
