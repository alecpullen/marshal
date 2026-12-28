package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func loopItem() FactoryItem {
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	req := factoryReq()
	req.Config.MaxRounds = 5
	req.Config.TargetBranch = "main"
	return FactoryItem{ID: "item", Title: req.Title, State: "queued", Draft: req, RepoID: req.Config.RepoID, Branch: "marshal/factory/item", BaseSHA: "base", Approvals: []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}, Grants: []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}, ApprovedAt: now}
}

// TestFactoryEarlyReportNotAccepted proves the gate at the controller: a worker
// turn that launched children it had not proven settled does not complete the
// effect that dispatched it. The early report never reaches CompleteFactoryEffect,
// the effect keeps the dispatch and candidate identity it was given, and the
// waiting turn is journalled beside it so the item cannot advance.
func TestFactoryEarlyReportNotAccepted(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dw := newDelegatedWorkers(t, created.ID, "s1")
	// The turn writes a complete, otherwise acceptable report and leaves child 7
	// running: only the child can stop that report from being the effect's result.
	dw.script(t, 0,
		delegatedTurnStack(t, "turn:1", nil, ""),
		delegatedTurnStack(t, "turn:2", []int64{7}, delegatedReport("op1")),
		delegatedStatus(t, true, delegatedChild(7, "running")))
	item, err := store.Update(created.ID, "dispatch", created.Version, json.RawMessage(`{"dispatch":true}`), func(dst *FactoryItem) error {
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = append([]FactoryWorker(nil), dw.workers...)
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &dst.Workers[0], ExpectedBase: "base"}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(store, &factoryEffects{fleet: dw.fleet, workers: newFactoryWorkers(dw.fleet)}, time.Now)
	if err := c.finishDispatch(context.Background(), item, item.Effects[len(item.Effects)-1]); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := saved.Effects[len(saved.Effects)-1]
	if last.Status != "dispatched" {
		t.Fatalf("the effect completed on an early report: %q", last.Status)
	}
	if last.Outcome != nil {
		t.Fatalf("the early report reached the effect's outcome: %+v", last.Outcome)
	}
	if last.Worker == nil || last.Worker.SessionID != "s1" || last.ExpectedBase != "base" {
		t.Fatalf("the effect lost its worker or candidate identity: %+v", last)
	}
	d := last.Delegated
	if d == nil {
		t.Fatal("the waiting turn was not journalled beside the effect")
	}
	if d.State != "waiting" || d.EffectID != "op1" || d.SessionID != "s1" || d.WorkerID != dw.workers[0].AgentID {
		t.Fatalf("journalled delegated turn = %+v", d)
	}
	if len(d.ChildIDs) != 1 || d.ChildIDs[0] != 7 {
		t.Fatalf("journalled children = %v, want child 7", d.ChildIDs)
	}
	if saved.State != "implementing" || len(saved.Rounds) != 1 || saved.Rounds[0].Implementation != nil {
		t.Fatalf("the item advanced on an early report: state=%s rounds=%+v", saved.State, saved.Rounds)
	}
	// Nothing can be derived while the effect is unsettled, so the item is not
	// schedulable and no continuation has been invented here.
	if next, e, err := AdvanceFactory(saved, FactoryObservation{}, time.Now()); err != nil || e != nil || next.State != saved.State {
		t.Fatalf("a waiting item advanced: state=%s effect=%+v err=%v", next.State, e, err)
	}
	// The waiting turn survives the journal's replay, which re-marshals every
	// record and compares it with the stored bytes.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	replayed, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("the journal did not replay a delegated turn: %v", err)
	}
	defer replayed.Close()
	again, err := replayed.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Effects[len(again.Effects)-1].Delegated; got == nil || got.State != "waiting" || len(got.ChildIDs) != 1 {
		t.Fatalf("replayed delegated turn = %+v", got)
	}
}

// TestFactoryEffectWithoutDelegatedTurnKeepsLegacyBytes proves the new field does
// not change the record an effect written before delegated turns existed has: the
// journal replays by re-marshalling each record and comparing it with the stored
// bytes, so an effect that delegated nothing has to write exactly what it always
// did.
func TestFactoryEffectWithoutDelegatedTurnKeepsLegacyBytes(t *testing.T) {
	legacy := func() json.RawMessage {
		raw, err := json.Marshal(struct {
			Outcome          *FactoryOutcome `json:"outcome"`
			ID               string          `json:"id"`
			Kind             string          `json:"kind"`
			Status           string          `json:"status"`
			WorkerRole       string          `json:"workerRole"`
			Round            int             `json:"round"`
			ApprovalRevision uint64          `json:"approvalRevision"`
			Worker           *FactoryWorker  `json:"worker"`
			ExpectedHead     string          `json:"expectedHead"`
			ExpectedBase     string          `json:"expectedBase"`
			CreatedAt        time.Time       `json:"createdAt"`
		}{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ExpectedBase: "base"})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}()
	raw, err := json.Marshal(FactoryEffect{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ExpectedBase: "base"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(legacy) {
		t.Fatalf("an effect that delegated nothing wrote %s, want %s", raw, legacy)
	}
	// A waiting effect states its delegated turn, and reads back as one.
	waiting := FactoryEffect{ID: "op1", Kind: "implement", Status: "dispatched", Delegated: &FactoryDelegatedTurn{
		EffectID: "op1", WorkerID: "a1", SessionID: "s1", ParentTurnID: "turn:2", ChildIDs: []int64{7}, State: "waiting",
	}}
	raw, err = json.Marshal(waiting)
	if err != nil {
		t.Fatal(err)
	}
	var back FactoryEffect
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Delegated == nil || back.Delegated.State != "waiting" || back.Delegated.ChildIDs[0] != 7 || back.Delegated.ParentTurnID != "turn:2" {
		t.Fatalf("waiting effect round-tripped as %+v", back.Delegated)
	}
}

func TestFactoryLoopHappyAndRepair(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	steps := []string{"spawn", "seed", "publish", "create_pr", "implement", "publish", "park", "spawn", "review", "park", "resume", "implement", "publish", "park", "spawn", "review", "park", "set_ready"}
	for _, kind := range steps {
		obs := FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "head", TreeSHA: "tree", RemoteHead: "head", BaseSHA: "base", CI: &FactoryCI{HeadSHA: "head", Complete: true}, ObservedAt: now}
		if len(i.PRs) > 0 {
			p := i.PRs[len(i.PRs)-1]
			obs.PR = &p
		}
		n, e, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil || e.Kind != kind {
			t.Fatalf("wanted %s, got %+v state=%s stage=%s", kind, e, n.State, n.Stage)
		}
		i = n
		outcome := FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head", TreeSHA: "tree", BaseSHA: "base"}
		if kind == "spawn" {
			w := FactoryWorker{AgentID: e.ID, SessionID: e.ID, Role: e.WorkerRole, SpawnEffectID: e.ID}
			outcome.Worker = &w
		}
		if kind == "create_pr" {
			p := FactoryPR{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}
			outcome.PR = &p
		}
		if kind == "implement" {
			outcome.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "done"}
		}
		if kind == "review" {
			findings := []ReviewFinding{}
			if len(i.Rounds) == 1 {
				findings = []ReviewFinding{{Title: "bug", Severity: "blocking"}}
			}
			var answers []FindingAnswer
			if len(i.Rounds) > 1 {
				answers = []FindingAnswer{{ID: "1/0", Fixed: true}}
			}
			outcome.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "findings", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: findings, FindingAnswers: answers}
		}
		if kind == "set_ready" {
			p := i.PRs[len(i.PRs)-1]
			p.Draft = false
			outcome.PR = &p
		}
		i, err = CompleteFactoryEffect(i, e.ID, outcome, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(i.Rounds) != 2 || i.State != "ready" {
		t.Fatalf("final state=%s rounds=%d", i.State, len(i.Rounds))
	}
}
func TestFactoryLoopLimitsAndNoProgress(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "repairing"
	i.Stage = "resume"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed"}}
	i.Rounds = []FactoryRound{{Number: 1, TreeSHA: "same", Review: &FactoryReport{Findings: []ReviewFinding{{Title: "bug", Severity: "blocking"}}}}}
	for n := 2; n <= 5; n++ {
		i.Rounds = append(i.Rounds, FactoryRound{Number: n, TreeSHA: "changed"})
	}
	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "exhausted" {
		t.Fatalf("exhaustion: %+v %+v %v", got.Decision, e, err)
	}
	i.Grants = append(i.Grants, FactoryGrant{ID: "extra", AdditionalRounds: 1})
	_, e, err = AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 6 {
		t.Fatalf("grant: %+v %v", e, err)
	}
	i = loopItem()
	i.State = "repairing"
	i.Stage = "resume"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, TreeSHA: "same", Review: &FactoryReport{Findings: []ReviewFinding{{Title: "bug", Severity: "blocking"}}}}, {Number: 2, ApprovalRevision: 1, TreeSHA: "same", Review: &FactoryReport{Findings: []ReviewFinding{{Title: "bug", Severity: "blocking"}}}}}
	got, e, err = AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "no_progress" {
		t.Fatalf("no progress: %+v %+v %v", got.Decision, e, err)
	}
}
func TestFactoryLoopEvidenceAndRevision(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "reviewing"
	i.Stage = "review"
	i.Rounds = []FactoryRound{{Number: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: false}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}}}
	i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	n, e, err := AdvanceFactory(i, FactoryObservation{HeadSHA: "head", BaseSHA: "base", PR: &i.PRs[0], CI: i.Rounds[0].CI}, now)
	if err != nil || e != nil || n.State == "ready" {
		t.Fatalf("incomplete CI passed: %s %+v %v", n.State, e, err)
	}
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	i.Rounds[0].CI = &ci
	n, e, err = AdvanceFactory(i, FactoryObservation{HeadSHA: "other", BaseSHA: "base", PR: &i.PRs[0], CI: &ci}, now)
	if err != nil || e != nil || n.State == "ready" {
		t.Fatalf("head drift passed: %s %+v %v", n.State, e, err)
	}
}
func TestFactoryLoopCommands(t *testing.T) {
	i := loopItem()
	e := FactoryEffect{ID: "effect", Kind: "implement", Status: "prepared"}
	i.Effects = []FactoryEffect{e}
	if _, err := CompleteFactoryEffect(i, "other", FactoryOutcome{Confirmed: true}, time.Now()); err == nil {
		t.Fatal("stale callback accepted")
	}
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "stop"}, time.Now()); err != nil || i.Effects[0].Status != "completed" || i.State != "stopping" {
		t.Fatalf("stop did not cancel prepared intent: %+v %v", i, err)
	}
}

type loopEffects struct {
	store          *FactoryStore
	mu             sync.Mutex
	seen           []string
	observation    FactoryObservation
	observeErr     error
	stopOnDispatch bool
	// gates hold one effect kind's execution until the test releases it, so a
	// test can watch what the tick does while that effect is in flight.
	gates map[string]*effectGate
}

// effectGate announces an effect of one kind reaching Execute and holds the
// call there until the test closes release. entered is buffered, so an effect
// never waits for the test to be looking.
type effectGate struct {
	entered chan struct{}
	release chan struct{}
}

func newEffectGate() *effectGate {
	return &effectGate{entered: make(chan struct{}, 8), release: make(chan struct{})}
}

// awaitEntered waits for n effects to reach the gate, so a test fails rather
// than hangs when they never do.
func (g *effectGate) awaitEntered(t *testing.T, n int, what string) {
	t.Helper()
	for got := 0; got < n; got++ {
		select {
		case <-g.entered:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: %d of %d reached the effect, so the tick stopped early", what, got, n)
		}
	}
}

// kinds is the effect kinds Execute has been called for so far.
func (f *loopEffects) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *loopEffects) Observe(_ context.Context, _ FactoryItem) (FactoryObservation, error) {
	return f.observation, f.observeErr
}
func TestFactoryReadyMonitorPersistsDraftOnUnavailableCI(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.Update(i.ID, "ready", i.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.Branch = "marshal/factory/item"
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := i.PRs[0]
	f := &loopEffects{store: s, observation: FactoryObservation{PR: &p, Error: "CI unavailable"}, observeErr: errors.New("CI unavailable")}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	c.monitorReadyOnce(context.Background())
	saved, err := s.Get(i.ID)
	if err != nil || saved.State == "ready" || len(saved.Effects) != 1 || saved.Effects[0].Kind != "set_draft" || saved.Effects[0].Status != "prepared" {
		t.Fatalf("durable revocation: %+v %v", saved, err)
	}
}
func TestFactoryActiveTickClosesPRDespiteCIError(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.Update(i.ID, "checking", i.Version, json.RawMessage(`{"checking":true}`), func(dst *FactoryItem) error {
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.State = "checking"
		dst.Branch = "marshal/factory/item"
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "implementer", Status: "completed"}}
		// The person recorded the completion, so the merge has nothing left for
		// them to decide and the item closes (factoryClosureModeOf).
		dst.Completion = &FactoryCompletion{Status: "complete"}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := i.PRs[0]
	p.State = "merged"
	f := &loopEffects{store: s, observation: FactoryObservation{PR: &p, Error: "CI fetch failed"}, observeErr: errors.New("CI fetch failed")}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Get(i.ID)
	if err != nil || saved.State != "closed" || saved.Decision != nil {
		t.Fatalf("closed PR was stranded: %+v %v", saved, err)
	}
}
func (f *loopEffects) Execute(_ context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	saved, err := f.store.Get(i.ID)
	if err != nil {
		return FactoryOutcome{}, err
	}
	if len(saved.Effects) == 0 || saved.Effects[len(saved.Effects)-1].ID != e.ID || saved.Effects[len(saved.Effects)-1].Status != "dispatched" {
		return FactoryOutcome{}, fmt.Errorf("effect was not durable before dispatch")
	}
	f.mu.Lock()
	f.seen = append(f.seen, e.Kind)
	gate := f.gates[e.Kind]
	f.mu.Unlock()
	if gate != nil {
		gate.entered <- struct{}{}
		<-gate.release
	}
	if f.stopOnDispatch {
		raw := json.RawMessage(`{"kind":"stop"}`)
		_, err = f.store.Update(i.ID, "stop-inflight", saved.Version, raw, func(dst *FactoryItem) error {
			return factoryApplyCommand(dst, FactoryCommand{Kind: "stop"}, time.Now())
		}, time.Now())
		if err != nil {
			return FactoryOutcome{}, err
		}
	}
	o := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if e.Kind == "spawn" {
		o.Worker = &FactoryWorker{AgentID: "worker", SessionID: "session", Role: e.WorkerRole, SpawnEffectID: e.ID}
	}
	if e.Kind == "stack" {
		// The stack's base is the commit the fake observation answers, so an
		// item whose needs are met starts on something a spawn can stand on.
		o.BaseSHA = f.observation.BaseSHA
	}
	return o, nil
}
func TestFactoryLoopDurableIntentAndRecoveryGate(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	req := factoryReq()
	i, err := store.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fake := &loopEffects{store: store, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(store, fake, time.Now)
	cmd := FactoryCommand{RequestID: "approve", ExpectedVersion: i.Version, Kind: "approve"}
	i, err = c.Command(context.Background(), i.ID, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.seen) != 0 {
		t.Fatal("dispatched before recovery gate")
	}
	c.admitAfterRecovery()
	if err = c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.seen) != 1 || fake.seen[0] != "spawn" {
		t.Fatalf("effects=%v", fake.seen)
	}
	saved, _ := store.Get(i.ID)
	if saved.BaseSHA != "base" {
		t.Fatalf("base not persisted: %q", saved.BaseSHA)
	}
	if saved.Effects[0].Status != "completed" {
		t.Fatalf("saved effect=%+v", saved.Effects[0])
	}
}
func TestFactoryLoopRepairPromptEvidence(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: "head", Status: "completed", Conclusion: "failure", LogTail: "compile failed"}}}, Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Title: "broken API", Severity: "blocking"}}}}}
	prompt, err := BuildFactoryPrompt(i, FactoryEffect{ID: "repair", Kind: "implement", Round: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "compile failed") || !strings.Contains(prompt, "broken API") || !strings.Contains(prompt, "infrastructure_suspected") {
		t.Fatalf("repair evidence missing: %s", prompt)
	}
}
func TestFactoryLoopNoProgressGrantContinues(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "repairing"
	i.Effects = []FactoryEffect{{Kind: "resume", Status: "completed"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, TreeSHA: "same", Review: &FactoryReport{Findings: []ReviewFinding{{Title: "bug", Severity: "blocking"}}}}, {Number: 2, ApprovalRevision: 1, TreeSHA: "same", FinishedAt: now.Add(-time.Hour), Review: &FactoryReport{Findings: []ReviewFinding{{Title: "bug", Severity: "blocking"}}}}}
	i.Grants = append(i.Grants, FactoryGrant{ID: "retry", AdditionalRounds: 1, At: now})
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 3 {
		t.Fatalf("grant failed: %+v %v", e, err)
	}
}

// TestFactoryLoopFIFOAndIdleRelease pins the order one tick visits items in
// (spec §3.2): work that has already started goes before work that has not,
// and within each group the oldest approval goes first. An item waiting on the
// person no longer holds the queue back — at one lane it holds only its own
// worker, and the item behind it is visited (spec §3.1).
func TestFactoryLoopFIFOAndIdleRelease(t *testing.T) {
	now := time.Now().UTC()
	a := loopItem()
	a.ID = "z"
	a.State = "queued"
	a.ApprovedAt = now.Add(-time.Minute)
	b := loopItem()
	b.ID = "a"
	b.State = "queued"
	b.ApprovedAt = now
	order := factoryScheduleOrder([]FactoryItem{b, a})
	if len(order) != 2 || order[0].ID != "z" || order[1].ID != "a" {
		t.Fatalf("FIFO order = %+v", order)
	}

	// A started item goes before the queued ones, whatever its approval time.
	started := loopItem()
	started.ID = "m"
	started.State = "checking"
	started.ApprovedAt = now.Add(time.Hour)
	started.Effects = []FactoryEffect{{ID: "spawn", Kind: "spawn", Status: "completed"}}
	order = factoryScheduleOrder([]FactoryItem{a, started, b})
	if len(order) != 3 || order[0].ID != "m" || order[1].ID != "z" || order[2].ID != "a" {
		t.Fatalf("started work did not go first: %+v", order)
	}

	// An item waiting on the person is still visited, and the item behind it
	// with it: it is no longer a blocked slot.
	blocked := loopItem()
	blocked.ID = "q"
	blocked.State = "needs_input"
	blocked.Decision = &FactoryDecision{ID: "q"}
	blocked.ApprovedAt = now.Add(-time.Hour)
	blocked.Effects = []FactoryEffect{{ID: "implement", Kind: "implement", Status: "completed"}}
	order = factoryScheduleOrder([]FactoryItem{blocked, b})
	if len(order) != 2 || order[0].ID != "q" || order[1].ID != "a" {
		t.Fatalf("the waiting item took the queue with it: %+v", order)
	}

	// An item whose own effect is in flight is left out of the order: the
	// passes before it reconcile that effect, and it holds nothing else back.
	inFlight := loopItem()
	inFlight.ID = "x"
	inFlight.Effects = []FactoryEffect{{ID: "implement", Kind: "implement", Status: "dispatched"}}
	if order := factoryScheduleOrder([]FactoryItem{inFlight, b}); len(order) != 1 || order[0].ID != "a" {
		t.Fatalf("an item with an effect in flight was visited: %+v", order)
	}
}

// TestFactoryLoopNeedsInputAnswerStaysInItsRound proves design D2: the answer to
// a worker's question is part of the round's own work, so the implementer it
// resumes is that round's turn and no new round is opened for it.
func TestFactoryLoopNeedsInputAnswerStaysInItsRound(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "needs_input"
	i.Rounds = []FactoryRound{{Number: 1, ImplementEffectID: "first"}}
	i.Effects = []FactoryEffect{{ID: "first", Kind: "implement", Status: "completed", Outcome: &FactoryOutcome{EffectID: "first", Confirmed: true, Report: &FactoryReport{Outcome: "needs_input", Question: "which?", Reason: "ambiguous"}}}}
	i.Decision = &FactoryDecision{ID: "q", Kind: "question", EffectID: "first"}
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "answer", DecisionID: "old", Answer: "yes"}, now); err == nil {
		t.Fatal("stale decision accepted")
	}
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "answer", DecisionID: "q", Answer: "yes"}, now); err != nil {
		t.Fatal(err)
	}
	next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 1 {
		t.Fatalf("answer did not resume its own round: %+v %v", e, err)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("the answer opened a round of its own: %+v", next.Rounds)
	}
}
func TestFactoryLoopStopDuringDispatchPreservesCommand(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	i, err := store.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fake := &loopEffects{store: store, observation: FactoryObservation{BaseSHA: "base"}, stopOnDispatch: true}
	c := NewFactoryController(store, fake, time.Now)
	_, err = c.Command(context.Background(), i.ID, FactoryCommand{RequestID: "approve", ExpectedVersion: i.Version, Kind: "approve"})
	if err != nil {
		t.Fatal(err)
	}
	c.admitAfterRecovery()
	if err = c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, _ := store.Get(i.ID)
	if saved.State != "stopping" || saved.Effects[0].Status != "completed" {
		t.Fatalf("stop/completion lost: state=%s effect=%s", saved.State, saved.Effects[0].Status)
	}
}
func TestFactoryLoopReadyRevisionRevokesAndDrafts(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "ready"
	i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: false, HeadSHA: "old", BaseSHA: "base"}}
	i.Effects = []FactoryEffect{{ID: "ready", Kind: "set_ready", Status: "completed", Outcome: &FactoryOutcome{EffectID: "ready", Confirmed: true}}}
	moved := i.PRs[0]
	moved.HeadSHA = "new"
	next, e, err := AdvanceFactory(i, FactoryObservation{PR: &moved}, now)
	if err != nil || e == nil || e.Kind != "set_draft" || next.State == "ready" {
		t.Fatalf("ready not revoked: %s %+v %v", next.State, e, err)
	}
}
func TestFactoryReadyRerunRevokes(t *testing.T) {
	now := time.Now().UTC()
	for _, state := range []string{"failed", "blocked", "unavailable"} {
		t.Run(state, func(t *testing.T) {
			i := loopItem()
			i.State = "ready"
			i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
			p := i.PRs[0]
			ci := FactoryCI{HeadSHA: "head", Complete: state != "unavailable"}
			if state != "unavailable" {
				ci.Checks = []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: "head", Status: "completed", Conclusion: "failure"}}
			}
			if state == "blocked" {
				ci.Checks[0].Conclusion = "cancelled"
			}
			n, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, now)
			if err != nil || n.State == "ready" {
				t.Fatalf("stale readiness: state=%s effect=%+v err=%v", n.State, e, err)
			}
			if e == nil || e.Kind != "set_draft" {
				t.Fatalf("rerun did not draft: %+v", e)
			}
		})
	}
}
func TestFactoryActivePRMovement(t *testing.T) {
	now := time.Now().UTC()
	for _, stage := range []string{"checking", "reviewing"} {
		for _, movement := range []string{"closed", "head", "base", "remote", "identity"} {
			t.Run(stage+"/"+movement, func(t *testing.T) {
				i := loopItem()
				i.State = stage
				i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
				i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, HeadSHA: "head", BaseSHA: "base", Findings: []ReviewFinding{}}}}
				role := "implementer"
				if stage == "reviewing" {
					role = "reviewer"
				}
				i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: role, Status: "completed"}}
				p := i.PRs[0]
				obs := FactoryObservation{PR: &p, RemoteHead: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}}
				switch movement {
				case "closed":
					p.State = "merged"
				case "head":
					p.HeadSHA = "other"
				case "base":
					p.BaseSHA = "other"
				case "remote":
					obs.RemoteHead = "other"
				case "identity":
					p.NodeID = "other"
				}
				if movement == "head" || movement == "remote" {
					i = pastForgePatience(i, now)
				}
				n, e, err := AdvanceFactory(i, obs, now)
				if err != nil || e != nil {
					t.Fatalf("advanced moved PR: %+v %v", e, err)
				}
				if movement == "closed" {
					// The run is still going, so the merge is the person's to decide
					// about: the derivation records it and stops on the delivery
					// question instead of closing the item (factoryClosureModeOf).
					if n.State != "needs_input" || n.Decision == nil || n.Decision.Kind != "delivery_decision" {
						t.Fatalf("state=%s decision=%+v", n.State, n.Decision)
					}
				} else if n.Decision == nil || n.Decision.Kind != "conflict" {
					t.Fatalf("decision=%+v", n.Decision)
				}
			})
		}
	}
}
func TestFactoryReadyRejectsSameSHAChangedRefs(t *testing.T) {
	i := loopItem()
	i.State = "reviewing"
	i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, HeadSHA: "head", BaseSHA: "base", Findings: []ReviewFinding{}}}}
	i.Effects = []FactoryEffect{{Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
	for _, ref := range []string{"head", "base", "identity"} {
		t.Run(ref, func(t *testing.T) {
			p := i.PRs[0]
			switch ref {
			case "head":
				p.HeadRef = "other"
			case "base":
				p.BaseRef = "other"
			case "identity":
				p.Number = 2
			}
			ci := FactoryCI{HeadSHA: "head", Complete: true}
			n, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, time.Now())
			if err != nil || e != nil || n.Decision == nil || n.Decision.Kind != "conflict" {
				t.Fatalf("retarget accepted: %+v %+v %v", n.Decision, e, err)
			}
		})
	}
}
func TestFactoryLoopCommandReplayAndConflict(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	i, err := store.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(store, &loopEffects{store: store}, time.Now)
	cmd := FactoryCommand{RequestID: "approve", Kind: "approve", ExpectedVersion: i.Version}
	first, err := c.Command(context.Background(), i.ID, cmd)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := c.Command(context.Background(), i.ID, cmd)
	if err != nil || replayed.Version != first.Version {
		t.Fatalf("replay: %+v %v", replayed, err)
	}
	cmd.Kind = "stop"
	if _, err = c.Command(context.Background(), i.ID, cmd); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("conflicting replay: %v", err)
	}
	cmd.RequestID = "stale"
	if _, err = c.Command(context.Background(), i.ID, cmd); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stale browser version: %v", err)
	}
}

// TestFactoryLoopAnsweredQuestionSpendsNothing proves design D1 and D2 together:
// the answer to a worker's question resumes the round it was asked in, and a
// round whose only cause is that question is free, so a spent allowance does not
// stop it.
func TestFactoryLoopAnsweredQuestionSpendsNothing(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "needs_input"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "first", BaseSHA: "base"}}
	i.Effects = []FactoryEffect{{ID: "first", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "first", Confirmed: true, Report: &FactoryReport{Outcome: "needs_input", Question: "which?", Reason: "ambiguous"}}}}
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 1}}
	i.Decision = &FactoryDecision{ID: "q", Kind: "question", EffectID: "first"}
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "answer", DecisionID: "q", Answer: "use A"}, now); err != nil {
		t.Fatal(err)
	}
	next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 1 {
		t.Fatalf("the answer derived %+v (decision %+v) err=%v, want the implement of round 1", e, next.Decision, err)
	}
	if next.Decision != nil {
		t.Fatalf("an answered question was stopped for the allowance: %+v", next.Decision)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("the answer opened a round of its own: %+v", next.Rounds)
	}
}
func TestFactoryLoopRetryRequiresIdle(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	i, err := store.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i, err = store.Update(i.ID, "blocked", i.Version, json.RawMessage(`{"blocked":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "q"}
		dst.Workers = []FactoryWorker{{AgentID: "worker", Role: "implementer"}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fake := &loopEffects{store: store, observation: FactoryObservation{RuntimeKnown: true, TurnIdle: false, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(store, fake, time.Now)
	cmd := FactoryCommand{RequestID: "retry", ExpectedVersion: i.Version, Kind: "retry", DecisionID: "q", Reason: "continue", AdditionalRounds: 1}
	if _, err = c.Command(context.Background(), i.ID, cmd); err == nil {
		t.Fatal("retry admitted while worker active")
	}
	fake.observation.TurnIdle = true
	if _, err = c.Command(context.Background(), i.ID, cmd); err != nil {
		t.Fatal(err)
	}
}
func TestFactoryLoopFreshEvidenceMarksReady(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "reviewing"
	i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}}}
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
	p := i.PRs[0]
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	_, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("fresh evidence: %+v %v", e, err)
	}
	p.HeadSHA = "moved"
	n, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, now)
	if err != nil || e != nil || n.Decision == nil || n.Decision.Kind != "conflict" {
		t.Fatalf("moved head: %+v %+v %v", n.Decision, e, err)
	}
}

// reviewedRoundItem is the item both readiness paths read: one round whose
// review describes its head, checks passed on the round's head, and the delivery
// PR open on that same head as a draft. The findings are the only variable.
func reviewedRoundItem(findings []ReviewFinding) FactoryItem {
	i := loopItem()
	i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: findings}}}
	return i
}

// TestFactoryReviewBlocksReadyOnlyOnRepairableFindings pins the one rule that
// decides whether a review blocks readiness (design C1: only blocking and
// should-fix findings block readiness): a nit is recorded and never starts a
// repair round, while blocking, should-fix, and a severity the parse would have
// refused all keep the item off ready.
func TestFactoryReviewBlocksReadyOnlyOnRepairableFindings(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name string
		// findings is the round's review. parkKind is the effect the reviewer's
		// park derives: the ready step, or the resume that hands the findings
		// back to the implementer. stepKind is the implement step the next
		// round's derivation becomes, or the ready step.
		findings []ReviewFinding
		parkKind string
		parkRole string
		stepKind string
	}{
		{"nit-only", []ReviewFinding{{Title: "tidy the naming", Severity: "nit"}}, "set_ready", "", "set_ready"},
		{"should-fix", []ReviewFinding{{Title: "narrow the API", Severity: "should-fix"}}, "resume", "implementer", "implement"},
		{"blocking", []ReviewFinding{{Title: "broken", Severity: "blocking"}}, "resume", "implementer", "implement"},
		// A journalled review is read back, never re-parsed: an unknown severity
		// fails safe and blocks.
		{"unknown severity", []ReviewFinding{{Title: "?", Severity: "mystery"}}, "resume", "implementer", "implement"},
	}
	for _, tc := range cases {
		// The reviewer parked with the round's review in hand.
		t.Run("reviewer park/"+tc.name, func(t *testing.T) {
			i := reviewedRoundItem(tc.findings)
			i.State = "reviewing"
			i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
			p := i.PRs[0]
			ci := FactoryCI{HeadSHA: "head", Complete: true}
			_, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, now)
			if err != nil || e == nil || e.Kind != tc.parkKind || e.WorkerRole != tc.parkRole {
				t.Fatalf("%s: %+v %v", tc.name, e, err)
			}
		})
		// The implementer's next turn is derived over the previous round.
		t.Run("implement derivation/"+tc.name, func(t *testing.T) {
			i := reviewedRoundItem(tc.findings)
			i.State = "repairing"
			i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed"}}
			p := i.PRs[0]
			ci := FactoryCI{HeadSHA: "head", Complete: true}
			_, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, now)
			if err != nil || e == nil || e.Kind != tc.stepKind {
				t.Fatalf("%s: %+v %v", tc.name, e, err)
			}
			if tc.stepKind == "implement" && (e.WorkerRole != "implementer" || e.Round != 2) {
				t.Fatalf("%s: derived %+v", tc.name, e)
			}
		})
	}
}

// TestFactoryRoundReviewedIgnoresNitsOnly proves the reviewed test itself runs
// on the same rule: a nit-only review of the round's head is a review, a
// should-fix one is not.
func TestFactoryRoundReviewedIgnoresNitsOnly(t *testing.T) {
	i := loopItem()
	round := func(findings []ReviewFinding) FactoryRound {
		return FactoryRound{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: findings}}
	}
	if !factoryRoundReviewed(i, round([]ReviewFinding{{Title: "tidy", Severity: "nit"}})) {
		t.Fatal("a nit-only review of the round's head was not a review")
	}
	if factoryRoundReviewed(i, round([]ReviewFinding{{Title: "narrow", Severity: "should-fix"}})) {
		t.Fatal("a should-fix review was taken as a review of a ready head")
	}
	if factoryRoundReviewed(i, round([]ReviewFinding{{Title: "broken", Severity: "blocking"}})) {
		t.Fatal("a blocking review was taken as a review of a ready head")
	}
}

// repairReviewItem is an item at the review of round 2, the repair of round 1:
// round 1's review reported earlier, the round's head is the draft PR's head
// with its checks passed, and the review effect is the one completing. The
// findings and the paths the repair changed are the only variables.
func repairReviewItem(earlier []ReviewFinding) FactoryItem {
	i := loopItem()
	i.State = "reviewing"
	i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-2", BaseSHA: "base"}}
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", Review: &FactoryReport{OperationID: "impl-1", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1", Findings: earlier}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2", CI: &FactoryCI{HeadSHA: "head-2", Complete: true}},
	}
	i.Effects = []FactoryEffect{{ID: "review-2", Kind: "review", WorkerRole: "reviewer", Status: "dispatched", Round: 2, ApprovalRevision: 1}}
	return i
}

// completeFactoryReview records the newest effect's review onto the item's
// newest round with the paths a repair changed, the way the controller records
// a completed reviewer turn.
func completeFactoryReview(t *testing.T, i FactoryItem, findings []ReviewFinding, changed []string) FactoryItem {
	t.Helper()
	e := i.Effects[len(i.Effects)-1]
	r := i.Rounds[len(i.Rounds)-1]
	out, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{
		EffectID:     e.ID,
		Confirmed:    true,
		HeadSHA:      r.HeadSHA,
		TreeSHA:      r.TreeSHA,
		ChangedPaths: changed,
		Report:       &FactoryReport{OperationID: e.ID, Outcome: "complete", InputsAccessible: true, BaseSHA: r.BaseSHA, HeadSHA: r.HeadSHA, Findings: findings},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// reviewerParkReady drives a recorded review through the reviewer's park and
// returns the item and the step it derives next, so a test can see whether the
// recorded review lets the item go ready.
func reviewerParkReady(t *testing.T, i FactoryItem) (FactoryItem, *FactoryEffect) {
	t.Helper()
	now := time.Now().UTC()
	n, park, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || park == nil || park.Kind != "park" || park.WorkerRole != "reviewer" {
		t.Fatalf("the review's park: %+v %v", park, err)
	}
	if n, err = CompleteFactoryEffect(n, park.ID, FactoryOutcome{EffectID: park.ID, Confirmed: true}, now); err != nil {
		t.Fatal(err)
	}
	head := n.Rounds[len(n.Rounds)-1].HeadSHA
	p := n.PRs[len(n.PRs)-1]
	n, ready, err := AdvanceFactory(n, FactoryObservation{PR: &p, CI: &FactoryCI{HeadSHA: head, Complete: true}}, now)
	if err != nil {
		t.Fatal(err)
	}
	return n, ready
}

// completeFactoryReviewWithAnswers records the newest effect's review onto the
// item's newest round with the answers about the earlier review's findings.
func completeFactoryReviewWithAnswers(t *testing.T, i FactoryItem, findings []ReviewFinding, answers []FindingAnswer) FactoryItem {
	t.Helper()
	e := i.Effects[len(i.Effects)-1]
	r := i.Rounds[len(i.Rounds)-1]
	out, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{
		EffectID:  e.ID,
		Confirmed: true,
		HeadSHA:   r.HeadSHA,
		TreeSHA:   r.TreeSHA,
		Report: &FactoryReport{
			OperationID: e.ID, Outcome: "complete", InputsAccessible: true,
			BaseSHA: r.BaseSHA, HeadSHA: r.HeadSHA,
			Findings: findings, FindingAnswers: answers,
		},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestFactoryRepairReviewOutsideTheRepairClearsWhenEarlierFixed pins design D5
// at readiness: a repeat review whose only findings are should-fix findings
// outside the repair, with every earlier finding answered fixed and no blocking
// finding, clears the round and lets the item go ready. The finding keeps its
// severity and its outsideRepair label: it is not rewritten to a nit.
func TestFactoryRepairReviewOutsideTheRepairClearsWhenEarlierFixed(t *testing.T) {
	now := time.Now().UTC()
	i := completeFactoryReviewWithAnswers(t, repairReviewItem([]ReviewFinding{
		{Severity: "should-fix", Path: "web/repair.go", Title: "earlier defect"},
	}),
		[]ReviewFinding{{Severity: "should-fix", Path: "web/other.go", Title: "narrow the API", OutsideRepair: true}},
		[]FindingAnswer{{ID: "1/0", Fixed: true}})
	f := i.Rounds[1].Review.Findings[0]
	if f.Severity != "should-fix" || !f.OutsideRepair || f.ReportedSeverity != "" {
		t.Fatalf("the review recorded the outside-repair finding as %+v", f)
	}
	if !factoryRoundReviewClears(i, i.Rounds[1]) {
		t.Fatal("a repeat review with only should-fix findings outside the repair, every earlier finding fixed, did not clear")
	}
	n, ready := reviewerParkReady(t, i)
	if ready == nil || ready.Kind != "set_ready" {
		t.Fatalf("the clearing review derived %+v, want set_ready", ready)
	}
	pr := n.PRs[len(n.PRs)-1]
	pr.Draft = false
	n, err := CompleteFactoryEffect(n, ready.ID, FactoryOutcome{EffectID: ready.ID, Confirmed: true, PR: &pr}, now)
	if err != nil || n.State != "ready" {
		t.Fatalf("the clearing review did not take the item to ready: %s %v", n.State, err)
	}
}

// TestFactoryRepeatReviewSendsBack pins what sends a repeat review back (design
// D5): an unfixed earlier finding (including one left without an answer), a
// should-fix finding inside the repair's diff, and any blocking finding. A nit
// outside the repair does not.
func TestFactoryRepeatReviewSendsBack(t *testing.T) {
	earlier := []ReviewFinding{{Severity: "should-fix", Path: "web/repair.go", Title: "earlier defect"}}
	cases := []struct {
		name     string
		earlier  []ReviewFinding
		findings []ReviewFinding
		answers  []FindingAnswer
		clears   bool
	}{
		{"earlier finding unfixed", earlier, nil,
			[]FindingAnswer{{ID: "1/0", Fixed: false}}, false},
		{"earlier finding unanswered", earlier, nil, nil, false},
		{"should-fix inside the repair", nil,
			[]ReviewFinding{{Severity: "should-fix", Path: "web/repair.go", Title: "still broken"}}, nil, false},
		{"blocking outside the repair", nil,
			[]ReviewFinding{{Severity: "blocking", Path: "web/other.go", Title: "broken", OutsideRepair: true}}, nil, false},
		{"nit outside the repair", nil,
			[]ReviewFinding{{Severity: "nit", Path: "web/other.go", Title: "tidy", OutsideRepair: true}}, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i := completeFactoryReviewWithAnswers(t, repairReviewItem(tc.earlier), tc.findings, tc.answers)
			if got := factoryRoundReviewClears(i, i.Rounds[1]); got != tc.clears {
				t.Fatalf("factoryRoundReviewClears = %v, want %v (review %+v)", got, tc.clears, i.Rounds[1].Review)
			}
			if !tc.clears && !factoryRoundCalledForRepair(i, i.Rounds[1]) {
				t.Fatal("a review that sends the item back was not called for repair")
			}
		})
	}
}

// TestFactoryFirstReviewIsUnchanged pins the boundary of design D5: the first
// review of an approval reads the whole branch, so an outsideRepair label is not
// honoured there and a should-fix finding still sends the change back.
func TestFactoryFirstReviewIsUnchanged(t *testing.T) {
	i := loopItem()
	i.State = "reviewing"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree"}}
	i.Effects = []FactoryEffect{{ID: "review-1", Kind: "review", WorkerRole: "reviewer", Status: "dispatched", Round: 1, ApprovalRevision: 1}}
	i = completeFactoryReviewWithAnswers(t, i,
		[]ReviewFinding{{Severity: "should-fix", Path: "web/other.go", Title: "narrow the API", OutsideRepair: true}}, nil)
	f := i.Rounds[0].Review.Findings[0]
	if f.Severity != "should-fix" || f.ReportedSeverity != "" {
		t.Fatalf("the approval's first review was changed: %+v", f)
	}
	if factoryRoundReviewClears(i, i.Rounds[0]) {
		t.Fatal("a first review with a should-fix finding cleared")
	}
}

// TestFactoryNotConvergingCountsOnlyFindingsThatSendBack pins design D5 at the
// convergence rule: three reviews whose findings are all should-fix findings
// outside the repair have counts of zero, so they neither trip not_converging
// nor spend a round; the review clears and the item goes ready.
func TestFactoryNotConvergingCountsOnlyFindingsThatSendBack(t *testing.T) {
	rounds := []FactoryRound{
		convergenceRound(1, 0, factoryConvergenceNow.Add(time.Minute)),
		convergenceRound(2, 0, factoryConvergenceNow.Add(2*time.Minute)),
		convergenceRound(3, 0, factoryConvergenceNow.Add(3*time.Minute)),
	}
	for _, n := range []int{1, 2} {
		rounds[n].Review.Findings = []ReviewFinding{{
			Severity: "should-fix", Title: fmt.Sprintf("tidy the other file %d", n+1),
			Path: "web/other.go", OutsideRepair: true,
		}}
		rounds[n].CI = &FactoryCI{HeadSHA: rounds[n].HeadSHA, Complete: true}
	}
	rounds[0].CI = &FactoryCI{HeadSHA: rounds[0].HeadSHA, Complete: true}
	i := convergenceItem(rounds...)
	i.PRs = []FactoryPR{{Number: 1, HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-3", BaseSHA: "base"}}

	reviews := factoryApprovalReviews(i)
	if len(reviews) != 3 {
		t.Fatalf("reviews = %d, want 3", len(reviews))
	}
	for n, r := range reviews {
		if r.Count != 0 {
			t.Fatalf("review %d count = %d, want 0: an outside-repair should-fix does not send back", n, r.Count)
		}
	}
	if factoryReviewsNotConverging(reviews) {
		t.Fatal("three reviews of outside-repair should-fix findings stopped as not_converging")
	}
	pr := i.PRs[0]
	got, e, err := AdvanceFactory(i, FactoryObservation{PR: &pr, CI: i.Rounds[2].CI}, factoryConvergenceNow.Add(4*time.Minute))
	if err != nil || got.Decision != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("effect=%+v decision=%+v err=%v, want set_ready", e, got.Decision, err)
	}
}

// TestFactoryNoProgressOnlyAfterABlockingReview proves a repair round follows
// only a blocking review or a CI failure (design C1): a nit-only previous review
// with an unchanged tree raises no "no progress", because no repair was called
// for. A clearing review is not a repair cause, so the next round has nothing
// to repair and the guard stops it before no_progress is reached. A repair that
// leaves the tree unchanged while a check still fails also raises no_progress,
// not only a blocking review.
func TestFactoryNoProgressOnlyAfterABlockingReview(t *testing.T) {
	now := time.Now().UTC()
	rounds := func(findings []ReviewFinding) []FactoryRound {
		return []FactoryRound{
			{Number: 1, ApprovalRevision: 1, TreeSHA: "same", Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Title: "prior", Severity: "should-fix"}}}},
			{Number: 2, ApprovalRevision: 1, TreeSHA: "same", Review: &FactoryReport{Outcome: "complete", Findings: findings, FindingAnswers: []FindingAnswer{{ID: "1/0", Fixed: true}}}},
		}
	}
	i := loopItem()
	i.State = "repairing"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed"}}
	i.Rounds = rounds([]ReviewFinding{{Title: "tidy", Severity: "nit"}})
	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "nothing_to_repair" {
		t.Fatalf("a nit-only review did not raise nothing_to_repair: %+v %+v %v", got.Decision, e, err)
	}
	i.Rounds = rounds([]ReviewFinding{{Title: "narrow", Severity: "should-fix"}})
	got, e, err = AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "no_progress" {
		t.Fatalf("a should-fix review did not raise no_progress: %+v %+v %v", got.Decision, e, err)
	}
}

// factoryConvergenceNow is the time the convergence fixtures stand at.
var factoryConvergenceNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// convergenceRound is one round of a convergence fixture: a complete review
// under the item's first approval with count findings a repair has to answer,
// finished at finished. A negative count is a round with no review at all — one
// that only waited for CI, or a repair of a conflict — which the window does not
// read (design C3).
func convergenceRound(number, count int, finished time.Time) FactoryRound {
	r := FactoryRound{Number: number, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: fmt.Sprintf("head-%d", number), TreeSHA: fmt.Sprintf("tree-%d", number), StartedAt: finished.Add(-time.Minute), FinishedAt: finished}
	if count < 0 {
		return r
	}
	findings := make([]ReviewFinding, 0, count)
	for n := 0; n < count; n++ {
		findings = append(findings, ReviewFinding{Title: fmt.Sprintf("finding %d", n+1), Severity: "should-fix", Path: fmt.Sprintf("web/finding%d.go", n+1)})
	}
	r.Review = &FactoryReport{OperationID: fmt.Sprintf("review-%d", number), Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: r.HeadSHA, Findings: findings}
	return r
}

// convergenceAnswers fills each review's FindingAnswers with every earlier
// review's findings answered fixed true, so a valid repeat review's count stays
// its own new findings.
func convergenceAnswers(rounds []FactoryRound) []FactoryRound {
	for n := range rounds {
		if rounds[n].Review == nil {
			continue
		}
		var answers []FindingAnswer
		for m := 0; m < n; m++ {
			if rounds[m].Review == nil {
				continue
			}
			for idx := range rounds[m].Review.Findings {
				answers = append(answers, FindingAnswer{ID: factoryEarlierFindingID(rounds[m].Number, idx), Fixed: true})
			}
		}
		rounds[n].Review.FindingAnswers = answers
	}
	return rounds
}

// convergenceRounds is one convergenceRound per count, oldest first, a minute
// apart.
func convergenceRounds(counts ...int) []FactoryRound {
	rounds := make([]FactoryRound, 0, len(counts))
	for n, count := range counts {
		rounds = append(rounds, convergenceRound(n+1, count, factoryConvergenceNow.Add(time.Duration(n+1)*time.Minute)))
	}
	return convergenceAnswers(rounds)
}

// convergenceItem is an item at the implement step after rounds: the resume that
// follows its newest review completed, so the next step AdvanceFactory derives
// is another implement round unless a rule stops it first.
func convergenceItem(rounds ...FactoryRound) FactoryItem {
	i := loopItem()
	i.State = "repairing"
	i.Stage = "resume"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed"}}
	i.Rounds = rounds
	return i
}

// TestFactoryNotConvergingStopsRoundsThatDoNotFall pins design C3 at the
// controller: an item whose blocking and should-fix count has not fallen across
// its last three reviews stops with its own decision, instead of spending the
// rest of its allowance on rounds that buy the same repair again. One whose
// count did fall keeps its round.
func TestFactoryNotConvergingStopsRoundsThatDoNotFall(t *testing.T) {
	cases := []struct {
		name   string
		counts []int
		stop   bool
	}{
		{"three reviews that found as much as each other", []int{1, 1, 1}, true},
		{"a review that found more, then less", []int{3, 4, 2}, false},
		{"a review that found less", []int{2, 1, 1}, false},
		{"a fourth review that stopped falling", []int{2, 1, 1, 1}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, e, err := AdvanceFactory(convergenceItem(convergenceRounds(tc.counts...)...), FactoryObservation{}, factoryConvergenceNow)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.stop {
				if got.Decision != nil {
					t.Fatalf("%v stopped: %+v", tc.counts, got.Decision)
				}
				if e == nil || e.Kind != "implement" {
					t.Fatalf("%v derived %+v, want another round", tc.counts, e)
				}
				return
			}
			if e != nil || got.Decision == nil || got.Decision.Kind != "not_converging" {
				t.Fatalf("%v: effect=%+v decision=%+v err=%v, want not_converging", tc.counts, e, got.Decision, err)
			}
			if got.State != "needs_input" {
				t.Fatalf("%v stopped in state %q, want the person to be asked", tc.counts, got.State)
			}
		})
	}
}

// TestFactoryNotConvergingReasonNamesTheCountsAndOpenFindings proves the stop
// says what it read: the count of findings a repair has to answer in each review
// of the approval, oldest first, and the findings the newest review left open,
// bounded so the reason stays one line.
func TestFactoryNotConvergingReasonNamesTheCountsAndOpenFindings(t *testing.T) {
	rounds := convergenceRounds(2, 1, 1, 1)
	longFinding := "a title a reviewer wrote at length " + strings.Repeat("and on ", 60)
	rounds[1].Review.Findings = []ReviewFinding{{Title: longFinding, Severity: "blocking"}}
	rounds[len(rounds)-1].Review.Findings = []ReviewFinding{
		{Title: longFinding, Severity: "blocking"},
		{Title: "tidy the comment", Severity: "nit"},
	}
	got, e, err := AdvanceFactory(convergenceItem(rounds...), FactoryObservation{}, factoryConvergenceNow)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "not_converging" {
		t.Fatalf("effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
	reason := got.Decision.Reason
	if !strings.Contains(reason, "should-fix and blocking per review: 2, 1, 1, 1") {
		t.Fatalf("the reason does not name the counts: %q", reason)
	}
	if !strings.Contains(reason, "a title a reviewer wrote at length") {
		t.Fatalf("the reason does not name the open findings: %q", reason)
	}
	if strings.Contains(reason, "tidy the comment") {
		t.Fatalf("the reason names a nit as open: %q", reason)
	}
	if !strings.Contains(reason, "…") || len([]rune(reason)) > 400 {
		t.Fatalf("a long finding was not shortened to fit: %q", reason)
	}
}

// TestFactoryNotConvergingIgnoresReviewsOfAnEarlierApproval proves the window is
// the current approval's progress: the reviews of an approval that has been
// superseded are not this repair's rounds, so they neither trip the stop nor
// make up the three reviews it needs.
func TestFactoryNotConvergingIgnoresReviewsOfAnEarlierApproval(t *testing.T) {
	rounds := convergenceRounds(1, 1, 1, 1, 1)
	got, e, err := AdvanceFactory(convergenceItem(rounds...), FactoryObservation{}, factoryConvergenceNow)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "not_converging" {
		t.Fatalf("five steady reviews of one approval: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}

	superseded := convergenceItem(rounds...)
	previous := superseded.Approvals[len(superseded.Approvals)-1]
	previous.Revision = 2
	superseded.Approvals = append(superseded.Approvals, previous)
	for n := 0; n < 3; n++ {
		superseded.Rounds[n].ApprovalRevision = 1
	}
	superseded.Grants = append(superseded.Grants, FactoryGrant{ID: "extra", Reason: "more rounds", AdditionalRounds: 3, At: factoryConvergenceNow.Add(-time.Hour)})
	got, e, err = AdvanceFactory(superseded, FactoryObservation{}, factoryConvergenceNow)
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("two steady reviews of the current approval derived %+v (decision %+v, %v)", e, got.Decision, err)
	}
	if got.Decision != nil {
		t.Fatalf("the earlier approval's reviews stopped the item: %+v", got.Decision)
	}
}

// TestFactoryNotConvergingIgnoresRoundsWithoutAReview proves a round that was
// never reviewed — one that only waited for CI — neither feeds the window nor
// breaks it: the three reviews either side of it are still the last three.
func TestFactoryNotConvergingIgnoresRoundsWithoutAReview(t *testing.T) {
	rounds := convergenceAnswers([]FactoryRound{
		convergenceRound(1, 1, factoryConvergenceNow.Add(time.Minute)),
		convergenceRound(2, -1, factoryConvergenceNow.Add(2*time.Minute)),
		convergenceRound(3, 1, factoryConvergenceNow.Add(3*time.Minute)),
		convergenceRound(4, 1, factoryConvergenceNow.Add(4*time.Minute)),
	})
	got, e, err := AdvanceFactory(convergenceItem(rounds...), FactoryObservation{}, factoryConvergenceNow)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "not_converging" {
		t.Fatalf("a CI-only round broke the window: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
	if !strings.Contains(got.Decision.Reason, "should-fix and blocking per review: 1, 1, 1") {
		t.Fatalf("the window read the round without a review: %q", got.Decision.Reason)
	}
}

// TestFactoryNotConvergingWaitsForAReviewAfterTheGrant proves a retry that buys
// rounds is not answered by the reviews the person already saw: the rule fires
// only on a review completed after the newest grant, so the same three reviews
// keep the item running, and the next review that stops falling stops it again.
func TestFactoryNotConvergingWaitsForAReviewAfterTheGrant(t *testing.T) {
	stopped, e, err := AdvanceFactory(convergenceItem(convergenceRounds(1, 1, 1)...), FactoryObservation{}, factoryConvergenceNow)
	if err != nil || e != nil || stopped.Decision == nil || stopped.Decision.Kind != "not_converging" {
		t.Fatalf("three steady reviews: effect=%+v decision=%+v err=%v", e, stopped.Decision, err)
	}

	granted := stopped
	grantedAt := factoryConvergenceNow.Add(time.Hour)
	if err := factoryApplyCommand(&granted, FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: granted.Decision.ID, Reason: "the repair is still landing", AdditionalRounds: 3}, grantedAt); err != nil {
		t.Fatal(err)
	}
	got, e, err := AdvanceFactory(granted, FactoryObservation{}, grantedAt.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "implement" || got.Decision != nil {
		t.Fatalf("the granted retry was stopped by the reviews it answered: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}

	granted.Rounds = convergenceAnswers(append(granted.Rounds, convergenceRound(4, 1, grantedAt.Add(2*time.Hour))))
	got, e, err = AdvanceFactory(granted, FactoryObservation{}, grantedAt.Add(3*time.Hour))
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "not_converging" {
		t.Fatalf("a review after the grant that still did not fall: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
}

// TestFactoryNotConvergingLetsANitOnlyReviewGoReady proves the stop reads the
// findings a repair has to answer and nothing else: three reviews of nits block
// nothing, so plan 1's readiness rule answers and the item derives set_ready
// rather than a stop (design C1, C3).
func TestFactoryNotConvergingLetsANitOnlyReviewGoReady(t *testing.T) {
	i := convergenceItem(convergenceRounds(0, 0, 0)...)
	last := len(i.Rounds) - 1
	i.Rounds[last].Review.Findings = []ReviewFinding{{Title: "tidy the comment", Severity: "nit"}}
	i.Rounds[last].CI = &FactoryCI{HeadSHA: i.Rounds[last].HeadSHA, Complete: true}
	i.PRs = []FactoryPR{{Number: 1, HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: i.Rounds[last].HeadSHA, BaseSHA: "base"}}
	pr := i.PRs[0]
	got, e, err := AdvanceFactory(i, FactoryObservation{PR: &pr, CI: i.Rounds[last].CI}, factoryConvergenceNow)
	if err != nil || e == nil || e.Kind != "set_ready" || got.Decision != nil {
		t.Fatalf("a nit-only review derived %+v (decision %+v, %v), want set_ready", e, got.Decision, err)
	}
}

type blockedLoopEffects struct {
	started   chan struct{}
	release   chan struct{}
	cancelled chan struct{}
	readyPR   FactoryPR
}

func (f *blockedLoopEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	if e.Kind == "implement" {
		select {
		case f.started <- struct{}{}:
		default:
		}
		<-f.release
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "done"}, HeadSHA: "head", TreeSHA: "tree"}, nil
	}
	return FactoryOutcome{EffectID: e.ID, Confirmed: true}, nil
}
func (f *blockedLoopEffects) Observe(_ context.Context, i FactoryItem) (FactoryObservation, error) {
	if i.State == "ready" {
		return FactoryObservation{PR: &f.readyPR}, nil
	}
	return FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}, nil
}
func (f *blockedLoopEffects) Cancel(_ context.Context, _ FactoryItem) error {
	select {
	case f.cancelled <- struct{}{}:
	default:
	}
	return nil
}
func blockedFactoryItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	i, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.Update(i.ID, request+"-work", i.Version, json.RawMessage(`{"work":true}`), func(dst *FactoryItem) error {
		a := FactoryApproval{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}
		dst.Approvals = []FactoryApproval{a}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.State = "implementing"
		dst.ApprovedAt = time.Now().Add(-time.Hour)
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{{AgentID: "w", SessionID: "s", Role: "implementer"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "impl", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "impl", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, Worker: &dst.Workers[0]}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return i
}
func TestFactoryLoopStopCancelsActiveTurn(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i := blockedFactoryItem(t, s, "blocked")
	f := &blockedLoopEffects{started: make(chan struct{}, 1), release: make(chan struct{}), cancelled: make(chan struct{}, 1)}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	done := make(chan error, 1)
	go func() { done <- c.tick(context.Background()) }()
	select {
	case <-f.started:
	case <-time.After(time.Second):
		close(f.release)
		t.Fatal("model did not start")
	}
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		close(f.release)
		t.Fatal("scheduler blocked on model turn")
	}
	cmd := FactoryCommand{RequestID: "stop", ExpectedVersion: i.Version + 1, Kind: "stop"}
	current, _ := s.Get(i.ID)
	cmd.ExpectedVersion = current.Version
	if _, err = c.Command(context.Background(), i.ID, cmd); err != nil {
		close(f.release)
		t.Fatal(err)
	}
	select {
	case <-f.cancelled:
	case <-time.After(time.Second):
		close(f.release)
		t.Fatal("ACP cancel not sent")
	}
	close(f.release)
	deadline := time.After(time.Second)
	for {
		saved, _ := s.Get(i.ID)
		if len(saved.Effects) > 0 && saved.Effects[len(saved.Effects)-1].Status == "completed" {
			break
		}
		select {
		case <-deadline:
			t.Fatal("cancelled callback not persisted")
		case <-time.After(time.Millisecond * 5):
		}
	}
}
func TestFactoryLoopReadyMonitorDuringModelTurn(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = blockedFactoryItem(t, s, "blocked")
	req := factoryReq()
	req.RequestID = "ready-create"
	ready, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ready, err = s.Update(ready.ID, "ready-state", ready.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.BaseSHA = "base"
		dst.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: false, HeadSHA: "old", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "ready", Kind: "set_ready", Status: "completed", Outcome: &FactoryOutcome{EffectID: "ready", Confirmed: true}}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f := &blockedLoopEffects{started: make(chan struct{}, 1), release: make(chan struct{}), cancelled: make(chan struct{}, 1), readyPR: FactoryPR{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: false, HeadSHA: "new", BaseSHA: "base"}}
	c := NewFactoryController(s, f, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer close(f.release)
	c.admitAfterRecovery()
	go c.Run(ctx)
	select {
	case <-f.started:
	case <-time.After(time.Second):
		t.Fatal("model did not start")
	}
	deadline := time.After(time.Second)
	for {
		item, _ := s.Get(ready.ID)
		// The controller executes a prepared set_draft in the same tick that
		// creates it, so "prepared" is a transient stage this poll usually
		// loses: finding the effect already completed is stronger evidence the
		// monitor ran, not a failure. Its presence at this position — after the
		// set_ready the item started with — is what proves the ready PR was
		// observed while the model turn was blocked.
		if item.State != "ready" && len(item.Effects) == 2 && item.Effects[1].Kind == "set_draft" {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("ready PR not monitored during model turn: %+v", item)
		case <-time.After(time.Millisecond * 10):
			c.Wake()
		}
	}
}

// rivalObserveEffects makes one rival write to the item it is asked to observe:
// the ready monitor and the tick both observe a ready item, so one of their
// writes is always refused by the item's version.
type rivalObserveEffects struct {
	loopEffects
	once  sync.Once
	rival func(FactoryItem)
}

func (f *rivalObserveEffects) Observe(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
	f.once.Do(func() { f.rival(i) })
	return f.loopEffects.Observe(ctx, i)
}

// TestFactoryConflictOnOneItemDoesNotStopTheTick is the race the ready monitor
// and the tick can always have: both observe a ready item's pull request, and
// whichever writes second is refused by the item's version. A refusal is that
// item's business, not the tick's: the items behind it are still scheduled, and
// the loop survives to the next pass (spec §3.2). Before the per-item tick, the
// single picked item was never a ready one, so this race did not arise.
func TestFactoryConflictOnOneItemDoesNotStopTheTick(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	// The item the rival wins is a ready one, which carries no approval time and
	// so is scheduled first.
	req := factoryReq()
	req.RequestID = "ready-rival"
	ready, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	ready, err = s.Update(ready.ID, "ready-state", ready.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.BaseSHA = "base"
		dst.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: false, HeadSHA: "old", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "ready", Kind: "set_ready", Status: "completed", Outcome: &FactoryOutcome{EffectID: "ready", Confirmed: true}}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	behind := blockedFactoryItem(t, s, "behind")
	f := &rivalObserveEffects{
		loopEffects: loopEffects{store: s, observation: FactoryObservation{PR: &FactoryPR{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: false, HeadSHA: "new", BaseSHA: "base"}}},
	}
	// The rival write lands between the tick's snapshot and the write the tick
	// makes from it, which is exactly how the ready monitor's write lands.
	f.rival = func(i FactoryItem) {
		current, err := s.Get(i.ID)
		if err != nil {
			return
		}
		_, _ = s.Update(i.ID, "rival-write", current.Version, json.RawMessage(`{"rival":true}`), func(*FactoryItem) error { return nil }, now)
	}
	c := NewFactoryController(s, f, func() time.Time { return now })
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatalf("a lost race on %q ended the tick: %v", ready.ID, err)
	}
	// The item behind the loser was still scheduled: its prepared implement was
	// dispatched, and the scripted effect completes it at once.
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := s.Get(behind.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Effects) > 0 && got.Effects[len(got.Effects)-1].Status != "prepared" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the item behind the conflict was never scheduled: %+v", got.Effects)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFactoryLoopFailedCICleanReviewRepairs(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "reviewing"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: "head", Status: "completed", Conclusion: "failure", LogTail: "build failed"}}}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}}}
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
	n, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind != "resume" || n.State == "ready" {
		t.Fatalf("failed CI escaped repair: %+v state=%s err=%v", e, n.State, err)
	}
	n, err = CompleteFactoryEffect(n, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	n, e, err = AdvanceFactory(n, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 {
		t.Fatalf("CI repair not dispatched: %+v %v", e, err)
	}
	prompt, err := BuildFactoryPrompt(n, *e)
	if err != nil || !strings.Contains(prompt, "build failed") {
		t.Fatalf("CI repair prompt=%s err=%v", prompt, err)
	}
}
func TestFactoryLoopAnswerOnlyCurrentQuestion(t *testing.T) {
	now := time.Now().UTC()
	for _, kind := range []string{"recovery", "exhausted", "conflict", "question"} {
		i := loopItem()
		i.State = "needs_input"
		i.Effects = []FactoryEffect{{ID: "current", Kind: "implement", Status: "completed", Outcome: &FactoryOutcome{EffectID: "current", Confirmed: true, Report: &FactoryReport{Outcome: "needs_input"}}}}
		i.Decision = &FactoryDecision{ID: "q", Kind: kind, EffectID: "current"}
		err := factoryApplyCommand(&i, FactoryCommand{Kind: "answer", DecisionID: "q", Answer: "A"}, now)
		if kind == "question" && err != nil || kind != "question" && err == nil {
			t.Fatalf("kind=%s answer err=%v", kind, err)
		}
	}
	i := loopItem()
	i.State = "needs_input"
	i.Decision = &FactoryDecision{ID: "q", Kind: "question", EffectID: "old"}
	i.Effects = []FactoryEffect{{ID: "current", Kind: "implement", Status: "completed"}}
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "answer", DecisionID: "q", Answer: "A"}, now); err == nil {
		t.Fatal("stale effect question accepted")
	}
}
func TestFactoryLoopReplacementSupersedesReview(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "needs_input"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{}}}}
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
	i.Decision = &FactoryDecision{ID: "block", Kind: "conflict"}
	r := factoryReq()
	r.RequestID = "replacement"
	r.Plan = "replacement plan"
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry", Reason: "new plan", AdditionalRounds: 1, Replacement: &r}, now); err != nil {
		t.Fatal(err)
	}
	n, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind == "set_ready" || n.State == "checking" {
		t.Fatalf("replacement reused old evidence: %+v state=%s err=%v", e, n.State, err)
	}
	if len(n.Approvals) != 2 || n.Approvals[1].Revision != 2 {
		t.Fatalf("approval history: %+v", n.Approvals)
	}
	n, err = CompleteFactoryEffect(n, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	n, e, err = AdvanceFactory(n, FactoryObservation{}, now)
	if err != nil || e == nil || e.Kind != "implement" || e.ApprovalRevision != 2 || e.Round != 2 {
		t.Fatalf("new approval did not restart implementation: %+v %v", e, err)
	}
}

// Closure must retain ownership until every runtime has been confirmed idle
// (including detached work) and parked.
func TestFactoryExternalClosureCleansWorkers(t *testing.T) {
	for _, state := range []string{"closed", "merged"} {
		t.Run(state, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			i, err := s.Create(factoryReq(), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			i, err = s.Update(i.ID, "fixture", i.Version, json.RawMessage(`{}`), func(d *FactoryItem) error {
				d.State = "reviewing"
				d.Workers = []FactoryWorker{{AgentID: "implementer", Role: "implementer"}, {AgentID: "reviewer", Role: "reviewer"}}
				d.PRs = []FactoryPR{{Number: 1, State: "open"}}
				d.Effects = []FactoryEffect{{ID: "review", Kind: "review", WorkerRole: "reviewer", Status: "completed"}}
				if state == "merged" {
					// A merge of an item whose completion is recorded has nothing
					// left for the person to decide, so it takes the closing path
					// this test is about (factoryClosureModeOf). A merge of a run
					// still going asks instead, and is covered by
					// TestCompletionForgeMergeAsksWhatTheRunDoes.
					d.Completion = &FactoryCompletion{Status: "complete"}
				}
				return nil
			}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			f := &loopEffects{store: s, observation: FactoryObservation{PR: &FactoryPR{Number: 1, State: state}}}
			c := NewFactoryController(s, f, time.Now)
			c.admitAfterRecovery()
			if err := c.tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			got, _ := s.Get(i.ID)
			if got.State != "stopping" || !c.OwnsBranch(got.RepoID, got.Branch) {
				t.Fatalf("closure released ownership: %+v", got)
			}
			for _, obs := range []FactoryObservation{
				{RuntimeKnown: true, TurnIdle: false, ActiveWorkKnown: true, WorkIdle: true},
				{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: false},
				{RuntimeKnown: true, TurnIdle: true},
			} {
				f.observation = obs
				if err := c.tick(context.Background()); err != nil {
					t.Fatal(err)
				}
				got, _ = s.Get(i.ID)
				if got.State != "stopping" || len(f.seen) != 0 {
					t.Fatalf("unsafe cleanup: %+v %v", got, f.seen)
				}
			}
			f.observation = FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
			for n := 0; n < 3; n++ {
				if err := c.tick(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			got, _ = s.Get(i.ID)
			if got.State != "closed" || len(f.seen) != 2 || !got.Workers[0].Parked || !got.Workers[1].Parked {
				t.Fatalf("cleanup incomplete: %+v %v", got, f.seen)
			}
			if _, owned := c.OwnsAgent("reviewer"); owned {
				t.Fatal("closed worker still owned")
			}
		})
	}
}

type closureActiveEffects struct {
	*blockedLoopEffects
	closed bool // accessed only by the scheduler test goroutine
}

func (f *closureActiveEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	p := FactoryPR{Number: 1, State: "open"}
	if f.closed {
		p.State = "closed"
	}
	return FactoryObservation{PR: &p, RuntimeKnown: true, TurnIdle: !f.closed, ActiveWorkKnown: true, WorkIdle: true}, nil
}
func TestFactoryExternalClosureCancelsDispatchedTurn(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i := blockedFactoryItem(t, s, "closure-active")
	i, err = s.Update(i.ID, "pr", i.Version, json.RawMessage(`{}`), func(d *FactoryItem) error { d.PRs = []FactoryPR{{Number: 1, State: "open"}}; return nil }, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f := &closureActiveEffects{blockedLoopEffects: &blockedLoopEffects{started: make(chan struct{}, 1), release: make(chan struct{}), cancelled: make(chan struct{}, 1)}}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	defer c.Quiesce()
	defer close(f.release)
	if err = c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.started:
	case <-time.After(time.Second):
		t.Fatal("turn did not start")
	}
	f.closed = true
	if err = c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.cancelled:
	default:
		t.Fatal("external closure did not cancel active turn")
	}
	got, _ := s.Get(i.ID)
	if got.State != "stopping" || got.Effects[len(got.Effects)-1].Status != "dispatched" {
		t.Fatalf("active turn released: %+v", got)
	}
	if _, owned := c.OwnsAgent("w"); !owned {
		t.Fatal("active worker lost ownership")
	}
	if err = c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(i.ID)
	if got.State != "stopping" {
		t.Fatalf("active turn closed: %+v", got)
	}
}

// narratedReadyEffects supplies a fixed observation and runs the real effect
// adapter, so a controller test can drive set_ready against a test forge.
type narratedReadyEffects struct {
	effects     FactoryEffects
	observation FactoryObservation
}

func (n narratedReadyEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return n.observation, nil
}

func (n narratedReadyEffects) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	return n.effects.Execute(ctx, i, e)
}

// readyObservation describes the seeded item as its own reviewed head, which
// is what factoryReadyEvidence requires.
func readyObservation(i FactoryItem) FactoryObservation {
	pr := i.PRs[len(i.PRs)-1]
	return FactoryObservation{PR: &pr, CI: &FactoryCI{HeadSHA: "head", Complete: true}}
}

// narrationControllerItem seeds the state AdvanceFactory maps to set_ready: a
// reviewer park, a clean review of the round, matching CI and a draft PR at the
// reviewed head.
func narrationControllerItem(t *testing.T, s *FactoryStore, narrate bool) FactoryItem {
	t.Helper()
	now := time.Now()
	i, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.Update(i.ID, "narrated-ready", i.Version, json.RawMessage(`{"narratedReady":true}`), func(dst *FactoryItem) error {
		req := factoryReq()
		req.Config.TargetBranch = "main"
		req.Config.MaxRounds = 5
		dst.State = "checking"
		dst.Branch = "marshal/factory/item"
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		implementation := &FactoryReport{OperationID: "op", Outcome: "complete", Summary: "implemented"}
		if narrate {
			implementation.Narration = &FactoryNarration{Issue: "the issue", Approach: "the approach"}
		}
		dst.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base",
			CI:             &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build"}, SHA: "head", Status: "completed", Conclusion: "success"}}},
			Implementation: implementation,
			Review:         &FactoryReport{OperationID: "review", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}},
		}}
		dst.Workers = []FactoryWorker{{AgentID: "reviewer", SessionID: "session", Role: "reviewer", SpawnEffectID: "review-park", Parked: true}}
		dst.Effects = []FactoryEffect{{ID: "review-park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

// A round that recorded no narration no longer stops the item for it: the factory
// writes the description from the round's report and the ready step goes on (design
// D2), and the body says the description is the factory's own.
func TestFactoryControllerWritesTheNarrationTheRoundDidNot(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i := narrationControllerItem(t, s, false)
	forge := newRacingFactoryForge(i.PRs[len(i.PRs)-1])
	real := &factoryEffects{openForge: openForgeWith(forge, forge)}
	c := NewFactoryController(s, narratedReadyEffects{effects: real, observation: readyObservation(i)}, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Get(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Decision != nil {
		t.Fatalf("a round without a narration stopped the item: %+v", saved.Decision)
	}
	if len(forge.bodies) != 1 {
		t.Fatalf("the description was not written: %q", forge.bodies)
	}
	if body := forge.bodies[0]; !strings.Contains(body, "implemented") || !strings.Contains(body, "written from the round's report") {
		t.Fatalf("the body is not the round's report:\n%s", body)
	}
	if saved.State != "ready" || saved.PRs[len(saved.PRs)-1].Draft {
		t.Fatalf("the item did not go on: state=%s pr=%+v", saved.State, saved.PRs[len(saved.PRs)-1])
	}
}

func TestFactoryControllerRecordsReasonForUnsupportedDescription(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i := narrationControllerItem(t, s, true)
	forge := newFactoryForgeWithoutDescription(i.PRs[len(i.PRs)-1])
	real := &factoryEffects{openForge: openForgeWith(forge, forge)}
	c := NewFactoryController(s, narratedReadyEffects{effects: real, observation: readyObservation(i)}, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Get(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Decision == nil || saved.Decision.Kind != "ready_refused" || !strings.Contains(saved.Decision.Reason, "pull request descriptions") {
		t.Fatalf("decision does not name the unsupported capability under its own kind: %+v", saved.Decision)
	}
	if saved.State == "ready" || !saved.PRs[len(saved.PRs)-1].Draft || len(forge.mutations) != 0 {
		t.Fatalf("refusal mutated the pull request: state=%s pr=%+v mutations=%v", saved.State, saved.PRs[len(saved.PRs)-1], forge.mutations)
	}
}

func TestFactoryControllerDescriptionFailureLeavesItemNotReady(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i := narrationControllerItem(t, s, true)
	forge := newRacingFactoryForge(i.PRs[len(i.PRs)-1])
	forge.failDescription = true
	real := &factoryEffects{openForge: openForgeWith(forge, forge)}
	c := NewFactoryController(s, narratedReadyEffects{effects: real, observation: readyObservation(i)}, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Get(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := factoryLastEffect(saved)
	if last == nil || last.Kind != "set_ready" || last.Status != "uncertain" {
		t.Fatalf("description failure was not uncertain: %+v", last)
	}
	if saved.State == "ready" || !saved.PRs[len(saved.PRs)-1].Draft || len(forge.mutations) != 0 {
		t.Fatalf("failed write left the item ready: state=%s pr=%+v mutations=%v", saved.State, saved.PRs[len(saved.PRs)-1], forge.mutations)
	}
	if saved.Decision == nil || !strings.Contains(saved.Decision.Reason, "description write failed") {
		t.Fatalf("description failure was not recorded: %+v", saved.Decision)
	}
}

// reportRejectingEffects fails every implement effect at report parsing.
type reportRejectingEffects struct{}

func (reportRejectingEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}
func (reportRejectingEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, fmt.Errorf("%w: report rejected", ErrFactoryInvalidResult)
}

func TestFactoryControllerReportFailureDoesNotAdvanceRound(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	i, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.Update(i.ID, "implementing", i.Version, json.RawMessage(`{"implementing":true}`), func(dst *FactoryItem) error {
		req := factoryReq()
		req.Config.TargetBranch = "main"
		req.Config.MaxRounds = 5
		dst.State = "implementing"
		dst.Branch = "marshal/factory/item"
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		dst.Effects = []FactoryEffect{{ID: "create", Kind: "create_pr", Status: "completed"}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, reportRejectingEffects{}, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.active.Wait()
	saved, err := s.Get(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Rounds) != 1 || saved.Rounds[0].Implementation != nil {
		t.Fatalf("rejected report advanced the round: %+v", saved.Rounds)
	}
	if saved.Decision == nil || saved.Decision.Kind != "worker_failed" {
		t.Fatalf("report failure was not recorded: %+v", saved.Decision)
	}
	last := factoryLastEffect(saved)
	if last == nil || last.Kind != "implement" || last.Status != "completed" {
		t.Fatalf("implement effect did not settle: %+v", last)
	}
}

// routeRetryItem is a work item blocked on a decision, carrying one approval
// and the routes that approval names, so a route-only retry has something to
// inherit and something to change.
func routeRetryItem() FactoryItem {
	i := loopItem()
	i.State = "needs_input"
	i.Decision = &FactoryDecision{ID: "block", Kind: "conflict"}
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/frontier"}`)
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/frontier"}`)
	return i
}

func TestFactoryRouteOnlyRetryAppendsOneApprovalWithTheSamePlan(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := routeRetryItem()
	previous := factoryCopy(i.Approvals[0])
	approvedAt := i.ApprovedAt
	route := json.RawMessage(`{"model":"test/cheap-implementer"}`)
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "the implementer model stalls", AdditionalRounds: 2, ImplementerRouting: route}, now); err != nil {
		t.Fatal(err)
	}
	if len(i.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(i.Approvals))
	}
	a := i.Approvals[1]
	if a.Revision != 2 || a.Plan != previous.Plan || a.Spec != previous.Spec || a.PlanHash != previous.PlanHash {
		t.Fatalf("approval did not carry the plan over: %+v", a)
	}
	if a.PlanHash != factoryPlanHash(a.Plan, a.Spec) {
		t.Fatal("the carried plan hash no longer matches the carried plan")
	}
	if !bytes.Equal(a.Config.ImplementerRouting, route) {
		t.Fatalf("implementer routing = %s, want %s", a.Config.ImplementerRouting, route)
	}
	if !bytes.Equal(a.Config.ReviewerRouting, previous.Config.ReviewerRouting) {
		t.Fatalf("reviewer routing = %s, want the previous approval's %s", a.Config.ReviewerRouting, previous.Config.ReviewerRouting)
	}
	want := previous.Config
	want.ImplementerRouting = route
	sameFactoryConfig(t, a.Config, want)
	if !bytes.Equal([]byte(i.Approvals[0].Plan), []byte(previous.Plan)) || !bytes.Equal(i.Approvals[0].Config.ImplementerRouting, previous.Config.ImplementerRouting) || i.Approvals[0].Revision != previous.Revision {
		t.Fatalf("previous approval changed: %+v", i.Approvals[0])
	}
	if !i.ApprovedAt.Equal(approvedAt) {
		t.Fatalf("approvedAt moved from %v to %v", approvedAt, i.ApprovedAt)
	}
}

// TestFactoryRouteOnlyRetryChangesThinkingOnly pins that a retry which keeps the
// model and raises the effort is a route change like any other: it appends an
// approval revision, journals what moved, and makes the next implementer start
// on the new level instead of continuing the interrupted worker.
func TestFactoryRouteOnlyRetryChangesThinkingOnly(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := routeRetryItem()
	previous := factoryCopy(i.Approvals[0])
	route := json.RawMessage(`{"model":"test/frontier","thinking":"high"}`)
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "the implementer needs more effort", AdditionalRounds: 1, ImplementerRouting: route}, now); err != nil {
		t.Fatal(err)
	}
	if len(i.Approvals) != 2 || i.Approvals[1].Revision != 2 {
		t.Fatalf("approvals = %+v, want a second revision", i.Approvals)
	}
	a := i.Approvals[1]
	if !bytes.Equal(a.Config.ImplementerRouting, route) {
		t.Fatalf("implementer routing = %s, want %s", a.Config.ImplementerRouting, route)
	}
	// The model did not move, so the reviewer's route is carried untouched and
	// the plan is the same approved work.
	if !bytes.Equal(a.Config.ReviewerRouting, previous.Config.ReviewerRouting) {
		t.Fatalf("reviewer routing = %s, want the previous approval's %s", a.Config.ReviewerRouting, previous.Config.ReviewerRouting)
	}
	if a.Plan != previous.Plan || a.Spec != previous.Spec || a.PlanHash != previous.PlanHash {
		t.Fatalf("approval did not carry the plan and specification over: %+v", a)
	}
	// The journal names the effort, so a reader can tell a level change from a
	// model change.
	last := i.History[len(i.History)-1]
	if want := "implementer route test/frontier -> test/frontier (thinking: high)"; last.Kind != "route_changed" || last.Message != want {
		t.Fatalf("journal event = %+v, want %q", last, want)
	}

	// The interrupted worker is not continued: a completed resume from the old
	// revision makes the next implementer a fresh spawn on the new route.
	i.State = "repairing"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}}
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "implementer" || e.ApprovalRevision != 2 {
		t.Fatalf("effect = %+v, want a fresh implementer spawn on revision 2", e)
	}
}

func TestFactoryRouteOnlyRetryChangesTheReviewerRouteOnly(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := routeRetryItem()
	previous := factoryCopy(i.Approvals[0])
	route := json.RawMessage(`{"model":"test/cheap-review"}`)
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "the reviewer model stalls", AdditionalRounds: 1, ReviewerRouting: route}, now); err != nil {
		t.Fatal(err)
	}
	if len(i.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(i.Approvals))
	}
	a := i.Approvals[1]
	if !bytes.Equal(a.Config.ReviewerRouting, route) {
		t.Fatalf("reviewer routing = %s, want %s", a.Config.ReviewerRouting, route)
	}
	if !bytes.Equal(a.Config.ImplementerRouting, previous.Config.ImplementerRouting) {
		t.Fatalf("implementer routing = %s, want the previous approval's %s", a.Config.ImplementerRouting, previous.Config.ImplementerRouting)
	}
	want := previous.Config
	want.ReviewerRouting = route
	sameFactoryConfig(t, a.Config, want)
}

func TestFactoryRouteOnlyRetryChangesBothRoutesAndNothingElse(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := routeRetryItem()
	previous := factoryCopy(i.Approvals[0])
	implementer := json.RawMessage(`{"model":"test/cheap-implementer"}`)
	reviewer := json.RawMessage(`{"model":"test/cheap-review"}`)
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "both models stall", AdditionalRounds: 1, ImplementerRouting: implementer, ReviewerRouting: reviewer}, now); err != nil {
		t.Fatal(err)
	}
	if len(i.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(i.Approvals))
	}
	a := i.Approvals[1]
	want := previous.Config
	want.ImplementerRouting = implementer
	want.ReviewerRouting = reviewer
	sameFactoryConfig(t, a.Config, want)
}

func TestFactoryRouteOnlyRetryWithAnUnchangedRouteAppendsNoApproval(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := routeRetryItem()
	// Today's retry, for comparison: one grant, a cleared decision and the
	// repairing state, with no approval.
	plain := factoryCopy(i)
	if err := factoryApplyCommand(&plain, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "continue", AdditionalRounds: 2}, now); err != nil {
		t.Fatal(err)
	}
	restated := factoryCopy(i)
	if err := factoryApplyCommand(&restated, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "continue", AdditionalRounds: 2, ImplementerRouting: json.RawMessage(`{"model":"test/frontier"}`), ReviewerRouting: json.RawMessage(`{"model":"test/frontier"}`)}, now); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]FactoryItem{"no routing": plain, "routes restated": restated} {
		if len(got.Approvals) != 1 {
			t.Fatalf("%s: approvals = %d, want 1", name, len(got.Approvals))
		}
		if got.State != "repairing" || got.Decision != nil {
			t.Fatalf("%s: state = %q decision = %+v", name, got.State, got.Decision)
		}
		if len(got.Grants) != 2 {
			t.Fatalf("%s: grants = %d, want 2", name, len(got.Grants))
		}
	}
	g, err := json.Marshal(restated.Grants)
	if err != nil {
		t.Fatal(err)
	}
	p, err := json.Marshal(plain.Grants)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(g, p) {
		t.Fatalf("restated-route grants = %s, want today's retry's %s", g, p)
	}
}

func TestFactoryRouteOnlyRetryAppendsTheGrantAndJournalsTheRouteChange(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := routeRetryItem()
	allowance := factoryAllowance(i)
	earlier := factoryCopy(i.Grants)
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "the reviewer model stalls", AdditionalRounds: 3, ReviewerRouting: json.RawMessage(`{"model":"test/cheap-review"}`)}, now); err != nil {
		t.Fatal(err)
	}
	if len(i.Grants) != len(earlier)+1 {
		t.Fatalf("grants = %d, want %d", len(i.Grants), len(earlier)+1)
	}
	g := i.Grants[len(i.Grants)-1]
	if g.ID != "retry-1" || g.Reason != "the reviewer model stalls" || g.AdditionalRounds != 3 {
		t.Fatalf("appended grant = %+v", g)
	}
	if got, want := factoryAllowance(i), allowance+3; got != want {
		t.Fatalf("allowance = %d, want %d", got, want)
	}
	before, err := json.Marshal(earlier)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(i.Grants[:len(earlier)])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("earlier grants changed: %s, want %s", after, before)
	}
	last := i.History[len(i.History)-1]
	if last.Kind != "route_changed" || last.Message != "reviewer route test/frontier -> test/cheap-review" {
		t.Fatalf("journal event = %+v, want the route change", last)
	}
	// Both routes: one event naming both clauses, and a route that names no
	// model reads as "-".
	both := routeRetryItem()
	if err := factoryApplyCommand(&both, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-2", Reason: "both models stall", AdditionalRounds: 1, ImplementerRouting: json.RawMessage(`{"model":"test/cheap-implementer"}`), ReviewerRouting: json.RawMessage(`{}`)}, now); err != nil {
		t.Fatal(err)
	}
	last = both.History[len(both.History)-1]
	if want := "implementer route test/frontier -> test/cheap-implementer; reviewer route test/frontier -> -"; last.Kind != "route_changed" || last.Message != want {
		t.Fatalf("journal event = %+v, want %q", last, want)
	}
}

func TestFactoryRouteOnlyRetryRevokesTheInterruptedRoundsReadiness(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := loopItem()
	i.State = "reviewing"
	i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}}}
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
	p := i.PRs[0]
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	obs := FactoryObservation{PR: &p, CI: &ci}
	// The position is otherwise ready: without the route change the round's
	// clean review and passed CI mark the pull request ready.
	if _, e, err := AdvanceFactory(i, obs, now); err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("position was not otherwise ready: %+v %v", e, err)
	}
	i.Decision = &FactoryDecision{ID: "block", Kind: "conflict"}
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "the reviewer model stalls", AdditionalRounds: 2, ReviewerRouting: json.RawMessage(`{"model":"test/cheap-review"}`)}, now); err != nil {
		t.Fatal(err)
	}
	if len(i.Approvals) != 2 || i.Approvals[1].Revision != 2 {
		t.Fatalf("approval revision did not advance: %+v", i.Approvals)
	}
	n, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil {
		t.Fatal("advance after the route change produced no effect")
	}
	if e.Kind == "set_ready" || n.State == "ready" {
		t.Fatalf("the interrupted round still marks the item ready: %+v state=%s", e, n.State)
	}
	if len(n.Rounds) != 1 || n.Rounds[0].CI == nil || n.Rounds[0].CI.HeadSHA != "head" || n.Rounds[0].Review == nil || n.Rounds[0].Review.Outcome != "complete" {
		t.Fatalf("round evidence was discarded: %+v", n.Rounds)
	}
}

// resumeAfterRouteChange is a work item whose last effect is a completed
// resume carrying resumeRevision, with two approvals whose implementer routes
// are previous and latest.
func resumeAfterRouteChange(previousImplementer, latestImplementer string, resumeRevision uint64) FactoryItem {
	i := loopItem()
	i.State = "repairing"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: resumeRevision}}
	previous := factoryCopy(i.Approvals[0])
	previous.Revision = 1
	previous.Config.ImplementerRouting = json.RawMessage(previousImplementer)
	latest := factoryCopy(previous)
	latest.Revision = 2
	latest.Config.ImplementerRouting = json.RawMessage(latestImplementer)
	i.Approvals = []FactoryApproval{previous, latest}
	return i
}

func TestFactoryRouteChangeSpawnsAFreshImplementerAfterAResume(t *testing.T) {
	i := resumeAfterRouteChange(`{"model":"test/frontier"}`, `{"model":"test/cheap-implementer"}`, 1)
	_, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "implementer" {
		t.Fatalf("effect = %+v, want a fresh implementer spawn", e)
	}
	if e.ApprovalRevision != 2 {
		t.Fatalf("approval revision = %d, want the latest approval's 2", e.ApprovalRevision)
	}
}

func TestFactoryUnchangedRouteResumesTheImplementer(t *testing.T) {
	i := resumeAfterRouteChange(`{"model":"test/frontier"}`, `{"model":"test/frontier"}`, 1)
	_, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("effect = %+v, want the existing implementer resumed", e)
	}
}

func TestFactoryFreshResumeContinuesUnderTheCurrentApproval(t *testing.T) {
	// The operator-attested fresh resume already opened a session on the
	// latest approval's routing, so it continues rather than spawning again.
	i := resumeAfterRouteChange(`{"model":"test/frontier"}`, `{"model":"test/cheap-implementer"}`, 2)
	_, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("effect = %+v, want the fresh resume continued", e)
	}
}

func TestFactoryRouteOnlyRetryGivesTheNextReviewerTheNewRouting(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	i := routeRetryItem()
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "implementer", Status: "completed"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}}}
	route := json.RawMessage(`{"model":"test/cheap-review"}`)
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "the reviewer model stalls", AdditionalRounds: 2, ReviewerRouting: route}, now); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(i.Approvals[len(i.Approvals)-1].Config.ReviewerRouting, route) {
		t.Fatalf("latest reviewer routing = %s, want %s", i.Approvals[len(i.Approvals)-1].Config.ReviewerRouting, route)
	}
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("effect = %+v, want the next review round's reviewer spawn", e)
	}
	if e.ApprovalRevision != 2 {
		t.Fatalf("approval revision = %d, want the new approval's 2", e.ApprovalRevision)
	}
}

// TestFactoryHoldsLaneOnlyWithALiveWorker pins the definition of a lane (spec
// §3.1): one live worker, or a spawn or resume of the item's own in flight. An
// item waiting for CI, at ready or waiting on the person holds none.
func TestFactoryHoldsLaneOnlyWithALiveWorker(t *testing.T) {
	live := FactoryItem{
		ID:      "live",
		State:   "implementing",
		Workers: []FactoryWorker{{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn-1"}},
		Effects: []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer"}},
	}
	parked := FactoryItem{
		ID:      "parked",
		State:   "needs_input",
		Workers: []FactoryWorker{{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn-1", Parked: true}},
		Effects: []FactoryEffect{{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer"}},
		History: []FactoryEvent{{Kind: "parked_waiting", EffectID: "park-1"}},
	}
	spawnPrepared := FactoryItem{
		ID:      "spawn-prepared",
		State:   "queued",
		Effects: []FactoryEffect{{ID: "spawn-1", Kind: "spawn", Status: "prepared", WorkerRole: "implementer"}},
	}
	resumeUncertain := FactoryItem{
		ID:      "resume-uncertain",
		State:   "implementing",
		Workers: []FactoryWorker{{AgentID: "a1", SessionID: "s1", Role: "implementer", Parked: true}},
		Effects: []FactoryEffect{{ID: "resume-1", Kind: "resume", Status: "uncertain", WorkerRole: "implementer"}},
	}
	// A waiting item holds no lane: its worker was parked when it stopped, and
	// its last effect is the implement that finished, not a spawn in flight.
	ciWaiting := FactoryItem{
		ID:      "ci",
		State:   "checking",
		Workers: []FactoryWorker{{AgentID: "a1", SessionID: "s1", Role: "implementer", Parked: true}},
		Effects: []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer"}},
		Rounds:  []FactoryRound{{Number: 1, HeadSHA: "head", BaseSHA: "base", CI: &FactoryCI{HeadSHA: "head"}}},
	}
	ready := FactoryItem{
		ID:      "ready",
		State:   "ready",
		Workers: []FactoryWorker{{AgentID: "a1", SessionID: "s1", Role: "implementer", Parked: true}},
		Effects: []FactoryEffect{{ID: "set-ready-1", Kind: "set_ready", Status: "completed"}},
	}
	for _, tc := range []struct {
		name string
		item FactoryItem
		want bool
	}{
		{"live", live, true},
		{"parked", parked, false},
		{"spawn prepared", spawnPrepared, true},
		{"resume uncertain", resumeUncertain, true},
		{"waiting for CI", ciWaiting, false},
		{"ready", ready, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryHoldsLane(tc.item); got != tc.want {
				t.Fatalf("factoryHoldsLane = %v, want %v", got, tc.want)
			}
		})
	}
	if got := factoryLanesHeld([]FactoryItem{live, parked, spawnPrepared, resumeUncertain, ciWaiting, ready}); got != 3 {
		t.Fatalf("factoryLanesHeld = %d, want the live and the two in-flight effects = 3", got)
	}
}

// scheduleFixture creates one approved item and reshapes it, so a test can put
// an item in a state the scheduler has to visit. Every item is granted rounds,
// because a factory item created through the handoff carries none.
func scheduleFixture(t *testing.T, c *FactoryController, s *FactoryStore, name string, approvedAt time.Time, shape func(*FactoryItem)) FactoryItem {
	t.Helper()
	item := queueItem(t, c, s, name, approvedAt)
	shaped, err := s.Update(item.ID, "shape-"+name, item.Version, json.RawMessage(`{"shape":"`+name+`"}`), func(dst *FactoryItem) error {
		dst.Grants = append(dst.Grants, FactoryGrant{ID: "schedule-rounds-" + name, Reason: "test fixture", AdditionalRounds: 3, At: approvedAt})
		shape(dst)
		return nil
	}, approvedAt)
	if err != nil {
		t.Fatalf("shape %s: %v", name, err)
	}
	return shaped
}

// scheduleLiveImplementer is a started item whose implementer is live and whose
// last effect was the delivery pull request: its next step is an implement,
// which runs on the worker that already holds its lane.
func scheduleLiveImplementer(dst *FactoryItem) {
	spawn := "spawn-" + dst.ID
	w := FactoryWorker{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", SpawnEffectID: spawn}
	dst.State = "checking"
	dst.Stage = "create_pr"
	dst.Workers = []FactoryWorker{w}
	dst.Effects = []FactoryEffect{
		{ID: spawn, Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: spawn, Confirmed: true, Worker: &w}},
		{ID: "seed-" + dst.ID, Kind: "seed", Status: "completed", WorkerRole: "implementer"},
		{ID: "publish-" + dst.ID, Kind: "publish", Status: "completed", WorkerRole: "implementer"},
		{ID: "create-pr-" + dst.ID, Kind: "create_pr", Status: "completed", WorkerRole: "implementer"},
	}
}

// scheduleWaitingOnCI is a started item whose implementer parked after
// publishing and whose round has no check evidence yet: the item waits for CI
// and holds no lane while it does (spec §3.1).
func scheduleWaitingOnCI(dst *FactoryItem) {
	spawn := "spawn-" + dst.ID
	w := FactoryWorker{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", SpawnEffectID: spawn, Parked: true}
	dst.State = "checking"
	dst.Stage = "park"
	dst.Workers = []FactoryWorker{w}
	dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree", StartedAt: dst.ApprovedAt}}
	dst.Effects = []FactoryEffect{
		{ID: "implement-" + dst.ID, Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
		{ID: "publish-" + dst.ID, Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1},
		{ID: "park-" + dst.ID, Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w},
	}
}

// scheduleReviewWaitingOnCI is a started item whose reviewer has reported and
// whose checks are still running: the item waits for them and holds no lane
// while it does (design C3, decision 2).
func scheduleReviewWaitingOnCI(dst *FactoryItem) {
	scheduleWaitingOnCI(dst)
	spawn := "reviewer-spawn-" + dst.ID
	reviewer := FactoryWorker{AgentID: "reviewer-" + dst.ID, SessionID: "reviewer-session-" + dst.ID, Role: "reviewer", SpawnEffectID: spawn, Parked: true}
	dst.Workers = append(dst.Workers, reviewer)
	dst.Rounds[0].Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}
	dst.Effects = append(dst.Effects,
		FactoryEffect{ID: spawn, Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: spawn, Confirmed: true, Worker: &reviewer}},
		FactoryEffect{ID: "review-" + dst.ID, Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1},
		FactoryEffect{ID: "review-park-" + dst.ID, Kind: "park", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Worker: &reviewer},
	)
}

// scheduleParkedImplementer is a started item whose readiness could not be
// confirmed, so its next step is a repair that resumes the parked implementer:
// an effect that needs a lane of its own.
func scheduleParkedImplementer(dst *FactoryItem) {
	spawn := "spawn-" + dst.ID
	w := FactoryWorker{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", SpawnEffectID: spawn, Parked: true}
	ready := "ready-" + dst.ID
	dst.State = "checking"
	dst.Workers = []FactoryWorker{w}
	dst.Effects = []FactoryEffect{
		{ID: "park-" + dst.ID, Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w},
		{ID: ready, Kind: "set_ready", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: ready, Confirmed: true, Error: "ready confirmation mismatched"}},
	}
}

// scheduleUncertain is a started item whose last effect is uncertain: the
// journal cannot say whether it happened, so nothing new is dispatched for it,
// and its live worker is all it holds.
func scheduleUncertain(dst *FactoryItem) {
	spawn := "spawn-" + dst.ID
	w := FactoryWorker{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", SpawnEffectID: spawn}
	dst.State = "implementing"
	dst.Workers = []FactoryWorker{w}
	dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", StartedAt: dst.ApprovedAt}}
	dst.Effects = []FactoryEffect{
		{ID: spawn, Kind: "spawn", Status: "completed", WorkerRole: "implementer"},
		{ID: "implement-" + dst.ID, Kind: "implement", Status: "uncertain", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
	}
}

// scheduleClock is a clock the test moves forward between approvals, so the
// items are approved in the order the test names them: an approval is stamped
// with the controller's clock, not with the argument a fixture is created with.
type scheduleClock struct {
	at time.Time
}

func (k *scheduleClock) now() time.Time { return k.at }

// advance moves the clock forward and answers the time it now reads.
func (k *scheduleClock) advance(d time.Duration) time.Time {
	k.at = k.at.Add(d)
	return k.at
}

// liveWorkerItems names the items that have a worker which is not parked.
func liveWorkerItems(t *testing.T, s *FactoryStore) []string {
	t.Helper()
	names := []string{}
	for _, i := range s.List() {
		for _, w := range i.Workers {
			if !w.Parked {
				names = append(names, i.Title)
				break
			}
		}
	}
	return names
}

// sameNames reports whether names is exactly want, in any order: the store's
// List is ordered by item id, which is random, so a caller that knows the set
// it expects must not depend on the sequence.
func sameNames(names []string, want ...string) bool {
	if len(names) != len(want) {
		return false
	}
	got := make(map[string]int, len(names))
	for _, n := range names {
		got[n]++
	}
	for _, w := range want {
		if got[w] == 0 {
			return false
		}
		got[w]--
	}
	return true
}

// TestFactoryTwoLanesRunTwoItems proves the tick visits every item it owns
// (spec §3.2): with two lanes, item B reaches its own implement while A's is
// still in flight.
func TestFactoryTwoLanesRunTwoItems(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 2}, ""); err != nil {
		t.Fatalf("two lanes: %v", err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	gate := newEffectGate()
	f := &loopEffects{store: s, gates: map[string]*effectGate{"implement": gate}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	defer c.Quiesce()
	defer close(gate.release)
	alpha := scheduleFixture(t, c, s, "alpha", clock.at, scheduleLiveImplementer)
	beta := scheduleFixture(t, c, s, "beta", clock.advance(time.Minute), scheduleLiveImplementer)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The gate holds alpha's turn inside Execute, so both reaching it means the
	// second item was scheduled while the first one was still dispatched.
	gate.awaitEntered(t, 2, "two items' implements")
	for _, item := range []FactoryItem{alpha, beta} {
		saved, err := s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		last := saved.Effects[len(saved.Effects)-1]
		if last.Kind != "implement" || last.Status != "dispatched" {
			t.Fatalf("%q's last effect is %s/%s, want its implement dispatched", saved.Title, last.Kind, last.Status)
		}
	}
}

// TestFactoryOneLaneRunsOneWorkerAtATime proves a spawn waits for a free lane
// (spec §3.1): at one lane the three queued items start one at a time, and an
// item whose spawn has nowhere to go records nothing new — no prepared effect,
// which would count as the lane it waits for.
func TestFactoryOneLaneRunsOneWorkerAtATime(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	queueItem(t, c, s, "alpha", clock.at)
	beta := queueItem(t, c, s, "beta", clock.advance(time.Minute))
	gamma := queueItem(t, c, s, "gamma", clock.advance(time.Minute))
	c.admitAfterRecovery()
	for pass := 1; pass <= 3; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if live := liveWorkerItems(t, s); len(live) != 1 || live[0] != "alpha" {
			t.Fatalf("after tick %d, items with a live worker = %v, want only alpha at one lane", pass, live)
		}
	}
	for _, item := range []FactoryItem{beta, gamma} {
		saved, err := s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Workers) != 0 || len(saved.Effects) != 0 {
			t.Fatalf("%q = workers %d, effects %+v, want nothing recorded while no lane is free", saved.Title, len(saved.Workers), saved.Effects)
		}
	}
}

// TestFactoryRankOrdersStarts proves the scheduler starts work in the queue's
// order rather than in approval order (spec §3.2): an item a person moved to
// the top starts before the items approved ahead of it, and the ones behind it
// record nothing while the lane is not free.
func TestFactoryRankOrdersStarts(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	alpha := queueItem(t, c, s, "alpha", clock.at)
	beta := queueItem(t, c, s, "beta", clock.advance(time.Minute))
	gamma := queueItem(t, c, s, "gamma", clock.advance(time.Minute))
	// Approved last and moved to the top: the rank a person set is the order
	// the scheduler visits, not the order the approvals happened in.
	if _, err := c.Command(context.Background(), gamma.ID, FactoryCommand{RequestID: "rank-gamma", Kind: "rank", ExpectedVersion: gamma.Version, Queue: &FactoryQueueCommand{Before: alpha.ID}}); err != nil {
		t.Fatalf("rank gamma: %v", err)
	}
	order := []string{}
	for _, item := range factoryScheduleOrder(s.List()) {
		order = append(order, item.Title)
	}
	if len(order) != 3 || order[0] != "gamma" || order[1] != "alpha" || order[2] != "beta" {
		t.Fatalf("schedule order = %v, want the ranked order gamma, alpha, beta", order)
	}
	c.admitAfterRecovery()
	// One lane: the item the scheduler visits first is the one that starts.
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if live := liveWorkerItems(t, s); len(live) != 1 || live[0] != "gamma" {
		t.Fatalf("items with a live worker = %v, want only the ranked gamma", live)
	}
	for _, item := range []FactoryItem{alpha, beta} {
		saved, err := s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Workers) != 0 || len(saved.Effects) != 0 {
			t.Fatalf("%q = workers %d, effects %+v, want nothing recorded while the lane is not free", saved.Title, len(saved.Workers), saved.Effects)
		}
	}
}

// TestFactoryNotAlongsideFromEitherSide proves not-alongside is one
// relationship, honoured whichever side a person wrote it on (spec §4.2): an
// item whose partner holds a lane records nothing, and starts once it does
// not.
func TestFactoryNotAlongsideFromEitherSide(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 4}, ""); err != nil {
		t.Fatalf("four lanes: %v", err)
	}
	now := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	// Four lanes take eight agent slots: a lane may hold an item's implementer
	// and its reviewer at once (factoryMaxWorkersPerItem), so a host that runs
	// four lanes has the slots for eight workers. The gate under test is the
	// not-alongside edge, never the lane count.
	c.SetSlotLimit(8)
	// The partner holds a lane through its live worker, and its own effect is
	// in flight, so nothing else is derived for it in these ticks.
	runner := scheduleFixture(t, c, s, "runner", clock.at, scheduleUncertain)
	alpha := queueItem(t, c, s, "alpha", clock.advance(time.Minute))
	beta := queueItem(t, c, s, "beta", clock.advance(time.Minute))
	gamma := queueItem(t, c, s, "gamma", clock.advance(time.Minute))
	// One side each: alpha names the runner, and the runner names beta.
	if _, err := factoryEdgesOf(t, c, s, alpha.ID, "edges-alpha", nil, []string{runner.ID}); err != nil {
		t.Fatalf("alpha's edge: %v", err)
	}
	if _, err := factoryEdgesOf(t, c, s, runner.ID, "edges-runner", nil, []string{beta.ID}); err != nil {
		t.Fatalf("the runner's edge: %v", err)
	}
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, item := range []FactoryItem{alpha, beta} {
		saved, err := s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Workers) != 0 || len(saved.Effects) != 0 {
			t.Fatalf("%q = workers %d, effects %+v, want nothing recorded beside an item holding a lane", saved.Title, len(saved.Workers), saved.Effects)
		}
	}
	// The item joined to neither starts: the gate is the edge, not the tick.
	// The helper answers the store's order, which is by item id, so compare the
	// set rather than the sequence.
	if live := liveWorkerItems(t, s); !sameNames(live, runner.Title, gamma.Title) {
		t.Fatalf("items with a live worker = %v, want the runner and gamma", live)
	}
	// The partner gives its not-alongside lane back and the prepared spawns
	// start: its uncertain effect settles and the runner's state leaves the
	// active work that holds a not-alongside lane (spec D1).
	current, err := s.Get(runner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(runner.ID, "park-runner", current.Version, json.RawMessage(`{"park":true}`), func(dst *FactoryItem) error {
		dst.State = "stopped"
		for n := range dst.Workers {
			dst.Workers[n].Parked = true
		}
		for n := range dst.Effects {
			if dst.Effects[n].Status == "uncertain" {
				dst.Effects[n].Status = "completed"
			}
		}
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, item := range []FactoryItem{alpha, beta} {
		saved, err := s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Workers) != 1 || len(saved.Effects) != 1 || saved.Effects[0].Kind != "spawn" || saved.Effects[0].Status != "completed" {
			t.Fatalf("%q = workers %d, effects %+v, want its spawn dispatched once no partner holds a lane", saved.Title, len(saved.Workers), saved.Effects)
		}
	}
}

// TestFactoryLaneWaitersDoNotStarveEachOther is spec §3.1's lane gate with
// three items at one lane: the item that finds no lane free records nothing, so
// two waiters can never count each other's phantom lane as held. The first item
// runs to its CI wait with its worker parked, the tick after it starts exactly
// the next one, and the first item's later reviewer spawn still takes a lane.
func TestFactoryLaneWaitersDoNotStarveEachOther(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	ctx := context.Background()
	alpha := queueItem(t, c, s, "alpha", clock.at)
	beta := queueItem(t, c, s, "beta", clock.advance(time.Minute))
	gamma := queueItem(t, c, s, "gamma", clock.advance(time.Minute))
	c.admitAfterRecovery()

	// The first item starts on the one lane, then reaches its CI wait: its
	// worker parks and the lane it held goes back to the queue.
	if err := c.tick(ctx); err != nil {
		t.Fatal(err)
	}
	if live := liveWorkerItems(t, s); len(live) != 1 || live[0] != "alpha" {
		t.Fatalf("after the first tick, items with a live worker = %v, want only alpha", live)
	}
	current, err := s.Get(alpha.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(alpha.ID, "alpha-ci-wait", current.Version, json.RawMessage(`{"wait":"ci"}`), func(dst *FactoryItem) error {
		scheduleWaitingOnCI(dst)
		return nil
	}, clock.advance(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// A tick now starts exactly the next item. The third records nothing at
	// all: a prepared spawn there would be the lane it is waiting for, and two
	// such waiters would wait for each other for ever.
	if err := c.tick(ctx); err != nil {
		t.Fatal(err)
	}
	if live := liveWorkerItems(t, s); !sameNames(live, beta.Title) {
		t.Fatalf("items with a live worker = %v, want only the next item %q", live, beta.Title)
	}
	waiting, err := s.Get(gamma.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting.Workers) != 0 || len(waiting.Effects) != 0 {
		t.Fatalf("%q = workers %d, effects %+v, want nothing recorded while it waits", waiting.Title, len(waiting.Workers), waiting.Effects)
	}

	// The first item's later reviewer spawn still takes a lane: beta reaches a
	// wait of its own and gives the lane back, and alpha's CI has passed.
	current, err = s.Get(beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(beta.ID, "beta-park", current.Version, json.RawMessage(`{"park":true}`), func(dst *FactoryItem) error {
		for n := range dst.Workers {
			dst.Workers[n].Parked = true
		}
		return nil
	}, clock.advance(time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.observation = FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, CI: &FactoryCI{HeadSHA: "head", Complete: true}}
	if err := c.tick(ctx); err != nil {
		t.Fatal(err)
	}
	spawned, err := s.Get(alpha.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := spawned.Effects[len(spawned.Effects)-1]
	if last.Kind != "spawn" || last.WorkerRole != "reviewer" {
		t.Fatalf("%q's later step = %s (%s), want its reviewer spawn to take the lane", spawned.Title, last.Kind, last.WorkerRole)
	}
	if len(spawned.Workers) != 2 {
		t.Fatalf("%q has workers %+v, want the parked implementer and the reviewer that took the lane", spawned.Title, spawned.Workers)
	}
	stillWaiting, err := s.Get(gamma.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stillWaiting.Effects) != 0 {
		t.Fatalf("%q recorded %+v while the lane was taken", stillWaiting.Title, stillWaiting.Effects)
	}
}

// TestFactoryWaitingForCIHoldsNoLane is spec §3.1's one difference at one lane:
// an item waiting for CI no longer stops the next item from starting.
func TestFactoryWaitingForCIHoldsNoLane(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	alpha := scheduleFixture(t, c, s, "alpha", clock.at, scheduleWaitingOnCI)
	beta := queueItem(t, c, s, "beta", clock.advance(time.Minute))
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	started, err := s.Get(beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(started.Workers) != 1 || started.Workers[0].Parked {
		t.Fatalf("%q did not start while %q waited for CI: %+v", started.Title, alpha.Title, started)
	}
	waited, err := s.Get(alpha.ID)
	if err != nil {
		t.Fatal(err)
	}
	if waited.State != "checking" || len(waited.Workers) != 1 || !waited.Workers[0].Parked {
		t.Fatalf("%q moved while it waited for CI: %+v", waited.Title, waited)
	}
}

// TestFactoryStartedWorkOutranksNewWork proves the tick's order: work that has
// already started is visited before work that has not, so when one lane frees
// the started item's repair gets it and the new item waits.
func TestFactoryStartedWorkOutranksNewWork(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	// beta is approved first, so only "started before queued" can hand alpha
	// the lane.
	beta := queueItem(t, c, s, "beta", clock.at)
	scheduleFixture(t, c, s, "alpha", clock.advance(time.Minute), scheduleParkedImplementer)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if live := liveWorkerItems(t, s); len(live) != 1 || live[0] != "alpha" {
		t.Fatalf("the lane went to %v, want the started item alpha", live)
	}
	waiting, err := s.Get(beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting.Workers) != 0 {
		t.Fatalf("new work started while a started item's repair held the only lane: %+v", waiting)
	}
	if len(waiting.Effects) != 0 {
		t.Fatalf("%q's start = %+v, want nothing recorded while the only lane is held", waiting.Title, waiting.Effects)
	}
}

// TestFactoryUncertainItemHoldsOnlyItself proves an item with an uncertain
// effect is skipped rather than stopping the tick: it is rewritten by nothing,
// and the item behind it advances.
func TestFactoryUncertainItemHoldsOnlyItself(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 2}, ""); err != nil {
		t.Fatalf("two lanes: %v", err)
	}
	now := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, f, clock.now)
	alpha := scheduleFixture(t, c, s, "alpha", clock.at, scheduleUncertain)
	beta := queueItem(t, c, s, "beta", clock.advance(time.Minute))
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := s.Get(alpha.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != alpha.Version || after.Effects[len(after.Effects)-1].Status != "uncertain" {
		t.Fatalf("the uncertain item was rewritten: version %d (was %d), effects %+v", after.Version, alpha.Version, after.Effects)
	}
	if live := liveWorkerItems(t, s); len(live) != 2 {
		t.Fatalf("items with a live worker = %v, want the uncertain item's own and the one that started behind it", live)
	}
	started, err := s.Get(beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(started.Workers) != 1 || started.Workers[0].Parked {
		t.Fatalf("%q did not start behind the uncertain item: %+v", started.Title, started)
	}
}

// waitingParkEffects answers the effects a waiting item's park, the resume the
// person's answer takes, and the step it resumes into. An implement waits at
// the gate, so a test can see the step dispatched before it settles.
type waitingParkEffects struct {
	store       *FactoryStore
	observation FactoryObservation
	gates       map[string]*effectGate
	mu          sync.Mutex
	seen        []string
}

func (f *waitingParkEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.observation, nil
}

func (f *waitingParkEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	f.seen = append(f.seen, e.Kind)
	gate := f.gates[e.Kind]
	f.mu.Unlock()
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "seed", "publish":
		out.HeadSHA, out.TreeSHA = "head", "tree"
	case "implement":
		out.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "done"}
		out.HeadSHA, out.TreeSHA = "head", "tree"
	}
	if gate != nil {
		gate.entered <- struct{}{}
		<-gate.release
	}
	return out, nil
}

// kinds is the effect kinds Execute has run, in order.
func (f *waitingParkEffects) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

// waitingItem is a started item whose implementer reported and the report was
// refused: the journal asks the person, and the worker is still live.
func waitingItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatalf("create %s: %v", request, err)
	}
	item, err := s.Update(created.ID, request+"-waiting", created.Version, json.RawMessage(`{"waiting":true}`), func(dst *FactoryItem) error {
		a := FactoryApproval{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}
		w := FactoryWorker{AgentID: "implementer", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
		dst.Approvals = []FactoryApproval{a}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.State = "needs_input"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "seed", Kind: "seed", Status: "completed", WorkerRole: "implementer"},
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w,
				Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, Error: "factory: report refused"}},
		}
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "worker_failed", Reason: "factory: report refused", CreatedAt: time.Now()}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("shape %s: %v", request, err)
	}
	return item
}

// TestFactoryRefusedReportParksThenRetriesTheRound is plan 22's case (spec §3.3):
// an implementer whose report was refused stops the item for the person, so the
// idle worker hands back its agent slot and lane. The park records the round the
// refused report never published, and the retry resumes the worker into it.
func TestFactoryRefusedReportParksThenRetriesTheRound(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "refused")
	f := &waitingParkEffects{store: s, observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	gate := newEffectGate()
	f.gates = map[string]*effectGate{"implement": gate}
	defer close(gate.release)
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	parked, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := parked.Effects[len(parked.Effects)-1]
	if last.Kind != "park" || last.ResumeTo != "implement" {
		t.Fatalf("a refused report left %s (resumeTo %q) as the last effect, want a park that resumes into the round it never published", last.Kind, last.ResumeTo)
	}
	if last.Status != "completed" {
		t.Fatalf("the park was left %s", last.Status)
	}
	if len(parked.Workers) != 1 || !parked.Workers[0].Parked {
		t.Fatalf("the waiting worker still holds its slot: %+v", parked.Workers)
	}
	if factoryHoldsLane(parked) {
		t.Fatal("an item waiting for the person still holds a lane")
	}
	found := false
	for _, ev := range parked.History {
		if ev.Kind == "parked_waiting" && ev.EffectID == last.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("the park was not journalled as parked_waiting: %+v", parked.History)
	}
	if parked.Decision == nil || parked.Decision.Kind != "worker_failed" {
		t.Fatalf("the person's decision was lost when the worker parked: %+v", parked.Decision)
	}
	// The retry an operator gives a parked item is admitted without an idle
	// observation: a parked worker is not live.
	retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "retry-1", ExpectedVersion: parked.Version, Kind: "retry",
		DecisionID: "decision-1", Reason: "publish what is there", AdditionalRounds: 1,
	})
	if err != nil {
		t.Fatalf("retry of a parked item: %v", err)
	}
	if retried.Decision != nil {
		t.Fatalf("the retry did not clear the decision: %+v", retried.Decision)
	}
	// The resume comes first and the round the refused report never published
	// follows it: a turn that failed is that turn again, never the publish it
	// would have handed on to. The implement runs off the tick, so the gate is
	// what says it was reached.
	for pass := 0; pass < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	gate.awaitEntered(t, 1, "the round the retry resumed into")
	if got, want := f.kinds(), []string{"park", "resume", "implement"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("the waiting item ran %v, want %v", got, want)
	}
	published, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := published.Effects[len(published.Effects)-1]; last.Kind != "implement" {
		t.Fatalf("the item resumed into %s, want the round the refused report never published", last.Kind)
	}
}

// TestFactoryQuestionParksAndResumesIntoImplement is spec §3.3's other case: a
// question parks the worker and the answer resumes it into the implement it was
// in the middle of.
func TestFactoryQuestionParksAndResumesIntoImplement(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "question")
	item, err = s.Update(item.ID, "question-shape", item.Version, json.RawMessage(`{"question":true}`), func(dst *FactoryItem) error {
		impl := &dst.Effects[2]
		impl.Outcome = &FactoryOutcome{EffectID: "implement-1", Confirmed: true,
			Report: &FactoryReport{OperationID: "implement-1", Outcome: "needs_input", Question: "which branch?"}}
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "question", Question: "which branch?", EffectID: "implement-1", CreatedAt: time.Now()}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f := &waitingParkEffects{store: s, observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	gate := newEffectGate()
	f.gates = map[string]*effectGate{"implement": gate}
	defer close(gate.release)
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	parked, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := parked.Effects[len(parked.Effects)-1]
	if last.Kind != "park" || last.ResumeTo != "implement" {
		t.Fatalf("a question left %s (resumeTo %q) as the last effect, want a park that resumes into implement", last.Kind, last.ResumeTo)
	}
	if len(parked.Workers) != 1 || !parked.Workers[0].Parked {
		t.Fatalf("the asking worker still holds its slot: %+v", parked.Workers)
	}
	answered, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "answer-1", ExpectedVersion: parked.Version, Kind: "answer",
		DecisionID: "decision-1", Answer: "the bridge branch",
	})
	if err != nil {
		t.Fatalf("answer of a parked item: %v", err)
	}
	if answered.Decision != nil {
		t.Fatalf("the answer did not clear the decision: %+v", answered.Decision)
	}
	for pass := 0; pass < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	gate.awaitEntered(t, 1, "the implement the answer resumed")
	if got, want := f.kinds(), []string{"park", "resume", "implement"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("the waiting item ran %v, want %v", got, want)
	}
	resumed, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last = resumed.Effects[len(resumed.Effects)-1]
	if last.Kind != "implement" || last.Round != 1 {
		t.Fatalf("the resumed step = %s round %d, want the implement of round 1: the answer is that round's own work (design D2)", last.Kind, last.Round)
	}
}

// TestFactoryUnobservableWorkerIsNotParked pins decision 3 (spec §3.3): a
// worker whose idleness cannot be observed is left live, and its item keeps the
// lane it holds.
func TestFactoryUnobservableWorkerIsNotParked(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "unobservable")
	f := &waitingParkEffects{store: s, observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: false}}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := saved.Effects[len(saved.Effects)-1]; last.Kind == "park" {
		t.Fatalf("a worker whose active work is unknown was parked: %+v", last)
	}
	if len(saved.Workers) != 1 || saved.Workers[0].Parked {
		t.Fatalf("an unobservable worker was parked: %+v", saved.Workers)
	}
	if !factoryHoldsLane(saved) {
		t.Fatal("the item gave back the lane of a worker it could not observe")
	}
}

// TestFactoryRetryOfAParkedItemIsAccepted pins decision 5: the retry of a
// parked item passes the live-worker check, because a parked worker is not
// live, even while the worker's runtime reports itself busy.
func TestFactoryRetryOfAParkedItemIsAccepted(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "parked-retry")
	item, err = s.Update(item.ID, "parked", item.Version, json.RawMessage(`{"parked":true}`), func(dst *FactoryItem) error {
		w := dst.Workers[0]
		dst.Workers[0].Parked = true
		last := dst.Effects[len(dst.Effects)-1]
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer",
			ApprovalRevision: 1, Worker: &w, ResumeTo: "publish", CreatedAt: time.Now(),
		})
		dst.History = append(dst.History, FactoryEvent{Kind: "parked_waiting", EffectID: "park-1", Message: last.Kind})
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The observation says the worker is busy: only the parked flag can make
	// this retry admissible.
	f := &waitingParkEffects{store: s, observation: FactoryObservation{RuntimeKnown: true, TurnIdle: false, ActiveWorkKnown: true, WorkIdle: false}}
	c := NewFactoryController(s, f, time.Now)
	retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "retry-parked", ExpectedVersion: item.Version, Kind: "retry",
		DecisionID: "decision-1", Reason: "the report was refused", AdditionalRounds: 1,
	})
	if err != nil {
		t.Fatalf("a parked item's retry was refused: %v", err)
	}
	if retried.Decision != nil || retried.Effects[len(retried.Effects)-1].ResumeTo != "publish" {
		t.Fatalf("the parked item's retry lost the step it resumes into: %+v", retried)
	}
}

// pollingItem creates one approved item whose approval polls CI every seconds,
// in the given state. The poll interval is part of the approval, so it is set
// on the draft the approval is made from.
func pollingItem(t *testing.T, c *FactoryController, s *FactoryStore, name string, at time.Time, state string, seconds int) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.CIPollSeconds = seconds
	draft, err := s.Create(req, at)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	approved, err := c.Command(context.Background(), draft.ID, FactoryCommand{RequestID: "approve-" + name, Kind: "approve", ExpectedVersion: draft.Version})
	if err != nil {
		t.Fatalf("approve %s: %v", name, err)
	}
	shaped, err := s.Update(approved.ID, "shape-"+name, approved.Version, json.RawMessage(`{"state":"`+state+`"}`), func(dst *FactoryItem) error {
		dst.State = state
		return nil
	}, at)
	if err != nil {
		t.Fatalf("shape %s: %v", name, err)
	}
	return shaped
}

// TestFactoryPollDelayIsTheSmallest proves the poll delay is the smallest
// ciPollSeconds among the items waiting for CI or at ready, not the first one's.
func TestFactoryPollDelayIsTheSmallest(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)
	clock := &scheduleClock{at: now}
	c := NewFactoryController(s, &loopEffects{store: s}, clock.now)
	pollingItem(t, c, s, "checking-slow", clock.at, "checking", 30)
	pollingItem(t, c, s, "ready-fast", clock.advance(time.Minute), "ready", 4)
	pollingItem(t, c, s, "checking-mid", clock.advance(time.Minute), "checking", 9)
	if got := c.pollDelay(); got != 4*time.Second {
		t.Fatalf("pollDelay = %v, want the smallest of 30s, 4s and 9s", got)
	}
}

// shapeNeed stores the state a need's rules read (spec §4.1): the item's own
// state and, when prState is set, the state of the delivery pull request it
// stands on. A ready need's pull request carries the head its work is published
// at, which is what a dependent stacks on (spec §4.2).
func shapeNeed(t *testing.T, s *FactoryStore, item FactoryItem, state, prState string, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, "shape-need-"+item.ID+"-"+state+"-"+prState, item.Version, json.RawMessage(`{"shape":"need"}`), func(dst *FactoryItem) error {
		dst.State = state
		dst.PRs = nil
		if prState != "" {
			dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", State: prState, HeadSHA: "head-" + dst.ID, BaseSHA: "base"}}
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("shape %s as %s/%s: %v", item.Title, state, prState, err)
	}
	return saved
}

// startScheduled runs the scheduler's per-item pass, which is where the need
// gate lives, and answers the item as it now stands. Its neighbours are left
// alone, so a test can say what one item's needs did without a whole tick
// moving the rest of the journal.
func startScheduled(t *testing.T, c *FactoryController, s *FactoryStore, id string) FactoryItem {
	t.Helper()
	item, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.scheduleItem(context.Background(), item); err != nil {
		t.Fatalf("schedule %s: %v", item.Title, err)
	}
	saved, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// needsDependent makes a queued item that needs one other item.
func needsDependent(t *testing.T, c *FactoryController, s *FactoryStore, name, needID string, now time.Time) FactoryItem {
	t.Helper()
	dependent := queueItem(t, c, s, name, now)
	if _, err := factoryEdgesOf(t, c, s, dependent.ID, "edges-"+name, []string{needID}, nil); err != nil {
		t.Fatalf("give %s its need: %v", name, err)
	}
	saved, err := s.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Needs) != 1 || saved.Needs[0] != needID {
		t.Fatalf("%s's needs are %v, want [%s]", name, saved.Needs, needID)
	}
	return saved
}

// TestFactoryNeedWaitsForReady proves a queued item does not start while its need
// is still a draft, and starts as soon as the need is ready (spec §4.1).
func TestFactoryNeedWaitsForReady(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueDraft(t, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now)
	c.admitAfterRecovery()

	waiting := startScheduled(t, c, s, dependent.ID)
	if waiting.State != "queued" || len(waiting.Effects) != 0 || len(waiting.Workers) != 0 || waiting.Decision != nil {
		t.Fatalf("the dependent moved while its need was a draft: state %q, effects %+v, workers %+v, decision %+v", waiting.State, waiting.Effects, waiting.Workers, waiting.Decision)
	}
	if waiting.Version != dependent.Version {
		t.Fatalf("the gated item was rewritten: version %d, want %d", waiting.Version, dependent.Version)
	}

	// Ready is what a need gives, so the dependent starts once the need is: its
	// base first (spec §4.2), and then the spawn that stands on it.
	shapeNeed(t, s, need, "ready", "open", now)
	stacked := startScheduled(t, c, s, dependent.ID)
	if len(stacked.Effects) != 1 || stacked.Effects[0].Kind != "stack" || stacked.Stack == nil {
		t.Fatalf("the dependent did not fix its base on a ready need: %+v", stacked.Effects)
	}
	started := startScheduled(t, c, s, dependent.ID)
	if len(started.Effects) != 2 || started.Effects[1].Kind != "spawn" {
		t.Fatalf("the dependent did not start on its stacked base: %+v", started.Effects)
	}
}

// TestFactoryNeedMetByMerge proves a need whose delivery pull request merged is
// met even though the item it names is closed (spec §4.1), and pins every state
// the rule names.
func TestFactoryNeedMetByMerge(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 19, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	c.admitAfterRecovery()

	shapeNeed(t, s, need, "closed", "merged", now)
	stacked := startScheduled(t, c, s, dependent.ID)
	if len(stacked.Effects) != 1 || stacked.Effects[0].Kind != "stack" || stacked.Stack == nil || stacked.Decision != nil {
		t.Fatalf("the dependent did not fix its base on a merged need: effects %+v, decision %+v", stacked.Effects, stacked.Decision)
	}
	started := startScheduled(t, c, s, dependent.ID)
	if len(started.Effects) != 2 || started.Effects[1].Kind != "spawn" || started.Decision != nil {
		t.Fatalf("the dependent did not start on a merged need: effects %+v, decision %+v", started.Effects, started.Decision)
	}

	for _, tc := range []struct {
		name string
		need FactoryItem
		ok   bool
		want factoryNeedState
	}{
		{"ready", FactoryItem{State: "ready", PRs: []FactoryPR{{State: "open"}}}, true, factoryNeedMet},
		{"merged", FactoryItem{State: "closed", PRs: []FactoryPR{{State: "merged"}}}, true, factoryNeedMet},
		{"stopped", FactoryItem{State: "stopped"}, true, factoryNeedWaiting},
		{"closed without a merge", FactoryItem{State: "closed", PRs: []FactoryPR{{State: "closed"}}}, true, factoryNeedFailed},
		{"deleted", FactoryItem{}, false, factoryNeedFailed},
		{"draft", FactoryItem{State: "draft"}, true, factoryNeedWaiting},
		{"queued", FactoryItem{State: "queued"}, true, factoryNeedWaiting},
		{"working", FactoryItem{State: "implementing"}, true, factoryNeedWaiting},
	} {
		if got := factoryNeedStateOf(tc.need, tc.ok); got != tc.want {
			t.Fatalf("%s: factoryNeedStateOf = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestFactoryNeedFailedAsksThePerson proves a failed need raises exactly one
// `need_failed` decision naming that need, and that the item starts nothing
// until somebody answers it (spec §4.1).
func TestFactoryNeedFailedAsksThePerson(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	c.admitAfterRecovery()

	shapeNeed(t, s, need, "closed", "closed", now)
	asked := startScheduled(t, c, s, dependent.ID)
	if asked.Decision == nil || asked.Decision.Kind != "need_failed" {
		t.Fatalf("the failed need raised no need_failed decision: %+v", asked.Decision)
	}
	if !strings.Contains(asked.Decision.Reason, need.ID) {
		t.Fatalf("the decision reason %q does not name the need %s", asked.Decision.Reason, need.ID)
	}
	if asked.State != "needs_input" || len(asked.Effects) != 0 || len(asked.Workers) != 0 {
		t.Fatalf("the item with a failed need moved: state %q, effects %+v, workers %+v", asked.State, asked.Effects, asked.Workers)
	}

	// The question is raised once: a second pass over the item writes nothing.
	again := startScheduled(t, c, s, dependent.ID)
	if again.Version != asked.Version {
		t.Fatalf("the question was raised twice: version %d, want %d", again.Version, asked.Version)
	}
}

// TestFactoryQueuedNeedStopsAPreparedSpawn proves the queued needs gate is
// applied before a prepared effect is dispatched (spec §4.1): a spawn left
// prepared while the item's need was met must not start once that need has
// failed, and the person is asked instead.
func TestFactoryQueuedNeedStopsAPreparedSpawn(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	c.admitAfterRecovery()

	// The need was met when the spawn was prepared, and it is still met now.
	need = shapeNeed(t, s, need, "ready", "open", now)
	current, err := s.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := s.Update(dependent.ID, "prepare-spawn", current.Version, json.RawMessage(`{"prepare":"spawn"}`), func(dst *FactoryItem) error {
		dst.Effects = []FactoryEffect{{ID: "spawn-" + dst.ID, Kind: "spawn", Status: "prepared", WorkerRole: "implementer", CreatedAt: now}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}

	// The need closes before that spawn is ever dispatched: the gate comes
	// first, so nothing starts and the question is raised.
	shapeNeed(t, s, need, "closed", "", now)
	asked := startScheduled(t, c, s, prepared.ID)
	if len(asked.Workers) != 0 {
		t.Fatalf("the prepared spawn dispatched over a failed need: %+v", asked.Workers)
	}
	last := asked.Effects[len(asked.Effects)-1]
	if last.Kind != "spawn" || last.Status != "prepared" {
		t.Fatalf("the prepared spawn was rewritten to %s/%s, want it left prepared", last.Kind, last.Status)
	}
	if asked.Decision == nil || asked.Decision.Kind != "need_failed" || asked.Decision.NeedID != need.ID {
		t.Fatalf("the failed need raised %+v, want a need_failed decision naming %s", asked.Decision, need.ID)
	}
	if asked.State != "needs_input" {
		t.Fatalf("the item is %q, want it stopped for the person", asked.State)
	}
}

// TestFactoryDropNeedStarts proves drop_need is the answer to a failed need: it
// removes the edge, clears the decision raised for it, and the item queues and
// then starts (spec §4.1).
func TestFactoryDropNeedStarts(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 21, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	c.admitAfterRecovery()
	shapeNeed(t, s, need, "closed", "", now)

	asked := startScheduled(t, c, s, dependent.ID)
	if asked.Decision == nil || asked.Decision.Kind != "need_failed" {
		t.Fatalf("the closed need raised no need_failed decision: %+v", asked.Decision)
	}
	dropped, err := c.Command(context.Background(), dependent.ID, FactoryCommand{
		RequestID: "drop-need", Kind: "drop_need", ExpectedVersion: asked.Version,
		Queue: &FactoryQueueCommand{ItemID: need.ID},
	})
	if err != nil {
		t.Fatalf("drop_need: %v", err)
	}
	if len(dropped.Needs) != 0 || dropped.Decision != nil || dropped.State != "queued" {
		t.Fatalf("drop_need left needs %v, decision %+v and state %q, want none, none and queued", dropped.Needs, dropped.Decision, dropped.State)
	}
	started := startScheduled(t, c, s, dependent.ID)
	if len(started.Effects) != 1 || started.Effects[0].Kind != "spawn" {
		t.Fatalf("the item did not start after its need was dropped: %+v", started.Effects)
	}

	// Dropping a need the item does not have is a conflict, not a no-op.
	current, err := s.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), dependent.ID, FactoryCommand{
		RequestID: "drop-need-again", Kind: "drop_need", ExpectedVersion: current.Version,
		Queue: &FactoryQueueCommand{ItemID: need.ID},
	}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("dropping a need the item does not have = %v, want a conflict", err)
	}
}

// TestFactoryUnapprovedNeedWaits proves a programme approved part way leaves the
// dependent waiting (spec §5.3): an item approved before its needs waits for
// them like any other, and being queued is not being met.
func TestFactoryUnapprovedNeedWaits(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 22, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueDraft(t, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now)
	c.admitAfterRecovery()

	// The programme stopped before its first item was approved.
	waiting := startScheduled(t, c, s, dependent.ID)
	if waiting.State != "queued" || len(waiting.Effects) != 0 || waiting.Decision != nil {
		t.Fatalf("the dependent moved while its need was unapproved: %+v", waiting)
	}

	// Approving the need is only the first half: a queued need is still waiting.
	approved, err := c.Command(context.Background(), need.ID, FactoryCommand{RequestID: "approve-need", Kind: "approve", ExpectedVersion: need.Version})
	if err != nil {
		t.Fatalf("approve the need: %v", err)
	}
	if approved.State != "queued" {
		t.Fatalf("the approved need is %q, want queued", approved.State)
	}
	stillWaiting := startScheduled(t, c, s, dependent.ID)
	if len(stillWaiting.Effects) != 0 || stillWaiting.Decision != nil {
		t.Fatalf("the dependent started on a queued need: effects %+v, decision %+v", stillWaiting.Effects, stillWaiting.Decision)
	}

	// The rest of the programme completes the need, and the dependent goes: its
	// base first (spec §4.2), then the spawn that stands on it.
	shapeNeed(t, s, approved, "ready", "open", now)
	stacked := startScheduled(t, c, s, dependent.ID)
	if len(stacked.Effects) != 1 || stacked.Effects[0].Kind != "stack" || stacked.Stack == nil {
		t.Fatalf("the dependent did not fix its base once its need was ready: %+v", stacked.Effects)
	}
	started := startScheduled(t, c, s, dependent.ID)
	if len(started.Effects) != 2 || started.Effects[1].Kind != "spawn" {
		t.Fatalf("the dependent did not start once its need was ready: %+v", started.Effects)
	}
}

// acceptanceFinding is a review's should-fix finding: the known finding a person
// accepts when the repair has stopped being able to answer it (design C4).
func acceptanceFinding() []ReviewFinding {
	return []ReviewFinding{{Title: "narrow the API", Severity: "should-fix", Path: "api.go"}}
}

// acceptanceItem is an item stopped on a decision its own review raised, at the
// round that review describes: the delivery PR is open on the reviewed head as a
// draft with checks passed, and last is the effect the stop was derived over, so
// it is also what decides the step the acceptance continues into.
func acceptanceItem(kind string, last FactoryEffect, findings []ReviewFinding) FactoryItem {
	i := reviewedRoundItem(findings)
	i.State = "needs_input"
	i.Decision = &FactoryDecision{ID: "decision-1", Kind: kind, Reason: "the repair cannot answer what the review found"}
	last.ApprovalRevision = 1
	i.Effects = []FactoryEffect{last}
	return i
}

// acceptFactoryFindings is the acceptance a test sends for decision-1.
func acceptFactoryFindings() FactoryCommand {
	return FactoryCommand{Kind: "accept", DecisionID: "decision-1", Reason: "the narrowing is cosmetic; ship the known finding"}
}

// TestFactoryAcceptanceGoesReadyAfterExhausted proves an acceptance answers an
// exhausted stop (design C4): the review's findings are recorded on the round
// with the person's reason, the decision goes, and the next advance derives the
// ready step from the accepted round instead of starting another implement one.
func TestFactoryAcceptanceGoesReadyAfterExhausted(t *testing.T) {
	now := time.Now().UTC()
	i := acceptanceItem("exhausted", FactoryEffect{ID: "resume", Kind: "resume", Status: "completed"}, acceptanceFinding())
	cmd := acceptFactoryFindings()
	if err := factoryApplyCommand(&i, cmd, now); err != nil {
		t.Fatalf("accept after exhausted: %v", err)
	}
	if i.Decision != nil {
		t.Fatalf("the decision survived the acceptance: %+v", *i.Decision)
	}
	r := i.Rounds[len(i.Rounds)-1]
	a := r.Acceptance
	if a == nil || a.DecisionID != "decision-1" || a.HeadSHA != r.HeadSHA || a.Reason != cmd.Reason || a.AcceptedAt.IsZero() {
		t.Fatalf("acceptance = %+v", a)
	}
	if len(a.Findings) != 1 || a.Findings[0].Title != "narrow the API" || a.Findings[0].Severity != "should-fix" {
		t.Fatalf("the acceptance did not copy the review's findings: %+v", a.Findings)
	}
	accepted := false
	for _, ev := range i.History {
		if ev.Kind == "accept" && strings.Contains(ev.Message, "accepted with known findings") && strings.Contains(ev.Message, cmd.Reason) {
			accepted = true
		}
	}
	if !accepted {
		t.Fatalf("no acceptance event with the reason: %+v", i.History)
	}
	p := i.PRs[0]
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	next, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("an accepted round derived %+v, %v", e, err)
	}
	if e.Round != 0 || len(next.Rounds) != 1 {
		t.Fatalf("the acceptance started another round: %+v, rounds %d", e, len(next.Rounds))
	}
}

// TestFactoryAcceptanceReviewerParkGoesReady proves the reviewer-park path reads
// the acceptance too: a reviewer's park whose review carries accepted findings
// derives the ready step rather than resuming the implementer for another
// round.
func TestFactoryAcceptanceReviewerParkGoesReady(t *testing.T) {
	now := time.Now().UTC()
	i := acceptanceItem("not_converging", FactoryEffect{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}, acceptanceFinding())
	i.State = "reviewing"
	if err := factoryApplyCommand(&i, acceptFactoryFindings(), now); err != nil {
		t.Fatalf("accept after not_converging: %v", err)
	}
	if i.Rounds[0].Acceptance == nil {
		t.Fatal("the not-converging acceptance was not recorded on the round")
	}
	p := i.PRs[0]
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	next, e, err := AdvanceFactory(i, FactoryObservation{PR: &p, CI: &ci}, now)
	if err != nil || e == nil || e.Kind != "set_ready" || e.WorkerRole != "" {
		t.Fatalf("the reviewer-park path derived %+v, %v", e, err)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("the acceptance started another round: rounds %d", len(next.Rounds))
	}
}

// TestFactoryAcceptanceRefusals pins what an acceptance never bypasses (design
// C4): a decision it does not answer, a missing reason, a blocking finding,
// checks that have not passed, and a round no review describes all leave the
// decision standing and record nothing.
func TestFactoryAcceptanceRefusals(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name       string
		kind       string
		findings   []ReviewFinding
		mutate     func(*FactoryItem)
		decisionID string
		reason     string
	}{
		{name: "question decision", kind: "question"},
		{name: "blocking finding", kind: "exhausted", findings: []ReviewFinding{{Title: "broken", Severity: "blocking"}}},
		{name: "CI not passed", kind: "exhausted", mutate: func(i *FactoryItem) { i.Rounds[0].CI = nil }},
		{name: "CI failed", kind: "exhausted", mutate: func(i *FactoryItem) {
			i.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: "head", Status: "completed", Conclusion: "failure"}}}
		}},
		{name: "no reason", kind: "exhausted", reason: "   "},
		{name: "another decision", kind: "exhausted", decisionID: "decision-0"},
		{name: "no round", kind: "exhausted", mutate: func(i *FactoryItem) { i.Rounds = nil }},
		{name: "review of another head", kind: "exhausted", mutate: func(i *FactoryItem) { i.Rounds[0].Review.HeadSHA = "elsewhere" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := tc.findings
			if findings == nil {
				findings = acceptanceFinding()
			}
			i := acceptanceItem(tc.kind, FactoryEffect{ID: "resume", Kind: "resume", Status: "completed"}, findings)
			if tc.mutate != nil {
				tc.mutate(&i)
			}
			decisionID, reason := tc.decisionID, tc.reason
			if decisionID == "" {
				decisionID = "decision-1"
			}
			if reason == "" {
				reason = "ship the known finding"
			}
			cmd := FactoryCommand{Kind: "accept", DecisionID: decisionID, Reason: reason}
			if err := factoryApplyCommand(&i, cmd, now); !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("accept with %s: %v", tc.name, err)
			}
			if i.Decision == nil || i.Decision.ID != "decision-1" {
				t.Fatalf("a refused acceptance resolved the decision: %+v", i.Decision)
			}
			for _, r := range i.Rounds {
				if r.Acceptance != nil {
					t.Fatalf("a refused acceptance was recorded: %+v", r.Acceptance)
				}
			}
		})
	}
}

// TestFactoryAcceptanceRequiresIdle proves an acceptance is refused while an
// effect is in flight, by the same guards a retry has (design C4): the findings
// would be accepted for a head the running turn is about to move.
func TestFactoryAcceptanceRequiresIdle(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	created, err := store.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	base := acceptanceItem("exhausted", FactoryEffect{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}, acceptanceFinding())
	item, err := store.Update(created.ID, "stopped", created.Version, json.RawMessage(`{"stopped":true}`), func(dst *FactoryItem) error {
		id, version := dst.ID, dst.Version
		*dst = base
		dst.ID, dst.Version = id, version
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "park", Kind: "park", Status: "dispatched", ApprovalRevision: 1})
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	defer c.Quiesce()
	cmd := acceptFactoryFindings()
	cmd.RequestID = "accept"
	cmd.ExpectedVersion = item.Version
	if _, err := c.Command(context.Background(), item.ID, cmd); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an acceptance was admitted while an effect was in flight: %v", err)
	}
	settled, err := store.Update(item.ID, "settled", item.Version, json.RawMessage(`{"settled":true}`), func(dst *FactoryItem) error {
		dst.Effects[len(dst.Effects)-1].Status = "completed"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	cmd.ExpectedVersion = settled.Version
	accepted, err := c.Command(context.Background(), item.ID, cmd)
	if err != nil {
		t.Fatalf("an acceptance was refused at a quiet boundary: %v", err)
	}
	if accepted.Decision != nil || len(accepted.Rounds) == 0 || accepted.Rounds[len(accepted.Rounds)-1].Acceptance == nil {
		t.Fatalf("the acceptance was not recorded: %+v", accepted.Rounds)
	}
}

// TestFactoryAcceptanceCarriedThroughRestack proves a restack carries the
// acceptance with the review it answers (design C4): the round stands on the
// rebased head, the review and the acceptance name the head the rebase came
// from, and the round still counts as reviewed.
func TestFactoryAcceptanceCarriedThroughRestack(t *testing.T) {
	now := time.Now().UTC()
	i := acceptanceItem("exhausted", FactoryEffect{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}, acceptanceFinding())
	if err := factoryApplyCommand(&i, acceptFactoryFindings(), now); err != nil {
		t.Fatal(err)
	}
	accepted := i.Rounds[0].HeadSHA
	i.Stack = &FactoryStack{BaseBranch: "main", Kind: "need", State: factoryStackRestacking}
	i.Effects = append(i.Effects, FactoryEffect{ID: "restack", Kind: "restack", Status: "prepared", ApprovalRevision: 1})
	item, err := CompleteFactoryEffect(i, "restack", FactoryOutcome{
		EffectID:  "restack",
		Confirmed: true,
		BaseSHA:   "base-2",
		HeadSHA:   "head-2",
		TreeSHA:   "tree-2",
		Report:    &FactoryReport{OperationID: "restack", Outcome: "complete", BaseSHA: "base", HeadSHA: accepted},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	r := item.Rounds[len(item.Rounds)-1]
	if r.HeadSHA != "head-2" || r.CarriedReviewFrom != accepted {
		t.Fatalf("the restacked round is head %q carried from %q", r.HeadSHA, r.CarriedReviewFrom)
	}
	if r.Acceptance == nil || r.Acceptance.HeadSHA != accepted {
		t.Fatalf("the restack dropped the acceptance: %+v", r.Acceptance)
	}
	if !factoryRoundReviewed(item, r) {
		t.Fatal("the carried acceptance did not keep the round reviewed")
	}
	p := item.PRs[0]
	ci := FactoryCI{HeadSHA: "head-2", Complete: true}
	if !factoryReadyEvidence(item, FactoryObservation{PR: &p, CI: &ci}) {
		t.Fatal("the rebased head was not ready under the carried acceptance")
	}
}

// TestFactoryAcceptanceDroppedByARestackThatDoesNotCarry proves a restack that
// did not replay the reviewed patches does not leave the acceptance describing a
// round that no longer stands on the head it was made at (design C4): the
// person's answer is for one head's findings, and this round's head is another.
func TestFactoryAcceptanceDroppedByARestackThatDoesNotCarry(t *testing.T) {
	now := time.Now().UTC()
	i := acceptanceItem("exhausted", FactoryEffect{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}, acceptanceFinding())
	if err := factoryApplyCommand(&i, acceptFactoryFindings(), now); err != nil {
		t.Fatal(err)
	}
	accepted := i.Rounds[0].HeadSHA
	i.Stack = &FactoryStack{BaseBranch: "main", Kind: "need", State: factoryStackRestacking}
	i.Effects = append(i.Effects, FactoryEffect{ID: "restack", Kind: "restack", Status: "prepared", ApprovalRevision: 1})
	item, err := CompleteFactoryEffect(i, "restack", FactoryOutcome{
		EffectID:  "restack",
		Confirmed: true,
		BaseSHA:   "base-2",
		HeadSHA:   "head-2",
		TreeSHA:   "tree-2",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	r := item.Rounds[len(item.Rounds)-1]
	if r.HeadSHA != "head-2" || r.CarriedReviewFrom != "" {
		t.Fatalf("the restacked round is head %q carried from %q", r.HeadSHA, r.CarriedReviewFrom)
	}
	if r.Acceptance != nil {
		t.Fatalf("the acceptance of %q outlived a restack that did not carry it: %+v", accepted, r.Acceptance)
	}
	if factoryRoundReviewed(item, r) {
		t.Fatal("a round whose acceptance went still counted as reviewed")
	}
}

// TestFactoryAcceptanceDroppedByNewHead proves an acceptance answers one head
// (design C4): a head a later implement round makes is not the head the person
// accepted, so the item behaves as it does for any other unreviewed head.
func TestFactoryAcceptanceDroppedByNewHead(t *testing.T) {
	now := time.Now().UTC()
	i := acceptanceItem("exhausted", FactoryEffect{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}, acceptanceFinding())
	if err := factoryApplyCommand(&i, acceptFactoryFindings(), now); err != nil {
		t.Fatal(err)
	}
	accepted := i.Rounds[0].HeadSHA
	i.Effects = append(i.Effects, FactoryEffect{ID: "impl", Kind: "implement", Status: "prepared", ApprovalRevision: 1})
	item, err := CompleteFactoryEffect(i, "impl", FactoryOutcome{
		EffectID:  "impl",
		Confirmed: true,
		HeadSHA:   "head-2",
		TreeSHA:   "tree-2",
		Report:    &FactoryReport{OperationID: "impl", Outcome: "complete"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	r := item.Rounds[len(item.Rounds)-1]
	if r.HeadSHA != "head-2" || r.Acceptance != nil {
		t.Fatalf("the head moved to %q and the acceptance of %q is %+v", r.HeadSHA, accepted, r.Acceptance)
	}
	if factoryRoundReviewed(item, r) {
		t.Fatal("the new head counted as reviewed by the old acceptance")
	}
	p := item.PRs[0]
	ci := FactoryCI{HeadSHA: "head-2", Complete: true}
	_, e, err := AdvanceFactory(item, FactoryObservation{PR: &p, CI: &ci}, now)
	if err != nil || e == nil || e.Kind == "set_ready" {
		t.Fatalf("a head the person did not accept went ready: %+v, %v", e, err)
	}
}

// TestAdvanceFactoryRetriesFailedImplementInsteadOfPublishing covers a turn that
// failed: it published nothing, so the next step is that round again and never a
// publish of a branch nothing wrote. The turn ended with no outcome, so it is the
// round's own work and design D2 keeps it in that round rather than opening one.
func TestAdvanceFactoryRetriesFailedImplementInsteadOfPublishing(t *testing.T) {
	i := loopItem()
	i.State = "implementing"
	i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base"}}
	i.Effects = []FactoryEffect{{
		ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		Worker: &i.Workers[0], Outcome: &FactoryOutcome{EffectID: "op1", Error: "the worker's process died mid-turn"},
	}}
	now := time.Date(2026, 11, 11, 0, 1, 0, 0, time.UTC)
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v, want the round the failed turn never published", e)
	}
	if e.Round != 1 || e.WorkerRole != "implementer" {
		t.Fatalf("round %d role %q, want round 1 on the implementer: an interrupted implement resumes in its own round", e.Round, e.WorkerRole)
	}
}

// TestAdvanceFactoryRetriesFailedReviewInsteadOfImplementing covers a review that
// failed: the round is still unreviewed, so the step stays a review rather than
// bouncing back to the implementer.
func TestAdvanceFactoryRetriesFailedReviewInsteadOfImplementing(t *testing.T) {
	i := loopItem()
	i.State = "reviewing"
	i.Workers = []FactoryWorker{
		{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"},
		{AgentID: "rev", SessionID: "s2", Role: "reviewer", SpawnEffectID: "spawn-reviewer"},
	}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base", HeadSHA: "head", FinishedAt: time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)}}
	i.Effects = []FactoryEffect{
		{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Worker: &i.Workers[0], Outcome: &FactoryOutcome{EffectID: "op1", Confirmed: true, HeadSHA: "head", Report: &FactoryReport{OperationID: "op1", Outcome: "complete"}}},
		{ID: "op2", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
			Worker: &i.Workers[1], Outcome: &FactoryOutcome{EffectID: "op2", Error: "the reviewer's process was refused"}},
	}
	now := time.Date(2026, 11, 11, 0, 1, 0, 0, time.UTC)
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "review" {
		t.Fatalf("derived %+v, want the review the failed turn never completed", e)
	}
	if e.WorkerRole != "reviewer" {
		t.Fatalf("role %q, want the reviewer", e.WorkerRole)
	}
}

// unansweredReviewItem is an item whose newest round's completed review left an
// earlier required finding unanswered: round 1's review reported a should-fix
// finding, and round 2's review answered it with verdict unanswered and no
// finding of its own. answers is what the review's findingAnswers say, and the
// last effect is the completed review of round 2.
func unansweredReviewItem(answers []FindingAnswer, effects ...FactoryEffect) FactoryItem {
	now := time.Date(2026, 11, 11, 0, 1, 0, 0, time.UTC)
	review := &FactoryReport{
		OperationID: "op-review", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-2",
		Findings: []ReviewFinding{}, FindingAnswers: answers,
	}
	i := loopItem()
	i.State = "reviewing"
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op-impl-1", BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1",
			FinishedAt:     now.Add(-2 * time.Minute),
			Implementation: &FactoryReport{OperationID: "op-impl-1", Outcome: "complete", Summary: "first round"},
			Review: &FactoryReport{
				OperationID: "op-review-1", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1",
				Findings: []ReviewFinding{{Severity: "should-fix", Title: "the gate lets it through", Path: "web/gate.go", Line: 4, Body: "narrow the check"}},
			}},
		{Number: 2, ApprovalRevision: 1, ImplementEffectID: "op-impl-2", BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2",
			FinishedAt:     now.Add(-time.Minute),
			Implementation: &FactoryReport{OperationID: "op-impl-2", Outcome: "complete", Summary: "repaired"},
			Review:         review},
	}
	if len(effects) == 0 {
		effects = []FactoryEffect{{ID: "op-review", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 2, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head-2",
			Outcome: &FactoryOutcome{EffectID: "op-review", Confirmed: true, HeadSHA: "head-2", Report: review}}}
	}
	i.Effects = effects
	return i
}

// TestAnUnansweredFindingIsAskedAgain pins D3: a complete review that says
// nothing about an earlier finding it was asked about derives the review again
// on the same head, and no round is opened.
func TestAnUnansweredFindingIsAskedAgain(t *testing.T) {
	i := unansweredReviewItem([]FindingAnswer{{ID: "1/0", Fixed: false, Verdict: factoryVerdictUnanswered}})
	now := time.Date(2026, 11, 11, 0, 2, 0, 0, time.UTC)
	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "review" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v, want the reviewer asked again", e)
	}
	if e.ExpectedHead != "head-2" {
		t.Fatalf("the second review expects %q, want the same head head-2", e.ExpectedHead)
	}
	if len(got.Rounds) != 2 {
		t.Fatalf("the second review opened a round: %d rounds", len(got.Rounds))
	}
}

// TestAFindingUnansweredTwiceGoesBack pins D4: a second review that leaves the
// finding unanswered too parks the reviewer, and the item goes to the
// implementer rather than to set_ready.
func TestAFindingUnansweredTwiceGoesBack(t *testing.T) {
	answers := []FindingAnswer{{ID: "1/0", Fixed: false, Verdict: factoryVerdictUnanswered}}
	i := unansweredReviewItem(answers)
	i.Effects = []FactoryEffect{
		{ID: "op-review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 2, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head-2"},
		{ID: "op-review-2", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 2, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head-2",
			Outcome: &FactoryOutcome{EffectID: "op-review-2", Confirmed: true, HeadSHA: "head-2", Report: i.Rounds[1].Review}},
	}
	now := time.Date(2026, 11, 11, 0, 2, 0, 0, time.UTC)
	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "park" || e.WorkerRole != "reviewer" {
		t.Fatalf("a second unanswered review derived %+v, want the reviewer parked", e)
	}
	// The park completes and the item is repaired: the review still sends back,
	// so the next step is the implementer's, never set_ready.
	parked := got
	if len(parked.Effects) == 0 || parked.Effects[len(parked.Effects)-1].Kind != "park" {
		t.Fatalf("the derived park is not on the item: %+v", parked.Effects)
	}
	parked.Effects[len(parked.Effects)-1].Status = "completed"
	parked.Rounds[len(parked.Rounds)-1].CI = &FactoryCI{HeadSHA: "head-2", Complete: true}
	next, e2, err := AdvanceFactory(parked, FactoryObservation{CI: parked.Rounds[len(parked.Rounds)-1].CI}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e2 == nil || e2.Kind == "set_ready" || e2.Kind == "review" {
		t.Fatalf("a finding unanswered twice derived %+v (state %q, decision %+v), want the implementer's repair", e2, next.State, next.Decision)
	}
	if e2.WorkerRole != "implementer" && e2.Kind != "spawn" {
		t.Fatalf("the step after the parked reviewer is %+v, want the implementer", e2)
	}
	if len(next.Rounds) != 2 {
		t.Fatalf("the repair opened a round before the implementer ran: %d rounds", len(next.Rounds))
	}
}

// TestAnUnansweredFindingAnsweredFixedIsReady pins D4's positive: when the
// second review answers the finding fixed and the checks pass, the item goes to
// set_ready without spending another round.
func TestAnUnansweredFindingAnsweredFixedIsReady(t *testing.T) {
	fixed := []FindingAnswer{{ID: "1/0", Fixed: true}}
	i := unansweredReviewItem(fixed)
	i.Effects = []FactoryEffect{
		{ID: "op-review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 2, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head-2"},
		{ID: "op-review-2", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 2, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head-2",
			Outcome: &FactoryOutcome{EffectID: "op-review-2", Confirmed: true, HeadSHA: "head-2", Report: i.Rounds[1].Review}},
	}
	i.Rounds[1].CI = &FactoryCI{HeadSHA: "head-2", Complete: true}
	now := time.Date(2026, 11, 11, 0, 2, 0, 0, time.UTC)
	got, e, err := AdvanceFactory(i, FactoryObservation{CI: i.Rounds[1].CI}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "park" || e.WorkerRole != "reviewer" {
		t.Fatalf("the answered review derived %+v, want the reviewer parked", e)
	}
	parked := got
	if len(parked.Effects) == 0 || parked.Effects[len(parked.Effects)-1].Kind != "park" {
		t.Fatalf("the derived park is not on the item: %+v", parked.Effects)
	}
	parked.Effects[len(parked.Effects)-1].Status = "completed"
	pr := FactoryPR{Number: 1, HeadRef: parked.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-2", BaseSHA: "base"}
	parked.PRs = []FactoryPR{pr}
	next, e2, err := AdvanceFactory(parked, FactoryObservation{PR: &pr, CI: parked.Rounds[1].CI}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e2 == nil || e2.Kind != "set_ready" {
		t.Fatalf("the fixed answer derived %+v (decision %+v), want set_ready", e2, next.Decision)
	}
	if len(next.Rounds) != 2 {
		t.Fatalf("the second review spent a round: %d rounds", len(next.Rounds))
	}
}

// TestFactoryParkedStaleReviewerSpawnsFreshReviewer pins #577's preflight beside
// the stale-review settlement: a parked reviewer whose spawn head differs from
// the round's head still derives a fresh reviewer at the round's head, without
// the round number or the approval revision advancing.
func TestFactoryParkedStaleReviewerSpawnsFreshReviewer(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "reviewing"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-now"}}
	reviewer := FactoryWorker{AgentID: "rev-1", SessionID: "s-rev", Role: "reviewer", SpawnEffectID: "spawn-1", Parked: true}
	i.Workers = []FactoryWorker{reviewer}
	i.Effects = []FactoryEffect{
		{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", Worker: &reviewer, ExpectedHead: "head-old"},
		{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "reviewer", Worker: &reviewer, ResumeTo: "review"},
	}
	got, e, err := AdvanceFactory(i, FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("a parked stale reviewer derived %+v, want a fresh reviewer", e)
	}
	if e.ExpectedHead != "head-now" {
		t.Fatalf("the fresh reviewer expects %q, want the round's head", e.ExpectedHead)
	}
	if e.ApprovalRevision != 1 || len(got.Rounds) != 1 || got.Rounds[0].Number != 1 {
		t.Fatalf("the fresh reviewer advanced the round or approval revision: %+v", got.Rounds)
	}
}
