# B16 — Snapshot dead-workspace reclamation & postmortem tool-ergonomics hardening

- **Goal:** Eliminate the live P0 snapshot-store leak discovered in production postmortems (hundreds of unsealed `GenerationActive` stores left behind by ephemeral/deleted worktrees causing `budget_exhausted` failures in `agent.integrate` and 17–21s `UsageContext` stalls), fix `agent.run` rejecting built-in role names passed in `agent`, and reduce high-volume `file.edit` `"was never read this session"` retry loops.
- **Non-goals:**
  - Do **not** alter `DefaultWorkspaceMaxBytes` (2 GiB) or `DefaultGlobalMaxBytes` (10 GiB) defaults.
  - Do **not** weaken legacy-protected generation safeguards (`rec.IsProtected()` must never be auto-reclaimed) or bypass read-before-edit safety in `file.edit`.
  - Do **not** touch `internal/snapshot/service.go` restore pre-validation (owned by B2) or `internal/agent/subagent.go` `childUse` lease ordering (owned by B5).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Every new test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B16

## Contracts

### `internal/snapshot`

```go
// internal/snapshot/retention.go
// SealWorkspace seals the active generation of the managed store for
// workspaceRoot (if one exists and has no in-flight capture) so ephemeral
// worktree stores become immediately eligible for oldest-first reclamation
// without destroying their rollback history prematurely.
func (m *Manager) SealWorkspace(ctx context.Context, workspaceRoot string) error
```

### `internal/subagentwork`

```go
// internal/subagentwork/mutation.go
// MutationDeps gains an optional SealSnapshots hook invoked after a subagent
// worktree is cleaned up so its ephemeral snapshot store is sealed rather than
// remaining GenerationActive forever.
type MutationDeps struct {
	// ... existing fields ...
	SealSnapshots func(ctx context.Context, root string)
}
```

---

## Task 1: Reclaim dead-root & inactive active generations under global snapshot pressure and prune empty dead workspace stores

- **Goal:** Ensure `ReclaimForAdmission` Phase B (global pressure) and `ReclaimExpired` (global pass) seal and reclaim `GenerationActive` stores belonging to deleted checkouts first (removing empty dead workspace directories from `v2/` so `UsageContext` stops walking hundreds of dead stores) and fall back to sealing/reclaiming oldest inactive non-current workspaces when `GlobalMaxBytes` is still exceeded.
- **Files:**
  - `internal/snapshot/retention.go`
  - `internal/snapshot/retention_test.go`
  - `internal/snapshot/admission.go`
  - `internal/snapshot/admission_test.go`
- **Steps:**
  1. In `internal/snapshot/retention.go`:
     - Add helper `workspaceRootMissing(root string) bool`: returns `true` only when `root != ""` and `_, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist)` (permission or transient stat errors return `false`, failing safe).
     - Add helper `(*Manager).removeEmptyDeadWorkspace(cat *Catalog) error`: after reclaiming a generation from a workspace whose `man.Root` is missing (`workspaceRootMissing(man.Root)`), reload `man`; if `man != nil && len(man.Generations) == 0 && man.Capture == nil`, remove `cat.Root()` (`os.RemoveAll(cat.Root())`) so future `UsageContext` scans do not keep walking empty dead workspace dirs.
     - In `ReclaimForAdmission` (`L99-155`):
       - Pass `currentWorkspace: cat.Workspace()` on Phase B's `reclaimScope` (`L140-149`).
       - When Phase B finds no already-sealed candidates (`len(candidates) == 0`) while `storeOK(usage)` is still `false`:
         1. **Priority 1 — Dead-root workspaces (`ws != scope.currentWorkspace`):** find any workspace with `workspaceRootMissing(man.Root)`, `man.Capture == nil`, and an unprotected `GenerationActive` generation; seal it (`cat.SealGeneration(rec.ID)`) and reclaim it (calling `removeEmptyDeadWorkspace(cat)` afterward).
         2. **Priority 2 — Oldest inactive non-current workspace (`ws != scope.currentWorkspace`):** if still over `GlobalMaxBytes` / free-space after all dead-root workspaces are cleared, select the oldest unprotected `GenerationActive` generation across non-current workspaces with `man.Capture == nil` (ordered by `generationOrderKey`), seal it, and reclaim it.
       - Never seal or reclaim `scope.currentWorkspace`'s active generation or any `IsProtected()` generation in Phase B.
     - In `reclaimExpired` (`L457-565`): when running the global pass (`scopeWorkspace == ""`), also clean up empty dead-root workspace directories after reclaiming their expired generations, and treat missing-root workspaces whose active generation's snapshots are all expired (or hold 0 refs) as eligible to seal + remove.
     - Implement `func (m *Manager) SealWorkspace(ctx context.Context, workspaceRoot string) error` (acquiring ownership if needed or operating under the manager's lock): looks up the catalog for `workspaceRoot`, loads `man`, and if `man != nil && man.ActiveID != "" && man.Capture == nil`, seals `man.ActiveID` (ignoring `ErrNotExist` if the workspace has no store).
  2. In `internal/snapshot/retention_test.go` and `internal/snapshot/admission_test.go`, add:
     - `TestReclaimForAdmissionGlobalSealsAndRemovesDeletedWorktreeStore`: creates two workspaces under a tight `GlobalMaxBytes`, deletes workspace A's directory on disk while its single generation is still `GenerationActive`, triggers a capture in workspace B, and asserts workspace A's active generation is sealed and reclaimed, workspace A's `v2/<hash>` directory is removed, and workspace B's capture succeeds (never returning `ReasonBudgetExhausted`).
     - `TestReclaimForAdmissionGlobalFallsBackToOldestInactiveWorkspaceActiveGen`: verifies that when no dead-root or sealed generations exist and global budget is full, Phase B seals and reclaims the oldest non-current workspace's unprotected active generation without touching the current workspace's active generation or any protected generation.
     - `TestSealWorkspaceSealsActiveGenerationWithoutDeletingSnapshots`: verifies `SealWorkspace` transitions `ActiveID` to `GenerationSealed` while preserving existing snapshot refs for rollback.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/snapshot/...` — all pass.
- **Commit:** `bh-16: task 1 — reclaim dead-root and inactive active generations under global snapshot pressure`

---

## Task 2: Seal ephemeral worktree snapshot stores on `subagentwork` cleanup and `worktree.Finish`

- **Goal:** Wire `SealSnapshots` into `subagentwork` post-cleanup paths (`Integrate` and `Discard`) so ephemeral subagent worktrees seal their snapshot stores immediately upon worktree removal instead of accumulating hundreds of unsealed `GenerationActive` directories.
- **Files:**
  - `internal/subagentwork/mutation.go`
  - `internal/subagentwork/mutation_test.go`
  - `internal/app/subagent_idle.go`
- **Steps:**
  1. In `internal/subagentwork/mutation.go`:
     - Add `SealSnapshots func(ctx context.Context, root string)` to `MutationDeps`.
     - After `cleanupSource` succeeds in `Integrate` / `settleIntegrated`, `Discard` (`L600-619`), and `resumeCleanup` (`L624+`), if `deps.SealSnapshots != nil && rec.WorkspaceRoot != ""`, call `deps.SealSnapshots(ctx, rec.WorkspaceRoot)` (best-effort: log/ignore non-fatal errors so cleanup completion is never rolled back).
     - Note: on `Discard`, the discard rollback snapshot was captured *before* `cleanupSource`; sealing it afterward preserves the snapshot for immediate rollback while allowing retention/global pressure to reclaim it cleanly.
  2. In `internal/app/subagent_idle.go` (`lifecycleMutationDeps`, `L293`):
     - Wire `SealSnapshots` on `subagentwork.MutationDeps` to call the runtime's snapshot manager `SealWorkspace(ctx, root)` (when snapshots are enabled).
  3. In `internal/subagentwork/mutation_test.go`, add:
     - `TestIntegrateAndDiscardInvokeSealSnapshotsAfterCleanup`: asserts `deps.SealSnapshots` is invoked with the removed subagent's `WorkspaceRoot` after both `Integrate` and `Discard` finish `cleanupSource`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/subagentwork/... ./internal/app -run 'SubagentWork|Snapshot'` — all pass.
- **Commit:** `bh-16: task 2 — seal ephemeral worktree snapshot stores on subagentwork cleanup`

---

## Task 3: Fix `agent.run` built-in role fallback in `agent` param and improve `file.edit` unread-file retry guidance

- **Goal:** Stop `agent.run` from failing with `"custom agent not found: custom agent general/reviewer"` when a model passes a built-in role name in `agent`, and give `file.edit` actionable read-first guidance (plus immediate repeat-retry steering) on `"was never read this session"`.
- **Files:**
  - `internal/app/app.go`
  - `internal/app/app_test.go`
  - `internal/tools/native/file.go`
  - `internal/tools/native/file_test.go`
  - `internal/agent/execute.go`
  - `internal/agent/progress_test.go`
- **Steps:**
  1. **`agent.run` built-in role fallback (`internal/app/app.go:2513-2535, 2691-2708`):**
     - Add a small helper `isBuiltinSubagentRole(name string) bool` recognizing valid built-in `routing.AgentRole` values (`general`, `reviewer`, `subtask`, `planner`, `implementer`, `scout`, `tester`).
     - When `req.Agent != ""` is not present in `CustomAgents` (`router.ResolveCustomAgent` fails) and `isBuiltinSubagentRole(req.Agent)` is true and `req.Role == ""`: fall back cleanly to resolving `routing.AgentRole(req.Agent)` (treating `req.Agent` as `req.Role` in both the model-preview closure at `L2522` and the child-builder closure at `L2698`) instead of aborting `agent.run` with `"custom agent not found"`. *(If Direct Models M4 has already replaced `ResolveCustomAgent`, apply the same built-in role fallback on the M4 custom-agent lookup path.)*
  2. **`file.edit` `"was never read this session"` guidance (`internal/tools/native/file.go:612-614, 1000-1003, 1176-1178`, `internal/agent/execute.go:1189`):**
     - Enrich the `"was never read this session"` error string to clearly direct the next tool call:
       `file %s was never read this session; call file.read on %s first before retrying file.edit` (keeping `"was never read this session"` intact so existing tests and postmortem matchers keep matching!).
     - In `internal/agent/execute.go` around `L1189` (the repeat-failure hint injector): when `file.edit`/`file.write` repeats a `"was never read this session"` failure, emit a targeted hint directing the model to invoke `file.read` on that exact path before editing again.
  3. Add tests:
     - `internal/app/app_test.go`: `TestAgentRunFallsBackToBuiltinRoleWhenPassedAsAgentName`.
     - `internal/tools/native/file_test.go`: `TestFileEditNeverReadErrorGuidesToFileRead`.
     - `internal/agent/progress_test.go`: `TestRepeatNeverReadEditInjectsReadFirstHint`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/tools/native -run 'TestFileEdit|TestRead' && CGO_ENABLED=1 go test -race -count=1 ./internal/agent -run 'TestRepeat|TestExecute' && CGO_ENABLED=1 go test -race -count=1 ./internal/app -run 'TestAgentRun'` — all pass.
- **Commit:** `bh-16: task 3 — resolve built-in roles in agent.run and improve unread file.edit retry guidance`

---

## Final verification

```bash
CGO_ENABLED=1 go build ./cmd/marshal
CGO_ENABLED=1 go test -race -count=1 ./internal/snapshot/... ./internal/subagentwork/... ./internal/tools/native -run 'TestFileEdit|TestRead'
CGO_ENABLED=1 go test -race -count=1 ./internal/agent -run 'TestRepeat|TestPromptPrefixStableAcrossSteps'
go vet ./internal/snapshot/... ./internal/subagentwork/... ./internal/tools/native/... ./internal/agent/... ./internal/app/...
gofmt -l internal/snapshot internal/subagentwork internal/tools/native/file.go internal/agent/execute.go internal/app/app.go internal/app/subagent_idle.go
```

Expected: build succeeds, zero race reports, `TestPromptPrefixStableAcrossSteps` passes, `go vet` and `gofmt -l` produce no output.
