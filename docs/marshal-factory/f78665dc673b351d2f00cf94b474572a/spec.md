# A thread can change a plan that has started

## Why

A thread's plan can turn out wrong once its work item is running. Today the thread can only say so: the
person has to copy the new text into the item. The factory already takes a proposed change to an approved plan, and the
Studio already has the card that approves one. The thread has no way to propose it.

## Decisions

- **G1. The agent proposes, the person approves.** After saving a new version of a started plan or of
  the spec, the agent calls `thread_revise_plan` with one sentence saying why. It proposes that text
  for the item the plan became. Nothing about the item changes until the person approves.
- **G2. The card is the one that exists,** drawn in the thread, on Now and on the item. Approving it in one
  place clears it from the others.
- **G3. The card says why, and what changed.** It shows the agent's sentence and opens the difference
  between the approved text and the proposed one.
- **G4. One proposal at a time for an item.** A newer one from the same thread replaces its own that
  is still waiting. The thread never replaces or withdraws anybody else's.
- **G5. Only the thread's own items,** and only while they can still take a change. Otherwise the agent
  is told why in a sentence it can pass on.
- **G6. The thread hears the answer.** An approved or declined change is a progress line, like the others.
- **G7. A changed spec** is proposed for each item one at a time, because each is approved on its own.

## Not included

- Changing an item's models, order or acceptance criteria from a thread.
- Letting the agent approve its own change.
