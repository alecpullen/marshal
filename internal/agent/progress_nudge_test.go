package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/interaction"
	"marshal/internal/llm/schema"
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
		name string
		role AgentRole
		ask  bool
		want int
	}{
		{"implementer in act mode", RoleImplementer, false, 1},
		{"general conversation", RoleGeneral, false, 0},
		{"reviewer", RoleSDDReviewer, false, 0},
		{"implementer in ask mode", RoleImplementer, true, 0},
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
			if err := r.Run(context.Background(), "implement the plan"); err != nil {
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
