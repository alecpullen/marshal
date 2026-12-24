# Audit 2: the audit log

**Goal**: every state-changing request the daemon answers, on the socket, the web listener or `/mcp`, leaves one record of who, what, when, from where and with what outcome. The records are kept for a set time and can be read over the API.

**Base**: `6a4ae292f`, after [plan 1](2026-12-14-01-proxy-identity-plan.md). **Design**: [Who did what](../design.md), D3, D4, D5 and D6.

**Scope and assumptions**: a new `web/bridge/audit.go` and its route, the request entry points (`Server.ServeHTTP` for the web listener, the socket's handler, and `/mcp`'s tool dispatch), config for retention, the contract, and tests. Bodies are never recorded. The actor comes from plan 1's request context.

## Task 1: the record and the store

**Files**: `web/bridge/audit.go`, `web/bridge/contract/` (the record type), and tests.

- [ ] Write the failing tests first:
  - a record is appended to the month's file and survives a restart;
  - two writers at once never interleave a line;
  - a file past retention is removed at start-up and by the daily sweep, and nothing else is;
  - a full disk or an unwritable directory is reported in the daemon's health without failing the request that was being recorded.
- [ ] The record holds: the time; the actor; the surface; the method and the route template (for example `POST /api/factory/items/{id}/commands`); the IDs the route named; for a factory command, its kind; the response status; a refusal's reason, cut to a sentence; and the request ID when there is one.
- [ ] Write to `<stateDir>/audit/YYYY-MM.jsonl`, append-only, created at mode 0600. Write each line in one write call, and flush it before the response is sent.
- [ ] Add `[daemon] audit_retention_days` with a default of 90. Zero keeps everything.

## Task 2: record at the edges

**Files**: `web/bridge/http.go`, the socket's handler, `web/bridge/mcp.go` and the MCP tool dispatch, and tests.

- [ ] Record every request whose method is not GET, HEAD or OPTIONS, on all three surfaces, once each, after the response status is known. A request the web guard refused is recorded too, with its reason, because a refused change is part of the audit.
- [ ] On `/mcp`, record each tool call that changes state, under the tool's name and the client's ID. A read-only tool is not recorded. Use the tools' existing read-only marking if there is one, and add one if there is not.
- [ ] Test that a prompt's text, an answer's text, a plan, a secret's value and a request body never appear in a record. Send recognisable strings through each route that carries them and search the written file for them.

## Task 3: read it

**Files**: the route in `web/bridge/http.go`, the contract, and tests.

- [ ] `GET /api/audit` answers records newest first, with `since`, `until`, `actor`, `surface`, `project`, `item` and `limit` filters, and a cursor for the next page. It is served on the socket and on the web listener.
- [ ] No route changes or deletes a record.
- [ ] Regenerate the Dart contract.

## Verify

- Run `go test ./web/bridge/...`, `go vet`, and the contract currency test. `TestWebIsStdlibOnly` must still pass.
- Run the daemon locally, approve a draft from the Studio, answer a question over MCP, and add a host over the socket. Show the three records from `GET /api/audit` in the pull request.
- Commit each task separately.
