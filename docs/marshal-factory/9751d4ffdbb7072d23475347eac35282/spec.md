# Marshal's retry note is not the person's order

## What went wrong

On 29 December pull request #917 stopped because the forge had cancelled one of its checks. Its review had found one should-fix fault that still needed repair. Factory watch, the Marshal agent, retried the item with the reason: "PR #917 finished review and is clean; the stop is only that its checks could not be confirmed. Retry the check step without granting rounds."

The review was not clean. The next step was the builder's repair, and its prompt ended with "The person retried this step, and their instruction for this step is:" followed by that sentence and "Follow it: it is what the retry was for." The builder re-ran the checks and changed nothing. The round was spent, the reviewer reported the same fault again, and the item stopped as making no progress.

Nobody had said that: the words were an agent's guess about the item's state, passed on as a person's order that outranked the review.

## What changes

- **D1.** A retry reason written by Marshal's own agent is shown to the worker as that agent's note, and never as the person's instruction.
- **D2.** The note says what outranks it: the findings, failed checks and plan listed in the same prompt. Where it disagrees with them, the worker goes by them.
- **D3.** A person's own reason keeps its heading, its wording and its weight.
- **D4.** The agent is told that a retry's reason goes to the worker, so it states what was observed and does not say that a review is clean or what the worker should skip.

## What stays

- Which step shows the note, and for how long, is unchanged.
- What the agent may do without asking is unchanged.
- No contract field, setting or screen.
