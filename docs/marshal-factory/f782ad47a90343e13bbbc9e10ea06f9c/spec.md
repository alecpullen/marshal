# A resumed factory worker keeps its approved mode

A factory worker starts in the mode its item was approved with: an implementer
in Act, with Auto when the approval says so; a reviewer in Ask, with the
build-and-test grant. The mode is sent once, with `session/new`. When a parked
worker is brought back, its session is loaded with its model route and without
its mode, and nothing stores the mode, so the session takes the configured
default: Act, no Auto.

On 26 December 2026 a Claude implementer, on an item approved with Auto, had lost
it by its second round. It stopped twice to ask a person about a command, once
for 30 minutes. An item approved without Auto does not notice, because the
default is the same. A reviewer that is brought back would get Act, which lets
it edit.

The model route was lost the same way once, and is now sent with every load
(`factoryRestoreRoute`). This does the same for the mode.

## What changes

- **M1.** A factory worker's session is loaded in the mode its item's latest
  approval gives its role: for an implementer, Act, and Auto as approved; for a
  reviewer, Ask, no Auto, and the build-and-test grant.
- **M2.** The mode is set before the session can run a turn. If it cannot be
  set, the load fails and the worker does not run.
- **M3.** The same holds when a worker's agent process restarts and its session
  is resumed.
- **M4.** A session that is still running keeps the mode it has: a load that
  adopts it changes nothing.
- **M5.** Any other session, a person's agent or a thread included, is loaded as
  before.

## What a person sees

An item approved with Auto runs every round with Auto, not only the first. As in
the first round, Auto answers a worker's requests itself, those outside its
workspace included.

## Not in scope

- Whether Auto should allow work outside a factory worker's workspace.
- Keeping the mode of a session that is not a factory worker's.
