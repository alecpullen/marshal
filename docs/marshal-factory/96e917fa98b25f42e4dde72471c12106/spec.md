# A factory builder that stops changing files is told to act

**Factory key** `factory-builder-nudge`

## What is wrong

A builder that goes 20 model steps without changing a file is meant to be told to make the next change, at most three times
a turn (`docs/agent-state-tail/`, D6). It has never happened in the factory. The nudge asks for the role "implementer", and a
factory builder is an ordinary session, whose role is "general". Every stored builder turn on this machine shows no nudge.

On 27 December one builder changed its last file at 08:41 and then read code for over two hours, about 145 steps, with
nothing to tell it to stop. No command was repeated and none failed, so the factory saw a healthy worker.

The check for edits made by a shell command also misses some. It compares `git status --porcelain`, which reads the same
after a second edit to a file that already differs. With the nudge working, that would tell a busy builder it had changed
nothing.

## What changes

- **N1.** The session a factory implement step runs on is nudged as an implementer is: after 20 steps with no changed file
  and no finished to-do, at most three times a turn.
- **N2.** Its subagents, reviewers, report writing and ordinary conversations are not.
- **N3.** The count does not grow while a subagent the builder started is running.
- **N4.** A shell command that changes the content of any file counts as a change, also when the file already differed, was
  untracked, or was committed in the same command.
- **N5.** The words also fit a builder that has finished editing and is only checking its work: finish with the report.

## Not here

Ending a turn whose nudges had no effect, showing it on the item's page, and changing the numbers 20 and 3.
