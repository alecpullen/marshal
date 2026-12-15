package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// turnFixture is one worker turn a daemon can be restarted under: a real
// checkout, a live runtime whose agent answers session/turn, and a journal item
// holding a dispatched implement effect.
type turnFixture struct {
	fleet  *Fleet
	store  *FactoryStore
	ctrl   *FactoryController
	item   FactoryItem
	worker FactoryWorker
	tr     *captureTransport
	root   string
}

// newTurnFixture builds that world. The checkout has one commit, so the
// observation every completed turn reads has real Git evidence.
func newTurnFixture(t *testing.T, request string) *turnFixture {
	t.Helper()
	root := t.TempDir()
	mustGit(t, root, "init", "--initial-branch=main")
	mustGit(t, root, "config", "user.email", "test@example.com")
	mustGit(t, root, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "add", "-A")
	// The seed commit is dated by hand: TestFactoryCollectedReportMatchesExecute
	// compares two checkouts' HEADs, and a commit stamped by the wall clock
	// differs between two checkouts of the same tree whenever the second ticks
	// between them.
	mustGitAt(t, root, "2026-01-01T00:00:00Z", "commit", "-m", "seed")

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	created, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn", ApprovalRevision: 1}
	item, err := s.Update(created.ID, request+"-shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base", StartedAt: time.Now()}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, Worker: &worker,
		})
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	agent := Agent{ID: worker.AgentID, Project: root, SessionID: worker.SessionID,
		FactoryItemID: item.ID, FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}
	if err := ws.PutAgent(agent); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": json.RawMessage(`{"items":[]}`)}}
	child := &Child{Transport: tr}
	reg := NewRegistry(child)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.Stop)
	reg.track(worker.SessionID, AgentPath(root))
	fleet.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: root, sessionID: worker.SessionID, child: child, reg: reg}
	fleet.sessionAgent[worker.SessionID] = worker.AgentID
	if err := fleet.slots.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctrl := NewFactoryController(s, nil, time.Now)
	fleet.SetFactoryController(ctrl)
	return &turnFixture{fleet: fleet, store: s, ctrl: ctrl, item: item, worker: worker, tr: tr, root: root}
}

// mustGitAt runs one git command with its commit dates pinned, so a fixture
// checkout's HEAD is a function of its content alone and two checkouts of the
// same tree name the same commit.
func mustGitAt(t *testing.T, dir, date string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_DATE="+date,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// workers is a worker layer whose report synthesis a test states.
func (f *turnFixture) workers() *factoryWorkers {
	w := newFactoryWorkers(f.fleet)
	w.synthesize = func(context.Context, factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{Outcome: "complete", Summary: "implemented",
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"}}, nil
	}
	return w
}

// effect is the dispatched implement effect the journal holds.
func (f *turnFixture) effect() FactoryEffect {
	e := f.item.Effects[len(f.item.Effects)-1]
	return e
}

// stack is a transcript with the turn that ran and the final message it wrote.
func turnStack(t *testing.T, turn, final string) json.RawMessage {
	t.Helper()
	nodes := []any{map[string]any{"id": turn, "kind": "turn"},
		map[string]any{"id": turn + ":user", "kind": "message", "parent": turn, "message": map[string]any{"role": "user", "content": "go"}}}
	if final != "" {
		nodes = append(nodes, map[string]any{"id": "final:" + turn, "kind": "final", "parent": turn,
			"message": map[string]any{"content": final}})
	}
	raw, err := json.Marshal(map[string]any{"roots": []string{turn}, "nodes": nodes})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// liveTurn scripts a turn that is running when the effect is dispatched: the
// prompt's own turn names turn-1 in session/turn.
func (f *turnFixture) liveTurn(t *testing.T, before, after json.RawMessage) {
	t.Helper()
	f.tr.stackResult = before
	f.tr.results = map[string]json.RawMessage{
		"session/prompt":   json.RawMessage(`{"stopReason":"end_turn"}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"running":{"turnId":"turn-1"}}`),
	}
	f.tr.onRequest = func(method string) error {
		if method == "session/prompt" {
			f.tr.stackResult = after
		}
		return nil
	}
}

func TestDispatchedImplementRecordsItsTurnAndPreTurn(t *testing.T) {
	fx := newTurnFixture(t, "records-turn")
	fx.liveTurn(t, turnStack(t, "turn-0", "the previous turn"), turnStack(t, "turn-1", "the report"))
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}

	out, err := fx.workers().Execute(context.Background(), fx.item, fx.effect())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !out.Confirmed {
		t.Fatalf("the turn did not complete: %+v", out)
	}
	saved, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := saved.Effects[len(saved.Effects)-1]
	if last.ID != "op1" {
		t.Fatalf("the journal's newest effect = %q, want op1", last.ID)
	}
	if last.TurnID != "turn-1" {
		t.Fatalf("journaled turn = %q, want the turn the prompt started", last.TurnID)
	}
	if last.PreTurn == nil || last.PreTurn.OldFinalID != "final:turn-0" {
		t.Fatalf("journaled pre-turn = %+v, want the last final the turn read", last.PreTurn)
	}
}

func TestContinuationRecordsItsTurn(t *testing.T) {
	fx := newTurnFixture(t, "records-continuation")
	worker := fx.worker
	d := &FactoryDelegatedTurn{
		EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID,
		ParentTurnID: "turn:1", ContinuationID: "cont-1", State: factoryDelegatedDispatched,
	}
	fx.item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", Worker: &worker, Delegated: d}}
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
	fx.liveTurn(t,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "Continuation ID: cont-1", nil, "done"))
	fx.tr.results["session/status"] = delegatedStatus(t, true)

	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &worker, Delegated: d}
	if _, err := fx.workers().Continue(context.Background(), fx.item, effect); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	saved, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := saved.Effects[len(saved.Effects)-1]
	if last.TurnID != "turn-1" {
		t.Fatalf("journaled continuation turn = %q, want the turn the prompt started", last.TurnID)
	}
	if last.PreTurn == nil {
		t.Fatal("the continuation journaled no pre-turn facts")
	}
}

// collectFixture is a dispatched effect a restart found: the journal names the
// turn it started and the pre-turn facts its dispatcher read, and the agent's
// session/turn says what became of that turn.
func (f *turnFixture) collectEffect(t *testing.T, turnID string) FactoryEffect {
	t.Helper()
	return FactoryEffect{
		ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
		Round: 1, ApprovalRevision: 1, Worker: &f.worker,
		TurnID:  turnID,
		PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
	}
}

func TestFactoryCollectsATurnThatFinishedWhileNoDaemonWasConnected(t *testing.T) {
	fx := newTurnFixture(t, "collect-finished")
	effect := fx.collectEffect(t, "turn-1")
	fx.tr.stackResult = turnStack(t, "turn-1", "the report")
	fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`)

	out, err := fx.workers().Collect(context.Background(), fx.item, effect)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !out.Confirmed || out.Report == nil || out.Report.Outcome != "complete" {
		t.Fatalf("the finished turn was not completed: %+v", out)
	}
	if out.HeadSHA == "" || out.TreeSHA == "" {
		t.Fatalf("the collected turn carries no checkout evidence: %+v", out)
	}
}

func TestFactoryWaitsForATurnStillRunningAfterReattach(t *testing.T) {
	old := factoryTurnCollectPoll
	factoryTurnCollectPoll = time.Millisecond
	defer func() { factoryTurnCollectPoll = old }()

	fx := newTurnFixture(t, "collect-running")
	effect := fx.collectEffect(t, "turn-1")
	fx.tr.stackResult = turnStack(t, "turn-1", "the report")
	fx.tr.results["session/turn"] = json.RawMessage(`{"running":{"turnId":"turn-1"}}`)
	polls := 0
	fx.tr.onRequest = func(method string) error {
		if method != "session/turn" {
			return nil
		}
		polls++
		if polls >= 3 {
			fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`)
		}
		return nil
	}

	out, err := fx.workers().Collect(context.Background(), fx.item, effect)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if polls < 3 {
		t.Fatalf("Collect returned after %d polls, want it to wait for the running turn", polls)
	}
	if !out.Confirmed {
		t.Fatalf("the waited-for turn was not completed: %+v", out)
	}
}

func TestFactoryCollectedReportMatchesExecute(t *testing.T) {
	run := func(t *testing.T, collect bool) FactoryOutcome {
		t.Helper()
		fx := newTurnFixture(t, "matches-"+map[bool]string{true: "collect", false: "execute"}[collect])
		fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
		// The same scripted turn either way: a stack with one final, then one
		// with the turn's own final, and the turn named turn-1.
		before := turnStack(t, "turn-0", "the previous turn")
		after := turnStack(t, "turn-1", "the report")
		if collect {
			fx.tr.stackResult = after
			fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`)
			out, err := fx.workers().Collect(context.Background(), fx.item, fx.collectEffect(t, "turn-1"))
			if err != nil {
				t.Fatalf("Collect: %v", err)
			}
			return out
		}
		fx.liveTurn(t, before, after)
		out, err := fx.workers().Execute(context.Background(), fx.item, fx.effect())
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		return out
	}

	executed := run(t, false)
	collected := run(t, true)
	if executed.Report == nil || collected.Report == nil {
		t.Fatalf("one path reported nothing: execute=%+v collect=%+v", executed, collected)
	}
	if executed.Report.Outcome != collected.Report.Outcome || executed.Report.Summary != collected.Report.Summary {
		t.Fatalf("collected report %+v does not match executed %+v", collected.Report, executed.Report)
	}
	if executed.Confirmed != collected.Confirmed || executed.HeadSHA != collected.HeadSHA || executed.TreeSHA != collected.TreeSHA {
		t.Fatalf("collected outcome %+v does not match executed %+v", collected, executed)
	}
}

func TestFactoryTurnNotFoundStaysUncertain(t *testing.T) {
	fx := newTurnFixture(t, "collect-missing")
	effect := fx.collectEffect(t, "turn-1")
	// The session knows only an older turn: nothing proves what this step did.
	fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-0","stopReason":"end_turn"}}`)

	if _, err := fx.workers().Collect(context.Background(), fx.item, effect); err == nil {
		t.Fatal("a turn the session no longer names was collected anyway")
	}
}

func TestFactoryDifferentTurnRunningStaysUncertain(t *testing.T) {
	fx := newTurnFixture(t, "collect-other")
	effect := fx.collectEffect(t, "turn-1")
	fx.tr.results["session/turn"] = json.RawMessage(`{"running":{"turnId":"turn-9"}}`)

	_, err := fx.workers().Collect(context.Background(), fx.item, effect)
	if err == nil {
		t.Fatal("another turn's work was collected as this step's")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Collect waited on a turn that is not its own: %v", err)
	}
}
