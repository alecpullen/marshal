# Factory concurrent schedule — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-concurrent-schedule`
**Needs** `factory-store-hot-set` (with every scheduler goroutine calling
`store.List`/`Get`, the old copy cost would multiply) and
`factory-pass-watchdog` (`passWork` and the step names change shape here).
**Not alongside** None.
**Authored against** `main` at `65b115caf`. Re-find the anchors on your base,
after the needs merge.
**Skill:** `marshal-writing-plans`

## Goal

The per-item scheduling loop runs on a bounded pool, while slots, lanes and
routes are still granted in schedule order.

## Non-goals

Concurrent global steps, and concurrent passes.

## Assumptions

- In `web/bridge/factory_controller.go`, `tick` ends with the scheduler loop
  `for _, item := range factoryScheduleOrder(items) { c.notePassWork(…); if err := c.scheduleItem(ctx, item); err != nil { … } }`,
  then `c.retireFinishedCheckouts(ctx)`, then `errors.Join(itemErrs...)`.
- `factoryScheduleOrder(items)` is the order of spec §3.2.
- `dispatch(ctx, i, e)`:
  1. checks the host;
  2. checks `factoryLaneEffects[e.Kind] && !c.factorySlotFree()`, outside
     `c.mu`;
  3. takes `c.mu`;
  4. selects a pool route, using
     `factoryPoolCapacityFor(routes, c.store.List(), …)`;
  5. calls `c.reserveDispatch(i, e, "dispatch")`;
  6. calls `c.internalUpdate(i, "dispatch", …)`;
  7. sends the prompt.

  `dispatchIfLaneFree` checks `factoryLaneFree(i.ID)` and
  `factoryNotAlongsideLaneHeld(i.ID)` (`factory_lanes.go`) before calling
  `dispatch`.
- `noteStepWant` and `notePoolWant` record why an item waits.
- `tickObs` is guarded by `obsMu`.
- After `factory-pass-watchdog`: `notePassWork(what)` records one string, and
  `passStep` names steps.
- `FactoryDefaults` (`contract/projectsettings.go`) is merged in
  `factory_defaults.go` and validated by `factoryValidateDefaults`. A host-level
  pool size is read through the controller's project settings seam; use the
  host's default project. If none applies, use the constant default.

## Contracts

```go
// web/bridge/factory_schedule_pool.go (new)
const factoryScheduleConcurrencyDefault = 6
const factoryAdmissionWait = 60 * time.Second

// factoryAdmission orders admission by ticket.
type factoryAdmission struct {
	mu      sync.Mutex
	cond    *sync.Cond
	next    int          // lowest ticket not yet passed
	done    map[int]bool // tickets passed or released out of order
}
func newFactoryAdmission() *factoryAdmission
func (a *factoryAdmission) wait(ctx context.Context, ticket int, max time.Duration) (skipped bool)
func (a *factoryAdmission) release(ticket int) // idempotent

// The ticket travels in ctx:
func withAdmissionTicket(ctx context.Context, a *factoryAdmission, ticket int) context.Context
func admissionFrom(ctx context.Context) (*factoryAdmission, int, bool)

// contract.FactoryDefaults gains:
ScheduleConcurrency int `json:"scheduleConcurrency,omitempty"` // 1..32; 0 = default
```

## Task 1: audit shared state

**Goal:** know, and write down, everything `scheduleItem` touches that another
goroutine could touch at the same time.

**Files:**
- `web/bridge/factory_schedule_pool.go` (new; a doc comment holding the
  audit)
- any file whose state needs a lock

**Steps:**
1. Walk `scheduleItem` and every controller method it reaches. List each
   controller field or package-level variable it reads or writes. Use grep:
   `c\.[a-z][A-Za-z]*\b` inside those functions.
2. For each one, record its guard: an existing mutex, the store's mutex,
   immutable, or none.
3. Give every "none" that is written a mutex. Map writes in `noteStepWant`,
   `notePoolWant`, the lane tables and host waits are the likely ones.
4. Record anything order-dependent besides admission. Today's known one is the
   `items` snapshot reused after `advanceDelegated`. Put it under admission, or
   re-read the item inside `scheduleItem` (`c.store.Get`).

**Tests:** run `go test ./web/bridge -race -count=1 -run 'Schedule|Lane|Dispatch|Pool'`
with the loop still sequential: there must be no race reports. This is the
baseline.

**Verify:** the race run is clean, and the audit comment lists every field.

## Task 2: admission tickets

**Goal:** the admission section of `dispatch` waits for its ticket.

**Files:**
- `web/bridge/factory_schedule_pool.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_schedule_pool_test.go` (new)

**Steps:**
1. Implement `factoryAdmission`:
   - `wait` blocks on `cond` until `ticket == a.next`, the context ends, or
     `max` elapses. A watcher goroutine broadcasts on timeout and context end.
     On timeout, mark every ticket below this one as done: log
     `"webbridge: factory admission skipped a slow item"` with the item and
     ticket, and return `skipped = true`.
   - `release(t)` sets `done[t]`, then advances `next` while `done[next]`,
     deleting entries as it goes, and broadcasts.
2. In `dispatch`, before the slot check, get the ticket:
   `if a, t, ok := admissionFrom(ctx); ok { a.wait(ctx, t, factoryAdmissionWait); defer a.release(t) }`.
   Admission spans the slot check through `reserveDispatch` and the
   `prepared → dispatched` append. The prompt send happens after
   `internalUpdate` returns. Release the ticket right after that append, before
   sending the prompt, rather than in a defer at function end. Restructure with
   a `released` flag so every return path releases exactly once.
3. `dispatchIfLaneFree`'s lane check is admission too. Move its
   `factoryLaneFree`/`factoryNotAlongsideLaneHeld` check after the wait, by
   taking the ticket in `dispatchIfLaneFree` and passing a flag so `dispatch`
   doesn't wait twice.
4. Release tickets when `scheduleItem` returns without reaching admission. The
   pool worker calls `release(ticket)` after `scheduleItem` returns, which is
   idempotent.

**Tests:**
- `TestAdmissionOrdersTickets`;
- `TestAdmissionReleaseOutOfOrder`;
- `TestAdmissionSkipsAfterWait`, with an injected small `max`;
- `TestAdmissionContextCancel`.

**Verify:** `go test ./web/bridge -run 'Admission' -race -count=1` passes.

## Task 3: the pool

**Goal:** the loop runs on `scheduleConcurrency` goroutines.

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_schedule_pool.go`
- `web/bridge/contract/projectsettings.go`
- `web/bridge/factory_defaults.go`
- `web/bridge/factory_health.go` (`passWork` becomes a set)
- `app/lib/src/client/contract.g.dart` (regenerated)
- `web/bridge/factory_schedule_pool_test.go`

**Steps:**
1. Add `ScheduleConcurrency` to `FactoryDefaults`. Validate it in
   `factoryValidateDefaults` (`0` or `1..32`). Add `c.scheduleConcurrency()`,
   which reads it through the settings seam, else returns the default.
2. Replace the loop:
   - `order := factoryScheduleOrder(items)` and
     `adm := newFactoryAdmission()`;
   - `sem := make(chan struct{}, n)`, a `sync.WaitGroup`, and a
     mutex-guarded `itemErrs`;
   - for each `ticket, item`: stop feeding if `ctx` is done; acquire `sem`;
     then run a goroutine that:
     - `defer` releases `sem`, calls `wg.Done()`, calls `adm.release(ticket)`,
       and recovers a panic into an item error, logged with its stack. A panic
       in one goroutine must not crash the process; the pass-level recover
       doesn't cover child goroutines;
     - calls `c.notePassItem(item.ID, true)`, and `false` in the defer;
     - runs
       `err := c.scheduleItem(withAdmissionTicket(ctx, adm, ticket), item)`
       with the existing conflict, context and log handling.
   - `wg.Wait()`. If `ctx` ended, return `ctx.Err()`.
3. `n == 1` must behave exactly as today. Run the loop inline, with no
   goroutines, to keep tracebacks and test timing identical.
4. `passWork`: replace the string with `passItems map[string]bool` plus
   `passStep string`. The stuck warning and health's `PassWork` show
   `passStep`, plus up to 10 sorted item ids.
5. Regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**
- `TestPoolOverlapsSlowItem`: a fake effects seam blocks one item's
  observation for 2s; five other items dispatch; the pass takes under 3s.
- `TestPoolKeepsPriorityForLastSlot`: one free slot, a high item ordered first
  but slow before admission, and a normal item fast. The high item gets the
  slot.
- `TestPoolConcurrencyOneIsSequential`.
- `TestPoolPanicIsItemError`.
- `TestScheduleConcurrencyValidated`.

**Verify:**
- `go test ./web/bridge -run 'Pool|ScheduleConcurrency' -race -count=1` passes;
- `go test ./web/bridge -race -count=1` passes; the race suite takes a while,
  so allow 30 minutes;
- `go test ./web/bridge/contract/dartgen -count=1` passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
go test ./web/bridge -race -count=1
```
