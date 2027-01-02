# Library: your connected programs first

**Goal:** the *MCP* tab lists the programs a person registered, folds Marshal's own under one line, and the daemon removes its dead records.

**Spec:** `docs/studio-marshal-clients/feature-spec.md` (MC1–MC5)

**Factory key:** `studio-marshal-clients`

**Needs:** none

**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`

**Non-goals:** grants; renaming the tab; any change to what a live credential may do.

**Assumptions, verified at the base:**

- `issueMarshalCredential` (`web/bridge/marshal_enrollment.go`) stores an `MCPClient` whose ID starts with `marshalClientPrefix` (`"marshal:"`). Nobody else makes such an ID: `createClient` mints its own.
- The binding that gives a record any authority is held only in memory, in `Server.marshalEnroll`. So every such record found when a server starts is dead. `authenticateMCPPrincipal` already refuses one and deletes it when it is presented.
- `marshalEnrollments` guards its map with its own lock. `live(clientID, generation, now)` answers whether one is usable.
- `NewServer` in `web/bridge/http.go` creates `marshalEnroll` before any route is served.
- `Workspace.DeleteClient` saves the whole file for each call.
- `SectionPage` draws its `footer` under the rows, and also under the empty state. `WorkLine` is the kit's line for what is folded beneath it.

`web/` is standard library only. Commit each task with the subject `studio-marshal-clients: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/workspace.go
// DeleteClientsWhere removes every client drop answers true for, in one save,
// and reports how many went. With none to remove it writes nothing. A
// delegation that named a removed client is cleared as DeleteClient clears it.
func (w *Workspace) DeleteClientsWhere(drop func(MCPClient) bool) (int, error)

// web/bridge/marshal_enrollment.go
// sweepMarshalClients removes the enrollment records that can no longer
// authenticate. It never removes a client a person registered. A failed save is
// logged, and the next sweep tries again.
func (s *Server) sweepMarshalClients(now time.Time)
```

```dart
// app/lib/src/model/clients_model.dart
/// Whether Marshal registered [client] for one of its own agents.
bool isMarshalClient(MCPClient client);

// on ClientsModel
/// Marshal's own, newest first. They are not among [items].
List<MCPClient> get own;
```

## Task 1: The daemon removes its dead records

**Goal:** MC4.

**Files:** `web/bridge/workspace.go`, `web/bridge/marshal_enrollment.go`, `web/bridge/http.go`, `web/bridge/marshal_enrollment_test.go`

**Steps:**

1. Write `DeleteClientsWhere`. Move the part of `DeleteClient` that clears a delegation into a helper that both call with the lock held.
2. `sweepMarshalClients` drops a client only when its ID has `marshalClientPrefix` and `s.marshalEnroll.live(id, generation, now)` is false. When `marshalInstance` names no instance, every prefixed record is dead.
3. Collect the dead IDs before calling `DeleteClientsWhere`, so the enrollment lock is never taken while the workspace's is held.
4. In `NewServer`, call it when `fleet` is not nil, after the `Server` value is built and before `s.routes()`.
5. In `issueMarshalCredential`, call it after `s.marshalEnroll.put(…)`. The order matters: before that line the new record has no binding, and the sweep would remove it.

**Tests:**

- `TestStartRemovesMarshalsOldClients`: two prefixed records and one registered client; only the registered one is left.
- `TestIssuingKeepsTheNewClient`: the record just issued authenticates.
- `TestIssuingRemovesAnExpiredClient`, and `TestIssuingKeepsAnotherLiveClient`.
- `TestDeleteClientsWhereWritesNothingWhenNoneMatch`.

**Verify:** `go test ./web/bridge -run 'Marshal|Client'`

## Task 2: The list

**Goal:** MC1, MC2, MC3, MC5.

**Files:** `app/lib/src/model/clients_model.dart`, `app/lib/src/ui/library/mcp_tab.dart`, `app/test/ui/library_test.dart`, `app/test/support/screens.dart`

**Steps:**

1. `isMarshalClient` is true when the ID starts with `marshal:`. `fetch` keeps those in `own`, sorted by `createdAt` with the newest first, and returns the rest. The fixture constructor divides its rows the same way.
2. In `McpTab`, when `own` is not empty, the footer starts with a `WorkLine` reading `Marshal's own agents · N`, closed at first. Open, it shows `Rows`, each named *Marshal agent* and described `Connected` with the relative age. The planned row stays last.
3. Pressing such a row opens the detail that exists, titled *Marshal agent*. For these clients it shows the two facts *Connected*, with the exact local time, and *Access*, with "Ends when the agent does". It shows no grants, no *Delete this client* and no token note.
4. A registered client's value is `Every repository`, `1 repository` or `N repositories`.
5. Add a `marshal:` client to the Library fixture in `screens.dart`.

**Tests**, in `library_test.dart`:

- `Marshal's own programs are folded under one line, with their count`.
- `opening the line lists them without an ID`: no text contains `sess_`.
- `with none of its own there is no line`.
- `one of Marshal's own offers no grant and no delete`.
- `one repository is singular`.

**Verify:** run `app/test/ui/library_test.dart`, `app/test/ui/library`, `app/test/states_test.dart` and `app/test/words_test.dart`.

## Final verification

- `go vet ./... && gofmt -l web` prints nothing.
- `go test ./web/...`
- Run the whole of `app/test`, without the browser tests.

## Integration note

A running agent enrolls again through the owner's socket after a daemon restart, not with its old token. Removing the record therefore takes nothing it could still use.
