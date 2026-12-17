# Factory manager 4: parity with the Studio, and a tool list that fits

Factory: `key: factory-manager-4`, `needs: [factory-manager-2]`, `notAlongside: []`.

Add a table that maps every factory command kind to the MCP tool that serves
it, or to the written reason it is Studio-only, and a test that holds the
table to the controller and the tool list. Filter `tools/list` by the calling
principal's capabilities, and measure the manager set's size in tokens.

- **Design:** [factory-manager.md](../factory-manager.md), D2 and D8.
- **Authored against:** `main` at `60ed74a3`, plus manager plans 1–2.
- **Executed as:** one commit per task, `factory-manager-4: task N — <title>`.

## Findings

1. **Command kinds.**
   - `factoryApplyCommandFrom` (`web/bridge/factory_controller.go:3910`) is
     one switch over `c.Kind`, ending in a default refusal.
   - Today's kinds, plus `discard` from authoring plan 1, are listed in that
     switch's cases (lines 3912–4120).
2. **Read routes the Studio uses.** `factoryRoutes` (`factory_http.go:644`)
   and the routes beside it:
   - items, item, statuses, health, settings-version, host-settings, queue;
   - floor-attention plan 1's timeline;
   - the worker transcript route (`factory_worker_transcript.go:164`).
3. **`tools/list`.** It is answered at `web/bridge/mcp.go:201` with
   `mcpToolDefinitions()` (`mcptools.go:24`, the fleet tools plus
   `factoryMCPToolDefinitions()`) for every principal. Only the coordinator's
   tools are added per principal (`coordinatorToolDefinitions`,
   `marshal_studio_tools.go:141`).
4. **Who is calling.** The principal is `mcpPrincipal{Client, Binding,
   Builtin}` (`marshal_enrollment.go:483`):
   - an external client's capabilities are its `FactoryGrants`;
   - a built-in session's are its effective `MarshalFactoryAccess` for its
     project, which `factoryMCPAuthorizer` resolves.

## Decisions

1. **The table.** `factoryCommandSurfaces` maps a command kind to either:
   - `{tool: "<name>"}`;
   - `{tool: "factory_act"}`;
   - `{studioOnly: "<reason>"}`.

   `rank` and `set_edges` map to `factory_rank` and `factory_set_edges`,
   which exist today.

   Today the Studio-only kinds are:
   - `complete`, `reopen`, `merge_pr` and `merge_and_complete`, until plan 6;
   - the revision kinds a client may not send, with the reasons their code
     already states;
   - `link_pr` and `refresh_pr_evidence`, unless the implementer adds them to
     `factory_act`. They take a pull request the person names, so `factory_act`
     may carry them. Decide by reading their handlers: if neither depends on
     Studio-only state, add them to the run controls and say so in the commit.
2. **The command test.** `TestEveryCommandKindHasASurface` collects the kinds
   the controller accepts and fails on a kind missing from the table.
   - To collect them, parse `factory_controller.go`'s switch with `go/ast`,
     reading the case strings of the switch in `factoryApplyCommandFrom`.
   - `TestSurfaceToolsExist` fails on a tool named in the table that
     `factoryMCPToolDefinitions` does not define.
3. **Reads.** `factoryReadSurfaces` maps each factory `GET` route the Studio
   reads to a tool or a reason. `TestEveryFactoryReadHasASurface` walks the
   server's registered factory `GET` patterns, using the mux registration list
   the route-parity test already uses if there is one, and otherwise a list in
   the test, which then states that it must be updated by hand.
4. **Filtering.** `factoryToolsFor(principal)` returns the factory tools the
   principal can call on at least one of its projects:
   - the reads with `read`;
   - create and submit with `createDraft`;
   - update, discard, rank and edges with `editDraft`;
   - answer with `answerQuestion`;
   - approve and accept with `approveAndQueue`;
   - `factory_act` with `operate`;
   - revisions and backlog with their own capabilities.

   `factory_projects` is always listed. The fleet tools are unchanged.
   `tools/list` uses it in place of the full factory list.
5. **Calls are still checked per call.** Filtering is presentation only. A
   call to an unlisted tool is still authorised by the authorizer, and answers
   as today.
6. **Measurement.** `TestManagerToolListSize` marshals the tool list for a
   principal holding read, createDraft, editDraft, answerQuestion,
   approveAndQueue and operate, and estimates tokens as bytes divided by 4.
   - It fails when the estimate exceeds a recorded budget, the size at the
     time of writing plus 10%.
   - Raising the budget is a deliberate edit to the test, which the commit
     message explains.

## Non-goals

- Changing any tool's behaviour.
- Merge (plan 6).

## Contracts

```go
// web/bridge/factory_surfaces.go (new)
type factorySurface struct {
	Tool       string // an MCP tool name, or ""
	StudioOnly string // the reason, or ""
}
var factoryCommandSurfaces map[string]factorySurface
var factoryReadSurfaces map[string]factorySurface // keyed by "GET /api/factory/..."
func factoryToolsFor(p mcpPrincipal, auth *factoryMCPAuthorizer) []map[string]any
```

## Task 1: The tables and their tests

**Files:**
- `web/bridge/factory_surfaces.go` (new)
- `web/bridge/factory_surfaces_test.go` (new)

**Steps:** apply decisions 1–3.

**Mutation check.** Add a fake case to the controller switch, and see
`TestEveryCommandKindHasASurface` fail. Then remove it.

**Verify:** `go test ./web/bridge -run Surface` passes.

## Task 2: The filtered list and its size

**Files:**
- `web/bridge/mcp.go`
- `web/bridge/mcptools.go`
- `web/bridge/factory_surfaces.go`
- tests

**Steps:** apply decisions 4–6.

**Tests:**
- `TestReadOnlyClientSeesReadTools`.
- `TestOperateShowsFactoryAct`.
- `TestBuiltinSessionListIsItsAccess`.
- `TestUnlistedToolIsStillAuthorizedPerCall`.
- `TestManagerToolListSize`.

**Verify:** `go test ./web/bridge -run 'ToolList|Sees|Shows|Unlisted|Builtin'`
passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.

**Needs a Mac:** nothing.
