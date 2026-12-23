# A stacked item's failed checks are compared with the wrong branch

Status: draft for review, 2026-12-24.

## Problem

When a check fails, the factory asks whether the run tested the branch the work merges into as it is now. If it did,
the check is run again in place. If the branch has moved since, a fresh run on the newer branch is asked for.

It compares the run with the head of the project's target branch, `main`. An item that builds on another item has a
pull request against that item's branch, so its runs are never on `main`'s head. Every failure of such an item looks
out of date. Three things follow:

1. The failed check is never run again. The fresh run is a branch update that has nothing to bring in, so it does
   nothing, and the item goes back to the implementer.
2. The round is recorded as a merge conflict. The implementer has nothing to merge, and the reviewer reads an unchanged
   head.
3. After six of those rounds the item stops and says its pull request conflicts with `main`, which is not true.

On 2026-12-23, "Marshal threads 3" (#767, on top of #766) had seven rounds. In every one the failed check had run on
`09098e573`, the current head of #766's branch, and was compared with `752a65a60`, the head of main. The last failure
was a download refused with "Too Many Requests", which one re-run would have settled. The item spent four rounds on it
and stopped. A repair round for real failures was also counted as a conflict, so it was free, and used up the merges.

## Decisions

- **D1.** A failed check is compared with the head of the branch the item's pull request merges into
  (`factoryPRBase`). For an item that builds on nothing, that is the target branch, and nothing changes.
- **D2.** The question "does this check fail there too?" is asked of the same head. A failure the item inherits from the
  item below it is that item's to fix, and this one waits.
- **D3.** When that branch cannot be found on the remote, the target branch's head is used, as today.
- **D4.** The repair prompt names the same branch when it tells the implementer to merge.
- **D5.** The field names and the stored data stay as they are.

## Non-goals

The conflict-merge cap and its number; the fresh-run step itself; changing rounds already recorded.

## Acceptance

A stacked item whose check failed on the current head of the branch below it has that check run again in place, and its
repair round, if one follows, is a repair and not a conflict.
