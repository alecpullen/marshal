# Fast statuses 2: the Floor reads one item's status

**Goal**: when an item changes, the Studio reads that item's status alone, so the Floor moves the row to its new section within seconds of the change.

**Base**: current `origin/main`, after [plan 1](2026-12-15-01-bridge-fast-statuses-plan.md). **Design**: [Fast factory statuses](../design.md), D2.

**Scope and assumptions**:

- **Code:**
  - `app/lib/src/client/bridge_client.dart`, a new `factoryItemStatus` read;
  - `app/lib/src/model/factory_store.dart` (`_applyItemDetail` and the statuses route);
  - `app/test/client/requests_test.dart` and `client_calls.dart`;
  - the replayed request record, `web/bridge/testdata/studio_requests.json`;
  - tests.
- **Unchanged:** the poll and its full statuses read.

## Task 1: the client read

- [ ] Add `factoryItemStatus(id)` for `GET /api/factory/items/{id}/status`. List it in `client_calls.dart` and call it in `callEveryMethod`.
- [ ] Regenerate the record with `UPDATE_STUDIO_REQUESTS=1 flutter test test/client/requests_test.dart`, and run `go test ./web/bridge -run TestStudioRequestsReachARoute`.

## Task 2: the store

- [ ] Write the failing tests first:
  - a `factory_item` frame for a held item reads that item and that item's status, not the full statuses;
  - the new status replaces only that item's entry, and the Floor's grouping follows it at once;
  - a 404 from an older bridge falls back to one full statuses read, and later frames on that host use the full read;
  - the poll still reads the full statuses on its interval.
- [ ] After `_applyItemDetail`, read the item's status, not `_FactoryRead.statuses`. Remember per host that the route is missing when it answers 404.

## Verify

- Run `flutter analyze` and `flutter test --exclude-tags=chrome` in `app/`, plus the Go request-record test.
- Against a local daemon, change an item and time how long the Floor takes to move its row. Give the number in the pull request.
- Commit each task separately.
