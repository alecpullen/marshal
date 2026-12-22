# Factory delegated recovery: an uncertain delegated turn with a dead worker can settle

## Problem

On 2026-12-21, f84a080e ("Factory self-resolving stops", PR 670) got stuck
after a daemon restart and could not be moved by any command. Its last effect:

- a `review` with `status: "uncertain"`;
- `delegated.state: "uncertain"`: the reviewer had handed work to three
  subagents, and a MiniMax stream stall had already made the continuation
  uncertain;
- reviewer worker `6d18ed289956142e`, with no live runtime.

None of the controls worked:

- `reconcile` changed nothing.
- `recover` with `confirmPreviousWorkerStopped: true` changed nothing.
- `stop_worker` was refused: "no runtime is live for the item's workers;
  confirm the worker stopped instead".
- `retry` was refused: "the review step … is uncertain, so its outcome is not
  settled".

## Cause

In `reconcile` (`web/bridge/factory_recovery.go`), an effect with `Delegated`
set goes to `reconcileDelegated` before the attestation branch. Other paths
don't apply to it either:

- **Restart recovery skips it.** `factoryRestartCasualty` (`factory_restart_proof.go`)
  declines every delegated effect, so the factory's own restart recovery never
  applies.
- **`reconcileDelegated` gives up silently.** For state
  `dispatched`/`uncertain`, it tries the continuation evidence, then
  `collectWorkerEffect`, which needs a live runtime. Then
  `if d.State == factoryDelegatedUncertain { return item, nil }` returns
  without journalling anything.
- **The confirmation is never consulted.** The person's
  `confirmPreviousWorkerStopped` (`attest`) is never passed to
  `reconcileDelegated`, so it can't settle the effect.

The item is a dead end: the only remaining move is stopping it.

## Design

- **D1 — attestation reaches delegated effects.** `reconcile` passes `attest`
  and `reason` into `reconcileDelegated`. When the continuation can't be
  proven or collected, the following must all hold:
  - `attest` is set;
  - `factoryWorkerAttestationRefusal(item, w, obs, reason)` returns "", for the
    delegated worker `d.WorkerID` (falling back to the effect's worker). That
    means the reason names the worker and no runtime is live;
  - every child in `d.ChildIDs` is settled (`factoryDelegatedSettled(d, obs)`),
    or the worker's runtime is absent, in which case its children can't be
    running.

  Then the effect settles the same way a non-delegated attestation does:
  - it completes with `Outcome{Error: "operator attested previous worker
    stopped: <id>; <reason>", Confirmed: false}`;
  - `Delegated.State` becomes `factoryDelegatedSettled`, or an equivalent
    terminal state if none exists (add `"abandoned"`);
  - an `operator_attestation` event is recorded and the recovery decision
    cleared;
  - the item gets the same follow-up as the existing attested path, sharing
    that code, so a review simply runs again.
- **D2 — restart recovery for delegated reviews.** A `review` (or `describe`)
  whose delegated worker is in `obs.AbsentWorkers`, whose `BootID` is from an
  earlier boot, and whose continuation is not dispatched or running, is a
  restart casualty. It is re-prepared like a non-delegated review: a review
  changes nothing, so running it again is safe. `implement` stays as it is
  today: delegated implementer work still needs a person, because children may
  have written files.
- **D3 — no silent returns.** The `return item, nil` for
  `factoryDelegatedUncertain` journals at most one
  `continuation_uncertain` event per boot. The event says why, for example
  "worker runtime gone; confirm the worker stopped to settle", so the timeline
  and the decision card tell the person what to do. The event repeats only if
  the reason changes.

## Non-goals

- Changing how live continuations are collected.
- Changing delegated `implement` recovery beyond D1.

## Acceptance

- A test journal reproducing f84a080e's shape settles under
  `recover{confirmPreviousWorkerStopped}` and returns to `reviewing`, with
  the review prepared again.
- The same journal after a simulated restart, with the worker absent, settles
  with no person involved (D2).
- A delegated implement with a live child, or a live runtime, is still
  refused.
