# Checks the forge cannot report

## Why

On 27 December 2026 two work items for a Forgejo project were approved with five required checks named as GitHub check
runs. Forgejo has no check runs: it reports commit statuses only. The factory waited for five checks that could never
arrive, said "required checks are still pending", and would have waited for good. Both items were already reviewed, one
with two problems to repair, and nothing on their pages said what was wrong. There was no way to change the list on an
approved item.

## Decisions

**F1. Refused before approval.** A plan that names a required check its forge can never report is refused when it is
approved, submitted for approval or made ready from a thread. The refusal names the checks and says what to do: name
the commit status, or say the repository requires none.

**F2. An approved item asks.** When a required check on an item's head is of a kind the forge does not have, the item stops
waiting and asks a person. The question names the checks and offers two choices: *Go on without these checks*, which is
recommended, and *Stop*.

**F3. The answer is kept on the item.** Going on removes those checks from what this item requires, for all its rounds. If
none is left, the item requires no automatic check. The approved plan does not change, so a review already made still
counts. Every other check still has to pass, and a check that fails is still a failure.

**F4. Only a person answers it.** The factory never takes the recommendation itself.

**F5. The page says it plainly.** While the question is open the item says it needs a person, never that checks are pending.

## Not in this change

A check of the right kind that never runs, for example because the workflow file is in a folder this forge ignores. The
factory cannot tell that from a slow one. Changing a project's list of checks after approval in any other way.
