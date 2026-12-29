# Restore and retry a blocked completion

Key: recovery
Needs: runtime, storage
Base: 59eee7ddc plus prerequisites. [Spec](../feature-spec.md) §§2, 5–6, 8–10.

**Goal:** Preserve evidence for every turn and recover a required-check failure without automatically spending another inference. Non-goals: ACP endpoints, presentation and enabling production dispatch.

## Assumptions

`internal/app/session/messages.go` loads the selected branch in loadFromDB and persists messages in appendMessageStepped. The originating user Message.DBID exists before an accepted answer. Storage supplies DB.HookTurn, SaveHookTurn and HookHistory. Runtime provides pendingProposal, hookState, hookActivity, assessCompletion and the blocked status. Do not use the tool audit as a draft store.

## Contracts

```go
// internal/app/session/hook_turn.go: immutable public snapshots plus an owner-only blocked view.
type HookTurnView struct { Evidence, Activity, Blocked json.RawMessage }
// HookTurns returns deep copies for the selected branch only, empty if absent.
func (s *State) HookTurns() map[string]HookTurnView
// StoreHookTurn updates memory only after a successful revision check and durable save when enabled.
func (s *State) StoreHookTurn(t db.HookTurn, view HookTurnView) (int64,error)
// RestoreHookTurn returns one owned private checkpoint or an error for stale or foreign turns.
func (s *State) RestoreHookTurn(turnID string) (db.HookTurn,error)
// internal/agent/hook_recovery.go: versioned private payload. Reconstruct the request from fresh authority.
type hookCheckpoint struct { Version int; Phase, Draft, Workspace, Leaf string; State hooks.State; Ledger Evidence; Keys []string; Uncertain bool; Findings []hooks.Finding; Failed []hooks.Key; Fingerprints map[string]string }
// checkpoint persists the current turn, with nil proposal for a settled answer.
func (r *Runner) checkpoint(ctx context.Context, p *proposal, phase string) error
// workspaceRevision returns a workspace-scoped snapshot ID, false when comparison is unsafe.
func (r *Runner) workspaceRevision(ctx context.Context) (string,bool)
// RetryCompletion retries one blocked draft. No success on cancellation, stale input or ongoing failure.
func (r *Runner) RetryCompletion(ctx context.Context, turnID string) error
```

## Task 1: Project session history without accepting drafts

**Goal:** Preserve a selected turn across reconnect, branch switches and history reloads.

**Files:** `internal/app/session/session.go`, `internal/app/session/messages.go`, new `internal/app/session/hook_turn.go` and new `internal/app/session/hook_turn_test.go`.

**Steps:** Key records by stable turn ID bound to original user DBID, never transient list offsets. Maintain private and view maps under session locking, use the same revision semantics in memory-only sessions. Load public history for current branch and retrieve blocked details only for owned active records. Drop removed associations on rewind. Publish view changes through the same session invalidation mechanism as messages. Never append a draft to conversation history or expose it via activity. On malformed records signal unavailable; never silently accept a draft or reset spent budget.

**Tests:** Add `TestHookTurnsRestore` for reopen, branch rewind, immutable copies and unrelated session; `TestHookTurnSaveFailure` for stale revision, corrupt data and DB refusal without an accepted answer.

**Verify:** `go test -race ./internal/app/session -run TestHookTurn` passes.

## Task 2: Save ordered activity and the blocked state

**Goal:** Keep a safe view separately from retry inputs.

**Files:** `internal/agent/runner.go`, `internal/agent/hook_completion.go`, new `internal/agent/hook_recovery.go`, new `internal/agent/hook_recovery_test.go`.

**Steps:** At continuation, block, cancellation and acceptance snapshot the ledger and usage under turn ownership. Public JSON v1 contains evidence (summary, freshness, checks, changesSince, changesKnown), activity and phase; use lower camel case. Use exact lower-camel check keys displayCommand, identity (opaque display ID unrelated to private digest), directory, step, tool, outcome, durationMs and exitCode if known, superseded, paths and pathsKnown. Activity keys are turnId, id, source, event, time (UTC RFC3339Nano), category, reason, intervention (bool), step, durationMs, used, limit. Store §8 activity and redacted reasons, actual intervention/usage, no outputs, arguments or draft. Include records when hooks are disabled. Keep the private checkpoint only while needed. Encode keys as source-qualified IDs. Preserve safe pending decisions, not raw process streams. Blocked view keys: turnId, failed (source/ID references), cause, draft, freshness, preservedChanges, changesKnown and canRetry. Capture a content revision via the session snapshotter including dirty, new and deleted files; treat partial, unavailable or uncomparable snapshots as unknown. On storage failure stay blocked with a diagnostic. Return ErrCompletionBlocked without recording successful metrics or letting a deferred finalizer publish provisional text.

**Tests:** Add `TestHookBlockedCheckpoint` for two command failures plus a pending reminder, no accepted answer, redacted activity, retained budget and full draft after reopening. `TestHookEvidenceWithoutHandlers` confirms passed and stale checks persist with master off.

**Verify:** `go test ./internal/agent -run 'TestHook(BlockedCheckpoint|EvidenceWithoutHandlers)'` passes.

## Task 3: Retry under current authority

**Goal:** Reuse only proven-current results and settle an answer once.

**Files:** `internal/agent/hook_recovery.go`, `internal/agent/hook_completion.go`, `internal/agent/runner.go`, `internal/agent/hook_recovery_test.go`.

**Steps:** Acquire normal exclusive turn ownership, validate session/branch/leaf, blocked phase and revision. Claim by CAS before running commands; concurrent retries return busy. Re-resolve config, fingerprints, trust, enabled state and workspace. On unchanged input seed Engine.Reuse with successful identical completion findings only. Retry failed IDs, including missing approved required scripts. Drop deliberately disabled requirements; never treat changed unapproved code as approved. On changed configuration evaluate affected checks anew. If workspace changed or comparison is uncertain invalidate cached findings and freshness, rerun evaluation and require a new proposal before acceptance. Restore the same ledger, budget and spent set. Reuse the ordinary decision path: persist another block on required failure, dispatch one eligible consolidated correction within limits, otherwise accept unchanged draft without inference. If fresh work is required but no budget remains keep it visibly unresolved for user action. Recheck revision after commands. Persist a settling phase before final append, reconcile against the original leaf and saved final message on restart to avoid duplicate publication. A cancelled or interrupted attempt must not auto-retry or auto-accept. Clear private state only on settlement. No second user goal.

**Tests:** Add `TestRetryCompletionMatrix` with scripted provider call counts for pass, repeated failure, custom correction, disable, changed command, dirty workspace, missing snapshot, cancelled retry and exhausted budget. Add `TestRetryCompletionRace` for concurrent clients, changed leaf and reopen after append; count one launch and one final message.

**Verify:** `go test -race ./internal/agent -run TestRetryCompletion` passes.

## Final verification

Commit each verified task. Run `gofmt -l internal/agent internal/app/session`, `go vet ./internal/agent ./internal/app/session`, `go test -count=1 ./internal/db ./internal/app/session ./internal/agent` and `CGO_ENABLED=1 go build ./cmd/marshal`. Expect clean formatting and passing gates. Management exposes the session view and retry; release runs full regression checks.
