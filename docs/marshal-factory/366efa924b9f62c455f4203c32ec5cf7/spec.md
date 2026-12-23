# A need conflict that ends restacks an item already under way

## Problem

On 2026-12-23, "Model and effort menus for Marshal's own conversations" (1ebf7d92,
PR #750) finished its first implement turn at 10:51Z with head `d433e096f`. One of its
needs had merged meanwhile, so a restack came before the publish. The new base could not
be made, because the merged need and the other one conflicted. The item waited, as it
should (`need_conflict_waiting`).

At 10:59Z the other need moved and the retry began (`need_conflict_retry`). It ran
`stack`, which is the first step of an item that has never started. The step after a
`stack` is a `spawn`, and that spawn asked for the round's head on the item's branch. The
head had never been published, so the spawn was refused: "`d433e096…` is not on
`marshal/factory/1ebf7d92…`". The item stopped with "spawn did not run: no agent carries
its ownership tag", which is true and explains nothing. A retry spawns again and is
refused again.

The finished work was safe in the implementer's checkout. Nothing told the person so.

## Decisions

- **D1.** When a need conflict ends, an item that already has a base continues with a
  restack: its own commits move onto the new base and are published, as they would have
  been had the conflict never happened. Only an item that never had a base goes through
  the first `stack`.
- **D2.** The restack starts from the implementer's checkout, so a finished round that
  was not published yet is carried and published by it. The worker and its session are
  kept.
- **D3.** An item that this fault already stopped is put right by a person's retry: the
  retry continues with the restack and not with the spawn.
- **D4.** A spawn is never derived for an item whose implementer still has a checkout
  with an unpublished round, whatever led there.
- **D5.** The rules for a base that moved are unchanged: a ready pull request returns to
  draft first, a changed base branch is retargeted first, and a rebase git cannot apply
  is the implementer's next turn.
