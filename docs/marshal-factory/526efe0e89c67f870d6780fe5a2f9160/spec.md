# A pull request merged as soon as it is ready closes its item

Status: draft for review, 2026-12-23.

## Problem

The factory takes a pull request out of draft with a `set_ready` step, and records the item as `ready` on a later pass.
A merge in between is judged as one that interrupted a run (`factoryRunGoing`), so the item asks what the run does
next, although nothing was left to do. On 2026-12-23 item `3b1be1db` completed `set_ready` at 05:20:14Z, #731 was
merged at that head within seconds, and at 05:20:42Z it raised `delivery_decision`. A person who merges promptly gets
a question about finished work.

## Decisions

- **D1.** When the item's last step is a completed `set_ready`, and the merged pull request's head is the head that step
  was for, the item closes as one that was already `ready` does. No question is asked.
- **D2.** Any later step, any step in flight, an open decision, or a different merged head leaves today's rule: ask.
- **D3.** An item that already asks is not changed by itself. Its person may have work in mind.

## Non-goals

Merging a pull request that is still a draft. That still asks, because the factory had not said it was finished.
