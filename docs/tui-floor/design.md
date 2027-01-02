# The Factory Floor in the TUI

Status: draft, 2026-12-15. Brings the Studio's Factory Floor ([floor attention](../studio-flutter/floor-attention.md), in draft PR #298) to `marshal fleet`.

## Why

The factory is driven today from the browser Studio. `marshal fleet` shows agents, the needs-you queue, events, a diff and the finish flow, but nothing of the factory: no items, no stop cards, no lanes, no health.

A terminal Floor gives two things the browser does not:

- **It works wherever SSH does.** `marshal fleet --host strix` reaches a host over the daemon's SSH tunnel, with no web listener, no proxy and no Tailscale serve.
- **It stays inside the terminal**, where the person driving the factory already is.

## Where things stand

- The fleet screen (`internal/app/tui/fleet/`) is a Bubble Tea model with three left panels (Agents, Needs you, Events) and a right panel with three tabs (Activity, Diff, Info). It reads one bridge through the seam in `internal/acpclient/fleet.go`, implemented by `internal/fleetclient/` over the daemon's socket or a host's tunnel.
- The seam may use the wire types in `web/bridge/contract` (`TestTUIStaysOnTheClientSeam` allows them). It has no factory calls.
- The bridge serves everything the Floor needs:
  - the slim item list, `GET /api/factory/items?view=summary`, with an ETag and 304;
  - each item's status with `waitingOn` and `waitingSince`, `GET /api/factory/statuses`;
  - health, the queue, the full item by ID, and item commands.
- The Studio's grouping and ordering rules are in Dart (`app/lib/src/model/floor_list_model.dart`). The rule for who has the next move is in the bridge (`factoryWaitingOn`), so it already reaches both clients the same way.

## Decisions

**D1. A Floor view inside the fleet screen.** `F` switches the fleet screen between its agents layout and a Floor layout. In the Floor layout:

- the left column is the attention list;
- the right panel is the selected item's detail;
- below the list is the worker rack, collapsed to one line;
- the status line carries the health line.

The fleet's existing keys, help overlay, zoom, focus cycling and connection dimming work the same way in both layouts.

**D2. The TUI renders; it does not decide.** Who has the next move comes from the bridge (`waitingOn`). Commands go through the bridge, which applies every rule and refuses what it refuses, and the TUI shows the refusal in its own words. The TUI decides nothing the bridge already decides.

**D3. The grouping rules are ported to Go and held to the Dart rules by shared cases.** The attention list's groups and their order are presentation, so the TUI has its own copy in Go. Both copies are held to one set of cases: JSON files under `testdata/floor-groups/`, each an input of items and statuses and the groups and order expected, read by a Go test and a Dart test. A rule changed on one side and not the other fails CI.

The alternative, serving the grouped list from the bridge, was set aside for now. It would rework the Studio's model while other work is changing it.

**D4. It follows the Studio's settled design, not its first draft.** The plans that draw the list, the detail and the rack run after:

- Floor attention 4 and 5;
- the worker rack's rework;
- the Ready to merge group.

They copy the groups, the row content and the rack's collapsed summary as those land, not as this document guesses them.

**D5. Terminal forms for the Studio's pieces.**

| Studio | TUI |
|---|---|
| Group headings and counts | Group header rows, never selectable, as the Agents panel draws them |
| Row: title, programme, stage strip, Now, For, action | One line at width, two below it. The stage is a five-cell strip of block characters. The action is the key that opens the item at its ask. |
| Item modal, pin to side | The right panel, with zoom to full width |
| `AskCard` stop cards | The fleet's answer and finish flows: one card, its actions on number keys |
| Tooltips | The footer's key hints and the help overlay |
| `Segments` bars, `TimeTrack` | Block-character bars and spans, in the theme's colours |

**D6. Polling, like the Studio.** The factory has no event stream of its own. The fleet client polls the summary list with `If-None-Match`, every few seconds while the Floor is shown and slowly otherwise, as the Studio's `FactoryStore` does. A 304 costs nothing.

## Out of scope

- Authoring: creating, editing and submitting drafts. That stays in the Studio and the MCP tools.
- The queue's ranking and edge editing.
- The order graph.

## Plans

1. [The fleet client's factory seam](plans/2026-12-15-01-factory-seam-plan.md)
2. [The Floor list](plans/2026-12-15-02-floor-list-plan.md), after plan 1 and the Studio's in-flight Floor work
3. [The item detail and its actions](plans/2026-12-15-03-item-detail-plan.md), after plan 2
4. [Workers, lanes and health](plans/2026-12-15-04-workers-and-health-plan.md), after plan 2 and the rack rework
5. [The Timeline view](plans/2026-12-15-05-timeline-plan.md), after plan 2 and Floor attention 5
