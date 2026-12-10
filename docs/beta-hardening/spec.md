# Core Agent & TUI Beta Hardening — Design Specification

**Status** — Approved audit scope, 10 December 2026. Authored against `6f933be06`.

## 1. Goal & Scope

Resolve all verified P0, P1, and P2 stability, data-integrity, concurrency, resource-leak, and safety bugs discovered in the alpha-to-beta core agent and TUI/client-seam audits so Marshal's single-agent loop, providers, tool/sandbox execution, persistence/rollover, multi-agent pipelines, interactive TUI, and daemon attach/fleet loop are reliable enough for beta release.

### Non-goals
- Do **not** change user-facing configuration schemas or remove model presets/profiles (handled separately by `docs/direct-models/`, which lands ahead of B6 — so B6 intentionally excludes `presetflow/` and `ActivePreset`/`AgentProfiles` panel paths).
- Do **not** alter Flutter Studio UI (`app/`) or `web/bridge/contract/`.
- Do **not** add new features beyond fixing the verified stability, safety, and correctness bugs below.

---

## 2. Hardening Domains & Behavioral Invariants

### Domain B1 — Rollover, Session Resume & Live Reload Integrity
1. **No history wipe on reload or resume**:
   - `buildAgentRunnerWithLock` must never call `rolloverCtrl.Start` or `state.BeginGeneration(genID, 0, "")` against an existing live `State` that already has messages/generations.
   - `WithExistingSession` must restore the latest generation from `database.GenerationsForSession(sessionID)` (reconstructing `StartMsgID` from the generation's message boundary and restoring its `SeedDigest`), never restarting at `seq=0` with `StartMsgID = lastMsg`.
   - `reloadAgentRuntime` must preserve the live generation and transfer/reconfigure `Rollover` cleanly (closing any unused rebuilt controller on error rollback).
2. **Thread-safe live reload (`Runner.CopyFrom`)**:
   - Reloadable fields on `Runner` (`Provider`, `Registry`, `Policy`, `Authorizer`, `RouteResolver`, `HookRunner`, `ExecutionControl`, `MetricsObserver`, `Pricing`, `ForceClass`, `Rollover`, `VisionOverrides`, `SaveVisionOverrides`, `ProviderConfigHash`, `ImageSource`, `SuppressParseRepairFeedback`, `TemperatureOverride`, `ThinkingOverride`, etc.) must be synchronized via a dedicated lock or immutable turn-start snapshot so an active `RunTask` and its parallel tool goroutines never race with `reloadAgentRuntime`.
3. **Accurate rollover archival & turn counting**:
   - `Rollover.Cursor` resets to `0` whenever `RunTaskWithImages` starts a new turn wire or `rolloverAndContinue`/`summarizeAndContinue` rebuilds the wire (archiving only newly appended turn messages, never silently skipping messages below a stale high-water mark).
   - `rollover.Controller.Archive` no longer increments `turnsInGen` by `len(msgs)`; `RunTask` calls `Controller.EndTurn()` once per completed user turn before `maybeRollover`.
4. **Monotonic session message IDs & shutdown order**:
   - `State.appendMessageStepped` keeps in-memory `ID` strictly monotonic above `s.nextMsgID` / existing `s.msgByID` keys so a failed SQLite insert followed by a successful one can never collide IDs or create a self-loop `parentOf[id] = id`.
   - `Runtime.newSessionLocked` closes `oldWatchMgr` **before** shutting down `oldCommandService.manager`, matching the documented `Quiesce` invariant, and cancels timeout contexts immediately after each call rather than deferring inside `if` blocks.

### Domain B2 — Security, Sandbox, File Safety, MCP & Snapshots
1. **Correct per-resource `ulimit` clamping (`internal/sandbox/restricted_unix.go`)**:
   - `clampUlimit` queries the matching `RLIMIT_*` resource (`RLIMIT_CPU`, `RLIMIT_FSIZE`, `RLIMIT_NPROC`, `RLIMIT_AS`) per limit with platform guards instead of clamping memory (KiB) and file size (512B blocks) against `RLIMIT_NOFILE`.
2. **Permission rule symmetry & approval scoping (`internal/permissions/`)**:
   - `permissionMatches` matches rule permissions `"shell.run"`, `"test.run"`, and `"shell.*"` against normalized tool permission `"shell"` (so `deny` and `allow` rules written for `shell.run`/`test.run` are enforced).
   - `PatternForApproval` scopes `"file.write"` to `<dir>/**` (matching `"file.edit"`), never `"*"`.
   - `matchGlob` does not fall back to `strings.HasPrefix` across `/` for single `*` patterns.
3. **MCP stdio process lifecycle & deadlock freedom (`internal/tools/mcp/client.go`)**:
   - `Client.Start` reaps `c.cmd.Wait()` via a dedicated waiter goroutine and closes `stdin`/`stdout` on startup error paths.
   - `Client.write` never holds `c.mu` across a blocking `stdin` write, ensuring `Close()` can always close pipes and kill/reap the child without deadlocking.
   - `Client.readLoop` removes `res.ID` from `c.pending` under `c.mu` before sending and sends non-blockingly (`select { case ch <- res: default: }`) so duplicate IDs never wedge `readLoop`.
4. **Container & process-tree cleanup (`internal/sandbox/`, `internal/tools/native/`)**:
   - `Container.Run` uses `--cidfile` (or unique `--name`) + `--init`, force-removes the container (`<runtime> rm -f <cid>`) on context cancel/timeout, and uses `--mount type=bind,src=...,dst=...` (safe for paths containing `:`).
   - `runCmd` (`native/runner.go`) and `executeCommand` (`sandbox/execute.go`) set `cmd.WaitDelay` so grandchildren that escape the process group while inheriting stdout/stderr FDs cannot hang `cmd.Wait()` indefinitely.
5. **File write/patch integrity & atomic snapshot restore (`internal/tools/native/file.go`, `atomic_write.go`, `internal/snapshot/service.go`)**:
   - `fileWriteTool` merges into existing `ws.Backup()` rather than overwriting with a 1-element slice.
   - `applyFilePatches` always finalizes committed evidence and finishes `t.lspSync.BeginEdit` even when a later file in a multi-file patch fails, and records newly created files for rollback.
   - `file.write` writes exact content without rewriting LF to CRLF; `applyFilePatches` normalizes only replaced hunks when the original hunk itself used CRLF.
   - `writeFileAtomic` verifies resolved target containment within allowed workspace root(s) after symlink resolution; `checkFileRead` detects mtime drift with `!Equal` rather than `After`.
   - `restoreSnapshotToWorkTree` validates all tree entries/modes/symlinks/blobs up front before modifying any file and captures a safety snapshot (or rolls back cleanly) on mid-restore failure.

### Domain B3 — Agent Loop, Cancellation & Recovery Robustness
1. **Bounded loops on remote routes (`maxTools == 0`)**:
   - `executeNativeQuestionAsk` charges `r.noteInvalidArgs()` and records in `r.tracker` when rejecting `question.ask` in `Auto` mode or non-general roles.
   - Envelope mode moves `budget.tools++` and `consecutiveParseFailures = 0` after action validation (or reclassifies rejected `ActionAskUser` / `ActionQuestionAsk` / `default:` / `allReadOnly` branches as overhead).
2. **Clean Esc (`context.Canceled`) abort mid-batch**:
   - `executeNativeToolCalls` and `executeActions` settle remaining unlaunched slots via `unlaunchedCallResult` without executing handlers when `ctx.Err() != nil && !steeringStopped(ctx, ctx.Err())`.
   - `RunTaskWithImages` checks `ctx.Err()` immediately after appending tool results and returns `r.failTurn(task, err)`.
3. **Consistent error, finalize, vision, ceiling, and tool-ID handling**:
   - `rolloverAndContinue` receives and forwards `turnProvider`, `turnModel`, and `effectiveRF`.
   - All `r.finalize` failure sites (`consecutiveEmpty`, `consecutiveParseFailures`, budget exhausted, `maybeFinalizeOnStall`) invoke `r.failTurn(task, ferr)` on non-`ErrSendNow` errors.
   - `finalize` substitutes `emptyModelResponsePlaceholder` for empty assistant text before retry.
   - `chatWithRetryNoNativeTools` treats `errRequestCeiling` as non-retryable and does not latch `toolChoiceNoneOff`.
   - Mid-turn vision rejection sets `r.turnRequestOptions.visionOff = true` and surfaces non-vision `retryErr`.
   - Native tool calls with empty `ToolCall.ID` receive a unique synthetic ID before appending `RoleAssistant` so tool results always emit `RoleTool`.
   - `requestSubagentConsent` wraps `session.CheckSteering(ctx)` / `ctx.Err()` on cancel; edited-shell approval re-evaluates when `Auto` toggles on mid-wait.
   - `turnProvider == nil` guarded before `Capabilities`/`Name`; `visionRefusal` checked before persisting the refused user+image message; `waitForConnectivity` checks remaining budget before `sleepCtx`; native `runTurnEnd` appends `RoleAssistant` text before hook continuation; `maybeFinalizeOnStall` wraps `requestAnswer` in `withToolOperationScope` and respects `ErrSendNow`; mid-turn `@file` steering stays out of `RenderStable` (`messages[1]`).

### Domain B4 — LLM Providers, Streaming & OAuth
1. **Anthropic extended thinking + tool-use replay**:
   - Capture `thinking` (text + `signature`) and `redacted_thinking` (`data`) blocks into opaque `schema.ReasoningItem`s in both streaming (`streamAnthropicChatEvents`) and non-streaming (`readAnthropicChatResponse`) paths, and replay them ahead of `text`/`tool_use` blocks in `toAnthropicMessages` when thinking is enabled.
2. **Zero goroutine/body leaks on cancelled first-event peek**:
   - `streamChatEvents` and `readChatResponse` in `openai_compatible.go` and `ollama_native.go` accept `ctx` and select all channel sends on `ctx.Done()`, closing `resp.Body` cleanly on cancel.
3. **Streaming tool-call assembly, line length, Responses API, Codex, and `<think>` parity**:
   - `streamChatEvents` allocates a fresh buffer slot when `toolBuffers[call.Index]` already holds a distinct non-empty `call.ID`.
   - `sse.go` and `ollama_native.go` use `bufio.Reader` (supporting lines > 1 MiB safely, up to a generous safety ceiling such as 32 MiB).
   - `openai_codex.go:isReasoningItemRejection` matches `"rs_"` at a token boundary instead of raw substring.
   - `openai_compatible_responses.go` sets `finishReason = "length"` on `response.incomplete` and `"tool_calls"` when `(finishReason == "" || finishReason == "stop") && len(toolCalls) > 0`.
   - Non-streaming `OpenAICompatible.readChatResponse` passes answer text through `inlineThinkParser`.
4. **OAuth refresh safety (`internal/oauth/oauth.go`)**:
   - `refreshLocked` preserves `next.TokenEndpoint = stored.TokenEndpoint` (falling back to `meta.TokenEndpoint`).
   - On `invalid_grant`, `refreshLocked` re-reads `e.loadLocked()` and deletes the stored entry only if its `RefreshToken` still equals the failed token (returning the freshly rotated token if another process already succeeded).

### Domain B5 — Subagents, Swarm, SDD Pipeline, Worktrees & Watches
1. **SDD pipeline accounting, guardrails & recovery**:
   - `Controller.Run` restores `c.Dispatch.OnTokens` via `defer` (preventing cumulative $(k+1)\times$ wrapping across human gates), restores `c.UsageTokens = last.TokensUsed` on checkpoint replay, falls back to `u.PromptTokens + u.CompletionTokens` in `Dispatcher.runExec`, and handles `report.NeedsHuman()` in `branchReview`.
   - `makePipelineRegistryFactory` strips `question.ask`, `mode.request`, `workspace.worktree`, `workspace.finish`, `tools.select`, and `shell.sudo`, preserves `ca.ToolDenylist` and `!route.Vision` denylist, and syncs `runner.Policy`.
   - `Dispatcher.runExec` cleans up `FinishSubagent` in a `defer`, and `ControllerAdapter.Run` recovers panics and always calls `FinishSDDRun`.
2. **Subagent lease & lifecycle safety (`internal/agent/subagent.go`)**:
   - Release `childUse` **before** `state.ExitSubagentWork` and `state.FinishSubagent` so `agent.await` → `agent.integrate`/`agent.discard` never races with `ErrTargetBusy`.
   - Finish/clear the subagent view on `acquireChildWorkspaceUse` error (or acquire lease before registering).
3. **Swarm & worktree hardening**:
   - Add `defer recover()` and `UpdateSwarmTokens`/`UpdateSwarmRoleTokens` to Swarm parallel scout goroutines; return immediately on `ctx.Err()` from tester failure; enforce `MaxTotalTokens` before `RoleReviewer`; align `testerPrompt` and `parseTestFailures`.
   - Canonicalize paths in `worktree.EnsureWorktree`; reset index/squash state when `CommitIndex` fails in `worktree.FinishBranch`.
4. **Watch & indexer watcher reliability**:
   - `runJobWatch` subscribes via `SubscribeJobs` *before* calling `checkJobTerminal`, and calls `autoStop` directly on missing `JobLookup`.
   - `sampleFile` resolves relative paths against `s.deps.DirFn()`.
   - `index.Watcher.Run` always waits on `w.wg.Wait()` via `defer` before returning.

### Domain B6 — TUI Core, Modals & Panels Hardening
*(Assumes Direct Models M4 lands first, so `presetflow/` and `agents.Panel` `ActivePreset`/`AgentProfiles` paths are intentionally omitted.)*
1. **No slice/nil panics in panels or prompt surfaces**:
   - `sessionsheet.(*Panel).viewRulesDetail` clamps `shown` to `len(lines)-p.rulesOffset` (and handles `len(lines) == 0`), fixing the P0 slice out-of-bounds panic when allow rules fit the viewport.
   - `newQuestionModel` / `buildForm` guards `len(q.Questions) == 0` so an empty `QuestionRequest` never panics inside `huh.Form.Init()`.
2. **Modal & dock lifecycle integrity**:
   - `acceptEnd` resets `m.endStage` on RPC error so the active-work warning modal never deadlocks on `endStopping`.
   - `beginEnd` suspends/clears `m.steeringComposer` before mounting `activeworkpanel` (restoring it on `declineEnd`) and `routeWithSuspendedSurface` only runs when `m.dock.Panel() == m.steeringComposer`.
   - `connect.Panel` and `mcpauth.Panel` implement `dock.CloseAware`, cancelling in-flight OAuth logins on Esc/close; `PrepareProviderLogin` runs off the `Update` goroutine; `mcpauth.AuthDoneMsg` carries panel identity; `skills.Panel` only pops its own install frame on `installResultMsg`.
3. **Config save & panel correctness**:
   - `settings.BrowserPanel` preserves `b.baseline` on save error, updates only the saved key on `GlobalTarget` saves without clearing pending project diffs, and calls `RenameModels` before mutating state; all `SaveUserConfig*` writers in `internal/app/config/` share one mutex.
   - `agents.Panel` creates custom agents via `settings.SetStateCustomAgent` on the heap-owned state, enforces `settingsBlockReason()` via `SetSaveBlocked` without double-saving, and drops empty filtered section headers; `listpanel.FieldList` keeps `g` in bounds on header-only lists and sets `fl.committed = true` on `shift+up`/`shift+down`.
4. **Async correlation & input/clipboard hygiene**:
   - `queueBrowse` bumps `m.browseSeq` and clears `m.browsePending` on cached hits; `verifyProposeMsg` carries a `verifyGen` token; `connect.Model.refreshCmd` includes failed providers.
   - `cursorAtEndOfInput` handles CJK/emoji and soft-wrap accurately; `sudoAuthModel.input` is `Reset()` and cleared when pending sudo ends; `dedentPieces` never slices mid-rune on Unicode whitespace; SDD plan picker passes paths directly without `shlex.Split`; `attachImage` checks `CharLimit` after prepending `" "`.

### Domain B7 — Daemon Launch, Reconnect, RPC Sheet & `/fleet` Hardening
1. **Daemon session lifecycle & reconnect reliability (`internal/launch/`, `internal/app/tui/pump.go`)**:
   - `tui.Model.SessionID()` propagates into `launch.ProgramResult.SessionID` so `daemonLoop.sessionStep` uses the active post-`/new` session ID for drafts, reconnects, and `/fleet` selection.
   - `daemonLoop.reconnect` calls `stopDials()` unconditionally when `programRunner` exits, and `Attach`/`AttachAgent` install `SIGTERM` `signal.NotifyContext`.
   - `daemonLoop.sessionStep` passes `progCtx` to `daemonTUIOptions`, `pumpFleetChanged` exits on context cancellation / program exit, and `daemonLoop.run` checks `ctx.Err()` before starting another step.
2. **Race-free RPC sheet mirroring (`internal/acpclient/rpc/transcript.go`)**:
   - `sheetEntry` coordinates concurrent `Sheet` and `RefreshSheet` calls via a `ready` channel and monotonic `gen` counter so concurrent callers never read an empty placeholder, `Sheet` signals on initial load, and older responses never overwrite or delete fresher refreshes.
3. **`/fleet` screen reliability (`internal/app/tui/fleet/`)**:
   - `questionModal.pick` avoids mutating `q.answers` in place on final-question submission so retries never duplicate the final answer.
   - `finishDoneMsg` matches the modal instance ID (not only `agentID`); inline approval binds to `Pending.ID` and clears on `reconcile`; `?` help overlay intercepts keys; Diff tab allows retry after transient RPC errors; `waitForChange` guards `m.fleet == nil`.
