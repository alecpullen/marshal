# Factory hold: one person or agent has this item

**Status:** approved 2026-12-22. The maintainer chose a firm lock over a warning.
**Written against** `main` at `f5dd05e20`.
**Builds on** `factory-pause-close` (PR #694), which changes the same command admission.

## Problem

Sometimes work on an item happens outside the factory: a person fixes the UI by hand, or another
agent finishes the branch. The factory has no way to be told so.

Two cases from 2026-12-22:

- **R4 to R7 of the Studio redesign** were to be built by outside agents. The only way to keep the
  factory off them was to make them need a draft called "HOLD, do not approve". It was approved. R4
  and R7 then asked "drop the need or stop this item", and either answer that looks helpful would
  have started the work.
- **R3 (PR #682)** was being finished by an outside agent on the factory's own branch. Nothing kept
  the factory's worker off that branch except one unanswered question.

A small team will share one factory. Then the person who presses Retry is not the person who knows.

## What a hold is

A hold says: **someone else has this item.** It has an owner, a reason and usually an end time. While
it stands, the factory starts nothing on the item, and nobody but the owner can act on it.

| | Pause | Hold | Close |
|---|---|---|---|
| Says | Not now | Someone has this | This is finished |
| Owner | None | A person or an agent | None |
| Who may act | Anyone | The owner, or whoever takes it over | Nobody |
| The branch | Untouched | May be changed by the owner | Kept |

## Design

### Taking a hold

- **D1. From where.** Any item that is not closed or discarded can be held: a draft, queued, waiting
  on a person, paused, ready, or running.
- **D2. A running item finishes its step first.** The hold is recorded at once as *taking effect*, and
  nothing new is prepared. When the step ends, or the owner chooses *Stop the step now*, the workers
  are parked and the hold is in force. The owner is told not to push until then.
- **D3. What it records.** The owner, the reason (required), when it began, an optional end time, and
  the head commit of the branch at that moment.
- **D4. What the owner gets.** The branch name, its head, its base, the pull request, and one line on
  how to check it out. An agent gets the same as data.

### While it stands

- **D5. The factory does nothing to the item.** No worker, publish, update from main, draft or ready
  change, reminder, or automatic retry. It keeps reading the pull request, so checks and pushes stay
  visible, and a merge or close on the forge still closes the item and ends the hold.
- **D6. Others cannot act.** Every command that changes the item is refused in the bridge, for the
  Studio, the API, MCP and Marshal alike: "Sam holds this item: finishing the UI by hand. Take it over
  to act on it." Reading, commenting and changing its priority stay open to all.
- **D7. The owner can act.** The owner may answer, merge, close, edit the plan or release. *Retry* and
  anything else that would start the factory asks to release the hold first.
- **D8. It is one kind of wait.** A held item is not in *Needs you* for other people. The Floor groups
  it under *Held*, with the owner and how long. Its open questions stay on its page.
- **D9. Items that need it wait,** and say "Waiting for <title>, held by Sam". A hold never fails a
  need or raises a question on a dependent.

### Ending a hold

- **D10. Release.** The owner says which of two things is true:
  - *Hand it back to the factory:* it carries on from what is on the branch.
  - *It is finished:* the factory checks and reviews it as finished work, with no more implementing
    unless the review finds something.
- **D11. The branch is read before anything runs.** On release the factory compares the branch with the
  head it recorded:
  - *unchanged:* the item goes on from where it was;
  - *moved forward:* the new head is adopted, the worker's own checkout is brought up to it, and it
    goes through checks and a review like any round. The commits are attributed to the owner;
  - *rewritten or missing:* the factory asks, and shows both heads. It never overwrites the branch.
- **D12. Take over.** Anyone who may act on the project can take a hold over. They confirm, see who
  holds it, why and when the branch last moved, and give a reason. The hold passes to them. The
  previous owner is notified, and both names stay in the history.
- **D13. An end time asks; it never restarts work.** When it passes, the hold stays in force and the
  owner is asked to extend it, release it or let it go. After a further day anyone may release it
  without the take-over step.
- **D14. An agent's hold always has an end time,** at most 24 hours, which it can extend while it is
  working. A person may set none, and is reminded after 3 days without a push.

### Who the owner is

- **D15. The owner is the request's actor,** which the bridge already works out (`web/bridge`,
  who-did-what D1 to D3): a person the proxy named, an MCP client, a session, or the machine's owner on
  the daemon's socket. An agent's hold also names the person it acts for, when that is known.
- **D16. Without names, a hold still works against the factory.** Where people are not identified,
  everyone on the web is the same unnamed caller. A hold still stops the factory and every agent, but
  the Studio cannot tell its owner from anyone else. So it asks everyone to confirm before acting, and
  says how to turn names on.
- **D17. It is a lock against accidents, not a permission.** An actor is attribution and never
  authority, and this does not change that. Someone who can take over an item can act on it. Anyone who
  can push to the repository still can: the factory notices, and does not prevent it.

### Surfaces

- **D18. Studio.** *Hold…* in an item's overflow menu and the row's menu. The item page leads with who
  has it, why, since when, and what has been pushed since. Disabled actions say why. *Take over* and
  *Release* sit there. Several items can be held in one action, as R4 to R7 would have been.
- **D19. Agents.** `factory_act` gains `hold`, `extend_hold`, `release_hold` and `take_over`. Taking
  over from a person always needs that agent's own person to confirm it.
- **D20. Marshal** may suggest a hold and may release its own. It never takes one over.
- **D21. Everything is in the history and the audit log,** with names and reasons.

## Turning names on for a team

This exists today and is off by default. With the web listener on a loopback port, a name header cannot
be trusted, so web requests are recorded as "unidentified". `docs/DEPLOYMENT.md` gives the setup for
Tailscale: serve the Studio from a unix socket, and name Tailscale's user header in `[daemon]`. It is a
configuration change with no code. The Studio should prompt for it when a second person appears.

One gap to close with this work: an MCP client is known by its token's name, not by the person using it.
Each teammate should have a token of their own, and the client list should show whose it is.

## Out of scope

- Roles and permissions: who may approve, merge or take over.
- Stopping pushes on the forge, and locking files.
- Holding a whole project. *Pause the factory* does that.

## Acceptance

1. Holding a queued item keeps it queued when its needs are met, through a daemon restart.
2. A retry by another person, through the Studio, the API or MCP, is refused and names the owner.
3. An owner pushes two commits and releases. The factory adopts them, reviews them, and its worker's next
   change is built on them.
4. A rewritten branch raises a question and is not overwritten.
5. An agent that crashes leaves a hold that asks its person after the end time, and starts nothing.
6. A dependent of a held item waits, and says who has it.
7. Taking over tells the previous owner, and both names are in the history.
8. With names off, the factory still leaves a held item alone.

## Decided

1. Anyone who can act on the project may take a hold over, after confirming. The previous owner is told.
2. The owner may merge a held item without releasing it first.
3. One day after its end time, anyone may release a forgotten hold.

## Delivery

- **H1** (`plans/…-h1-lock-plan.md`): the record, the gates and who may act. Built by the factory.
- **H2** (`plans/…-h2-handback-plan.md`): release, end times and notices. Built by the factory.
- **H3**: the Studio's screens (D18), built in its own pull request once H1's types are on main.
