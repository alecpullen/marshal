# Factory restack of a branch that merged its base — spec

## Problem

ML-04 (item `7ec559e8…`) parked at 06:38Z on 2026-12-21 with a recovery
decision: "factory effect outcome uncertain: restack: git … rebase --onto
8ec61347 33f50331: exit status 1". The checkout was clean afterwards, the head
unchanged; a person had to reconcile and retry by hand.

Two defects:

1. **Rebase of a branch that already merged main.** The implementer resolved an
   earlier conflict by merging main into the branch (`f8339f0f6 Merge commit
   'e41486a…'`). `rebase --onto newBase oldBase` linearizes that merge and
   replays main's own commits (#635 …) on top of the new main, which conflicts
   with themselves (`add/add` in `web/bridge/factory_tick_throughput_test.go`)
   even though the branch's own changes conflict in five other files. A rebase
   is the wrong operation for such a branch: its integration is a merge.
2. **A failed rebase with no unmerged path becomes "uncertain".** `Restack`
   (`web/bridge/factory_git.go`, the `rebase --onto` branch) returns the raw git
   error when `diff --diff-filter=U` lists nothing, and the error carries no
   stderr. The controller records the restack as uncertain, although the abort
   ran and the head can be compared with the journalled head. Reconcile later
   proves "the restack did not run" (`factoryRestackDidNotRun`), so the proof was
   available at the time.

## Requirements

- R1 A branch with a merge commit in `oldBase..HEAD` is not rebased. Restack
  answers it as it answers an off-base branch (`restackOffBase` /
  `factoryRestackOffBase`): the implementer is asked to merge `newBase`, with the
  paths a merge would conflict in (`merge-tree --write-tree`), or merges cleanly
  when there are none.
- R2 A rebase that exits non-zero, after its abort, is classified at once: if the
  checkout is clean, on the item branch and at the head read before the rebase,
  the restack did not run, and the item goes to the implementer's merge path as
  in R1 (conflict paths from `merge-tree`), not to an uncertain effect. Only a
  checkout that moved or is dirty, or a failed read, stays uncertain.
- R3 Restack's error for a failed rebase carries a bounded, masked tail of git's
  stderr, so the decision text says why ("could not apply …", "untracked
  working tree files would be overwritten", …).
- R4 Existing journals replay unchanged; no wire or stored-field change.

## Acceptance

- A test branch: base → own commit → merge of an advanced main → own commit,
  restacked onto a newer main that conflicts with the own commit: the item asks
  the implementer to merge, listing the own conflict paths, never main's.
- A rebase that fails with no unmerged path (fake git exit 1, checkout unchanged)
  ends in the implementer's merge path with no recovery decision.
- A rebase failure that leaves the head moved still yields the uncertain
  recovery decision, with git's stderr tail in its reason.
