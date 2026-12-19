# Factory queue priority 2: MCP surface, authoring, parity and tool-list budget

Factory: `key: factory-queue-priority-2`, `needs: [key:factory-queue-priority-1, 7c730c81a8949e7f8b186e4f68d7cf1a]`, `notAlongside: []`.

Expose queue priority over MCP: add the batch-capable `factory_set_priority`
tool under `editDraft`, add optional `priority` to `factory_create_draft`,
`factory_update_draft`, and `factory_submit_plans` (submission-level default +
per-plan override + dry-run), include `priority`, `effectivePriority`, and
`inheritedFrom` on all read and queue mutation responses, and wire
`factoryCommandSurfaces`, `factoryToolsFor`, and `TestManagerToolListSize`.

- **Design:** [factory-queue-priority-design.md](../factory-queue-priority-design.md),
  decisions D5, D6, and D7.
- **Authored against:** `main` at `3b01a687c`, plus:
  - `factory-queue-priority-1` (core model, `set_priority`,
    `SetPriorityBatch`, `FactoryItemStatus` & `FactoryQueueEntry` priority
    fields);
  - Factory manager 4 (`4c743dd8f59496454228a413fd286990`, via Plan 1:
    `web/bridge/factory_surfaces.go`, `factoryToolsFor`,
    `TestManagerToolListSize`);
  - Factory authoring 6 (`7c730c81a8949e7f8b186e4f68d7cf1a`: submission-level
    defaults in `factory_submit_plans` and `factory_update_draft`).
- **Executed as:** one commit per task,
  `factory-queue-priority-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move as
dependencies land.

---

## Findings

1. **MCP tool registration and dispatch (`web/bridge/mcp_factory_tools.go`).**
   - Tool name constants live at lines 23–82 (`factoryToolQueue`,
     `factoryToolRank`, `factoryToolSetEdges`, `factoryToolDiscard`, etc.).
   - `factoryToolCall` (line 215) gates and dispatches every factory tool.
   - `factoryMCPToolDefinitions` (lines 4350–4470) declares JSON schemas.
2. **Authoring tools (`web/bridge/mcp_factory_tools.go`).**
   - `factoryToolCreateDraft` (line 952) builds a draft via
     `factoryToolProposal` (line 2755) and supports `dryRun: true`.
   - `factoryToolSubmitPlans` (line 1046) inherits submission-level defaults
     onto plans (authoring 6's `spec` / `specSource` pattern) before
     resolution, and supports `dryRun: true`.
   - `factoryToolUpdateDraft` (line 1617) replaces a draft while preserving
     omitted optional fields from the existing draft.
3. **Batch tool authorization pattern (`factoryToolDiscard`, line 2469).**
   - Resolves project root (`factoryToolMutationRoot`), checks every named item
     belongs to the project (foreign item answers `not_found`, never revealing
     existence), collects all repositories, authorizes `editDraft` across all
     of them under one policy lock, and calls the concrete store/API batch
     method.
4. **Queue and read projections (`web/bridge/mcp_factory_tools.go`).**
   - `factoryToolQueueItem` (line 2625 / struct line 3200) projects
     `FactoryQueueEntry` + `FactoryItem`.
   - `factoryToolQueueStored` (line 3378 / struct line 3218) projects the
     answer of `factory_rank` and `factory_set_edges`.
   - `factoryToolSummary` (line 3250) and `factoryToolDetail` (line 3260)
     project `factory_list` and `factory_get`.
   - `factoryToolStatusView` (line 520) projects `FactoryItemStatus` for
     `factory_status`.
5. **Parity and token budget (`web/bridge/factory_surfaces.go`).**
   - `factoryCommandSurfaces` maps every command kind to its tool or
     `StudioOnly` reason (`TestEveryCommandKindHasASurface`,
     `TestSurfaceToolsExist`).
   - `factoryToolsFor(principal, auth)` filters `tools/list` by capability.
   - `TestManagerToolListSize` bounds the marshalled manager tool list size
     (bytes / 4) to baseline + 10%.

---

## Decisions

1. **Authoring tools accept optional `priority` (design D5, D7).**
   - Shared schema helper for `"priority"`:
     `{"type": "string", "enum": ["urgent", "high", "normal", "low"], "description": "Queue priority tier; defaults to normal"}`.
   - `factory_create_draft`: optional `priority` forwarded onto
     `FactoryCreate.Priority`.
   - `factory_update_draft`: optional `*string` `Priority`:
     - `nil` (omitted) preserves `existing.Priority` on the replacement
       candidate;
     - non-nil sets `candidate.Priority` (so `"normal"` explicitly resets a
       prioritized draft back to normal).
   - `factory_submit_plans`: optional submission-level `priority` AND optional
     per-plan `priority`. Any plan that omits `priority` inherits the
     submission-level `priority` before resolution and dry-run, mirroring
     authoring 6's `spec` inheritance (keeping the replay hash on the request
     as sent so repeated calls replay cleanly). Invalid values refuse with
     structured field `"priority"` or `"plans[N].priority"`.
   - `factoryToolDraftView` includes `Priority string` (`omitempty` or
     canonical) and `factoryToolStoredItem` includes `Priority` so callers see
     what was stored.
2. **One new MCP tool: `factory_set_priority` (design D7).**
   - Constant: `factoryToolSetPriority = "factory_set_priority"`.
   - Capability: `factoryCapabilityEditDraft` (matching `factory_rank` and
     `factory_set_edges`), admitted for both external clients and built-in
     Marshal sessions through the same policy-lock authorizer path as
     `factory_discard` / `factory_rank`.
   - Schema:
     - `projectId` (required)
     - `requestId` (required)
     - `priority` (required, enum `["urgent", "high", "normal", "low"]`)
     - `reason` (optional string, max 500 chars)
     - `items` (required array of `{itemId, expectedVersion}`, 1–32 items,
       `additionalProperties: false`)
   - Calls `SetPriorityAuthorized` (from Plan 1's optional
     `factoryPrioritySetter` interface assertion, returning `unavailable` on
     narrow fakes) under one policy lock covering all named items' repositories
     (reusing `withAuthorizedToolDiscard`'s multi-repo `editDraft` policy-lock
     helper, generalized or mirrored for `set_priority`). Foreign project IDs
     answer `not_found`.
   - Response:
     ```json
     {
       "projectId": "...",
       "priority": "high",
       "items": [
         {
           "itemId": "...",
           "title": "...",
           "state": "...",
           "stage": "...",
           "version": 3,
           "rank": "...",
           "priority": "high",
           "effectivePriority": "urgent",
           "inheritedFrom": "...",
           "link": "..."
         }
       ]
     }
     ```
     Computing `effectivePriority` and `inheritedFrom` from the store after the
     batch commits so the caller sees immediately if an item remains elevated
     by a dependent.
3. **Enrich existing read and queue mutation views (design D7).**
   - `factoryToolQueueItem` (`factory_queue`): adds `priority`,
     `effectivePriority`, and `inheritedFrom` (omitempty) straight from
     `FactoryQueueEntry`.
   - `factoryToolStatusView` (`factory_status`): adds `priority`,
     `effectivePriority`, and `inheritedFrom` (omitempty) straight from
     `FactoryItemStatus`.
   - `factoryToolItemSummary` (`factory_list`) and `factoryToolDetail`
     (`factory_get`): add `priority`, `effectivePriority`, and `inheritedFrom`
     computed from a single `factoryEffectivePriorities(s.factory.List())` pass
     (works on both `*factoryAPI` and narrow `FactoryAPI` test doubles).
   - `factoryToolQueueStoredView` (`factory_rank` and `factory_set_edges`):
     adds `priority`, `effectivePriority`, and `inheritedFrom` (since
     cross-tier `rank` updates priority and `set_edges` can change inherited
     effective priority).
4. **Parity, `tools/list` filtering, and token budget (design D7).**
   - Update `web/bridge/factory_surfaces.go`:
     - replace Plan 1's temporary `StudioOnly` entry for `"set_priority"` with
       `factorySurface{Tool: factoryToolSetPriority}`;
     - include `factoryToolSetPriority` under `editDraft` in `factoryToolsFor`.
   - Keep `factory_set_priority`'s description to one concise sentence and
     verify `TestManagerToolListSize` passes without exceeding the recorded
     10% growth budget (if the existing budget test needs an explicit
     documented adjustment, verify the delta is <5% and note the exact token
     count in the commit message).

---

## Non-goals

- Adding a new MCP capability or grant toggle for priority (`editDraft` already
  governs queue mutations).
- Adding `set_priority` to `factory_act` or `FactoryItemStatus.Actions`.
- Any Dart/Flutter change (Plans 3 and 4).

---

## Contracts

In `web/bridge/mcp_factory_tools.go`:

- `const factoryToolSetPriority = "factory_set_priority"`
- `factoryToolSetPriorityArgs` (`ProjectID`, `RequestID`, `Priority`, `Reason`,
  `Items []factoryToolVersionedItem`)
- `Priority`, `EffectivePriority`, `InheritedFrom` on `factoryToolQueueItem`,
  `factoryToolQueueStoredView`, `factoryToolItemSummary`, `factoryToolDetail`,
  and `factoryToolStatusView`

In `web/bridge/factory_surfaces.go`:

- `factoryCommandSurfaces["set_priority"] = factorySurface{Tool: factoryToolSetPriority}`
- `factoryToolsFor` advertises `factoryToolSetPriority` whenever `editDraft` is
  held.

---

## Tasks

### Task 1: Priority on MCP authoring tools (`create_draft`, `update_draft`, `submit_plans`)

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/mcp_factory_tools_test.go`

**Steps:**
1. Add optional `priority` argument and schema property to
   `factory_create_draft`, `factory_update_draft` (`*string`), and
   `factory_submit_plans` (submission-level + per-plan override).
2. Preserve `existing.Priority` in `factory_update_draft` when `priority` is
   omitted; reset to `""` when `"normal"` is passed.
3. Propagate submission-level `priority` to plans that omit their own before
   resolution and dry-run, returning structured field refusals on invalid
   values.
4. Add tests:
   - `TestMCPCreateDraftWithPriorityAndDryRun`
   - `TestMCPUpdateDraftPreservesOrResetsPriority`
   - `TestMCPSubmitPlansSubmissionAndPerPlanPriority`
   - `TestMCPAuthoringRefusesInvalidPriorityWithField`

**Verify:**
`CGO_ENABLED=1 go test -race -count=1 ./web/bridge -run 'TestMCPCreateDraft|TestMCPUpdateDraft|TestMCPSubmitPlans|TestMCPAuthoring'` passes.

### Task 2: `factory_set_priority` MCP tool

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/mcp_factory_priority_test.go` (new)

**Steps:**
1. Define `factoryToolSetPriority`, dispatch it in `factoryToolCall`, and add
   its concise schema in `factoryMCPToolDefinitions`.
2. Implement `Server.factoryToolSetPriority` mirroring `factoryToolDiscard`'s
   multi-item project scoping, repository authorization under one policy lock
   (`editDraft`), built-in Marshal session principal support, and replay.
3. Return each updated item's `priority`, `effectivePriority`, and
   `inheritedFrom` computed from the committed store state.
4. Add tests in `web/bridge/mcp_factory_priority_test.go`:
   - single-item and multi-item batch priority change (preserving relative
     order);
   - external client without `editDraft` denied; built-in Marshal session
     honours `MarshalFactoryAccess`;
   - foreign project item returns `not_found` without revealing existence;
   - stale version refuses whole batch atomically;
   - repeated `requestId` replays cleanly;
   - terminal item (`stopped` / `closed` / `discarded`) refused;
   - setting lower own priority on an inherited item succeeds and reports
     higher `effectivePriority` + `inheritedFrom`.

**Verify:**
`CGO_ENABLED=1 go test -race -count=1 ./web/bridge -run 'TestMCPSetPriority|TestMCPFactory'` passes.

### Task 3: Enrich read and queue responses, parity table, and tool-list budget

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_surfaces.go`
- `web/bridge/factory_surfaces_test.go`
- `web/bridge/mcp_factory_priority_test.go`

**Steps:**
1. Add `priority`, `effectivePriority`, and `inheritedFrom` to
   `factoryToolQueueItem`, `factoryToolStatusView`, `factoryToolItemSummary`,
   `factoryToolDetail`, and `factoryToolQueueStoredView`.
2. Update `factoryCommandSurfaces["set_priority"]` to
   `factorySurface{Tool: factoryToolSetPriority}` and include
   `factoryToolSetPriority` under `editDraft` in `factoryToolsFor`.
3. Add tests verifying:
   - `factory_queue`, `factory_status`, `factory_list`, `factory_get`,
     `factory_rank` (including cross-tier move and refused drag below
     inherited floor), and `factory_set_edges` (changing inherited priority)
     all report accurate priority fields;
   - `tools/list` advertises `factory_set_priority` iff the principal holds
     `editDraft`;
   - `TestEveryCommandKindHasASurface`, `TestSurfaceToolsExist`, and
     `TestManagerToolListSize` pass.

**Mutation check:**
Remove `"set_priority"` from `factoryCommandSurfaces` and verify
`TestEveryCommandKindHasASurface` fails; restore.

**Verify:**
`CGO_ENABLED=1 go test -race -count=1 ./web/bridge -run 'TestEveryCommandKind|TestSurface|TestManagerToolList|TestMCP'` passes.

---

## Final verification

```bash
CGO_ENABLED=1 go test -race -count=1 ./web/bridge/...
go vet ./web/...
gofmt -l web
```

Expected: `TestWebIsStdlibOnly`, `TestEveryCommandKindHasASurface`,
`TestSurfaceToolsExist`, `TestManagerToolListSize`, and all MCP/factory tests
pass with `-race`; `go vet` and `gofmt -l` produce no output.
