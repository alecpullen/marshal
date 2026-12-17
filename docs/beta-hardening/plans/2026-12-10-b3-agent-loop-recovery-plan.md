# B3 — Agent loop, cancellation & recovery robustness

- **Goal:** Eliminate remote-route infinite loops on rejected `question.ask`/`ask_user`/unsupported actions, abort tool batches cleanly on Esc (`context.Canceled`), fix `finalize`, `rolloverAndContinue`, `errRequestCeiling`, mid-turn vision rejection, empty `ToolCall.ID`, edited-shell `Auto` race, `requestSubagentConsent` cancellation, `waitForConnectivity` overshoot, native `runTurnEnd` transcript continuity, `maybeFinalizeOnStall` Send Now support, and mid-turn `@file` cache-prefix stability.
- **Non-goals:**
  - Do **not** change `Rollover.Cursor` or `Runner.CopyFrom` locking (owned by B1).
  - Do **not** touch `internal/llm/provider/` or `internal/oauth/` (owned by B4).
  - Do **not** touch `internal/pipeline/` or `internal/agent/swarm/` (owned by B5).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Sequence after B1 (both edit `internal/agent/runner.go` and `internal/agent/rollover.go`); parallel-safe with B2 and B4.
- **Base commit:** `6f933be06` (sequence after B1)
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B3

## Contracts

No external cross-package API changes; internal invariants enforced within `internal/agent`:

```go
// internal/agent/rollover.go
func (r *Runner) rolloverAndContinue(
	ctx context.Context,
	p provider.Provider,
	model string,
	wire []schema.ChatMessage,
	goal string,
	rf *schema.ResponseFormat,
	reason rollover.Reason,
) ([]schema.ChatMessage, error)
```

---

## Task 1: Fix remote-route infinite loops and mid-batch Esc (`context.Canceled`) abort

- **Goal:** Guarantee that rejected `question.ask`/`ask_user`/unsupported actions always advance overhead/stall budgets on remote routes (`maxTools == 0`), and that Esc cancellation (`context.Canceled`) stops launching further tools in a batch and exits cleanly via `failTurn`.
- **Files:**
  - `internal/agent/execute.go`
  - `internal/agent/runner.go`
  - `internal/agent/interrupt_test.go`
  - `internal/agent/budget_test.go`
- **Steps:**
  1. In `internal/agent/execute.go` (`executeNativeQuestionAsk`, `L1517-1522`):
     - On both rejection branches (`r.role() != RoleGeneral` and `Auto` mode), call `r.countToolCall(true, false)`, `r.noteInvalidArgs()`, and record the failed call in `r.tracker` so `budget.overhead` and `checkStall` terminate repeat loops on remote routes.
  2. In `internal/agent/runner.go` (`RunTaskWithImages`, `L2141-2190, 2286-2395`):
     - Move `consecutiveParseFailures = 0` and `budget.tools++` so rejected envelope branches (`ActionAskUser` disabled/invalid, `ActionQuestionAsk` disabled/invalid, `default:` unsupported action, and `allReadOnly` failure) charge `budget.overhead++` (via `budget.reclassifyAsOverhead()` or ordering) and update `r.tracker`, allowing `consecutiveParseFailures` to increment normally on `allReadOnly` failures.
  3. In `internal/agent/execute.go` (`executeNativeToolCalls`, `L1458-1496`, and `executeActions`, `L1662-1728`):
     - Before admitting/executing each subsequent tool call, check `if err := ctx.Err(); err != nil && !steeringStopped(ctx, err)`: settle the remaining unlaunched slots with `unlaunchedCallResult(ctx, action, err)` without invoking tool handlers (preventing synchronous writes like `file.write` on an already-cancelled context).
  4. In `internal/agent/runner.go` (`RunTaskWithImages`, `L2043-2061, 2193-2206`):
     - Immediately after appending `resultMsgs` from `executeNativeToolCalls` / `executeActions`, check `if err := ctx.Err(); err != nil && !steeringStopped(ctx, err) { return task, r.failTurn(task, err) }`.
  5. Add regression tests in `budget_test.go` and `interrupt_test.go`:
     - `TestRemoteRouteBoundedWhenQuestionAskRejectedInAutoMode`: remote route (`maxTools == 0`) with model repeating `question.ask` in `Auto` mode terminates via overhead/stall instead of looping infinitely.
     - `TestRemoteRouteBoundedOnEnvelopeAskUserAndUnsupportedAction`: same for envelope `ActionAskUser` (disabled) and unknown action type.
     - `TestEscCancelMidToolBatchSkipsRemainingToolsAndFailsTurn`: cancels `ctx` during tool 0 of a 2-tool batch (tool 1 is `file.write`), asserting tool 1 is never executed, disk is untouched, and `RunTask` returns `context.Canceled` via `failTurn` without attempting compaction.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/agent -run 'TestRemoteRouteBounded|TestEscCancelMidToolBatch|TestBudget|TestInterrupt'` — all pass.
- **Commit:** `bh-3: task 1 — bound rejected action loops and abort tool batches cleanly on Esc cancel`

---

## Task 2: Fix `finalize`, `rolloverAndContinue`, `errRequestCeiling`, vision retry, empty `ToolCall.ID`, and `Auto` approval race

- **Goal:** Close the core loop error-handling and provider-compatibility gaps across `finalize.go`, `rollover.go`, `chat.go`, `execute.go`, `runner.go`, and `subagent.go`.
- **Files:**
  - `internal/agent/rollover.go`
  - `internal/agent/finalize.go`
  - `internal/agent/chat.go`
  - `internal/agent/execute.go`
  - `internal/agent/runner.go`
  - `internal/agent/subagent.go`
  - `internal/agent/finalize_test.go`
  - `internal/agent/chat_retry_test.go`
  - `internal/agent/images_test.go`
  - `internal/agent/interaction_admission_test.go`
- **Steps:**
  1. In `internal/agent/rollover.go` (`L132-144`) and `internal/agent/runner.go` (`L1717, 1771`): pass `turnProvider, turnModel, effectiveRF` into `rolloverAndContinue` and forward them to `summarizeAndContinue` instead of `r.Provider`/`r.Model`/`r.ResponseFormat`.
  2. In `internal/agent/runner.go` (`L1886-1896, 2398-2439, 2484-2485`): whenever `r.finalize` returns `ferr != nil && !errors.Is(ferr, session.ErrSendNow)`, return `task, r.failTurn(task, ferr)` (fixing `consecutiveEmpty`, `consecutiveParseFailures`, budget exhausted, and `maybeFinalizeOnStall`).
  3. In `internal/agent/finalize.go` (`L138-144, 154-164`): substitute `emptyModelResponsePlaceholder` whenever `strings.TrimSpace(raw) == ""` before appending a `RoleAssistant` message on finalize retry.
  4. In `internal/agent/chat.go`:
     - `L171` (`chatWithRetryNoNativeTools`): add `|| errors.Is(err, errRequestCeiling)` to the non-retryable early-return guard.
     - `L937-953` (`chatOnceAttempt`): set `r.turnRequestOptions.visionOff = true` alongside `r.recordVisionRejection(...)`, and return/handle `retryErr` when the text-only fallback fails with a non-vision error.
  5. In `internal/agent/runner.go` (`L1998, 2039`): before appending `RoleAssistant` with native `res.ToolCalls`, assign a deterministic synthetic ID (`fmt.Sprintf("call_%d_%d", r.curStep, i)`) to any tool call whose `ID == ""`.
  6. In `internal/agent/subagent.go` (`L464-470, 946-948`): return/wrap `session.CheckSteering(ctx)` or `ctx.Err()` when `requestSubagentConsent` is cancelled so `steeringStopped` (`execute.go:1139`) recognizes steering interruption.
  7. In `internal/agent/execute.go` (`L380-396`): after `requestApproval` returns on an edited shell command, mirror `L307-328` by re-evaluating `editedCall` if `r.State.InteractionState().Auto` toggled on during the wait.
  8. Add targeted tests:
     - `TestFinalizeEmptyRetrySubstitutesPlaceholder` and `TestFinalizeCancelCallsFailTurn` (`finalize_test.go`).
     - `TestChatWithRetryNoNativeToolsDoesNotRetryRequestCeiling` (`chat_retry_test.go`).
     - `TestMidTurnVisionRejectionLatchesVisionOffForRemainingSteps` (`images_test.go`).
     - `TestNativeToolCallEmptyIDGetsSyntheticID` (`runner_misc_test.go` or `execute_internal_tool_test.go`).
     - `TestEditedShellApprovalAutoToggleMidWaitDoesNotStaleFail` (`interaction_admission_test.go`).
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/agent -run 'TestFinalize|TestChatWithRetry|TestMidTurnVision|TestNativeToolCallEmptyID|TestEditedShellApproval'` — all pass.
- **Commit:** `bh-3: task 2 — fix finalize, vision retry, ceiling retry, empty tool IDs, and approval race`

---

## Task 3: Fix `turnProvider == nil` guard, `visionRefusal` ordering, `waitForConnectivity` overshoot, native `runTurnEnd`, stall Send Now, and mid-turn `@file` cache stability

- **Goal:** Eliminate remaining P2 edge cases in `runner.go` and `chat.go` while keeping `TestPromptPrefixStableAcrossSteps` green.
- **Files:**
  - `internal/agent/runner.go`
  - `internal/agent/chat.go`
  - `internal/agent/cacheprefix_test.go`
  - `internal/agent/chat_retry_test.go`
  - `internal/agent/images_test.go`
  - `internal/agent/interrupt_test.go`
- **Steps:**
  1. In `internal/agent/runner.go`:
     - Guard `turnProvider == nil` before calling `Capabilities(ctx)` / `Name()` (`L1350, 1367, 1743`), returning an explicit error via `r.fail`.
     - Check `visionRefusal` (`L1321-1325`) *before* `AddMessageWithImages` (`L1215`), `IncrementTurnIndex`, and `TickSkillBodyAges` (or fail cleanly without leaving refused image messages in history).
     - In native `runTurnEnd` (`L1950-1956`): append `RoleAssistant{Content: res.Text, Reasoning: res.Reasoning}` before `runTurnEnd` appends its continuation user message, and clear `task.Summary = ""` when `continued == true`.
     - In `maybeFinalizeOnStall` (`L2459-2467`): wrap `r.requestAnswer` in `r.withToolOperationScope(ctx)` and handle `steeringStopped(ctx, waitErr)` by resetting tracker counts and continuing to `steeringCheckpoint`.
     - In `steeringCheckpoint` / `RunTaskWithImages` (`L954-996, 1628, 1675`): do not rewrite `RenderStable` in `messages[1]` mid-turn when a steering message contains `@file`; attach steered file content to the steering message (or volatile tail) for the active turn and apply `PinFiles` for the next turn so the prompt cache prefix stays byte-identical across steps.
  2. In `internal/agent/chat.go` (`waitForConnectivity`, `L397-432`): compute `remaining := r.effectiveReconnectMaxWait() - r.Now().Sub(started)` *before* `sleepCtx`, exit immediately if `remaining <= 0`, and cap `delay` to `remaining`.
  3. Add regression tests:
     - `TestMidTurnSteeringAtFileKeepsPromptPrefixStable` (`cacheprefix_test.go`).
     - `TestWaitForConnectivityDoesNotOvershootMaxWait` (`chat_retry_test.go`).
     - `TestVisionRefusalDoesNotPersistOrphanedImageTurn` (`images_test.go`).
     - `TestMaybeFinalizeOnStallSupportsSendNow` (`interrupt_test.go`).
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/agent/...` — all tests including `TestPromptPrefixStableAcrossSteps` pass.
- **Commit:** `bh-3: task 3 — fix provider nil guard, vision refusal order, reconnect cap, stall Send Now, and @file prefix stability`

---

## Final Verification

```bash
go vet ./internal/agent/...
CGO_ENABLED=1 go test -race -short -count=1 ./internal/agent/...
```

Expected outcome: zero vet warnings, zero data races, and the full `internal/agent` suite passes.
