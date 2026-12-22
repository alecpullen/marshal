# Factory unpublished round: a finished implement is always published

## Problem

On 2026-12-21, the store hot-set item (029fee61, PR #674) completed its
implement turn at 19:58Z with head `b433ae7ed`, but it was never published.
For an hour the item sat in `checking`, waiting for CI on a commit the remote
didn't have. The PR stayed at the seed commit `0d4d59f21`.

The sequence:

1. **A recovery decision went up.** At 19:15, a reconcile, run while the
   implementer was blocked on a mid-turn question (see
   `factory-worker-questions`), raised a `recovery` decision. The item went to
   `recovering`.
2. **The turn finished, but the decision stayed.** At 19:58 the turn ended
   and the implement effect was collected as `completed` with a complete
   report. The `recovery` decision was not cleared, although it had been
   only about that effect's outcome.
3. **The worker was parked with nowhere to go.** Because a decision was
   present, `parkWaiting` (`factory_controller.go`) parked the idle
   implementer. Its `ResumeTo` came from `factoryResumeTo`, which gave ""
   (`parked_waiting` with an empty message).
4. **The factory waited on CI for an unpublished head.** A reconcile cleared
   the decision. The derivation's `park` case then treated an implementer park
   with an empty `ResumeTo` as a post-publish park, and waited on the round's
   checks. The round's head had never been published.

I moved it on by hand with a fast-forward push of `b433ae7ed`, which the
factory adopted.

## Design

- **D1 — collecting an effect clears its recovery decision.** When
  `collectWorkerEffect`, `recoveryOutcome` or any completion path settles the
  effect that a `recovery` decision was raised for, and nothing else is
  uncertain, the decision is cleared in the same update. The item takes the
  state its next step runs in, as `factoryStateAfterRecovery` does.
- **D2 — a park never skips a publish.** `factoryResumeTo`, and the `park`
  derivation, treat an implementer round whose head isn't the delivery PR's
  head (and doesn't descend from the remote branch's head) as unpublished.
  Such a round resumes into `publish`, never into a CI wait.
- **D3 — never wait for CI on an unpublished head.** In the post-publish rule
  (waiting on `factoryRoundCIState`), when the round's `HeadSHA` differs from
  the last PR's `HeadSHA` and no adoption names it, the next step is
  `publish`, with a `round_unpublished` event. This is a safety net for any
  other route into the same state.

## Acceptance

- A test replays 029fee61's sequence: a recovery decision, then the implement
  collected complete, then a pass. It reaches a `publish` effect for
  `b433…`, with no park and no CI wait.
- A park whose round is unpublished derives `publish` after its decision
  clears.
- A round whose head equals the PR head still waits on checks, as it does
  today.
