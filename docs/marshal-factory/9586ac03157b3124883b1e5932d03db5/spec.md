# The forge catches up: a push the forge has not shown yet is not a change by someone else

## Problem

On 2026-12-26 "Studio: pages keep their shape while they load" (`0b664c9c`, PR #857) published its repair at
05:29:16Z. Ten seconds later it stopped for a person: "PR identity, branch, base, or remote head changed outside
factory ownership". Nobody had touched it. When it was read afterwards, the pull request's head, base and branch
all matched the journal.

The observation makes two reads: the branch's head with `git ls-remote`, and then the pull request from the
forge's API. Neither has to show a push the moment it lands. A read that still shows the old commit looks
exactly like somebody else's change, so the item stopped. The journal does not say which read was behind.

The stop is also hard to leave. *Adopt* is the recommended answer and is refused, because the pull request
already stands on the recorded head. *Reconcile* leaves the decision in place. Only *Retry* works. The item
waited 25 minutes.

## Design

- **D1.** When exactly one of the two reads shows the head the journal recorded, the forge disagrees with
  itself. The item waits and reads again, instead of stopping.
- **D2.** When both reads show the same other head, it waits only if the item's own publish or restack completed
  in the last two minutes. Later than that, two agreeing reads are a real change, as now.
- **D3.** The wait is bounded: ten minutes from when it was first seen. After that the item stops as it does now.
- **D4.** Everything else about the pull request must be the item's own: number, identity, branch, base branch
  and open state. Any other difference stops the item at once, as now. A head that is proven to have moved
  forward is still adopted at once.
- **D5.** While it waits, nothing is sent and nothing is derived from the old head's checks. A ready pull request
  is not returned to draft.
- **D6.** The wait is journalled once, with both heads. When the item does stop, the reason also names what
  differed, so the next one can be explained.

## Non-goals

Changing *Adopt*, *Reconcile* or *Retry*, how a head that moved forward is adopted, the rules for a moved base,
and any wire or Studio change.

## Acceptance

- A publish followed by a stale read of either kind carries on by itself, with no decision and no extra round.
- A foreign force-push still stops the item: at once when both reads show it and no publish is recent, and
  within ten minutes otherwise.
