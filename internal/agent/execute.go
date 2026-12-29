package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/interaction"
	"marshal/internal/llm/schema"
	"marshal/internal/redact"
	"marshal/internal/tools/native"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// parseToolArgs splits a tool's raw JSON argument bytes into a Go map and
// the canonical normalized JSON used as the cache key. An empty / null
// argument normalises to {} and produces an empty map.
func parseToolArgs(args json.RawMessage) (map[string]interface{}, json.RawMessage, error) {
	argsMap := map[string]interface{}{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &argsMap); err != nil {
			return nil, nil, fmt.Errorf("arguments are not a valid JSON object")
		}
	}
	normalizedArgs, err := normalizeArgs(args)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to normalize arguments")
	}
	return argsMap, normalizedArgs, nil
}

// runPreToolUseHook runs the configured pre_tool_use hooks for toolName.
// The returned args are either the original (when the hook has nothing to
// say) or the rewritten JSON the hook wants the caller to use instead.
// When the hook signals block/halt the original args are still returned so
// the caller can record an accurate audit event for the original call.
func (r *Runner) runPreToolUseHook(ctx context.Context, toolName string, args json.RawMessage) (json.RawMessage, hooks.Output, error) {
	if r.HookRunner == nil {
		return args, hooks.Output{}, nil
	}
	out, err := r.HookRunner.RunPreToolUse(ctx, hooks.PreToolUseInput{
		Event:     hooks.EventPreToolUse,
		ToolName:  toolName,
		Args:      append(json.RawMessage(nil), args...),
		SessionID: r.State.SessionID(),
		TurnIndex: r.State.TurnIndex(),
		WorkDir:   r.State.WorkingDir,
	})
	if err != nil {
		return args, out, err
	}
	if len(out.Rewrite) > 0 {
		return append(json.RawMessage(nil), out.Rewrite...), out, nil
	}
	return args, out, nil
}

// hookAuditMetadata converts a hooks.Output into a single-element slice
// suitable for AuditEvent.Hooks. Returns nil when no hook actually ran
// (HookCount == 0 and no decision came back), so the audit event is
// indistinguishable from a pre-hooks baseline record.
func hookAuditMetadata(out hooks.Output) []registry.HookMetadata {
	if out.HookCount == 0 && out.Decision == "" && !out.FailedOpen && len(out.Rewrite) == 0 {
		return nil
	}
	return []registry.HookMetadata{{
		Event:      hooks.EventPreToolUse,
		Decision:   string(out.Decision),
		Reason:     out.Reason,
		Rewrote:    len(out.Rewrite) > 0,
		FailedOpen: out.FailedOpen,
	}}
}

// policyLoopResult carries the result of running policy + approval for one
// iteration of the pre_tool_use rewrite loop. Messages is non-empty when the
// caller should return immediately (deny, user-declined, hook error, etc).
type policyLoopResult struct {
	Args           json.RawMessage
	NormalizedArgs json.RawMessage
	// ArgsMap is the argument map this iteration settled on. A user edit
	// reassigns it inside handlePolicyDecision, so the caller must take the
	// returned map rather than keep its own copy: the launch admission
	// fingerprints exactly these facts.
	ArgsMap  map[string]interface{}
	Approval registry.ApprovalState
	// Proof is the authorization this iteration settled on. It is carried out
	// of the loop so the launch admits exactly the facts that were evaluated
	// and approved, not a re-derived description of them.
	Proof    *policy.Authorization
	Messages []schema.ChatMessage
}

// evaluationReason renders the human-facing reason for an evaluation. The
// structured reasons are the authority; the message is presentation only.
func evaluationReason(ev policy.Evaluation) string {
	if len(ev.Reasons) == 0 {
		return "requires approval"
	}
	parts := make([]string, 0, len(ev.Reasons))
	for _, r := range ev.Reasons {
		if r.Message != "" {
			parts = append(parts, r.Message)
		}
	}
	if len(parts) == 0 {
		return "requires approval"
	}
	return strings.Join(parts, "; ")
}

// isShellTool reports whether a tool runs its "command" argument through a
// shell, so the dispatch evaluates the parsed command rather than the raw
// argument map.
func isShellTool(name string) bool {
	switch name {
	case "shell.run", "test.run", "shell.sudo":
		return true
	}
	return false
}

// shellInputFor captures the shell facts one command is evaluated against.
// The native tool admits exactly these facts (see policy.ShellInputFromContext),
// so the directory, workspace and home resolved here are the ones the command
// runs with.
func (r *Runner) shellInputFor(toolName string, argsMap map[string]interface{}) (policy.ShellInput, bool) {
	if !isShellTool(toolName) {
		return policy.ShellInput{}, false
	}
	command, _ := argsMap["command"].(string)
	if command == "" {
		if toolName != "test.run" {
			return policy.ShellInput{}, false
		}
		// test.run with no override runs the configured test command. Analyze
		// the bytes that will actually run, resolved from the same live
		// snapshot the tool uses, instead of admitting nothing.
		if r.State == nil {
			return policy.ShellInput{}, false
		}
		cfg, _, _, _ := r.State.PolicySnapshot()
		command = strings.TrimSpace(cfg.Commands.Test)
		if command == "" {
			return policy.ShellInput{}, false
		}
	}
	dir := r.State.WorkingDir
	// The recovered root, not the recorded one: a worktree removed underneath
	// the session is put right here, before admission decides, so the command
	// is judged against the directory it will actually run in.
	workspace := r.State.EnsureWorkspaceRoot().ActiveRoot
	if workspace == "" {
		workspace = dir
	}
	home := ""
	if h, err := os.UserHomeDir(); err == nil {
		home = h
	}
	return policy.ShellInput{
		Command:       command,
		Dir:           dir,
		WorkspaceRoot: workspace,
		HomeDir:       home,
	}, true
}

// policyCall builds the evaluation input for one invocation.
//
// A tool that can prepare its own execution facts is evaluated against those
// facts and nothing else: the prepared command bytes, directory, workspace and
// backend environment are what launch will use, so a second description built
// here would be a different command from the one that runs. A preparation
// failure is returned to the caller rather than papered over — an unprepared
// command must not be approved against a guess.
//
// A shell tool with no preparation (shell.sudo, whose combined prompt does its
// own capture) keeps the legacy derived facts. Every other call carries its
// argument map plus the targets its own path resolver validated: those are the
// files the tool would really touch, so policy honors them instead of guessing
// a scope from the argument text.
func (r *Runner) policyCall(ctx context.Context, invocationID, toolName string, argsMap map[string]interface{}) (policy.Call, error) {
	call := policy.Call{InvocationID: invocationID, ToolName: toolName}
	tool, registered := r.Registry.Lookup(toolName)
	// A tool that owns its admission also prepares the exact effect it would
	// apply, and that preparation is bound into the proof. The handler recomputes
	// it under the workspace lease, so a record, source or target that moved in
	// the meantime yields a different key and the stale proof is refused rather
	// than re-approved.
	if registered && tool.PrepareEffect != nil {
		args, err := json.Marshal(argsMap)
		if err != nil {
			return policy.Call{}, fmt.Errorf("marshal %s arguments for effect preparation: %w", toolName, err)
		}
		effectKey, err := tool.PrepareEffect(ctx, registry.ToolCall{ID: invocationID, Name: toolName, Args: args})
		if err != nil {
			return policy.Call{}, fmt.Errorf("%s: %w", toolName, err)
		}
		call.EffectKey = effectKey
	}
	if registered && tool.PrepareCommand != nil {
		args, err := json.Marshal(argsMap)
		if err != nil {
			return policy.Call{}, fmt.Errorf("marshal %s arguments for preparation: %w", toolName, err)
		}
		facts, err := tool.PrepareCommand(ctx, registry.ToolCall{ID: invocationID, Name: toolName, Args: args})
		if err != nil {
			return policy.Call{}, fmt.Errorf("%s: %w", toolName, err)
		}
		call.Shell = &facts
		return call, nil
	}
	if input, ok := r.shellInputFor(toolName, argsMap); ok {
		call.Shell = &input
		return call, nil
	}
	call.Args = argsMap
	if registered {
		call.Targets = r.validatedTargets(ctx, tool, toolName, argsMap)
	}
	return call, nil
}

// validatedTargets resolves a non-shell write's paths with the tool's own
// resolver and returns them as trusted policy targets.
//
// A path the resolver accepted is a write the tool permits, so policy must not
// demand System for it merely because it sits outside the primary root. A path
// the resolver refused stays unvalidated and unknown, which keeps policy's
// fail-closed answer for a target nothing could place.
func (r *Runner) validatedTargets(ctx context.Context, tool registry.Tool, toolName string, argsMap map[string]interface{}) []policy.ShellTarget {
	if tool.ResolvePath == nil {
		return nil
	}
	paths := changedFilesForTool(toolName, argsMap)
	if len(paths) == 0 {
		return nil
	}
	targets := make([]policy.ShellTarget, 0, len(paths))
	for _, path := range paths {
		resolved, err := tool.ResolvePath(ctx, path, true)
		if err != nil {
			targets = append(targets, policy.ShellTarget{
				Path:   path,
				Scope:  policy.ShellScopeUnknown,
				Effect: policy.ShellWrite,
			})
			continue
		}
		targets = append(targets, policy.ShellTarget{
			Path:      resolved,
			Effect:    policy.ShellWrite,
			Validated: true,
		})
	}
	return targets
}

// handlePolicyDecision runs one iteration of policy + approval for the
// (possibly rewritten) args. The two early-return cases (deny /
// user-declined) are returned as Messages so the caller can short-circuit.
// On an error from approval (context cancel, etc.) it is returned to the
// caller. When the decision is allow, Approval is set to ApprovalNotRequired.
func (r *Runner) handlePolicyDecision(ctx context.Context, tool registry.Tool, toolName string, args json.RawMessage, argsMap map[string]interface{}, normalizedArgs json.RawMessage, evaluation policy.Evaluation, proof *policy.Authorization, invocationID, toolCallID string) (policyLoopResult, error) {
	approval := registry.ApprovalNotRequired
	reason := evaluationReason(evaluation)
	switch evaluation.Decision {
	case policy.DecisionDeny:
		event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: toolName, Args: args}, registry.ToolResult{}, registry.ApprovalDenied, fmt.Errorf("denied: %s", reason))
		r.logToolCall(toolCallID, event)
		r.countToolCall(true, false)
		return policyLoopResult{Messages: []schema.ChatMessage{r.buildToolErrorMessage(toolName, "denied by policy: "+reason, toolCallID)}}, nil
	case policy.DecisionConfirm:
		if evaluation.Required.System {
			err := errors.New("System access is required; use mode.request with system=true before retrying this operation")
			event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: toolName, Args: args}, registry.ToolResult{}, registry.ApprovalDenied, err)
			r.logToolCall(toolCallID, event)
			r.countToolCall(true, false)
			return policyLoopResult{Messages: []schema.ChatMessage{r.buildToolErrorMessage(toolName, err.Error(), toolCallID)}}, nil
		}
		// State.PendingApproval is a single slot; two concurrent approvals
		// would overwrite each other and strand the first caller. Serialize
		// all approval requests on this runner, including those launched
		// from the parallel read-only batch in executeActions.
		r.approvalMu.Lock()
		approved, edited, key, waitErr := r.requestApproval(ctx, tool, toolName, args, argsMap, reason, evaluation.ExactCommandApproval)
		r.approvalMu.Unlock()
		if waitErr != nil {
			return policyLoopResult{}, waitErr
		}
		if !approved {
			event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: toolName, Args: args}, registry.ToolResult{}, registry.ApprovalDenied, errors.New("denied by user"))
			r.logToolCall(toolCallID, event)
			r.countToolCall(true, false)
			return policyLoopResult{Messages: []schema.ChatMessage{r.buildToolErrorMessage(toolName, "denied by user", toolCallID)}}, nil
		}
		// Canonical settlement alone approves the exact proof. The prompt's
		// identity is what binds the grant to this one invocation, so a
		// standing or session-wide choice cannot answer an exact-only request.
		if r.State.InteractionState().Auto {
			// Auto may have been enabled while this prompt was waiting. Its
			// old proof names the pre-Auto revision; admit fresh facts instead.
			freshCall, callErr := r.policyCall(ctx, invocationID, toolName, argsMap)
			if callErr != nil {
				return policyLoopResult{}, callErr
			}
			fresh, ev, err := r.Authorizer.Evaluate(ctx, freshCall)
			if err != nil {
				return policyLoopResult{}, err
			}
			if ev.Decision != policy.DecisionAllow {
				return policyLoopResult{Messages: []schema.ChatMessage{r.buildToolErrorMessage(toolName, "not started: "+evaluationReason(ev), toolCallID)}}, nil
			}
			proof = fresh
		} else {
			approvedProof, approveErr := r.Authorizer.ApproveExact(proof, key.ID)
			if approveErr != nil {
				return policyLoopResult{}, approveErr
			}
			proof = approvedProof
		}
		approval = registry.ApprovalApproved
		if edited != "" {
			// A user edit is a NEW invocation: the proof described the
			// original command, so it is discarded and the edited facts are
			// evaluated again. A shell edit is not implicitly approved by the
			// decision that approved the original command.
			proof = nil
			var nerr error
			if isShellTool(toolName) {
				argsMap["command"] = edited
				remarshalled, merr := json.Marshal(argsMap)
				if merr != nil {
					return policyLoopResult{}, fmt.Errorf("marshal edited %s args: %w", toolName, merr)
				}
				args = remarshalled
				normalizedArgs, nerr = normalizeArgs(args)
				if nerr != nil {
					return policyLoopResult{}, fmt.Errorf("normalize edited %s args: %w", toolName, nerr)
				}
			} else {
				if !json.Valid([]byte(edited)) {
					return policyLoopResult{}, fmt.Errorf("user-supplied edit for %s is not valid JSON: %q", toolName, edited)
				}
				args = json.RawMessage(edited)
				normalizedArgs, nerr = normalizeArgs(args)
				if nerr != nil {
					return policyLoopResult{}, fmt.Errorf("normalize edited %s args: %w", toolName, nerr)
				}
				updated := map[string]interface{}{}
				if uerr := json.Unmarshal(args, &updated); uerr != nil {
					return policyLoopResult{}, fmt.Errorf("decode edited %s args: %w", toolName, uerr)
				}
				argsMap = updated
			}
			editedCall, callErr := r.policyCall(ctx, invocationID, toolName, argsMap)
			if callErr != nil {
				return policyLoopResult{}, fmt.Errorf("policy re-evaluate after edit: %w", callErr)
			}
			editedProof, editedEval, perr := r.Authorizer.Evaluate(ctx, editedCall)
			if perr != nil {
				return policyLoopResult{}, fmt.Errorf("policy re-evaluate after edit: %w", perr)
			}
			if editedEval.Decision == policy.DecisionDeny {
				return policyLoopResult{Messages: []schema.ChatMessage{
					r.buildToolErrorMessage(toolName, "denied by policy after edit: "+evaluationReason(editedEval), toolCallID),
				}}, nil
			}
			if editedEval.Decision == policy.DecisionConfirm {
				if isShellTool(toolName) {
					// A shell edit is not implicitly approved by its old
					// decision: the edited command needs its own consent.
					r.approvalMu.Lock()
					approvedEdit, _, editKey, editErr := r.requestApproval(ctx, tool, toolName, args, argsMap, evaluationReason(editedEval), editedEval.ExactCommandApproval)
					r.approvalMu.Unlock()
					if editErr != nil {
						return policyLoopResult{}, editErr
					}
					if !approvedEdit {
						event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: toolName, Args: args}, registry.ToolResult{}, registry.ApprovalDenied, errors.New("denied by user"))
						r.logToolCall(toolCallID, event)
						r.countToolCall(true, false)
						return policyLoopResult{Messages: []schema.ChatMessage{r.buildToolErrorMessage(toolName, "denied by user", toolCallID)}}, nil
					}
					if r.State.InteractionState().Auto {
						// Auto may have been enabled while this second prompt was
						// waiting — the same race the first approval handles. The
						// prompt's proof names the pre-Auto revision, so binding it
						// would leave the edited command approved by a rule the
						// session no longer runs under. Admit fresh facts instead.
						freshCall, callErr := r.policyCall(ctx, invocationID, toolName, argsMap)
						if callErr != nil {
							return policyLoopResult{}, callErr
						}
						fresh, ev, evalErr := r.Authorizer.Evaluate(ctx, freshCall)
						if evalErr != nil {
							return policyLoopResult{}, evalErr
						}
						if ev.Decision != policy.DecisionAllow {
							return policyLoopResult{Messages: []schema.ChatMessage{r.buildToolErrorMessage(toolName, "not started: "+evaluationReason(ev), toolCallID)}}, nil
						}
						editedProof = fresh
					} else {
						approvedEditProof, editApproveErr := r.Authorizer.ApproveExact(editedProof, editKey.ID)
						if editApproveErr != nil {
							return policyLoopResult{}, editApproveErr
						}
						editedProof = approvedEditProof
					}
				} else {
					// A non-shell edit IS the consent: the user typed the new
					// arguments in the approval dialog, so bind that prompt's
					// identity to the edited proof rather than asking again.
					approvedEditProof, editApproveErr := r.Authorizer.ApproveExact(editedProof, key.ID)
					if editApproveErr != nil {
						return policyLoopResult{}, editApproveErr
					}
					editedProof = approvedEditProof
				}
			}
			proof = editedProof
		}
	case policy.DecisionAllow:
		approval = registry.ApprovalNotRequired
	}
	return policyLoopResult{
		Args:           args,
		NormalizedArgs: normalizedArgs,
		ArgsMap:        argsMap,
		Approval:       approval,
		Proof:          proof,
	}, nil
}

// admitOrdinaryTool takes the owner's admission lease for one ordinary tool.
// A stale snapshot means the authority moved between evaluation and admission;
// the retry is bounded and happens only BEFORE the lease is taken, so a
// refusal never leaves a lease behind. A live Deny or an unapproved Confirm is
// not stale and is never retried: a mode change between prompt and launch must
// refuse rather than silently re-approve.
func (r *Runner) admitOrdinaryTool(ctx context.Context, invocationID, toolName string, argsMap map[string]interface{}, proof *policy.Authorization) (*policy.Admission, error) {
	const maxStaleRetries = 3
	for attempt := 0; ; attempt++ {
		call, callErr := r.policyCall(ctx, invocationID, toolName, argsMap)
		if callErr != nil {
			return nil, callErr
		}
		admission, err := r.Authorizer.BeginTool(policy.WithAuthorization(ctx, proof), call)
		if err == nil {
			return admission, nil
		}
		if attempt >= maxStaleRetries || !errors.Is(err, session.ErrAdmissionStale) {
			return nil, err
		}
		// The snapshot moved under us. Re-evaluate against the live authority
		// and retry; a Confirm is not re-approved here, because the approval
		// was bound to the old snapshot and a mode change must refuse.
		newProof, evaluation, evalErr := r.Authorizer.Evaluate(ctx, call)
		if evalErr != nil {
			return nil, evalErr
		}
		if evaluation.Decision != policy.DecisionAllow {
			return nil, policy.ErrApprovalRequired
		}
		proof = newProof
	}
}

// settleAdmissionFailure settles a call whose launch admission refused it. A
// steering interruption is reported as not started; any other refusal (a mode
// change to Ask, a stale proof, a missing authority) is a policy refusal the
// model must see, never a silent launch.
func (r *Runner) settleAdmissionFailure(ctx context.Context, action ModelAction, cause error) []schema.ChatMessage {
	if steeringStopped(ctx, cause) {
		return r.settleSteeringCall(ctx, action, "", registry.ToolResult{}, false, steeringCause(ctx, "", cause))
	}
	return []schema.ChatMessage{r.buildToolErrorMessage(actionToolName(action), "not started: "+cause.Error(), action.ToolCallID)}
}

// executeToolCall evaluates policy, blocks for user approval if required,
// executes the tool, logs an audit event, and returns one or more
// schema.ChatMessages to feed the result (or failure reason) back to the
// model. Loop-detection/stall handling is done by the caller (RunTask), not
// here — this only records the call into the progress tracker.

// toolArgsFor returns the arguments an audit event should record for an
// action: a patch action carries its payload in Content, every other action in
// Args.
func toolArgsFor(action ModelAction) json.RawMessage {
	if action.Type != ActionPatch {
		return action.Args
	}
	encoded, err := json.Marshal(map[string]string{"patch": action.Content})
	if err != nil {
		return nil
	}
	return encoded
}

// actionToolName resolves the registered tool name for an action; a patch
// action is the envelope spelling of file.write_patch.
func actionToolName(action ModelAction) string {
	if action.Type == ActionPatch {
		return "file.write_patch"
	}
	return action.Tool
}

// internalToolRedirect explains why a directly-named internal tool was refused
// and names the public tool that does the job. Internal tools are never
// offered to the model — no definition, no prompt listing, no deferred
// announcement — so a model naming one is reaching for a tool it was never
// shown. The envelope patch action is the one legitimate path and is exempted
// by the caller.
func internalToolRedirect(name string) string {
	switch name {
	case "file.write_patch":
		return "file.write_patch is not available to you; edit files with file.edit (exact old_string/new_string) or file.write (whole file)."
	case "test.run":
		return "test.run is not available to you; run tests with shell.run."
	default:
		return fmt.Sprintf("%s is an internal tool and is not available to you.", name)
	}
}

// newCallID mints the per-call identity used when the provider supplied none.
func (r *Runner) newCallID() string {
	return fmt.Sprintf("call_%d", r.Now().UnixNano())
}

// steeringNoticeKind is the ToolNotice kind marking a settled tool result the
// user's steering interrupted, rather than a tool failure.
const steeringNoticeKind = "steering_interruption"

// steeringInterruption wraps a steering cancellation with the operation
// identity it belongs to. The settled-result builder is reached from four
// different admission stages and from the question path, each of which has the
// operation on its context but not in its parameters; wrapping the cause is how
// the identity and the settled state reach the builder without widening a
// signature the batch machinery shares.
type steeringInterruption struct {
	ref   session.OperationRef
	state string
	cause error
}

func (e *steeringInterruption) Error() string { return e.cause.Error() }
func (e *steeringInterruption) Unwrap() error { return e.cause }

// steeringCause tags a cancellation with the state it settled in. An empty
// state derives from whether the call started and what it left behind.
func steeringCause(ctx context.Context, state string, cause error) error {
	if cause == nil {
		cause = session.ErrSendNow
	}
	ref, _ := session.OperationFromContext(ctx)
	return &steeringInterruption{ref: ref, state: state, cause: cause}
}

// steeringStopped reports whether err is this operation's own steering
// cancellation. A full-turn cancel, a shutdown, or a genuine command or
// provider failure is not: those keep their existing error handling, so a real
// failure that won the race is never relabelled as a user interruption.
func steeringStopped(ctx context.Context, err error) bool {
	return err != nil && (errors.Is(err, session.ErrSendNow) || session.IsSteeringCancellation(ctx, err))
}

// steeringStateFor classifies a settled interrupted call. A call that never
// started is not_started; a call that ran and left observable evidence is
// interrupted. A call that ran and left nothing behind is unknown — whether
// its remote side effects landed is exactly what this runner cannot say, and
// the spec forbids claiming termination we did not confirm.
func steeringStateFor(started bool, result registry.ToolResult) string {
	if !started {
		return "not_started"
	}
	if partialResultEvidence(result) != "" {
		return "interrupted"
	}
	return "unknown"
}

// admitToolCall is the admission gate every stage of executeToolCall passes
// through. It reports stop=true with the call's settled messages when steering
// already owns this operation, so an unadmitted call is skipped instead of
// validated, prompted or launched. Any other error — a full-turn cancel, a
// shutdown — is not steering and is left to the stage's normal handling.
func (r *Runner) admitToolCall(ctx context.Context, action ModelAction) ([]schema.ChatMessage, bool) {
	err := session.CheckSteering(ctx)
	if !steeringStopped(ctx, err) {
		return nil, false
	}
	return r.settleSteeringCall(ctx, action, "", registry.ToolResult{}, false, steeringCause(ctx, "", err)), true
}

// settleSteeringCall settles one steering-interrupted call: it builds the
// model-facing message, records this operation's outcome entry, and counts the
// call as a tool call — deliberately NOT as an error, because an intentional
// interruption must not feed the repetitive-failure ladder or the todo-failure
// nudge (see steeringToolResult).
func (r *Runner) settleSteeringCall(ctx context.Context, action ModelAction, callID string, result registry.ToolResult, started bool, cause error) []schema.ChatMessage {
	msgs := r.steeringToolResult(action, result, started, cause)
	if callID == "" {
		callID = action.ToolCallID
	}
	r.recordSteeringOutcomes(ctx, callID, steeringOutcomesFor(action, result, started, cause))
	return msgs
}

// toolCallOutcomes builds the ledger entries for one settled call: the call
// itself in the given state, plus every target identity a structured result
// notice names (a managed command's execution identity, for instance). Targets
// travel separately so a receipt can report what the batch's interrupted work
// was doing without conflating it with the call row.
func toolCallOutcomes(action ModelAction, result registry.ToolResult, state string) []session.SteeringOutcome {
	outcomes := []session.SteeringOutcome{{
		Kind:    "tool",
		State:   state,
		Summary: SummarizeToolArgs(actionToolName(action), toolArgsFor(action)),
	}}
	if ex, ok := registry.DecodeCommandExecution(result.Notice); ok && ex.ExecutionID != "" {
		outcomes = append(outcomes, session.SteeringOutcome{
			Kind:        "command",
			State:       steeringStateForExecution(ex.State),
			ExecutionID: ex.ExecutionID,
			Summary:     ex.DisplayID,
		})
	}
	return outcomes
}

// steeringOutcomesFor is toolCallOutcomes for an interrupted call, where the
// state is derived from whether the call started and what it left behind (or
// from the interruption's own settled state when it has one). A result whose
// own notice already names structured target outcomes (agent.await's surviving
// children and jobs) contributes them alongside the call-level entry.
func steeringOutcomesFor(action ModelAction, result registry.ToolResult, started bool, cause error) []session.SteeringOutcome {
	state := steeringStateFor(started, result)
	if si, ok := cause.(*steeringInterruption); ok && si.state != "" {
		state = si.state
	}
	outcomes := toolCallOutcomes(action, result, state)
	return append(outcomes, steeringTargetOutcomes(result.Notice)...)
}

// steeringTargetOutcomes reads the structured target outcomes a settled
// interruption notice carries under Data["outcomes"]. Empty for every other
// notice: target identities are the await path's contribution only.
func steeringTargetOutcomes(notice *registry.ToolNotice) []session.SteeringOutcome {
	if notice == nil || notice.Kind != steeringNoticeKind || len(notice.Data) == 0 {
		return nil
	}
	targets, _ := notice.Data["outcomes"].([]session.SteeringOutcome)
	if len(targets) == 0 {
		return nil
	}
	return append([]session.SteeringOutcome(nil), targets...)
}

// steeringStateForExecution maps a managed execution's lifecycle state onto the
// outcome vocabulary. A running or stopping execution continues — the
// interruption ended the wait, not the command.
func steeringStateForExecution(state string) string {
	switch state {
	case "running", "stopping":
		return "continues"
	case "completed":
		return "completed"
	case "", "unknown":
		return "unknown"
	default:
		return "interrupted"
	}
}

// steeringToolResult builds the settled result for a call the user's steering
// interrupted. It is a RESULT, never a failure: the evidence a partially
// executed call produced is preserved verbatim (output, exit code, sandbox and
// stop evidence, files changed and the handler's own structured notice), a
// single bounded sentence explains the interruption, and one audit event
// records the call. It caches nothing — a partial result served from cache in a
// later turn would present interrupted output as current — and it never feeds
// the failed-repeat tracker, so an intentional interruption cannot escalate
// into repetitive-tool-failure coaching or mark the todo list failed.
func (r *Runner) steeringToolResult(action ModelAction, result registry.ToolResult, started bool, cause error) []schema.ChatMessage {
	toolName := actionToolName(action)
	toolCallID := action.ToolCallID
	state := steeringStateFor(started, result)
	ref := session.OperationRef{}
	summary := "interrupted by user steering (state: " + state + ")"
	if si, ok := cause.(*steeringInterruption); ok {
		ref = si.ref
		if si.state != "" {
			state = si.state
			summary = "interrupted by user steering (state: " + state + ")"
		}
	}
	if !started {
		summary = "not started: the operation was interrupted by user steering"
	}

	operation := ref.ID
	if operation == "" {
		operation = "the current operation"
	}
	// One short sentence: it names the operation and the state it settled in.
	// It deliberately does NOT repeat the tool's output — that output already
	// travels in the preserved evidence below, and duplicating raw output is
	// what the interruption-note budget exists to prevent.
	explanation := fmt.Sprintf("User steering interrupted %s before this call completed (state: %s).", operation, state)

	body := partialResultEvidence(result)
	if body != "" {
		body += "\n\n"
	}
	body += explanation

	// The notice rides on the audited result and on the message's tool result
	// so a consumer can switch on Kind and read the operation identity and
	// settled state as data instead of parsing the sentence.
	notice := &registry.ToolNotice{
		Kind: steeringNoticeKind,
		Text: explanation,
		Data: map[string]any{"operationId": ref.ID, "state": state},
	}
	carried := result
	carried.Summary = summary
	carried.Content = body
	carried.Notice = notice

	tool, _ := r.Registry.Lookup(toolName)
	call := registry.ToolCall{ID: toolCallID, Name: toolName, Args: toolArgsFor(action)}
	event := registry.NewAuditEvent(r.Now(), tool, call, carried, registry.ApprovalNotRequired, cause)
	event.Notice = notice
	r.logToolCall(toolCallID, event)
	// Counted as a tool call — one settled reply per declared call — and not as
	// an error: the run did not fail, it was steered.
	r.countToolCall(false, false)
	return []schema.ChatMessage{r.buildToolResultMessage(toolName, carried, toolCallID)}
}

// recordSteeringOutcomes appends this operation's settled outcomes to the
// per-operation ledger, stamping the call ID onto entries that carry none. The
// ledger is keyed by the COMPLETE OperationRef and initialized lazily so a
// Runner assembled as a bare struct literal still records.
func (r *Runner) recordSteeringOutcomes(ctx context.Context, toolCallID string, outcomes []session.SteeringOutcome) {
	if len(outcomes) == 0 {
		return
	}
	ref, _ := session.OperationFromContext(ctx)
	if ref.ID == "" {
		// No operation is open on this context, so there is no ledger entry to
		// attribute the outcome to. Recording under the zero ref would file it
		// where takeSteeringOutcomes never looks, so it would never reach a
		// receipt.
		return
	}
	stamped := make([]session.SteeringOutcome, 0, len(outcomes))
	for _, o := range outcomes {
		if o.ToolCallID == "" {
			o.ToolCallID = toolCallID
		}
		stamped = append(stamped, o)
	}
	r.steeringOutcomeMu.Lock()
	if r.steeringOutcomes == nil {
		r.steeringOutcomes = make(map[session.OperationRef][]session.SteeringOutcome)
	}
	r.steeringOutcomes[ref] = append(r.steeringOutcomes[ref], stamped...)
	r.steeringOutcomeMu.Unlock()
}

// takeSteeringOutcomes removes and returns one operation's recorded outcomes.
// It removes only that operation's copied slice, after the batch's workers have
// joined, so a later batch for a different operation never reads another
// operation's evidence.
func (r *Runner) takeSteeringOutcomes(ref session.OperationRef) []session.SteeringOutcome {
	r.steeringOutcomeMu.Lock()
	defer r.steeringOutcomeMu.Unlock()
	stored := r.steeringOutcomes[ref]
	if len(stored) == 0 {
		return nil
	}
	delete(r.steeringOutcomes, ref)
	return append([]session.SteeringOutcome(nil), stored...)
}

// acquireToolGate admits one non-read-only call through the shared write gate.
// A gate that implements ContextWriteGate wakes on cancellation and reports why
// it did not acquire. A legacy gate cannot, so the runner rechecks steering as
// soon as the token is held and releases it immediately rather than launching a
// call the user already interrupted — the wait itself stays waiting-safe, which
// is the honest behaviour for a fake gate that cannot be woken.
func (r *Runner) acquireToolGate(ctx context.Context) (func(), error) {
	if r.WriteGate == nil {
		return func() {}, nil
	}
	if gate, ok := r.WriteGate.(ContextWriteGate); ok {
		return gate.AcquireContext(ctx)
	}
	release := r.WriteGate.Acquire()
	if err := session.CheckSteering(ctx); steeringStopped(ctx, err) {
		release()
		return nil, err
	}
	return release, nil
}

func (r *Runner) executeToolCall(ctx context.Context, action ModelAction) (_ []schema.ChatMessage, returnedErr error) {
	timing := toolTiming{now: r.Now, started: r.Now(), tool: "<unresolved>"}
	defer func() { timing.emit(r.State.Logger(), returnedErr) }()
	toolName := actionToolName(action)
	toolCallID := action.ToolCallID
	callID := toolCallID
	if callID == "" {
		callID = r.newCallID()
	}
	timing.callID = callID
	endHold := timing.measure(&timing.hold)
	holdErr := r.State.WaitUnheld(ctx)
	endHold()
	if holdErr != nil {
		return nil, holdErr
	}

	// First admission gate: steering accepted for this operation outranks a
	// call the model already queued. Nothing is validated, prompted or
	// executed, and the call still gets a settled not-started result so its
	// tool_call has a pairing. A full-turn or session cancellation is not
	// steering: it keeps its existing error path.
	if msgs, stop := r.admitToolCall(ctx, action); stop {
		return msgs, nil
	}

	tool, ok := r.Registry.Lookup(toolName)
	if !ok {
		r.countToolCall(true, false)
		return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "unknown tool", toolCallID)}, nil
	}
	timing.tool = tool.Name

	// Internal tools are never offered to the model, so a model naming one
	// directly is reaching for a tool it was never shown. The envelope patch
	// action is the runtime's own spelling of file.write_patch and is the one
	// legitimate path; every other direct call is refused with a redirect to
	// the public tool that does the job. Without this guard the flag only
	// suppressed advertisement — the handler still ran, so a model that
	// guessed the name got a tool it was never told about.
	if tool.Internal && action.Type != ActionPatch {
		r.countToolCall(true, false)
		return []schema.ChatMessage{r.buildToolErrorMessage(toolName, internalToolRedirect(toolName), toolCallID)}, nil
	}

	args := action.Args
	if action.Type == ActionPatch {
		encoded, err := json.Marshal(map[string]string{"patch": action.Content})
		if err != nil {
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "failed to encode patch arguments", toolCallID)}, nil
		}
		args = encoded
	}

	argsMap := map[string]interface{}{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &argsMap); err != nil {
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "arguments are not a valid JSON object", toolCallID)}, nil
		}
	}

	normalizedArgs, normErr := normalizeArgs(args)
	if normErr != nil {
		r.countToolCall(true, false)
		return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "failed to normalize arguments", toolCallID)}, nil
	}

	// Validate before the cache lookup and before policy/approval, so the
	// user is never prompted to approve a call that cannot run and a bad
	// call can never be answered from cache.
	if err := registry.ValidateArgs(tool, args); err != nil {
		r.countToolCall(true, false)
		r.noteInvalidArgs()
		return []schema.ChatMessage{r.buildToolErrorMessage(toolName, err.Error(), toolCallID)}, nil
	}

	// Skill load gate: at small (or unknown) context windows every
	// skill.load — including re-fetches of an active skill — prompts the
	// user before loading, so a small model cannot burn its window on
	// unneeded skill bodies. Sits after ValidateArgs (a call that cannot
	// parse never prompts) and before the policy loop, so the copilot-mode
	// Confirm→Allow transform can never auto-approve it. Subagent/swarm
	// runners never gate (role != general); auto mode auto-allows.
	if toolName == "skill.load" && r.role() == RoleGeneral {
		endPolicy := timing.measure(&timing.policyApproval)
		msgs, handled := r.skillLoadGate(ctx, tool, args, argsMap, toolCallID)
		endPolicy()
		if handled {
			return msgs, nil
		}
	}

	// Cacheable read-only cache lookup. The capability/scope check runs FIRST:
	// a cached result must not bypass the current authority, so a read that is
	// no longer admitted is refused instead of served from cache, and a read
	// that now requires confirmation runs the normal approval path rather than
	// being answered from a previous session's grant.
	if tool.Cacheable {
		preCall, callErr := r.policyCall(ctx, callID, toolName, argsMap)
		if callErr != nil {
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, callErr.Error(), toolCallID)}, nil
		}
		endPolicy := timing.measure(&timing.policyApproval)
		_, preEval, preErr := r.Authorizer.Evaluate(ctx, preCall)
		endPolicy()
		if preErr != nil {
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, preErr.Error(), toolCallID)}, nil
		}
		if preEval.Decision == policy.DecisionDeny {
			reason := evaluationReason(preEval)
			event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: toolName, Args: args}, registry.ToolResult{}, registry.ApprovalDenied, fmt.Errorf("denied: %s", reason))
			r.logToolCall(toolCallID, event)
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "denied by policy: "+reason, toolCallID)}, nil
		}
		if preEval.Decision == policy.DecisionAllow {
			if cached, hit := r.State.GetTurnToolResult(toolName, normalizedArgs); hit {
				timing.cacheHit = true
				r.trackerMu.Lock()
				count := r.tracker.record(toolName, string(normalizedArgs), hashToolResult(cached.Content), true)
				r.trackerMu.Unlock()
				logged := cached
				logged.Summary = "(cached) " + logged.Summary
				call := registry.ToolCall{ID: fmt.Sprintf("call_%d", r.Now().UnixNano()), Name: toolName, Args: args}
				event := registry.NewAuditEvent(r.Now(), tool, call, logged, registry.ApprovalNotRequired, nil)
				r.logToolCall(toolCallID, event)
				r.countToolCall(false, true)
				msg := r.buildCachedToolResultMessage(toolName, cached, toolCallID)
				msg.Content += repeatReminder(count, toolName, string(normalizedArgs))
				msg.Content += r.todoNudge()
				return []schema.ChatMessage{msg}, nil
			}
		}
	}

	// Bounded pre_tool_use rewrite loop. The hook runs AFTER policy +
	// user approval so the user is always in control of the original call
	// before any silent rewrite takes effect; a Rewrite value forces the
	// next iteration to re-parse, re-evaluate policy, and re-prompt the
	// user. The loop is hard-bounded at one rewrite to prevent a hostile
	// hook from thrashing the tool budget.
	var approval registry.ApprovalState
	var lastHookOut hooks.Output
	var originalApprovedArgs json.RawMessage
	var toolWasRewritten bool
	var enginePreEvaluated bool
	var engineFeedback string
	var engineReports []hooks.Report
	// One invocation identity per logical tool attempt (the model's tool
	// call). A rewrite or an edit discards the proof and re-evaluates, so it
	// can never ride on the earlier decision.
	invocationID := callID
	var proof *policy.Authorization
	for rewriteCount := 0; ; rewriteCount++ {
		if rewriteCount > 1 {
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "pre_tool_use hook rewrote arguments more than once", toolCallID)}, nil
		}

		var parseErr error
		argsMap, normalizedArgs, parseErr = parseToolArgs(args)
		if parseErr != nil {
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, parseErr.Error(), toolCallID)}, nil
		}

		// Re-validate on every pass: a pre_tool_use hook may rewrite the
		// arguments into any shape after the user approved the original.
		if err := registry.ValidateArgs(tool, args); err != nil {
			r.countToolCall(true, false)
			r.noteInvalidArgs()
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, err.Error(), toolCallID)}, nil
		}

		// Evaluate through the authorizer, which reads the session's live
		// authority. The proof it returns binds the exact facts this
		// iteration settled on, so the launch admits what was evaluated.
		policyCall, callErr := r.policyCall(ctx, invocationID, toolName, argsMap)
		if callErr != nil {
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, callErr.Error(), toolCallID)}, nil
		}
		endPolicy := timing.measure(&timing.policyApproval)
		iterationProof, evaluation, evalErr := r.Authorizer.Evaluate(ctx, policyCall)
		if evalErr != nil {
			endPolicy()
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, evalErr.Error(), toolCallID)}, nil
		}
		proof = iterationProof

		policyResult, err := r.handlePolicyDecision(ctx, tool, toolName, args, argsMap, normalizedArgs, evaluation, proof, invocationID, toolCallID)
		endPolicy()
		if err != nil {
			return nil, err
		}
		if len(policyResult.Messages) > 0 {
			return policyResult.Messages, nil
		}
		args = policyResult.Args
		normalizedArgs = policyResult.NormalizedArgs
		argsMap = policyResult.ArgsMap
		approval = policyResult.Approval
		proof = policyResult.Proof

		// Capture the user-approved args before any hook rewrite so the
		// audit event can record what the user approved vs what was
		// actually executed after a rewrite.
		preHookArgs := args
		endHook := timing.measure(&timing.hooks)
		var rewrittenArgs json.RawMessage
		var hookOut hooks.Output
		var hookErr error
		if r.HookEngine != nil {
			// Evaluate pre_tool_use once after ordinary approval. A rewrite is
			// revalidated through schema, policy, authorizer and admission by
			// the next loop iteration, never by another engine pass.
			if !enginePreEvaluated {
				enginePreEvaluated = true
				report, err := r.enginePreToolUse(ctx, toolName, args)
				engineReports = append(engineReports, report)
				if err != nil {
					hookErr = err
				} else {
					engineFeedback = report.Feedback
					if len(report.Findings) > 0 || len(report.Activity) > 0 || len(report.Rewrite) > 0 || report.Blocked {
						hookOut = hooks.Output{
							Decision:  report.Decision,
							Reason:    firstFindingReason(report),
							Rewrite:   append(json.RawMessage(nil), report.Rewrite...),
							Message:   report.Feedback,
							HookCount: len(report.Findings),
						}
						if hookOut.Decision == hooks.DecisionBlock && hookOut.Reason == "" {
							hookOut.Reason = "blocked by pre_tool_use hook"
						}
						if hookOut.Decision == hooks.DecisionHalt && hookOut.Reason == "" {
							hookOut.Reason = "halted by pre_tool_use hook"
						}
					}
					if len(report.Rewrite) > 0 {
						rewrittenArgs = append(json.RawMessage(nil), report.Rewrite...)
					}
				}
			}
		} else {
			rewrittenArgs, hookOut, hookErr = r.runPreToolUseHook(ctx, toolName, args)
		}
		endHook()
		if hookErr != nil && r.HookEngine != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			// A setup failure is not an execution failure: the default warn
			// policy records a diagnostic and lets the call proceed instead of
			// refusing every tool while the hook engine cannot be built.
			engineReports = append(engineReports, hooks.Report{Findings: []hooks.Finding{{Failure: hookErr.Error()}}})
			warning := "warning: hook setup failed: " + redact.Secrets(hookErr.Error())
			if engineFeedback == "" {
				engineFeedback = warning
			} else {
				engineFeedback += "\n" + warning
			}
			hookErr = nil
		}
		lastHookOut = hookOut
		if hookErr != nil {
			event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: toolName, Args: args}, registry.ToolResult{}, registry.ApprovalDenied, fmt.Errorf("blocked by pre_tool_use hook: %s", hookErr.Error()))
			event.Hooks = hookAuditMetadata(hookOut)
			r.logToolCall(toolCallID, event)
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "blocked by pre_tool_use hook: "+hookErr.Error(), toolCallID)}, nil
		}
		if hookOut.Decision == hooks.DecisionBlock {
			event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: toolName, Args: args}, registry.ToolResult{}, registry.ApprovalDenied, fmt.Errorf("blocked by pre_tool_use hook: %s", hookOut.Reason))
			event.Hooks = hookAuditMetadata(hookOut)
			r.logToolCall(toolCallID, event)
			r.countToolCall(true, false)
			return []schema.ChatMessage{r.buildToolErrorMessage(toolName, "blocked by pre_tool_use hook: "+hookOut.Reason, toolCallID)}, nil
		}
		if hookOut.Decision == hooks.DecisionHalt {
			return nil, fmt.Errorf("halted by pre_tool_use hook: %s", hookOut.Reason)
		}
		if len(hookOut.Rewrite) > 0 {
			originalApprovedArgs = preHookArgs
			toolWasRewritten = true
			args = rewrittenArgs
			continue
		}
		break
	}

	// Admission gate after approval and hooks: a rewrite (or an approval the
	// user granted just before steering was accepted) must not launch under
	// stale intent. The call is still admitted-or-not before any mutation, so
	// an interrupted call is reported as not started rather than as a failure.
	if msgs, stop := r.admitToolCall(ctx, action); stop {
		return msgs, nil
	}

	label := toolName
	if command, ok := argsMap["command"].(string); ok && command != "" {
		label = fmt.Sprintf("%s: %s", toolName, command)
	} else if summary := SummarizeToolArgs(toolName, args); toolName == "agent.await" && summary != "" {
		label = fmt.Sprintf("%s: %s", toolName, summary)
	}
	r.State.SetActivity(session.Activity{Kind: session.ActivityTool, Label: label, StartedAt: r.Now()})
	r.State.SetActiveToolCall(session.ActiveToolCall{
		Name:       toolName,
		Args:       SummarizeToolArgs(toolName, args),
		Path:       firstPatchPathFromArgs(toolName, args),
		StartedAt:  r.Now(),
		StepID:     r.curStep,
		ToolCallID: callID,
	})
	defer r.State.SetActivity(session.Activity{Kind: session.ActivityIdle})
	defer r.State.ClearActiveToolCallID(callID)

	// Admission gate immediately before the mutation/launch. Between the gate
	// above and here the call may have captured a pre-write snapshot, which is
	// the last moment an unadmitted mutation can still be skipped: the
	// snapshot is protection for a write that actually launches, so a call
	// cancelled now leaves no side effect behind either.
	if msgs, stop := r.admitToolCall(ctx, action); stop {
		return msgs, nil
	}

	// Pre-write capture for tools with potential workspace effects. A capture that fails or is
	// SKIPPED now produces a user-visible warning through the shared helper;
	// a session DB row is written only for a capture that PUBLISHED a hash.
	// The tool still runs either way — no continuation, permission, or
	// approval behaviour changes here.
	if tool.NeedsWorkspacePreflight() {
		endSnapshot := timing.measure(&timing.snapshot)
		r.snapshotCapture(ctx, SnapshotPhasePreWrite, changedFilesForTool(toolName, argsMap))
		endSnapshot()
	}

	// The write gate serialises workspace execution across runners, so a
	// call can wait here for an unbounded time. A cancelable gate wakes when
	// this operation is interrupted; a legacy gate cannot, so the runner
	// rechecks admission as soon as it acquires and releases the token rather
	// than launching a call the user already interrupted.
	if tool.NeedsWorkspacePreflight() {
		endGate := timing.measure(&timing.gate)
		release, gateErr := r.acquireToolGate(ctx)
		endGate()
		if gateErr != nil {
			return r.settleSteeringCall(ctx, action, callID, registry.ToolResult{}, false,
				steeringCause(ctx, "", gateErr)), nil
		}
		defer release()
	}

	call := registry.ToolCall{ID: callID, Name: toolName, Args: args}
	start := time.Now()
	// Stamp the execution origin on the handler's context only now: policy,
	// approval and pre_tool_use validation have all passed, so a command this
	// handler launches is genuinely this turn's work. A call rejected before
	// this point must not leave an admission record naming a turn that never
	// dispatched it. The step/`callID` pair is the identity a persisted
	// execution record pairs back to this row.
	handlerCtx := session.WithExecutionOrigin(ctx, r.executionOrigin(r.curStep, callID))
	// Admission at the launch boundary. An ordinary tool takes the owner's
	// admission lease, commits the proof exactly once and releases before the
	// handler runs. A shell/test/sudo tool instead carries the proof into the
	// handler, where the native command service admits the exact attempt at
	// the accepted launch — the one place the process actually starts. A tool
	// that declares OwnsAdmission keeps the same arrangement for a different
	// reason: its mutation target is known only inside the handler, under the
	// exact-root lease, so that handler admits the recomputed effect itself.
	if proof != nil {
		handlerCtx = policy.WithAuthorization(handlerCtx, proof)
	}
	if !isShellTool(toolName) && !tool.OwnsAdmission {
		admission, admErr := r.admitOrdinaryTool(handlerCtx, invocationID, toolName, argsMap, proof)
		if admErr != nil {
			return r.settleAdmissionFailure(ctx, action, admErr), nil
		}
		if commitErr := admission.Commit(); commitErr != nil {
			admission.Release()
			return r.settleAdmissionFailure(ctx, action, commitErr), nil
		}
		admission.Release()
	}
	var todosBefore map[string]bool
	if toolName == "todo.write" && r.State != nil {
		todosBefore = completedTodos(r.State.Todos())
	}
	endHandler := timing.measure(&timing.handler)
	result, execErr := tool.Handler(handlerCtx, call)
	endHandler()
	timing.handlerError = execErr != nil
	// Record the settled invocation before either result branch can discard
	// partial evidence. Refusals and cache hits return above and never reach
	// the handler, so they are not executions.
	r.observeEvidence(r.observationFor(ctx, toolName, args, argsMap, result, execErr, start))
	var postFeedback string
	var hookChangedWork bool
	if r.HookEngine != nil {
		postFeedback, hookChangedWork = r.emitPostToolUse(ctx, toolName, args, result, execErr, start)
	} else {
		r.drainHookNotes()
	}
	engineAudit := engineHookAudit(engineReports...)
	combinedFeedback := engineFeedback
	if postFeedback != "" {
		if combinedFeedback != "" {
			combinedFeedback += "\n"
		}
		combinedFeedback += postFeedback
	}

	if len(result.FilesChanged) > 0 {
		r.noteProgressChange()
	}
	if todosBefore != nil && r.State != nil && todoMovedToCompleted(todosBefore, r.State.Todos()) {
		r.noteProgressChange()
	}
	if execErr != nil {
		// Steering that interrupted an admitted call is not a tool failure:
		// the call genuinely started, so its partial result is preserved as
		// evidence and settled as an interrupted call. It never enters the
		// failed-repeat ladder (an intentional interruption is not a model
		// mistake to coach) and never counts as a tool error.
		if steeringStopped(ctx, execErr) {
			return r.settleSteeringCall(ctx, action, callID, result, true,
				steeringCause(ctx, steeringStateFor(true, result), execErr)), nil
		}
		// The handler failed, but it may still have returned a partial result:
		// a command that started and then failed has real output, an actual
		// exit code and possibly a stop cause, and discarding them left the
		// transcript with an empty failure row and the model with nothing to
		// reason about. Audit the partial result and carry its evidence into
		// the model-facing error.
		event := registry.NewAuditEvent(r.Now(), tool, call, result, approval, execErr)
		event.Duration = time.Since(start)
		event.Hooks = hookAuditMetadata(lastHookOut)
		event.Hooks = append(event.Hooks, engineAudit...)
		event.OriginalArgs = originalApprovedArgs
		event.Rewritten = toolWasRewritten
		r.logToolCall(callID, event)
		r.trackerMu.Lock()
		count := r.tracker.record(toolName, string(normalizedArgs), hashToolResult(execErr.Error()), false)
		tier := r.tracker.failedRepeatTier(toolName, string(normalizedArgs))
		streak := r.tracker.failedStreak(toolName, string(normalizedArgs))
		if tier >= failedRepeatStall {
			// Arm the failure-path hard stall so checkStall breaks the loop
			// instead of waiting for the much slower success-side ladder.
			r.tracker.noteFailedRepeatStall()
		}
		r.trackerMu.Unlock()
		r.noteFailedRepeatTelemetry(tier, streak)
		r.countToolCall(true, false)
		msg := r.buildToolErrorResultMessage(toolName, result, execErr, toolCallID)
		// repeatReminder tells the model the repeated call produced IDENTICAL
		// OUTPUT. On the failure path that is precisely what is NOT true of the
		// spiral this ladder exists to catch: the args repeat while the error
		// text differs every attempt. Asserting identical output beside a
		// failure-streak line would contradict it, so from the nudge threshold
		// up the failure ladder owns the coaching text.
		//
		// The success-side ladder is untouched: a call that keeps SUCCEEDING
		// with identical output never enters this branch and still gets every
		// reminder.
		if tier < failedRepeatNudge {
			msg.Content += repeatReminder(count, toolName, string(normalizedArgs))
		}
		if tier >= failedRepeatNudge {
			msg.Content += fmt.Sprintf("\n\nthis identical call already failed %d times; re-read the target and retry with exact bytes from disk.", streak)
		}
		msg.Content += r.todoNudge()
		// Forced retry correction (tier 3+): on the third identical-args
		// write-tool failure, stop coaching and name the exact bytes to
		// re-read. Purely additive diagnostic text — it never changes control
		// flow, the returned messages, or the error.
		if (toolName == "file.write_patch" || toolName == "file.edit") && tier >= failedRepeatInject {
			msg.Content += failedPatchTargetHint(r, toolName, args, execErr)
		}
		// A write tool refused for an unread file gets its own directive. The
		// tool's error already names the read; this states it as the next call,
		// because a model that re-sends the same edit instead of reading is the
		// loop this costs one line of context to break.
		msg.Content += neverReadEditHint(toolName, args, execErr, tier)
		msg.Content = attachHookFeedback(msg.Content, combinedFeedback)
		return []schema.ChatMessage{msg}, nil
	}

	// Record referenced paths only on success: a denied, hook-blocked, or
	// failed read never actually surfaced content to the agent, so it must
	// not count toward the mid-turn semantic re-query threshold (AI-10).
	if r.semTracker != nil {
		r.semTracker.note(referencedPathsForTool(toolName, argsMap))
	}

	// The call completed. Intent that arrives immediately afterwards does not
	// rewrite that: the work is done and its result is truthful, so it settles
	// as completed and the interruption is reported beside it rather than
	// instead of it.
	r.recordSteeringOutcomes(ctx, callID, toolCallOutcomes(action, result, "completed"))

	summarized := SummarizeToolResult(toolName, result, 0) // per-tool line limits only; 0 keeps the default char cap out of play here
	summarized = spillToolResult(r.State.WorkingDir, toolName, summarized, r.toolResultChars())
	// A tool that mutated anything invalidates every cached read: serving
	// pre-write content as current is worse than paying for the re-read.
	// Deliberately blunt — path-scoped invalidation can come later.
	if tool.Risk != registry.RiskReadOnly || hookChangedWork {
		r.State.ClearToolCache()
		if r.CacheInvalidator != nil {
			r.CacheInvalidator()
		}
	}
	if tool.Cacheable && !hookChangedWork {
		r.State.SetTurnToolResult(toolName, normalizedArgs, summarized)
	}
	event := registry.NewAuditEvent(r.Now(), tool, call, summarized, approval, nil)
	event.Duration = time.Since(start)
	event.Hooks = hookAuditMetadata(lastHookOut)
	event.Hooks = append(event.Hooks, engineAudit...)
	event.OriginalArgs = originalApprovedArgs
	event.Rewritten = toolWasRewritten
	r.logToolCall(callID, event)

	// A successful todo.write is the list being maintained: restart the stale
	// clock so the nudge does not fire on the very next call.
	if toolName == "todo.write" {
		r.noteTodoWrite()
	}

	msg := r.buildToolResultMessage(toolName, summarized, toolCallID)
	r.trackerMu.Lock()
	count := r.tracker.record(toolName, string(normalizedArgs), hashToolResult(summarized.Content), true)
	r.trackerMu.Unlock()
	msg.Content += repeatReminder(count, toolName, string(normalizedArgs))
	msg.Content += r.todoNudge()
	msg.Content = attachHookFeedback(msg.Content, combinedFeedback)
	r.countToolCall(false, false)
	return []schema.ChatMessage{msg}, nil
}

func (r *Runner) buildToolResultMessage(name string, result registry.ToolResult, toolCallID string) schema.ChatMessage {
	// This is the one place this run's tool results become wire messages, so
	// it is also where the images it surfaced are retained for the parent's
	// report (see TakeToolImages).
	r.noteToolImages(result.Images)
	toolCallID = wireCallID(toolCallID)
	if toolCallID != "" {
		return BuildNativeToolResultMessage(name, result, toolCallID)
	}
	return BuildToolResultMessage(name, result)
}

func (r *Runner) buildCachedToolResultMessage(name string, result registry.ToolResult, toolCallID string) schema.ChatMessage {
	toolCallID = wireCallID(toolCallID)
	if toolCallID != "" {
		return BuildCachedNativeToolResultMessage(name, result, toolCallID)
	}
	return BuildCachedToolResultMessage(name, result)
}

func (r *Runner) buildToolErrorMessage(name, reason, toolCallID string) schema.ChatMessage {
	toolCallID = wireCallID(toolCallID)
	if toolCallID != "" {
		return BuildNativeToolErrorMessage(name, reason, toolCallID)
	}
	return BuildToolErrorMessage(name, reason)
}

// buildToolErrorResultMessage builds the model-facing failure message for a
// tool whose handler returned BOTH a partial result and an error. The reason
// is the handler's error; the partial result's evidence is appended so the
// model sees what actually happened — the output a command produced before it
// failed, its real exit code, its stop cause and sandbox limits — instead of an
// error string alone. A handler that returned nothing keeps the plain error
// message, so nothing changes for the ordinary failure path.
func (r *Runner) buildToolErrorResultMessage(name string, result registry.ToolResult, err error, toolCallID string) schema.ChatMessage {
	reason := err.Error()
	if evidence := partialResultEvidence(result); evidence != "" {
		reason += "\n\n" + evidence
	}
	return r.buildToolErrorMessage(name, reason, toolCallID)
}

// partialResultEvidence renders the evidence a failed tool handler still
// produced. Empty when the handler returned nothing worth reporting, which is
// the common case for a rejection that never started any work.
func partialResultEvidence(result registry.ToolResult) string {
	var b strings.Builder
	if summary := strings.TrimSpace(result.Summary); summary != "" {
		fmt.Fprintf(&b, "partial result: %s", summary)
	}
	if content := strings.TrimSpace(result.Content); content != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(content)
	}
	if result.CommandExitCode != nil {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "exit code: %d", *result.CommandExitCode)
	}
	if reason := strings.TrimSpace(result.Sandbox.KilledReason); reason != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "stop/kill evidence: %s", reason)
	}
	if result.Error != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "tool error field: %s", result.Error)
	}
	return b.String()
}

// normalizeToolName resolves truncated provider tool names (e.g. "read"
// for "file.read") to their fully-qualified registered name. If the name
// is already registered, it passes through unchanged. If the name is not
// registered but exactly one registered tool ends with "."+name, that
// tool's full name is returned. Otherwise the original name is returned
// unchanged (the caller will produce an "unknown tool" error).
func normalizeToolName(reg *registry.Registry, name string) string {
	if reg == nil {
		return name
	}
	if _, ok := reg.Lookup(name); ok {
		return name
	}
	// The tool schema advertised to the model uses toolNameToAlias's dotless
	// alias (see chat.go buildToolDefinitions), so a well-behaved provider
	// echoes the alias back verbatim — reverse it before falling back to the
	// truncated-name heuristic below.
	if canonical, ok := toolAliasMap(reg.List())[name]; ok {
		return canonical
	}
	suffix := "." + name
	var match string
	count := 0
	for _, tool := range reg.List() {
		if strings.HasSuffix(tool.Name, suffix) {
			match = tool.Name
			count++
		}
	}
	if count == 1 {
		return match
	}
	return name
}

// actionForCall converts a native tool call into the action shape the
// executor works in.
func actionForCall(call schema.ToolCall) ModelAction {
	return ModelAction{Type: ActionToolCall, Tool: call.Name, Args: call.Args, ToolCallID: call.ID}
}

// unlaunchedCallResult settles one call whose dispatch never produced a result.
// Steering settles it as not started (nothing was validated, prompted or
// launched), with one audit entry and one outcome; any other dispatch error —
// a full-turn cancel, a hook halt, a policy error — keeps the existing failure
// text, so a real error is never relabelled as a user interruption.
func (r *Runner) unlaunchedCallResult(ctx context.Context, action ModelAction, cause error) []schema.ChatMessage {
	if cause == nil {
		cause = ctx.Err()
	}
	if cause == nil {
		cause = errors.New("the call was not dispatched")
	}
	if steeringStopped(ctx, cause) {
		return r.settleSteeringCall(ctx, action, "", registry.ToolResult{}, false, steeringCause(ctx, "", cause))
	}
	return []schema.ChatMessage{r.toolCallOutcomeMessage(schema.ToolCall{ID: action.ToolCallID, Name: actionToolName(action)}, cause)}
}

// settleDispatch converts one call's dispatch outcome into its settled slot
// messages. A call the executor settled itself (steering mid-flight) passes its
// messages through unchanged; a call whose dispatch returned an error with no
// result is settled here so its slot is never left empty.
func (r *Runner) settleDispatch(ctx context.Context, action ModelAction, msgs []schema.ChatMessage, err error) []schema.ChatMessage {
	if err == nil || len(msgs) > 0 {
		return msgs
	}
	return r.unlaunchedCallResult(ctx, action, err)
}

func (r *Runner) executeNativeToolCalls(ctx context.Context, calls []schema.ToolCall) ([]schema.ChatMessage, error) {
	r.trackerMu.Lock()
	r.invalidArgsThisRound = 0
	r.trackerMu.Unlock()

	// One ordered result slot per declared call. Every path below fills its
	// slot — including a call the interruption skipped — so an interrupted batch
	// still returns exactly one settled message per tool_call, in declared
	// order. That pairing is what the provider requires of the next request; a
	// batch that dropped its unlaunched calls would leave dangling tool_calls.
	slots := make([][]schema.ChatMessage, len(calls))

	// agent.run calls are dispatched concurrently when a batch contains
	// consecutive runs. ask_user / question.ask stay sequential because
	// they share single-session state slots. Non-agent-run tools run
	// sequentially in their natural order.
	type runSlot struct {
		idx  int
		call schema.ToolCall
	}
	var runBatch []runSlot
	flushRunBatch := func() {
		if len(runBatch) == 0 {
			return
		}
		if len(runBatch) == 1 {
			slot := runBatch[0]
			action := actionForCall(slot.call)
			resultMsgs, err := r.executeToolCall(ctx, action)
			slots[slot.idx] = r.settleDispatch(ctx, action, resultMsgs, err)
			runBatch = runBatch[:0]
			return
		}
		batch := append([]runSlot(nil), runBatch...)
		runBatch = runBatch[:0]
		// Only a command-capable hook engine needs serial batches: native
		// built-ins never launch commands and keep parallel dispatch.
		if r.hookBatchNeedsSerial(ctx) {
			for _, slot := range batch {
				action := actionForCall(slot.call)
				if msgs, stop := r.admitToolCall(ctx, action); stop {
					slots[slot.idx] = msgs
					continue
				}
				if cerr := ctx.Err(); cerr != nil && !steeringStopped(ctx, cerr) {
					slots[slot.idx] = r.unlaunchedCallResult(ctx, action, cerr)
					continue
				}
				resultMsgs, err := r.executeToolCall(ctx, action)
				slots[slot.idx] = r.settleDispatch(ctx, action, resultMsgs, err)
			}
			return
		}
		results := make([][]schema.ChatMessage, len(batch))
		errs := make([]error, len(batch))
		var wg sync.WaitGroup
		wg.Add(len(batch))
		for i, slot := range batch {
			i, slot := i, slot
			// A dispatch that never got to start (steering accepted between the
			// batch decision and this goroutine) is settled in place rather than
			// spawning work the user already interrupted.
			if msgs, stop := r.admitToolCall(ctx, actionForCall(slot.call)); stop {
				results[i] = msgs
				wg.Done()
				continue
			}
			go func() {
				defer wg.Done()
				results[i], errs[i] = r.executeToolCall(ctx, actionForCall(slot.call))
			}()
		}
		wg.Wait()
		// One call failing must not discard its siblings' results: every call
		// in the batch gets exactly one settled message, so the tool-call/result
		// pairing stays valid no matter which call was interrupted. Children a
		// sibling already dispatched keep their handles — the interruption
		// cancels this batch's waits, never an independent child.
		for i, slot := range batch {
			slots[slot.idx] = r.settleDispatch(ctx, actionForCall(slot.call), results[i], errs[i])
		}
	}

	for i, call := range calls {
		call.Name = normalizeToolName(r.Registry, call.Name)
		// A cancelled turn (Esc) launches nothing further. Once the context is
		// done the remaining slots are settled here, without invoking a
		// handler, so a synchronous tool (file.write, a shell command) cannot
		// run on a context the user has already stopped. They are all settled,
		// not dropped: the provider rejects a request whose assistant message
		// lists tool_calls without one result per call.
		if cerr := ctx.Err(); cerr != nil && !steeringStopped(ctx, cerr) {
			for _, pending := range runBatch {
				slots[pending.idx] = r.unlaunchedCallResult(ctx, actionForCall(pending.call), cerr)
			}
			runBatch = runBatch[:0]
			for j := i; j < len(calls); j++ {
				rest := calls[j]
				rest.Name = normalizeToolName(r.Registry, rest.Name)
				slots[j] = r.unlaunchedCallResult(ctx, actionForCall(rest), cerr)
			}
			break
		}
		action := actionForCall(call)
		if call.Name == "question.ask" {
			flushRunBatch()
			if msgs, stop := r.admitToolCall(ctx, action); stop {
				slots[i] = msgs
				continue
			}
			msg, err := r.executeNativeQuestionAsk(ctx, call)
			if err != nil {
				// A cancelled question is not a failed batch: the call was
				// admitted and then interrupted, so it gets a settled
				// not-completed result and the remaining calls continue.
				slots[i] = r.settleDispatch(ctx, action, nil, err)
				continue
			}
			slots[i] = []schema.ChatMessage{msg}
			continue
		}
		if call.Name == "agent.run" {
			runBatch = append(runBatch, runSlot{idx: i, call: call})
			continue
		}
		flushRunBatch()
		if msgs, stop := r.admitToolCall(ctx, action); stop {
			slots[i] = msgs
			continue
		}
		resultMsgs, err := r.executeToolCall(ctx, action)
		slots[i] = r.settleDispatch(ctx, action, resultMsgs, err)
	}
	flushRunBatch()

	var msgs []schema.ChatMessage
	for _, slotMsgs := range slots {
		msgs = append(msgs, slotMsgs...)
	}
	return msgs, nil
}

// toolCallOutcomeMessage builds the settled result for one tool call whose
// dispatch returned an error, so an interrupted call still has a result that
// pairs with its call. A cancellation that never admitted the call is reported
// as not started; anything else keeps the runner's error text. The message is
// always a tool-role reply for the call's own ID, never a batch-level failure.
func (r *Runner) toolCallOutcomeMessage(call schema.ToolCall, err error) schema.ChatMessage {
	reason := err.Error()
	if errors.Is(err, context.Canceled) {
		reason = "not started: the turn was stopped before this call completed (" + reason + ")"
	}
	return r.buildToolErrorMessage(call.Name, reason, call.ID)
}

// executeNativeQuestionAsk handles the new structured question.ask tool,
// which accepts one or more questions with optional options/multi/other.
func (r *Runner) executeNativeQuestionAsk(ctx context.Context, call schema.ToolCall) (_ schema.ChatMessage, returnedErr error) {
	timing := toolTiming{now: r.Now, started: r.Now(), tool: "question.ask", callID: call.ID}
	defer func() { timing.emit(r.State.Logger(), returnedErr) }()
	if !r.conversational() {
		reason := fmt.Sprintf("%s is not available for the %s role", call.Name, r.role())
		r.rejectedQuestionAsk(call, reason)
		return BuildNativeToolErrorMessage(call.Name, reason, call.ID), nil
	}
	if r.State != nil && r.State.InteractionState().Auto {
		const reason = "question.ask is not available in auto mode; proceed with your best judgment and state the assumption you made"
		r.rejectedQuestionAsk(call, reason)
		return BuildNativeToolErrorMessage(call.Name, reason, call.ID), nil
	}
	// executeNativeToolCalls short-circuits on tool name before the agent
	// path's early validation runs, so question.ask needs an explicit
	// validation here. Use the bespoke validator rather than the generic
	// schema check so a rejected payload comes back with a field path and
	// a valid example the model can copy.
	if err := native.ValidateQuestionAsk(call.Args); err != nil {
		r.countToolCall(true, false)
		r.noteInvalidArgs()
		return BuildNativeToolErrorMessage(call.Name, err.Error(), call.ID), nil
	}
	var payload struct {
		Questions []session.Question `json:"questions"`
	}
	if err := json.Unmarshal(call.Args, &payload); err != nil {
		r.countToolCall(true, false)
		return BuildNativeToolErrorMessage(call.Name, "arguments are not valid JSON", call.ID), nil
	}
	questionStart := time.Now()
	questionFeedback := ""
	var questionReports []hooks.Report
	if r.HookEngine != nil {
		report, preErr := r.enginePreToolUse(ctx, call.Name, call.Args)
		questionReports = append(questionReports, report)
		if preErr != nil {
			if ctx.Err() != nil {
				return schema.ChatMessage{}, ctx.Err()
			}
			questionReports = append(questionReports, hooks.Report{Findings: []hooks.Finding{{Failure: preErr.Error()}}})
			questionFeedback = "warning: hook setup failed: " + redact.Secrets(preErr.Error())
		} else {
			questionFeedback = report.Feedback
		}
		if report.Decision == hooks.DecisionHalt {
			haltErr := fmt.Errorf("halted by pre_tool_use hook: %s", firstFindingReason(report))
			r.emitQuestionAuditCause(call, time.Since(questionStart), questionReports, haltErr)
			return schema.ChatMessage{}, haltErr
		}
		if report.Decision == hooks.DecisionBlock || report.Blocked {
			reason := firstFindingReason(report)
			if reason == "" {
				reason = "blocked by pre_tool_use hook"
			}
			r.countToolCall(true, false)
			r.emitQuestionAuditCause(call, time.Since(questionStart), questionReports, fmt.Errorf("blocked by pre_tool_use hook: %s", reason))
			return BuildNativeToolErrorMessage(call.Name, "blocked by pre_tool_use hook: "+reason, call.ID), nil
		}
		if len(report.Rewrite) > 0 {
			if err := native.ValidateQuestionAsk(report.Rewrite); err != nil {
				r.countToolCall(true, false)
				r.noteInvalidArgs()
				r.emitQuestionAuditCause(call, time.Since(questionStart), questionReports, fmt.Errorf("rewritten arguments rejected: %s", err.Error()))
				msg := BuildNativeToolErrorMessage(call.Name, err.Error(), call.ID)
				msg.Content = attachHookFeedback(msg.Content, questionFeedback)
				return msg, nil
			}
			call.Args = append(json.RawMessage(nil), report.Rewrite...)
			payload.Questions = nil
			if err := json.Unmarshal(call.Args, &payload); err != nil {
				r.countToolCall(true, false)
				r.emitQuestionAuditCause(call, time.Since(questionStart), questionReports, fmt.Errorf("rewritten arguments are not valid JSON"))
				msg := BuildNativeToolErrorMessage(call.Name, "arguments are not valid JSON", call.ID)
				msg.Content = attachHookFeedback(msg.Content, questionFeedback)
				return msg, nil
			}
		}
	}
	emitQuestionPost := func(msg schema.ChatMessage) schema.ChatMessage {
		if r.HookEngine == nil {
			return msg
		}
		feedback, _ := r.emitPostToolUse(ctx, call.Name, call.Args, registry.ToolResult{Summary: msg.Content, Content: msg.Content}, nil, questionStart)
		if questionFeedback != "" {
			if feedback != "" {
				feedback = questionFeedback + "\n" + feedback
			} else {
				feedback = questionFeedback
			}
		}
		msg.Content = attachHookFeedback(msg.Content, feedback)
		return msg
	}
	endQuestions := timing.measure(&timing.questions)
	answers, waitErr := r.requestQuestions(ctx, payload.Questions)
	endQuestions()
	if waitErr != nil {
		if errors.Is(waitErr, interaction.ErrQuestionsDisabled) {
			return BuildNativeToolErrorMessage(call.Name, waitErr.Error(), call.ID), nil
		}
		// A canceled question is settled here rather than returned as a batch
		// failure: the call has a pairing to fill, and the settled result says
		// the question was interrupted instead of presenting a fabricated human
		// answer. A real error (a malformed payload, a policy failure) has
		// already returned above with its own message.
		if steeringStopped(ctx, waitErr) {
			r.countToolCall(false, false)
			return schema.ChatMessage{
				Role:       schema.RoleTool,
				ToolCallID: call.ID,
				Content:    "Question canceled: user steering interrupted the operation before the questions were answered. No answer was given; do not assume one.",
			}, nil
		}
		return schema.ChatMessage{}, waitErr
	}
	r.countToolCall(false, false)
	if r.turnBudget != nil {
		r.turnBudget.overhead++
		r.withStats(func(s *turnStats) { s.m.Iterations = r.turnBudget.total() })
	}
	parts := []string{"User answers:"}
	allUnanswered := true
	for _, a := range answers {
		if a.Answer != session.AnswerUnanswered {
			allUnanswered = false
		}
		parts = append(parts, fmt.Sprintf("- %q: %q", a.Question, a.Answer))
	}
	if allUnanswered {
		r.trackerMu.Lock()
		r.tracker.recordIdle("question.ask declined")
		r.trackerMu.Unlock()
		msg := schema.ChatMessage{Role: schema.RoleTool, ToolCallID: call.ID, Content: "The user declined to answer every question. Proceed with your best judgment."}
		r.emitQuestionAudit(call, time.Since(questionStart), questionReports)
		return emitQuestionPost(msg), nil
	}
	r.emitQuestionAudit(call, time.Since(questionStart), questionReports)
	return emitQuestionPost(schema.ChatMessage{Role: schema.RoleTool, ToolCallID: call.ID, Content: strings.Join(parts, "\n")}), nil
}

func (r *Runner) emitQuestionAudit(call schema.ToolCall, duration time.Duration, reports []hooks.Report) {
	r.emitQuestionAuditCause(call, duration, reports, nil)
}

// emitQuestionAuditCause records one question.ask audit event carrying the
// hook activity and findings. A refused, halted or rejected-rewrite call passes
// the cause so the event reads as a denial rather than a completed answer.
func (r *Runner) emitQuestionAuditCause(call schema.ToolCall, duration time.Duration, reports []hooks.Report, cause error) {
	meta := engineHookAudit(reports...)
	if len(meta) == 0 {
		return
	}
	approval := registry.ApprovalNotRequired
	summary := "question.ask"
	if cause != nil {
		approval = registry.ApprovalDenied
		summary = ""
	}
	event := registry.NewAuditEvent(r.Now(), registry.Tool{}, registry.ToolCall{ID: call.ID, Name: call.Name, Args: call.Args}, registry.ToolResult{Summary: summary}, approval, cause)
	event.Hooks = meta
	event.Duration = duration
	r.logToolCall(call.ID, event)
}

// rejectedQuestionAsk charges a question.ask the runner refused before it ever
// reached the user: the wrong role, or auto mode. Left uncharged, a remote
// route (maxTools == 0) has no ceiling at all — every rejection costs nothing,
// nothing about the turn advances, and a model that keeps re-emitting the same
// call loops forever. The rejection is bookkeeping, not work, so it is counted
// as an invalid call (which the loop reclassifies as overhead when it is the
// whole batch) and recorded as a FAILED call so the stall detector sees the
// repeat rather than a run of idle ones.
func (r *Runner) rejectedQuestionAsk(call schema.ToolCall, reason string) {
	r.countToolCall(true, false)
	r.noteInvalidArgs()
	args := string(call.Args)
	if normalized, err := normalizeArgs(call.Args); err == nil {
		args = string(normalized)
	}
	r.trackerMu.Lock()
	r.tracker.record(call.Name, args, hashToolResult(reason), false)
	r.trackerMu.Unlock()
}

func (r *Runner) allReadOnly(actions []ModelAction) error {
	var rejected []string
	for _, a := range actions {
		if a.Type != ActionToolCall {
			return fmt.Errorf("action type %q in actions array is not a tool_call", a.Type)
		}
		tool, ok := r.Registry.Lookup(a.Tool)
		if !ok {
			return fmt.Errorf("unknown tool %q in actions array", a.Tool)
		}
		if tool.Risk != registry.RiskReadOnly {
			rejected = append(rejected, fmt.Sprintf("%s (risk=%s)", a.Tool, tool.Risk))
		}
	}
	if len(rejected) > 0 {
		return fmt.Errorf("actions array accepts read-only tools only; rejected: %s. Read-only tools: %s",
			strings.Join(rejected, ", "), strings.Join(r.Registry.ReadOnlyNames(), ", "))
	}
	return nil
}

// requiresSerialTool is the deny list of tools that share a single
// process-wide slot (today: State.PendingQuestion, State.PendingSkillGate,
// and State.PendingApproval). They must never run concurrently inside
// executeActions, or two calls will clobber each other and leak the inner
// ResponseChan. They are still admitted by allReadOnly; executeActions is
// responsible for ordering them.
//
// If future question tool aliases are added (for example a renamed
// "question.ask.v2"), every spelling must be added to this switch.
// Adding a new alias without listing it here will reintroduce the
// parallel-batch race on the single PendingQuestion slot.
func requiresSerialTool(name string) bool {
	switch name {
	case "question.ask", "skill.load", "mode.request":
		return true
	}
	return false
}

// batchUnsafeReadOnlyTools are read-only tools that must not be advertised
// as valid actions[] entries even though allReadOnly admits them: they
// mutate session state that a sibling call in the same batch may be
// reading. requiresSerialTool names are excluded separately.
var batchUnsafeReadOnlyTools = map[string]bool{
	"tools.select": true,
}

// batchSafeReadOnlyNames returns the sorted names of read-only tools that
// are safe to run concurrently inside an actions[] batch. It is the list
// the system prompt advertises, so it must never name a tool that
// executeActions would serialise or that would race on shared state.
func batchSafeReadOnlyNames(tools []registry.Tool) []string {
	internal := make(map[string]bool)
	for _, t := range tools {
		if t.Internal {
			internal[t.Name] = true
		}
	}
	all := registry.ReadOnlyNames(tools)
	safe := make([]string, 0, len(all))
	for _, name := range all {
		if internal[name] || requiresSerialTool(name) || batchUnsafeReadOnlyTools[name] {
			continue
		}
		safe = append(safe, name)
	}
	return safe
}

func (r *Runner) executeActions(ctx context.Context, actions []ModelAction) ([]schema.ChatMessage, error) {
	results := make([][]schema.ChatMessage, len(actions))

	// Phase 1: run any question.ask / ask_user calls one at a time so they
	// can't race on the single PendingQuestion slot. If one errors we still
	// execute the remaining serial tools and substitute an error message
	// for the failed slot so the model sees one Tool message per call.
	var parallelIdx []int
	for i, a := range actions {
		if !requiresSerialTool(a.Tool) {
			parallelIdx = append(parallelIdx, i)
			continue
		}
		// Intent is checked before every serial launch: once steering owns this
		// operation, the serial calls that have not started are skipped (and
		// their slots filled) rather than launched under stale intent.
		if msgs, stop := r.admitToolCall(ctx, a); stop {
			results[i] = msgs
			continue
		}
		// A cancelled turn launches nothing further: the slot is settled
		// without invoking the handler. Steering settles through
		// admitToolCall above and keeps the operation's own evidence.
		if cerr := ctx.Err(); cerr != nil && !steeringStopped(ctx, cerr) {
			results[i] = r.unlaunchedCallResult(ctx, a, cerr)
			continue
		}
		msgs, err := r.executeToolCall(ctx, a)
		if err != nil {
			// A serial tool that was interrupted still gets a settled result for
			// its own call ID, and the remaining serial tools keep running
			// rather than being dropped with the failure.
			results[i] = r.settleDispatch(ctx, a, msgs, err)
			continue
		}
		results[i] = msgs
	}

	// Phase 2: run the remaining read-only tools concurrently as before.
	// Tool errors are recorded as error messages in the appropriate results
	// slot so every tool call produces exactly one result batch.
	if len(parallelIdx) > 0 {
		serial := r.hookBatchNeedsSerial(ctx)
		var wg sync.WaitGroup
		sem := make(chan struct{}, r.MaxParallelActions)
		for _, idx := range parallelIdx {
			act := actions[idx]
			if msgs, stop := r.admitToolCall(ctx, act); stop {
				results[idx] = msgs
				continue
			}
			// A cancelled turn launches nothing further, exactly as the serial
			// phase does: the slot is settled rather than dispatched.
			if cerr := ctx.Err(); cerr != nil && !steeringStopped(ctx, cerr) {
				results[idx] = r.unlaunchedCallResult(ctx, act, cerr)
				continue
			}
			if serial {
				// A command-capable hook engine serializes this batch so
				// external hook side-effect accounting never races; a
				// native-only engine keeps the parallel path below.
				msgs, err := r.executeToolCall(ctx, act)
				if err != nil {
					results[idx] = r.settleDispatch(ctx, act, msgs, err)
				} else {
					results[idx] = msgs
				}
				continue
			}
			// The semaphore wait is itself cancelable: a worker that would
			// otherwise park here until a slot frees must wake when the
			// operation is interrupted, and it must not launch after acquiring
			// a slot the interruption already invalidated.
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[idx] = r.unlaunchedCallResult(ctx, act, session.CheckSteering(ctx))
				continue
			}
			if msgs, stop := r.admitToolCall(ctx, act); stop {
				<-sem
				results[idx] = msgs
				continue
			}
			// A slot can free at the same instant the turn is cancelled, and
			// select picks randomly among ready cases — so the cancellation is
			// re-checked here, after the slot is held, before the handler runs.
			if cerr := ctx.Err(); cerr != nil && !steeringStopped(ctx, cerr) {
				<-sem
				results[idx] = r.unlaunchedCallResult(ctx, act, cerr)
				continue
			}
			wg.Add(1)
			go func(i int, act ModelAction) {
				defer wg.Done()
				defer func() { <-sem }()
				msgs, err := r.executeToolCall(ctx, act)
				if err != nil {
					// Interruption is per call, never per batch: a sibling that
					// already ran keeps its results and a cancelled one still has
					// a settled outcome to pair with its call.
					results[i] = r.settleDispatch(ctx, act, msgs, err)
					return
				}
				results[i] = msgs
			}(idx, act)
		}
		wg.Wait()
	}

	var flat []schema.ChatMessage
	for _, msgs := range results {
		flat = append(flat, msgs...)
	}
	return flat, nil
}

// logToolCall stamps the current turn's provider finish reason onto the event
// and records it. Every audit event the runner emits goes through here: the
// events are built at seven sites, and a stamp applied at each of them is a
// stamp that will be forgotten at the eighth.
func (r *Runner) logToolCall(toolCallID string, event registry.AuditEvent) {
	if event.FinishReason == "" {
		event.FinishReason = r.getTurnFinishReason()
	}
	// Who asked for the call and in which step; without them the transcript
	// can only guess ownership from timestamp adjacency.
	if event.StepID == 0 {
		event.StepID = r.curStep
	}
	if event.ToolCallID == "" {
		event.ToolCallID = toolCallID
	}
	if event.AgentRole == "" {
		event.AgentRole = r.actorRole()
	}
	if event.Model == "" {
		event.Model = r.curModel
	}
	r.State.LogToolCall(event)
}

// skillLoadGate implements the skill-load gate for one skill.load call.
// Returns (messages, true) when the gate fully handled the call (sticky
// deny, cancelled prompt, or a deny chosen in the prompt); (nil, false)
// means proceed with normal dispatch. The prompt path serializes on
// approvalMu because State.PendingSkillGate is a single slot, exactly like
// requestApproval serializes on State.PendingApproval.
func (r *Runner) skillLoadGate(ctx context.Context, tool registry.Tool, args json.RawMessage, argsMap map[string]interface{}, toolCallID string) ([]schema.ChatMessage, bool) {
	threshold := r.State.Config.Skills.LoadGateThresholdTokens
	if threshold <= 0 {
		return nil, false
	}
	name, _ := argsMap["name"].(string)
	if name == "" {
		return nil, false // unparseable name: the loader's own error path handles it
	}
	if r.SkillIndex != nil {
		if _, ok := r.SkillIndex.Load(name); !ok {
			return nil, false // unknown skill: the loader's "unknown skill" error is more useful than a prompt
		}
	}
	_, window := r.State.TurnUsage()
	switch r.State.SkillGateApplies(name, threshold, window) {
	case session.SkillGateProceed:
		return nil, false
	case session.SkillGateDenied:
		r.State.SkillGateRecordDeny(name)
		return r.skillGateDenyMessages(name, args, toolCallID), true
	}
	if r.State != nil && r.State.InteractionState().Mode == interaction.ModeAct {
		r.State.SkillGateRecordAllow(name, false)
		return nil, false
	}
	r.approvalMu.Lock()
	choice, waitErr := r.requestSkillGate(ctx, name)
	r.approvalMu.Unlock()
	if waitErr != nil {
		// Steering outranks the ordinary denial and Unanswered handling below:
		// the call is settled as interrupted, records NO sticky skill denial and
		// does not present a prompt cancellation as a user decision.
		if steeringStopped(ctx, waitErr) {
			return r.settleSteeringCall(ctx, ModelAction{Type: ActionToolCall, Tool: "skill.load", Args: args, ToolCallID: toolCallID},
				toolCallID, registry.ToolResult{}, false, steeringCause(ctx, "", waitErr)), true
		}
		return []schema.ChatMessage{r.buildToolErrorMessage("skill.load", "skill load was not approved (prompt cancelled)", toolCallID)}, true
	}
	switch choice {
	case session.SkillGateAllowOnce:
		if err := session.CheckSteering(ctx); steeringStopped(ctx, err) {
			// Approved, but the operation was interrupted between the grant and
			// the load: recheck admission so an approval cannot launch a load
			// under stale intent.
			return r.settleSteeringCall(ctx, ModelAction{Type: ActionToolCall, Tool: "skill.load", Args: args, ToolCallID: toolCallID},
				toolCallID, registry.ToolResult{}, false, steeringCause(ctx, "", err)), true
		}
		return nil, false
	case session.SkillGateAllowSkill:
		r.State.SkillGateRecordAllow(name, false)
		return nil, false
	case session.SkillGateAllowAll:
		r.State.SkillGateRecordAllow(name, true)
		return nil, false
	default:
		if ctx.Err() != nil {
			// A shutdown-sent deny is a cancellation, not a user decision:
			// record nothing (a cancelled prompt is not a deny).
			return []schema.ChatMessage{r.buildToolErrorMessage("skill.load", "skill load was not approved (prompt cancelled)", toolCallID)}, true
		}
		r.State.SkillGateRecordDeny(name)
		return r.skillGateDenyMessages(name, args, toolCallID), true
	}
}

// skillGateDenyMessages builds the model-facing denial: the audit event
// (with the call's args and the refused skill's name, so the audit log
// can distinguish which load was denied), the tool-call counter, and the
// guidance message verbatim from the spec.
func (r *Runner) skillGateDenyMessages(name string, args json.RawMessage, toolCallID string) []schema.ChatMessage {
	tool, _ := r.Registry.Lookup("skill.load")
	event := registry.NewAuditEvent(r.Now(), tool, registry.ToolCall{Name: "skill.load", Args: args}, registry.ToolResult{}, registry.ApprovalDenied, fmt.Errorf("denied by skill load gate: %s", name))
	r.logToolCall(toolCallID, event)
	r.countToolCall(true, false)
	return []schema.ChatMessage{r.buildToolErrorMessage("skill.load",
		fmt.Sprintf("Skill load denied: you do not need the skill %q at this point. You may attempt to load it again later if the situation changes.", name),
		toolCallID)}
}
