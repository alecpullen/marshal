package daemon_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui"
	"marshal/internal/app/tui/fleet"
	"marshal/internal/fleetclient"
	"marshal/internal/launch"
	"marshal/web/bridge/contract"
)

// TestTheFleetOpensAnAgentAndLeavesItRunning is W4 against a real bridge: the
// fleet screen opens a spawned agent's session, quitting that session screen
// leaves the agent's run in flight, and the fleet comes back on the agent's
// row.
func TestTheFleetOpensAnAgentAndLeavesItRunning(t *testing.T) {
	// The agent's one turn holds on the gate, so its run is still in flight
	// when the fleet loop returns.
	gate := make(chan struct{})
	fixture := newProviderFixture(t, []scriptedTurn{{Text: "the agent's reply", gate: gate}})
	fixture.useProvider(t)
	h := newDaemonHarness(t)
	ctx := callCtx(t)

	agentID, _ := spawnFleetAgent(t, h, ctx)
	agent, ok := h.ws.Agent(agentID)
	if !ok {
		t.Fatalf("agent %s has no record", agentID)
	}
	// A decoy row lands before the agent's, so the fleet's default cursor sits
	// somewhere other than the agent: "the cursor came back to the agent's row"
	// is then told apart from "the cursor never moved off row one".
	if decoyID, _ := spawnFleetAgent(t, h, ctx); decoyID == agentID {
		t.Fatalf("the decoy spawned as %q, the agent's own id", agentID)
	}

	var (
		fleetPasses int
		viewer      *attachment
		runID       string
		promptErr   = make(chan error, 1)
	)

	runner := func(_ context.Context, m tea.Model, _ io.Writer) launch.ProgramResult {
		switch model := m.(type) {
		case fleet.Model:
			fleetPasses++
			if fleetPasses == 1 {
				// The decoy was spawned second, and lands on the earlier row
				// through the inbox's ordering, so a first pass already on
				// the agent's row means the roster put no row before it and
				// the restored cursor below would prove nothing.
				if got := fleetSelected(t, model); got == agentID {
					t.Fatalf("the first fleet pass selected the agent %q already: the roster has no row before it", agentID)
				}
				// The operator opens the agent's row: this is the target the
				// screen's key produces for it.
				return launch.ProgramResult{Open: fleet.Target{
					AgentID:   agentID,
					AgentName: agent.Name,
					Root:      h.root,
				}}
			}
			// Back on the fleet, the agent is the selected row.
			if got := fleetSelected(t, loadedFleet(t, model)); got != agentID {
				t.Errorf("the fleet came back with %q selected, want the agent %q", got, agentID)
			}
			return launch.ProgramResult{}

		case tui.Model:
			if got := model.AgentSession(); got != agentID {
				t.Errorf("the session screen is agent %q's, want %q", got, agentID)
			}
			// A second viewer starts the agent's turn: the reply is gated, so
			// the run outlives the session screen below.
			viewer = attachAgent(t, h, agentID)
			t.Cleanup(viewer.close)
			promptCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			t.Cleanup(cancel)
			opened := viewer
			go func() {
				_, err := opened.session.Prompt(promptCtx, acpwire.PromptParams{Text: "work while the fleet watches"})
				promptErr <- err
			}()
			waitFor(t, func() error {
				run := viewer.session.Status().Run
				if run == nil {
					return errNoRun
				}
				runID = run.ID
				return nil
			})
			// The quit: the run stays where it is.
			return launch.ProgramResult{}
		}
		t.Fatalf("the fleet loop ran a %T", m)
		return launch.ProgramResult{}
	}

	if err := launch.Fleet(ctx, io.Discard, h.socket, launch.WithProgramRunner(runner)); err != nil {
		t.Fatalf("Fleet: %v", err)
	}
	if fleetPasses != 2 {
		t.Fatalf("the fleet ran %d times, want 2", fleetPasses)
	}

	// The agent's run is still in flight. The viewer's check below is kept for
	// what the fleet's row cannot say: the identity of the run. The fleet's own
	// `running` is checked beside it, because the bridge follows the agent's
	// session (P5 plan 4c), so a viewer's turn reaches its connection and the
	// row is `running` while the gate holds the reply.
	if viewer == nil {
		t.Fatal("the session screen never opened a viewer")
	}
	run := viewer.session.Status().Run
	if run == nil {
		t.Fatal("the agent's run ended with the fleet loop, want it in flight")
	}
	if run.ID != runID {
		t.Fatalf("the run in flight is %q, want %q", run.ID, runID)
	}

	// The stream outlives the wait below: run() returns when its context
	// ends, and a dead stream freezes State at its last value, so callCtx's
	// 60s would leave the rows below to a stale read. Close is the teardown.
	client := fleetclient.New(fleetclient.Socket(h.socket))
	client.Start(context.Background())
	defer client.Close()
	waitFor(t, func() error {
		agents := client.State().Agents
		if len(agents) == 0 {
			return errors.New("the fleet lists no agents")
		}
		for _, row := range agents {
			if row.ID != agentID {
				continue
			}
			if row.Status != contract.AgentRunning {
				return fmt.Errorf("the fleet lists the agent %q, want %q", row.Status, contract.AgentRunning)
			}
			return nil
		}
		return fmt.Errorf("agent %s is not among the fleet's %d agents", agentID, len(agents))
	})

	// Opening the gate serves the reply, which ends the run as done.
	close(gate)
	waitOutcome(t, viewer, runID, acpwire.RunDone)
	waitPrompt(t, promptErr)
}

// errNoRun reports a session with no run in flight yet.
var errNoRun = errors.New("the agent's run has not started")

// fleetSelected is the row the fleet screen's cursor is on. The start
// selection lands the first time the screen lays its rows out, which a filter
// opened and closed does without moving the cursor or opening anything.
func fleetSelected(t *testing.T, m fleet.Model) string {
	t.Helper()
	for _, key := range []tea.KeyPressMsg{
		{Code: '/', Text: "/"}, // open the filter
		{Code: tea.KeyEsc},     // clear it, and lay the rows out again
	} {
		next, _ := m.Update(key)
		got, ok := next.(fleet.Model)
		if !ok {
			t.Fatalf("the fleet model updated to %T, want fleet.Model", next)
		}
		m = got
	}
	return m.Selected()
}

// loadedFleet is the fleet screen after its client's first read, as the real
// program shows it. A program runner is handed the screen before it has run, and
// a session screen that returns at once can get there before that read does, so
// this runs the screen's own commands until its cursor lands on a row or ten
// seconds pass.
func loadedFleet(t *testing.T, m fleet.Model) fleet.Model {
	t.Helper()
	msgs := make(chan tea.Msg, 64)
	run := func(cmd tea.Cmd) {
		if cmd != nil {
			go func() { msgs <- cmd() }()
		}
	}
	run(m.Init())
	deadline := time.After(10 * time.Second)
	for fleetSelected(t, m) == "" {
		select {
		case msg := <-msgs:
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, cmd := range batch {
					run(cmd)
				}
				continue
			}
			next, cmd := m.Update(msg)
			m = next.(fleet.Model)
			run(cmd)
		case <-deadline:
			t.Error("the fleet screen listed no row within ten seconds")
			return m
		}
	}
	return m
}
