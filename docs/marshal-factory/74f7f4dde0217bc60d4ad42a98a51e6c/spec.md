# The work item page in plain words

**Key:** `studio-item-page-words`

## Why

The overview opens with the plan's raw header: "a token the forge refuses holds… **Spec:** `docs/…` **Factory key:** … **Needs:** … **Base commit:** 8da24c8d…". The facts line ends in a 32-character ID, and the branch repeats it over two lines. An item built on another that is also ready shows a long card with an internal ID in brackets, a list of one row, and its button somewhere else on the page.

## Decisions

- **IW1. The goal is the goal.** The overview's first paragraph is the plan's goal, and stops where the plan's next label starts.
- **IW2. IDs are for copying, not reading.** The ID and the branch leave the page. The `⋯` menu has *Copy ID* and *Copy branch name*, in every state, discarded included.
- **IW3. One short card for a ready stack.** An item built on another, when both are ready, says: "It is built on “X”, which has not merged yet", then "That one is ready too. *Merge stack* merges them in order." Its buttons are inside the card, and nothing is repeated in the page's header.
- **IW4. Names, not IDs, in that card.** When an item it waits for is not loaded, the short ID stands in, as now.

## Not covered

The item at the bottom of a stack, which keeps its card and header buttons; an item whose need is not ready; the confirmation sheet; the plan's own tab.
