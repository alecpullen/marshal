---
key: factory-report-synthesis-2
needs:
  - key: factory-report-synthesis-1
---

# Factory Report Synthesis 2: Bridge Client, Worker Wiring, and Continuation Recovery

Date: 2026-12-12
Design: `docs/studio-fleet-factory/factory-report-synthesis-design.md` (decisions D1–D9)
Depends on: `factory-report-synthesis-1`
Authored against `main` at `0c0f0163`.

## Goal

Wire Studio-side report synthesis into `web/bridge` so every factory implementer and reviewer turn (`Execute`, `Continue`, and crash-recovered continuations) synthesizes its `FactoryReport` through the control agent's `host/synthesize_report` RPC, while keeping `web/` strictly standard-library-only and falling back cleanly to `ParseFactoryReport` when talking to an older control agent that returns `ErrUnsupported`.

## Scope and files owned

- **Create**: `web/bridge/factory_synthesize.go`
- **Create**: `web/bridge/factory_synthesize_test.go`
- **Modify**: `web/bridge/factory_workers.go` (`Execute`, `Continue`, `continuationEvidence`, `factoryWorkers` seam)
- **Modify**: `web/bridge/factory_recovery.go` (`recoveryContinuationOutcome` synthesis support for recovered continuations)

Do **not** change worker prompt wording in `web/bridge/factory_prompts.go` yet (that is Plan 3), and do **not** import any `marshal/internal/...` or third-party package in `web/`.

## Tasks

### Task 1 — Stdlib-only synthesis client & grounding helpers in `web/bridge/factory_synthesize.go`

Create `web/bridge/factory_synthesize.go` (Go standard library only):

1. **Wire mirrors** matching `internal/acpwire/synthesize.go` (`factorySynthRequest`, `factorySynthGitContext`, `factorySynthReviewContext`, `factorySynthResponse`, `factorySynthFinding`, `factorySynthNarration`, `factorySynthExcerpt`).
2. **Injectable synthesizer seam on `factoryWorkers`**:
   - Add an optional `synthesize func(ctx context.Context, req factorySynthRequest) (factorySynthResponse, error)` field on `factoryWorkers` (or `Fleet`) for hermetic unit testing.
   - Default production implementation calls `w.fleet.controlCall(ctx, "host/synthesize_report", paramsMap, false)` with a `65s` timeout (slightly above the host's `60s` timeout so host timeout errors surface cleanly).
   - Propagate `ErrUnsupported` unchanged when `controlCall` gets JSON-RPC `-32601`.
3. **Turn evidence extraction (`factoryTurnEvidence(afterStack json.RawMessage, oldFinalID string)`)**:
   - Locate the new `Kind == "final"` node (`finalID != "" && finalID != oldFinalID`) and its parent turn ID (`Parent`).
   - Extract `finalMessage = node.Message.Content`.
   - If `len([]rune(strings.TrimSpace(finalMessage))) < 200`, also collect up to the last 2 non-empty assistant `Kind == "message"` nodes (`Message.Role == "assistant"`) sharing the same `Parent` turn ID, capped at 24 KiB total (UTF-8 rune-safe).
4. **Local `gitContext` collection (`factoryCollectGitContext(ctx, dir, baseSHA, headSHA)`)**:
   - For `role == "implementer"`, when `dir != ""`, run `w.fleet.git.runCtx`:
     - `git log --format=%h %s <base>..HEAD` (capped at 4 KiB)
     - `git diff --stat <base>..HEAD` (capped at 4 KiB)
   - Best-effort: if git fails (e.g. `needs_input` before committing, or unit test without real repo), omit `gitContext` rather than failing the turn.
5. **Reviewer `reviewContext` assembly**:
   - Populate `BaseSHA: effect.ExpectedBase`, `HeadSHA: effect.ExpectedHead`, and `EarlierFindings` formatted from `factoryRepairEvidenceOf(item, effect)` (same `round N [severity] title (path)` lines used in `factoryRepairReviewSection`).
6. **Plan truncation & routing**:
   - Cap `approval.Plan` to 8 KiB (UTF-8 rune-safe).
   - Pass `Routing: factoryWorkerRoute(approval.Config.ImplementerRouting, "implementer")` for **both** implementer and reviewer turns (decision D2).
7. **Deterministic stamping & validation (`factoryReportFromSynthesis(res, effect, role)`)**:
   - Stamp `OperationID = effect.ID`.
   - If `res.Outcome == "incomplete"`: return an explicit error naming `res.Reason` (caller wraps with `ErrFactoryInvalidResult`). Never coerce `incomplete` to `complete`.
   - Validate `Outcome` in `{"complete", "needs_input"}`.
   - For `needs_input`: require non-empty `Question` and `Reason`.
   - For `complete`: require non-empty `Summary`.
   - For `role == "reviewer"` and `Outcome == "complete"`:
     - Preserve the `inputsAccessible == false` -> `needs_input` rule (identical to `web/bridge/factory_prompts.go:222-236`: require non-empty `Reason`, rewrite `Outcome = "needs_input"` with the standard human prompt).
     - Stamp `BaseSHA = effect.ExpectedBase`, `HeadSHA = effect.ExpectedHead` (require both non-empty).
     - Normalize findings using `factoryFindingTitleFromBody`, drop nameless `nit`, reject nameless `blocking`/`should-fix` or invalid severities.
   - For `role == "implementer"` and `Outcome == "complete"`:
     - Require non-nil `Narration` with non-empty `Issue` and `Approach`.
     - Run `validateFactoryNarration(report.Narration)` as defense-in-depth.

### Task 2 — Wire synthesis into `factoryWorkers.Execute` and `factoryWorkers.Continue`

In `web/bridge/factory_workers.go`:

1. Extract a shared helper `(w *factoryWorkers) resolveReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, afterStack json.RawMessage, oldFinalID string) (FactoryReport, error)`:
   - Extracts `finalID`, `finalMessage`, `recentAssistant` via `factoryTurnEvidence`.
   - Rejects with `ErrFactoryInvalidResult` if no new final node arrived or both `finalMessage` and `recentAssistant` are blank.
   - Attempts synthesis via `w.synthesizeReport(ctx, item, effect, worker, finalMessage, recentAssistant)`.
   - If synthesis returns `ErrUnsupported` (older control agent binary or legacy test stub that does not implement `host/synthesize_report`), falls back cleanly to `ParseFactoryReport(finalMessage, effect.ID, worker.Role, effect.ExpectedBase, effect.ExpectedHead)`.
   - Any other synthesis or validation error returns `fmt.Errorf("%w: %v", ErrFactoryInvalidResult, err)`.
2. Call `w.resolveReport(...)` in `Execute` (`factory_workers.go:282-290`) and `Continue` (`factory_workers.go:871-882`).
3. In `Continue`:
   - Remove the hard pre-check requiring `factoryReportContinuationID(message) == d.ContinuationID` when synthesis succeeds (because `final != "" && final != oldFinal` on the synchronous continuation turn already proves the reply belongs to this continuation, and `result.Continuation = d.ContinuationID` is stamped deterministically).
   - Keep the `factoryReportContinuationID` check **only** on the `ErrUnsupported` legacy fallback path so legacy tests and mixed-version rollouts keep their exact behavior!

### Task 3 — Structural continuation binding & recovery synthesis

1. In `web/bridge/factory_workers.go` (`continuationEvidence`, lines 968-1018):
   - Extend the stack unmarshal struct to also read `Message.Role`.
   - Collect the set of turn IDs (`Parent`) that contain a `Kind == "message"` node with `Message.Role == "user"` whose `Content` contains `"Continuation ID: " + d.ContinuationID` (and `Parent != d.ParentTurnID`).
   - A `Kind == "final"` node with non-empty `Message.Content` and `Parent != "" && Parent != d.ParentTurnID` satisfies `ev.Accepted = true` if **either**:
     - its `Parent` is in the matched continuation turns (structural binding, decision D9), **or**
     - `factoryReportContinuationID(node.Message.Content) == d.ContinuationID` (backwards compatibility for legacy in-flight turns).
   - Keep `ev.Dispatched = true` when any root turn `!= d.ParentTurnID` exists or a matching continuation turn exists.
2. In `web/bridge/factory_recovery.go` (`recoveryContinuationOutcome`, lines 287-338):
   - First try `ParseFactoryReport(proof.Report, e.ID, worker.Role, e.ExpectedBase, e.ExpectedHead)` (handles legacy JSON turns with zero extra calls).
   - If that fails and the controller's effects adapter supports report synthesis (via a small optional interface `factoryReportSynthesizer` implemented by `*factoryEffects` delegating to `f.workers`), synthesize from `proof.Report` for `(item, e, *worker)`. If synthesis fails or is unsupported, return `(out, false)` so recovery stays safely conservative.

### Task 4 — Unit tests in `web/bridge/factory_synthesize_test.go`

Add thorough unit tests (all hermetic, no live LLM or network):

- Implementer `Execute` with plain-markdown final message -> calls synthesizer with `role: "implementer"`, `implementerRouting` (`role: "implementer"`), `gitContext`, stamps `operationId`, populates `Narration`, passes `factoryDelegatedIntegration`.
- Reviewer `Execute` with plain-markdown final message -> calls synthesizer with `role: "reviewer"`, **implementer's** `implementerRouting` (verifying decision D2!), `reviewContext` (including `earlierFindings` on repair rounds), stamps `baseSha`/`headSha`, preserves findings.
- Reviewer `inputsAccessible: false` synthesized -> converted to `needs_input` with reviewer's `reason`.
- Synthesizer returning `outcome: "incomplete"` -> rejected as `ErrFactoryInvalidResult` (never completes).
- Short-final fallback (`finalMessage: "Done."`) includes up to 2 recent assistant messages from the same turn (and excludes messages from earlier turns).
- Control agent returning `ErrUnsupported` -> cleanly falls back to `ParseFactoryReport` (preserving `continuationId` check in `Continue`).
- `Continue` with plain-markdown reply -> succeeds without JSON `continuationId` and stamps `result.Continuation = d.ContinuationID`.
- `continuationEvidence` + `recoveryContinuationOutcome` with structural user-prompt binding (`"Continuation ID: ..."` in user node + plain-markdown final node) AND legacy JSON `continuationId` backwards compatibility.
- `TestWebIsStdlibOnly` passes.

## Verification

Run and ensure all pass:

```bash
umask 0022 && go test ./web/bridge/... -run 'TestFactorySynthesize|TestFactoryWorker|TestFactoryRecovery|TestFactorySubagent|TestFactoryPrompt|TestWebIsStdlibOnly'
umask 0022 && go test ./web/bridge/...
go vet ./web/bridge/...
```
