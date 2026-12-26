package extagent_test

import (
	"context"
	"reflect"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
)

// runWorkerTurn runs one turn that carries a factory step's driver, so the
// engine opens its session the way a factory worker's is opened.
func runWorkerTurn(t *testing.T, f *fixture, goal string) error {
	t.Helper()
	ctx := acpwire.WithUsageDriver(context.Background(), acpwire.UsageDriver{ItemID: "item-1"})
	return f.waitTurn(t, f.runAsync(ctx, goal))
}

// workerOptions is the options a factory worker's Claude session is sent.
func workerOptions() map[string]any {
	return map[string]any{"claudeCode": map[string]any{"options": map[string]any{
		"settingSources":  []any{"project", "local"},
		"strictMcpConfig": true,
	}}}
}

// expectedWorkerParams is the whole params map a factory worker's session call
// sends: Marshal's one server and the worker's options.
func expectedWorkerParams(cwd, sessionID string) map[string]any {
	params := expectedServerParams(cwd, sessionID)
	params["_meta"] = workerOptions()
	return params
}

func TestWorkerLoadsOnlyTheProjectsSetup(t *testing.T) {
	f := newServerFixture(t, nil)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := runWorkerTurn(t, f, "first"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := expectedWorkerParams(f.dir, "")
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, want)
	}
}

func TestWorkerOptionsAreSentOnLoad(t *testing.T) {
	f := newServerFixture(t, nil)
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := runWorkerTurn(t, f, "first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	// A changed argument makes the next turn start a new process, which loads
	// the stored session.
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Args = []string{"--restarted"} })
	if err := runWorkerTurn(t, f, "second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	want := expectedWorkerParams(f.dir, "s1")
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, want)
	}
}

func TestPersonsSessionKeepsTheirSetup(t *testing.T) {
	f := newServerFixture(t, nil)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := expectedServerParams(f.dir, "")
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, want)
	}
}

func TestWorkerOnAnotherAgentIsUnchanged(t *testing.T) {
	f := newServerFixture(t, nil)
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = "codex-acp" })
	f.agent.Version = "0.119.2"
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := runWorkerTurn(t, f, "first"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := expectedServerParams(f.dir, "")
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, want)
	}
}

// A person's session opened without a driver is not reused for a factory
// turn: the turn reopens the process so the worker's options take effect.
func TestWorkerTurnAfterPersonsSessionReopens(t *testing.T) {
	f := newServerFixture(t, nil)
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if err := runWorkerTurn(t, f, "second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	want := expectedWorkerParams(f.dir, "s1")
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, want)
	}
}

// A worker's session is not reused for a person's turn either: the turn
// reopens the process with the person's own setup.
func TestPersonsTurnAfterWorkerSessionReopens(t *testing.T) {
	f := newServerFixture(t, nil)
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := runWorkerTurn(t, f, "first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	want := expectedServerParams(f.dir, "s1")
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, want)
	}
}

// The reopen does not depend on having Marshal's server: with no server a
// worker's session is still reopened for a person's turn, so the person's turn
// loads their own setup rather than the worker's.
func TestPersonsTurnAfterWorkerSessionReopensWithNoServer(t *testing.T) {
	f := newFixtureWith(t, func(d *extagent.Deps) { d.Server = nil })
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = "claude-agent-acp" })
	f.agent.Version = "0.119.2"
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := runWorkerTurn(t, f, "first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	want := map[string]any{"cwd": f.dir, "sessionId": "s1", "mcpServers": []any{}}
	if got := paramsOf(t, f.agent, "session/load", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/load params =\n%v\nwant\n%v", got, want)
	}
}

// An agent with no worker form is opened the same way whoever the turn is for:
// changing driver does not restart its process or lose its session.
func TestAnotherAgentKeepsItsProcessAcrossDriverChanges(t *testing.T) {
	f := newServerFixture(t, nil)
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = "codex-acp" })
	f.agent.Version = "0.119.2"
	f.agent.LoadSession = false
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if err := runWorkerTurn(t, f, "second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if err := f.run("third"); err != nil {
		t.Fatalf("third Run: %v", err)
	}
	if f.dials != 1 {
		t.Fatalf("dialed %d times, want 1: the process was restarted for the driver change", f.dials)
	}
	if got := len(calls(f.agent, "session/new")); got != 1 {
		t.Fatalf("session/new called %d times, want 1: the agent lost its session for the driver change", got)
	}
}

func TestLimitsWinOverWorker(t *testing.T) {
	f := newLimitedFixture(t, nil)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := runWorkerTurn(t, f, "first"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := expectedLimitsParams(f.dir, "")
	if got := paramsOf(t, f.agent, "session/new", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("session/new params =\n%v\nwant\n%v", got, want)
	}
}
