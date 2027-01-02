# Studio redesign: dense desktop, list-and-triage phone

Status: **proposed**, 2026-12-21. Written against `main` at `f7444ecb0`.

The Studio (`app/`) began as a quick prototype and grew by iteration. It is
well built underneath — tokens, a kit, and tests that hold both — but people
find it slow to use:

- Important information sits inside menus, sometimes menus inside menus.
- It takes several clicks to find out what is going on.
- Information that matters is hard to reach, while information of little use
  is easy to read.

This redesign fixes how the Studio is organised and how it looks. It also
makes the phone a first-class way to run the factory away from the desk.

## Documents

| Document | What it decides |
|---|---|
| [`design.md`](design.md) | The product spec. It covers: the visibility rule; the new places; the dense desktop layout (list beside detail); the work-item page; the phone's List and Triage modes; notifications; the Ember v3 changes to the design system; acceptance criteria. |
| [`architecture.md`](architecture.md) | The structure the screens need: `shell.dart` split into feature folders, a `StudioScope` instead of about 50 constructor callbacks, `go_router` instead of hand-rolled history, and how to migrate without breaking a link. |

| [`mockups/`](mockups/README.md) | The approved mockups as PNGs and static HTML, and the rule for using them: the picture decides the layout, the spec decides the values. |
| [`plans/`](plans/README.md) | One implementation plan per phase below. Its README defines *the visual loop*: each UI task looks at its mockup, renders its own result with `scripts/ui-shots.sh`, and compares the two. |

## Decisions taken before this spec

- **Desktop is dense, in the style of Linear.** A list and the selected
  item's detail sit side by side, with more on one screen and a clear
  hierarchy. The roomy, dashboard-style direction was mocked up and rejected.
- **The phone combines List and Triage.**
  - *List* is the dense list adapted for a thumb.
  - *Triage* works through what needs you one item at a time, and opens from a
    notification or from a button on Now.
  - The roomy card layout was mocked up for the phone too, and rejected: two
    asks filled the screen.
- **A new package is fine when it earns its place.** `go_router` is the first
  one this spec adopts (see `architecture.md` §3).

The mockups were drawn on a private canvas
(<https://claude.ai/artifact/KetmEEhwfd61qeEHLQu4rM>). Its *Desktop* page holds
A · Dense, and its *Phone* page holds 1 · List and 2 · Triage. The chosen
ones are committed in [`mockups/`](mockups/README.md), so a plan can point at
a file.

## Phases

Each phase is one or more pull requests, and each leaves `main` shippable.

| Phase | Scope | Depends on |
|---|---|---|
| **R0 Ember v3** | The design-system changes in `design.md` §9: type scale, spacing rules, motion tokens, and the new kit pieces with their gallery specimens and goldens. No screen changes. | — |
| **R1 Structure** | `architecture.md`: `StudioScope`, `go_router` carrying today's places unchanged, and `shell.dart` split into one folder per place. No visual change; every path `parsePlace` accepts still resolves. | — |
| **R2 Now, desktop** | The Now place with list and detail side by side. Overview and the Inbox redirect to it. | R0, R1 |
| **R3 Work item** | The rebuilt work-item page and its detail-pane form. | R0, R1 |
| **R4 Work** | The Floor becomes *Work*: its attention list is rebuilt from `WorkRow`, and its Timeline and Queue views are kept. | R2 |
| **R5 Phone List** | The bottom tab bar, Now and Work as phone lists, swipe actions, and the phone work-item page with its pinned action bar. | R2, R3 |
| **R6 Triage** | The Triage deck, the "Go through N" entry, notification taps that open it, and notification actions. | R5 |
| **R7 Palette and keys** | The ⌘K command palette over every action, plus list keys (`j`/`k`, `Enter`, `Esc`, `a`). | R2 |

R0 and R1 can run in parallel. R7 can land any time after R2.
