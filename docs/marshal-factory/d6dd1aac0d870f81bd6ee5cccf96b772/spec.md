# The factory and GitHub's hourly allowance

GitHub answers 5,000 requests an hour for one account. On 29 December the factory used them all twice, and a restart during the second pause left six healthy items in recovery, each asking a person about a refusal that needed only time.

## Why

- The scheduler reads each active item about every 15 seconds. One read takes at least three requests: the pull request, its check runs and its commit statuses. Sixteen items can ask for more than 11,000 an hour. Almost every answer is the same as the one before.
- Marshal never sends `If-None-Match`. GitHub answers an unchanged resource with 304, which does not count against the allowance.
- The scheduler waits out a rate limit, a 5xx or a dropped connection (`classifyObservationFailure`). `reconcile`, which a restart runs for every unfinished item, does not: any failed read becomes a `recovery` decision, in the state `recovering`. The factory's automatic second check looks only at `needs_input`, so nothing clears it.

## Decisions

- **A1.** Unchanged GitHub answers are asked for conditionally and served from memory. How often the factory looks does not change.
- **A2.** A forge failure that waiting can cure is never a question to a person, after a restart as before one.
- **A3.** Items already stopped this way clear themselves once the forge answers.
- **A4.** A person's own *Check again* that meets a rate limit says when to try again, and changes nothing.
- **A5.** A step that this process is running is never called unconfirmed. *Check again* on it raises nothing.
