# Factory unsettled recovery: a refused restack and a turn with no new report

**Factory key** `factory-unsettled-recovery`

Two stops in the factory's recovery pass park an item on a question the
factory can answer itself. Both were reached in place of a person's interruption
and both left the item in `needs_input` on a `recovery` decision with no
admitted unstick path other than `stop_worker` and `retry`, which then derived
the same step that failed again.

## D1 — A restack refused on its own precondition is a definite outcome

`Restack` refuses, before it changes anything, when the implementer's checkout is
not clean on the item's own branch: `factory: restack requires clean owned
branch` (`web/bridge/factory_git.go`, `if branch != item.Branch || dirty`). The
refusal is journalled as an **uncertain** effect with a `recovery` event
carrying the refusal text, so:

- `reconcile` cannot settle it. Its proof helpers — `factoryRestackRefusedOnBase`
  (a base refusal plus a repair owed), `factoryRestackRefusedOffBase` (a clean
  checkout at the recorded head) and `factoryRestackDidNotRun` (a clean checkout
  at the PR head, or a dirty one on the item's own branch at that head with no
  rebase under way) — all read the *observation*. After an unpublished
  implementer round the checkout's head is not the PR's recorded head, so the
  proof fails and the pass answers "restack outcome or worker ownership
  unconfirmed" (`factory_recovery.go`, the `recovering` branch).
- `retry` refuses while the newest effect is `uncertain` ("check the item again
  before you retry it"), `factoryApplyCommandFrom`'s `retry` guard.
- `stop_worker` followed by `retry` clears the decision and re-dispatches the
  implementer, whose next round moves the checkout again and whose next restack
  refuses again.

The refusal text is already in the journal and `Restack` changes nothing before
it. It is a definite outcome, and the pass settles it as one: the effect is
completed with a **confirmed** error, the recovery decision is cleared, and the
item goes back to the step its derivation resumes (the implementer's round, which
commits or sets its own uncommitted work aside before the next restack).

## D2 — A turn collected with no new final report is not an invalid result

`resolveTurnReport` (`web/bridge/factory_synthesize.go`) rejects a turn whose
`FinalID` is empty or unchanged from the one the journal recorded, and one whose
`FinalMessage` is empty with no recent messages: `ErrFactoryInvalidResult: no new
final report in turn`. When a restart-collected turn is still running (the
collection begins while the live turn has produced nothing new), that error is
returned to `applyCollected` (`web/bridge/factory_recovery.go`), which:

- journals `turn_collecting_failed` with the error text,
- sets the effect `uncertain`, and
- raises a `recovery` decision with the same text.

`factoryCollectFailed` then sees the `turn_collecting_failed` event and will not
collect the same turn again, so the item is parked with a decision a retry
refuses (an uncertain effect) until a person stops the worker.

The collection has proved nothing: the turn has not reported yet. It is the same
state as a live turn the restart collected, whose effect is left `dispatched`
while the collection waits. The pass must leave the effect dispatched, journal no
`turn_collecting_failed`, raise no decision, and let the next pass (or the
worker's own turn end) collect again instead. Only a collection that proves the
turn has ended without a report is settled as a failure.

## Constraints

- Old journals stay byte-stable: no new stored field, no reordering of recorded
  history.
- `web/` stays standard library only; no wire change.
- The refusals and errors already journalled are unchanged in wording: the
  classification reads their text, it does not rewrite it.
- No new forge or provider call: both decisions are read from the journal and the
  observation the recovery pass already takes.
- `factoryRestackRefusedOnBase`, `factoryRestackRefusedOffBase` and
  `factoryRestackDidNotRun` keep their present meanings; the new rule is beside
  them.

## Not alongside

- `factory-stalled-worker` (`140afecead16291e18627b3491f8888b`): the provider
  stall retry path and the synthesis request.
- `factory-stale-review-settlement` (`8089b59c128f571b3cda0cf0e9dc8aa8`): the
  idle review on the wrong checkout.
- `factory-round-note-optional` (`5868c6deb89345ec7b7be993a75015c9`): the round
  note on a later implementer round.
- `studio-recovery-cause-copy` (`cc30b3e61ef18322c289dd1c0bc82c19`): the Studio's
  rendering of a recovery decision.
