# A repair that changes nothing does not spend the item's rounds

## The problem

A pull request on a Forgejo repository had one failed check. The implementer ran
that check's tests, saw them pass, changed nothing, and asked for the check to be
run again. The factory answered "run it again" but had no way to do so on
Forgejo, so it opened another repair round for the same failure. Three rounds ran
on the same commit, and the item stopped with "implementation round allowance
exhausted". The person could not tell from that what had gone wrong.

Two rules cause it:

- "The repair changed nothing" stops an item only when a review sent it back. When
  only a check failed, the item goes round again until its rounds are spent.
- A failed check can be run again on GitHub. Forgejo and Gitea offer no API for
  it, so there the factory never finds out whether the failure was a one-off.

## What changes

**R1. One more run before giving up.** When a repair round leaves the files exactly
as they were and a check still fails, the factory runs the checks once more on a
forge that has no way to re-run them. It pushes an empty commit to the item's own
branch. The files do not change, so a review that was already given still counts.

**R2. Passed means carry on.** If the checks pass on that run, the item continues
as it would have: ready when its review is clean, reviewed when it has no review.

**R3. Failed again means stop and say so.** If a check fails again and the repair
changed nothing, the item stops at once with "A repair attempt changed nothing".
The reason names the failed checks and links to them. No more rounds are spent.
This applies on every forge.

**R4. Once per round.** The factory asks for one such run in a round, however many
checks failed. A restart in the middle never pushes a second commit.

**R5. A person's rounds are respected.** When a person grants more rounds, the next
round runs. It is not stopped by the unchanged rounds before the grant.

**R6. Jobs that never finish do not block it.** The run does not wait for other
checks to finish, because some jobs stay pending for as long as the pull request is
open.

## What stays the same

- GitHub keeps its own ways of running a check again.
- The first failure of a check still goes to the implementer without an extra run.
  An extra run for every failure would double the work of a self-hosted runner.
- A failure the target branch also has still waits on that branch.
- A failure that ran against an older target on GitHub still costs no round.

## Not included

- Reading the job log from Forgejo. It offers no API for it.
- Changing how many rounds an item is allowed.
- New screens or wire fields. The Studio already shows this stop and its reason.
