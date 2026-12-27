# The missed-problems warning counts each failure once

**Factory key** `review-escape-warning`

## What is wrong

Work warned "80% of the work ollama-cloud/deepseek-v4.1-flash:1214 passed then failed its checks. Its reviews may be missing
problems." The 80% was four of five reviews, all of one work item, on 25 December:

1. One visual comparison job stayed red through four reviews, three of them of the same commit. Each review was counted as a
   new miss.
2. A visual comparison shows a changed picture. A reviewer reads the code and never sees it.
3. Five reviews of one item were enough to judge a model.
4. The model had stopped reviewing two days before, and the percentage still rose, from 47% to 80%, as its good reviews passed
   the seven-day limit.
5. The card gave a percentage and no way to see what it was about.

Over all its recorded reviews the figure is 20 of 215, about 9%.

## What changes

- **E1.** A failing check counts against a review only when no earlier round of the same item failed that check.
- **E2.** Visual comparison checks do not count: Marshal's own picture review, and any check whose name contains "argos" or
  "visual regression".
- **E3.** The warning needs reviews of at least three work items, as well as the five reviews it needs now.
- **E4.** A model that has finished no review in the last 48 hours raises no warning.
- **E5.** The card says the numbers and links to the items: "4 of 12 reviews by vendor/model passed work that then failed its
  checks", with a button for each item, three at most.

The *CI escapes* figure in settings follows E1 and E2, because it is the same count.

## What stays

The seven-day window, the 35% limit, the other warnings, and how the factory acts on a failed check. The warning is still only
a warning: nothing is paused or rerouted by it.
