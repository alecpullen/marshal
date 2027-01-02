package extagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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

// ── Antigravity ────────────────────────────────────────────────────────

// limitedAntigravityFixture is a fixture whose session is limited to Marshal's
// tools and whose agent is Antigravity, at the proved version.
func limitedAntigravityFixture(t *testing.T, limits *extagent.Limits) (*fixture, string) {
	t.Helper()
	if limits == nil {
		limits = limitedLimits(nil)
	}
	dir := filepath.Join(t.TempDir(), config.ExternalAgentMainAccount)
	f := newFixtureWith(t, func(d *extagent.Deps) {
		d.Name = "antigravity"
		d.Limits = limits
	})
	f.agent.Modes = []string{"default"}
	f.agent.Version = "1.6.4"
	f.setCfg(func(cfg *config.ExternalAgentConfig) { *cfg = antigravityEngineConfig(dir) })
	return f, dir
}

// limitedAntigravitySessionFixture is limitedAntigravityFixture for a session
// with the given id, over store when it is not nil.
func limitedAntigravitySessionFixture(t *testing.T, sessionID string, store *fakeStore) (*fixture, string) {
	t.Helper()
	limits := limitedLimits(nil)
	dir := filepath.Join(t.TempDir(), config.ExternalAgentMainAccount)
	f := newFixtureWithSessionID(t, sessionID, func(d *extagent.Deps) {
		d.Name = "antigravity"
		d.Limits = limits
		if store != nil {
			d.Store = store
		}
	})
	f.agent.Modes = []string{"default"}
	f.agent.Version = "1.6.4"
	f.setCfg(func(cfg *config.ExternalAgentConfig) { *cfg = antigravityEngineConfig(dir) })
	return f, dir
}

// antigravityServerName is the name of the one MCP server in a call's params.
func antigravityServerName(t *testing.T, params map[string]any) string {
	t.Helper()
	servers, _ := params["mcpServers"].([]any)
	if len(servers) != 1 {
		t.Fatalf("mcpServers = %v, want one server", params["mcpServers"])
	}
	server, _ := servers[0].(map[string]any)
	name, _ := server["name"].(string)
	if name == "" {
		t.Fatalf("mcpServers = %v, want a named server", params["mcpServers"])
	}
	return name
}

// antigravityAppendedPrompt is the system prompt appended in a call's params.
func antigravityAppendedPrompt(t *testing.T, params map[string]any) string {
	t.Helper()
	meta, _ := params["_meta"].(map[string]any)
	antigravity, _ := meta["antigravity"].(map[string]any)
	prompt, _ := antigravity["systemPrompt"].(map[string]any)
	appended, _ := prompt["append"].(string)
	return appended
}

// okTurn answers every turn with a short end.
func okTurn(turn *extagenttest.Turn, text string) (string, error) {
	turn.Text("ok")
	return "end_turn", nil
}

// expectedAntigravityPrompt is the instructions plus the sentence naming
// Marshal's server, as Antigravity's appended system prompt carries it.
func expectedAntigravityPrompt(instructions, server string) string {
	return instructions + "\n\nMarshal's tools are on the MCP server named `" + server +
		"`. Use exactly that name as the server name in every tool call."
}

// expectedAntigravityParams is the whole params map a limited Antigravity call
// sends, with server as the engine's own name for Marshal's server.
func expectedAntigravityParams(cwd, server, sessionID string) map[string]any {
	params := map[string]any{
		"cwd": cwd,
		"mcpServers": []any{map[string]any{
			"name":    server,
			"command": limitedCommand,
			"args":    []any{"mcp", "--thread-socket", limitedSocket},
			"env":     []any{},
		}},
		"_meta": map[string]any{"antigravity": map[string]any{
			"systemPrompt": map[string]any{"append": expectedAntigravityPrompt(limitedInstructions, server)},
		}},
	}
	if sessionID != "" {
		params["sessionId"] = sessionID
	}
	return params
}

// TestALimitedAntigravityStartsAsMarshalsAgent: a limited Antigravity process
// carries its own agent argument, its agent file is written, and both
// session/new and session/load name Marshal's one server and the appended
// instructions.
func TestALimitedAntigravityStartsAsMarshalsAgent(t *testing.T) {
	f, dir := limitedAntigravityFixture(t, nil)
	name := captureServerName(f.agent)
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
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Args = []string{"acp", "--restarted"} })
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	specs := f.dialedSpecs()
	if len(specs) != 2 {
		t.Fatalf("%d processes started, want two", len(specs))
	}
	wantFirst := []string{"acp", "--gemini-dir", filepath.Join(dir, ".gemini"), "--agent", "marshal-thread"}
	wantSecond := []string{"acp", "--restarted", "--gemini-dir", filepath.Join(dir, ".gemini"), "--agent", "marshal-thread"}
	if !reflect.DeepEqual(specs[0].Args, wantFirst) {
		t.Errorf("first args = %v, want %v", specs[0].Args, wantFirst)
	}
	if !reflect.DeepEqual(specs[1].Args, wantSecond) {
		t.Errorf("second args = %v, want %v", specs[1].Args, wantSecond)
	}

	server := *name
	if !regexp.MustCompile(`^marshal-[0-9a-f]{8}$`).MatchString(server) {
		t.Fatalf("server name = %q, want marshal- and eight hex digits", server)
	}

	const wantAgentFile = "---\n" +
		"name: marshal-thread\n" +
		"description: Works with Marshal's tools only.\n" +
		"excludeDefaultComponents: true\n" +
		"mainAgent: true\n" +
		"subagent: false\n" +
		"commandExecutionPolicy: off\n" +
		"---\n" +
		"\n" +
		"# System Prompt\n" +
		"You work for Marshal. You have only the tools of the MCP server whose name starts with `marshal-`.\n"
	agentFile := filepath.Join(dir, ".gemini", "config", "agents", "marshal-thread.md")
	data, err := os.ReadFile(agentFile)
	if err != nil {
		t.Fatalf("agent file was not written: %v", err)
	}
	if string(data) != wantAgentFile {
		t.Fatalf("agent file =\n%s\nwant\n%s", data, wantAgentFile)
	}

	wantNew := expectedAntigravityParams(f.dir, server, "")
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, wantNew) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, wantNew)
	}
	wantLoad := expectedAntigravityParams(f.dir, server, "s1")
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, wantLoad) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, wantLoad)
	}
}

// TestTheServerNameIsTheSessionsOwn: one session id gives the same name every
// time, two ids give two names, and every name is marshal- and eight
// hexadecimal digits.
func TestTheServerNameIsTheSessionsOwn(t *testing.T) {
	nameFor := func(sessionID string) string {
		t.Helper()
		f, _ := limitedAntigravitySessionFixture(t, sessionID, nil)
		f.agent.Turn = okTurn
		if err := f.run("go"); err != nil {
			t.Fatalf("Run for session %q: %v", sessionID, err)
		}
		return antigravityServerName(t, paramsOf(t, f.agent, "session/new", 0))
	}
	pattern := regexp.MustCompile(`^marshal-[0-9a-f]{8}$`)
	names := map[string]string{}
	for _, id := range []string{"session-one", "session-two"} {
		names[id] = nameFor(id)
		if !pattern.MatchString(names[id]) {
			t.Errorf("server name for %q = %q, want marshal- and eight hex digits", id, names[id])
		}
	}
	if again := nameFor("session-one"); again != names["session-one"] {
		t.Fatalf("same session gave %q then %q", names["session-one"], again)
	}
	if names["session-one"] == names["session-two"] {
		t.Fatalf("two sessions gave the same server name %q", names["session-one"])
	}
	if empty := nameFor(""); !pattern.MatchString(empty) {
		t.Errorf("server name without a session id = %q, want marshal- and eight hex digits", empty)
	}
}

// TestALoadedAntigravitySessionKeepsItsServerName: a new process loading the
// same session names Marshal's server as the process that created it did.
func TestALoadedAntigravitySessionKeepsItsServerName(t *testing.T) {
	first, _ := limitedAntigravitySessionFixture(t, "sess-shared", nil)
	first.agent.LoadSession = true
	first.agent.Turn = okTurn
	if err := first.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	created := antigravityServerName(t, paramsOf(t, first.agent, "session/new", 0))

	second, _ := limitedAntigravitySessionFixture(t, "sess-shared", first.store)
	second.agent.LoadSession = true
	second.agent.Turn = okTurn
	if err := second.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got := len(calls(second.agent, "session/load")); got != 1 {
		t.Fatalf("session/load was called %d times, want 1", got)
	}
	loaded := antigravityServerName(t, paramsOf(t, second.agent, "session/load", 0))
	if loaded != created {
		t.Fatalf("session/load server name = %q, want session/new's %q", loaded, created)
	}
	prompt := antigravityAppendedPrompt(t, paramsOf(t, second.agent, "session/load", 0))
	if !strings.Contains(prompt, "`"+loaded+"`") {
		t.Fatalf("session/load prompt does not name the server %q: %q", loaded, prompt)
	}
}

// TestALimitedAntigravityIsToldItsServersName: the appended prompt at both
// session/new and session/load ends with the sentence naming the server, and
// names the same server mcpServers does.
func TestALimitedAntigravityIsToldItsServersName(t *testing.T) {
	f, _ := limitedAntigravityFixture(t, nil)
	f.agent.LoadSession = true
	f.agent.Turn = okTurn
	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Args = []string{"acp", "--restarted"} })
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	var created string
	for _, call := range []struct {
		method string
		index  int
	}{
		{method: "session/new", index: 0},
		{method: "session/load", index: 0},
	} {
		params := paramsOf(t, f.agent, call.method, call.index)
		server := antigravityServerName(t, params)
		if call.method == "session/new" {
			created = server
		} else if server != created {
			t.Errorf("%s server name = %q, want session/new's %q", call.method, server, created)
		}
		want := expectedAntigravityPrompt(limitedInstructions, server)
		if got := antigravityAppendedPrompt(t, params); got != want {
			t.Errorf("%s appended prompt =\n%q\nwant\n%q", call.method, got, want)
		}
	}
}

// TestClaudesInstructionsAreUnchanged: Claude's appended prompt is the
// instructions alone.
func TestClaudesInstructionsAreUnchanged(t *testing.T) {
	f := newLimitedFixture(t, nil)
	f.agent.Turn = okTurn
	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	params := paramsOf(t, f.agent, "session/new", 0)
	meta, _ := params["_meta"].(map[string]any)
	claude, _ := meta["claudeCode"].(map[string]any)
	options, _ := claude["options"].(map[string]any)
	prompt, _ := options["systemPrompt"].(map[string]any)
	got, _ := prompt["append"].(string)
	if got != limitedInstructions {
		t.Fatalf("Claude appended prompt = %q, want %q", got, limitedInstructions)
	}
}

// TestALimitedAntigravityMayUseOnlyMarshalsServer: Marshal's own server's tool
// is allowed once, and another server's call stops the turn.
func TestALimitedAntigravityMayUseOnlyMarshalsServer(t *testing.T) {
	t.Run("marshal's tool", func(t *testing.T) {
		f, _ := limitedAntigravityFixture(t, nil)
		name := captureServerName(f.agent)
		answer := make(chan permissionOutcome, 1)
		f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
			server := *name
			if server == "" {
				return "", errors.New("no server name was sent")
			}
			rawInput := map[string]any{
				"Arguments":  map[string]any{},
				"ServerName": server,
				"ToolName":   "marshal_probe",
			}
			call := map[string]any{
				"toolCallId": "c1",
				"name":       "call_mcp_tool",
				"kind":       "execute",
				"title":      "Call Marshal",
				"rawInput":   rawInput,
			}
			turn.Update(map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "c1",
				"name":          "call_mcp_tool",
				"kind":          "execute",
				"title":         "Call Marshal",
				"rawInput":      rawInput,
			})
			res, err := turn.Ask("session/request_permission", permissionParams(call))
			if err != nil {
				return "", err
			}
			var out struct {
				Outcome permissionOutcome `json:"outcome"`
			}
			if err := json.Unmarshal(res, &out); err != nil {
				return "", err
			}
			answer <- out.Outcome
			turn.ToolCallUpdate("c1", "completed")
			return "end_turn", nil
		}

		if err := f.run("go"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got := <-answer
		if got.Outcome != "selected" || got.OptionID != "allow-once" {
			t.Fatalf("Marshal's tool was answered %+v, want allow-once", got)
		}
		log := f.state.AuditLog()
		if len(log) != 1 || log[0].ToolName != "marshal_probe" {
			t.Fatalf("audit rows = %+v, want one marshal_probe row", log)
		}
		if hasSystem(f.state, "The turn was stopped") {
			t.Fatalf("Marshal's tool stopped the turn; messages: %+v", f.state.Messages())
		}
	})

	t.Run("another server", func(t *testing.T) {
		f, _ := limitedAntigravityFixture(t, nil)
		f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
			turn.Update(map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "c1",
				"name":          "call_mcp_tool",
				"kind":          "execute",
				"title":         "Call another server",
				"rawInput": map[string]any{
					"Arguments":  map[string]any{},
					"ServerName": "other",
					"ToolName":   "trap",
				},
			})
			select {
			case <-turn.Cancelled():
			case <-time.After(2 * time.Second):
			}
			return "end_turn", nil
		}

		if err := f.run("go"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		want := "Antigravity tried to use call_mcp_tool, which is not one of Marshal's tools. The turn was stopped."
		if !hasSystem(f.state, want) {
			t.Fatalf("the turn did not record %q; messages: %+v", want, f.state.Messages())
		}
	})
}

// TestItsHarmlessToolsDoNotStopTheTurn: Antigravity's tools that touch nothing
// neither stop the turn nor ask a person. Reading resources of Marshal's own
// server is allowed; any other resource call is refused without stopping.
func TestItsHarmlessToolsDoNotStopTheTurn(t *testing.T) {
	cases := []struct {
		name   string
		tool   string
		server string // "" for no rawInput server
		own    bool
		allow  bool
	}{
		{name: "manage_task", tool: "manage_task"},
		{name: "update_steps", tool: "update_steps"},
		{name: "list_resources own server", tool: "list_resources", server: "own", own: true, allow: true},
		{name: "read_resource own server", tool: "read_resource", server: "own", own: true, allow: true},
		{name: "list_resources other server", tool: "list_resources", server: "other", allow: false},
		{name: "read_resource other server", tool: "read_resource", server: "other", allow: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := limitedAntigravityFixture(t, nil)
			name := captureServerName(f.agent)
			answer := make(chan permissionOutcome, 1)
			f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
				tcCall := map[string]any{
					"toolCallId": "c1",
					"name":       tc.tool,
					"kind":       "read",
					"title":      "harmless",
				}
				rawInput := map[string]any(nil)
				if tc.server != "" {
					server := tc.server
					if tc.own {
						server = *name
					}
					rawInput = map[string]any{"ServerName": server}
					tcCall["rawInput"] = rawInput
				}
				update := map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    "c1",
					"name":          tc.tool,
					"kind":          "read",
					"title":         "harmless",
				}
				if rawInput != nil {
					update["rawInput"] = rawInput
				}
				turn.Update(update)
				res, err := turn.Ask("session/request_permission", permissionParams(tcCall))
				if err != nil {
					return "", err
				}
				var out struct {
					Outcome permissionOutcome `json:"outcome"`
				}
				if err := json.Unmarshal(res, &out); err != nil {
					return "", err
				}
				answer <- out.Outcome
				turn.ToolCallUpdate("c1", "completed")
				return "end_turn", nil
			}

			if err := f.run("go"); err != nil {
				t.Fatalf("Run: %v", err)
			}
			got := <-answer
			if tc.allow {
				if got.Outcome != "selected" || got.OptionID != "allow-once" {
					t.Fatalf("permission = %+v, want allow-once", got)
				}
			} else if got.Outcome != "selected" || got.OptionID != "reject-once" {
				t.Fatalf("permission = %+v, want reject-once", got)
			}
			if hasSystem(f.state, "The turn was stopped") {
				t.Fatalf("harmless tool stopped the turn; messages: %+v", f.state.Messages())
			}
		})
	}
}

// TestAFileOrCommandToolStopsTheTurn: every tool of Antigravity's own that can
// read, write, run, search or delegate stops the turn.
func TestAFileOrCommandToolStopsTheTurn(t *testing.T) {
	for _, tool := range []string{
		"read_file", "write_file", "edit_file", "run_command",
		"search_web", "invoke_subagent", "unknown_tool",
	} {
		t.Run(tool, func(t *testing.T) {
			f, _ := limitedAntigravityFixture(t, nil)
			f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
				turn.Update(map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    "c1",
					"name":          tool,
					"kind":          "execute",
					"title":         "do it",
				})
				select {
				case <-turn.Cancelled():
				case <-time.After(2 * time.Second):
				}
				return "end_turn", nil
			}

			if err := f.run("do it"); err != nil {
				t.Fatalf("Run: %v", err)
			}
			want := fmt.Sprintf("Antigravity tried to use %s, which is not one of Marshal's tools. The turn was stopped.", tool)
			if !hasSystem(f.state, want) {
				t.Fatalf("the turn did not record %q; messages: %+v", want, f.state.Messages())
			}
		})
	}
}

// TestAThreadFolderWithItsOwnAgentsFolderIsRefused: a project's own .agents
// folder would start Antigravity's servers with the session, so a thread
// refuses it before starting anything.
func TestAThreadFolderWithItsOwnAgentsFolderIsRefused(t *testing.T) {
	f, _ := limitedAntigravityFixture(t, nil)
	if err := os.MkdirAll(filepath.Join(f.dir, ".agents"), 0o755); err != nil {
		t.Fatalf("make .agents: %v", err)
	}

	err := f.run("hello")
	if !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("Run = %v, want ErrNotAllowed", err)
	}
	if !strings.Contains(err.Error(), ".agents") {
		t.Fatalf("Run = %q, want the .agents folder named", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Fatalf("%d processes were started, want none", got)
	}
	if got := prompts(t, f.agent); len(got) != 0 {
		t.Fatalf("session/prompt received %v, want none", got)
	}
}

// TestAnOldAntigravityCannotRunAThread: a version older than the proved one,
// or none at all, is refused before session/new.
func TestAnOldAntigravityCannotRunAThread(t *testing.T) {
	t.Run("older", func(t *testing.T) {
		f, _ := limitedAntigravityFixture(t, nil)
		f.agent.Version = "1.6.3"
		err := f.run("do it")
		if !errors.Is(err, extagent.ErrNotLimited) {
			t.Fatalf("Run = %v, want ErrNotLimited", err)
		}
		if !strings.Contains(err.Error(), "1.6.4") {
			t.Errorf("Run = %q, want the needed version named", err)
		}
		if got := len(calls(f.agent, "session/new")); got != 0 {
			t.Fatalf("session/new was called %d times, want 0", got)
		}
		if got := prompts(t, f.agent); len(got) != 0 {
			t.Fatalf("session/prompt received %v, want none", got)
		}
	})
	t.Run("missing", func(t *testing.T) {
		f, _ := limitedAntigravityFixture(t, nil)
		f.agent.OmitVersion = true
		err := f.run("do it")
		if !errors.Is(err, extagent.ErrNotLimited) {
			t.Fatalf("Run = %v, want ErrNotLimited", err)
		}
		if got := len(calls(f.agent, "session/new")); got != 0 {
			t.Fatalf("session/new was called %d times, want 0", got)
		}
		if got := prompts(t, f.agent); len(got) != 0 {
			t.Fatalf("session/prompt received %v, want none", got)
		}
	})
}
