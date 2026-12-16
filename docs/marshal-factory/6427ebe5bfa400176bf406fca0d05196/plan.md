# The Floor loads a summary, not every item's history

**Goal**: the Studio's first factory load stays small however many items and rounds the factory has accumulated, so the Floor opens over a slow mobile link. An item's full record is loaded when that item is opened.

**Base**: `3c66f908c4fd463ef12d24ed9eafd6e3ad568000`. **Design**: [Factory reliability](../README.md), finding 8.

**Scope and assumptions**: the item list route, the Studio's client and the models that read the list. Response compression on the API is a separate change already in flight; this plan does not depend on it and does not duplicate it. Journal compaction (#370) shrinks the journal on disk and does not change what an item carries over the API, so the two are independent.

## Background

`factoryItems()` in `app/lib/src/client/bridge_client.dart` reads `GET /api/factory/items`, which answers every item the bridge holds with its whole record. On strix on December 14 that was 115 items and 31.5 MB: rounds 15.0 MB, effects 7.5 MB, approvals 4.3 MB, drafts 3.0 MB, history 1.2 MB. 62 of the 115 items were closed. A phone on mobile data failed the request and the Floor showed nothing. The Floor, the attention list and the queue need each item's identity, title, state, stage, decision, needs and a few counts; only the item page needs rounds, effects and the full history.

## Task 1: a summary list on the bridge

**Files**: `web/bridge/factory_http.go` (the items route), `web/bridge/contract` (a new summary type beside `FactoryItem`), the regenerated `app/lib/src/client/contract.g.dart`, new tests in `web/bridge`.

- [ ] Write the failing tests first: the summary of an item with many rounds and effects carries none of their bodies, and its size does not grow with the number of rounds. Closed and discarded items are left out unless the request asks for them. Asking for a single item by ID still returns the full record unchanged.
- [ ] Define the summary from what the Studio's list surfaces read today. Audit every reader of the item list in `app/lib/src/model/` and list the fields each uses in the summary type's doc comment, so a later field added to a list screen has to be added here on purpose.
- [ ] Serve it from the items route behind an explicit request parameter, so older clients that read the full list keep working. Decide in the doc comment whether the full list stays available indefinitely or is retired after the Studio moves.
- [ ] Give closed items their own paged request, newest first, for the screens that show history.

## Task 2: the Studio reads the summary and loads an item on open

**Files**: `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/factory_store.dart`, the Floor, queue and item page models, their tests, and the screen registry fixtures.

- [ ] The store holds summaries for the list surfaces and a full record only for items that are open. Opening an item fetches it by ID. A live update for an open item refreshes that record. The rest refresh their summaries.
- [ ] Anything that today reaches into rounds or effects from a list screen either moves to the item page or is added to the summary through task 1's audit, never by fetching every item in full.
- [ ] Closed items appear only where history is shown, through the paged request.
- [ ] Add a model test that loads the Floor from summaries alone, and a test that opening an item fetches exactly that item.

## Verify

Measure the list response for the strix fixture size (or a generated fixture with a hundred items and many rounds) before and after, and record both numbers in the commit message. Run `./web/bridge` with a short `TMPDIR`, the contract and Dart-currency tests, `go vet ./...`, and `flutter analyze` and `flutter test` in `app/`. Commit each task separately.
