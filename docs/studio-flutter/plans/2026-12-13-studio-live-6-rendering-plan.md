---
key: studio-live-6
needs:
  - key: studio-live-2
  - key: studio-live-5
---

# Studio live updates 6 · Keep unchanged floor cards and bays stable

**Goal** — Limit floor widget rebuilds to changed cards, their bays and affected details.

**Non-goals** — Changing data transport, redesigning the floor, hiding status updates or modifying FactoryStore.

**Assumptions** — The shell merges multiple listenables. FloorScreen._bayFor constructs every OrderCard on every parent rebuild. Plans 2 and 5 deliver queue and item updates.

**Base** — `main` at `15121bda`. Read the [shared specification](../studio-live-updates.md) and apply decision 6. Start after studio-live-2, studio-live-5.
Run commands from the repository root. Commit each verified task as `studio-live-6: task N — <task title>` so the Factory can count it.

## Contracts

Use these private value keys in floor_screen.dart. Store only the current visible set per FloorScreen state, remove missing keys on each model update and release all references on disposal.

```dart
typedef _CardId = (String host, String itemId);
typedef _CardView = ({
  String code, String project, String title, Status status, int doneSteps,
  int totalSteps, String progressLabel, String summaryLabel,
  Status? summaryStatus, bool selected, bool openSheet,
});
```

A bay depends on its ordinal, label, empty mode and ordered card identities plus their views. Preserve inherited theme and layout updates through normal Flutter dependencies.

## Task 1: Reuse stable card widgets

**Goal** — An unrelated update leaves existing visible card instances intact.

**Files** — `app/lib/src/ui/floor/floor_screen.dart`, `app/test/ui/floor/floor_screen_test.dart`, `app/test/ui/floor/floor_sheet_follows_test.dart`.

**Steps**

1. Add `one update keeps neighbouring cards`. Pump the same model twice, then change just one summary. Compare OrderCard widget identities by host and ID. Add `same ID on two hosts` and `selection invalidates both cards`.
2. In `_FloorScreenState._bayFor`, extract the current OrderCard arguments into the record above. Reuse the previous widget only for equal ID and view. Give the card a ValueKey of the ID. Compute selected from both host and item ID. Remove stale cache entries when models change.
3. Resolve taps against the latest model by ID at tap time. Call `_selectOrder` with the current summary and correct openSheet mode. Add `same label opens new details` on a narrow viewport and check a removed card cannot open an obsolete item.

**Verify**

```sh
(cd app && flutter test test/ui/floor/floor_screen_test.dart test/ui/floor/floor_sheet_follows_test.dart)
```

Identical cards stay stable, selected styling updates and the inspector reads current evidence.

## Task 2: Isolate unchanged stages across shell notifications

**Goal** — A move affects only the old and new bays in a stable layout.

**Files** — `app/lib/src/ui/floor/floor_screen.dart`, `app/test/ui/floor/floor_screen_test.dart`, `app/test/ui/shell_test.dart`.

**Steps**

1. Add `move reuses untouched bays` using a five-stage fixture. Move one item from Implement to Review. Count replaced PipelineBay widgets and assert correct counts and order in both affected bays. Repeat with a status-only change and a logically identical snapshot.
2. In `_bayLayout` and `_bayFor`, retain a bounded per-stage entry for the ordered card widgets and header inputs. Compare the ordered children by identity, including insertions, removals and reordering. Reuse PipelineBay only when all inputs match. Invalidate empty and open-sheet variants on layout changes.
3. Add `shell notification keeps quiet bays` to shell_test.dart. Pump an unrelated notification through the Studio fixture, switch queue and floor, change theme and resize. Assert stable quiet bays for a fixed layout, fresh telemetry and inspector, and no duplicate keys or stale selected item.

**Verify**

```sh
(cd app && flutter test test/ui/floor/floor_screen_test.dart test/ui/shell_test.dart test/ui/floor/floor_queue_test.dart)
```

Zero unaffected bay replacements during a move. No selection, queue, accessibility or narrow-layout regression.

## Final verification and integration

From `app/`, run `dart format --output=none --set-exit-if-changed` with the changed Dart paths, then `flutter analyze` and `flutter test`. Build with `flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Use the current release flags if the project has since adopted WASM. Compare rebuild counts during the shared transition and check narrow layout selection.
