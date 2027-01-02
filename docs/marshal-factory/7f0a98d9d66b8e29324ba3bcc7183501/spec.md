# A refused token pauses the repository's work

On 2 January GitHub began to refuse the token saved for the Marshal repository. Within a minute the factory moved 15 finished, ready items back towards draft, failed at that too, and left all 16 finished items in recovery. Nothing was wrong with any of them. The Studio showed 16 questions, and none said that the token was the cause.

## Why

- `classifyObservationFailure` sorts a 401 as permanent, so the observation goes on to `advanceFactory`. A ready item with no readable pull request is returned to draft there (`ready_evidence_changed`). That step needs the same token, so its outcome is uncertain and the item asks a person.
- The automatic second check runs once for each step. After a new token is saved nothing looks again.
- A merge has a related fault. `runCompletionStep` repeats a failed read of the pull request, but one failed read of the checks stops the whole merge, and the reason leaves out the cause. That stopped the merge of #942 on 29 December.

## Decisions

- **R1.** A 401 from the forge is a fact about the saved token, never about an item. No item changes state, loses its ready mark or asks a question because of one.
- **R2.** While a repository's token is refused, its items take no step that needs the forge, and the factory tries the forge again at most once every five minutes. Other repositories carry on.
- **R3.** The factory health list shows one row for the repository, naming the forge and what to do. Each waiting item's status gives the same reason.
- **R4.** Saving a secret or registering a repository makes the factory try again at once.
- **R5.** Recovery questions an older build raised for a 401 are checked again by themselves, as those for a rate limit are.
- **R6.** A merge waits out a failed read of the checks that time or a new token can cure. Any other failure stops it and says why.

A 403 and a 404 keep today's behaviour: they can mean that one repository or one permission is missing, which is a different question.

## Not included

Expiry warnings before a token stops working, a way to save the token from the health row, and any change to rate limits.
