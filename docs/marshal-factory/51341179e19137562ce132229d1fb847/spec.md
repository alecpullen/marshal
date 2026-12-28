# An item nothing will move says so

**Factory key:** `factory-stalled-items`

## Problem

The scheduler reads each running item every few seconds and derives its next step. When it derives none, it leaves the item alone, because the item is normally waiting for something. When the item is waiting for something that can never come, it stays that way for good and nobody is told. On 28 December a paused item was resumed into a round with no pushed commit. It sat in *checking*, waiting for checks on nothing, until a person asked why it was not moving. That case is fixed, but the next one would look the same.

The bridge already counts one form of this (`idleItems` in the factory's health), but no screen reads the number.

## Behaviour

- **R1.** An item is **stalled** when, on every pass for the whole patience, all of these hold:
  - it is running, holds no decision, and is not on hold or ready;
  - none of its steps is in progress or prepared;
  - the forge was read without an error;
  - the scheduler derived no step and changed nothing;
  - the queue gives no reason for the wait: no need, partner, target branch, provider, model pool, disk space, agent slot, host or lane;
  - no person and no check is awaited. An item whose newest round has no pushed commit is awaiting no check, because none can run.
- **R2.** The patience is 30 minutes plus the item's own check wait (`ciWaitSeconds`). The waits the factory ends by itself, such as a re-run or a fresh run that was asked for, end within the check wait.
- **R3.** Any change to the item starts the patience again. So does a gap of more than ten minutes in the passes, such as a pause of the factory or a restart.
- **R4.** A stalled item stops with a decision of the kind `stalled`. The reason says what the factory saw and for how long. It appears where every other decision does: *Needs you*, the item's page, the phone notification and the timeline.
- **R5.** *Check again* clears the decision and lets the scheduler look again. *Retry* and *Pause* work as they do for any other stop, and closing follows a pause. If nothing changed, the item stops again after the same patience.
- **R6.** An item waiting for slow checks is never stalled. A long wait for checks stays a note in the item's history, as it is now.

## Not in scope

- Repairing the cause. The decision makes the fault visible; each cause is fixed on its own.
- Checks that never start, and checks waiting for a person, which already have their own rules.
