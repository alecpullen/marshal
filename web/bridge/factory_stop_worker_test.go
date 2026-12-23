package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stuckWorker is the item the live box stranded: a worker that is idle with its
// runtime up (a provider limit ended its turn), and a recovery decision the
// person cannot answer, because the attestation is refused while the runtime is
// live and the runtime is the factory's to stop.
type stuckWorker struct {
	f    *Fleet
	s    *FactoryStore
	c    *FactoryController
	item FactoryItem
	w    FactoryWorker
	root string
	// opens counts how many times the worker's process was started.
	opens *atomic.Int32
	tr    *captureTransport
}

// openCounting wraps a transport so a test can tell a process that was started
// again from one that was not.
type openCounting struct {
	*captureTransport
	n *atomic.Int32
}

func (o *openCounting) Open() (w io.WriteCloser, r io.ReadCloser, e io.ReadCloser, err error) {
	o.n.Add(1)
	return o.captureTransport.Open()
}

// newStuckWorker builds the item with effects as its journal holds them. The
// worker's runtime is live and its work snapshot is work.
func newStuckWorker(t *testing.T, work json.RawMessage, effects func(w FactoryWorker) []FactoryEffect, role string) *stuckWorker {
	t.Helper()
	f, w, tr, root := parkedFixture(t, work, nil)
	f.git = nil // the retained checkout is a fixture, not a repository
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "kept.txt"), []byte("the implementer's work"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Role = role
	// The runtime was opened by parkedFixture; a second open after the stop is a
	// restart of the process, which is what the live box saw.
	opens := &atomic.Int32{}
	opens.Store(1)
	f.mu.Lock()
	rt := f.runtimes[w.AgentID]
	rt.child.Transport = &openCounting{captureTransport: tr, n: opens}
	f.mu.Unlock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.ws.Agent(w.AgentID)
	a.FactoryItemID = i.ID
	a.FactoryRole = role
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	i, err = s.Update(i.ID, "stuck", i.Version, json.RawMessage(`{"kind":"stuck"}`), func(dst *FactoryItem) error {
		dst.State = "recovering"
		dst.Approvals = loopItem().Approvals
		dst.Grants = loopItem().Grants
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "impl-1", BaseSHA: "base", StartedAt: now}}
		dst.Effects = effects(w)
		factoryDecision(dst, "recovery", "park outcome or worker ownership unconfirmed; attestation refused: a runtime is still live for "+w.AgentID, now)
		dst.State = "recovering"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return &stuckWorker{f: f, s: s, c: NewFactoryController(s, parkedResumeEffects(f, i), time.Now), item: i, w: w, root: root, opens: opens, tr: tr}
}

// stuckPark is the live box's case: the factory tried to park the worker and
// could not confirm it.
func stuckPark(w FactoryWorker) []FactoryEffect {
	return []FactoryEffect{
		{ID: "park-1", Kind: "park", Status: "uncertain", WorkerRole: w.Role, Worker: &w, ResumeTo: "review"},
	}
}

// stuckTurn is a turn whose outcome nobody can read, so only an attestation
// settles it.
func stuckTurn(w FactoryWorker) []FactoryEffect {
	return []FactoryEffect{
		{ID: "impl-1", Kind: "implement", Status: "uncertain", WorkerRole: w.Role, Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base"},
	}
}

func (sw *stuckWorker) stopCommand(requestID, decisionID string, version uint64) FactoryCommand {
	return FactoryCommand{Kind: "stop_worker", RequestID: requestID, ExpectedVersion: version, DecisionID: decisionID, Reason: "stop it"}
}

func (sw *stuckWorker) live() bool {
	_, err := sw.f.runtimeForAgent(sw.w.AgentID)
	return err == nil
}

func (sw *stuckWorker) assertKept(t *testing.T) {
	t.Helper()
	a, ok := sw.f.ws.Agent(sw.w.AgentID)
	if !ok || a.Project != sw.root || a.SessionID != sw.w.SessionID || a.FactoryItemID != sw.item.ID {
		t.Fatalf("the agent record did not survive: %+v ok=%v", a, ok)
	}
	if !a.FactoryParked {
		t.Fatalf("the stopped worker is not recorded parked, so the fleet may start it again: %+v", a)
	}
	if b, err := os.ReadFile(filepath.Join(sw.root, "kept.txt")); err != nil || string(b) != "the implementer's work" {
		t.Fatalf("the retained checkout did not survive: %q %v", b, err)
	}
}

func historyHas(i FactoryItem, kind string) bool {
	for _, h := range i.History {
		if h.Kind == kind {
			return true
		}
	}
	return false
}

// TestFactoryStopWorkerSettlesAnUnconfirmedPark is the dead end the live box
// hit: the attestation is refused for a live runtime, the runtime cannot be
// stopped by the person, and the decision cannot be answered. stop_worker ends
// the runtime, keeps the record and the checkout, and settles the decision.
func TestFactoryStopWorkerSettlesAnUnconfirmedPark(t *testing.T) {
	ctx := context.Background()
	// The worker has active work during the check, so the park is not settled
	// as idle and the attestation is refused. The work ends before the stop.
	sw := newStuckWorker(t, json.RawMessage(`{"items":[{"id":"job"}]}`), stuckPark, "reviewer")

	// Today's way out is refused, and says why.
	got, err := sw.c.Command(ctx, sw.item.ID, FactoryCommand{Kind: "recover", RequestID: "attest", ExpectedVersion: sw.item.Version, ConfirmPreviousWorkerStopped: true, Reason: "The worker " + sw.w.AgentID + " has stopped"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" || !strings.Contains(got.Decision.Reason, "attestation refused: a runtime is still live for "+sw.w.AgentID) {
		t.Fatalf("the attestation was not refused for the live runtime: %+v", got.Decision)
	}
	if !sw.live() {
		t.Fatal("the refused attestation stopped the runtime")
	}
	sw.tr.results["session/end_work"] = json.RawMessage(`{}`)

	got, err = sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", got.Decision.ID, got.Version))
	if err != nil {
		t.Fatal(err)
	}
	if sw.live() {
		t.Fatal("the runtime is still live after stop_worker")
	}
	if n, _ := sw.f.slots.stats(); n != 0 {
		t.Fatalf("the stopped worker still holds its slot: %d", n)
	}
	if got.Decision != nil && got.Decision.Kind == "recovery" {
		t.Fatalf("the recovery decision was not settled: %+v", got.Decision)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Kind != "park" || last.Status != "completed" {
		t.Fatalf("the park was not confirmed: %+v", last)
	}
	for _, kind := range []string{"stop_worker_requested", "worker_runtime_stopped"} {
		if !historyHas(got, kind) {
			t.Fatalf("the journal does not say %s: %+v", kind, got.History)
		}
	}
	sw.assertKept(t)
}

// TestFactoryStopWorkerAttestsATurnItCannotRead covers the effect no evidence
// settles: the runtime is stopped and the attestation is recorded exactly as
// recover records it.
func TestFactoryStopWorkerAttestsATurnItCannotRead(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")

	got, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
	if err != nil {
		t.Fatal(err)
	}
	if sw.live() {
		t.Fatal("the runtime is still live")
	}
	if !factoryLastAttested(got) {
		t.Fatalf("the attestation was not recorded: %+v", got.Effects[len(got.Effects)-1])
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" || got.State != "needs_input" || !got.Workers[0].Parked {
		t.Fatalf("settled item: state=%s decision=%+v workers=%+v", got.State, got.Decision, got.Workers)
	}
	if !strings.Contains(got.Effects[len(got.Effects)-1].Outcome.Error, sw.w.AgentID) {
		t.Fatalf("the attestation does not name the worker: %+v", got.Effects[len(got.Effects)-1].Outcome)
	}
	sw.assertKept(t)
}

// TestFactoryStopWorkerAttestsTheWorkerWhoseTurnItCannotRead is the live box's
// record: the implementer's turn was unconfirmed and a reviewer had been spawned
// after it, so the item's last worker was the reviewer. stop_worker ended the
// implementer's runtime — the only one live — and the attestation must name,
// park and settle that implementer; no record may name the reviewer.
func TestFactoryStopWorkerAttestsTheWorkerWhoseTurnItCannotRead(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
	reviewer := FactoryWorker{AgentID: "later-reviewer", SessionID: "review-session", Role: "reviewer", SpawnEffectID: "spawn-reviewer"}
	updated, err := sw.s.Update(sw.item.ID, "later-reviewer", sw.item.Version, json.RawMessage(`{"kind":"spawn"}`), func(dst *FactoryItem) error {
		dst.Workers = append(dst.Workers, reviewer)
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sw.item = updated

	got, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
	if err != nil {
		t.Fatal(err)
	}
	if sw.live() {
		t.Fatal("the implementer's runtime is still live")
	}
	last := got.Effects[len(got.Effects)-1]
	if !factoryLastAttested(got) || last.Worker == nil || last.Worker.AgentID != sw.w.AgentID {
		t.Fatalf("the attestation does not settle the implementer's turn: %+v", last)
	}
	if !strings.Contains(last.Outcome.Error, sw.w.AgentID) || strings.Contains(last.Outcome.Error, reviewer.AgentID) {
		t.Fatalf("the attestation names the wrong worker: %q", last.Outcome.Error)
	}
	for _, kind := range []string{"worker_runtime_stopped", "operator_attestation"} {
		for _, h := range got.History {
			if h.Kind != kind {
				continue
			}
			if !strings.Contains(h.Message, sw.w.AgentID) {
				t.Fatalf("the %s record does not name the implementer: %q", kind, h.Message)
			}
			if strings.Contains(h.Message, reviewer.AgentID) {
				t.Fatalf("the %s record names the reviewer: %q", kind, h.Message)
			}
		}
	}
	if len(got.Workers) != 2 || !got.Workers[0].Parked || got.Workers[1].Parked {
		t.Fatalf("the wrong worker was parked: %+v", got.Workers)
	}
	sw.assertKept(t)
}

// TestFactoryStopWorkerAttestsASettledWorker covers an item whose effects have
// all completed: nothing is in flight for the reconcile pass to attest on.
func TestFactoryStopWorkerAttestsASettledWorker(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), func(w FactoryWorker) []FactoryEffect {
		return []FactoryEffect{{ID: "impl-1", Kind: "implement", Status: "completed", WorkerRole: w.Role, Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base",
			Outcome: &FactoryOutcome{EffectID: "impl-1", Confirmed: true, Report: &FactoryReport{OperationID: "impl-1", Outcome: "bogus"}}}}
	}, "implementer")
	got, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
	if err != nil {
		t.Fatal(err)
	}
	if !factoryLastAttested(got) || !got.Workers[0].Parked || got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("the settled worker was not attested: %+v %+v", got.Effects, got.Decision)
	}
	if got.Effects[0].Outcome.Report == nil || got.Effects[0].Outcome.Report.Outcome != "bogus" {
		t.Fatalf("the completed effect's real outcome was rewritten: %+v", got.Effects[0].Outcome)
	}
	sw.assertKept(t)
}

// TestFactoryStopWorkerRefusesAStaleDecision holds the action to the rule retry
// and answer hold: a decision that moved on is refused, in the same words, and
// nothing is stopped.
func TestFactoryStopWorkerRefusesAStaleDecision(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")

	_, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stale", "decision-from-before", sw.item.Version))
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "the decision you answered was already answered") {
		t.Fatalf("stale decision id: %v", err)
	}
	if !sw.live() {
		t.Fatal("a refused command stopped the runtime")
	}
	if cur, _ := sw.s.Get(sw.item.ID); cur.Version != sw.item.Version {
		t.Fatalf("a refused command wrote the journal: version %d -> %d", sw.item.Version, cur.Version)
	}

	// Once the decision is settled a second answer to it is refused as retry
	// refuses one, and is not run against whatever the item asks now.
	got, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
	if err != nil {
		t.Fatal(err)
	}
	_, err = sw.c.Command(ctx, sw.item.ID, sw.stopCommand("again", sw.item.Decision.ID, got.Version))
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "the decision you answered was already answered") {
		t.Fatalf("a settled decision answered again: %v", err)
	}
}

// TestFactoryStopWorkerReplaysTheSameRequest holds the command idempotent: the
// same request id answers the item it produced and stops nothing twice.
func TestFactoryStopWorkerReplaysTheSameRequest(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
	cmd := sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version)
	first, err := sw.c.Command(ctx, sw.item.ID, cmd)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sw.c.Command(ctx, sw.item.ID, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if cur, _ := sw.s.Get(sw.item.ID); cur.Version != first.Version {
		t.Fatalf("a replay wrote the journal: %d -> %d", first.Version, cur.Version)
	}
	if again.ID != first.ID {
		t.Fatalf("replay answered another item: %+v", again)
	}
	count := 0
	final, _ := sw.s.Get(sw.item.ID)
	for _, h := range final.History {
		if h.Kind == "worker_runtime_stopped" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the runtime was stopped %d times", count)
	}
}

// TestFactoryStopWorkerRefusesABusyWorker is the conservative choice: a worker
// in the middle of a turn, or with work the factory cannot read, is not stopped.
// The refusal writes nothing, so the same request can be sent once it is idle.
func TestFactoryStopWorkerRefusesABusyWorker(t *testing.T) {
	ctx := context.Background()
	for name, arrange := range map[string]func(sw *stuckWorker, work *json.RawMessage){
		"a turn is running": func(sw *stuckWorker, _ *json.RawMessage) {
			sw.f.runtimes[sw.w.AgentID].reg.setBusy(sw.w.SessionID, true)
		},
		"work is active": nil,
	} {
		t.Run(name, func(t *testing.T) {
			work := json.RawMessage(`{}`)
			if arrange == nil {
				work = json.RawMessage(`{"items":[{"id":"job"}]}`)
			}
			sw := newStuckWorker(t, work, stuckTurn, "implementer")
			if arrange != nil {
				arrange(sw, &work)
			}
			cmd := sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version)
			_, err := sw.c.Command(ctx, sw.item.ID, cmd)
			if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "was not stopped") {
				t.Fatalf("a busy worker was not refused: %v", err)
			}
			if !sw.live() {
				t.Fatal("a busy worker's runtime was stopped")
			}
			if cur, _ := sw.s.Get(sw.item.ID); cur.Version != sw.item.Version {
				t.Fatalf("a refusal wrote the journal: %+v", cur.History)
			}
			if a, _ := sw.f.ws.Agent(sw.w.AgentID); a.FactoryParked {
				t.Fatal("a refused stop parked the worker")
			}
			// The turn ends, and the same request now stops the worker.
			sw.f.runtimes[sw.w.AgentID].reg.setBusy(sw.w.SessionID, false)
			sw.f.runtimes[sw.w.AgentID].child.Transport.(*openCounting).captureTransport.results["session/end_work"] = json.RawMessage(`{}`)
			if _, err := sw.c.Command(ctx, sw.item.ID, cmd); err != nil {
				t.Fatalf("an idle worker was refused: %v", err)
			}
			if sw.live() {
				t.Fatal("the idle worker's runtime is still live")
			}
		})
	}
}

// TestFactoryStopWorkerNeedsALiveRuntime refuses the action where the plain
// attestation is the right answer.
func TestFactoryStopWorkerNeedsALiveRuntime(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
	sw.f.mu.Lock()
	delete(sw.f.runtimes, sw.w.AgentID)
	sw.f.mu.Unlock()
	_, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "no runtime is live") {
		t.Fatalf("a worker with no runtime: %v", err)
	}
}

// TestFactoryStoppedWorkerIsNotRestoredBeforeTheDecisionSettles is the live box's
// second finding: killing the process is not a stop, because the fleet starts a
// replacement within seconds. The stopped worker must stay down through every
// path that could bring it back — the child's supervisor, the controller's
// reattach on a reconcile pass, a restart's recovery — until the decision is
// settled, and after it.
func TestFactoryStoppedWorkerIsNotRestoredBeforeTheDecisionSettles(t *testing.T) {
	ctx := context.Background()
	prev := restartBackoff
	restartBackoff = 10 * time.Millisecond
	defer func() { restartBackoff = prev }()

	// Every effect completed, so a reattach would restore the worker's saved
	// session on a fresh runtime (factoryHostWorkerRestorable).
	sw := newStuckWorker(t, json.RawMessage(`{}`), func(w FactoryWorker) []FactoryEffect {
		return []FactoryEffect{{ID: "impl-1", Kind: "implement", Status: "completed", WorkerRole: w.Role, Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base",
			Outcome: &FactoryOutcome{EffectID: "impl-1", Confirmed: true, Report: &FactoryReport{OperationID: "impl-1", Outcome: "bogus"}}}}
	}, "implementer")
	var started atomic.Int32
	sw.f.newRuntime = func(Agent) (*Child, error) {
		started.Add(1)
		return &Child{Transport: &captureTransport{results: map[string]json.RawMessage{"session/load": json.RawMessage(`{}`)}}}, nil
	}

	workers, err := sw.f.StopFactoryWorkerRuntimes(ctx, sw.item)
	if err != nil || len(workers) != 1 {
		t.Fatalf("stop: %v %v", workers, err)
	}
	// The decision is not settled yet: the journal still records the worker
	// running, as it does between the stop and the attestation.
	cur, _ := sw.s.Get(sw.item.ID)
	if cur.Workers[0].Parked || cur.Decision == nil || cur.Decision.Kind != "recovery" {
		t.Fatalf("the fixture settled the decision early: %+v", cur)
	}
	// The supervisor does not start the process again.
	time.Sleep(10 * restartBackoff)
	if n := sw.opens.Load(); n != 1 {
		t.Fatalf("the stopped process was started again: %d opens", n)
	}
	// The controller's reconcile passes and a restart's recovery leave it down.
	if _, err := sw.c.reconcile(ctx, cur, false, ""); err != nil {
		t.Fatal(err)
	}
	if err := sw.c.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sw.f.reattachFactoryWorker(ctx, cur, cur.Workers[0]); err != nil {
		t.Fatal(err)
	}
	if sw.live() || started.Load() != 0 {
		t.Fatalf("the stopped worker was brought back: live=%v starts=%d", sw.live(), started.Load())
	}
	if a, _ := sw.f.ws.Agent(sw.w.AgentID); !a.FactoryParked {
		t.Fatal("the stopped worker is not recorded parked")
	}
}

// TestFactoryStopWorkerOffersItselfOnlyWhileARuntimeIsLive reads the served
// status: the action is named while a runtime is live, and is not once it is
// gone, where the plain attestation stands.
func TestFactoryStopWorkerOffersItselfOnlyWhileARuntimeIsLive(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
	api := &factoryAPI{store: sw.s, controller: sw.c, fleet: sw.f}
	offered := func() (bool, bool) {
		st := api.Statuses(ctx).Statuses[sw.item.ID]
		return factoryActionOffered(st.Actions, "stop_worker"), factoryActionOffered(st.Actions, "recover")
	}
	if stop, recoverOffered := offered(); !stop || !recoverOffered {
		t.Fatalf("a live runtime: stop_worker=%v recover=%v", stop, recoverOffered)
	}
	if _, err := sw.f.StopFactoryWorkerRuntimes(ctx, sw.item); err != nil {
		t.Fatal(err)
	}
	if stop, recoverOffered := offered(); stop || !recoverOffered {
		t.Fatalf("no runtime: stop_worker=%v recover=%v", stop, recoverOffered)
	}
}

// TestFactoryStopWorkerIsOneOfTheRunControls holds the action to the surface
// the other run controls keep: it is named in the closed vocabulary, factory_act
// runs it, the pure admission offers it for a recovery decision with a worker
// and for no other, and the command it builds carries the decision it answers.
func TestFactoryStopWorkerIsOneOfTheRunControls(t *testing.T) {
	if !factoryIsRunControl("stop_worker") {
		t.Fatal("factory_act does not run stop_worker")
	}
	now := time.Now()
	recovering := FactoryItem{ID: "i", State: "recovering", Workers: []FactoryWorker{{AgentID: "a1", Role: "reviewer"}},
		Decision: &FactoryDecision{ID: "d1", Kind: "recovery"}}
	if !factoryActionOffered(factoryAdmittedActions(recovering, nil, nil, now), "stop_worker") {
		t.Fatal("a recovery decision with a worker does not offer stop_worker")
	}
	for name, mutate := range map[string]func(*FactoryItem){
		"no worker":   func(i *FactoryItem) { i.Workers = nil },
		"no decision": func(i *FactoryItem) { i.Decision = nil },
		"other kind":  func(i *FactoryItem) { i.Decision = &FactoryDecision{ID: "d1", Kind: "worker_failed"} },
	} {
		i := factoryCopy(recovering)
		mutate(&i)
		if factoryActionOffered(factoryAdmittedActions(i, nil, nil, now), "stop_worker") {
			t.Fatalf("%s: stop_worker was offered", name)
		}
	}
	cmd := factoryActCommand("stop_worker", factoryToolActItemArg{ItemID: "i", ExpectedVersion: 3}, recovering, "idle after a provider limit", "call")
	if cmd.Kind != "stop_worker" || cmd.DecisionID != "d1" || !strings.Contains(cmd.Reason, "provider limit") || cmd.ExpectedVersion != 3 {
		t.Fatalf("command: %+v", cmd)
	}
	if got := factoryActSummary("stop_worker", []FactoryItem{{Title: "Fast restart 2"}}, factorySummaryArgs{}); !strings.Contains(got, "*Fast restart 2*") || !strings.Contains(got, "runtime") {
		t.Fatalf("summary: %q", got)
	}
}

// addLiveWorker adds a second live worker to a stuck item: its own agent
// record, its own runtime and registry, and its own row in the journal.
func (sw *stuckWorker) addLiveWorker(t *testing.T, agentID, sessionID, role string) FactoryWorker {
	t.Helper()
	second := FactoryWorker{AgentID: agentID, SessionID: sessionID, Role: role, SpawnEffectID: "e-" + agentID}
	if err := sw.f.ws.PutAgent(Agent{
		ID: second.AgentID, Project: sw.root, SessionID: second.SessionID, SourceKind: "git",
		FactoryItemID: sw.item.ID, FactoryRole: role, FactorySpawnEffectID: second.SpawnEffectID,
	}); err != nil {
		t.Fatal(err)
	}
	tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": json.RawMessage(`{}`)}}
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.track(second.SessionID, AgentPath(sw.root))
	sw.f.mu.Lock()
	sw.f.runtimes[second.AgentID] = &agentRuntime{id: second.AgentID, root: sw.root, sessionID: second.SessionID, child: c, reg: r}
	sw.f.sessionAgent[second.SessionID] = second.AgentID
	sw.f.mu.Unlock()
	// The fixture's fleet admits one worker; the second takes a slot beside it.
	sw.f.slots.limit = 2
	if err := sw.f.slots.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	item, err := sw.s.Update(sw.item.ID, "second-live-worker", sw.item.Version, json.RawMessage(`{"kind":"second-live-worker"}`), func(dst *FactoryItem) error {
		dst.Workers = append(dst.Workers, second)
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sw.item = item
	return second
}

// TestFactoryStopWorkerParksEveryWorkerItStopped pins that a stop ends every
// live runtime of the item and parks every journal row whose runtime it ended:
// the row the attestation settles on is not the only one left unparked, which
// kept the item holding a lane for a worker the fleet already records parked.
func TestFactoryStopWorkerParksEveryWorkerItStopped(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
	second := sw.addLiveWorker(t, "a2", "s2", "reviewer")

	got, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
	if err != nil {
		t.Fatal(err)
	}
	if sw.live() {
		t.Fatal("the fixture's runtime is still live")
	}
	if _, err := sw.f.runtimeForAgent(second.AgentID); err == nil {
		t.Fatal("the second worker's runtime is still live")
	}
	stopped := map[string]bool{sw.w.AgentID: true, second.AgentID: true}
	for _, w := range got.Workers {
		if !stopped[w.AgentID] {
			continue
		}
		if !w.Parked {
			t.Fatalf("worker %s was stopped and left unparked: %+v", w.AgentID, got.Workers)
		}
	}
	if factoryHoldsLane(got) {
		t.Fatalf("the item still holds a lane after the stop: %+v", got)
	}
	sw.assertKept(t)
}
