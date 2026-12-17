# Factory manager 6: Decide — merge and complete, on the person's direction or an explicit standing grant

Factory: `key: factory-manager-6`, `needs: [factory-manager-4]`, `notAlongside: []`.

Let agents merge and complete factory work through a new capability, `merge`,
with its own authority:
- under `user_directed`, a receipt for the exact item and head;
- under `standing`, only with a grant made for `merge` itself, which records
  who enabled it and when, is implied by nothing else, and is checked again on
  every call.

The factory's merge gates are unchanged.

- **Design:** [factory-manager.md](../factory-manager.md), D6, as settled with
  the user on 2026-12-12.
- **Authored against:** `main` at `60ed74a3`, plus manager plans 2 and 4.
- **Executed as:** one commit per task, `factory-manager-6: task N — <title>`.

## Findings

1. **The commands refuse every MCP principal today.**
   - `factoryApplyMergeCommand` (`web/bridge/factory_completion_batch.go:31`)
     refuses when `p != nil`: "%s is not an action an MCP client may take".
   - So does `factoryApplyCompletion` (`factory_controller.go:4140`), for
     `complete` and `reopen`.
   - A Studio command has a nil principal.
2. **The merge's own gates** (required checks, review evidence and the
   reviewed set) live in `factoryApplyMergeCommand` and in the completion
   evidence that the HTTP command path resolves before the mutation
   (`factoryAPI.Command`, `factory_http.go:451`).
3. **Grants and access.**
   - `MCPFactoryProjectGrant` (`client.go:47`) and `MarshalFactoryAccess`
     (`client.go:92`) gained `Operate` and `OperateAuthority` in plan 2.
   - The admission path is `WithAuthorizedMarshalUserDirection`
     (`mcp_factory_auth.go:677`) for built-in sessions, and the grant's
     authority check for external clients.
4. **Plan 4's table** lists `complete`, `reopen`, `merge_pr` and
   `merge_and_complete` as Studio-only.

## Decisions

1. **`merge`.**
   - A new capability, `merge`, with `MergeAuthority`, on both grant shapes.
   - Zero values grant nothing, and stored grants round-trip unchanged.
   - It covers `merge_pr`, `merge_and_complete`, `complete` and `reopen`.
2. **The standing grant is a record, not a flag.**
   - Setting `MergeAuthority` to `standing` stores `MergeStandingGrant{GrantedAt,
     GrantedBy}`:
     - `GrantedBy` names the surface that made the change: "studio" (the MCP
       tab, for an external client), or "tui" or "studio" (the Marshal access
       routes, which take the surface as a request field that is checked to be
       one of those two);
     - `GrantedAt` is the bridge's clock.
   - Without the record, a `standing` value is treated as `user_directed`.
     That holds even for a hand-edited file, so a standing merge can only come
     from a surface's explicit change.
   - Changing the authority away from `standing` clears the record.
3. **Nothing implies it.** `merge` is checked only against `merge` and
   `MergeAuthority`. A test enumerates every other capability and authority
   combination at its most permissive, and asserts that a merge is still
   refused without `merge`.
4. **The command path.**
   - `factoryApplyMergeCommand` and `factoryApplyCompletion` admit a principal
     whose attribution carries the `merge` admission. Admission is checked
     under the policy lock, at the call, by the same path as approval.
   - Every other gate in finding 2 runs unchanged.
5. **The tools.**
   - `factory_merge` takes `projectId`, `itemId`, `expectedVersion`,
     `requestId`, `pullRequests` (the reviewed set, as the Studio sends it),
     `strategy`, and `complete` (a bool, which selects `merge_and_complete`).
   - `factory_complete` takes `projectId`, `itemId`, `expectedVersion`,
     `requestId`, and `reopen` (a bool).
   - The user-direction target of a merge includes the head of each named pull
     request, so a receipt covers the exact head (design D6).
6. **History.** The merge's history entry records the principal's
   attribution and its authority. Under standing, it also records "on standing
   merge authority granted {GrantedAt} via {GrantedBy}", so a standing merge
   can be told apart afterwards.
7. **Surfaces.**
   - The TUI access frame gains *Merge and complete*, with its authority. The
     Studio's MCP tab gains the same.
   - Choosing *Standing* on either opens a confirmation that says what it
     allows: "Marshal may merge and complete work in this project without
     asking you, whenever the factory's checks allow it."
   - Both show the grant's date and source once it is made.
8. **Parity.** Plan 4's table maps the four kinds to the two tools, and its
   tests pass.
9. **Watching.** "Merge it when checks pass" needs no new mechanism. Marshal
   reads `factory_status` until the item's `actions` include a merge, then
   merges under standing or asks for the receipt. The `merge_*` kinds are
   added to plan 2's candidates as read-only probes, so `actions` reports when
   a merge would be admitted.
   - `factoryApplyCommandFrom` takes completion evidence on current main. A
     merge probe passes the evidence the bridge already holds for the item,
     and does not fetch it. With no evidence held, it offers no merge.

## Non-goals

- Changing the merge's gates or its strategy rules.
- Merging items Marshal did not author: a grant is per project, not per
  author.

## Contracts

```go
// web/bridge/client.go
type MergeStandingGrant struct {
	GrantedAt time.Time `json:"grantedAt"`
	GrantedBy string    `json:"grantedBy"` // studio | tui
}
// MCPFactoryProjectGrant gains:
//	Merge          bool                `json:"merge,omitempty"`
//	MergeAuthority string              `json:"mergeAuthority,omitempty"`
//	MergeStanding  *MergeStandingGrant `json:"mergeStanding,omitempty"`
// MarshalFactoryAccess gains the same three, as pointers like its neighbours.

// web/bridge
const factoryCapabilityMerge = "merge"
const (
	factoryToolMerge    = "factory_merge"
	factoryToolComplete = "factory_complete"
)
func factoryMergeAuthority(grantAuthority string, standing *MergeStandingGrant) string // "standing" only with a record
```

## Task 1: The capability and its record

**Files:**
- `web/bridge/client.go`
- `web/bridge/mcp_factory_auth.go`
- the access routes in `web/bridge/http.go`
- the client-grant routes
- tests

**Steps:** apply decisions 1–3.

**Tests:**
- `TestMergeIsImpliedByNothing`.
- `TestStandingWithoutARecordIsUserDirected`.
- `TestLeavingStandingClearsTheRecord`.
- `TestOldGrantsRoundTrip`.

**Verify:** `go test ./web/bridge -run 'Merge|Grant'` passes.

## Task 2: The commands and the tools

**Files:**
- `web/bridge/factory_completion_batch.go`
- `web/bridge/factory_controller.go`
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_surfaces.go`
- `web/bridge/factory_actions.go`
- tests

**Steps:** apply decisions 4–6, 8 and 9.

**Tests:**
- `TestFactoryMergeUnderAReceipt`.
- `TestFactoryMergeReceiptCoversTheHead`: a moved head needs a new receipt.
- `TestFactoryMergeUnderStanding`.
- `TestFactoryMergeStandingRevokedIsRefused`.
- `TestFactoryMergeStillNeedsChecks`.
- `TestStandingMergeIsRecordedAsStanding`.
- `TestFactoryCompleteAndReopen`.
- `TestActionsReportAnAdmittedMerge`.

**Verify:** `go test ./web/bridge -run 'FactoryMerge|FactoryComplete|Surface|Actions'`
passes.

## Task 3: The surfaces

**Files:**
- `internal/app/tui/settings/frames_access.go`
- `app/lib/src/ui/library/mcp_tab.dart`
- `app/lib/src/model/clients_model.dart`
- tests and fixtures

**Steps:** apply decision 7.

**Tests:**
- `TestAccessFrameMergeStandingConfirms`.
- In the app: `standing merge asks first` and `the grant shows when it was
  made`.
- The app's enforcement suite passes.

**Verify:**
- `go test ./internal/app/tui/settings` passes.
- `cd app && flutter test` passes.

## Final verification

- `go vet ./...` is clean.
- `scripts/test.sh` passes for the touched packages.
- `cd app && dart format --output=none --set-exit-if-changed lib test` and
  `flutter analyze` are clean.
- The Dart contract is regenerated.

**Needs a Mac:** nothing.
