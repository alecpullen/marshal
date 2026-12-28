# A cancelled check runs again before a person is asked

## What went wrong

On 29 December the Forgejo conformance job of pull request #917 hung for 25 minutes in its own `git fetch`, before any of our code ran, and GitHub cancelled it. The other twelve checks passed and the review had finished. The factory stopped the item with "The pull request's checks couldn't be confirmed" and waited for a person, whose only useful move was to press *Re-run* on GitHub. The same thing stopped #906 the day before.

A check that *failed* is already re-run once before the factory believes it. A check that never finished says less than a failure does, and gets no second run.

## What changes

- **D1.** When the only checks that block a head are ones that were cancelled, timed out or never started, each is re-run once, in place, and the item waits for the result.
- **D2.** The re-run uses the path a failed check's re-run uses: the same effect, the same record on the round, the same wait limit, and the same patience while the run's other jobs finish.
- **D3.** When the re-run is blocked again, is not supported by the forge, or gives no result within the checks-wait time, the item stops for a person as it does today.

## What stays

- A check that waits for a person's approval (`action_required`) is never re-run.
- A check that failed is handled as it is today, also when another was cancelled.
- A required check that was skipped with nothing failed still stops the item.
- No setting, screen or contract field.
