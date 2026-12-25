# Checks that never run

A repository can have a job that runs only when a pull request closes. Forgejo reports that job as `pending` for as long as
the pull request is open. The factory waits for every check, so each push of each work item waits an hour before the rule
W6 of "Checks that wait for a person" lets it go. On NearArc, "Delete preview Worker" was pending in all twelve recorded
rounds of three items on 25 December 2026. While an item waits this way its page says the scheduler "is about to derive
this item's next step", which is untrue, and the factory saves the whole item again every few seconds.

A check the item's plan expects is never affected by anything here. Neither is a check that waits for a person, and a
check that fails is a failure whatever is written below.

## Decisions

**N1. The factory learns.** A check the plan does not expect is not waited for when this repository's own record shows it
does not report: on at least three different commits it stayed pending for ten minutes or more after it was created, while
every other check of the same workflow run had finished, and in the last 30 days it has not finished on any commit. The
moment it finishes anywhere, it is waited for again.

**N2. Only with a list.** N1 applies only where the plan names expected checks. Where it names none, every check counts.

**N3. A person can say so.** While such a check is all an item waits for, the item says "Waiting for <check>, which this
project doesn't require", and offers **Don't wait for this check**. That adds the check to the project's settings, for every
item, now and later.

**N4. It can be undone.** The project's Defaults tab lists the checks it doesn't wait for, each with *Remove*.

**N5. The hour stays** for a check neither N1 nor N3 covers.

**N6. A wait is called a wait.** An item with a check still running waits on checks. It never says the scheduler is about to
act.

**N7. An unchanged reading is not saved.** Reading the same checks again, with nothing different but the time, writes
nothing.

## Not in this change

Reading workflow files to guess which jobs will run. Their conditions can be written in many ways, and a wrong guess would
skip a real check. Check runs, as opposed to commit statuses: the forge does not say when one was created.
