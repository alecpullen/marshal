---
name: marshal-building-screens
description: Use when building or changing a Studio screen in app/lib/src/ui/ — before you write the screen, so the model, the fixtures, the pictures and the tests come in the order that keeps them honest. Read before any visible change to the Studio.
risk: workspace_write
---

# Building the Studio's screens

A screen here is looked at, not only tested. Read
`docs/studio-flutter/design-system.md` first — it is normative — then the
nearest existing screen in `app/lib/src/ui/` and copy its shape. The kit is
`app/lib/src/ui/kit/kit.dart`, the tokens `app/lib/src/ui/tokens.dart`, the
fixtures `app/test/support/screens.dart`.

## Order of work

1. **Model and its tests.** Put the state and what it derives in
   `app/lib/src/model/`, and pin it in `app/test/model/` before any widget.
   The screen then draws facts instead of inventing them.
2. **The screen, from the kit.** Build from `kit.dart` and `tokens.dart` only.
   If the kit lacks a piece, extend the design system first (its §10): the
   document, the kit, the gallery and the goldens together. Never a one-off in
   a screen.
3. **Fixtures for every state.** Register a new screen, or a new state of one,
   in `app/test/support/screens.dart` with fixture data for ready and for the
   loading, empty, stale, error and unavailable states it owes. A screen that
   is not registered cannot be rendered or looked at.
4. **The pictures.** Run `scripts/ui-shots.sh --review` with the names of the
   screens you touched, open every PNG it prints with `image.view`, and fix
   what you see. Render again and look again after a fix. With no `image.view`
   tool, still render and say in your report that nobody has looked.
5. **The tests of what it does.** `flutter test` for the screen's behaviour —
   what a press does, what the states say — once the screen looks right.

## Faults that keep coming back

Look for each of these in the pictures and in the code:

- Text cut off, or wrapped to two lines, at 390 wide.
- A control wired to nothing: no dispatch, no callback, a `default: return`
  swallowing the action.
- A name the rest of the Studio has stopped using (an old label for a place or
  an agent).
- An id shown to a person where a title belongs.
- A missing empty, stale or error state; or an empty panel where the read
  failed instead of the unavailable state.
- Two primary buttons on one screen.
- A count that disagrees with the list beneath it.

## What to run

- `scripts/ui-shots.sh --review NAME…` — every state, 390 and 1440, light and
  dark, for the screens named.
- `cd app && flutter analyze`
- `cd app && flutter test <the tests of the screens you touched>`
- `cd app && flutter test --update-goldens test/gallery_test.dart` only when
  the kit changed, and only on Linux (the goldens are pinned there). Commit
  only the files of the sections you changed; if others changed too, find out
  why first.
