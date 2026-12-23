package extagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
)

const (
	limitedInstructions = "plan the work"
	limitedCommand      = "/usr/local/bin/marshal"
	limitedSocket       = "/tmp/marshal-thread/tools.sock"
)

// limitedLimits is the Limits a test session runs under.
func limitedLimits(connected func(context.Context) error) *extagent.Limits {
	if connected == nil {
		connected = func(context.Context) error { return nil }
	}
	return &extagent.Limits{
		Instructions: limitedInstructions,
		Command:      limitedCommand,
		Args:         []string{"mcp", "--thread-socket", limitedSocket},
		Connected:    connected,
	}
}

// newLimitedFixture is a fixture whose session is limited to Marshal's tools
// and whose agent is the proved Claude adapter.
func newLimitedFixture(t *testing.T, limits *extagent.Limits) *fixture {
	t.Helper()
	if limits == nil {
		limits = limitedLimits(nil)
	}
	f := newFixtureWith(t, func(d *extagent.Deps) {
		d.Limits = limits
	})
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = "claude-agent-acp" })
	f.agent.Version = "0.119.2"
	return f
}

// paramsOf decodes the params of the index'th call of a method.
func paramsOf(t *testing.T, agent *extagenttest.Agent, method string, index int) map[string]any {
	t.Helper()
	found := calls(agent, method)
	if index >= len(found) {
		t.Fatalf("%s was called %d times, want at least %d", method, len(found), index+1)
	}
	var out map[string]any
	if err := json.Unmarshal(found[index].Params, &out); err != nil {
		t.Fatalf("decode %s params: %v", method, err)
	}
	return out
}

// expectedLimitsParams is the whole params map a limited call sends.
func expectedLimitsParams(cwd string, sessionID string) map[string]any {
	params := map[string]any{
		"cwd": cwd,
		"mcpServers": []any{map[string]any{
			"name":    extagent.ThreadServer,
			"command": limitedCommand,
			"args":    []any{"mcp", "--thread-socket", limitedSocket},
			"env":     []any{},
		}},
		"_meta": map[string]any{"claudeCode": map[string]any{"options": map[string]any{
			"tools": []any{},
			"disallowedTools": []any{
				"Bash", "BashOutput", "KillShell", "Read", "Edit", "Write",
				"NotebookEdit", "Glob", "Grep", "Task", "Agent", "WebFetch", "WebSearch",
				"Skill", "SlashCommand", "TodoWrite", "ExitPlanMode",
			},
			"settingSources":  []any{},
			"strictMcpConfig": true,
			"systemPrompt": map[string]any{
				"type": "preset", "preset": "claude_code", "append": limitedInstructions,
			},
		}}},
	}
	if sessionID != "" {
		params["sessionId"] = sessionID
	}
	return params
}

func TestLimitsAreSentOnNewAndLoad(t *testing.T) {
	f := newLimitedFixture(t, limitedLimits(nil))
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	// A changed argument makes the next turn start a new process, which loads
	// the stored session.
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Args = []string{"--restarted"} })
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	wantNew := expectedLimitsParams(f.dir, "")
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, wantNew) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, wantNew)
	}
	wantLoad := expectedLimitsParams(f.dir, "s1")
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, wantLoad) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, wantLoad)
	}
}

func TestLimitsAreSentAgainAfterTheProcessDies(t *testing.T) {
	f := newLimitedFixture(t, limitedLimits(nil))
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	f.agent.Kill()
	// The turn that finds the process gone is lost; the next one starts a
	// process and loads the session with the limits again.
	if err := f.run("lost"); err == nil {
		t.Fatal("the turn after the process died succeeded")
	}
	if err := f.run("again"); err != nil {
		t.Fatalf("Run after the process died: %v", err)
	}

	if got := len(calls(f.agent, "session/new")); got != 1 {
		t.Fatalf("session/new was called %d times, want 1", got)
	}
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, expectedLimitsParams(f.dir, "")) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, expectedLimitsParams(f.dir, ""))
	}
	if got := len(calls(f.agent, "session/load")); got != 1 {
		t.Fatalf("session/load was called %d times, want 1", got)
	}
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, expectedLimitsParams(f.dir, "s1")) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, expectedLimitsParams(f.dir, "s1"))
	}
}

func TestUnlimitedSessionIsUnchanged(t *testing.T) {
	f := newFixture(t)
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Args = []string{"--restarted"} })
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	wantNew := map[string]any{"cwd": f.dir, "mcpServers": []any{}}
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, wantNew) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, wantNew)
	}
	wantLoad := map[string]any{"sessionId": "s1", "cwd": f.dir, "mcpServers": []any{}}
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, wantLoad) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, wantLoad)
	}
}

func TestLimitedRefusesAnUnprovedAgent(t *testing.T) {
	for _, command := range []string{"codex-acp", "not-a-real-agent"} {
		t.Run(command, func(t *testing.T) {
			f := newLimitedFixture(t, nil)
			f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = command })

			err := f.run("do it")
			if !errors.Is(err, extagent.ErrNotLimited) {
				t.Fatalf("Run = %v, want ErrNotLimited", err)
			}
			if got := f.dialCount(); got != 0 {
				t.Fatalf("%d processes were started, want none", got)
			}
			if got := prompts(t, f.agent); len(got) != 0 {
				t.Fatalf("session/prompt received %v, want none", got)
			}
		})
	}
}

func TestLimitedRefusesAnOldAdapter(t *testing.T) {
	t.Run("older", func(t *testing.T) {
		f := newLimitedFixture(t, nil)
		f.agent.Version = "0.119.1"
		err := f.run("do it")
		if !errors.Is(err, extagent.ErrNotLimited) {
			t.Fatalf("Run = %v, want ErrNotLimited", err)
		}
		if !strings.Contains(err.Error(), "0.119.2") {
			t.Errorf("Run = %q, want the needed version named", err)
		}
		if got := prompts(t, f.agent); len(got) != 0 {
			t.Fatalf("session/prompt received %v, want none", got)
		}
	})
	t.Run("missing", func(t *testing.T) {
		f := newLimitedFixture(t, nil)
		f.agent.OmitVersion = true
		err := f.run("do it")
		if !errors.Is(err, extagent.ErrNotLimited) {
			t.Fatalf("Run = %v, want ErrNotLimited", err)
		}
		if got := prompts(t, f.agent); len(got) != 0 {
			t.Fatalf("session/prompt received %v, want none", got)
		}
	})
}

func TestLimitedWaitsForItsTools(t *testing.T) {
	limits := limitedLimits(func(context.Context) error { return errors.New("no tools listed") })
	f := newLimitedFixture(t, limits)

	err := f.run("do it")
	if err == nil {
		t.Fatal("Run succeeded although the tools never connected")
	}
	const want = "Claude Code did not connect to Marshal's tools, so nothing was sent."
	if err.Error() != want {
		t.Fatalf("Run = %q, want %q", err.Error(), want)
	}
	if got := prompts(t, f.agent); len(got) != 0 {
		t.Fatalf("session/prompt received %v, want none", got)
	}
	if got := len(calls(f.agent, "session/prompt")); got != 0 {
		t.Fatalf("session/prompt was called %d times, want 0", got)
	}
}

func TestLimitedStopsAtAnotherTool(t *testing.T) {
	cases := []struct {
		name   string
		tool   string
		phrase string
	}{
		{name: "own tool", tool: "Bash", phrase: "Bash"},
		{name: "another server", tool: "mcp__other__x", phrase: "mcp__other__x"},
		{name: "unnamed", tool: "", phrase: "a tool it did not name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLimitedFixture(t, nil)
			f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
				turn.ToolCall("c1", tc.tool, "execute", "run it")
				select {
				case <-turn.Cancelled():
				case <-time.After(2 * time.Second):
				}
				return "end_turn", nil
			}

			if err := f.run("do it"); err != nil {
				t.Fatalf("Run: %v", err)
			}
			want := fmt.Sprintf("Claude Code tried to use %s, which is not one of Marshal's tools. The turn was stopped.", tc.phrase)
			if !hasSystem(f.state, want) {
				t.Fatalf("the turn did not record %q; messages: %+v", want, f.state.Messages())
			}
		})
	}
}

func TestLimitedAnswersItsOwnPermissions(t *testing.T) {
	t.Run("marshal tool", func(t *testing.T) {
		f := newLimitedFixture(t, nil)
		answers := make(chan permissionOutcome, 1)
		f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
			raw, err := turn.Ask("session/request_permission", permissionParams(map[string]any{
				"toolCallId": "c1",
				"kind":       "read",
				"title":      "Read a file",
				"_meta":      map[string]any{"claudeCode": map[string]any{"toolName": "mcp__marshal__file_read"}},
			}))
			if err != nil {
				return "", err
			}
			var answer struct {
				Outcome permissionOutcome `json:"outcome"`
			}
			if err := json.Unmarshal(raw, &answer); err != nil {
				return "", err
			}
			answers <- answer.Outcome
			return "end_turn", nil
		}

		if err := f.run("read it"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got := <-answers
		if got.Outcome != "selected" || got.OptionID != "allow-once" {
			t.Fatalf("permission answer = %+v, want allow-once selected", got)
		}
	})

	t.Run("own tool", func(t *testing.T) {
		f := newLimitedFixture(t, nil)
		type answer struct {
			outcome permissionOutcome
			err     error
		}
		answers := make(chan answer, 1)
		f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
			raw, err := turn.Ask("session/request_permission", permissionParams(map[string]any{
				"toolCallId": "c1",
				"kind":       "execute",
				"title":      "Run a command",
				"_meta":      map[string]any{"claudeCode": map[string]any{"toolName": "Bash"}},
			}))
			if err != nil {
				// The turn stops and the connection closes: the request may
				// be withdrawn before its refusal is read.
				answers <- answer{err: err}
				return "", err
			}
			var decoded struct {
				Outcome permissionOutcome `json:"outcome"`
			}
			if err := json.Unmarshal(raw, &decoded); err != nil {
				answers <- answer{err: err}
				return "", err
			}
			answers <- answer{outcome: decoded.Outcome}
			select {
			case <-turn.Cancelled():
			case <-time.After(2 * time.Second):
			}
			return "end_turn", nil
		}

		// Act with Auto off would show an approval to the person; a limited
		// session answers on its own and stops the turn.
		f.act(t)
		if err := f.run("run it"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		var got answer
		select {
		case got = <-answers:
		case <-time.After(2 * time.Second):
			t.Fatal("the scripted agent never answered its permission request")
		}
		if got.err == nil && (got.outcome.Outcome != "selected" || got.outcome.OptionID != "reject-once") {
			t.Fatalf("permission answer = %+v, want reject-once selected", got.outcome)
		}
		want := "Claude Code tried to use Bash, which is not one of Marshal's tools. The turn was stopped."
		if !hasSystem(f.state, want) {
			t.Fatalf("the turn did not record %q; messages: %+v", want, f.state.Messages())
		}
	})
}

func TestLimitedShowsMarshalToolsByName(t *testing.T) {
	f := newLimitedFixture(t, nil)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.ToolCall("c1", "mcp__marshal__file_read", "read", "Read a file")
		turn.ToolCallUpdate("c1", "completed")
		turn.Text("done")
		return "end_turn", nil
	}

	if err := f.run("read it"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	log := f.state.AuditLog()
	if len(log) != 1 || log[0].ToolName != "file_read" {
		t.Fatalf("audit log = %+v, want one row named file_read", log)
	}
}
