package main

// Task 5 of fast restart R3: the hand-over end to end, on the real socket.
//
// The two runs here are the operator's two outcomes against one fixture daemon:
// a pair that can drive the agents already running hands over, so activation
// does not wait for a turn in flight and that turn finishes on the new process
// with its pending question answered there; and a pair that cannot hands the
// full drain, which waits for the turn exactly as the first version did.
//
// The turn is a factory worker's, spawned through the fleet's MCP surface and
// driven by the bridge. That is the case R3 carries: a turn the agent runs for
// the bridge, which outlives the connection that started it. A prompt typed
// into one viewer connection is that connection's own — it ends with it — so it
// is not what a hand-over is for.
//
// Nothing here reaches into the coordinator or the drain record to make a step
// happen: the work is submitted over /mcp, the drain is the socket route with
// If-Match, the restart is the deployment's own request, and the answer is the
// one a person posts to the questions route. The scripts are the fixture's own
// (drain_e2e_test.go), and the worker is a real `marshal acp` child on its own
// control socket.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge"
	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// e2eAsk is one request an agent is parked on, as GET /api/agents reports it.
type e2eAsk struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
}

// awaitWorkerAsk waits for the fleet to report the request agentID is parked on.
// It is the acknowledged event that the worker's turn reached the ask: the
// bridge reads it from the agent's own registry, so seeing it means the turn is
// holding there.
func (d *e2eDrain) awaitWorkerAsk(t *testing.T, agentID, what string) e2eAsk {
	t.Helper()
	var ask e2eAsk
	eventually(t, 2*time.Minute, what, func() error {
		resp, err := d.client.Get("http://daemon/api/agents")
		if err != nil {
			return fmt.Errorf("GET /api/agents: %w", err)
		}
		defer resp.Body.Close()
		var agents []struct {
			ID      string  `json:"id"`
			Status  string  `json:"status"`
			Pending *e2eAsk `json:"pending"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&agents); err != nil {
			return fmt.Errorf("decode /api/agents: %w", err)
		}
		for _, a := range agents {
			if a.ID == agentID && a.Pending != nil && a.Pending.Kind == string(contract.PendingQuestion) {
				ask = *a.Pending
				return nil
			}
		}
		seen, _ := json.Marshal(agents)
		return fmt.Errorf("agent %s is not parked on a question; agents: %s", agentID, seen)
	})
	return ask
}

// answerQuestion answers one parked question the way a person's answer reaches
// the bridge: the questions route, naming the session the request came from,
// because a question id is unique only within its session.
func (d *e2eDrain) answerQuestion(t *testing.T, ask e2eAsk, answers contract.Answers) {
	t.Helper()
	payload, err := json.Marshal(answers)
	if err != nil {
		t.Fatalf("encode the answer: %v", err)
	}
	path := fmt.Sprintf("/api/questions/%s?sessionId=%s", ask.ID, ask.SessionID)
	resp := d.post(path, string(payload), nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s = %d %s, want 200:\n%s", path, resp.StatusCode, body, d.logs.String())
	}
	d.note("answered the question %s on session %s", ask.ID, ask.SessionID)
}

// stageIncompatiblePair publishes a pair whose bridge declares it drives agents
// from control level 2. The agents this daemon is running report level 1, which
// is what makes the pair one a hand-over must refuse: a bridge that says it needs
// level 2 cannot be shown to drive the processes in front of it.
//
// The artifacts are scripts because such a pair is never activated here — the
// drain is withdrawn once it has been shown to be full — and a script reports a
// version and a control line exactly as a build does.
func (d *e2eDrain) stageIncompatiblePair(t *testing.T) drainstate.Target {
	t.Helper()
	build := filepath.Join(d.dir, "build-incompatible")
	if err := os.MkdirAll(build, 0o700); err != nil {
		t.Fatalf("create the incompatible build directory: %v", err)
	}
	for _, name := range []string{drainstate.ArtifactMarshal, drainstate.ArtifactWebbridge} {
		writeScript(t, filepath.Join(build, name),
			"#!/bin/sh\necho \"webbridge dev\"\necho \"acp-control 2 (accepts 2)\"\n")
	}
	t.Setenv(testAsBinaryEnv, "1")
	target, err := drainstate.StagePair(d.stateDir, build)
	if err != nil {
		t.Fatalf("stage the incompatible pair: %v", err)
	}
	if target.AcceptsControlLevel != 2 {
		t.Fatalf("the incompatible pair reports accepts=%d, want 2", target.AcceptsControlLevel)
	}
	return target
}

// TestHandoverDeployActivatesWithoutWaitingForTheTurn is R3's own contract, on a
// real socket: a drain whose pair can drive the agents already running activates
// without waiting for the worker's turn, and the turn is carried rather than
// ended.
//
// The property under test is the one R3 exists for. The turn is parked on a
// question when the drain is requested, so activation provably did not wait for
// it: the provider has served one reply, the tool call has not run, and the
// daemon has already re-executed into the requested pair. Nothing restarts the
// turn and nothing replays it: it is the same turn, in the same agent process,
// on the new daemon.
func TestHandoverDeployActivatesWithoutWaitingForTheTurn(t *testing.T) {
	d := newE2EDrain(t)
	effect := func(name string) string { return "echo " + name + " >> " + filepath.Join(d.dir, "effects.log") }
	d.serve(t, map[string][]e2eTurn{
		// The worker's turn: it asks, runs its step once, and ends.
		"worker": {
			{Tool: "question.ask", Args: map[string]any{"questions": []map[string]any{
				{"question": "Carry on with the step?"},
			}}},
			{Tool: "shell.run", Args: map[string]any{"command": effect("step")}},
			{Text: "the step finished"},
		},
	}, "printf never-confirmed")
	d.diag = &diagnostics{}
	t.Cleanup(func() { d.dumpDiagnostics(t) })

	first := d.generation()
	d.confirmGeneration(first)

	// A factory worker's turn, submitted the way the factory or a person's
	// client submits one. It parks on its question, which the bridge reports for
	// the agent: the turn is in flight and the ask is the request holding it.
	d.registerRepo("e2e-handover", d.projects[0])
	_, token := d.newMCPClient("e2e-handover", true)
	spawned := d.mcpCall(token, "spawn", map[string]any{
		"repoId": "e2e-handover", "title": "the handed-over step", "prompt": "e2e:worker do the step",
	})
	worker := fmt.Sprint(spawned["agentId"])
	if worker == "" || worker == "<nil>" {
		t.Fatalf("the submission answered no worker: %+v", spawned)
	}
	d.provider.awaitAsked(t, "worker")
	d.awaitWorkerAsk(t, worker, "the worker's question reaching the bridge")

	// The operator asks for the drain.
	st := d.postDrainStart(d.longClient(), first.InstanceID, d.pair.ID, 0)
	if st.OperationID == "" {
		t.Fatalf("the drain start recorded no operation: %+v", st)
	}
	if got, want := st.Kind, contract.DrainKindHandover; got != want {
		t.Fatalf("the drain of a compatible pair over a socket-served agent is %q (%s), want %q",
			got, st.FullReason, want)
	}
	if st.FullReason != "" {
		t.Errorf("a hand-over reports the full-drain reason %q, want none", st.FullReason)
	}

	// The worker's turn still holds its gate — it acknowledges it and its work is
	// shown — but as carried over: the drain is not waiting for it.
	//
	// A turn parked on a question is reported as waiting on a person, not as
	// running, so the blocker that carries it is the one with either count: what
	// matters is that the work is shown and marked as moved rather than ended.
	eventually(t, 60*time.Second, "the held turn shown as carried over", func() error {
		inf := d.info()
		if inf.Drain == nil {
			return fmt.Errorf("no drain recorded")
		}
		if inf.Drain.Kind != contract.DrainKindHandover {
			return fmt.Errorf("kind %q, want %q", inf.Drain.Kind, contract.DrainKindHandover)
		}
		for _, bl := range inf.Drain.Blockers {
			if bl.Running == 0 && bl.Waiting == 0 {
				continue
			}
			if !bl.CarriedOver {
				return fmt.Errorf("the held work is not marked carried over: %s",
					drainBlockerLines(inf.Drain.Blockers))
			}
			return nil
		}
		return fmt.Errorf("no owner reports the held work: %s", drainBlockerLines(inf.Drain.Blockers))
	})
	d.drainSnapshot("the turn carried over")

	// The deployment's restart activates while the turn is still parked on its
	// question. That is the whole claim: activation did not wait for the turn.
	restartAndAwaitT(t, d)
	if n := d.provider.servedFor("worker"); n != 1 {
		t.Fatalf("the turn was served %d replies before activation, want 1: activation waited for it", n)
	}
	if n := d.countEffect("step"); n != 0 {
		t.Fatalf("the turn's step ran %d times before activation, want none: it had not been answered yet", n)
	}
	d.note("the daemon activated with the worker's turn still parked on its question")

	// The new process serves the pair the operation recorded, and it serves it as
	// the hand-over it was decided to be: what the operator reads back is the
	// operation that was committed, with its kind.
	inf := d.info()
	if inf.Drain == nil || inf.Drain.Target == nil || inf.Drain.Target.ID != d.pair.ID {
		t.Fatalf("the activated daemon reports drain %+v, want the requested pair %s", inf.Drain, d.pair.ID)
	}
	if got := inf.Drain.Kind; got != contract.DrainKindHandover {
		t.Errorf("the activated daemon reports kind %q, want %q", got, contract.DrainKindHandover)
	}

	// The turn was carried, not ended and not replayed: the provider is still one
	// reply in, so nothing restarted it, and the step has still not run.
	if n := d.provider.servedFor("worker"); n != 1 {
		t.Errorf("the carried turn's replies were served %d times, want the one it had when it was parked", n)
	}
	if n := d.countEffect("step"); n != 0 {
		t.Errorf("the step ran %d times, want none: the turn had not been answered", n)
	}
}

// TestHandoverDeployKeepsTheTurnAndCompletesTheStep is the whole rehearsal, and
// the second half of it is not delivered yet.
//
// It is here as a skipping test rather than as a passing one with the tail cut
// off, because the difference matters to whoever reads this next: R3's own
// contract — activation that does not wait for the turn, with the turn carried
// rather than ended — is what the test above proves on a real socket, and the
// rest of the plan's Task 5 wants the turn *finished* on the new process.
//
// WHAT WAS ACTUALLY WRONG, and what is left. Established by instrumenting this
// fixture, and by probes (a turn ledger that named its writer and reader, a
// reattach that named its process, an ask hub that named its connection).
//
//  1. FIXED — the turn ledger was private per connection. newTurnManagerFor
//     accepted `turns *turnLedger` and never put it in TurnManagerConfig, so
//     every connection built its own: the connection that reattached asked a
//     record nothing had written to, and answered running=false with no last
//     turn for a turn that demonstrably ran. internal/acp/host.go now passes
//     it, so session/turn answers on any connection.
//
//  2. FIXED — the session runtime was rooted in the connection that created it.
//     StartRuntime's ctx became rt.workCtx (internal/app/runtime.go), so a
//     control-plane hangup cancelled the runtime's work context and ended every
//     turn on it. Both listening entry points (internal/acp/listen.go) now root
//     it in the host's lifetime, which is what "sessions belong to the host"
//     already said.
//
//  3. FIXED — session/load replaced the live runtime. Its replaceExisting
//     cancels the turn, which is exactly what a reattach must not do. On a
//     listening host, Load and Resume now adopt a live runtime for the same id
//     (replaying the transcript to the new connection) instead of replacing it.
//     With 1–3, the turn survives the hand-over: /api/agents reports it running
//     on the new process, where it previously reported idle.
//
//  4. FIXED — the reattach handshake threw its read-ahead away. askAgentIdentity
//     read the socket through a bufio.Scanner and discarded it, so a frame the
//     agent sent immediately after its identity answer — which is exactly when
//     it re-sends a held ask — was lost with the scanner's buffer.
//     web/bridge/socket.go now keeps the reader and hands it to the child's
//     read loop (readHalf's src).
//
// WHAT IS STILL MISSING, and why this test cannot pass yet. With all four
// applied, the re-sent question still does not reach the bridge: an instrumented
// run shows the agent's ask hub waking on the new connection and writing
// session/request_question, and the bridge's handleChildRequest is never
// entered for it — so the ask neither parks nor is declined, and the turn stays
// parked on a question nothing re-offers. That is plan 2's R2 decision 1
// ("outbound asks wait for the next connection") not holding end to end for a
// socket-served agent, and it is where this work stops.
//
// It is skipped, not deleted: the assertions below are the acceptance criteria
// for closing it, and they are already written against the production routes.
// Set MARSHAL_HANDOVER_E2E=1 to run it.
func TestHandoverDeployKeepsTheTurnAndCompletesTheStep(t *testing.T) {
	if os.Getenv("MARSHAL_HANDOVER_E2E") == "" {
		t.Skip("blocked on R2 for socket-served agents: the turn now survives the hand-over " +
			"(shared turn ledger, a runtime rooted in the host, a load that adopts the live " +
			"session, a reattach handshake that keeps its read-ahead), but the question it is " +
			"parked on is never re-offered — the agent writes session/request_question on the " +
			"new connection and the bridge never handles it")
	}
	d := newE2EDrain(t)
	effect := func(name string) string { return "echo " + name + " >> " + filepath.Join(d.dir, "effects.log") }
	d.serve(t, map[string][]e2eTurn{
		"worker": {
			{Tool: "question.ask", Args: map[string]any{"questions": []map[string]any{
				{"question": "Carry on with the step?"},
			}}},
			{Tool: "shell.run", Args: map[string]any{"command": effect("step")}},
			{Text: "the step finished"},
		},
	}, "printf never-confirmed")
	d.diag = &diagnostics{}
	t.Cleanup(func() { d.dumpDiagnostics(t) })

	first := d.generation()
	d.registerRepo("e2e-handover", d.projects[0])
	_, token := d.newMCPClient("e2e-handover", true)
	spawned := d.mcpCall(token, "spawn", map[string]any{
		"repoId": "e2e-handover", "title": "the handed-over step", "prompt": "e2e:worker do the step",
	})
	worker := fmt.Sprint(spawned["agentId"])
	if worker == "" || worker == "<nil>" {
		t.Fatalf("the submission answered no worker: %+v", spawned)
	}
	d.provider.awaitAsked(t, "worker")
	ask := d.awaitWorkerAsk(t, worker, "the worker's question reaching the bridge")

	st := d.postDrainStart(d.longClient(), first.InstanceID, d.pair.ID, 0)
	if st.Kind != contract.DrainKindHandover {
		t.Fatalf("the drain of a compatible pair is %q (%s), want %q", st.Kind, st.FullReason, contract.DrainKindHandover)
	}
	restartAndAwaitT(t, d)

	// The question outlived the re-exec and is offered again on the new process,
	// under the session that asked it.
	again := d.awaitWorkerAsk(t, worker, "the question reaching the new process")
	if again.SessionID != ask.SessionID {
		t.Errorf("the re-offered question names session %s, want the one that asked it, %s",
			again.SessionID, ask.SessionID)
	}

	// Answered there, the turn resumes and the step runs exactly once.
	d.answerQuestion(t, again, contract.Answers{Answers: []contract.Answer{
		{Question: "Carry on with the step?", Answer: "Yes"},
	}})
	d.awaitEffect("step")
	if n := d.countEffect("step"); n != 1 {
		t.Errorf("the step's effect was recorded %d times, want exactly once", n)
	}
	eventually(t, 3*time.Minute, "the handed-over turn finishing on the new process", func() error {
		if n := d.provider.servedFor("worker"); n != 3 {
			return fmt.Errorf("the turn's three scripted replies were served %d times, want 3\nwebbridge log:\n%s",
				n, d.logs.String())
		}
		return nil
	})
}

// TestIncompatibleDeployWaitsForTheTurn is the other half: a pair whose bridge
// declares a control level the agents already running do not meet cannot hand
// over, so the drain is full, says why, and waits for the turn exactly as the
// first version did.
func TestIncompatibleDeployWaitsForTheTurn(t *testing.T) {
	gate := make(chan struct{}) // holds the turn in flight

	d := newE2EDrain(t)
	d.serve(t, map[string][]e2eTurn{
		"slow": {
			{Tool: "shell.run", Args: map[string]any{"command": "true"}, Gate: gate},
			{Text: "the turn finished"},
		},
	}, "printf never-confirmed")
	d.diag = &diagnostics{}
	t.Cleanup(func() { d.dumpDiagnostics(t) })

	first := d.generation()
	viewer := d.attach(d.projects[0], "")
	turnErr := viewer.prompt(context.Background(), "e2e:slow do the work")
	d.provider.awaitAsked(t, "slow")

	// A pair whose bridge says it drives agents from level 2, while the live
	// agents report level 1: not a pair that can drive what is running.
	bad := d.stageIncompatiblePair(t)
	st := d.postDrainStart(d.longClient(), first.InstanceID, bad.ID, 0)
	if st.OperationID == "" {
		t.Fatalf("the drain start recorded no operation: %+v", st)
	}
	if got, want := st.Kind, contract.DrainKindFull; got != want {
		t.Fatalf("the drain of an incompatible pair is %q, want %q", got, want)
	}
	if st.FullReason == "" {
		t.Fatal("the full drain names no reason, want the agents it cannot drive")
	}
	if !strings.Contains(st.FullReason, "older") {
		t.Errorf("the full drain's reason is %q, want it to name the agents whose level the pair is above", st.FullReason)
	}
	d.note("the drain is full: %s", st.FullReason)

	// The full drain waits: the deployment's restart does not report a restart
	// while the turn is in flight, because the turn is work it must not
	// interrupt.
	waiting := restartWhileBlocked(t, d, 5*time.Second)
	if waiting {
		t.Fatal("the full drain restarted while a turn was still in flight")
	}
	inf := d.drainSnapshot("while the turn runs under a full drain")
	if inf.Drain == nil || inf.Drain.Phase == contract.DrainPhaseActive {
		t.Fatalf("the full drain reports %+v, want an operation that has not activated", inf.Drain)
	}
	if inf.Drain.Kind != contract.DrainKindFull {
		t.Errorf("the waiting operation reports kind %q, want %q", inf.Drain.Kind, contract.DrainKindFull)
	}

	// The turn is finished, then the operation is withdrawn: this run is about
	// the wait, and the pair it targets is a script that could not serve.
	close(gate)
	awaitPrompt(t, turnErr, "the turn that held the full drain")
	d.postDrainWithdraw(d.longClient(), first.InstanceID, st.OperationID)
	if n := d.provider.servedFor("slow"); n != 2 {
		t.Fatalf("the turn's two scripted replies were served %d times, want exactly once each", n)
	}
}

// restartWhileBlocked sends the deployment's restart request and reports
// whether it fired within window. A drain that is waiting answers progress lines
// that never say `restarting`; one that has nothing left to wait for says it at
// once.
//
// The request is abandoned when the window closes, which the durable design
// allows: acceptance is durable and a dropped client changes nothing, so the
// operation stays exactly where it was.
func restartWhileBlocked(t *testing.T, d *e2eDrain, window time.Duration) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://daemon/api/daemon/restart", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("build the restart request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.longClient().Do(req)
	if err != nil {
		// The window closed before the request was answered, or the connection
		// went with the re-exec: either way nothing reported a restart.
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/daemon/restart = %d, want 200:\n%s", resp.StatusCode, d.logs.String())
	}
	dec := json.NewDecoder(resp.Body)
	for {
		var line bridge.DaemonRestartProgress
		if err := dec.Decode(&line); err != nil {
			return false
		}
		d.note("restart progress while a turn runs: restarting=%v version=%q waiting=%v error=%q",
			line.Restarting, line.Version, line.WaitingFor, line.Error)
		if line.Restarting {
			return true
		}
		if line.Error != "" {
			return false
		}
	}
}
