# A quick outline of a work item

Resting the pointer on a work item's row shows a compact outline of it: who builds it, who reviews it, how far it
has got and what it holds up. On a phone, holding the row shows the same outline above its actions.

## Why

A row on Work says a title, one line about now and an age. To learn which model and provider an item runs on, how
many steps are done or whether its checks passed, the person has to open it, and that moves them off what they were
reading. On Work the column is narrow, so the title is often cut too, and a cut title has no tooltip.

The attached pictures `outline-desktop.png` and `outline-phone.png` show the intended result. The names and numbers
in them are examples; where a picture and this text differ, this text wins.

## Decisions

- **O1. What it says.** In this order, leaving out any line the Studio does not know:
  1. The whole title, never cut.
  2. The row's own status words and sentence in the status colour, then its age.
  3. What the item is for, in at most two lines, `muted`.
  4. After a hairline, facts with a label each:

  | Label | Value | Second line |
  |---|---|---|
  | Builder | the model, or the external agent | provider and effort |
  | Reviewer | the same | the same |
  | Plan | "4 of 6 steps done", or "6 steps" before any is known to be done | "Now: " and the step under way |
  | Rounds | the round line the item's page already uses | what came of the last finished round |
  | Pull request | "#857 draft" or "#857", then the checks in words | |
  | Priority | only when it is not normal | who raised it, when another item did |
  | Holds up | "2 queued items", only when it holds any | |
  | Runs on | the host, only when the list shows more than one | |

- **O2. Builder and Reviewer are always these words**, whatever stage the item is in. The model is the one the newest
  turn ran on. Before a turn has run, the approved choice is shown: a model, an external agent, or a pool by its name
  ("by-priority pool"). With none of these, "The project's default". Effort is said as "low effort", and as "default
  effort" when a turn that ran named none. Nothing is guessed: a pool is never shown as one of its models.
- **O3. Where it opens.** Beside a row in Work's narrow column, level with the row's top. Under a wide row, or above
  it when only that side has room. It stays inside the window.
- **O4. When it opens.** After the same 500 ms as a tooltip. It closes when the pointer leaves the row. Moving to
  the next row while one is open shows the next at once. The outline takes no clicks: pressing a row opens the item
  as before.
- **O5. One bubble at a time.** The row's status dot, stage marker, priority word and *Moved* dot keep their own
  tooltips, and over them only that tooltip shows. The row's cut sentence no longer has a tooltip of its own, because
  the outline says it in full.
- **O6. The item already open beside the list has no outline.** Its page is on screen and says more.
- **O7. It opens at once with what the list knows.** Goal, builder, reviewer, rounds, pull request, priority and
  what it holds up come from the list and need no request. The step under way and the last round's result come from
  the item's overview, asked for once the pointer has rested 200 ms. The outline never waits for it, and a failed
  answer leaves those second lines out with no error.
- **O8. Few requests.** Sweeping the pointer down the list asks for nothing. An answer is kept while the item is
  unchanged and is under 30 seconds old. A daemon that does not serve the overview is asked once.
- **O9. Phone.** Holding a row already opens a sheet with its actions. The outline is drawn in that sheet, under the
  title and above *Open*.
- **O10. Now has it too**, for rows about a work item, on desktop and phone. A row about something else has none.
- **O11. Keyboard and screen readers.** The outline holds nothing that the item's page does not, and Enter opens
  that page. The row's spoken label does not change.

## Not in this change

The lists on the Marshal page and inside a thread, the Queue and Timeline views, buttons or links inside the outline,
cost and token figures, any change to a daemon, and tooltips elsewhere in the app (`studio-tips-everywhere` covers
those and follows this).
