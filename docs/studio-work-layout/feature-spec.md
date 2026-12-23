# Work is a list beside the open item

This corrects the Studio redesign (`docs/studio-redesign/design.md` on the branch
`studio-redesign-spec`). Where the two differ, this document wins.

## What went wrong

The mockup `desktop-work-item.png` shows Work as an icon rail, a narrow list of work
items, and the open item's full page beside the list. The design's D14 said instead
that selecting a row in Work "opens the same detail pane as Now". The plan for the item
page (R3) left the list to the plan for Work (R4), and R4 built a full-width list with
Now's pane. So Work became a second Now, and the list beside the item was never built.
The sidebar also kept parts of the old one that D5 replaced.

## Work, on the desktop

- **W1.** At or above `Layout.medium` (1080 px), Work is: the sidebar, the Work list
  (a fixed 304 px, a new layout token), and the open item's full page, `WorkItemPlace`,
  with its header, tabs, main column and property column. `NowDetail` is no longer drawn
  on Work.
- **W2.** The list's header is *Work*, the open count, and the grouping as three tabs,
  *Waiting on*, *Programme* and *Stage* (studio-work-rows, W-a). Its
  rows are the narrow form in the mockup: dot, title and age, then one sentence. They
  have no stage marker, no *where* column and no buttons: every action is on the page
  beside them. The menu a row opens today stays.
- **W3.** Groups, their order and their labels follow the mockup under *Waiting on*:
  Needs you, Stopped, Running, Ready to merge, Queued, then the folded groups Work has
  today (Paused, Merged today). Queued starts open. *Programme* and *Stage* group as
  they do today.
- **W4.** Opening an item changes only the page beside the list. The list keeps its
  scroll position, its grouping and its folds. The open row is highlighted, and is
  scrolled into view only when it is off screen.
- **W5.** `/work` with nothing selected opens the first item of the first group that is
  not empty, in the list's order. It does this by drawing it, not by adding a history
  entry, so Back leaves Work. Once drawn, it does not change by itself when the order
  changes. With no items, the page beside the list is the empty state.
- **W6.** Every link to a work item is `/work/<host>/<id>` and opens this view:
  *Open full page* in Now, notifications, the palette, needs and needed-by links, and
  the old item links. An item that is not in the list (merged long ago, or closed)
  still opens; no row is highlighted.
- **W7.** Timeline and Queue are reached from the view switch in the top bar, which is
  also the way back, and are full width as today. The factory's state (Running, Paused
  by, and so on) is at the head of the list; its controls and the filter are in the top
  bar (studio-work-rows, W-c): nothing that can be done on Work today is lost.
- **W8.** The worker rack is a *Workers* section fixed to the foot of the list column,
  under the list and not in it, folded by default, with the count of running workers on
  its line (studio-work-rows, W-b). Opening a worker shows its transcript as today.
- **W9.** On Work the sidebar is the icon rail unless the person expands it there. The
  choice on Work is remembered apart from the choice elsewhere.
- **W10.** Between `Layout.narrow` and `Layout.medium`, Work is the list alone, and an
  opened item takes the page, with its breadcrumb as the way back. The phone does not
  change.
- **W11.** `j` and `k`, and the other list keys, move through the narrow list and the
  page follows. Typing in the page never moves the list.

## The sidebar, on the desktop

- **S1.** Places, in this order: Now, Work, Conversations, Pull requests, Marshal,
  Library. Work shows its open count, and Pull requests "1 ready" in words when any
  are. Automations and Settings stay at the foot.
- **S2.** *(Replaced by `docs/studio-top-bar/feature-spec.md`.)* The search field, *Search or run a command* with its key, is at the top of the
  labelled sidebar and opens the command palette. The top bar's own search goes, and so
  does the top bar itself on a place whose header already has its contents.
- **S3.** *Projects* lists each project with its open item count, and no threads. A
  project's row filters Now and Work to it, a second press clears the filter, and the
  filter is shown in the header of the filtered page. The project's own page and its
  conversation stay reachable from the row's menu. The plus stays.
- **S4.** *Hosts* are at the foot, each with its dot and its lanes in use ("3/4") from
  the same source as Work's header. An unreachable host is red and says for how long. A
  host whose lanes are not known says its reachability in words, never a made-up count.
- **S5.** *Conversations* holds what left the sidebar: every project's threads, with the
  tree, the state dots, *Earlier*, and New. On the desktop it is a list of the same
  width beside the open conversation, the same shape as Work. Opening a thread from
  anywhere shows it there. Its address is the *Chats* place that exists.

- **S6.** *(Replaced by `docs/studio-top-bar/feature-spec.md`.)* A *New* plus sits at the right of the sidebar's *Marshal* title row, and
  directly under the mark in the rail. It opens the menu with *New conversation* and
  *New work item*. The mockup has no such control: it is added on purpose, so that a
  conversation can be started from any desktop page.

## Now

- **N1.** Now keeps its wide list and its pane. The one change is that *Open full page*
  opens W6's view.

## Acceptance

1. At 1440 px, the whole window on Work and on Now matches `desktop-work-item.png` and
   `desktop-now-stopped.png` in what is shown, where, and in what order. The two are put
   side by side and looked at, light and dark.
2. Opening five items one after another in Work leaves the list's scroll position where
   it was (a widget test).
3. `/work` and `/work/<host>/<id>` survive a reload, and Back from an item opened in Now
   returns to Now with its selection.
4. Every action that was on a Work row or in Work's header is still reachable on Work.
5. Every thread that the sidebar listed is listed in Conversations.
6. Every state (loading, empty, stale, error, unavailable) is registered for Work and
   Conversations as a whole window, not only as the page's body.
