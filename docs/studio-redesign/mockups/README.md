# Studio redesign — mockups

These are the approved mockups for [`../design.md`](../design.md). They are
the picture a UI task builds towards. Each one comes in two forms:

- a **PNG** at 2× (desktop 2880×1800, i.e. 1440×900; phone 780×1688, i.e.
  390×844), for looking at; and
- a **static HTML** copy of the same screen, for reading. Every size, gap,
  colour and string in it is written out (inline styles plus one short
  `<style>` block, with no scripts), so the exact
  values can be read as text.

Both were rendered from the private design canvas
(<https://claude.ai/artifact/KetmEEhwfd61qeEHLQu4rM>) with headless Chromium.
The rejected directions (roomy desktop, phone cards) are not copied here.

| File | Shows | Spec |
|---|---|---|
| `desktop-now-stopped.png` / `desktop-now.html` | Now at 1440: labelled sidebar with hosts, grouped list, the detail pane with a **stopped** item selected | D5, D6, D8–D10 |
| `desktop-now-question.png` | The same, with a **question** selected: the full question, both choices, *answer in your own words* | D10 |
| `desktop-now-approval.png` | The same, with an **approval** selected: the command excerpt and *Approve once* / *Deny* / *Always allow* | D10 |
| `desktop-work-item.png` / `desktop-work-item.html` | The work-item page at 1440, with the Work list on its left, the Why block, plan, agents and the property column | D11–D13 |
| `phone-now-list.png` / `phone-now-list.html` | Now on a phone in List mode: large title, grouped rows, inline answers, a row mid-swipe, the tab bar | D15–D17 |
| `phone-work-item.png` / `phone-work-item.html` | The phone item page: Why, plan, properties, the pinned action bar | D18 |
| `phone-now-triage.png` / `phone-now-triage.html` | Now in Triage mode: one card with answers in thumb reach, *Up next*, the one-line strip | D19, D20 |
| `phone-triage-stopped.png` / `phone-triage-stopped.html` | A stopped item as a deck card, with its actions | D20 |

## How a task uses them

**The mockup decides the layout. The spec and the tokens decide the values.**

The mockup decides where things are: what is shown, in what order and
grouping, which text is loud and which is quiet, and where the actions sit.

The spec's numbers win wherever the two differ: type sizes (`design.md` §9.1),
spacing (`Space`), colours (`Ember`), radii, and the touch-target minimum. The
mockups were drawn at today's type sizes, one step smaller than Ember v3.

Never copy a number out of the HTML into Dart. Find the token it corresponds
to. When none does, the kit lacks something: extend the design system
(design-system §10), don't hard-code it.

Data in the mockups is made up. The real screen shows the bridge's words
(`design.md` D2).

Some states have no mockup: an empty Now, a loading pane, Triage's "All
clear". For those, follow the spec and the visual language of the nearest
mockup. Do not invent a new pattern.
