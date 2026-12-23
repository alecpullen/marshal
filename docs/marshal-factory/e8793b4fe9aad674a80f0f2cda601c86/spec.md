# A pull request answers for the defects it introduces

## What happened

Pull request #734 (2026-12-23) changed `ownerUnnamed` in
`app/lib/src/model/factory_hold.dart` so that a hold owned by the factory no longer
counts as unnamed. `holderWords`, a few lines below, then reads `owner.name!`, and
the factory has no name. Showing such a hold would crash.

The second review found it as a should-fix. The pull request had introduced it, but
the latest repair had not touched that line. The review rules say that a finding in
code the repair did not touch is "outside the repair", so the reviewer marked it
`outsideRepair`. Such a should-fix goes to the project backlog and does not send the
change back. The third review found it again and marked it the same way, and the item
went ready with a known defect of its own.

No request can create a factory-owned hold today, so nothing broke.

## Decisions

- **D1.** On a repeat review, a should-fix finding is outside the repair only when it
  is not a defect that the item's change introduced. A defect is wrong behaviour: a
  crash, a wrong result, lost data, or a broken promise of the plan or the spec.
- **D2.** Everything else keeps today's rule. A problem that was there before the item's
  change, and a remark on structure, naming, wording or test coverage in code the
  repair did not touch, still go to the backlog. This is what stops a review from
  finding new things to polish in every round.
- **D3.** The reviewer decides, and says in the finding's body that the item's change
  introduced the defect. The bridge cannot tell from paths and lines: in #734 the line
  that crashes is not in the diff.
- **D4.** The step that turns a review into a report copies the reviewer's answer. It
  no longer works the label out for itself from which code the repair touched.
- **D5.** The range a repeat review reads does not change. It is not asked to audit the
  whole change again.
- **D6.** The Studio says "the factory" for a hold the factory owns, as the bridge does.

## Not in scope

Reviews already recorded, the severity rules, the first review of an approval, and
the limit on reviews that do not converge.

## Acceptance

1. A repeat review with a should-fix finding that is not marked `outsideRepair` sends
   the item back, as today, and its prompt says a defect the change introduced is not
   to be marked.
2. A repeat review whose only findings are marked `outsideRepair` still clears.
3. A hold owned by the factory reads "Held by the factory" and does not throw.
