# Factory finding dialogue — spec

## Problem

When a repair round answers review findings, the implementer's report says what
it changed in prose, and the next review records `findingAnswers` (id and
`fixed` bool, `contract.FindingAnswer`) on its own judgement. Neither side sees
the other's reasoning. On #637 the implementer twice treated the overlap
finding as fixed and the reviewer twice re-raised it, and that loop is what
triggered `not_converging`. An implementer that thinks a finding is wrong has
no way to say so except changing code anyway.

## Requirements

- R1 The implementer's repair report answers every required finding it was given
  (`factoryRepairFindingsSection`): `fixed` (with where: commit or path:line),
  `disputed` (with a reason) or `deferred` (with a reason, should-fix only).
  Report synthesis (`factory_synthesize.go`) structures these as
  `findingResponses` on the implement report (an additive field). A missing
  answer is recorded as `unanswered`; it is not an error.
- R2 The next review prompt shows each earlier finding with the implementer's
  response and asks the reviewer to accept or reject each one with a reason.
  The review report's `findingAnswers` gains an optional `verdict`
  (`accepted`|`rejected`) and `reason`, both additive. An existing `fixed` bool
  is kept and derived for old readers.
- R3 A finding disputed by the implementer and rejected by the reviewer twice
  stops the factory for a person as a new decision kind, `finding_dispute`. It
  shows the finding and both sides' latest reasons, with three choices:
  - side with the implementer: the finding is waived for this approval and the
    reviewer is told so;
  - side with the reviewer: one more round, carrying the reviewer's reason as
    the retry brief;
  - stop.
  It replaces `not_converging` when the repeat is a dispute, not a failed fix.
- R4 A finding the reviewer accepts as disputed or deferred no longer sends the
  change back; a deferred should-fix goes to the backlog the way repeat-review
  should-fixes do today.
- R5 Journals replay unchanged. Contract additions are optional and regenerated
  in Dart.

## Acceptance

- Synthesis extracts responses from a plain-markdown repair report, covering
  each status and a missing one.
- The review prompt includes the responses; the review report's verdicts are
  parsed; `fixed` is derived.
- Two dispute and reject cycles raise `finding_dispute`; each choice does what
  it says; `not_converging` no longer fires for that case.
- The Studio shows the dispute choice using `AskCard` (kit), with states
  registered.
