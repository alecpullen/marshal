# Factory manager 3: the Studio — decisions in Marshal's attention, stop cards from served actions, and the new grants

Factory: `key: factory-manager-3`, `needs: [factory-manager-2, factory-legibility-3, factory-legibility-5]`, `notAlongside: []`.
On strix, legibility 3 is `33639c135f5231c806a3f69c74bad5e8` and legibility 5 is
`53a6e6df275c43831634435aea108a95`.

Make the Studio read what plans 1 and 2 serve:
- Marshal's place draws `decision` entries as factory decisions;
- stop cards offer the actions the bridge admits, rather than deciding them
  locally;
- the Library's MCP tab edits the `operate` grant and its authority.

- **Design:** [factory-manager.md](../factory-manager.md), D1 and D4.
- **Authored against:** `main` at `60ed74a3`, plus manager plans 1–2 and
  legibility plans 3 and 5 (draft PR #250): the Now block, activity
  sentences, and the rename of "work order" to "work item".
- **Executed as:** one commit per task, `factory-manager-3: task N — <title>`.
- **Read first:** `docs/studio-flutter/design-system.md`.

## Findings

1. **Marshal's place.**
   - `MarshalPlace` (`app/lib/src/ui/marshal/marshal_place.dart`) draws a
     `MarshalModel` (`app/lib/src/model/marshal_model.dart`).
   - The model tests `entry.kind == CoordinatorAttentionKind.coordinatorAttentionReview`
     at line 1353, and treats everything else as an ask.
2. **Stop cards.** `asksOf` (`work_item_model.dart:636`) builds the factory
   asks. Their actions are chosen by decision kind (lines 766–800), and
   `ItemAsks` (`app/lib/src/ui/factory/item_asks.dart:593–621`) sends one
   command per label.
3. **Statuses reach the model.** Legibility 1 threads `FactoryItemStatus` into
   the factory store, and legibility 2 into `asksOf`'s callers.
4. **The MCP tab.**
   - `McpTab` (`app/lib/src/ui/library/mcp_tab.dart`) lists capability toggles
     (around line 381) and one approval authority (lines 404–478).
   - Its model is `app/lib/src/model/clients_model.dart`.

## Decisions

1. **Decisions in attention.**
   - A `decision` entry draws as an ask whose source is the factory. It uses
     the same `AskCard` and the same "open" link as a factory ask on *Needs
     you*, so there is no new widget.
   - Its label is "Factory decision".
   - Entries stay ordered oldest first, as served.
2. **Stop cards from served actions.**
   - When the item's status has a non-empty `actions`, `asksOf` builds a stop
     card's actions from it, mapping each kind to today's label:

     | Kind | Label |
     |---|---|
     | `retry` | the retry label, and the change label when a retry form applies |
     | `reconcile` | check again, or continue |
     | `drop_need` | drop need |
     | `stop` | stop |
     | `adopt_head` | adopt head |
     | `recover` | the worker has stopped |

   - The primary is the first in the bridge's order, except that adopt head is
     never primary (finding 2's rule). `ci_wait` keeps its *Keep waiting*
     wording for `retry`.
   - When `actions` is absent (an older bridge), today's local choice stays.
3. **The MCP tab.**
   - It gains a *Run controls* toggle for `operate`, and an authority choice
     for it. The authority uses the same three words as approval's:
     *No authority*, *User-directed*, *Standing*.
   - Standing for run controls needs its own confirmation `Sheet`, as standing
     approval does, if it does. Check the tab before writing a new one.

## Non-goals

- Ask Marshal on the Floor (plan 7).
- The merge grant (plan 6).

## Contracts

```dart
// app/lib/src/model/work_item_model.dart
/// The stop card's actions from the bridge's admitted kinds, or null when the
/// status carries none and the local choice applies.
List<AskAction>? askActionsFromServed(FactoryDecision decision, List<String> actions, String note);

// app/lib/src/model/marshal_model.dart
const factoryDecisionLabel = 'Factory decision';
```

## Task 1: Decisions in Marshal's place

**Files:**
- `app/lib/src/model/marshal_model.dart`
- `app/lib/src/ui/marshal/marshal_place.dart`, if needed
- tests
- `app/test/support/screens.dart`, for a Marshal fixture with a decision
  entry

**Tests:**
- `a decision entry draws as a factory ask`.
- `decision entries keep the served order`.

**Verify:** `cd app && flutter test test/model test/ui/marshal` passes.

## Task 2: Stop cards from served actions

**Files:**
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/ui/factory/item_asks.dart`, only if a label's handler needs an
  argument the served action carries
- tests

**Tests:**
- `served actions choose the stop card's buttons`.
- `adopt head is never primary`.
- `without served actions the local choice stays`.
- `a served action list without retry offers no retry`.

**Verify:** `cd app && flutter test test/model test/ui/factory` passes.

## Task 3: The operate grant in the MCP tab

**Files:**
- `app/lib/src/ui/library/mcp_tab.dart`
- `app/lib/src/model/clients_model.dart`
- tests and fixtures

**Tests:**
- `run controls can be granted`.
- `run controls have their own authority`.

**Verify:** the enforcement suite passes: `cd app && flutter test
test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart
test/overflow_test.dart`.

## Final verification

- `cd app && dart format --output=none --set-exit-if-changed lib test` prints
  nothing.
- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes on Linux.

**Needs a Mac:** nothing.
