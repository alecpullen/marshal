# Factory concurrent schedule — spec

## Context

The scheduler pass (`FactoryController.tick`, `web/bridge/factory_controller.go`)
visits every live item one after another:

```go
for _, item := range factoryScheduleOrder(items) {
	c.notePassWork("item " + item.ID)
	if err := c.scheduleItem(ctx, item); err != nil { … }
}
```

`scheduleItem` does slow I/O for some items: git (stacking and restacking),
forge reads (CI and pull requests), and host calls (reattach, collect). The
2026-12-21 log shows single items holding the pass for 5 minutes or more:
ML-04, worker-temp, R1 and b518cd72. Every other item waits behind them, even
items whose next step is a cheap dispatch.

## Design

- **D1 — a bounded pool.** The per-item loop runs on up to
  `scheduleConcurrency` goroutines; the default is 6, and it's set through
  `factoryDefaults.scheduleConcurrency` (1–32). Items are fed in
  `factoryScheduleOrder`, and each item is handled by exactly one goroutine per
  pass. `scheduleConcurrency = 1` is today's sequential behaviour, which keeps
  an off switch.
- **D2 — admission keeps priority order.** Every item gets a ticket, its index
  in `factoryScheduleOrder`.
  - The admission section of `dispatch`, from the slot check to the reservation
    taken by `reserveDispatch` (the reserving half of
    `reserveDispatch`/`internalUpdate`), waits until every lower ticket has
    passed or released admission.
  - An item releases its ticket when it reaches admission and finishes the
    reservation, or when `scheduleItem` returns without reaching it.
  - So the slow parts before admission (observation, git, forge) overlap,
    while the order in which items get slots, lanes and pool routes is exactly
    the sequential order.
  - An item stuck before admission delays only later items' admission, never
    their slow parts. The pass gives a ticket at most `admissionWait` (60s);
    after that the ticket is skipped for this pass, which is logged, and that
    item may still dispatch, from a later position.
- **D3 — shared state.**
  - `tickObs` stays under `obsMu`.
  - Lane and lease tables, slot reservations and `noteStepWant`/`notePoolWant`
    are audited. Any map or slice written without a lock gets one.
  - `passWork` becomes a set of in-flight item ids. The stuck-pass warning
    lists them, sorted and capped at 10.
- **D4 — errors.** The per-item error handling is unchanged
  (`ErrFactoryConflict` skips the item; other errors are logged and joined).
  The context's cancellation stops feeding new items and waits for the ones in
  flight.

## Decisions and trade-offs

- Long-lived item actors were rejected as too large a change.
- Admission tickets instead of a global lock around `scheduleItem`: a lock
  would make the pass sequential again, and tickets only order the part that
  must be ordered.

## Assumptions

- `scheduleItem` for one item doesn't depend on side effects of
  `scheduleItem` for an earlier item in the same pass, apart from admission
  (slots, lanes, pool reservations, leases). The plan's first task audits this,
  and anything else found becomes part of admission.
- Six is safe for forge rate limits: the forge reads already go through
  `prefetchTickObservations`, a few at a time.

## Non-goals

- Running the global pass steps concurrently.
- Running more than one pass at a time.

## Acceptance

- The whole bridge suite passes under `-race` with `scheduleConcurrency = 6`.
- A test with a slow item (a fake effect that blocks for 2s before admission)
  and five quick items finishes the pass in about 2s, not about 12s.
- An ordering test: with one slot free, a high-priority item gets it, even when
  a normal-priority item reaches admission first.
