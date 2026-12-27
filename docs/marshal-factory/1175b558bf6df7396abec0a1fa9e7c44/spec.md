# Work list follow-ups

Small faults found when *Work is one list* (#877) was opened with live data, the notes its review left, and one older list that
says the wrong thing.

## What is wrong

1. **"Merged today" misses most of the day's merges.** The list the Studio and the terminal's fleet screen read leaves out every
   closed item unless an open one needs it. On 27 December it said 1 where 15 had merged, and said 15 only after a visit to
   Factory view, which asks for all closed items.
2. **Factory view's timeline can stay on its placeholders for ever.** It asks for timelines once, when the view opens. Opened by
   a reload or a link, no item has loaded yet, so it asks for none and never asks again. Opened from the menu, the closed items
   that arrive a moment later are drawn without their time.
3. **A new range is read with the old one's window.** Choosing *3 d* asks for the range the page had before the press.
4. **Factory view on a phone has no way back** on the page. The tab bar's *Work* is the only one.
5. **"Left for a person" lists the factory's own steps.** Most finished items say "Push, delivery PR CI and review are the
   factory's steps", so the few real steps, such as a check on a real phone, are easy to miss.
6. **Small notes from the review:** the set tag is wider than its token, a cut tag has two tooltips, a queued row says its number
   twice to a screen reader, a filtered group can show an unreadable item of another set, unreachable code, and comments that
   name views that are gone.

## Decisions

- **F1.** The default summary list holds the items closed within the last day, as the whole-record list already does. A client
  still decides what "today" is in its own time zone. Older closed items stay out unless an open item needs them. No route,
  parameter or wire field changes, so an older daemon and an older Studio keep working with each other.
- **F2.** While Factory view is open, its timelines are read again whenever an item that needs one joins the list. An item that
  leaves asks for nothing.
- **F3.** A range is read with the range that was pressed.
- **F4.** A phone's Factory view starts with the same *Work* back link an item's page has.
- **F5.** The factory's own steps are never listed as left for a person. The report's instructions say so, and the bridge drops an
  entry made only of words about pushing, the pull request, its CI and its review. An entry that names anything else is kept
  whole: showing one line too many is better than hiding a real step.
- **F6.** The review's notes in point 6 are fixed as they are described.

## Not in this work

- Lists already stored on finished items. They keep their words.
- Parked workers stay in one group at the end of the workers panel, as the design system says; with several hosts each parked row
  names its host.
- Leftover test programs after a worker ends, which need their own plan.
