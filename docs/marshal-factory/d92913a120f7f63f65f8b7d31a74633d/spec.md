# Factory stop settles: a stopped item does not wait for a restart to finish stopping

## Problem

On 2026-12-22 the Studio redesign R2 item (`72d64be1`) was stopped at 14:25:23Z while the factory was
collecting a turn carried across a daemon restart. The turn was cancelled and nothing ran after it. The item
still said "stopping" 21 minutes later, and settled only when someone sent a manual `reconcile`.

`applyCollected` rightly leaves the step `uncertain` when a stop cancels the turn it is collecting
(factory-stop-survives-collection). `FactoryController.reconcile` then knows how to finish: it sees the worker
idle and records `stop_observed_idle`. But the scheduler skips every item with an uncertain step, and
`reconcile` runs only at daemon start, from a person's `reconcile`, and from `stop_worker`. The test for that
feature calls `reconcile` itself, so it did not show the gap.

## Design

- **D1.** Each scheduler pass settles a stopping item whose last step is an uncertain worker turn, once its
  workers are observed idle. It uses the proof `reconcile` already uses.
- **D2.** Without that proof the item is left exactly as it is, and is looked at again on the next pass. No
  event is journalled and no decision is raised.
- **D3.** One item's failed observation does not hold up the others.

## Non-goals

Changing what counts as idle, and settling uncertain steps on items that are not stopping.

## Acceptance

- An item stopped during a collection ends `stopped` by passes alone, with no command and no restart.
- While its worker is still busy, it stays `stopping` and its version does not change.
