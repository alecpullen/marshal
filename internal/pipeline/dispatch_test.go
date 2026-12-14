package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/agent/swarm"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/registry"
)

func TestDispatcherImplementParsesReport(t *testing.T) {
	d := Dispatcher{
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return nil, errors.New("unused")
		},
		exec: func(ctx context.Context, role agent.AgentRole, scope swarm.RegistryScope, prompt string) (string, error) {
			if role != routing.RoleSDDImplementer {
				t.Errorf("role = %q, want the implementer role", role)
			}
			if scope != swarm.ScopeFull {
				t.Errorf("scope = %v, want ScopeFull", scope)
			}
			return "STATUS: DONE\nTESTS: go test ./... — pass\n", nil
		},
	}
	rep, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "prompt")
	if err != nil {
		t.Fatalf("Implement: %v", err)
	}
	if rep.Status != StatusDone {
		t.Errorf("Status = %q", rep.Status)
	}
}

func TestDispatcherReviewRunsArtifactWriter(t *testing.T) {
	d := Dispatcher{
		exec: func(ctx context.Context, role agent.AgentRole, scope swarm.RegistryScope, prompt string) (string, error) {
			if scope != swarm.ScopeArtifactWriter {
				t.Errorf("scope = %v, want ScopeArtifactWriter", scope)
			}
			return "SPEC: PASS\nQUALITY: APPROVED\nFINDINGS:\n- none\n", nil
		},
	}
	rev, err := d.Review(context.Background(), routing.RoleSDDReviewer, "", "prompt")
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if !rev.Clean() {
		t.Errorf("review = %+v, want clean", rev)
	}
}

func TestDispatcherPropagatesUnparseableOutput(t *testing.T) {
	d := Dispatcher{
		exec: func(ctx context.Context, role agent.AgentRole, scope swarm.RegistryScope, prompt string) (string, error) {
			return "I did the thing, boss.", nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err == nil {
		t.Fatal("unparseable implementer output: want error, got nil")
	}
}

// newPipelineTestSession builds a bare session for dispatcher card tests.
func newPipelineTestSession(t *testing.T, depth int) *session.State {
	t.Helper()
	return session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{}, session.WithDepth(depth))
}

// TestRunExecRegistersCardForChildSessionRunner covers the SDD path: a role
// runner streaming into its own child session must leave exactly one
// finished summary card on the parent, registered before the task runs.
func TestRunExecRegistersCardForChildSessionRunner(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	child := newPipelineTestSession(t, 1)
	d := Dispatcher{
		State: parent,
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: child,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					subs := parent.Subagents()
					if len(subs) != 1 {
						t.Errorf("during run: subagents = %d, want 1 running card", len(subs))
					} else if subs[0].Status != session.SubagentRunning {
						t.Errorf("during run: status = %v, want running", subs[0].Status)
					}
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: go test ./... — pass\n"}, nil
				},
			}, nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "task label", "do the task"); err != nil {
		t.Fatalf("Implement: %v", err)
	}
	subs := parent.Subagents()
	if len(subs) != 1 {
		t.Fatalf("subagents = %d, want 1", len(subs))
	}
	v := subs[0]
	if v.Status != session.SubagentDone {
		t.Errorf("status = %v, want done", v.Status)
	}
	if v.Child != child {
		t.Errorf("card child = %p, want the runner's child session %p", v.Child, child)
	}
	if v.Summary == "" {
		t.Error("summary empty, want the task summary on the finished card")
	}
	if !strings.Contains(v.Label, "task label") {
		t.Errorf("label = %q, want it to name the dispatched prompt", v.Label)
	}
	if strings.Contains(v.Label, "do the task") {
		t.Errorf("label = %q, should not contain the full prompt", v.Label)
	}
}

// TestRunExecSkipsCardForSharedStateRunner covers the swarm-style runner:
// it logs to the parent transcript directly, so no card may be registered.
func TestRunExecSkipsCardForSharedStateRunner(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	d := Dispatcher{
		State: parent,
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: parent,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: pass\n"}, nil
				},
			}, nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err != nil {
		t.Fatalf("Implement: %v", err)
	}
	if n := len(parent.Subagents()); n != 0 {
		t.Errorf("subagents = %d, want 0 for a shared-state runner", n)
	}
}

// TestRunExecMarksCardFailedOnError ensures a failed run flips the card to
// the failed state instead of leaving it spinning.
func TestRunExecMarksCardFailedOnError(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	child := newPipelineTestSession(t, 1)
	d := Dispatcher{
		State: parent,
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: child,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return nil, errors.New("provider exploded")
				},
			}, nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err == nil {
		t.Fatal("Implement: want error, got nil")
	}
	subs := parent.Subagents()
	if len(subs) != 1 {
		t.Fatalf("subagents = %d, want 1", len(subs))
	}
	if subs[0].Status != session.SubagentFailed {
		t.Errorf("status = %v, want failed", subs[0].Status)
	}
}

// TestRunExecWithoutParentState registers nothing and must not panic when
// the dispatcher has no parent session (State left nil).
func TestRunExecWithoutParentState(t *testing.T) {
	child := newPipelineTestSession(t, 1)
	d := Dispatcher{
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: child,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: pass\n"}, nil
				},
			}, nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err != nil {
		t.Fatalf("Implement: %v", err)
	}
}

// TestDispatchActorUsesExecutionWorktree pins the actor workspace to the
// dispatch's worktree before the registry factory reads the actor's
// authority, while leaving the actor's project root (and the parent's
// workspace) alone.
func TestDispatchActorUsesExecutionWorktree(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	child := newPipelineTestSession(t, 1)
	projectRoot := child.Workspace().ProjectRoot
	worktree := filepath.Join(t.TempDir(), "worktree")
	var registryRoot string
	d := Dispatcher{
		State: parent,
		ExecCtx: ExecutionContext{
			RepoRoot:      parent.WorkingDir,
			WorkspaceRoot: worktree,
		},
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: child,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: pass\n"}, nil
				},
			}, nil
		},
		RegistryFactory: func(ctx ExecutionContext, scope RegistryScope, state *session.State) (*registry.Registry, error) {
			registryRoot = state.InteractionAuthority().Snapshot().WorkspaceRoot
			return registry.New(), nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err != nil {
		t.Fatalf("Implement: %v", err)
	}
	if registryRoot != worktree {
		t.Errorf("registry factory saw workspace root %q, want the dispatch worktree %q", registryRoot, worktree)
	}
	if got := child.InteractionAuthority().Snapshot().WorkspaceRoot; got != worktree {
		t.Errorf("actor workspace root = %q, want %q", got, worktree)
	}
	if got := child.Workspace().ActiveRoot; got != worktree {
		t.Errorf("actor active root = %q, want %q", got, worktree)
	}
	if got := child.Workspace().ProjectRoot; got != projectRoot {
		t.Errorf("actor project root = %q, want it unchanged at %q", got, projectRoot)
	}
	if got := parent.Workspace().ActiveRoot; got != parent.WorkingDir {
		t.Errorf("parent active root = %q, want it unchanged at %q", got, parent.WorkingDir)
	}
	// The binding is isolated (spec § D6): a dispatch worktree that has
	// vanished must leave the child where it was, not move it to the project
	// root the run was launched from. The worktree above was never created, so
	// without the flag this call recovers to the launch directory.
	if got := child.EnsureWorkspaceRoot().ActiveRoot; got != worktree {
		t.Errorf("EnsureWorkspaceRoot() moved the child to %q, want the bound worktree %q", got, worktree)
	}
}

// TestDispatchActorDoesNotRetargetParentWorkspace covers the shared-session
// (swarm-style) runner: it has no actor workspace of its own, so a dispatch
// must never move the owner's active root onto the pipeline worktree.
func TestDispatchActorDoesNotRetargetParentWorkspace(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	worktree := filepath.Join(t.TempDir(), "worktree")
	d := Dispatcher{
		State: parent,
		ExecCtx: ExecutionContext{
			RepoRoot:      parent.WorkingDir,
			WorkspaceRoot: worktree,
		},
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: parent,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: pass\n"}, nil
				},
			}, nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err != nil {
		t.Fatalf("Implement: %v", err)
	}
	if got := parent.Workspace().ActiveRoot; got != parent.WorkingDir {
		t.Errorf("parent active root = %q, want it unchanged at %q", got, parent.WorkingDir)
	}
	if got := parent.InteractionAuthority().Snapshot().WorkspaceRoot; got != parent.WorkingDir {
		t.Errorf("parent authority workspace root = %q, want %q", got, parent.WorkingDir)
	}
	if n := len(parent.Subagents()); n != 0 {
		t.Errorf("subagents = %d, want 0 for a shared-state runner", n)
	}
}

// TestDispatchReadOnlyRoleRemainsNarrowerThanAct proves the registry scope,
// not the actor's interaction tuple, is what enforces a read-only role: an
// actor in Act still receives a registry without write tools.
func TestDispatchReadOnlyRoleRemainsNarrowerThanAct(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	child := newPipelineTestSession(t, 1)
	mode := interaction.ModeAct
	if _, err := child.ApplyInteraction(interaction.Patch{Mode: &mode}); err != nil {
		t.Fatalf("ApplyInteraction: %v", err)
	}
	worktree := filepath.Join(t.TempDir(), "worktree")
	handler := func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		return registry.ToolResult{}, nil
	}
	schema := json.RawMessage(`{"type":"object"}`)
	var gotScope RegistryScope
	d := Dispatcher{
		State: parent,
		ExecCtx: ExecutionContext{
			RepoRoot:      parent.WorkingDir,
			WorkspaceRoot: worktree,
		},
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: child,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: pass\n"}, nil
				},
			}, nil
		},
		RegistryFactory: func(ctx ExecutionContext, scope RegistryScope, state *session.State) (*registry.Registry, error) {
			gotScope = scope
			src := registry.New()
			if err := src.Register(registry.Tool{Name: "repo.read", Risk: registry.RiskReadOnly, Schema: schema, Handler: handler}); err != nil {
				return nil, err
			}
			if err := src.Register(registry.Tool{Name: "file.write", Risk: registry.RiskWorkspaceWrite, Schema: schema, Handler: handler}); err != nil {
				return nil, err
			}
			if scope == ScopeReadOnly {
				return registry.ReadOnlyView(src), nil
			}
			return src, nil
		},
	}
	if _, err := d.run(context.Background(), routing.RoleSDDReviewer, swarm.ScopeReadOnly, "", "p"); err != nil {
		t.Fatalf("run: %v", err)
	}
	if gotScope != ScopeReadOnly {
		t.Errorf("registry scope = %v, want ScopeReadOnly", gotScope)
	}
	if snap := child.InteractionAuthority().Snapshot(); snap.Access.Mode != interaction.ModeAct {
		t.Fatalf("actor access = %+v, want Act so the test proves scope, not mode, narrows the role", snap.Access)
	}
	if got := child.InteractionAuthority().Snapshot().WorkspaceRoot; got != worktree {
		t.Errorf("actor workspace root = %q, want %q", got, worktree)
	}
}

// TestDispatcherTokenFallbackSumsPromptAndCompletion pins the token accounting
// the SDD budget depends on. Providers differ in which usage fields they fill:
// some report only PromptTokens/CompletionTokens and leave TotalTokens zero.
// Charging TotalTokens alone would charge those dispatches zero and let the
// run sail past its cap, so the dispatcher falls back to the sum.
func TestDispatcherTokenFallbackSumsPromptAndCompletion(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	child := newPipelineTestSession(t, 1)
	var charged int
	var runner *agent.Runner
	d := Dispatcher{
		State:    parent,
		OnTokens: func(n int) { charged += n },
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			runner = &agent.Runner{
				State: child,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: go test ./... — pass\n"}, nil
				},
			}
			return runner, nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err != nil {
		t.Fatalf("Implement: %v", err)
	}
	if runner == nil || runner.UsageObserver == nil {
		t.Fatal("dispatcher did not wire a UsageObserver onto the child runner")
	}

	// Split-only usage: the fallback must charge the sum, not zero.
	runner.UsageObserver(schema.TokenUsage{PromptTokens: 700, CompletionTokens: 300})
	if charged != 1000 {
		t.Errorf("charged %d for split-only usage, want 1000 (prompt+completion)", charged)
	}

	// A total is authoritative when the provider reports one, even when the
	// split disagrees, so the fallback can never double charge.
	charged = 0
	runner.UsageObserver(schema.TokenUsage{TotalTokens: 120, PromptTokens: 700, CompletionTokens: 300})
	if charged != 120 {
		t.Errorf("charged %d when TotalTokens was set, want 120 (total wins over the split)", charged)
	}
}

// TestDispatcherAppliesRegistryViewToRunnerRegistry pins the view hook's
// wiring end to end. Assigning the registry factory's output to the child
// runner wholesale would drop the restrictions that come from the role's
// route — a custom agent's tool_denylist, the image.view denial for a model
// that cannot see images — because they are applied to the runner's registry
// before the dispatch. RegistryView is what re-applies them, so the runner
// must end up with the viewed registry: not the factory's, and not the
// factory-built runner's parent registry.
func TestDispatcherAppliesRegistryViewToRunnerRegistry(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	child := newPipelineTestSession(t, 1)
	parentReg := registry.New()
	scopeReg := registry.New()
	viewed := registry.New()
	var gotScope *registry.Registry
	var runner *agent.Runner
	d := Dispatcher{
		State:   parent,
		ExecCtx: ExecutionContext{WorkspaceRoot: t.TempDir()},
		RegistryFactory: func(ExecutionContext, RegistryScope, *session.State) (*registry.Registry, error) {
			return scopeReg, nil
		},
		RegistryView: func(role agent.AgentRole, scope swarm.RegistryScope, reg *registry.Registry) *registry.Registry {
			gotScope = reg
			return viewed
		},
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			runner = &agent.Runner{
				State:    child,
				Registry: parentReg,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					return &agent.Task{Summary: "STATUS: DONE\nTESTS: none\n"}, nil
				},
			}
			return runner, nil
		},
	}
	if _, err := d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p"); err != nil {
		t.Fatalf("Implement: %v", err)
	}
	if gotScope != scopeReg {
		t.Fatalf("RegistryView received %p, want the registry the factory built (%p)", gotScope, scopeReg)
	}
	if runner == nil || runner.Registry != viewed {
		t.Fatalf("child runner registry was not the viewed registry: the route restrictions would be dropped")
	}
}

// TestDispatcherFinishSubagentOnPanic pins the card's fate when a child runner
// panics. The panic unwinds past every FinishSubagent call in runExec, so
// without the deferred settle the parent keeps a SubagentRunning card forever:
// the spinner turns and the session can never report the dispatch finished.
func TestDispatcherFinishSubagentOnPanic(t *testing.T) {
	parent := newPipelineTestSession(t, 0)
	child := newPipelineTestSession(t, 1)
	d := Dispatcher{
		State: parent,
		Factory: func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
			return &agent.Runner{
				State: child,
				RunTaskFunc: func(ctx context.Context, goal string) (*agent.Task, error) {
					panic("child runner exploded")
				},
			}, nil
		},
	}

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("a panicking child runner must not be swallowed silently")
			}
		}()
		_, _ = d.Implement(context.Background(), routing.RoleSDDImplementer, "", "p")
	}()

	subs := parent.Subagents()
	if len(subs) != 1 {
		t.Fatalf("subagents = %d, want the one card the dispatch registered", len(subs))
	}
	if subs[0].Status == session.SubagentRunning {
		t.Fatal("the card is still marked running after the child panicked; the run can never finish")
	}
	if subs[0].Status != session.SubagentFailed {
		t.Errorf("status = %v, want failed", subs[0].Status)
	}
}
