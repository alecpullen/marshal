# Studio: a work item's row without pills

## The problem

A work item's row can carry three kinds of pill under its sentence: a warning ("reviewer
turn running 16m (usual 9m)"), a priority ("↑ High") and "Moved · 5m ago". They say three
different kinds of thing in one shape, they are the heaviest thing in the row, and rows
jump between two, three and four lines. The user has asked for them to go, and chose the
version called "B. Labelled" from a picture of three.

## Decisions

- **R1. Two lines.** On the desktop a row is always two lines: the title and its age, then
  the sentence and a small tail at the right. Nothing in a row is drawn as a pill.
- **R2. Priority is a word** in the tail: "Urgent" in `err`, "High" in `fg`, "Low" in
  `muted`. Normal shows nothing. A priority raised by another item reads the same, and its
  tooltip says which item raised it, as the pill's does now. A finished item shows none.
- **R3. Moved is a dot** at the very end of the tail, in `accent`, like unread mail. Its
  tooltip has today's words: what changed, and when. It clears as the mark clears today.
  The dots of all rows line up, with or without a priority beside them.
- **R4. A warning is part of the sentence**, and only one is shown, the most serious, then
  in this order:
  - a turn running long: "Reviewing for 21m, usually 9m", with "usually 9m" in `needsYou`'s
    ink;
  - a repeated finding: "same finding in 3 reviews";
  - one round left: "last repair round".
  Where a long turn does not fit the width the row has, it is said without who is doing
  what ("21m, usually 9m"), and where even that does not fit, as the usual time alone, so
  "usually 9m" is the last thing lost; the whole phrase stays in the tooltip and the label.
  The width is measured, in every grouping.
  The item's page says all of them in sentences: "Reviewing for 21m. This usually takes
  9m.", "The same finding has come back in 3 reviews.", "This is the last repair round."
  A row that needs a person or has stopped keeps
  its own sentence and shows no warning: what it asks comes first.
- **R5. A long turn is really long.** It is reported when it has run for more than twice the
  usual time **and** for ten minutes or more. The usual time counts only turns in which the
  worker did its work, so it is not pulled down by steps that ended at once.
- **R6. Room.** The tail never shrinks and is never cut. The sentence gives way first, with
  its full text as a tooltip when it is cut. Nothing overflows at 130% text.
- **R7. The phone** uses the same tail on the sentence's line, and its row is no taller than
  today's row without pills. A sentence of two lines keeps the tail on the first.
- **R8. Said aloud.** A row's label gains the priority in words, then "moved" and what
  changed, then the warning. Colour and the dot are never the only sign.
- **R9. The same everywhere a work item's row is drawn**: Work, Now, the project page and
  the phone. The priority control and the pills in dialogs and on the item's page stay.

## Acceptance

1. In Work's list no row is taller than two lines, whatever its priority, mark and warning.
2. Side by side with option B of the picture, light and dark, the rows match in what is
   shown, where, and in what order.
3. A two-minute turn is never reported as long, and a sixteen-minute one that is usually
   nine is not either, being under twice; one that is usually five is.
4. Every fact a pill carried can still be read: in the row, its tooltip or the item's page.
5. The row says all of it to assistive technology.

## The list around the rows

- **W-a. Tabs, not a dropdown.** The grouping at the head of Work's list is the kit's
  `Tabs`: *Waiting on*, *Programme*, *Stage*, always in sight, one press each, the current
  one underlined. Each says what it groups by in its tooltip. The choice is remembered and
  the palette's entries work as before. They keep one line: at large text they are drawn
  smaller and whole, never wrapped or cut. Another tab puts the list at its top and keeps
  the open item open and highlighted. With a tab focused, left and right move between
  them; `j` and `k` stay with the list. Between `Layout.narrow` and `Layout.medium` the
  list alone has the same tabs. The phone keeps its button.
- **W-b. Workers at the foot.** The *Workers* section is fixed to the bottom of the list
  column, the column's full width, on `surface` with a hairline above it. It is in the same
  place whether the list is short, long, empty, loading or in error, on all three tabs; the
  list scrolls above it. Folded it is one line. Opened it grows upwards to at most half the
  column and scrolls inside itself, under a heading line that stays put. Its fold is
  remembered. Opening or closing it moves neither the list nor the open item (a list
  scrolled to its very end follows the room it gains). While the factory has not been read
  it says so rather than counting none.
- **W-c. No menu over the list.** Under the shell's bar the head of the list is the tabs
  alone, across the column, and each control has one home:
  - the views, *Items*, *Timeline* and *Queue*, are a switch in the top bar beside the
    title, a menu naming the view on screen where the bar is tight;
  - project and host narrow through one filter in the bar, which says what is in force and
    clears it; the list draws no chip for it, except where the bar is too tight to show the
    filter and keeps it in its `⋯`;
  - *Pause* or *Resume the factory* and *Change models…* are one menu in the bar, *Factory
    controls*. *Resume* stays in the paused banner too;
  - plan usage is the bar's usage indicator, and on a phone Settings;
  - *Approve drafts together* is in *Factory controls* only when no one ask in the list
    covers every draft. Drafts waiting to be approved are never rows, so no group head
    holds them.

  The phone keeps its `⋯` for the factory's controls; its views and filters are on the
  page, as before.
