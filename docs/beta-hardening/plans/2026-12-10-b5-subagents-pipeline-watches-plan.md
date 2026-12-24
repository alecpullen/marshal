# B5 — Subagents, Swarm, SDD pipeline, worktrees & watches

- **Goal:** Fix SDD pipeline token double-counting, checkpoint replay accounting, child registry guardrail wipes, and `branchReview` `NeedsHuman()` handling; fix `agent.run` lease-release race and zombie subagent view leak; add panic recovery and token/cancellation/schema fixes to Swarm; fix worktree symlink canonicalization and squash-commit failure cleanup; and fix `watch` and `index.Watcher` shutdown/race bugs.
- **Non-goals:**
  - Do **not** alter SDD plan syntax or Swarm prompt architecture beyond fixing the `testerPrompt` / `parseTestFailures` schema mismatch.
  - Do **not** touch `internal/sandbox/`, `internal/permissions/`, or `internal/llm/provider/` (owned by B2 and B4).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Sequence after B1 (both edit `internal/app/app.go`); parallel-safe with B2 and B4.
- **Base commit:** `6f933be06` (sequence after B1)
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B5

## Contracts

No new cross-package public interfaces; existing package boundaries preserved (`TestWebIsStdlibOnly`, `TestTUIStaysOnTheClientSeam`).

---

## Task 1: Fix SDD pipeline token accounting, child registry guardrails, panic recovery, and `branchReview` `NeedsHuman()`

- **Goal:** Stop SDD runs from multiplying token usage on every gate resume, restore `UsageTokens` on checkpoint replay, preserve `ToolDenylist`/`!Vision` and strip interactive/workspace-escaping tools from unattended children, guarantee `FinishSubagent`/`FinishSDDRun` cleanup on panic, and honor `NeedsHuman()` in `branchReview`.
- **Files:**
  - `internal/pipeline/controller.go`
  - `internal/pipeline/dispatch.go`
  - `internal/pipeline/adapter.go`
  - `internal/pipeline/controller_test.go`
  - `internal/pipeline/dispatch_test.go`
  - `internal/app/app.go`
  - `internal/app/app_test.go`
- **Steps:**
  1. In `internal/pipeline/controller.go`:
     - At `L1109-1118`: restore `defer func() { c.Dispatch.OnTokens = prevOnTokens }()` immediately after wrapping `c.Dispatch.OnTokens` so resuming `Controller.Run` after human gates never chains multiple wrappers.
     - In checkpoint replay (`L1239-1280`): restore `c.UsageTokens = last.TokensUsed` when `last.TokensUsed > c.UsageTokens`.
     - In `branchReview` (`L1424-1439`): check `if report.NeedsHuman()` immediately after `c.implementWithRetry(..., "branch review fix", fixPrompt)` and enter `PhaseBlocked` / return human gate (matching `runTaskAgent` / `reviewTask`).
  2. In `internal/pipeline/dispatch.go`:
     - At `L88-90`: compute token delta as `n := u.TotalTokens; if n == 0 { n = u.PromptTokens + u.CompletionTokens }`.
     - At `L111-122`: wrap `d.State.FinishSubagent(view.ID, ...)` in a `defer` (handling panics cleanly before re-panicking or returning an error) so a panicking child runner never leaves a stuck `SubagentRunning` entry.
     - At `L80-87`: after building `reg` from `makePipelineRegistryFactory`, also sync `runner.Policy` to `reg` (if `runner.Policy != nil`) so policy and registry never diverge.
  3. In `internal/pipeline/adapter.go` (`L63-98`): add `defer` panic recovery / guaranteed `FinishSDDRun` cleanup in `ControllerAdapter.Run`.
  4. In `internal/app/app.go` (`makePipelineRegistryFactory`, `L2326-2374`, and `roleRunnerSpec.newRunner`, `L2039-2058`):
     - Strip `question.ask`, `mode.request`, `workspace.worktree`, `workspace.finish`, `tools.select`, and `shell.sudo` from every SDD pipeline child registry view.
     - Re-apply `ca.ToolDenylist` and `!route.Vision` (`image.view` deny) onto the registry returned by `makePipelineRegistryFactory` (rather than having `Dispatcher.runExec` overwrite them).
  5. Add tests:
     - `TestControllerRunDoesNotDoubleCountTokensAcrossGateResumes` and `TestControllerReplayRestoresUsageTokens` (`controller_test.go`).
     - `TestBranchReviewFixerNeedsHumanPausesAtGate` (`controller_test.go`).
     - `TestDispatcherTokenFallbackSumsPromptAndCompletion` and `TestDispatcherFinishSubagentOnPanic` (`dispatch_test.go`).
     - `TestPipelineRegistryFactoryStripsInteractiveToolsAndPreservesDenylist` (`app_test.go`).
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/pipeline/... ./internal/app -run 'TestPipeline|TestController|TestDispatcher|TestBranchReview'` — all pass.
- **Commit:** `bh-5: task 1 — fix SDD token accounting, child tool guardrails, panic cleanup, and branchReview gate`

---

## Task 2: Fix `agent.run` lease-release race, zombie subagent view leak, and worktree canonicalization / squash cleanup

- **Goal:** Ensure `agent.await` → `agent.integrate`/`agent.discard` never fails with `ErrTargetBusy`, eliminate zombie `SubagentRunning` entries on lease acquisition errors, fix `EnsureWorktree` on symlinked paths, and clean up failed squash commits in `FinishBranch`.
- **Files:**
  - `internal/agent/subagent.go`
  - `internal/agent/subagent_test.go`
  - `internal/worktree/worktree.go`
  - `internal/worktree/worktree_test.go`
  - `internal/worktree/finish.go`
  - `internal/worktree/finish_test.go`
- **Steps:**
  1. In `internal/agent/subagent.go`:
     - At `L593-607, 646-650, 755-765`: extract an idempotent `releaseUse := sync.OnceFunc(func() { _ = childUse.Release(true) })` and call `releaseUse()` **before** `state.ExitSubagentWork(workID)` and `state.FinishSubagent(view.ID, ...)` on both normal/salvage and panic exit paths (keeping `defer releaseUse()` only as fallback).
     - At `L594-599`: on `useErr != nil`, call `state.FinishSubagent(view.ID, "", useErr)` and `state.ClearSubagentStopGroup(view.ID)` (or move `acquireChildWorkspaceUse` before `RegisterSubagentWithMetaAndWork`) so no zombie `SubagentRunning` view or unclosed `subagentDone` channel leaks.
  2. In `internal/worktree/worktree.go` (`EnsureWorktree`, `L61-76`):
     - Compare `CanonicalPath(p) == CanonicalPath(path)` (falling back to `filepath.Clean`) at `L67` so symlinked roots (e.g. macOS `/var` vs `/private/var`) re-attach cleanly.
  3. In `internal/worktree/finish.go` (`FinishBranch`, `L146-166`):
     - If `git.CommitIndex(repoRoot, msg)` fails after `git.SquashMerge(repoRoot, wt.Branch)` succeeded, run `git.ResetMerge(repoRoot)` (or reset index/worktree cleanly and remove `.git/SQUASH_MSG`) before returning the error so the target repository is not left dirty with staged squash changes.
  4. Add regression tests:
     - `TestSubagentAwaitThenImmediateIntegrateDoesNotHitTargetBusy` and `TestSubagentLeaseFailureDoesNotLeakRunningView` (`subagent_test.go`).
     - `TestEnsureWorktreeReattachesThroughSymlinkedRoot` (`worktree_test.go`).
     - `TestFinishBranchSquashCommitFailureCleansIndexAndSquashMsg` (`finish_test.go`).
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/agent -run 'TestSubagent'` and `CGO_ENABLED=1 go test -race -count=1 ./internal/worktree/...` — all pass.
- **Commit:** `bh-5: task 2 — fix subagent lease ordering/leak and worktree canonicalization and squash cleanup`

---

## Task 3: Harden Swarm orchestrator, `internal/watch`, and `internal/index/watcher.go`

- **Goal:** Add panic recovery, token telemetry, `ctx.Err()` fast-abort, Reviewer budget enforcement, and `parseTestFailures` schema alignment to Swarm; fix `runJobWatch` race/slot leak, `sampleFile` relative-path resolution, and `index.Watcher.Run` waitgroup drain.
- **Files:**
  - `internal/agent/swarm/orchestrator.go`
  - `internal/agent/swarm/prompts.go`
  - `internal/agent/swarm/orchestrator_test.go`
  - `internal/watch/loop.go`
  - `internal/watch/source_job.go`
  - `internal/watch/source_file.go`
  - `internal/watch/watch_test.go`
  - `internal/index/watcher.go`
  - `internal/index/watcher_test.go`
- **Steps:**
  1. In `internal/agent/swarm/orchestrator.go` and `prompts.go`:
     - Inside the parallel scout goroutine (`L180-195`): add `defer recover()` converting any panic into a failed scout result error, and call `o.State.UpdateSwarmTokens(meter.Total(), o.MaxTotalTokens)` and `o.State.UpdateSwarmRoleTokens(string(agent.RoleRepoScout), usage.PromptTokens+usage.CompletionTokens)` inside the scout `UsageObserver` (`L164-167`).
     - At `L232-237`: when `o.runRole(..., ScopeTester, ...)` returns an error and `ctx.Err() != nil`, return immediately instead of recording a fake test finding and proceeding to `RoleReviewer`.
     - Before invoking `RoleReviewer` (`L256-258`): enforce `o.MaxTotalTokens` budget check.
     - Align `testerPrompt` (`prompts.go:77`) and `parseTestFailures` (`orchestrator.go:369-372`): update `parseTestFailures` to accept both `[]TestFailure` objects and `[]string` (mapping each string to `TestFailure{Name: s}`), and document the structured schema clearly in `testerPrompt`.
  2. In `internal/watch/`:
     - `loop.go:59-77` (`runJobWatch`): call `m.deps.SubscribeJobs(w.ctx)` **before** calling `m.checkJobTerminal(w)` so a terminal transition between the two is buffered on `ch` and never lost.
     - `source_job.go:47-56` (`checkJobTerminal`): call `m.autoStop(w, ...)` directly when `JobLookup == nil` or returns `!ok` so no `MaxWatches` slot leaks.
     - `source_file.go:24-31` (`sampleFile`): when `!filepath.IsAbs(w.path)` and `s.deps.DirFn != nil`, resolve against `dir := s.deps.DirFn()` via `filepath.Join(dir, w.path)` when `dir != ""`.
  3. In `internal/index/watcher.go` (`L84-125`): add `defer w.wg.Wait()` at the start of `(*Watcher).Run` so closing `fsw.Events` or `fsw.Errors` never returns while an in-flight indexing pass is still writing to SQLite.
  4. Add regression tests:
     - `TestSwarmScoutPanicRecoveredAndReportsTokens`, `TestSwarmTesterCancelAbortsBeforeReviewer`, `TestSwarmEnforcesMaxTokensBeforeReviewer`, and `TestParseTestFailuresAcceptsStringSlice` (`orchestrator_test.go`).
     - `TestRunJobWatchSubscribesBeforeCheckingTerminal`, `TestRunJobWatchMissingJobAutoStopsAndReleasesSlot`, and `TestSampleFileResolvesRelativePathAgainstDirFn` (`watch_test.go`).
     - `TestWatcherRunWaitsForInFlightPassOnChannelClose` (`watcher_test.go`).
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/agent/swarm/... ./internal/watch/... ./internal/index/...` — all pass.
- **Commit:** `bh-5: task 3 — harden Swarm recovery/budget/parsing, watch races/paths, and index watcher shutdown`

---

## Final Verification

```bash
go vet ./internal/pipeline/... ./internal/agent/... ./internal/worktree/... ./internal/watch/... ./internal/index/... ./internal/app/...
CGO_ENABLED=1 go test -race -short -count=1 ./internal/pipeline/... ./internal/agent/swarm/... ./internal/worktree/... ./internal/watch/... ./internal/index/... ./internal/agent -run 'TestSubagent'
```

Expected outcome: zero vet warnings, zero data races, and all pipeline, swarm, subagent, worktree, watch, and index tests pass.
