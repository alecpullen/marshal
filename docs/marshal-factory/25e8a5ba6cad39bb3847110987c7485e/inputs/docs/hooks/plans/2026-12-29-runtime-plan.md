# Run lifecycle hooks and bounded completion checks

Key: runtime
Needs: consent, evidence
Base: 59eee7ddc plus both prerequisites. [Spec](../feature-spec.md) §§1–7, 9–10.

**Goal:** Apply one decision per event on both model protocols. Non-goals: durable recovery, management and release activation. Build the new flow behind one internal app gate, false until release. Exercise it through injected dependencies, never an environment override.

## Assumptions

`internal/agent/execute.go` runs pre hooks inside a reauthorization loop and calls tool.Handler after admission. `internal/agent/runner.go` has separate verification branches and runTurnEnd calls for native and envelope answers. `internal/app/runtime.go` and `internal/app/app.go` install legacy runners. Consent provides an admitted executor; evidence provides the recorder. Do not use raw external commands from the agent package.

## Contracts

```go
// internal/agent/hook_runtime.go: HookEngine builds a fresh authority-bound engine or returns an error; never fall back after failure.
type HookEngine func(context.Context) (*hooks.Engine, error)
// BuiltinHooks returns fresh descriptors and deterministic handlers, no side effects.
func BuiltinHooks() []hooks.Native
// hookInput converts the ledger into an immutable v1 input for this turn.
func (r *Runner) hookInput(event string) hooks.Input
// evaluateHooks returns a decision, or a cancellation/setup error before dispatch.
func (r *Runner) evaluateHooks(ctx context.Context, in hooks.Input) (hooks.Report, error)
// trackedExecutor wraps only real command invocations and records even partial writes.
type trackedExecutor struct { runner *Runner; next hooks.Executor }
func (x trackedExecutor) Run(ctx context.Context, e hooks.Entry, input []byte) (hooks.Execution, error)
// internal/agent/hook_completion.go: proposal is private until accepted.
type proposal struct { Answer string; Report hooks.Report; State hooks.State; Input hooks.Input }
// assessCompletion does not spend budget or publish the draft.
func (r *Runner) assessCompletion(ctx context.Context, answer string) (proposal, error)
// chargeContinuation marks participating native IDs once, immediately before dispatch.
func (r *Runner) chargeContinuation(p proposal)
// ErrCompletionBlocked distinguishes required execution failure from an accepted answer.
var ErrCompletionBlocked = errors.New("completion blocked")
// internal/agent/task.go: non-success terminal-for-now result.
const TaskStatusBlocked TaskStatus = "blocked"
// internal/app/hook_runtime.go: production rollout gate; only release changes the default.
const hooksReleased = false
// configureHooks binds a per-session engine builder; disabled preserves supported legacy behaviour.
func (rt *Runtime) configureHooks(r *agent.Runner, enabled bool)
```

## Task 1: Register the two native reliability checks

**Goal:** Evaluate recorded facts with no inference, commands or filesystem scans.

**Files:** New `internal/agent/hook_runtime.go`, new `internal/agent/hook_runtime_test.go`, `internal/agent/runner.go`.

**Steps:** Add Runner fields HookEngine of that type, hookState hooks.State, hookActivity []hooks.Activity, pendingProposal *proposal (add that field in task 3). Copy only the builder on CopyFrom, reset mutable state on new turns. Implement metadata and inline handlers per §2. For verification-reminder use known changes and freshness, not status alone. For unresolved-verification-failures use outstanding rows even before edits; name safe checks, ask to address or report, never assert causation. Populate v1 changes with last step even when paths unknown, verification with ordered checks and supersession, current usage/limit from resolved catalog. Ignore draft prose. Resolve old explicit opt-outs without importing the default false as a preference. Record activity under a per-turn lock, never hold it while launching commands.

**Tests:** Add `TestBuiltinHookMatrix` for both IDs, silence conditions, old opt-outs, failed attempt vs later mutation, partial reruns, two concurrent turns and all disabled. Add `BenchmarkBuiltinHookSilence` for repeated read-only evaluation with no process, scan or feedback.

**Verify:** `go test ./internal/agent -run TestBuiltinHookMatrix -bench BenchmarkBuiltinHookSilence -benchmem` passes and reports allocations.

## Task 2: Intercept actual tools and account for command side effects

**Goal:** Preserve policy, exact results and a truthful workspace after any external invocation.

**Files:** `internal/agent/execute.go`, `internal/agent/hook_runtime.go`, `internal/agent/runner_hooks_test.go`, new `internal/agent/hook_writes_test.go`.

**Steps:** In executeToolCall evaluate pre once after ordinary approval, retain original args for audit. Resolve candidate paths with the tool's validated target logic. Revalidate the final replacement through schema, policy, authorizer and admission, not another engine pass. Preserve block vs halt. On actual handler return observe evidence first, then send one success/failure event with effective args and unsummarized result before either return branch. Include soft error/nonzero exits. Apply the same boundary to executeNativeQuestionAsk if dispatched separately; no duplicate events, cache hits, refusals or cancellation posts. Keep tool IDs, ordering, partial output and steering semantics. Attach labelled capped feedback to the corresponding result, not history. Retain hookAuditMetadata and report redacted activity for every outcome.

Wrap the admitted Executor for pre, post and completion. Around real launches use session Snapshotter.Track and Diff plus workspace changes for new/deleted files, including nonzero exits. Reuse the turn rollback baseline, never overwrite earlier backups. Compare contents, not HEAD alone. Record observed paths as hook writes, update file tracking via RecordWrite with hook actor, invalidate reads and caches (including current call's cache insertion), propagate diffs and inform the model. If comparison fails, invalidate caches and mark freshness uncertain, never claim a clean tree. Serialize command-capable batches in executeNativeToolCalls and executeActions; keep native-only read parallelism. No recursive dispatch. If a completion automation changes work, invalidate affected evidence and require a fresh proposal before accepting it; stop blocked rather than loop if no budget remains.

**Tests:** Add `TestToolEventBoundaries` with rewrite→denial, rewrite→success, nonzero, error with partial output, cancellation, cache hit, question path and parallel reads. `TestHookWriteAccounting` uses a temp repo and real command changing and creating files then failing: assert no recursion, stale read rejection, feedback, diff, rollback and no stale completion. Preserve TestPreToolUseRewriteReentersPolicy.

**Verify:** `go test -race ./internal/agent -run 'Test(ToolEventBoundaries|HookWriteAccounting|PreToolUse|RunExecutesParallel)'` passes.

## Task 3: Consolidate both answer paths

**Goal:** Neither protocol can double-nudge, accept a blocked draft or spend a unit on a failed command.

**Files:** `internal/agent/runner.go`, `internal/agent/task.go`, new `internal/agent/hook_completion.go`, `internal/agent/runner_hooks_test.go`, `internal/agent/runner_verification_test.go`.

**Steps:** Add proposal and pending field. For enabled builders route both answer sites through assessCompletion before final persistence or success (pass action.Content on envelope). Reuse one decision branch; bypass old verificationNudgeSent and turnEndContinued there. Keep grounding and mandatory limits. Hold streamed text provisional. Check parent cancellation first, blocked report second (stash proposal, return TaskStatusBlocked and ErrCompletionBlocked, no failTurn success/salvage). For continuation append one attributed harness notice at the volatile tail, maintain native reasoning/tool transcript invariants, charge once on actual dispatch only. Preserve usage/spent across compaction; always reevaluate enforcement on subsequent drafts even at ceiling. Unmet advice alone cannot cause a model call. Preserve visible warnings and unmet requests on acceptance. Retain old path only behind disabled rollout until release.

**Tests:** Add `TestHookCompletionProtocols` scripted native and JSON edit/fail/edit sequences: two findings consume one unit, ignored reminders do not loop, advisory alone is silent, custom requests reach limits 1/5, compaction and cancellation retain bounds. `TestRequiredCompletionWins` combines failure and correction after exhaustion, checking no accepted assistant message or budget charge. Keep TestPromptPrefixStableAcrossSteps green.

**Verify:** `go test ./internal/agent -run 'Test(HookCompletion|RequiredCompletion|PromptPrefixStable|TurnEndHook|NativeFinal|JSONFinal)'` passes.

## Task 4: Bind the session engine behind the release switch

**Goal:** Startup, reload and children use their own effective authority.

**Files:** `internal/app/app.go`, `internal/app/runtime.go`, new `internal/app/hook_runtime.go` and new `internal/app/hook_runtime_test.go`.

**Steps:** At both installation sites and child construction bind configureHooks after dependencies exist. Enabled replaces legacy runner, including untrusted projects for built-ins. Build fresh catalog using consent Review, BuiltinHooks, scoped trust, old explicit preferences and user limits. Use HookGate as executor; recheck trust at launch. Never share a parent executor with a child. Disabled must not expose new config/event paths. Share this switch with management and CLI; no public override.

**Tests:** Add `TestHookRuntimeGate` with fresh install, untrusted folder, revoked grant across reload, different child authority and gate off, asserting exactly one reminder and zero unauthorized launches.

**Verify:** `go test ./internal/app -run TestHookRuntimeGate` passes.

## Final verification

Commit tasks in order. Run `gofmt -l internal/agent internal/app`, `go vet ./internal/agent ./internal/app`, `CGO_ENABLED=1 go build ./cmd/marshal` and `go test -race ./internal/agent ./internal/app ./internal/hooks`. Expect no formatting output and all green. Recovery consumes pendingProposal and hookState before production activation.
