# Pull request cards that are short and true

**Key:** `studio-pull-cards`

## Why

Every card on *Pull requests* says "+0 −0", because the server never fills the sizes in. A factory card ends its checks line with a stray dot, shows the item's 32-character ID as a link that does nothing, and repeats that ID in the branch name. *Discuss with Marshal* hangs outside the card. Four cards fill a laptop screen.

## Decisions

- **PC1. Sizes are real or absent.** A card shows lines added and removed when they are known, and nothing when they are not. It never shows "+0 −0".
- **PC2. The checks line has no empty part.** The dot and the review words appear only when there are review words.
- **PC3. A factory card names its project, not its branch.** The branch is on the work item. A card from an agent or an automation keeps its branch and base, because nothing else shows them. Both keep the whole path in a tooltip.
- **PC4. A factory card opens its work item.** The link says *Work item* and opens that item. *Review* on a ready one opens it too. An agent's card keeps its agent's title.
- **PC5. Every button is inside the card,** on one row where there is room. *Discuss with Marshal* is the last of them.
- **PC6. Shorter.** On a wide window an in-progress card is three lines: title, facts with checks, buttons.

## Not covered

Merging from this page; the item page's own *Changes* tab beyond the same card; the order of the groups.
