# TUI Floor 1: the fleet client's factory seam

**Goal**: the TUI's fleet seam can read a bridge's factory, meaning the item summaries, each item's status, health, the queue and one full item, and can send an item command. It keeps the factory current by polling with an ETag, so the Floor's later plans only draw.

**Base**: `aa0bb312c`. **Design**: [The Factory Floor in the TUI](../design.md), D2 and D6.

**Scope and assumptions**: `internal/acpclient/fleet.go` (the seam), `internal/fleetclient/` (its implementation over the socket and a host's tunnel), the fake fleet the TUI's tests use, and tests. Nothing draws yet. The routes already exist:

- `GET /api/factory/items?view=summary`, which answers an ETag and a 304 on `If-None-Match`;
- `GET /api/factory/statuses`;
- `GET /api/factory/health`;
- `GET /api/factory/queue`;
- `GET /api/factory/items/{id}`;
- `POST /api/factory/items/{id}/commands`.

Read `web/bridge/factory_http.go` and `web/bridge/factory_item_summary.go` for their shapes, and use the types in `web/bridge/contract`.

## Task 1: the seam

**Files**: `internal/acpclient/fleet.go`, and the TUI's fake fleet (find it by searching the fleet tests for the type that implements `acpclient.Fleet`).

- [ ] Add a factory part to `FleetState`: the summaries, the statuses by item ID, health, the queue, whether a read has landed, and the last read's error. Every slice and map is the caller's own copy, as the rest of `FleetState` is.
- [ ] Add methods to read one full item and to send one command. Each names its route in its doc comment, as the existing methods do.
- [ ] Add a way to say whether the Floor is shown, so the client polls fast only then.
- [ ] A bridge without a factory, such as an older daemon or a 404, reads as "this host has no factory" rather than as an error.
- [ ] Extend the fake fleet so later plans can test against it.

## Task 2: polling in the fleet client

**Files**: `internal/fleetclient/client.go` and a new file beside it, with tests in `internal/fleetclient/`.

- [ ] Write the failing tests first, against an `httptest` server on the client's transport:
  - the first read loads all four;
  - a 304 changes nothing and fires no change signal;
  - a 200 with a new ETag replaces the summaries and fires the signal once;
  - a failed read keeps the last good state and records the error;
  - a closed client stops polling.
- [ ] Poll the summary list with `If-None-Match` every 5 seconds while the Floor is shown and every 60 seconds otherwise, as the Studio's `FactoryStore` does. Read statuses, health and the queue on the same tick. Read them only when the summary changed or 30 seconds have passed, so an idle factory costs one 304.
- [ ] Fire the existing `Changed` signal when the factory part changes, so the screen redraws through the path it already has.
- [ ] Sending a command answers the bridge's item or its refusal with the bridge's own words, then triggers one immediate poll.

## Verify

- Run `go test ./internal/acpclient/... ./internal/fleetclient/... ./internal/app/tui/...` and `go vet`.
- `TestTUIStaysOnTheClientSeam` must still pass, with no new allowed import beyond `web/bridge/contract`.
- Commit each task separately.
