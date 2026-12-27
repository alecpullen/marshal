# Nothing in the Studio is left unexplained

Text that is cut off says itself in full, a button that cannot be pressed says why, and a relative time says the exact
one. A test keeps it that way on every screen.

## Why

The design system asks for a tooltip on every icon-only control, dot, chip and bar, and a test enforces it on every
registered screen. It asks for nothing else, so these are missed. A count over the first case of each registered screen, at 390 and 1440
wide, at `bff4a4a6`, found:

| What | Places drawn with no tooltip |
|---|---|
| Text cut off with "…" | 277 |
| Buttons that cannot be pressed and do not say why | 128 |
| Relative times and durations | 439 |

One place is counted once for each screen and width that draws it, so the number of causes is far smaller. Some disabled
buttons are only disabled because a test's sample data gives them no action. Most of the third row is durations of
finished steps, which need no exact time.

## Decisions

- **T1. Cut text says itself.** Wherever text is shortened with "…", resting on it (or holding it on a touch screen)
  shows all of it. Text that fits has no tooltip, because a tooltip does not repeat what can be read.
- **T2. One piece does it.** The kit gets one widget for text that may be cut, and nothing else in the app may cut
  text. A source rule enforces that, so a new screen cannot forget.
- **T3. When not.** No tooltip where the whole text is one press away in the same place (an excerpt with *Show all*, a
  message box, a phone's list row, whose hold shows the item's outline) or where an outline already says it.
- **T4. A disabled button says why**, in a few words that tell the person what would enable it: "Nothing has changed",
  "Give it a name first". Where the reason is already in words beside the button, there is no tooltip. A button that
  names what is under way ("Sending…") needs none.
- **T5. A reason is the true one.** It comes from the condition that disabled the button. When several could apply, the
  first the person can act on is said. No button says "Not available".
- **T6. An age says the exact time.** On rows and headers where "5h" means *since when*, the tooltip gives the exact
  time the way the app already words it. A duration ("41s" on a finished step) is not an age and has none. When no time
  is known, there is none.
- **T7. A button with words that can be pressed gets no tooltip.** Its label is its name, and the design system says a
  tooltip does not repeat visible text.
- **T8. The test covers it.** The tooltip test also fails on cut text, a disabled button or an age with no tooltip, on
  every registered screen at every width it uses, with no list of exceptions.

## Not in this change

The work item outline (`work-item-outline`, which this follows), rewording tooltips that exist, the terminal app, and
any change to a daemon.
