# A finished step's report uses the next model when one has no usage left

**Factory key** `factory-report-next-model`

## What went wrong

After a worker finishes, a model turns its last message into the factory's report. On 26 December #863's review finished
three times, each on OpenCode Go. Each time the report was asked of Ollama Cloud, which had used all of its week, and
failed. The item stopped and asked a person about an "uncertain" step, although the work was done and other models were
open.

Three things caused it:

1. The report is asked of the first model in the builder's approved list, whatever the state of that model's account.
2. The only other model it would try is the reviewer's own route, and only when the approval has a builder route rather
   than a list. An item approved with lists has no second choice.
3. Changing the item's model does not help a step that is already waiting. Its report keeps the old approval's list.

## What changes

- **R1.** A report is asked of each approved model in turn: the builder's list or route, then the reviewer's. External
  agents are passed over, as now.
- **R2.** "No usage left" or "too many requests" moves to the next model at once. A dropped connection is still asked again
  twice on the same model first.
- **R3.** An answer that is not a usable report still stops there. Another model is not asked for a better one.
- **R4.** After a change of model alone, a waiting step's report uses the new choice. After any other new approval it keeps
  its own, as now.
- **R5.** When no approved model can write the report, the item says so in plain words: the step finished, and which models
  could not be asked and why. *Check again* tries them all again without running the step again.
- **R6.** The item's history says which model wrote a report when it was not the first choice.

## Not here

Choosing a model for reports in Settings, looking at usage before asking, and any model the approval does not name.
