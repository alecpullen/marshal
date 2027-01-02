# Reviewing a draft opens over the page you are on

**Key:** `studio-review-sheet`

## Why

*Review* on a draft replaces the page with another one. A person who approves from Work loses their place: the list, its filter, where it was scrolled and the open item. Coming back takes them to Now instead.

## Decisions

- **RS1. A sheet, over where you are.** *Review* opens the draft in a sheet, and the page behind it stays as it was. This holds wherever *Review* is offered.
- **RS2. Room to read.** On a wide window it is the reading column's width and almost the window's height. Its size does not change between tabs or drafts. On a phone it is a full-height sheet.
- **RS3. The same review.** The tabs, who does it, the checks and the four buttons are the review page's. Its title is *Review*. The count and the two steps between drafts are in its header.
- **RS4. Approving moves to the next waiting draft, and the last one closes the sheet.** *Discard* and *Not now* do the same.
- **RS5. Closing decides nothing.** Close, Escape, a click outside, a phone's swipe on the handle and Back all leave the draft as it is. Words typed in its *Thread* tab are still there when it is opened again.
- **RS6. Links still work.** An open review has its own address. Opening `/review` or `/review/<host>/<id>` shows Work with the sheet over it.
- **RS7. Going somewhere else closes it.** A link inside the review, or *Ask for a change* when that leads to Marshal, closes the sheet and opens the place.

This replaces "page" in I1 of `docs/issue-drafts/feature-spec.md`. I2 to I7 hold as they are.

## Not covered

What the review shows; the plans card in a thread; approving several drafts together, whose sheet still opens over this one.
