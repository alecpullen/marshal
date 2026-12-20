# Studio unslop: the design review's findings, fixed at their source

**Factory key** `studio-unslop`

A design review of the Studio (Dr. Unslopovich, [`review.md`](review.md)) walked
the Factory floor, Needs you, Pull requests, Overview, Settings › General, the
thread and a work item from the app's own widget-test renders, at 1440 (light and dark) and
390 (dark), plus the empty, error, stale, loading and unauthorized fixtures. It
scored the Studio 20/24 and raised three Noticeable findings and six Minor ones.
Every one of them is a defect against the design system the Studio already has
(`docs/studio-flutter/design-system.md`) or a repeated word where the screen
should say it once. This spec covers all nine.

Nothing here is a redesign. Each finding is fixed in the component or the
screen that carries it, so the same defect cannot come back through a second
caller.

## The findings

**Noticeable**

- `app/lib/src/ui/kit/stage_strip.dart:50-58` — the five stage words are
  `Expanded` `Text` widgets with no `maxLines` and no `softWrap: false`, so at
  the docked Floor inspector width and at 390 the current stage breaks mid-word
  ("Implemen" / "t"). design-system.md §3 says truncate with an ellipsis and
  never let text overflow its container.
- `app/lib/src/ui/factory/item_asks.dart:325-390` — for a decision ask the
  card's actions, including the free-text `Answer` button, are drawn above the
  `Field` labelled "Your answer" that enables them: a person sees a disabled
  button and only then discovers the input under the card, outside its border.
- `app/lib/src/ui/kit/dot.dart:63-90` — all four non-idle statuses draw the
  same filled circle, so on `order_card.dart:70` and `thread_row.dart:45` the
  status is carried by hue plus a hover tooltip only. design-system.md §6 and
  §2 promise "filled dot or check" for Ready and "filled dot or cross" for
  Failed, and §2 says status is never colour alone.

**Minor**

- `app/lib/src/ui/floor/floor_inspector.dart:184-215` with
  `app/lib/src/model/dag_model.dart:470-474` — a node with a pending decision
  carries the decision question as `node.detail`, so the same question appears
  twice in one 360 px panel: once as the ask card's title, once in the node
  card.
- `app/lib/src/ui/floor/floor_screen.dart:395-470` — the empty floor draws five
  "Nothing in this station" bays above a centred "No active work items on the
  factory floor.": the same emptiness is stated six times.
- `app/lib/src/ui/kit/ask_card.dart:132-141` — the meta `Wrap` with
  `spaceBetween` sits in a `Column(crossAxisAlignment: start)`, so it is
  intrinsic-width and the wait is not at the right end; it reads as part of the
  source ("… · Everyone waiting 12m").
- `app/lib/src/ui/floor/floor_screen.dart:1407` — "Click a worker to inspect
  transcript or copy TUI command" narrates the interface and says "Click" on a
  layout that touch devices use.
- Em dashes in short UI copy: `thread/thread_composer.dart:20`,
  `automations/watches_tab.dart:44`, `shell/new_project_sheet.dart:254`,
  `shell/shell.dart:3746-3747`, `floor/parked_transcript_body.dart:128`,
  `project/health_tab.dart:272`, `settings/models_section.dart:84`.
- `app/lib/src/ui/kit/order_card.dart:99-108` — the summary truncates with an
  ellipsis and has no tooltip, so the whole ask is only readable by selecting
  the card.

## D1 — Ready is a check and Failed a cross

`Dot` draws `Glyphs.checkmark` in `e.ok` for Ready and `Glyphs.xmark` in `e.err`
for Failed, inside the same `Tip` and `Semantics` that already names the
status. Needs you, Running and Idle keep the filled or hollow circle. The
mark's size is `Dot.size`, so a `Dot` stays 8 × 8 and every layout that holds
one does not move. design-system.md §6 already promises these shapes; no document
changes for it.

## D2 — A stage word stays on one line, whole in its tooltip

Every stage word in `StageStrip` is `maxLines: 1`, `softWrap: false`,
`overflow: TextOverflow.ellipsis`, and carries a `Tip` with the whole label, so
a word the strip had to cut is still readable (§3, §9). The strip still has one
`Expanded` word per segment, aligned under the segment it names.

## D3 — The answer field is inside the ask card, above its actions

For a decision ask, `ItemAsks` passes the "Your answer" `Field` through
`AskCard`'s `detail` slot (with the convergence findings, when there are any,
above it), so the field is inside the card's border and ahead of the button it
enables. The `Field` keeps its label, its hint and its rebuild-on-change. The
inbox's own reply field (`inbox/answerable_ask.dart`) is drawn only after its
Reply action opens it and is not changed.

## D4 — The Floor inspector stops repeating the decision question

When the node card draws a node with a pending decision and the ask card for
that decision is drawn above it on the same panel, the node card says "Waiting
on your decision" instead of `node.detail`. A node whose ask card is not drawn
(no asks on the view) keeps `node.detail`, so the question is never lost.

## D5 — The empty floor states its emptiness once

`PipelineBay` draws no placeholder when its `empty` text is empty, and the
Floor's `emptyOnly` layout passes an empty string: the five station headers and
their counts stay, so the assembly line is still visible, and the centred
"No active work items on the factory floor." with its action is the one
statement that the floor is empty.

## D6 — The meta row spans the card and the summary is whole in its tooltip

`AskCard`'s column stretches, so its meta `Wrap` takes the card's width and the
wait sits at the right end. `OrderCard`'s summary is wrapped in a `Tip` with the
whole summary text (skipped when the summary is empty, since §9 forbids an
empty tooltip).

## Rewritten copy

Every rewritten string is listed here so the wording is reviewed before it is
written:

| Where | Before | After |
|---|---|---|
| `floor_screen.dart:1407` | `Click a worker to inspect transcript or copy TUI command` | `Select a worker to inspect its transcript or copy the TUI command` |
| `floor_inspector.dart:213` | the decision question a second time | `Waiting on your decision` |
| `thread_composer.dart:20` | `This reply is on this device only — not saved yet.` | `This reply is on this device only, not saved yet.` |
| `watches_tab.dart:44-45` | `A watch an agent starts — a command, a job or a file — is listed here with what it does when it trips.` | `A watch an agent starts (a command, a job or a file) is listed here with what it does when it trips.` |
| `new_project_sheet.dart:254-255` | `$host clones with its own git setup — its SSH keys and credential helpers. Closing this sheet does not stop the clone.` | `$host clones with its own git setup: its SSH keys and credential helpers. Closing this sheet does not stop the clone.` |
| `shell.dart:3746-3747` | `No project yet: add one — blank, cloned, or a folder already on a host — to start work in it.` | `No project yet: add a blank project, a clone, or a folder already on a host to start work in it.` |
| `parked_transcript_body.dart:128` | `Parked — not live` | `Parked · not live` |
| `health_tab.dart:272` | `Unavailable — not reported by the host` | `Unavailable, not reported by the host` |
| `models_section.dart:84` | `… A provider’s key is write-only — it is written and never read back.` | `… A provider’s key is write-only. It is written and never read back.` |

A lone `—` that stands for an empty value is not UI copy and is left alone.

## What this does not change

- No navigation, route, panel or control placement. The navigation panel work
  already in the tree is not touched.
- No new kit component and no new variant: every change is inside an existing
  component's own layout or inside the screen that carries the copy.
- No model, bridge, contract or wire change; no Go code.
- The palette, the type scale and the tokens are untouched: every value these
  plans name is already in `tokens.dart`.
- The tray/menu, Automations' other tabs, Library, the other Settings sections
  and the sheets the review did not walk are out of scope.

## Constraints

- `app/lib/src/ui/` builds only from the kit and `tokens.dart`; no screen
  imports Material or Cupertino (`app/test/boundary_test.dart`).
- Gallery goldens are pinned to Linux and regenerated with
  `cd app && flutter test --update-goldens test/gallery_test.dart`. They are
  never edited by hand. Only the one plan that changes a gallery-drawn
  component (`Dot`, `StageStrip`, `AskCard`) regenerates them, so two plans in
  flight never race on the PNGs.
- Tests run with `cd app && flutter test ...`. The enforcement tests
  (`design_rules_test.dart`, `tooltips_test.dart`, `states_test.dart`,
  `overflow_test.dart`, `contrast_test.dart`, `gallery_test.dart`) stay green:
  a failure is fixed by using the kit, never by an exception in a test.
- No new dependency.

## Not alongside

The Studio supervision plans that are still open in the factory touch the same
screens, so each plan names the ones that could collide with its files:
`e6abe8d6f44d2529623bb0c804924097` (Inspect blockers and worker transcripts),
`144632c889bb53c58988378430c73e07` (Reuse supervision for Factory workers and
history), `46f1802d207252057119dc46b4a20f51` (Integrate Overview, Work and
Activity), `cf5aa1dbd65d982c55230928594aa82b` (Keep progress and steering in
reach), `2c97abc1f6a248d3961fc03792e53ee9` (Connect work cards to the shared
transcript) and `19febe0d99e481ce5bb1d19bc6a79cec` (Verify the approved laptop
layout and narrow screens).
