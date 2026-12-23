# Studio redesign — product spec

Status: **proposed**, 2026-12-21. Written against `main` at `f7444ecb0`.
Index and phases: [`README.md`](README.md). Structure:
[`architecture.md`](architecture.md).

This spec replaces the Studio's home places (the Factory Floor's attention
list, Overview, and the *Needs you* inbox) and the work-item page. It adds a
phone layout built for use away from the desk. Where it changes the design
system, it does so through
[`design-system.md`](../studio-flutter/design-system.md) §10, and those changes
are listed in §9.

Decisions are numbered **D1…** so plans, code comments and tests can point at
them.

## 1. What is wrong today

These come from the screenshot sweep (`scripts/ui-shots.sh`, every registered
screen at 1440 and 390 px) and from daily use.

1. **The useful information is hard to see, and the useless information is
   easy.**
   - On a Floor row, the five stage labels ("Plan Implement Checks Review
     Ready") fill the middle third, and they are repeated on every row.
   - The question the item is actually waiting on is a small grey second line,
     and the button that answers it is 700 px away.
2. **Facts are spread out one per card.**
   - The work-item page gives "Next: Nothing until you answer", "Round 1: No
     cause recorded" and "Urgent · inherited" a full-width card each.
   - The plan, agents, checks and changes — the substance — are tabs below
     the fold.
3. **The reason is missing where it matters most.** A stopped item says "The
   work stopped" and offers Retry, but never says why it stopped.
4. **Raw internals appear in front of people.** Activity rows print event codes
   (`implement_started`, `created`) under prose that already says the same.
   The status line prints "Unknown · Lost now 0".
5. **The same question has four answers.** The Floor's *Waiting on you*,
   Overview's *Needs you*, the *Needs you* inbox and Marshal's *Needs you*
   overlap, each drawn differently.
6. **Getting anywhere takes many clicks.**
   - The rail is eight unlabelled icons.
   - Opening an item leaves the list.
   - There are 105 menu items and 78 sheets across the UI, and some menu items
     open sheets.
   - Settings has 13 sections, one of them a "later phase" placeholder.
7. **Everything looks equally important.**
   - Bordered cards sit inside bordered sections.
   - Labels are 11 px uppercase, and monospace is used for ordinary sentences.
   - Layouts are either a narrow column with two-thirds of the window empty,
     or stretched edge to edge.
8. **The phone layout is the desktop layout squeezed.** Three rows of chrome
   come before any content, and the stage strips run full width.

## 2. The visibility rule

**D1.** Every surface follows these four rules, in this order:

1. **What needs a person, and why, is always visible.**
   - A row that waits on a person shows *what it waits on*, in the bridge's own
     words: the question, the approval, the cause.
   - A stopped or failed item shows its cause on the row and in a *Why* block
     on its page, without a click.
2. **The next action is next to the reason.**
   - The primary action and at most one secondary action are drawn inline,
     where the reason is.
   - Rarer actions go in one overflow menu, and never in a second menu inside
     it.
3. **History is one step away.** Activity, rounds, past approvals and the
   transcript are each reachable in one click or tap. They are not shown by
   default beyond the latest three events.
4. **Internals are not shown by default.**
   - Event codes, item ids, raw journal kinds and zero counts appear only under
     an explicit *Details* disclosure.
   - Ids appear only where a person copies them, such as a breadcrumb's id
     segment.

**D2.** The UI renders the bridge's words; it does not make up its own. The
state sentence on a row and the *Why* block come from the contract: the item
status's `cause`, `next` and `waitingOn`, an ask's text, a hold's `detail`.
Where the contract has no sentence for something a row must say, the fix is a
contract field (`web/bridge/contract`), not a sentence derived in `ui/` or in
`model/`. This is AGENTS.md's "the TUI renders only", applied to the Studio.

## 3. The places

**D3.** The Studio has these places. The first three are new or renamed.

| Place | Route | Replaces | What it is |
|---|---|---|---|
| **Now** | `/now` (and `/`) | Overview, Inbox, the Floor's *Waiting on you* | What needs you, what has stopped, what is running and what is ready, across every host and project (§5). |
| **Work** | `/work` | The Factory Floor | Every work item, with the List, Timeline and Queue views (§7). |
| **Work item** | `/work/<host>/<id>` | The work-item page | One item (§6). |
| Pull requests | `/pulls` | unchanged | |
| Conversations | `/conversation…`, `/thread…` | unchanged | Agent threads. |
| Marshal | `/marshal…` | unchanged | Marshal keeps its own conversation. Its *Needs you* section links to Now instead of drawing its own list. |
| Library, Automations, Settings | unchanged | unchanged | Settings' placeholder *General* section is removed until it has content. |

**D4.** No link breaks. `/floor`, `/overview` and `/inbox` keep resolving:

- `/floor` redirects to `/work`.
- `/overview` redirects to `/now`.
- `/inbox` redirects to `/now?show=needs`.

`parsePlace` (`model/place.dart`) maps the old paths to the new places, and
`test/model/place_test.dart` asserts every legacy path. The router has its own
tests (`architecture.md` §3.3). (`route-parity.md` is about the bridge's HTTP
routes, not the Studio's page URLs, and does not change.)

**D5.** The sidebar (desktop) is labelled.

- **Top:** the Marshal mark and a *Search or run a command ⌘K* field.
- **Places:** Now, with the count of what needs you; Work, with the open
  count; Conversations; Pull requests, with the ready count; Marshal; Library.
- **Projects:** each with its open count. Choosing one filters Now and Work.
- **Hosts:** at the foot, each with a status dot and lanes in use ("3/4"). An
  unreachable host is red and says for how long ("down 4m").
- **Settings:** last.

The sidebar collapses to an icon rail on request (`⌘\`) and below
`Layout.medium`. Every rail icon has a tooltip.

Hosts move into the sidebar because their reachability is a standing fact
about every item. That replaces today's host pills in the Floor header and the
*Capacity* column on Overview.

## 4. The row: `WorkRow`

**D6.** One row component draws a work item, an ask or a stopped item in every
list: Now, Work, the phone lists, and Triage's *Up next*. It replaces the
Floor's list row and Overview's needs-you cards. `ThreadRow` stays for
conversations, and `PrCard` for pull requests on their own place.

Anatomy, left to right on desktop:

| Part | Rule |
|---|---|
| Status dot | The group's colour (§2 of the design system: `warn` needs you, `err` stopped or failed, `active` running, `ok` ready). |
| Title | `bodyStrong`, one line, ellipsised. |
| State sentence | `small`, one line on desktop and up to two on a phone. It is the bridge's sentence (D2): the question itself for an ask, the cause for a stopped item, what the worker is doing for a running item. It uses `err` colour when stopped and `fg` when it needs you. |
| Stage marker | Five 14×4 px segments: done is `ok`, the current one takes the row's colour, the rest are `border`. **No labels.** A tooltip names the stage and round ("Implement · round 1 of 3"). It is hidden below `Layout.narrow` except on the item page. |
| Where | Project · host, `small` `muted`. It is dropped when Now is filtered to one project. |
| Age | How long it has waited, or run. `caption` mono. |
| Actions | At most two inline buttons: the primary and one secondary. An ask with two choices shows both choices. An ask with more choices shows *Answer*, which opens the detail. A running row shows none. |

**D7.** On desktop, clicking a row (anywhere but a button) selects it and opens
its detail beside the list (§5.2). On a phone, tapping a row opens the item
page (§8.2). On either, the inline buttons act in place and never navigate.

## 5. Now (desktop)

### 5.1 Layout

**D8.** There are three panes at or above `Layout.medium` (1080 px):

- the sidebar (212 px, or 52 px as a rail);
- the list (flexible, at least 480 px);
- the detail pane (400 px).

Between `Layout.narrow` and `Layout.medium`, the detail opens as a sheet over
the list's right edge, and the sidebar is a rail. Below `Layout.narrow`, the
phone layout applies (§8).

The header has the title, then one status sentence: "**3 need you** ·
**1 stopped** · 4 running · 1 ready to merge". Each count is a link that
scrolls to its group. Spend today, in mono, and *New work item* sit at the
right.

### 5.2 Groups

**D9.** The list is grouped in this order. An empty group is not drawn.

1. **Needs you:** every ask the Inbox model merges today (`AskKind`: agent
   approvals and questions, intake, a work item's four person-waits, plan
   reviews, review-bot drafts, network holds, failed-fix offers). The order is
   blocking-others first, then oldest first.
2. **Stopped:** work items that stopped, failed or are stuck past the bridge's
   warning threshold, each with its cause.
3. **Running:** work with a live worker, most recent activity first.
4. **Ready to merge:** pull requests and work items ready for a person to
   merge.
5. **Done today:** collapsed by default, showing its count.

`?show=needs` scrolls to and expands *Needs you* only. That is what `/inbox`
redirects to.

### 5.3 The detail pane

**D10.** The pane shows the selected row's item. Its contents, top to bottom:

- **Header:** a tone label ("Question from the implementer", "Stopped",
  "Approval"), with *Open full page ↗* at the right.
- **Title**, then project · host · age.
- **The ask or the cause** in `reading` (14/1.55).
- **An excerpt**, where there is one: the command an approval runs, or the log
  lines a failure ends with. It is a code block of at most 8 lines, with
  *Show all* when there are more.
- **Every choice** the ask offers, as buttons, plus *Or answer in your own
  words* where the ask takes text.
- **Properties:** stage and round, priority (with what it inherited from),
  model, branch, PR, spend. This is a `PropertyList` (§9.3).
- **Latest:** the three newest activity lines, in words, with *All activity →*.

Selecting a row puts the selection in the URL (`/now/<host>/<id>`), so a
reload, Back and a pasted link all restore it. When an ask is answered from
the pane, the selection moves to the next row in the same group, and to the
next group when that one is empty.

### 5.4 Empty and other states

This place follows design system §7: loading, empty, stale, error, unavailable.

- **Empty** says "Nothing needs you" and shows running and ready work, if
  any; it never shows a blank page.
- **Stale** shows each host's age in the sidebar.
- **Unreachable** shows the host's items with their last-known state, marked
  stale.

## 6. The work-item page

**D11.** The item page and the detail pane are one component at two widths:
the page adds the tabs and the property column. Anatomy:

- **Breadcrumb:** project / Work / id. The id is mono and copies on click.
- **Title row:** the title (`heading`), the state chip (`Stopped`,
  `Needs you`, `Running`, `Ready`), the primary action, at most one secondary,
  and `⋯` for the rest.
- **Meta line**, one line in `small`: stage marker · stage and round · host ·
  model · PR link · spend.
- **Tabs:** Overview · Transcript · Changes *n* · Checks *n* · Plan.
  - Overview is the default.
  - The others are the existing inspector views, moved here; they no longer
    sit at the bottom of the page.
- **Overview's main column:**
  - **Why** (D12).
  - **Plan:** a checklist with ✓ done, ✕ where it stopped, ○ pending, and a
    duration for each step.
  - **Agents:** a table of role, model, last action and time. Each row opens
    its transcript.
- **Property column (250 px):**
  - **Properties:** priority, rounds, branch, checks, who started it and when.
  - **Needed by / Needs:** the items it depends on, and the items that depend
    on it.
  - **Activity:** the five newest events, in words, with *All activity →*.

**D12.** The **Why** block leads the Overview whenever the item waits on a
person, has stopped or has failed.

- It says the cause in a sentence, from the bridge (D2), and shows the
  evidence excerpt (as in D10).
- For a question, it is the question with its choices, which is today's
  `AskCard` restyled.
- When the item is running or done, there is no Why block. The Plan leads.

**D13.** The cards that each hold one fact (*Now*, *Rounds*, *Priority*) are
removed. Their facts live in the meta line and the property column. *Rounds*
gets its own section only when a round has a recorded cause.

## 7. Work

**D14.** Work is the Factory Floor renamed, and rebuilt on `WorkRow`.

- Its List view groups by *Waiting on*, *Programme* or *Stage* as today. The
  grouping control moves into the list header as one dropdown, replacing the
  three chips that took a full row.
- *Timeline* and *Queue* stay as they are apart from the type and spacing
  changes in §9. The duplicate *Timeline →* button above the tabs is removed.
- The factory's status ("Running", "Paused by …", "Restarting") stays in the
  header.
- The meaningless zero facts go: "Unknown", and "Lost now 0" when it is zero.
- The worker rack stays at the foot of Work, expanded by default. Now has no
  rack (§12.1).
- Selecting a row opens the same detail pane as Now (D10).

## 8. Phone

Below `Layout.narrow` (760 px). Everything here is checked at
`Layout.phone` (390 px).

### 8.1 Chrome

**D15.** A bottom tab bar with five tabs: **Now** (with the needs-you count),
**Work**, **PRs**, **Chats**, **More**. More holds Marshal, Library,
Automations, Settings and hosts.

- The bar is 76 px including the home-indicator inset, with icons and labels.
- It replaces the drawer and the header rows of controls.

Each place has a large title (28/600) that collapses to a 17 px bar title on
scroll. A search button and a *New work item* button sit in the title row.
Filters (all hosts, all projects) live in a sheet behind one button.

### 8.2 List mode

**D16.** Now and Work are the same grouped lists as on desktop, with `WorkRow`
in its narrow form:

- the title on one line;
- the state sentence on up to two lines;
- the age at the right;
- no stage marker and no *where* column. The project shows only when more
  than one project is shown.

An ask with one or two choices draws them as 36 px pill buttons under its
sentence. The row stays 44 px or more tall wherever it can be tapped.

**D17.** Swipe actions on rows that have them:

- **Leading swipe** (right): open the item.
- **Trailing swipe** (left) reveals the row's two inline actions, primary on
  the outside. A full swipe runs the primary action. A full swipe never runs
  a destructive or irreversible action (discard, merge, deny); those need the
  revealed button tapped.

Long-press opens the row's actions as a sheet, replacing the `⋯` menu.

**D18.** The phone item page:

- **Top:** back to where you came from; the state chip and project · host; the
  title (22/600); the stage marker with stage and round.
- **Tabs:** a scrollable tab row (Overview, Transcript, Changes, Checks).
- **Overview:** the Why block, then the plan, then the properties as a
  two-column list.
- **A pinned action bar** at the bottom holds at most two buttons: the
  primary fills the remaining width, and the secondary sizes to its label.
  Everything else is behind the top-right `⋯`.

### 8.3 Triage mode

**D19.** Triage is a deck of everything that needs a person: the *Needs you*
group, then the *Stopped* group. Each card is answered in place. It is a mode
of Now, not a place of its own.

Ways in:

- *Go through N* at the head of *Needs you* on the phone.
- A notification tap, which opens the deck at that ask (D21).
- The app badge.

Triage is phone-only (§12.3).

**D20.** The deck:

- **Header:** back to Now, "1 of N · needs you", and *Full item* (which opens
  the item page and returns to the deck).
- **A progress strip** with one segment per card.
- **One card**, showing its kind and age; project · item title; the question
  or cause at 20/600; context in `reading`; and an excerpt (at most 6 lines)
  where there is one. The next card is drawn as a lip under it, so the deck
  reads as a stack.
- **Answers are in the lower part of the screen**, within thumb reach:
  - the primary at 52 px;
  - other choices at 50 px;
  - then *Answer in words* (which opens a composer sheet) and *Skip for now*
    side by side at 44 px.
- **Swiping**: left goes to the next card, right to the previous. Skipping
  moves the card to the end of the deck; nothing is dismissed by swiping.
- **Live updates:** a card answered somewhere else (desktop, the TUI) leaves
  the deck with a one-line notice ("Answered on desktop"). A new ask joins the
  end, and the count updates.
- **After answering**, the next card slides in. The answer stays *sending*
  until the stream stops reporting the ask (the Inbox's rule today), and a
  refusal brings the card back with the bridge's reason.
- **The end of the deck** says "All clear" and shows one line of running and
  ready work, with *Back to Now*.

On Now in Triage mode, below the current card: *Up next* (the next three cards
as compact rows), then one strip, "4 running · 1 ready to merge · build-arm
down", that opens the list.

### 8.4 Notifications

**D21.** A push notification (`unifiedpush` and `flutter_local_notifications`,
as today) carries the ask's host and id, and tapping it opens Triage at that
card.

Notification actions are offered where the platform supports them:

- For an approval: *Approve once* and *Deny*, except for an approval whose
  permission rule is *always ask*, which offers none (§12.2).
- For a question: up to two choices.

Every action requires the device to be unlocked (`authenticationRequired` on
iOS; the equivalent on Android). A notification action never takes a
destructive or irreversible choice; it opens the deck instead.

Notifications are grouped per host. Their text is the ask's own sentence, cut
at the platform's limit.

## 9. Design-system changes (Ember v3)

These land first (phase R0), as one pull request that changes
`design-system.md`, `tokens.dart`, the kit, the gallery and the goldens
together (§10 of the design system).

### 9.1 Type

| Role | Today | v3 | Use |
|---|---|---|---|
| `largeTitle` | — | 28 / 600 | A phone place's title (new) |
| `heading` | 20 / 600 | 20 / 600 | Page title on desktop |
| `title` | 15 / 600 | 16 / 600 | Item title in the detail pane, a deck card's title at 20 on phone |
| `reading` | 14 / 400 / 1.55 | 15 / 400 / 1.5 | The ask, the cause, prose |
| `body` | 13 / 400 | 14 / 400 | Default |
| `bodyStrong` | 13 / 600 | 14 / 500 | A row's title |
| `small` | 12 / 400 | 13 / 400 | State sentence, properties |
| `caption` | 11 / 500 | 12 / 500 | Ages, chips |
| `label` | 11 / 600, uppercase, tracking 0.6 | 12 / 600, sentence case | Section labels |
| `mono` | 12 / 400 | 12 / 400 | Code, commands, ids, durations, money — **only** these |

Below `Layout.narrow`, `Ember` serves the same roles one step up (`body` 15,
`small` 13, `caption` 12), chosen by window width in one place. Screens keep
naming roles, never sizes, so nothing below 12 px appears on a phone.

### 9.2 Space, borders and surfaces

- **Groups are separated by space and a section label**, not by a bordered
  box. A list group is not wrapped in a border.
- **A border marks a whole object**: the detail pane's edge, a deck card, the
  Why block (which takes the tone's border: `attention` or `failing`), a code
  block. Never a card inside a bordered section.
- **Fills:** the detail pane and the deck card are `card`; lists sit on `bg`.
  The selected row is `selected`, and a hovered row is `hover`.
- **One-fact cards are not allowed.** A fact is a `PropertyList` row or part
  of the meta line.

### 9.3 New kit components

Each one gets a design-system entry, a gallery specimen, goldens, and a
`kit/<component>_test.dart`.

| Component | Replaces | Notes |
|---|---|---|
| `WorkRow` | The Floor's list row, Overview's needs-you cards | D6; wide and narrow forms, with swipe in the narrow form. |
| `StageMarker` | `StageStrip` in rows | Five segments, no labels, with a tooltip. `StageStrip` stays for the item page's wide header if wanted. |
| `DetailPane` | — | D10; the shell gives it a side or sheet presentation by width. |
| `PropertyList` | One-fact cards | A key/value grid; a value may be a link or mono. |
| `WhyBlock` | The stopped and failure `AskCard` variants | D12; it takes a tone and holds the sentence, an excerpt, and the actions. |
| `SwipeRow` | — | D17; respects Reduce Motion by revealing the actions without sliding. |
| `TriageDeck` / `TriageCard` | — | D20. |
| `TabBarBottom` | The phone drawer | D15. |
| `ActionBar` | Phone pages' scattered buttons | D18; pinned, at most two buttons. |
| `CommandPalette` | — | R7: every place, every visible item, every action an item admits now, searched by words. |

`AskCard` stays the one component for an ask (design system §1.5). It is
restyled to the new type, and `WorkRow`, the detail pane and the deck card
compose it rather than drawing a second version.

### 9.4 Motion

New tokens: `Motion.fast` 120 ms, `Motion.base` 200 ms, `Motion.emphasized`
300 ms, and one standard curve (`easeOutCubic`).

| Moment | Motion |
|---|---|
| A group expands or collapses | Size, `base` |
| A row is inserted or removed (a new ask, an answered ask leaving) | Fade and size, `base` |
| The detail pane changes item | Crossfade, `fast` |
| The deck advances | The card slides out and the next rises from the lip, `emphasized` |
| An answer is sent | The button shows *sending*, then the row leaves |

Under Reduce Motion, every one of these becomes an immediate change, and the
end state is the same (design system §9).

## 10. What goes

| Removed | Where its content goes |
|---|---|
| Overview | Now. Its capacity goes to the sidebar's hosts; its spend to the Now header and *Usage and audit*; its PR cards to *Ready to merge* and Pull requests. |
| The Inbox as its own place | Now's *Needs you* (`/inbox` redirects). |
| The Floor's header host pills and *Lost now 0* | The sidebar's hosts; zero facts are dropped. |
| The *Timeline →* button above the tabs | The Timeline tab. |
| One-fact cards on the item page | The meta line and the property column. |
| Raw event codes under activity lines | *Details* disclosure only. |
| Settings › General placeholder | Nothing, until it has content. |
| Marshal's own *Needs you* list | A link to Now filtered to Marshal's work. |

## 11. Acceptance criteria

Each criterion is checked by a widget test or by the ui-shots sweep at 1440
and 390 px. Each new screen is registered in `app/test/support/screens.dart`
with fixtures for every §7 state.

1. **Answering in place.** From Now on desktop, any ask with at most two
   choices is answered in one click, without leaving the list. Any other ask
   takes two clicks: select, then answer.
2. **Seeing why.** A stopped item's cause can be read on its row and at the
   top of its page, without opening a menu.
3. **Opening without losing your place.** Opening an item on desktop keeps the
   list and its scroll position. Back restores the selection.
4. **From the lock screen.** On a phone, a notification leads to a sent answer
   in two taps or fewer: tap, then choose. An unlocked notification action
   does it in one.
5. **No hidden essentials.** No menu leads to another menu. Every action a
   status's `actions` list admits is reachable from the row, the pane or the
   item page's `⋯`, and from the palette (R7).
6. **No internals.** No event code, raw journal kind or zero count appears
   outside a *Details* disclosure. A test greps the rendered tree of each
   registered screen for the event-kind vocabulary.
7. **Sizes.** No text under 12 px anywhere, and none under 13 px on a phone.
   Every touch target on a phone is 44 px or more (the overflow and design
   rule tests are extended).
8. **Links.** Every path `parsePlace` accepts today, the legacy ones included,
   resolves to its place (`place_test.dart` and the router tests).

## 12. Decided after review (2026-12-21)

1. **The worker rack is on Work only.** Now's *Running* group carries the same
   facts; Now draws no rack (D14 amended).
2. **Notification actions skip "always ask" approvals.** An approval whose
   permission rule is *always ask* offers no lock-screen action; tapping the
   notification opens the deck (D21 amended).
3. **No desktop Triage deck for now.** Triage is phone-only in R6; `t` and the
   palette entry are not built (D19 amended).
