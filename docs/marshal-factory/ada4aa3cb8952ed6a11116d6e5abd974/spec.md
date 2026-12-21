# Factory OCR: Cancellation Leak, Worktree History Scope, Evidence & Reuse Fixes, and Reviewer Rebinding

## Problem

Auditing both the host (`internal/acp/ocr.go`, `internal/ocr/`) and bridge (`web/bridge/child.go`, `web/bridge/factory_ocr.go`, `web/bridge/factory_http.go`, `web/bridge/registry.go`, `web/bridge/fleet.go`, `web/bridge/factory_ownership.go`) sides of Factory OCR on `origin/main` exposed two P0 operational/correctness bugs, four P1 bugs, and four P2 hardening defects:

1. **P0 — Cancellation leak orphans `ocr` subprocess and holds host-wide flock lease for 10+ minutes (`internal/acp/ocr.go:258, 313, 347`, `web/bridge/child.go:480-485`).**
   - `(*ocrHost).Review` never wraps `ctx` with `cancellable(ctx)`, so `$/cancel_request` cannot cancel `ocr.AcquireLease` or `h.run`.
   - `(*Child).Request` deletes its pending waiter and returns `ctx.Err()` on `<-ctx.Done()` without sending `$/cancel_request` to the child.
   - When an item is stopped/cancelled or hits `factoryOCRShadowDeadline`, the orphaned `ocr` subprocess keeps burning tokens and holding the host-wide flock lease (`activeOCRRun` + flock), causing all other items' OCR passes on the host to fail with `busy`.
2. **P0 — Repair-round OCR session retention & comparison (`D6`) silently fails on every real factory reviewer worktree (`internal/acp/ocr.go:333-356`, `internal/ocr/runner.go:180, 209`).**
   - `(*ocrHost).Review` passes `scope.Project = binding.Project` (main repo root) while `req.Root = checkout` (the reviewer's isolated git worktree).
   - `ocr` records `session_start.cwd = checkout`, and `History.Retain` (`internal/ocr/history.go:408, 432`) validates `start.Cwd` against `scope.Project` (`binding.Project`) — always failing with `CodeIdentityMismatch`, which `runner.go:180, 209` silently discards (`_ = req.History.Retain(...)`). Meanwhile `History.Restore` restores under `encodeHistoryRepoPath(scope.Project)` instead of `encodeHistoryRepoPath(checkout)` where `ocr session compare --repo inv.root` looks.
   - Per `internal/ocr/history_test.go:87-105` (*"multiple worktrees are separate scopes and never relabelled"*), `HistoryScope.Project` must be the canonical reviewer `checkout` path (while `binding.Project` remains the project root for `trust.StatusFor` and `ocr.ResolveProfile`), and retention failures must be logged rather than silently swallowed.
3. **P1 — Assisted review synthesis hard-fails when `runId >= 63` bytes or on duplicate 63–64 byte finding IDs (`internal/ocr/result.go:719`, `web/bridge/factory_ocr.go:695-705, 888`, `web/bridge/factory_prompts.go:1106-1116`, `internal/acp/synthesize.go:161`).**
   - `decodeFindings` builds `fmt.Sprintf("%s:%d", runID, i+1)` without a 64-byte cap; `factoryOCRReviewDecode` clips `f.ID` to 64 bytes (creating collisions and falsely setting `truncated = true`); `factoryOCREvidenceFindings` (and its duplicate in `factoryOCREvidenceSection`) appends `-%d` without re-bounding, producing 66-byte IDs that `validateSynthesizeParams` rejects with `-32602 invalid params`.
4. **P1 — `factoryOCRReviewDecode` silently drops all findings on `Reused` files when `CompletedPaths` is complete (`web/bridge/factory_ocr.go:857-878`).**
   - `Coverage.CompletedPaths` only lists `Completed` files (never `Reused`), yet `factoryOCRReviewDecode` enables strict `CompletedPaths` membership even when `run.Coverage.Reused > 0`, silently discarding every finding on a cache-reused file without setting `truncated = true`.
5. **P1 — Resumed, reattached, restarted, or freshly recovered reviewer workers permanently lose their `ocrWorker` binding (`web/bridge/registry.go:262-270`, `web/bridge/fleet.go:3475, 3486`, `web/bridge/factory_ownership.go:486-505`).**
   - `ocrHost.bindings` is in-memory on the child process and `internal/acp/ocr.go:179-209` already supports `ocrWorker` on `session/load` and `session/resume`, but `web/bridge/` only sends `ocrWorker` in `Fleet.spawn` — never in `sessionParams` (`restoreSession`, `resumeAll`) or `ResumeFactoryWorkerFresh`.
6. **P1 — MCP `CommandAuthorized` (`approve`/`retry`) and `revision_follow_up_confirm` bypass OCR profile verification and resolution (`web/bridge/factory_http.go:742-783, 1025-1041`).**
   - Studio's `Command` calls `factoryVerifyOCRConfig` on `approve` and `factoryApproveOCRConfig` on `retry` (`Replacement != nil`), whereas `CommandAuthorized` calls neither and `revision_follow_up_confirm` skips resolution/verification entirely.
7. **P2 sanitization, cancellation, atomicity, and bound alignment (`web/bridge/factory_ocr.go`, `internal/ocr/`):**
   - `factoryOCRClipString` keeps `\n`/`\t` on single-line fields that `factoryOCRRunValidate` then rejects (wiping the whole OCR run to `invalid_result`), and fails to mark `changed = true` when stripping invalid UTF-8.
   - `factoryOCRShadowPass` misclassifies `ctx.Canceled` during `factoryOCRAncestor` as permanent `base_unavailable` and returns `nil`, and swallows `factoryOCRRunStart` guard refusals.
   - `factoryOCRSetAside` writes start + finish in two separate mutations and discards the finish error, risking a stranded `"running"` round.
   - Host vs bridge field-length mismatches (`Model`, `Version`, `RunID`, `Category`, `Path`) can trigger false `profile_mismatch`, false `partial (truncated)`, or mid-path truncation into fabricated filenames.
   - `factoryOCRComparisonSanitize` decodes buckets even when `State == "unavailable"` (triggering false `truncated = true`), and `factoryOCRComparisonIdentity` allows `BeforeSessionID == AfterSessionID`. `factoryOCREvidenceSection` uses a fixed ```` ```json ```` fence instead of `codeFence`.

## Goals & Decisions

1. **End-to-end RPC cancellation (`internal/acp/ocr.go`, `web/bridge/child.go`):**
   - Wrap `(*ocrHost).Review` with `runCtx, cancel := cancellable(ctx); defer cancel()` and pass `runCtx` to `ocr.AcquireLease` and `h.run`.
   - In `(*Child).Request` (`web/bridge/child.go:480-485`), on `<-ctx.Done()`, send best-effort `c.Notify("$/cancel_request", map[string]any{"id": id})` before returning `ctx.Err()`.
2. **Worktree-consistent D6 history scoping (`internal/acp/ocr.go`, `internal/ocr/runner.go`):**
   - In `(*ocrHost).Review` (line 338), set `scope.Project = checkout` (while keeping `binding.Project` for `trust.StatusFor` and `ocr.ResolveProfile`) so `History.Retain` and `History.Restore` validate `session_start.cwd` against and restore into the reviewer's actual checkout path while preserving all `history_test.go` invariants.
   - In `internal/ocr/runner.go:180, 209`, log any non-nil `Retain` error via `slog.Default().Warn(...)` instead of discarding it silently.
3. **64-byte evidence IDs, `Reused`-file preservation, and prompt dedup (`internal/ocr/result.go`, `web/bridge/factory_ocr.go`, `web/bridge/factory_prompts.go`):**
   - In `internal/ocr/result.go:719`, bound generated finding IDs to 64 bytes (clipping `runID` prefix before `:%d` when needed) so valid host findings never collide or falsely trigger bridge truncation.
   - In `web/bridge/factory_ocr.go:695-705` (`factoryOCREvidenceFindings`), clip base `id` to `factoryOCRMaxIDBytes - len(suffixStr)` before appending `-%d`.
   - In `web/bridge/factory_prompts.go:1106-1200` (`factoryOCREvidenceSection`), call `factoryOCREvidenceFindings(run)` directly instead of duplicating the dedup loop, and wrap JSON evidence with `codeFence(string(raw))`.
   - In `web/bridge/factory_ocr.go:859` (`factoryOCRReviewDecode`), only enable `checkMembership` when `run.Coverage.Reused == 0 && len(run.Coverage.CompletedPaths) > 0 && run.Coverage.Completed <= len(run.Coverage.CompletedPaths)`.
4. **Reviewer `ocrWorker` rebinding on load/resume/recovery (`web/bridge/registry.go`, `web/bridge/fleet.go`, `web/bridge/factory_ownership.go`):**
   - Persist the `OCRWorker` binding on the agent record (or derive it from the agent's factory item/role/spawn effect and approved config) and include `OCRWorker` in `sessionParams` so `session/load`, `session/resume` (`restoreSession`, `resumeAll`), and `ResumeFactoryWorkerFresh` (`session/new`) re-establish the reviewer's `ocrHost` binding on the child.
5. **MCP & follow-up OCR verification parity (`web/bridge/factory_http.go`):**
   - Call `a.factoryVerifyOCRConfig` on `approve` and `a.factoryApproveOCRConfig` on `retry` (`cmd.Replacement != nil`) in `CommandAuthorized`.
   - Resolve/verify `cmd.Revision.FollowUp.Config` in `revision_follow_up_confirm` before persisting.
6. **Sanitization, lifecycle & bound hardening (`web/bridge/factory_ocr.go`, `internal/ocr/`):**
   - Add `allowNewlines bool` to `factoryOCRClipString` (replacing `\n`/`\t` with `' '` when `false`, and setting `changed = true` when `!utf8.ValidString(s)`), passing `false` for all single-line fields and `true` only for `Explanation` / `background`.
   - In `factoryOCRShadowPass`: return `ctx.Err()` if `ctx.Err() != nil` after `factoryOCRAncestor`; do not launch a second RPC on `ErrFactoryOCRAlreadyRecorded` and surface non-reusable `factoryOCRRunStart` errors cleanly.
   - Record pre-launch `factoryOCRSetAside` outcomes atomically in a single guarded journal mutation (never leaving a round stranded in `"running"`).
   - Align host/bridge length bounds (`Model <= 128`, `Version <= 64` enforced in `factoryNormalizeOCRConfig` and `host/ocr_profiles` / `invocation.go` or widened consistently to `256`/`128` on both sides) and reject/drop overlong finding/coverage paths instead of prefix-clipping them into nonexistent filenames.
   - Skip decoding comparison buckets in `factoryOCRComparisonSanitize` when `State == "unavailable"`, and reject `c.BeforeSessionID == c.AfterSessionID` in `factoryOCRComparisonIdentity`.

## Non-Goals

- Weakening `internal/ocr/history_test.go`'s cross-worktree isolation invariant (sessions are never relabelled across different checkouts).
- Changing `internal/agent/report_synth.go` or `web/bridge/factory_synthesize.go` (handled in `factory-synth-1-correctness`).

## Verification

- `go test -race ./internal/ocr/... ./internal/acp/... ./web/bridge/...` passes, including `TestWebIsStdlibOnly` and new tests for every P0/P1/P2 fix above.
