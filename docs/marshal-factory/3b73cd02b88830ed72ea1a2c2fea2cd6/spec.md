# Factory merge supersedes a question: a merged item is not left asking about its review

## Problem

On 2026-12-22 the Studio redesign R3 item (`05b784bf`) was waiting on its reviewer's question, "How
should the visual lane be completed?", with nothing running. Its pull request, #682, was merged on the
forge at 13:20:11Z. The factory saw the merge at 13:21:55Z and journalled `delivery_merge_continued`: "the
run keeps its checkout and is asked what it does next".

It never asked. `factoryBeginClosure` (`web/bridge/factory_controller.go`) raises `delivery_decision` only
when no other decision is open. The item went on asking how to review a pull request that had landed, and
offered retry, answer and merge. It left that state only when it was stopped.

## Design

- **D1.** When a merge is recorded and nothing is in flight, an open decision about the unmerged work is
  replaced by the delivery decision. The history keeps the old one: `question_superseded`, with its words and
  the pull request's number.
- **D2.** That covers every kind of decision except `delivery_decision` itself. A decision is about work on a
  pull request that no longer waits for anything.
- **D3.** An uncertain or dispatched step still settles first, as now.
- **D4.** An item already stuck this way is put right on its next pass, with no command from a person.

## Non-goals

Closing such an item by itself. A merge on the forge does not say whether more work was wanted, and the
question exists for that. Merges the person makes with *Complete and merge* finish the item already.

## Acceptance

- An item waiting on a review question, merged on the forge, asks the delivery question within one pass.
- An item merged during a running step asks once that step settles.
- An item journalled in the stuck state asks after an upgrade.
