# The factory looks at the screens it builds

## Why

Only the reviewer of a factory item is told to render a changed screen and open the pictures. The
implementer is told nothing, so a clipped label or an empty panel is found a review later and costs a
round. Tests with fixture callbacks also cannot see a control that is wired to nothing: an early phone
shell looked finished and had buttons that did nothing.

## Decisions

- **L1. The implementer looks before it hands over.** For a visible change it renders the screens it
  touched and opens every picture: the ready state and every other state the screen owes, at 390 and
  1440, in light and dark. It fixes what is wrong and looks again. Its report names what it viewed.
- **L2. A model that cannot see pictures says so.** It still renders, so that a screen which fails to
  render is found, and it reports that nobody has looked.
- **L3. One command renders everything a review needs.** `scripts/ui-shots.sh --review NAME…` sets
  every state, both widths and both brightnesses, so no worker composes variables by hand.
- **L4. Pressing a control does something.** A test starts the real Studio over the fake bridge, opens
  each place, and presses every enabled control. A press must change the screen, the address, the
  focus or the clipboard, or send a request. One that does none of these fails the test by name.
- **L5. A guide for building screens** ships as a repository skill, short enough to read each time:
  where the kit, tokens and fixtures are, the order to work in, and the faults that keep coming back.

## Not included

- Judging taste. The reviewer and the person still do that.
- The terminal's screens.
