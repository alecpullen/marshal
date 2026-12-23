package extagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
	"marshal/internal/interaction"
)

const (
	serverCommand = "/usr/local/bin/marshal"
	serverSocket  = "/tmp/marshal-tools/tools.sock"
)

// testServer is the Server an ordinary test session is given.
func testServer() *extagent.Server {
	return &extagent.Server{
		Command: serverCommand,
		Args:    []string{"mcp", "--tools-socket", serverSocket},
	}
}

// newServerFixture is an ordinary session whose agent is the proved Claude
// adapter and which is given Marshal's tool server.
func newServerFixture(t *testing.T, server *extagent.Server) *fixture {
	t.Helper()
	if server == nil {
		server = testServer()
	}
	f := newFixtureWith(t, func(d *extagent.Deps) {
		d.Server = server
	})
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = "claude-agent-acp" })
	f.agent.Version = "0.119.2"
	return f
}

// expectedServerParams is the whole params map an ordinary session with the
// server sends: the server entry and nothing of the limits' _meta.
func expectedServerParams(cwd, sessionID string) map[string]any {
	params := map[string]any{
		"cwd": cwd,
		"mcpServers": []any{map[string]any{
			"name":    extagent.ThreadServer,
			"command": serverCommand,
			"args":    []any{"mcp", "--tools-socket", serverSocket},
			"env":     []any{},
		}},
	}
	if sessionID != "" {
		params["sessionId"] = sessionID
	}
	return params
}

func TestServerIsSentOnNewAndLoad(t *testing.T) {
	f := newServerFixture(t, nil)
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
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, expectedServerParams(f.dir, "")) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, expectedServerParams(f.dir, ""))
	}
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, expectedServerParams(f.dir, "s1")) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, expectedServerParams(f.dir, "s1"))
	}
}

func TestNoServerIsUnchanged(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("first"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := map[string]any{"cwd": f.dir, "mcpServers": []any{}}
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, want)
	}
}

func TestLimitsWinOverServer(t *testing.T) {
	limits := limitedLimits(nil)
	f := newFixtureWith(t, func(d *extagent.Deps) {
		d.Limits = limits
		d.Server = testServer()
	})
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = "claude-agent-acp" })
	f.agent.Version = "0.119.2"
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("first"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := expectedLimitsParams(f.dir, "")
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, want)
	}
}

func TestServerProblemDoesNotStopTheTurn(t *testing.T) {
	prepareSaid := 0
	server := testServer()
	server.Prepare = func(context.Context) string {
		prepareSaid++
		return "Marshal's factory tools are not available: unavailable."
	}
	server.Connected = func(context.Context) error { return errors.New("not connected") }
	f := newServerFixture(t, server)
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("first"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := len(prompts(t, f.agent)); got != 1 {
		t.Fatalf("the prompt was sent %d times, want 1", got)
	}
	if prepareSaid != 1 {
		t.Fatalf("Prepare ran %d times, want 1", prepareSaid)
	}
	if !hasText(f.state, "Marshal's factory tools are not available: unavailable.") {
		t.Fatal("the transcript lacks Prepare's sentence")
	}
	if !hasText(f.state, "did not connect to Marshal's tools, so it works without them.") {
		t.Fatal("the transcript lacks the connection notice")
	}
	// A second process of the same engine repeats neither sentence.
	before := countText(f.state, "Marshal's factory tools are not available: unavailable.")
	connectBefore := countText(f.state, "did not connect to Marshal's tools, so it works without them.")
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Args = []string{"--restarted"} })
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got := countText(f.state, "Marshal's factory tools are not available: unavailable."); got != before {
		t.Fatalf("Prepare's sentence appeared %d times, want %d", got, before)
	}
	if got := countText(f.state, "did not connect to Marshal's tools, so it works without them."); got != connectBefore {
		t.Fatalf("the connection notice appeared %d times, want %d", got, connectBefore)
	}
}

// countText is how many session messages contain text.
func countText(state *session.State, text string) int {
	n := 0
	for _, message := range state.Messages() {
		if strings.Contains(message.Content, text) {
			n++
		}
	}
	return n
}

// admitDuringTurn runs one turn in which the agent calls AdmitTool, answering
// the approval card with approved when it appears.
func admitDuringTurn(t *testing.T, f *fixture, approve *bool) error {
	t.Helper()
	var result error
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		done := make(chan error, 1)
		go func() {
			done <- f.engine.AdmitTool(context.Background(), "factory_create_draft",
				"Create a factory draft: Add the thing", json.RawMessage(`{"title":"Add the thing"}`))
		}()
		if approve != nil {
			pending := awaitPendingApproval(t, f.state)
			pending.Respond(session.UserApprovalDecision{Approved: *approve})
		}
		select {
		case err := <-done:
			result = err
			return "end_turn", nil
		case <-time.After(2 * time.Second):
			t.Fatal("AdmitTool did not return")
			return "", nil
		}
	}
	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return result
}

func awaitPendingApproval(t *testing.T, state *session.State) *session.PendingToolCall {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := state.PendingApproval(); pending != nil {
			return pending
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no approval card appeared")
	return nil
}

func TestAdmitTool(t *testing.T) {
	t.Run("Ask denies and asks nobody", func(t *testing.T) {
		f := newServerFixture(t, nil)
		f.agent.Modes = []string{"ask", "act"}
		f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.AskMode = "ask" })
		f.ask(t)
		err := admitDuringTurn(t, f, nil)
		if !errors.Is(err, extagent.ErrToolDenied) {
			t.Fatalf("AdmitTool = %v, want ErrToolDenied", err)
		}
		if pending := f.state.PendingApproval(); pending != nil {
			t.Fatalf("an approval was raised in Ask: %+v", pending)
		}
	})

	t.Run("Edit asks and both answers hold", func(t *testing.T) {
		for _, approved := range []bool{true, false} {
			f := newServerFixture(t, nil)
			f.act(t)
			got := approved
			err := admitDuringTurn(t, f, &got)
			if approved && err != nil {
				t.Fatalf("AdmitTool after approval = %v, want nil", err)
			}
			if !approved && !errors.Is(err, extagent.ErrToolDenied) {
				t.Fatalf("AdmitTool after refusal = %v, want ErrToolDenied", err)
			}
			if !approved && !strings.Contains(err.Error(), "The person refused this.") {
				t.Fatalf("AdmitTool refusal = %q, want the person's refusal named", err)
			}
		}
	})

	t.Run("Auto runs without a card", func(t *testing.T) {
		f := newServerFixture(t, nil)
		on := true
		if _, err := f.state.ApplyInteraction(interaction.Patch{Auto: &on}); err != nil {
			t.Fatal(err)
		}
		if err := admitDuringTurn(t, f, nil); err != nil {
			t.Fatalf("AdmitTool in Auto = %v, want nil", err)
		}
		if pending := f.state.PendingApproval(); pending != nil {
			t.Fatalf("Auto showed a card: %+v", pending)
		}
	})

	t.Run("an MCP deny policy wins in Auto", func(t *testing.T) {
		f := newServerFixture(t, nil)
		f.state.Config.MCP.Policies = map[string]string{
			"mcp.marshal-studio.factory_create_draft": "deny",
		}
		on := true
		if _, err := f.state.ApplyInteraction(interaction.Patch{Auto: &on}); err != nil {
			t.Fatal(err)
		}
		err := admitDuringTurn(t, f, nil)
		if !errors.Is(err, extagent.ErrToolDenied) {
			t.Fatalf("AdmitTool under a deny policy = %v, want ErrToolDenied", err)
		}
	})

	t.Run("an MCP allow policy skips the card in Edit", func(t *testing.T) {
		f := newServerFixture(t, nil)
		f.act(t)
		f.state.Config.MCP.Policies = map[string]string{
			"mcp.marshal-studio.factory_create_draft": "allow",
		}
		if err := admitDuringTurn(t, f, nil); err != nil {
			t.Fatalf("AdmitTool under an allow policy = %v, want nil", err)
		}
	})
}

func TestAdmitToolNeedsATurn(t *testing.T) {
	f := newServerFixture(t, nil)
	err := f.engine.AdmitTool(context.Background(), "factory_create_draft", "Create a factory draft: Add the thing", nil)
	if !errors.Is(err, extagent.ErrToolDenied) || !strings.Contains(err.Error(), "No turn is running.") {
		t.Fatalf("AdmitTool outside a turn = %v, want ErrToolDenied with No turn is running.", err)
	}

	// Stopping the turn withdraws the card.
	f.act(t)
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		admitted := make(chan error, 1)
		go func() {
			admitted <- f.engine.AdmitTool(context.Background(), "factory_create_draft",
				"Create a factory draft: Add the thing", json.RawMessage(`{}`))
		}()
		pending := awaitPendingApproval(t, f.state)
		close(started)
		_ = pending
		cancel()
		select {
		case err := <-admitted:
			if !errors.Is(err, extagent.ErrToolDenied) {
				t.Errorf("AdmitTool on a stopped turn = %v, want ErrToolDenied", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("AdmitTool did not return when the turn stopped")
		}
		return "cancelled", nil
	}
	_ = f.waitTurn(t, f.runAsync(ctx, "go"))
	<-started
}

func TestMarshalToolIsAskedOnce(t *testing.T) {
	ask := func(toolCall map[string]any, prepare func(*fixture)) permissionOutcome {
		t.Helper()
		f := newServerFixture(t, nil)
		if prepare != nil {
			prepare(f)
		}
		answer := make(chan permissionOutcome, 1)
		f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
			raw, err := turn.Ask("session/request_permission", permissionParams(toolCall))
			if err != nil {
				return "", err
			}
			var out struct {
				Outcome permissionOutcome `json:"outcome"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				return "", err
			}
			answer <- out.Outcome
			return "end_turn", nil
		}
		if err := f.run("go"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if pending := f.state.PendingApproval(); pending != nil {
			t.Fatalf("a card was shown for %v: %+v", toolCall["title"], pending)
		}
		return <-answer
	}
	askMode := func(f *fixture) {
		f.agent.Modes = []string{"ask", "act"}
		f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.AskMode = "ask" })
		f.ask(t)
	}

	// Marshal's own tool is allowed once, with no card, even in Ask.
	got := ask(map[string]any{
		"toolCallId": "c1",
		"kind":       "execute",
		"title":      "Call Marshal",
		"rawInput":   map[string]any{"command": "factory_create_draft"},
		"_meta":      map[string]any{"claudeCode": map[string]any{"toolName": "mcp__marshal__factory_create_draft"}},
	}, askMode)
	if got.Outcome != "selected" || got.OptionID != "allow-once" {
		t.Fatalf("Marshal's tool was answered %+v, want allow-once", got)
	}

	// Another server's tool is judged as today: an unreadable command in Ask is
	// refused.
	got = ask(map[string]any{
		"toolCallId": "c2",
		"kind":       "execute",
		"title":      "Call another server",
		"rawInput":   map[string]any{"command": "echo 'unclosed"},
		"_meta":      map[string]any{"claudeCode": map[string]any{"toolName": "mcp__other__x"}},
	}, askMode)
	if got.Outcome != "selected" || got.OptionID != "reject-once" {
		t.Fatalf("another server's tool was answered %+v, want reject-once", got)
	}

	// Bash is judged as today: in Ask it needs Act.
	got = ask(map[string]any{
		"toolCallId": "c3",
		"kind":       "execute",
		"title":      "Run a command",
		"rawInput":   map[string]any{"command": "rm -rf build"},
	}, askMode)
	if got.Outcome != "selected" || got.OptionID != "reject-once" {
		t.Fatalf("Bash was answered %+v, want reject-once", got)
	}
}
