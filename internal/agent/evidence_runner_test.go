package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/registry"
)

func evidenceEditSuccess(_ context.Context, call registry.ToolCall) (registry.ToolResult, error) {
	var a struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(call.Args, &a)
	return registry.ToolResult{Summary: "ok", FilesChanged: []string{a.Path}}, nil
}

func evidenceEditFailure(_ context.Context, _ registry.ToolCall) (registry.ToolResult, error) {
	return registry.ToolResult{}, errors.New("edit failed")
}

func evidenceExit(code int, asError bool) registry.ToolHandler {
	return func(_ context.Context, _ registry.ToolCall) (registry.ToolResult, error) {
		c := code
		result := registry.ToolResult{Summary: "ok", CommandExitCode: &c}
		if asError {
			return result, errors.New("command failed")
		}
		return result, nil
	}
}

func evidenceRegistry(edit, test, shell registry.ToolHandler) *registry.Registry {
	reg := registry.New()
	must := func(tool registry.Tool) {
		if err := reg.Register(tool); err != nil {
			panic(err)
		}
	}
	must(registry.Tool{Name: "file.read", Risk: registry.RiskReadOnly, Handler: nopHandler})
	must(registry.Tool{Name: "file.edit", Risk: registry.RiskReadOnly, Handler: edit})
	must(registry.Tool{Name: "test.run", Risk: registry.RiskCommand, Handler: test})
	must(registry.Tool{Name: "shell.run", Risk: registry.RiskCommand, Handler: shell})
	return reg
}

func evidenceNewRunner(t *testing.T, p *agenttest.ScriptedProvider, reg *registry.Registry) *Runner {
	t.Helper()
	r := NewRunner(p, reg, gatePolicy(), gateState(t), "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	return r
}

func TestEvidenceTurnIsolation(t *testing.T) {
	editCall := func(id, path string) schema.ToolCall {
		return schema.ToolCall{ID: id, Name: "file.edit", Args: json.RawMessage(`{"path":"` + path + `","old_string":"x","new_string":"y"}`)}
	}
	testCall := func(id, command string) schema.ToolCall {
		return schema.ToolCall{ID: id, Name: "test.run", Args: json.RawMessage(`{"command":"` + command + `"}`)}
	}
	shellCall := func(id, command string) schema.ToolCall {
		return schema.ToolCall{ID: id, Name: "shell.run", Args: json.RawMessage(`{"command":"` + command + `"}`)}
	}

	t.Run("read-only", func(t *testing.T) {
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{{ID: "c1", Name: "file.read", Args: json.RawMessage(`{"path":"a.go"}`)}},
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), evidenceExit(0, false)))
		if _, err := r.RunTask(context.Background(), "read a.go"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		v := r.evidenceSnapshot()
		if v.Status != statusNotApplicable || len(v.Changes) != 0 || len(v.Checks) != 0 {
			t.Fatalf("read-only evidence = %+v", v)
		}
	})

	t.Run("failed edit", func(t *testing.T) {
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{editCall("c1", "a.go")},
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditFailure, evidenceExit(0, false), evidenceExit(0, false)))
		if _, err := r.RunTask(context.Background(), "edit a.go"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		v := r.evidenceSnapshot()
		if v.Status != statusNotApplicable || len(v.Changes) != 0 || len(v.Checks) != 0 {
			t.Fatalf("failed edit evidence = %+v", v)
		}
	})

	t.Run("edit pass edit", func(t *testing.T) {
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "", "", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{editCall("c1", "a.go")},
				{testCall("c2", "go test ./...")},
				{editCall("c3", "a.go")},
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), evidenceExit(0, false)))
		if _, err := r.RunTask(context.Background(), "edit, test, edit"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		v := r.evidenceSnapshot()
		if len(v.Changes) != 2 {
			t.Fatalf("changes = %d, want 2: %+v", len(v.Changes), v.Changes)
		}
		if len(v.Checks) != 1 || v.Checks[0].Outcome != outcomePassed {
			t.Fatalf("checks = %+v", v.Checks)
		}
		if v.Status != statusUnverified {
			t.Fatalf("status = %q, want unverified after a later edit", v.Status)
		}
		if v.AfterLastEdit == nil || *v.AfterLastEdit {
			t.Fatalf("after_last_edit = %v, want false", v.AfterLastEdit)
		}
	})

	t.Run("cancelled check", func(t *testing.T) {
		cancel := func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{}, context.Canceled
		}
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{shellCall("c1", "go test ./...")},
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), cancel))
		if _, err := r.RunTask(context.Background(), "test"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		v := r.evidenceSnapshot()
		if len(v.Checks) != 1 || v.Checks[0].Outcome != outcomeIncomplete {
			t.Fatalf("cancelled check = %+v", v.Checks)
		}
		if v.Status != statusNotApplicable {
			t.Fatalf("status = %q, want not_applicable", v.Status)
		}
	})

	t.Run("disabled hooks", func(t *testing.T) {
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{editCall("c1", "a.go")},
				{testCall("c2", "go test ./internal/agent")},
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), evidenceExit(0, false)))
		if r.HookRunner != nil {
			t.Fatal("test expects hooks disabled")
		}
		if _, err := r.RunTask(context.Background(), "edit and test"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		v := r.evidenceSnapshot()
		if v.Status != statusPassed || len(v.Changes) != 1 || len(v.Checks) != 1 {
			t.Fatalf("disabled hooks evidence = %+v", v)
		}
	})

	t.Run("failing check is outstanding", func(t *testing.T) {
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{editCall("c1", "a.go")},
				{shellCall("c2", "go test ./internal/agent")},
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), evidenceExit(1, true)))
		if _, err := r.RunTask(context.Background(), "edit and failing test"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		v := r.evidenceSnapshot()
		if v.Status != statusFailed || len(v.Checks) != 1 || !v.Checks[0].Outstanding {
			t.Fatalf("failing check evidence = %+v", v)
		}
		if v.Checks[0].Exit == nil || *v.Checks[0].Exit != 1 {
			t.Fatalf("exit code not preserved: %+v", v.Checks[0])
		}
	})

	t.Run("overlapping sessions", func(t *testing.T) {
		run := func(command string) *Runner {
			p := &agenttest.ScriptedProvider{
				Responses: []string{"", "", "Done."},
				ToolCalls: [][]schema.ToolCall{
					{editCall("c1", "a.go")},
					{testCall("c2", command)},
					nil,
				},
			}
			r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), evidenceExit(0, false)))
			if _, err := r.RunTask(context.Background(), "goal "+command); err != nil {
				t.Errorf("RunTask(%s): %v", command, err)
			}
			return r
		}
		var wg sync.WaitGroup
		runners := make([]*Runner, 2)
		commands := []string{"go test ./pkg/a", "go test ./pkg/b"}
		for i := range runners {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				runners[i] = run(commands[i])
			}(i)
		}
		wg.Wait()
		for i, r := range runners {
			if r == nil {
				t.Fatalf("runner %d did not finish", i)
			}
			v := r.evidenceSnapshot()
			if len(v.Checks) != 1 || len(v.Changes) != 1 {
				t.Fatalf("runner %d evidence = %+v", i, v)
			}
			if v.Checks[0].Command != commands[i] {
				t.Fatalf("runner %d saw another session's check: %q, want %q", i, v.Checks[0].Command, commands[i])
			}
		}
	})

	t.Run("command settlement", func(t *testing.T) {
		one := 1
		settled := func(outcome string, exit *int) registry.ToolResult {
			return registry.ToolResult{
				Summary: "command finished",
				Content: "output",
				Notice: registry.NewCommandExecutionNotice(registry.CommandExecution{
					ExecutionID: "e1",
					DisplayID:   "job-1",
					State:       "completed",
					Outcome:     outcome,
					ExitCode:    exit,
					StartedAt:   time.Now(),
					EndedAt:     time.Now(),
				}),
			}
		}
		stillRunning := func() registry.ToolResult {
			return registry.ToolResult{
				Summary: "command is still running in the background",
				Content: "job_id: job-1",
				Notice: registry.NewCommandExecutionNotice(registry.CommandExecution{
					ExecutionID: "e1",
					DisplayID:   "job-1",
					State:       "running",
					Attachment:  registry.ExecutionAttachmentBackground,
					StartedAt:   time.Now(),
				}),
			}
		}
		neverStarted := func(_ context.Context, _ registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{}, errors.New("command did not start")
		}
		returning := func(result registry.ToolResult) registry.ToolHandler {
			return func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
				return result, nil
			}
		}

		cases := []struct {
			name      string
			handler   registry.ToolHandler
			status    string
			outcome   string
			failed    bool
			exitCheck func(*testing.T, *int)
		}{
			{
				name:    "background launch is incomplete",
				handler: returning(stillRunning()),
				status:  statusUnverified,
				outcome: outcomeIncomplete,
			},
			{
				name:    "startup failure never started",
				handler: neverStarted,
				status:  statusUnverified,
				outcome: outcomeIncomplete,
			},
			{
				name:    "settled pass",
				handler: returning(settled("completed", nil)),
				status:  statusPassed,
				outcome: outcomePassed,
			},
			{
				name:    "settled failure",
				handler: returning(settled("nonzero_exit", &one)),
				status:  statusFailed,
				outcome: outcomeFailed,
				failed:  true,
				exitCheck: func(t *testing.T, exit *int) {
					if exit == nil || *exit != 1 {
						t.Fatalf("exit = %v, want 1", exit)
					}
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := &agenttest.ScriptedProvider{
					Responses: []string{"", "", "Done."},
					ToolCalls: [][]schema.ToolCall{
						{editCall("c1", "a.go")},
						{shellCall("c2", "go test ./internal/agent")},
						nil,
					},
				}
				r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), tc.handler))
				if _, err := r.RunTask(context.Background(), "edit and test"); err != nil {
					t.Fatalf("RunTask: %v", err)
				}
				v := r.evidenceSnapshot()
				if len(v.Checks) != 1 {
					t.Fatalf("checks = %+v", v.Checks)
				}
				c := v.Checks[0]
				if c.Outcome != tc.outcome {
					t.Fatalf("outcome = %q, want %q", c.Outcome, tc.outcome)
				}
				if c.Outstanding != tc.failed {
					t.Fatalf("outstanding = %v, want %v", c.Outstanding, tc.failed)
				}
				if v.Status != tc.status {
					t.Fatalf("status = %q, want %q", v.Status, tc.status)
				}
				if tc.exitCheck != nil {
					tc.exitCheck(t, c.Exit)
				}
				if c.Outcome == outcomeIncomplete && c.Duration != nil {
					t.Fatalf("incomplete check carries a settled duration: %v", c.Duration)
				}
			})
		}

		// A backgrounded rerun cannot clear an earlier failure.
		seq := 0
		mixed := func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			seq++
			if seq == 1 {
				return settled("nonzero_exit", &one), nil
			}
			return stillRunning(), nil
		}
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "", "", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{editCall("c1", "a.go")},
				{shellCall("c2", "go test ./internal/agent")},
				{shellCall("c3", "go test ./internal/agent")},
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), mixed))
		if _, err := r.RunTask(context.Background(), "fail then background"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		v := r.evidenceSnapshot()
		if len(v.Checks) != 2 || v.Checks[1].Outcome != outcomeIncomplete {
			t.Fatalf("checks = %+v", v.Checks)
		}
		if !v.Checks[0].Outstanding || v.Status != statusFailed {
			t.Fatalf("background rerun cleared the failure: %+v", v)
		}
	})

	t.Run("new turn reset", func(t *testing.T) {
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "Done.", "Done again."},
			ToolCalls: [][]schema.ToolCall{
				{editCall("c1", "a.go")},
				nil,
				nil,
			},
		}
		r := evidenceNewRunner(t, p, evidenceRegistry(evidenceEditSuccess, evidenceExit(0, false), evidenceExit(0, false)))
		if _, err := r.RunTask(context.Background(), "first turn"); err != nil {
			t.Fatalf("RunTask turn 1: %v", err)
		}
		if v := r.evidenceSnapshot(); len(v.Changes) != 1 {
			t.Fatalf("turn 1 changes = %+v", v.Changes)
		}
		if _, err := r.RunTask(context.Background(), "second turn"); err != nil {
			t.Fatalf("RunTask turn 2: %v", err)
		}
		v := r.evidenceSnapshot()
		if len(v.Changes) != 0 || len(v.Checks) != 0 || v.Status != statusNotApplicable {
			t.Fatalf("turn 2 evidence was not reset: %+v", v)
		}
	})
}
