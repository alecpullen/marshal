# Skip the review when everything passes

## Why

Every work item gets a review before it can be ready. Some work does not need one: an acceptance run
that follows its plan step by step and is judged by its own checks. Today a person can only wait for
the review, and pay for it.

## What a person sees

A work item's page has a **Review** part from the moment the plan is a draft until the item is ready.
It holds one switch, *Skip the review if everything passes*, off by default. The same switch is on the
card that asks to approve the plan.

Under the switch the page says what has to be true, and lists the plan's own test commands when the
project has no automatic checks, so the person sees what the factory will run before choosing.

When the review is skipped, the round says "Not reviewed, by your choice: every step done, only
planned files changed, checks passed." The pull request says the same in a *Review* section. When the
review runs anyway, the page and the item's history say why, for example "Reviewed anyway:
`app/main.py` is not named in the plan."

## Rules

**R1. Always is the default.** An item nobody changed behaves exactly as it does now.

**R2. Only a person chooses.** The choice is a command from the Studio. An MCP client or an agent's
session is refused. A plan may suggest it with a line `**Review:** skip if everything passes` before
its first task; the page shows "The plan suggests this" and changes nothing.

**R3. The choice belongs to the item.** It can be turned on or off at any time before the item is
ready. It survives a plan change, a retry and a restack. The conditions are always worked out against
the plan in force.

**R4. All of these must hold, on the exact head that would become ready:**

1. No round of the item has had a review. Once a review has run, later rounds are reviewed too, because
   its findings need an answer.
2. The plan has numbered steps, and every one is done.
3. Every changed file is named in a step's **Files** line or in the item's declared paths.
4. The builder left nothing for a person and reported no difference from the plan. A report that does
   not say counts as a difference.
5. The required checks pass, and the factory saw a check pass itself: an automatic check on that head,
   the project's check before a push, or the plan's own test commands (R5).
6. The branch does not conflict with its target.

If any fails, the normal review runs. Nothing stops and nobody is asked.

**R5. The plan's own test commands.** When a project has no required checks and no check before a push,
the factory runs the commands in the steps' **Verify** lines, in the item's checkout, just before it
pushes. They run the way a project's own check runs: a program and its arguments, never a shell. A
command that needs a shell is listed as "cannot run by itself", and then R4.5 fails. A failing command
does not stop the push; it means a review.

**R6. A new head is judged again.** A restack that replays the same patches keeps the list of changed
files but not the test result, so it needs an automatic check or a review.

**R7. Waiting.** With the switch on, a review that would have started beside the checks waits for them,
but only while the other conditions hold.

## Out of scope

- A project-wide default, and choosing it for several drafts at once.
- Skipping the required checks, or the person's own merge.
- Merging without a person.
