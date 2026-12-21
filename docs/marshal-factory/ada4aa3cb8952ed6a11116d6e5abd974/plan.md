# Implementation Plan: Factory OCR Lifecycle, Cancellation, Evidence & Rebinding

Follow `AGENTS.md`. Keep `web/` standard-library only (`TestWebIsStdlibOnly`). Preserve all security invariants in `internal/ocr/history_test.go`.

---

### Task 1: Fix OCR cancellation leak (`cancellable(ctx)` + `$/cancel_request`) and worktree D6 history scope

**Files:**
- `internal/acp/ocr.go`
- `internal/acp/ocr_test.go`
- `internal/ocr/runner.go`
- `web/bridge/child.go`
- `web/bridge/child_test.go` (or `web/bridge/registry_test.go`)

**Changes:**
1. In `internal/acp/ocr.go` (`(*ocrHost).Review`, lines 258-356):
   - Derive `runCtx, cancel := cancellable(ctx); defer cancel()` at the start of `Review`, and pass `runCtx` into `ocr.AcquireLease(runCtx, h.leaseDir)` and `h.run(runCtx, ...)`.
   - At line 338, set `scope.Project = checkout` (matching `req.Root = checkout`), while keeping `binding.Project` for `trust.StatusFor` (line 279) and `ocr.ResolveProfile` (line 304), so `History.Retain` and `History.Restore` validate against and restore into the reviewer's actual worktree checkout.
2. In `internal/ocr/runner.go` (`retainAndCompare`, lines 180, 209):
   - Log any non-nil error from `req.History.Retain(...)` via `slog.Default().Warn("ocr: retain history session failed", "code", CodeOf(err), "err", err)` instead of silently discarding it.
3. In `web/bridge/child.go` (`(*Child).Request`, lines 480-485):
   - In the `case <-ctx.Done():` branch, after removing `id` from `c.pending`, send a best-effort cancellation notification `_ = c.Notify("$/cancel_request", map[string]any{"id": id})` before returning `ctx.Err()` (only if the child pipe is still open; ignore write errors so shutdown never blocks or panics).
4. Add tests:
   - In `internal/acp/ocr_test.go`:
     - Verify `$/cancel_request` cancels an in-flight `(*ocrHost).Review` (both while waiting/running `h.run` and while releasing the lease immediately).
     - Verify a reviewer session whose `checkout` is a worktree distinct from `binding.Project` passes `scope.Project == checkout` while checking trust/grants against `binding.Project`.
   - In `web/bridge/child_test.go`: verify cancelling `ctx` during `(*Child).Request` emits a `$/cancel_request` notification with the matching numeric `id`.

**Verify:**
```bash
go test -race ./internal/ocr/... ./internal/acp -run "TestOCR" ./web/bridge -run "TestChild|TestWebIsStdlibOnly" -v
```

---

### Task 2: Fix 64-byte evidence IDs, `Reused`-file finding preservation, and `factoryOCREvidenceSection` dedup

**Files:**
- `internal/ocr/result.go`
- `internal/ocr/result_test.go`
- `web/bridge/factory_ocr.go`
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_ocr_test.go`

**Changes:**
1. In `internal/ocr/result.go` (`decodeFindings`, line 719):
   - Ensure generated finding IDs (`<runID>:<index>`) never exceed 64 bytes: compute `suffix := fmt.Sprintf(":%d", i+1)` and trim `runID` on a UTF-8 rune boundary to at most `64 - len(suffix)` bytes before joining, so distinct findings keep distinct `<= 64`-byte IDs.
2. In `web/bridge/factory_ocr.go`:
   - In `factoryOCREvidenceFindings` (lines 695-705): when deduplicating colliding IDs with `-%d`, clip the base `id` to `factoryOCRMaxIDBytes - len(suffixStr)` (on a UTF-8 rune boundary) before appending `suffixStr`, guaranteeing `len([]byte(unique)) <= factoryOCRMaxIDBytes` always holds.
   - In `factoryOCRReviewDecode` (line 859): change the `checkMembership` guard to require `run.Coverage.Reused == 0` (`if run.Coverage != nil && run.Coverage.Reused == 0 && len(run.Coverage.CompletedPaths) > 0 && run.Coverage.Completed <= len(run.Coverage.CompletedPaths)`) so findings on cache-reused files are never silently dropped.
3. In `web/bridge/factory_prompts.go` (`factoryOCREvidenceSection`, lines 1106-1200):
   - Replace the duplicated ID-dedup loop with a direct call to `factoryOCREvidenceFindings(run)` so prompt evidence IDs and synthesis `EvidenceIDs` can never drift.
   - Wrap the marshaled JSON evidence block with `codeFence(string(raw))` instead of a fixed ```` ```json ```` fence.
4. Add tests:
   - `internal/ocr/result_test.go`: `runID` of 64+ bytes with multiple findings produces unique `<= 64`-byte IDs.
   - `web/bridge/factory_ocr_test.go`: colliding 64-byte finding IDs deduplicate within 64 bytes; OCR run with `Completed > 0` and `Reused > 0` preserves findings on reused files; `factoryOCREvidenceSection` handles triple backticks inside OCR explanations safely.

**Verify:**
```bash
go test ./internal/ocr/... ./web/bridge -run "TestFactoryOCR" -v
```

---

### Task 3: Rebind `ocrWorker` on reviewer load/resume/recovery and enforce MCP / follow-up OCR verification parity

**Files:**
- `web/bridge/workspace.go` (only if persisting `OCRWorker` on `Agent`, or derive from `FactoryItem` without changing workspace schema)
- `web/bridge/registry.go`
- `web/bridge/fleet.go`
- `web/bridge/factory_ownership.go`
- `web/bridge/factory_http.go`
- `web/bridge/factory_ocr_test.go`

**Changes:**
1. **Reviewer `ocrWorker` rebinding (`web/bridge/registry.go`, `web/bridge/fleet.go`, `web/bridge/factory_ownership.go`):**
   - Add an optional `OCRWorker` field (using the same struct type as `SpawnOptions.OCRWorker`, with `json:"ocrWorker,omitempty"`) to `sessionParams` (`registry.go:262-270`) so `session/load` and `session/resume` include `"ocrWorker"` when non-nil.
   - Store the reviewer's `OCRWorker` binding on `Agent` (or derive it via a small helper from the agent's `FactoryItemID`/`FactoryRole == "reviewer"` and project root, using the exact same `project`/`worker` fields `Fleet.spawn` passes at `fleet.go:2398-2403`) so:
     - `Fleet.restoreSession` (`fleet.go:3475, 3486`) passes `OCRWorker` on `session/load` / `session/resume`.
     - `Registry.resumeAll` (`registry.go:2004`) preserves `OCRWorker` on reconnect/restart.
     - `Fleet.ResumeFactoryWorkerFresh` (`factory_ownership.go:486-505`) passes `"ocrWorker"` on `session/new` when recovering a reviewer worker.
2. **MCP & follow-up OCR verification parity (`web/bridge/factory_http.go`):**
   - In `CommandAuthorized` (lines 742-783):
     - On `approve`, call `a.factoryVerifyOCRConfig(ctx, item.Draft.Config)` identically to `Command` (line 908).
     - On `retry` with `cmd.Replacement != nil`, call `a.factoryApproveOCRConfig(ctx, replacement.Config)` identically to `Command` (line 944).
   - In `Command`'s `revision_follow_up_confirm` branch (lines 1025-1041): resolve and verify `cmd.Revision.FollowUp.Config` via `a.factoryResolveOCRConfig` / `a.factoryVerifyOCRConfig` (updating the follow-up's config before storing) so unresolved `{mode, profile}` succeeds and stale/forged descriptors are rejected.
3. Add tests in `web/bridge/factory_ocr_test.go`:
   - Resumed, restored, and freshly recovered reviewer sessions include `ocrWorker` in `session/load`, `session/resume`, and `session/new`.
   - `CommandAuthorized` (`approve` and `retry` with `Replacement`) rejects a drifted OCR profile digest with `ErrFactoryConflict` and resolves `{mode, profile}` cleanly.
   - `revision_follow_up_confirm` resolves/verifies OCR config on the follow-up.

**Verify:**
```bash
go test ./web/bridge -run "TestFactoryOCR|TestFactoryRevision|TestMCPFactory" -v
```

---

### Task 4: Harden `factoryOCRClipString`, `factoryOCRShadowPass`, atomic `factoryOCRSetAside`, comparison sanitization, and length bounds

**Files:**
- `web/bridge/factory_ocr.go`
- `web/bridge/factory_ocr_test.go`

**Changes:**
1. In `web/bridge/factory_ocr.go`:
   - **Single-line vs multiline clipping (`factoryOCRClipString`, lines 395-447):**
     - Add `allowNewlines bool` parameter: check `!utf8.ValidString(s)` before calling `strings.ToValidUTF8` so stripped invalid UTF-8 sets `changed = true`; when `!allowNewlines`, replace `\n`, `\r`, `\t` with `' '` (collapsing control chars identically to `internal/ocr/result.go:838`).
     - Pass `allowNewlines = false` for all single-line fields (`ReasonCode`, `RunID`, `EngineVersion`, `Provider`, `Model`, `SessionID`, `FailedItems[].Classification/Reason`, `Findings[].ID/Category/Path`, `Comparison.*`) and `true` only for `Explanation` / `background`.
   - **Bound alignment & path rejection (lines 365-374, 482, 872):**
     - Align bridge bounds with host bounds (`factoryOCRMaxModelBytes = 256`, `factoryOCRMaxVersionBytes = 128`, `factoryOCRMaxRunIDBytes = 256`, `factoryOCRMaxCategoryBytes = 128`) so valid configured profiles and host outputs never suffer false `profile_mismatch` or false `partial (truncated)`.
     - For `Path` exceeding `factoryOCRMaxPathBytes`, drop/skip the finding or path entry and set `truncated = true` rather than prefix-clipping it into a fabricated nonexistent path.
   - **Cancellation & start refusal in `factoryOCRShadowPass` (lines 1685-1695):**
     - When `factoryOCRAncestor` returns `!ok`, check `if ctx.Err() != nil { return ctx.Err() }` before calling `factoryOCRSetAside` so a shutdown/stop never journals permanent `base_unavailable`.
     - Distinguish `ErrFactoryOCRAlreadyRecorded` (do not launch a duplicate RPC) and surface non-reusable `factoryOCRRunStart` errors (such as `ErrFactoryConflict` or store errors) instead of silently continuing into stale reviewer prompt dispatch.
   - **Atomic `factoryOCRSetAside` (lines 1397-1404):**
     - Record pre-launch terminal set-aside states (`skipped`/`empty_delta`, `unavailable`/`not_ancestor`/`base_unavailable`) in a single guarded journal mutation (never writing a separate `"running"` entry that can be stranded if finish fails).
   - **Comparison hygiene (`factoryOCRComparisonSanitize` / `factoryOCRComparisonIdentity`, lines 1007-1116):**
     - When `in.State == "unavailable"`, skip decoding the four comparison finding buckets so they cannot falsely set `truncated = true`.
     - In `factoryOCRComparisonIdentity`, reject `c.BeforeSessionID == c.AfterSessionID` as invalid/unavailable.
2. Add tests in `web/bridge/factory_ocr_test.go` covering each hardened path above.

**Verify:**
```bash
go test -race ./internal/ocr/... ./internal/acp/... ./web/bridge/...
```
