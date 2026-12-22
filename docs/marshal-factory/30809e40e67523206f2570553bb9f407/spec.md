# Factory stop survives collection: a stop is not undone by the turn it cancels

## Problem

On 2026-12-22 a person's stop of `7e168346` was accepted: the command answered
`stopping`. Its turn was one the factory was collecting after a daemon restart. The stop
cancelled that turn, the collection read the cancellation as a failure, and at 08:16:08 the
item became `needs_input` with a `recovery` decision: "factory worker turn failed: worker
turn ended with "cancelled"". The stop was lost without a word, and had to be sent again.

`FactoryController.applyCollected` (`web/bridge/factory_recovery.go`) has two failure
branches. Both call `factoryDecision`, which sets the state to `needs_input` whatever it was.

## Design

- **D1.** When the item is `stopping`, a collection that fails still leaves the step
  `uncertain` and still journals `turn_collecting_failed`. It raises no decision and leaves the
  item `stopping`.
- **D2.** The ordinary stop path then finishes the stop, as it did for the second stop of
  `7e168346`: it observes the worker idle, parks it and settles the item.
- **D3.** In every other state nothing changes.

## Acceptance

- A stop during a collected turn ends `stopped`, with no decision raised on the way.
- A cancelled or failed collected turn on an item that is not stopping still asks, as today.
