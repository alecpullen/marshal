# Factory park busy: parking a worker too soon is tried again, not asked about

## Problem

On 2026-12-22 the shared build cache item (`7c1a4ceb`, #718) had a clean review and passing checks, and stopped
with a recovery question: "factory effect outcome uncertain: park: factory: turn is not confirmed idle".

The daemon had just been redeployed. The reviewer's turn ended at 22:59:59Z and was collected at 23:00:05Z, and the
factory parked the reviewer six seconds later. The bridge still held the worker's status as running, which it
trusts for 30 seconds, so the park was refused. A refused park has done nothing, but it was recorded as uncertain.
Twenty minutes later the worker was idle, and "Check again" still left the question open.

## Design

- **D1. A park refused because the worker is still busy did not run.** The step goes back to be tried on a later
  pass, with no question and no history entry for each try.
- **D2. It is not tried for ever.** Ten minutes after the step was created, a park that is still refused raises the
  recovery question as today.
- **D3. A park already recorded as uncertain settles once its worker is seen idle**: "Check again" and the start-up
  recovery put it back to be tried. This also frees items stuck before this change.
- **D4. A worker waiting on a question keeps today's path**, which names the question.

## Non-goals

Changing how long a cached status is trusted, and parks refused because ownership or the session does not match.

## Acceptance

- A park refused as busy and then allowed finishes with no decision ever raised.
- A worker that stays busy raises the question after ten minutes.
- "Check again" on an uncertain park with an idle worker clears the question, and the item carries on.
