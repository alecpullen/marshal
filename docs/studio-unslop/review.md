# Dr. Unslopovich's diagnosis — Marshal Studio

Verdict: A console with real taste that trips over its own stage strip — "Implement" wraps mid-word in the inspector, and the Answer button sits above the field it answers.
Stack: Flutter 3.50 / Dart 3.14 (`app/`), Studio served as web (wasm) plus the desktop tray app
Reviewed: Factory floor (home), Needs you (inbox), Pull requests, Overview, Settings › General, Thread, Work item; from the app's own widget-test renders (`app/test/ui_shots_test.dart`) at 1440 dark/light, 390 dark, and the empty/error/stale/loading/unauthorized state fixtures — not from a running daemon in a browser
Score: 20/24 Outpatient  Task path 3 · Truth 4 · Native fit ~3 · States ~3 · Access ~3 · Specificity 4
Performance: Not profiled. Static leads: `app/lib/src/ui/marshal/marshal_place.dart:238` (recent tasks) and `:778` (needs-you entries) map host-provided lists into a non-virtualized `ListView(children:)`; `inspect_tab.dart:99`, `preview_tab.dart:86` and `sidebar.dart:280` are the other detector hits, all bounded small lists (facts, ports, ten settings sections) and not a risk.

## Noticeable

- `app/lib/src/ui/kit/stage_strip.dart:50-58` — the five stage words are `Expanded` `Text` with no `maxLines`/`softWrap: false`; at the docked Floor inspector width and at 390 the current stage breaks mid-word ("Implemen" / "t", visible in both themes at 1440 and in the 390 work item) -> `maxLines: 1, overflow: TextOverflow.ellipsis` (or `softWrap: false`), keeping the design system's own rule (§3: truncate with an ellipsis, never break/overflow).
- `app/lib/src/ui/factory/item_asks.dart:325-390` — for a decision ask the card's actions (including the free-text "Answer") are drawn above the "Your answer" `Field` that enables them, so the person sees a disabled button, then discovers the input under it (Floor inspector and 390 work item) -> draw the reply field before the action row, or put the field inside the card above the actions.
- `app/lib/src/ui/kit/dot.dart:63-90` — all four non-idle statuses draw the same filled circle, so on `order_card.dart:70` and `thread_row.dart:45` the status is carried by hue plus a hover tooltip only; the design system §6 promises "filled dot or check / filled dot or cross" -> give Ready a check and Failed a cross in `Dot` (and thread the word where space allows), otherwise this is colour-alone meaning for colour-blind users.

## Minor

- `app/lib/src/ui/floor/floor_inspector.dart:184-215` + `app/lib/src/model/dag_model.dart:470-474` — when the current node has a pending decision, `node.detail` is the decision question, so the same question appears twice in one 360 px panel (AskCard title, then the node card's detail) -> say "Waiting on your decision" in the node card, or omit `detail` when the ask card is already drawn.
- `app/lib/src/ui/floor/floor_screen.dart:395-470` — the empty floor draws five "Nothing in this station" bays above a centred "No active work items on the factory floor."; the same emptiness is stated six times -> drop the per-bay placeholder in `emptyOnly` layout, or drop the centred message when the bays are shown.
- `app/lib/src/ui/kit/ask_card.dart:132-141` — the meta `Wrap` with `spaceBetween` is inside a `Column(crossAxisAlignment: start)` so it is intrinsic-width and the wait is not at the right end; it reads as part of the source: "… · Everyone waiting 12m" -> stretch the Wrap to the card width so `waiting 12m` sits at the right as the comment intends.
- `app/lib/src/ui/floor/floor_screen.dart:1407` — "Click a worker to inspect transcript or copy TUI command" narrates the interface and says "Click" on a layout used by touch (narrow) -> "Select a worker to inspect its transcript or copy the TUI command" (or drop it; the rows carry tooltips).
- Em dashes in short UI copy (`em-dash`): `app/lib/src/ui/thread/thread_composer.dart:20`, `app/lib/src/ui/automations/watches_tab.dart:44`, `app/lib/src/ui/shell/new_project_sheet.dart:254`, `app/lib/src/ui/shell/shell.dart:3746-3747`, `app/lib/src/ui/floor/parked_transcript_body.dart:128`, `app/lib/src/ui/project/health_tab.dart:272`, `app/lib/src/ui/settings/models_section.dart:84` -> a comma or a period; a lone `—` standing for an empty value is fine.
- `app/lib/src/ui/kit/order_card.dart:99-108` — the summary (`Keep the inspector docke…`) truncates with an ellipsis and has no tooltip; the whole ask is only readable by selecting the card -> wrap it in a `Tip` with the full text, as `PrCard` does.

## Worth keeping

- The Ember palette (warm paper light, near-black dark, coral action accent) and the Geist/Geist Mono pairing — this could not belong to another product; the Factory floor, assembly line, worker rack, DAG, and the thread/ask vocabulary are distinctly this one.
- Honest states: "The factory floor could not be read" + Try again, "Last updated 4m ago / Fleet: the last read failed — offline", "This Studio is signed out / Reload the page to sign in again", skeleton loading with no spinner.
- The design system's enforcement stayed green: `design_rules`, `tooltips`, `states`, `overflow`, `contrast` (7673 cases) pass, including 2.0 text scale at 390/800/1440.
- Status dots carry a Semantics label and a tooltip, `Press` gives one accent focus ring with Enter/Space, and every icon-only control has a tooltip by constructor.

## Not checked

- Performance not profiled (static leads above, from the detector's 5 hits out of 265 files, verified in context).
- No live browser/daemon run: screens are the app's widget-test renders at 1440 and 390 only; 768 and 1920 wide were not rendered, 200 % zoom not checked, 390 was dark only, and light only at 1440.
- No keyboard tab-through, focus-order check, or screen-reader pass; those are covered by widget tests, not by a live browser.
- All data is fixture data from `app/test/support/screens.dart`; the tray/menu screens, Automations, Library, Settings other sections and the sheets were not reviewed this pass.
- No `.unslop-anything/chart.md` exists yet; scope, brand and accepted items were inferred from the code and `docs/studio-flutter/design-system.md`.
