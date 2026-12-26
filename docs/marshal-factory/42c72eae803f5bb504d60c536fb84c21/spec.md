# Open link: an address the Studio shows can be opened from it

## Problem

A work item that waits for an approval in Argos shows the address and *Copy link*. To approve it, a person
copies it, opens a tab, pastes it and goes. The Studio cannot open an address outside itself at all.

The same gap has left **Open on forge** drawn and switched off on every pull request since it was built
(`docs/studio-flutter/f5-pull-requests-and-ci.md`: "the app's lanes have no URL opener … a later phase with a
browser integration wires it").

## Design

- **D1.** Where the Studio shows an outside address with *Copy link*, it also offers **Open link**, first. One
  press opens the address in a new browser tab. *Copy link* stays as it is.
- **D2.** That covers the check that waits for a person on a work item, the Preview tab, and the result of
  shipping an agent's work. The three draw one shared piece, so they stay alike.
- **D3.** The address is on its own line and the two buttons are under it, so a long address and both buttons fit
  a 390 px phone.
- **D4.** **Open on forge** opens the pull request, on every card and review head that has its address.
- **D5.** Only a full `http` or `https` address with a host is ever opened. Anything else gets no Open button,
  and Open on forge stays off.
- **D6.** In a browser the tab is opened in the same moment as the press, because Safari blocks one opened later.
  The new page gets no hold on the Studio's own page. In the desktop app the address goes to the person's
  default browser.
- **D7.** A build that cannot open an address, which today is the Android app, draws no Open link button, and
  leaves Open on forge off. *Copy link* is still there.

## Non-goals

- Opening links inside an agent's prose.
- Opening an address on Android, which needs a platform plugin.
- The share sheet, whose address is for sending to someone else.
- Approving in Argos from the Studio.
- Any change to the daemon or the wire.

## Acceptance

- On a phone and on a desktop, one press from the item page lands on the Argos build.
- One press on *Open on forge* lands on the pull request.
