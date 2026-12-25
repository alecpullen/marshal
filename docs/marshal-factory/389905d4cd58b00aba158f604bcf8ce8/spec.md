# Checks that wait for a person

A check can finish its own work and then wait for a person: Argos reports `Approval within Argos` as failed, with the
description "328 added — waiting for your decision", until somebody accepts the pictures. The factory reads that as broken
code. On 25 December 2026 one item was sent back three times over it after its real findings were fixed, used its five
rounds and stopped, while the only thing owed was the person's approval.

The same repository showed a second trap. A job that runs only when a pull request closes reported `pending` for as long as
the pull request was open. The factory waits for every check, so the item could not have become ready even once approved.

## Decisions

**W1. A check that waits for a person is not a failure.** A commit status that has not passed, and whose description says a
person has to decide, is kept as pending and carries that description. It opens no repair round, is never re-run, and is
never read as the target branch's failure.

**W2. How it is recognised.** By the status's own description, ignoring case, containing one of: "waiting for your
decision", "waiting for your approval", "waiting for approval", "awaiting approval". The list is one variable in the bridge.
Any other description on a failed status is a failure as today, so a rejected build still opens a repair round.

**W3. The item waits on the person.** When everything else on the head has passed and nothing is running, the item's status
says it waits on a person, names the check, and carries its description and link. A check that is still running comes first:
the item waits on checks until it finishes.

**W4. It carries on by itself.** The factory keeps reading the checks. When the person approves, the item moves to its next
step with no press in Marshal.

**W5. The Studio says so.** The item is under *Needs you* in Work and in Now, with "Waiting for you: Approval within Argos".
Its page shows the check, what it says, and its link with *Copy link*.

**W6. An optional check that never finishes stops holding an item.** Where the plan names expected checks, a check outside
that list that has been pending for over an hour no longer holds the item. An expected check always holds it, and an
optional check that fails still counts as a failure.

## Not in this change

A setting for the wording, opening the link from Marshal, approving in Argos from Marshal, check runs (as opposed to commit
statuses), and restarting items that already stopped: those take one *Retry*.
