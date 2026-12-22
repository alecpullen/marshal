# Factory publish never rewinds a branch

## Problem

On 2026-12-21 at 18:05:51Z, the factory's publish for ML-04 (7ec559e8,
PR #665) force-pushed `8e6aacd2c` over the PR head `806916532`. That rewound
the branch by two merges of `main` (`1d2909daf`, `806916532`).

- **How the merges got there.** They had been pushed outside the factory, and
  the factory adopted them (`pr_head_adopted`). Three seconds before the
  publish, `round_head_realigned` moved the round onto `806916532`.
- **Why the old head was pushed.** The implementer's checkout never received
  the adopted commits: its round 6 made no commit, because it only had to
  refresh the description. So the publish pushed the checkout's stale head.
- **Why it was force-pushed.** In `pushRefAt` (`web/bridge/factory_git.go`), a
  head that does not descend from the expected remote is upgraded to a leased
  force push. That rule exists for an implementer that rewrote its own history
  (a restack). It also passes a head that is a strict *ancestor* of the
  remote. That push only throws commits away.

The lease didn't help: it only proves that the remote was the expected head,
and here it was.

## Design

- **D1 — refuse a rewind.** In `pushRefAt`, before any push: if
  `head != remote` and `head` is an ancestor of `remote`
  (`merge-base --is-ancestor head remote`), refuse with
  `errFactoryPublishRewind`. The error is "the checkout stands on <head>, an
  ancestor of the delivery branch's <remote>; publishing it would discard
  <n> commits". That is a definite outcome, not an uncertain one. A head that
  diverges from the remote (neither descends) still goes through the existing
  lease rule.
- **D2 — fetch the adopted head before a round.** When a worker's round starts
  (resume or implement dispatch) and the item's adopted head (the PR's
  `HeadSHA` after `factoryHeadAdopted`/`factoryRealignAdoptedRound`) is ahead
  of the worker's checkout head, the factory fast-forwards the checkout first:
  `fetch origin <branch>`, then `merge --ff-only <adopted>`. This only happens
  when the checkout is clean and its head is an ancestor of the adopted head.
  Otherwise the round's prompt says that the branch moved to `<adopted>` and
  asks the implementer to merge it.
- **D3 — a refused rewind is repaired, not stopped.** A publish refused by D1
  settles with a `publish_rewind_refused` event. The item goes back to the
  implementer, and the prompt section names both heads and asks it to
  fast-forward or merge the delivery branch before finishing. This uses one
  round, and the convergence count doesn't count it.

## Non-goals

- Changing the leased push for restacks: a diverged head stays leased.
- Re-pushing heads lost before this fix. ML-04's two merges were only of
  `main`, and its next restack merges `main` again.

## Acceptance

- A test repo where the remote is `A→B→C` and the checkout is at `A`. Publish
  is refused with `errFactoryPublishRewind`, and the remote is still at `C`.
- The same repo with the checkout at a commit diverged from `C`: the existing
  leased push still happens.
- An item whose head was adopted ahead of the implementer's checkout: the next
  resume fast-forwards the checkout, and the publish pushes nothing or a
  descendant.
