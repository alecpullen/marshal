package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/interaction"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func TestProgressNudgeAfterTwentySteps(t *testing.T) {
	n := newProgressNudge(func() string { return "" })
	for i := 0; i < progressNudgeSteps-1; i++ {
		if n.step(false) {
			t.Fatalf("nudged after %d steps, want after %d", i+1, progressNudgeSteps)
		}
	}
	if !n.step(false) {
		t.Fatalf("no nudge after %d steps", progressNudgeSteps)
	}
}

func TestProgressNudgeResetsOnEdit(t *testing.T) {
	n := newProgressNudge(func() string { return "" })
	for i := 0; i < progressNudgeSteps-1; i++ {
		n.step(false)
	}
	if n.step(true) {
		t.Fatal("a changed step must reset the count, not nudge")
	}
	for i := 0; i < progressNudgeSteps-1; i++ {
		if n.step(false) {
			t.Fatalf("nudged %d steps after the edit, want after %d", i+1, progressNudgeSteps)
		}
	}
	if !n.step(false) {
		t.Fatalf("no nudge after %d steps since the edit", progressNudgeSteps)
	}
}

func TestTodoMovedToCompleted(t *testing.T) {
	before := completedTodos([]db.TodoItem{
		{ID: "t1", Content: "read", Status: "completed"},
		{ID: "t2", Content: "edit", Status: "in_progress"},
	})
	same := []db.TodoItem{
		{ID: "t1", Content: "read", Status: "completed"},
		{ID: "t2", Content: "edit", Status: "in_progress"},
	}
	if todoMovedToCompleted(before, same) {
		t.Fatal("an unchanged list counted as a completed todo")
	}
	moved := []db.TodoItem{
		{ID: "t1", Content: "read", Status: "completed"},
		{ID: "t2", Content: "edit", Status: "completed"},
	}
	if !todoMovedToCompleted(before, moved) {
		t.Fatal("a todo that moved to completed was not detected")
	}
}

func TestProgressNudgeSeesShellEdits(t *testing.T) {
	calls := 0
	n := newProgressNudge(func() string {
		calls++
		if calls == 1 {
			return "clean"
		}
		return "edited"
	})
	for i := 0; i < progressNudgeSteps-1; i++ {
		if n.step(false) {
			t.Fatalf("nudged after %d steps", i+1)
		}
	}
	// The 20th step's digest differs: a shell command edited a file, so the
	// count resets and nothing is sent.
	if n.step(false) {
		t.Fatal("a shell edit must count as a change, not nudge")
	}
	for i := 0; i < progressNudgeSteps-1; i++ {
		if n.step(false) {
			t.Fatalf("nudged %d steps after the shell edit, want after %d", i+1, progressNudgeSteps)
		}
	}
	if !n.step(false) {
		t.Fatalf("no nudge after %d steps with an unchanged digest", progressNudgeSteps)
	}
}

func TestProgressNudgeAtMostThree(t *testing.T) {
	n := newProgressNudge(func() string { return "" })
	nudges := 0
	for span := 0; span < progressNudgeMax+1; span++ {
		for i := 0; i < progressNudgeSteps; i++ {
			if n.step(false) {
				nudges++
			}
		}
	}
	if nudges != progressNudgeMax {
		t.Fatalf("nudges = %d, want %d", nudges, progressNudgeMax)
	}
}

func progressRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	reg := registry.New()
	tool := registry.Tool{
		Name:            "edit.probe",
		Description:     "counts a tool-calling step",
		Risk:            registry.RiskWorkspaceWrite,
		WorkspaceEffect: registry.WorkspaceEffectSessionOnly,
		Schema:          json.RawMessage(`{"type":"object"}`),
	}
	tool.Handler = func(_ context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		// Unique content per call keeps the repeat detector from tripping.
		return registry.ToolResult{Summary: "ok", Content: string(call.Args)}, nil
	}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register edit.probe: %v", err)
	}
	return reg
}

func progressScript(steps int) *agenttest.ScriptedProvider {
	p := &agenttest.ScriptedProvider{}
	for i := 0; i < steps; i++ {
		p.Responses = append(p.Responses, "reading")
		p.ToolCalls = append(p.ToolCalls, []schema.ToolCall{{
			ID:   fmt.Sprintf("tc%d", i),
			Name: "edit.probe",
			Args: json.RawMessage(fmt.Sprintf(`{"n":%d}`, i)),
		}})
	}
	p.Responses = append(p.Responses, "done")
	p.ToolCalls = append(p.ToolCalls, nil)
	return p
}

func progressNudgeCount(state *session.State) int {
	n := 0
	for _, m := range state.Messages() {
		if m.Role == session.RoleSystem && m.Content == progressNudgeMessage {
			n++
		}
	}
	return n
}

func progressEditRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	reg := registry.New()
	tool := registry.Tool{
		Name:            "edit.probe",
		Description:     "changes a file when asked",
		Risk:            registry.RiskWorkspaceWrite,
		WorkspaceEffect: registry.WorkspaceEffectSessionOnly,
		Schema:          json.RawMessage(`{"type":"object"}`),
	}
	tool.Handler = func(_ context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		var args struct {
			N    int  `json:"n"`
			Edit bool `json:"edit"`
		}
		_ = json.Unmarshal(call.Args, &args)
		res := registry.ToolResult{Summary: "ok", Content: string(call.Args)}
		if args.Edit {
			res.FilesChanged = []string{"a.go"}
		}
		return res, nil
	}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register edit.probe: %v", err)
	}
	return reg
}

// A file reported changed on the 20th step resets the count: the nudge lands
// only 20 steps later.
func TestProgressNudgeFileEditResetsInRunner(t *testing.T) {
	const editAt = progressNudgeSteps - 1
	p := &agenttest.ScriptedProvider{}
	for i := 0; i < 2*progressNudgeSteps; i++ {
		p.Responses = append(p.Responses, "reading")
		args := fmt.Sprintf(`{"n":%d}`, i)
		if i == editAt {
			args = fmt.Sprintf(`{"n":%d,"edit":true}`, i)
		}
		p.ToolCalls = append(p.ToolCalls, []schema.ToolCall{{
			ID:   fmt.Sprintf("tc%d", i),
			Name: "edit.probe",
			Args: json.RawMessage(args),
		}})
	}
	p.Responses = append(p.Responses, "done")
	p.ToolCalls = append(p.ToolCalls, nil)

	r, state := newStepRunner(t, p, progressEditRegistry(t))
	r.Role = RoleImplementer
	var metrics *TurnMetrics
	r.MetricsObserver = func(m TurnMetrics) { metrics = &m }
	if err := r.Run(context.Background(), "implement the plan"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := progressNudgeCount(state); got != 1 {
		t.Fatalf("progress nudges = %d, want 1 (the edit must reset the count)", got)
	}
	if metrics == nil || metrics.ProgressNudges != 1 {
		t.Fatalf("ProgressNudges = %+v, want 1", metrics)
	}
}

func TestProgressNudgeImplementerOnly(t *testing.T) {
	cases := []struct {
		name  string
		role  AgentRole
		phase string
		ask   bool
		want  int
	}{
		{"implementer in act mode", RoleImplementer, "", false, 1},
		{"general conversation", RoleGeneral, "", false, 0},
		{"a general conversation with no dispatch", RoleGeneral, "", false, 0},
		{"reviewer", RoleSDDReviewer, "", false, 0},
		{"implementer in ask mode", RoleImplementer, "", true, 0},
		{"a factory implement step", RoleGeneral, acpwire.UsagePhaseImplement, false, 1},
		{"a factory review step", RoleGeneral, acpwire.UsagePhaseReview, false, 0},
		{"a factory synthesis step", RoleGeneral, acpwire.UsagePhaseSynthesis, false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := progressScript(progressNudgeSteps)
			r, state := newStepRunner(t, p, progressRegistry(t))
			r.Role = c.role
			if c.ask {
				mode := interaction.ModeAsk
				if _, err := state.ApplyInteraction(interaction.Patch{Mode: &mode}); err != nil {
					t.Fatalf("ApplyInteraction(ask): %v", err)
				}
			}
			var metrics *TurnMetrics
			r.MetricsObserver = func(m TurnMetrics) { metrics = &m }
			ctx := context.Background()
			if c.phase != "" {
				ctx = acpwire.WithUsageDriver(ctx, acpwire.UsageDriver{Phase: c.phase})
			}
			if err := r.Run(ctx, "implement the plan"); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := progressNudgeCount(state); got != c.want {
				t.Fatalf("progress nudges = %d, want %d", got, c.want)
			}
			if metrics == nil {
				t.Fatal("metrics were not emitted")
			}
			if metrics.ProgressNudges != c.want {
				t.Fatalf("ProgressNudges = %d, want %d", metrics.ProgressNudges, c.want)
			}
		})
	}
}

// A subagent of a factory builder carries the same dispatch but is not the
// builder: depth 1 is never nudged.
func TestProgressNudgeSkipsABuildersSubagent(t *testing.T) {
	p := progressScript(progressNudgeSteps)
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{}, session.WithDepth(1))
	r := NewRunner(p, progressRegistry(t), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassQuestion))
	r.Role = RoleGeneral
	ctx := acpwire.WithUsageDriver(context.Background(), acpwire.UsageDriver{Phase: acpwire.UsagePhaseImplement})
	if err := r.Run(ctx, "implement the plan"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := progressNudgeCount(state); got != 0 {
		t.Fatalf("progress nudges = %d, want 0 for a builder's subagent", got)
	}
}

// The builder's count does not grow while a subagent it started is running.
func TestProgressNudgeWaitsForARunningSubagent(t *testing.T) {
	p := progressScript(2 * progressNudgeSteps)
	reg := registry.New()
	var finishID int64
	var nudgesAtFinish int32
	calls := 0
	var callsMu sync.Mutex
	tool := registry.Tool{
		Name:            "edit.probe",
		Description:     "counts a tool-calling step",
		Risk:            registry.RiskWorkspaceWrite,
		WorkspaceEffect: registry.WorkspaceEffectSessionOnly,
		Schema:          json.RawMessage(`{"type":"object"}`),
	}
	r, state := newStepRunner(t, p, reg)
	r.Role = RoleGeneral
	view := state.RegisterSubagent("child", nil)
	finishID = view.ID
	tool.Handler = func(_ context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		callsMu.Lock()
		calls++
		n := calls
		callsMu.Unlock()
		if n == progressNudgeSteps {
			atomic.StoreInt32(&nudgesAtFinish, int32(progressNudgeCount(state)))
			state.FinishSubagent(finishID, "done", nil)
		}
		return registry.ToolResult{Summary: "ok", Content: string(call.Args)}, nil
	}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register edit.probe: %v", err)
	}
	ctx := acpwire.WithUsageDriver(context.Background(), acpwire.UsageDriver{Phase: acpwire.UsagePhaseImplement})
	if err := r.Run(ctx, "implement the plan"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := atomic.LoadInt32(&nudgesAtFinish); got != 0 {
		t.Fatalf("progress nudges while the subagent ran = %d, want 0", got)
	}
	if got := progressNudgeCount(state); got != 1 {
		t.Fatalf("progress nudges after the subagent finished = %d, want 1", got)
	}
}
