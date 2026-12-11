# Factory legibility 4: factory health on the Floor

**Spec:** [factory-legibility.md](../factory-legibility.md), decision D8.
**Authored against:** `main` at `59140ebd`, with the forge-resilience branch
(`fix/factory-forge-resilience`) read for its names.
**Runs after:**
- plan 1, which adds `web/bridge/contract/factory_status.go` and the optional
  reader pattern in `factoryRoutes`;
- the forge-resilience PR;
- the restart-reattach PR (#248).

Re-read the forge-resilience names on `main` before starting.

## Goal

The Floor says when the factory itself is unwell: the scheduler is failing,
the forge is paused, items cannot be observed, or a new daemon build is
waiting to load. On a healthy factory it says nothing.

## Non-goals

- A Studio action that restarts the daemon. `POST /api/daemon/restart` stays
  socket-only (one-daemon D10/D13).
- GitHub quota before it runs out. The bridge reads the rate-limit headers
  only on failed responses (`forgeAPIErrorFrom` in `forge_github.go`).
  Recording them on every response touches every forge call and is left out.
- Per-item health. That is plan 1's status and plan 2's cards.

## Assumptions

After the forge-resilience PR, `FactoryController` has:
- `obsMu sync.Mutex` and `obs factoryObserveState`;
- in `obs`: `failing map[string]*factoryObserveFailing` (items with
  consecutive transient observation failures) and `pauseUntil time.Time`
  (when a forge rate limit lifts);
- a `Run` loop that logs a failed `assessPending` or `tick` through
  `c.logItemError` and backs off with `factoryTickErrorBackoff(failures)`,
  instead of returning. It returns only when its context ends.

On `main`:
- `cmd/webbridge/main.go` starts `Run` only after
  `fleet.RecoveryAdmitted()` is closed.
- `(*Fleet).ownRestart() *DaemonRestart` (`web/bridge/selfrestart.go`) is
  what `GET /api/daemon` reports as `restart`: nil when no new build waits.

## Contracts

Added to `web/bridge/contract/factory_status.go` (created by plan 1):

```go
// FactoryHealth is GET /api/factory/health: how the factory's own machinery
// is doing, as opposed to any one item.
type FactoryHealth struct {
	// Scheduler is "waiting" (start-up recovery has not admitted it),
	// "running" or "stopped".
	Scheduler      string         `json:"scheduler"`
	LastPassAt     time.Time      `json:"lastPassAt"`
	Failures       int            `json:"failures"`
	LastError      string         `json:"lastError,omitempty"`
	LastErrorAt    time.Time      `json:"lastErrorAt"`
	ForgePausedTil time.Time      `json:"forgePausedUntil"`
	FailingItems   int            `json:"failingItems"`
	Restart        *DaemonRestart `json:"restart,omitempty"`
}
```

In `web/bridge`:

```go
type FactoryHealth = contract.FactoryHealth   // factory_types.go

type factorySchedulerHealth struct {          // factory_health.go
	running     bool
	stopped     bool
	lastPassAt  time.Time
	failures    int
	lastError   string
	lastErrorAt time.Time
}

func (c *FactoryController) Health() FactoryHealth
func (a *factoryAPI) Health() FactoryHealth
type factoryHealthReader interface{ Health() FactoryHealth }
```

In Dart:

```dart
Future<FactoryHealth?> factoryHealth();               // BridgeClient; null on 404
FactoryHealth? healthOf(String host);                 // FactoryStore
List<HealthRow> factoryHealthRows(String host, FactoryHealth? health, DateTime now); // floor_model.dart

@immutable
class HealthRow {
  const HealthRow(this.name, this.description, {this.value});
  final String name;
  final String description;
  final String? value;
}
```

`FloorModel` gains `final List<HealthRow> health;`, and `buildFloorModel`
gains `List<HealthRow> health = const []`.

## Task 1: The controller keeps its own health

**Goal:** `Run` records whether it is running, each pass's outcome and the
last error. `Health()` reads them, together with the forge pause and the
failing items.

**Files:**
- `web/bridge/factory_health.go` (new)
- `web/bridge/factory_controller.go`
- `web/bridge/contract/factory_status.go`
- `web/bridge/factory_types.go`
- `web/bridge/contract/fixture_test.go` and `test/contract/factory.json`
- `app/lib/src/client/contract.g.dart` (regenerated)
- `web/bridge/factory_health_test.go` (new)

**Steps:**
1. Add the `FactoryHealth` contract type and its alias.
   - Add a `FactoryHealth` value to `test/contract/factory.json` and
     `fixtureTypes`.
   - Regenerate with
     `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Add `healthMu sync.Mutex` and `health factorySchedulerHealth` to
   `FactoryController`, in `factory_health.go` beside the type.
3. In `Run`:
   - On entry, set `running = true`. In the existing deferred function, set
     `running = false` and `stopped = true`.
   - After each pass in which `c.isReady()` was true:
     - When neither `assessPending` nor `tick` failed, set `lastPassAt =
       c.now()` and `failures = 0`.
     - Otherwise, take `failures` from the loop's own counter, `lastError`
       from the failing error's text, and `lastErrorAt = c.now()`.
   - Hold `healthMu` for each write.
4. `Health()` returns these fields:
   - `Scheduler`:
     - "stopped" when `stopped`;
     - "running" when `running`;
     - otherwise "waiting".
   - The pass fields, copied from `health`.
   - `ForgePausedTil`: `c.obs.pauseUntil`, but only when it is after
     `c.now()`.
   - `FailingItems`: `len(c.obs.failing)`.
   - `Restart` is left nil. Task 2 fills it.

   It holds `healthMu`, then `obsMu`, one after the other and never nested.

**Tests:**
- `TestFactoryHealthIsWaitingBeforeRun`.
- `TestFactoryHealthRecordsAFailedTick`:
  - Use `loopEffects` with a store that fails on its next update. Follow the
    forge-resilience branch's tick-failure tests: search
    `factory_forge_resilience_test.go` for `factoryTickErrorBackoff`.
  - Run until one pass fails, then cancel.
  - Assert `failures` ≥ 1, `lastError` is non-empty, and `Scheduler` is
    "stopped" after `Run` returns.
- `TestFactoryHealthReportsAForgePause`:
  - Classify a rate-limited observation through the controller's observe
    path, so that `pauseUntil` is set.
  - Assert `ForgePausedTil` equals it.

**Verify:**
- `go test ./web/bridge -run TestFactoryHealth -count=1` passes.
- `go test ./web/bridge/contract/... -count=1` passes.

## Task 2: `GET /api/factory/health`

**Goal:** the route answers the controller's health, plus the daemon's own
pending restart.

**Files:**
- `web/bridge/factory_health.go`
- `web/bridge/factory_http.go`
- `web/bridge/factory_health_http_test.go` (new)

**Steps:**
1. Add `(*factoryAPI).Health()`:
   - When `a.controller` is nil, return `FactoryHealth{Scheduler: "stopped"}`.
   - Otherwise return `a.controller.Health()`, with `Restart` set to
     `a.fleet.ownRestart()` when `a.fleet` is non-nil.
2. In `factoryRoutes`, register `GET /api/factory/health`. Type-assert `api`
   to `factoryHealthReader`, the same way plan 1 asserts
   `factoryStatusReader`:
   - when it implements it, answer `writeJSON(w, 200, reader.Health())`;
   - otherwise answer 404 with `{"error":"factory health is not available"}`.

**Tests:**
- `TestFactoryHealthRouteAnswersTheController`: a real `factoryAPI` with a
  controller gives 200 and `scheduler` "waiting".
- `TestFactoryHealthRouteCarriesAPendingRestart`: set the fleet's own restart
  with `setOwnRestart`, and the body's `restart.waitingFor` matches.
- `TestFactoryHealthRouteWithoutAReaderIs404`.

**Verify:**
- `go test ./web/bridge -run TestFactoryHealthRoute -count=1` passes.
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` passes.

## Task 3: The app reads health

**Goal:** the client and the factory store read health with each factory
refresh.

**Files:**
- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/factory_store.dart`
- `app/test/model/support.dart`
- `app/test/model/factory_store_test.dart`

**Steps:**
1. Add `factoryHealth()` beside plan 1's `factoryStatuses()`, in the same
   shape:
   - a 404 returns null;
   - any other failure throws `bridgeFailure`;
   - a 200 decodes `FactoryHealth.fromJson`.
2. In `FactoryStore`:
   - keep `_health[host]`, read in `_read` after the statuses;
   - a failed read keeps the previous value;
   - add `healthOf(host)`.
3. In `support.dart`:
   - give `FixtureHost` a `factoryHealth` field;
   - answer `GET /api/factory/health` with it, or 404 when it is null.

**Tests:**
- `healthOf returns what the bridge served`.
- `an older bridge without health reads as null`.

**Verify:**
`cd app && flutter test test/model/factory_store_test.dart` passes.

Parallel-safe with: Task 4, once task 1's contract is regenerated.

## Task 4: Health rows

**Goal:** `factoryHealthRows` turns a host's health into rows, and returns
none when everything is normal.

**Files:**
- `app/lib/src/model/floor_model.dart`
- `app/test/model/floor_model_test.dart`

**Steps:**
1. Add `HealthRow` and `factoryHealthRows(host, health, now)`. With a null
   health it returns nothing. Otherwise it adds, in order:
   - When `scheduler == 'stopped'`:
     - name "Scheduler";
     - description "The factory has stopped on {host}. Nothing moves until the
       daemon restarts.";
     - no value.
   - When `failures > 0`:
     - name "Scheduler";
     - description "The last {failures} passes failed: {lastError}";
     - value: the relative age of `lastErrorAt`.
   - When `forgePausedUntil` is after `now`:
     - name "GitHub";
     - description "GitHub asked the factory to slow down. Pull requests are
       read again at {time}";
     - value: "paused". `{time}` is `exactTimeLabel(forgePausedUntil)`.
   - When `failingItems > 0`:
     - name "GitHub";
     - description "{n} work item(s) can't be read from GitHub. The factory
       keeps trying";
     - no value.
   - When `restart` is non-null:
     - name "Daemon";
     - description "A new build is waiting to load" plus " (waiting for:
       {waitingFor})" when `waitingFor` is non-empty. Then, on a new sentence:
       "Run `marshal daemon restart` on {host} to load it now." When
       `refused` is non-empty, it instead reads "The new build failed to
       start: {refused}".
     - no value.
   - A "waiting" scheduler adds no row: start-up recovery is short and is
     already shown elsewhere.
2. Add the `health` field to `FloorModel` and the parameter to
   `buildFloorModel`.

**Tests** (in `floor_model_test.dart`):
- `a healthy factory has no health rows`.
- `a stopped scheduler says nothing moves`.
- `a forge pause names the time`.
- `a pending restart names the command and what it waits for`.
- `a refused build says it failed`.

**Verify:**
`cd app && flutter test test/model/floor_model_test.dart` passes.

## Task 5: The Floor draws health

**Goal:** the Floor shows a Factory health block above the assembly line,
only when there are rows.

**Files:**
- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/test/ui/floor/floor_screen_test.dart`
- `app/test/support/screens.dart`

**Steps:**
1. In `shell.dart`, where `buildFloorModel(` is called, pass
   `health: factoryHealthRows(queueHost ?? <the factory host>, store.healthOf(host), store.now)`.
   - When several hosts hold factory items, concatenate their rows in host
     order.
   - When there is more than one host, prefix each row's name with "{host} · ".
2. In `floor_screen.dart`, directly under the `TelemetryBar`, when
   `model.health` is non-empty, draw:
   - `SizedBox(height: Space.s12)`;
   - `Label('Factory health')`;
   - `SizedBox(height: Space.s4)`;
   - `Rows` with one `RowItem(name:, description:, value:)` per row.
3. Register `floor · factory unwell` in `screens.dart`, with a stopped
   scheduler and a pending restart. Give it fixture states, as the other floor
   cases have.

**Tests:**
- `a healthy floor shows no factory health`.
- `an unwell factory shows its rows above the assembly line`: the `Factory
  health` label is above the first stage column (`tester.getTopLeft`).

**Verify:**
- `cd app && flutter test test/ui/floor/floor_screen_test.dart test/states_test.dart test/overflow_test.dart test/tooltips_test.dart`
  passes.
- Run `scripts/ui-shots.sh "floor"` and read the new PNG.

## Final verification

- `gofmt -l web/bridge cmd/webbridge` prints nothing.
- `go vet ./web/bridge ./cmd/webbridge` is clean.
- `go test ./web/bridge/... -count=1` passes, apart from failures recorded as
  pre-existing.
- `cd app && flutter analyze && flutter test` passes.
- On Linux, regenerate and check the gallery goldens.

Integration: an older bridge answers 404 for health, and the Floor shows
nothing extra. The route reads memory only and makes no forge call.
