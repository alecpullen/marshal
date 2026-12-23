# Factory review reads the item's own change

## What happened

A review round's base is the commit the item started from. When the factory
merges the target branch into the item's branch, the head gains the target's work
and the base does not move. From then on `base..head` holds other pull requests'
changes too.

On #734 (2026-12-23) the branch had merged #733. The range had 42 files; five
were the item's own. OCR was given 32 files, reached its token budget after nine,
all of them #733's, and never read `web/bridge/factory_hold.go`, the one source
file the item had changed. The reviewer was given the same base. Most of that
review's nits were about code that was already on `main`.

The describe step had the same fault and was fixed: `factoryDescribeBase` moves
the base to the merge base of the pull request's base and the head.

## Decisions

- **D1.** A review has an *own base*: what `factoryDescribeBase` answers for the
  round's base, the pull request's base and the head. Without a merge, it is the
  round's base.
- **D2.** The approved range does not change. The round, the effect, the report and
  the readiness checks keep the round's base. The own base only says what to read.
- **D3.** A first review's OCR reads own base to head.
- **D4.** A repair review's OCR reads from the previously reviewed head, as today,
  unless the target was merged after that head. No two-commit range then holds the
  repair alone, so OCR reads the item's whole own change.
- **D5.** The reviewer is told the own base whenever it differs from the round's,
  with the command that shows the item's own change, and that the rest is already
  on the target branch and is not to be reported.
- **D6.** The paths a repair is held to have changed leave out files that only the
  merged target changed. Otherwise a should-fix in someone else's merged code
  sends this item back for repair.
- **D7.** When git cannot answer, everything behaves as today.

## Not in scope

The OCR token budget, moving the round's base, and restacked branches.
