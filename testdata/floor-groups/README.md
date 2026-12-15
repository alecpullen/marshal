# The Floor list's shared cases

One JSON file per case, read by both copies of the Floor list's grouping rules:

- the Studio's Dart rules, `app/lib/src/model/floor_list_model.dart`, through
  `app/test/model/floor_groups_cases_test.dart`;
- the TUI's Go port, `internal/app/tui/fleet/floor.go`, through
  `internal/app/tui/fleet/floor_test.go`.

A rule changed on one side and not the other fails CI on the same file, which
is the whole point of the directory (Floor design D3).

## The shape

```json
{
  "name": "waiting on: one group per party",
  "host": "strix",
  "now": "2026-12-12T12:00:00Z",
  "grouping": "waitingOn",
  "base": { ... },          // a FactoryItemSummary every item starts from
  "orders": [
    {
      "stage": "implement", // plan | implement | checks | review | ready
      "status": "running",  // needsYou | running | ready | failed | idle
      "summary": "Implementing",   // the Studio's one-line summary label
      "item": { ... },             // shallow-merged over base
      "workerAsk": { ... }         // optional contract.FactoryWorkerAsk
    }
  ],
  "statuses": {
    "item-you": { "waitingOn": "person", "waitingSince": "..." }
  },
  "groups": [
    {
      "key": "you",
      "title": "Waiting on you",
      "blockerLine": "...",  // optional
      "mergedLine": "...",   // optional
      "rows": [
        { "item": "item-you", "for": "2h", "now": "Ship it?", "action": "Answer" }
      ]
    }
  ]
}
```

`stage` and `status` are the Studio's derived values for the item, so a case
pins the list rules alone. The Go port does carry its own copy of
`floor_model.dart`'s derivations — `floorOrders`, `floorStageOf`,
`floorThreadStatusOf` and `floorSummaryLabel` — but a case never asks either
side to re-derive them: it states them as inputs, so the cases cross-check the
list rules, not the derivations.

`item` is shallow-merged over `base` in both readers, so a case states only the
fields its rules read. `statuses` is keyed by item id; an item it does not name
is an item the bridge said nothing about.

`for`, `now`, `action` and `programme` are checked when a case states them.
