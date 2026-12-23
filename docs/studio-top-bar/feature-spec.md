# Studio: one top bar on every desktop page

## The problem

On the desktop each page draws its own top. Now has a header with today's spend and a
button; Work has none, and its title sits in its list; Pull requests, Marshal and a
conversation have a grey bar; Settings, Library and Automations have a row with the host
above that bar. Search is in the sidebar, or an icon in the rail, or missing in Settings.
The usage tracker is on none of them. A person cannot learn where anything is.

The user asked for one top bar throughout the desktop app, as part of the navigation, with
the page title, the search bar, the usage tracker and the rest on every page.

## Decisions

- **B1. One bar, owned by the shell.** At `Layout.narrow` and wider, every page has the
  same `TopBar`, 48 tall, across the whole window: above the sidebar or rail as well as
  above the page. The shell draws it once. It does not move, resize or redraw when the
  place changes; only the page's own parts of it do.
- **B2. Its order never changes**, left to right:
  1. the brand mark, which folds and unfolds the sidebar as it does now, with the name
     "Marshal" beside it while the sidebar is unfolded, over the sidebar's own width;
  2. the page's title and its short facts;
  3. the search field, "Search or run a command" with its key, centred in the window;
  4. the page's own actions;
  5. the fixed group: the usage tracker, today's spend, the needs-you tray with its count,
     and *New*, a secondary button with a plus and the word. The tray's count is what Now's
     "need you" counts, the same number the navigation badges; stopped items are not in it.
  The search field and the fixed group are at the same x on every page at a given width.
- **B3. The title says where you are.** A place's name ("Now", "Work", "Pull requests",
  "Library"). With something open it is a path whose first part goes back: "Conversations /
  hello claude", "Work / Restack after the rebase", "Settings / Hosts". The last part gives
  way first when there is no room, and has its full text as a tooltip.
- **B4. Facts** sit beside the title in `small` `muted`: Now's "2 need you · 1 stopped",
  Pull requests' "5 in progress", a conversation's agent, host and state dot. Colours keep
  their meaning. They go before anything else when there is no room. A place's facts show
  only while nothing is open; with something open, only that thing's facts show.
- **B5. The usage tracker is on every page.** It is the present indicator and popover
  (`UsageMenu`) on one line (the icon, a short meter, the percentage): the fullest window
  across the hosts in scope, red when limited or at 90%. A host that reports no usage draws none, and the group closes up.
  Spend is today's, from the same source as Now's header.
- **B6. Nothing is drawn twice.** The search leaves the sidebar and the rail, and their
  *New* plus goes, because the bar has both. Now's own header row, Work's title in its
  list, the Conversations column's title row and the host row above Settings, Library and
  Automations go. What those rows held and the bar does not is kept: Work's and
  Conversations' list controls stay at the head of their list, and the host switcher
  becomes one of the page's own actions.
- **B7. A page keeps its own content header** where that is the content: a work item's
  large title, chip, stage line and buttons, and a pull request's. The breadcrumb row
  above a work item's title goes, because the bar says it.
- **B8. *New work item*** as a separate button on Now goes. *New* opens the same menu
  everywhere: *New conversation* and *New work item*.
- **B9. Settings has the same bar.** Its sidebar keeps Back and its sections.
- **B10. Room.** Between `Layout.narrow` and `Layout.medium` the parts give way in this
  order: the facts, the name beside the mark, the spend, the word *New* (to its plus), the
  search field (to its icon), the title's last part (shortened). The page's actions past the first two move into its
  `⋯` menu. Nothing overflows at 130% text.
- **B11. The phone does not change.**
- **B12. Keys and assistive technology.** The present shortcuts keep working. Focus goes
  through the bar from left to right, then the sidebar, then the page. The bar is one
  landmark, and the title is the page's heading.

This replaces Work layout S2 and S6, and L7 of `docs/studio-live-fixes/`, which the
factory is building: when that lands, the bar's *New* is the one that stays.

## Acceptance

1. At 1440 the bar's search field and fixed group have the same rectangles on Now, Work,
   Conversations, a conversation, Pull requests, Marshal, Library, Automations, a project
   and Settings. One widget test walks them all and compares.
2. Each of those pages has exactly one title, one search, one usage tracker and one *New*.
3. Every action the removed rows held is still reachable, and a test names each one.
4. Going from place to place does not rebuild the fixed group or lose its focus.
5. Whole-window pictures of each page at 1440 and 1000, light and dark, and at 390 to show
   that the phone is as it was.
