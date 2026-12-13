---
key: studio-live-7
needs:
  - key: studio-live-5
---

# Studio live updates 7 · Refresh plan progress from worker activity

**Goal** — Show new committed plan tasks promptly when the implementer reports activity.

**Non-goals** — Treating a tool invocation as completion, scanning every checkout on each token, changing the commit parser or starting workers.

**Assumptions** — Plan 5 owns the per-host subscription. Worker commits can advance without an item version change. The existing progress endpoint reads local git history.

**Base** — `main` at `15121bda`. Read the [shared specification](../studio-live-updates.md) and apply decision 7. Start after studio-live-5.
Run commands from the repository root. Commit each verified task as `studio-live-7: task N — <task title>` so the Factory can count it.

## Contracts

Add the following private state to the Dart FactoryStore. Use the existing stream subscription and progress cache. One key denotes a host lifetime, work item and current implementer.

```dart
typedef _ProgressKey = (Host host, String itemId, String agentId);
```

```dart
final _progressTimers = <_ProgressKey, Timer>{};
final _progressBusy = <_ProgressKey>{};
final _progressDirty = <_ProgressKey>{};
```

A 250 ms fixed coalescing window starts at the first hint. Limit starts to one per second per key and at most two concurrent progress requests per host. Keep the existing 15-second stale check as recovery.

## Task 1: Route worker activity to one progress lookup

**Goal** — Only a relevant implementer causes a targeted progress request.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`, `app/test/model/plan_progress_test.dart`.

**Steps**

1. Add `worker hint refreshes unchanged item version` with ModelFixture.delta. Serve a progress response for task 1, then tasks 1 and 2 at the same item version. Use a telemetry frame with sessionId matching the implementer agent ID. A todo update alone must never increment a count.
2. Extend the plan 5 event dispatcher for activity, telemetry and todos. Match the host and fleet sessionId to the current implementer worker.agentID, as the fleet classifier maps agent rows. Restrict to implementing or repairing items accepted by `_wantsProgress`. Ignore unrelated sessions, reviewers and unknown payloads.
3. Use the fixed window and budget above. Invoke `factoryWorkerProgress` for the target only. Never synthesize completed tasks from the frame. Add `burst is bounded` with 100 hints for one worker, two hosts with equal agent IDs and an unrelated item. Confirm zero extra item-list requests.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart test/model/plan_progress_test.dart)
```

Only confirmed task numbers change the displayed progress. Other hosts and reviewers cause no reads.

## Task 2: Unify fallback reads and cancel stale work

**Goal** — A delayed result cannot put old progress on a replacement worker.

**Files** — `app/lib/src/model/factory_store.dart`, `app/test/model/factory_store_test.dart`.

**Steps**

1. Add `replacement worker rejects old response`, `busy hints cause one trailing read`, `host removal cancels progress` and `silent worker falls back`. Use delayed replies and advance the fixture clock across the stale interval.
2. Route `_readProgress` and live hints through the same bounded scheduler. Prioritize a requested key over the background scan. Mark an in-flight key dirty once and drain it after completion within the rate limit. Recheck owner identity, worker ID, current version and eligibility before accepting results.
3. Cancel timers and forget retired keys on worker replacement, removal, stop and dispose. Preserve unknown versus zero and render failures as unknown. Keep the last-read timestamp current without notifying for equal progress. Exercise the existing retained-checkout and subject parser tests below.

**Verify**

```sh
(cd app && flutter test test/model/factory_store_test.dart test/model/plan_progress_test.dart)
CGO_ENABLED=1 go test ./web/bridge -run 'TestFactoryTasksDone|TestFactoryWorkerProgress' -count=1
```

No stale overwrite, no timer leak, and a quiet worker still converges through polling.

## Final verification and integration

From `app/`, run `dart format --output=none --set-exit-if-changed` with the changed Dart paths, then `flutter analyze` and `flutter test`. Build with `flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Use the current release flags if the project has since adopted WASM. Compare task counts before and after a real task commit in a disposable checkout.
