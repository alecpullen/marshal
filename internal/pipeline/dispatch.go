package pipeline

import (
	"context"
	"fmt"

	"marshal/internal/agent"
	"marshal/internal/agent/swarm"
	"marshal/internal/app/session"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/registry"
)

// Dispatcher builds and runs one subagent per call. Every subagent is
// fresh: it inherits no conversation history, only the prompt it is given.
type Dispatcher struct {
	Factory swarm.RunnerFactory
	// State, when non-nil, is the parent session that receives a subagent
	// summary card per dispatched role runner. The card is registered only
	// when the factory-built runner runs on its own child session (runner.
	// State != State); a runner sharing the parent session logs to the
	// parent transcript directly and needs no card.
	State *session.State
	// OnTokens, when non-nil, receives each subagent's total token usage.
	OnTokens func(int)

	// ExecCtx, when non-zero, carries the worktree and artifact root that
	// child registries must be bound to. When zero, the dispatcher falls
	// back to the parent session's workspace (legacy behavior, pre-isolation).
	ExecCtx ExecutionContext

	// RegistryFactory, when non-nil, builds a fresh registry bound to the
	// execution context for each dispatch. When nil, the factory-built
	// runner uses the parent registry (legacy).
	RegistryFactory RegistryFactory

	// RegistryView, when non-nil, wraps the registry RegistryFactory built.
	// The factory knows only the scope; some restrictions belong to the
	// role's route instead (a custom agent's tool_denylist, a non-vision
	// model's image.view denial). Without this hook assigning the factory's
	// registry to the runner would silently drop them, because the runner's
	// registry is replaced wholesale.
	RegistryView func(role agent.AgentRole, scope swarm.RegistryScope, reg *registry.Registry) *registry.Registry

	// FallbackAllowedFiles, when non-empty, narrows the next implementer
	// dispatch to ScopeFallback and restricts the child registry's
	// file-write tools to these paths. Set by the controller immediately
	// before dispatching a marshal.agent fallback; cleared afterwards.
	// An empty value preserves the legacy ScopeFull behavior.
	FallbackAllowedFiles []string

	// exec is the seam tests replace. When nil, runExec is used.
	exec func(ctx context.Context, role agent.AgentRole, scope swarm.RegistryScope, prompt string) (string, error)
}

func (d Dispatcher) run(ctx context.Context, role agent.AgentRole, scope swarm.RegistryScope, label, prompt string) (string, error) {
	if d.exec != nil {
		return d.exec(ctx, role, scope, prompt)
	}
	return d.runExec(ctx, role, scope, label, prompt)
}

// runExec builds a role-bound runner and runs one task on it.
func (d Dispatcher) runExec(ctx context.Context, role agent.AgentRole, scope swarm.RegistryScope, label, prompt string) (string, error) {
	if d.Factory == nil {
		return "", fmt.Errorf("pipeline dispatch: no runner factory")
	}
	runner, err := d.Factory(role, scope)
	if err != nil {
		return "", fmt.Errorf("pipeline dispatch: build %s runner: %w", role, err)
	}
	// Bind the actor to the dispatch's execution workspace before anything
	// reads its authority: the registry factory and the native tools it
	// registers close over the same root, and an admission made by this
	// actor must claim the worktree rather than the parent's project root.
	// The binding is isolated — a dispatcher's root, not one this session
	// chose — so a dispatch worktree that vanishes fails the child loudly
	// instead of recovering it to the launch directory and writing there.
	// A runner that streams into the parent session (swarm-style) is left
	// alone — its workspace IS the parent's, and retargeting it here would
	// move the owner.
	if runner.State != nil && runner.State != d.State && d.ExecCtx.WorkspaceRoot != "" {
		runner.State.BindIsolatedWorkspace(d.ExecCtx.WorkspaceRoot)
	}
	// When an execution context and registry factory are wired, bind the
	// runner to a fresh registry scoped to the worktree and artifact root
	// rather than the parent session's project root. Otherwise fall back to
	// the factory-built runner's parent registry (legacy, pre-isolation).
	if d.RegistryFactory != nil && d.ExecCtx.WorkspaceRoot != "" {
		regScope := pipelineScope(scope)
		reg, err := d.RegistryFactory(d.ExecCtx, regScope, runner.State)
		if err != nil {
			return "", fmt.Errorf("pipeline dispatch: build %s registry: %w", role, err)
		}
		runner.Registry = reg
		// The factory knows the scope but not the role's route, so the
		// per-route restrictions are re-applied here. Assigning the
		// factory's registry wholesale would otherwise drop a custom
		// agent's tool_denylist and the image.view denial on a model that
		// cannot see images.
		if d.RegistryView != nil {
			runner.Registry = d.RegistryView(role, scope, runner.Registry)
		}
		// A policy engine bound to the previous registry resolves risk and
		// approval against tools this dispatch no longer has — or worse,
		// against tools the scope view removed. Rebind it to the registry the
		// runner will actually dispatch on so the two never diverge.
		if runner.Policy != nil {
			runner.Policy.WithRegistry(runner.Registry)
		}
	}
	if d.OnTokens != nil {
		runner.UsageObserver = func(u schema.TokenUsage) {
			// Providers differ in which field they populate: some report only
			// the split, others only the total. Falling back to the sum keeps
			// a reporting provider from silently charging zero usage and
			// letting the run sail past its budget.
			n := u.TotalTokens
			if n == 0 {
				n = u.PromptTokens + u.CompletionTokens
			}
			d.OnTokens(n)
		}
	}
	// Register a summary card on the parent session only when the runner
	// streams into its own child session; a shared-session runner already
	// logs to the parent transcript directly.
	registered := d.State != nil && runner.State != nil && runner.State != d.State
	var view session.SubagentView
	if registered {
		if label == "" {
			label = truncateForError(prompt)
		}
		meta := session.SubagentMeta{
			Role: role,
		}
		if runner.Model != "" {
			meta.Model = runner.Model
		}
		if runner.Provider != nil {
			meta.Provider = runner.Provider.Name()
		}
		view = d.State.RegisterSubagentWithMeta(fmt.Sprintf("%s · %s", role, label), runner.State, meta)
	}
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if registered {
		d.State.SetSubagentCancel(view.ID, cancel)
		// A child runner that panics unwinds past every FinishSubagent call
		// below, leaving the parent's card spinning on a subagent that is no
		// longer running. Settle it here, before the panic is re-raised, so
		// the card reflects the crash. Every non-panic return below finishes
		// the card itself.
		defer func() {
			if r := recover(); r != nil {
				d.State.FinishSubagent(view.ID, "", fmt.Errorf("pipeline dispatch: %s panicked: %v", role, r))
				panic(r)
			}
		}()
	}
	task, err := runner.RunTask(childCtx, prompt)
	if err != nil {
		if registered {
			d.State.FinishSubagent(view.ID, "", err)
		}
		return "", fmt.Errorf("pipeline dispatch: %s run: %w", role, err)
	}
	if task == nil {
		err := fmt.Errorf("pipeline dispatch: %s returned no task", role)
		if registered {
			d.State.FinishSubagent(view.ID, "", err)
		}
		return "", err
	}
	if registered {
		d.State.FinishSubagent(view.ID, task.Summary, nil)
	}
	return task.Summary, nil
}

// Implement dispatches an implementer or fixer and parses its report.
// label is used for the parent-session subagent card; when empty the
// prompt's first 240 characters are used.
func (d Dispatcher) Implement(ctx context.Context, role agent.AgentRole, label, prompt string) (ImplementerReport, error) {
	scope := swarm.ScopeFull
	if len(d.FallbackAllowedFiles) > 0 {
		scope = swarm.ScopeFallback
	}
	out, err := d.run(ctx, role, scope, label, prompt)
	if err != nil {
		return ImplementerReport{}, err
	}
	rep, err := ParseImplementerReport(out)
	if err != nil {
		return ImplementerReport{Raw: out}, fmt.Errorf("%w (output was: %q)", err, truncateForError(out))
	}
	return rep, nil
}

// Review dispatches a reviewer and parses its verdicts.
// label is used for the parent-session subagent card; when empty the
// prompt's first 240 characters are used.
func (d Dispatcher) Review(ctx context.Context, role agent.AgentRole, label, prompt string) (ReviewReport, error) {
	out, err := d.run(ctx, role, swarm.ScopeArtifactWriter, label, prompt)
	if err != nil {
		return ReviewReport{}, err
	}
	rev, err := ParseReviewReport(out)
	if err != nil {
		return ReviewReport{Raw: out}, fmt.Errorf("%w (output was: %q)", err, truncateForError(out))
	}
	return rev, nil
}

// truncateForError keeps an unparseable report readable in an error string.
func truncateForError(s string) string {
	const max = 240
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// pipelineScope maps a swarm registry scope to the pipeline's own scope.
// The pipeline only distinguishes full, read-only, artifact-writer, and
// fallback; the swarm tester scope is treated as full so the child
// registry keeps its command tools.
func pipelineScope(scope swarm.RegistryScope) RegistryScope {
	if scope == swarm.ScopeReadOnly {
		return ScopeReadOnly
	}
	if scope == swarm.ScopeArtifactWriter {
		return ScopeArtifactWriter
	}
	if scope == swarm.ScopeFallback {
		return ScopeFallback
	}
	return ScopeFull
}
