# A review is not repeated for patches it already read

**Factory key:** `factory-carried-reviews`

## Problem

When an item's branch moves under a review, the factory compares the item's own patches and carries the review when they are unchanged. Four gaps make it buy the review again anyway. Counted in one host's journal of 464 items:

| Gap | Repeat reviews |
|---|---|
| The factory's own fresh check run merges the target branch into the item's head. That move is never compared, so the review is dropped. This is the same when the merge appears late and the factory adopts it. | about 74 |
| Two or more moves in a row, each found unchanged. The round then names the previous head instead of the head the review read, and the review no longer counts. | 18 |
| One restack found unchanged, but the review had faults. A reviewer reads the same patches again, finds the same faults, and only then does the implementer get them. | 13 |

Each repeat costs 20 to 30 minutes and a full review's tokens, and holds back the repair.

## Behaviour

- **R1.** A review carried by one move is still carried after the next, however many moves follow, as long as each left the item's own patches unchanged.
- **R2.** A person's acceptance of findings that applied before such a move applies after it.
- **R3.** When the review that describes the item's head sends it back, the implementer repairs it. No reviewer reads that head again first. The repair waits for the head's checks, so one round answers the findings and any failed check, as it does when the reviewer has just reported.
- **R4.** A fresh check run whose new head is only a clean merge of the target branch into the old head carries the review.
- **R5.** The same holds when that merge appears late, or when someone presses the forge's own "Update branch": the factory adopts the head and carries the review.
- **R6.** Anything else that moves the head is reviewed again, exactly as now: a push with a commit of its own, a merge whose content was edited, a merge of another branch, or a head git could not check.

## Deciding that a head is only a clean merge

The new head has exactly two parents. The first is the head the factory recorded. The second is on the branch the pull request merges into. The new head's tree is the tree git makes when it merges the two parents without conflicts. Any other answer, and any git failure, means "not proven", and the head is reviewed.

## Not in scope

- A move that changes the item's patches still gets a new review, whether or not the old review had faults.
- No new setting, contract field or screen.
