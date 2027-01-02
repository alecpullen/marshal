# A merged pull request ends its item

**Key:** `factory-merged-step`

## What happened

On 2 January 2027 GitHub had refused the saved token for most of a day. Ready items each started a step that returns the pull request to draft, and the step's outcome was never read. Their pull requests were then merged. All 14 items stayed open:

- *Check again* asked the forge whether the pull request was a draft. A merged one never is, so the step stayed unconfirmed.
- *Pause* never ended, because a pausing item waits for the same step.
- The only way out was to confirm by hand that each worker had stopped, and then close each item.

## Rules

- **E1. A merge settles a draft or ready step.** Once the forge says the item's own pull request merged, it no longer matters whether that step ran.
- **E2. Work that was ready closes by itself.** If the factory had called that exact commit ready, and has done nothing since but try to return it to draft, the merge closes the item. It asks nothing.
- **E3. A pause does not wait for a draft or ready step.** Once the workers are seen idle, the pause ends. The history says the step's outcome is unknown.
- **E4. Nothing is guessed.** A pull request that cannot be read, or that is still open, is treated as today.
