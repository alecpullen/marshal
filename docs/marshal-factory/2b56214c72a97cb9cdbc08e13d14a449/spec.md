# Marshal Beta Hardening — Design Specification

**Status** — Approved audit scope, 10–11 December 2026. Authored against `6f933be06`.

## 1. Goal & Scope

Resolve all verified P0, P1, and P2 stability, security, data-integrity, concurrency, resource-leak, and state-machine bugs discovered across the full-repository alpha-to-beta audits and 255 collected production postmortems: core agent (`B1`–`B5`), TUI & client seam (`B6`–`B7`), daemon service (`B8`–`B11`), ACP/external agents (`B12`), trust/plugins/hooks/redaction/DB/CLI (`B13`), repo/LSP/diagnostics/retrieval/SDD plans (`B14`), Flutter Studio & Tray app (`B15`), and postmortem snapshot reclamation & tool ergonomics (`B16`).

### Non-goals
- Do **not** change user-facing configuration schemas or remove model presets/profiles (handled separately by `docs/direct-models/`, which lands ahead of B6 — so B6 intentionally excludes `presetflow/` and `ActivePreset`/`AgentProfiles` panel paths).
- Do **not** alter `web/bridge/contract/` wire schemas or `app/lib/src/client/contract.g.dart`.
- Do **not** import anything outside the Go standard library under `web/` (`TestWebIsStdlibOnly` must stay green), and keep Flutter Studio design-system & boundary tests green (`app/test/boundary_test.dart`, `design_rules_test.dart`).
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

### Domain B8 — Daemon Security: Preview Relay, Egress SSRF/Injection, Git/Template Validation & Store Locks
1. **Preview relay authentication & proxy transport (`web/bridge/previewrelay.go`, `preview.go`, `egress_preview.go`)**:
   - `previewRelayFor` never relays a host-token preview without a verified credential, and `relayPreview` never synthesizes `out.Host = "p" + rel.Token + ".localhost"` for unauthenticated callers.
   - Preview reverse proxies use a dedicated `*http.Transport` with `Proxy: nil` and bounded `ResponseHeaderTimeout`; preview cookies honor `X-Forwarded-Proto: https`.
2. **Egress proxy SSRF, credential injection & fail-closed policy (`egress_proxy.go`, `egress_inject.go`, `egress_fleet.go`, `fleet.go`)**:
   - `EgressProxy` attaches a `net.Dialer.Control` filter blocking loopback, link-local (`169.254.169.254`, `fe80::/10`), unspecified, multicast, and private/RFC1918/ULA IPs in production.
   - Credential injection is refused over plain `http://` (`forward`) and restricted to port `443` in `connectInjected` by default, with an explicit per-host opt-in escape hatch `allow_http = true` on `[secrets.inject.<host>]` (`workspacecfg.Inject` → `WSInject` → `EgressInjectSpec` → `EgressInjection`) for self-hosted HTTP / non-443 hosts (and test-only overrides for loopback `httptest` rigs).
   - `[setup].run` containers receive `egressPrepare` wiring; workspaces declaring `[network] mode = "off" | "allowlist"` or `[inject]` fail closed whenever `f.egress == nil` regardless of `--egress=off`; `egressWire` checks `, ok` under `h.mu` before reading `policy.Inject`.
3. **Git flag injection, template symlinks & reserved CA secrets (`repos_http.go`, `mirror.go`, `worktree.go`, `patch.go`, `intake.go`, `wsresolve.go`, `profile.go`, `notify.go`)**:
   - `Repo.URL` allows remote git URLs and local bare-repo filesystem paths while rejecting leading `-`, whitespace/control chars, and `ext::`, and is passed after `"--"` in `EnsureMirror` / `EnsureMirrorCapped`; `SpawnRequest.Ref` and `FormatPatch` `base` are validated against leading `-`, whitespace/control chars, and range syntax.
   - `ResolveWorkspaceIn` uses symlink-safe bounded `readRepoTemplate` instead of raw `os.ReadFile`; `devcontainerImage` bounds and symlink-checks reads.
   - Webhook `NotifyConfig.Validate` and `notifier.sign` reject reserved `vault:ca/...` secret paths.
4. **Atomic store locks & HTTP/Forge hardening (`working_draft_lock_*.go`, `http.go`, `pulls_http.go`, `terminal.go`, `operator_state_http.go`, `webguard.go`, `forge_github.go`)**:
   - `WorkingDraftStore` and `BacklogStore` use `syscall.Flock` (`LOCK_EX|LOCK_NB`) on Unix without unlinking a live lock file.
   - `ValidateProjectRoot` ignores filesystem root `/` cwd; `fixPull`, `terminalInputFor`, and `operatorDecode` enforce body limits, `r.Body.Close()`, and trailing-JSON rejection; `webGuard.requestHasBody` covers HTTP/2 streamed bodies; Forge `doJSON` bounds `io.ReadAll`.

### Domain B9 — Daemon Lifecycle, Recovery, Project Child, Terminal, Scheduler & Tunnels
1. **Runtime races & recovery wakeups (`fleet.go`, `sessions.go`, `recovery.go`)**:
   - `runtimeForAgent`, `attachTargetFor`, `runtimeForRoot`, and `liveRuntimeForSession` read `rt.spawnErr` inside `f.mu.Lock()`.
   - `RuntimeForSession` refuses `DesiredPaused` / recovering agents and guards lazy starts with `beginLifecycle` + bounded timeout context.
   - `drainRecovery` re-signals `wakeRecovery()` if `f.slots.available() > 0` after `requeueRecovery(id)`.
2. **Project child, self-restart & child JSON-RPC lifecycle (`projectchild.go`, `restart.go`, `selfrestart.go`, `child.go`)**:
   - Failed `projectChild` cleanup is serialized before concurrent attaches retry; `projectLinger` does not reap during handshake; `recycleProjectChild` unblocks on `<-f.done` and drops unready children on failed reinit; cancelled `requestRestart` clears `ownRestartState`; `Child.answerRequest` cancels its context via `defer cancel()`; `stopConfirmed` waits on `<-c.done` when `Signal` returns `os.ErrProcessDone`.
3. **Terminal, scheduler, operator store & routes (`terminal.go`, `schedules.go`, `operator_state.go`, `http.go`, `recipes_http.go`, `runs.go`, `review.go`, `events.go`)**:
   - `finishTerminal` clears `t.log` and prevents late `pumpTerminal` writes/orphaned `TerminalLog` keys; `TerminalInput` nil-checks `Stdin()`; `schedulerTick` launches due `runSchedule` calls asynchronously; `operatorStateStore.persist` uses `os.CreateTemp`; `SocketHandler` routes `trustOwnerPath`; fleet routes guard `s.fleet == nil`; `EventLog.unsub` invokes `OnUnsubscribe` outside `l.mu`.
4. **Tunnels & daemon CLI (`internal/tunnels/tunnels.go`, `internal/daemon/{units,conflicts}.go`, `internal/fleetprofile/profile.go`, `cmd/webbridge/main.go`)**:
   - `tunnels.runner.reconcile` checks `h.Instance == t.host.Instance`; systemd units reject newline control chars; `loopbackPort` ignores ephemeral port `"0"`; `fleetprofile.Load` uses `os.Open` + `f.Stat()`; `cmd/webbridge` closes `previewSrv` on `serveErr`.

### Domain B10 — Container Transport, Workspace Builds, Warm Pool, Mounts & Egress Sidecar
1. **Container stop ordering & wait subprocess cleanup (`container.go`, `terminal.go`)**:
   - `containerTransport.Signal` marks `stopping` and runs `stop` before closing `c.conn` so `Wait()` waits for container termination before `RemoveTree` runs; `Wait()` cancels `docker wait` via `CommandContext` on `<-lost`; `listAgentContainers` handles exited containers; `OpenWorkspaceShell` pins egress IP.
2. **Build pipe deadlock, cancellation & mount validation (`wsbuild.go`, `derive.go`, `wsspawn.go`)**:
   - `buildDerivedStream` closes `pr` via `defer` so >1 MiB lines never wedge `pw`/`buildLimiter`; build and `[setup].run` commands accept `ctx` and clean up `marshal-setup-<id>` on cancel; `doc.Files` rejects `"."`; `validateMountTarget` blocks ancestor directories of reserved paths and `/usr/local/bin/marshal`.
3. **Warm pool & egress sidecar / `NetLog` (`wspool.go`, `egress_control.go`, `egress_fleet.go`, `netlog.go`)**:
   - `poolManager.fill` checks a per-template generation counter so concurrent `drop`/`deleteWorkspace` discards superseded containers; `adopt()` cleans up `marshal-pool-*` containers even when scaled to `0`; `discard()` uses `rm -f`; `ensureSidecar` removes `marshal-egress` on `network connect` failure; `EgressSidecar` rate-limits `reportBlocked` and drains `ServeEgress` cleanly; `NetLog` synchronizes `.jsonl` appends and prunes old day aggregates.

### Domain B11 — Factory & Coordinator State-Machine Hardening
1. **Factory tick liveness & delegated stop settlement (`factory_controller.go`, `factory_recovery.go`)**:
   - Continued delivery merges no longer append no-op `external_closure` journal entries or return early to starve other factory items; `advanceDelegated` logs per-item cancellation errors without aborting `tick()` and settles `stopping` delegated effects once children exit.
2. **Error retry, attestation, recovery & dependency correctness (`factory_controller.go`, `factory_recovery.go`)**:
   - `AdvanceFactory` checks `last.Outcome.Error != ""` in `case "implement"` and `case "review"` instead of jumping to `publish`/parking; in-flight worker attestation parks the worker and records a `"park"` effect with `ResumeTo`; `seed_not_run` guards with `!c.executing(e.ID)`; stacked `create_pr` recovery compares against `factoryPRBase(item)`; started dependent items raise `need_failed` when a need stops/closes without merging.
3. **Worker slot cleanup & Coordinator stopping/delivery (`factory_ownership.go`, `fleet.go`, `coordinator_supervise.go`, `coordinator_assignments.go`)**:
   - `ResumeFactoryWorkerFresh` and `Fleet.spawn` release slots/runtimes on every post-`startRuntime` error; `coordinatorSuperviseStoppingTask` resumes unsettled local and remote assignments; `coordinatorRetryAssignment` holds `lockAssignment`; `deliverInstruction` only marks `Prompted = true` once prompt delivery succeeds.

### Domain B12 — ACP Server & External Agents Hardening
1. **External agent workspace containment & lifecycle (`internal/extagent/`)**:
   - `locationTarget` resolves relative paths against `root` with symlink-aware containment (preventing `../../...` from bypassing the outside-workspace `System` gate); `process.Close()` closes `stderrR` on grace timeout; `Engine.ensure` passes `e.closedCtx` to `Dial`.
2. **ACP `State.Config` race safety & path resolution (`internal/acp/`, `internal/acp/service/`)**:
   - All unlocked `State.Config` reads use `ConfigSnapshot()`; `answers.go` clones `Permissions.Rules` before appending and resolves `alwaysRule` via `userConfigPath` / `MARSHAL_CONFIG_DIR`; `sharedSkillsDir()` uses `s.pluginHome()`.
3. **ACP managers, `agentregistry` & `viewmodel`**:
   - `SkillsManager` checks `rt.Trusted` for `project` scope and honors `MARSHAL_CONFIG_DIR`; staging tokens use random/non-colliding IDs with `ValidName` checks; `FilesManager.resolve` checks `.git` post-`SafeResolve`; `perCwdLister` refcounts cached DB handles across TTL expiry; `agentregistry` rejects `"."` commands and closes idle per-call transports; `viewmodel.StepDiffs` guards nil nodes.

### Domain B13 — Trust, Plugins, Hooks, Redaction, SQLite DB & CLI Hardening
1. **Trust & plugin integrity (`internal/trust/`, `internal/plugins/`, `internal/app/`, `internal/hooks/`, `cmd/marshal/plugin.go`)**:
   - `trust.ConfigHashFor` covers `.marshal/plugins-lock.json` and `.marshal/plugins/` (keeping backward-compatible single-file hashing when no workspace/plugin files exist); `trust.Store.Save` and `Lockfile.Write` write atomically; `SetTrust` refuses to wipe corrupted `trust.json`.
   - `plugins.HashDir` rejects symlinks; `ScanPlugin` checks non-symlink regular files; `LoadStore`/`runPluginRemove`/`updateOne` enforce `plugins.ValidName`; `ValidateCloneSource` rejects plain local paths; `runPluginUpdate` iterates a cloned slice.
   - `reloadAgentRuntime` preserves `HookRunner` before `CopyFrom`, `enterTrustedConfig` loads project plugins, and `pre_tool_use` `rewrite` hooks still run subsequent blocking hooks.
2. **Redaction, export & skills (`internal/redact/`, `internal/export/`, `internal/skills/`)**:
   - `redact.Secrets` scans assignments iteratively in $O(N)$ without discarding trailing secrets after non-secret keys, handles JSON-quoted keys and opaque Bearer tokens; `export` redacts `Title`, uses `0600` for unredacted output, and adds a non-script CSP; `installBundleDir` validates `ValidName`; `skills/fetch` matches `http`/`https` case-insensitively.
3. **SQLite concurrency & CLI fixes (`internal/db/`, `cmd/marshal/`)**:
   - `db.Migrate`/`runMigrations` and `SaveMemoryWith` use `BEGIN IMMEDIATE` transactions; `PruneSnapshotsOlderThan` batches deletes; `DeleteSession` clears `scratchpad_entries`; `marshal studio` passes exact instance socket to `studioListenerWarning`; `marshal daemon --instance spawn` forwards `inst`; `daemon install` checks collisions before writing `config.toml`; read-only `history`/`calibrate-tokens` stat DB before opening and anchor at `repo.Root`.

### Domain B14 — Repo Intelligence, LSP, Diagnostics, Retrieval & SDD Plans
1. **LSP framing, containment & protocol safety (`internal/lsp/`)**:
   - `readMessage` rejects negative/oversized `Content-Length` with case-insensitive header parsing; `SymbolQuery.resolve` enforces symlink-aware workspace containment; `readLoop` propagates JSON-RPC `"error"` responses and dispatches server requests asynchronously; `Client.Request` cleans `pending` on error; `Workspace.DidWrite` & `DocumentSymbols` serialize/coordinate per-URI notifications; `WaitReady`/`settle` honor `ctx.Done()`.
2. **Diagnostics, SDD plans, retrieval & repo (`internal/diagnostics/`, `internal/sddplans/`, `internal/retrieval/`, `internal/repo/`)**:
   - `Checker.Check` treats empty commands as disabled and preserves spaces in `{package}`; `sddplans.DraftPath` caps slug length, returns non-`ENOENT` stat errors, and bounds retries; `Scaffold` calls `assertPlansInsideRepo`; `Discover` skips symlinked `.md`; `completedCount` surfaces errors; `SemanticSource.vectors` queries `ChunkGeneration` inside `s.mu.Lock()`; `cosine` returns `0` on `NaN`/`Inf`; `Scanner.walk` handles symlinked roots and resets `s.skipped`; `headerSignature` checks bounds; `gitinfo` resolves relative `gitdir:` against `filepath.Dir(gitPath)`.
3. **Commands, contextpack, capture & history (`internal/commands/`, `internal/contextpack/`, `internal/capture/`, `internal/history/`)**:
   - `/rename` truncates on rune boundaries; `/export` handles `/` and missing nested dirs cleanly; `contextpack` structurally sorts `!IsVolatile` ahead of `IsVolatile` and preserves `SessionSummaries` order in `MergeMemories`; `capture/darwin.go` uses a `0700` `MkdirTemp`; `history.ListGenerations` handles turn-count errors.

### Domain B15 — Flutter Studio & Tray App Hardening
1. **Transport, SSE & Tray process safety (`app/lib/src/client/`, `app/lib/src/daemon/`, `app/lib/src/menu/`)**:
   - `EventStream` cancels underlying web/IO line streams on `stop()`, checks `_runGeneration` across all `_run` branches, and clears `_data`/`_eventId` on reconnect; `BridgeClient.recordsSends()` clears transient failures and wraps `FormatException`; host discovery catches `TypeError`; `DaemonCli._spawn` enforces a subprocess timeout killing stalled children, `logPath` checks `isNotEmpty`, and `TrayApp._refresh()` guards against overlapping polls while catching `open()` errors.
2. **Model lifecycle & async race safety (`app/lib/src/model/`)**:
   - `NewProjectModel` supports empty `clients` (`String? _host`); `StackStore.reopen()` restarts stopped streams; `ChangeNotifier` models (`TerminalSession`, `AgentRegistryModel`, `FilesModel`, `PreviewModel`, `ComposerModel`, `SectionModel` + subclasses, `ProjectModel`, `EnvironmentModel`, `RunModel`, `HandoffModel`, `ConnectRepoModel`, `FactorySettingsModel`, `SignalsStore`) guard `_disposed` and clean up timers/PTYs; `MarshalModel`, `InspectModel`, and `ChangesModel` add async epoch guards.
3. **UI & composition root stability (`app/lib/main.dart`, `app/lib/src/ui/`)**:
   - `main.dart` replaces all 15 unguarded `firstWhere` host lookups with a safe helper and manages `EnvironmentModel` disposal cleanly; `_ThreadPlaceState._sendBack` re-checks `mounted` and `_pull != null` and catches errors; `_MarshalDraftComposerState` updates listeners in `didUpdateWidget`; `_MarshalRegionState` stops calling `store.start()` inside `build()`; `_StudioState` guards host-scope report epochs and prunes forgotten hosts; UI actions catch async failures; `SelectionLayer` wires `onPointerCancel`.

### Domain B16 — Snapshot Dead-Workspace Reclamation & Postmortem Tool Ergonomics
1. **Reclaimable ephemeral/dead worktree snapshot stores (`internal/snapshot/`, `internal/subagentwork/`, `internal/app/subagent_idle.go`)**:
   - Under global budget pressure (`ReclaimForAdmission` Phase B) and global expiry (`ReclaimExpired`), seal and reclaim unprotected `GenerationActive` generations belonging to deleted checkouts (`!os.Exists(man.Root)`) first and remove their empty `v2/<hash>` directories so `UsageContext` stops walking hundreds of dead stores; fall back to sealing and reclaiming the oldest inactive non-current workspace's unprotected active generation if still over `GlobalMaxBytes`.
   - Expose `Manager.SealWorkspace` and invoke it via `MutationDeps.SealSnapshots` after `subagentwork` cleans up an integrated or discarded subagent worktree.
2. **Postmortem tool-ergonomics fixes (`internal/app/app.go`, `internal/tools/native/file.go`, `internal/agent/execute.go`)**:
   - Fall back to resolving built-in `routing.AgentRole` names when passed in `agent.run`'s `agent` parameter (with `role == ""`) instead of failing with `"custom agent not found"`.
   - Enrich `"was never read this session"` with an explicit `file.read` directive and inject a targeted read-first hint on repeated unread `file.edit` failures.
