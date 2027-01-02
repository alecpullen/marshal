# A worker's approval request on the item page

**Goal**: when one of an item's workers is parked on an approval or a question (a subagent model-cost consent, for example), the item page shows that request and lets the person answer it there, and the Floor counts the item as needing the person.

**Base**: `c4fa8588fdca142db96d179eaec03b2481490ad2`. **Design**: [Factory reliability](../README.md), finding 7.

**Scope and assumptions**: the Studio, plus whatever the item's status must carry to identify the request. #429 added `FactoryWorkerAsk` to the queue entry and the `person` waiting reason, and #431 made each consent request's tool-call ID unique. Answers must name the session the request belongs to. If the bridge change that keys permission and question answers by session has merged, use its route shape. If it has not, stop and say so rather than answering by ID alone.

## Background

On December 14 three reviewers waited on the same consent at once. The Floor showed one, the item pages showed none, and the person had to open each reviewer's session in the TUI's fleet screen to answer. `app/lib/src/ui/factory/item_asks.dart` draws only the item's own factory decisions. `ItemFilter.needsYou` and the item page's Now block were left unwired by #429.

## Task 1: the model knows the worker's request

**Files**: `app/lib/src/model/work_item_model.dart`, `app/lib/src/model/floor_model.dart`, `app/lib/src/model/factory_store.dart`, their tests.

- [ ] Write failing model tests first: an item whose queue entry carries a worker ask exposes it on the work item model with the worker's role, the request's kind (approval or question), its reason text, its session and its ID. The Floor's needs-you count includes it. `ItemFilter.needsYou` matches it.
- [ ] Read the ask from the queue entry the store already holds. Do not add a second fetch per item.

## Task 2: the item page answers it

**Files**: `app/lib/src/ui/factory/item_asks.dart`, the item page's Now block, `app/lib/src/model/factory_store.dart` (or the inbox model if the answer call lives there), the screen registry fixtures in `app/test/support/screens.dart`.

- [ ] Read `docs/studio-flutter/design-system.md` first.
- [ ] Show the worker's request in an `AskCard` on the item page, naming which worker asks (implementer or reviewer) and quoting the request's reason. Approve and deny for an approval; the question's options for a question.
- [ ] Send the answer with the request's session and ID through the client's existing answer call, extended if needed to carry the session.
- [ ] After answering, the card leaves when the next status read no longer carries the ask. Do not remove it optimistically.
- [ ] Add fixtures: an item with a reviewer waiting on a consent, and an item with two workers each waiting.

## Verify

Run `flutter analyze` and `flutter test` in `app/`, including the design rules, tooltips, states, overflow and gallery tests. Commit each task separately.
