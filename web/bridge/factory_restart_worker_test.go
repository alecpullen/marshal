package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// restartEffects scripts a fleet a daemon restart has just taken the live
// workers of: every agent in lost has no runtime, so a turn sent to it is refused
// as the real adapter refuses it, a resume brings it back, and a turn sent to a
// live worker is held at its gate so a test can read the journal while it runs.
type restartEffects struct {
	mu   sync.Mutex
	lost map[string]bool
	// refuse, when set, answers a worker turn sent to a lost worker instead of
	// the typed restart error.
	refuse func(FactoryEffect) error
	// blind makes the observation unable to say a lost worker is absent, as the
	// real adapter is for a worker whose saved session is not found.
	blind bool
	seen  []string
	hold  chan struct{}
}

func (f *restartEffects) Observe(_ context.Context, item FactoryItem) (FactoryObservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	obs := FactoryObservation{BaseSHA: "base"}
	parked := true
	for _, w := range item.Workers {
		if w.Parked {
			obs.Workers = append(obs.Workers, w)
			continue
		}
		parked = false
		if f.lost[w.AgentID] {
			if f.blind {
				continue
			}
			obs.AbsentWorkers = append(obs.AbsentWorkers, w.AgentID)
			continue
		}
		obs.RuntimeKnown, obs.TurnIdle, obs.ActiveWorkKnown, obs.WorkIdle = true, true, true, true
	}
	if parked {
		obs.RuntimeKnown, obs.TurnIdle, obs.ActiveWorkKnown, obs.WorkIdle = true, true, true, true
	}
	// The saved sessions are all present: the observation lists every worker the
	// registry still accounts for, as the real adapter does.
	for _, w := range item.Workers {
		if !w.Parked {
			obs.Workers = append(obs.Workers, w)
		}
	}
	return obs, nil
}

func (f *restartEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	f.seen = append(f.seen, e.Kind)
	lost := e.Worker != nil && f.lost[e.Worker.AgentID]
	refuse := f.refuse
	hold := f.hold
	if e.Kind == "resume" && e.Worker != nil {
		delete(f.lost, e.Worker.AgentID)
	}
	f.mu.Unlock()
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "implement", "review":
		if lost {
			if refuse != nil {
				return out, refuse(e)
			}
			return out, &FactoryWorkerRestartedError{AgentID: e.Worker.AgentID}
		}
		if hold != nil {
			<-hold
		}
		out.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "done"}
		out.HeadSHA, out.TreeSHA = "head", "tree"
	case "publish":
		out.HeadSHA, out.TreeSHA = "head", "tree"
	}
	return out, nil
}

func (f *restartEffects) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

// awaitKinds waits for Execute to have run n effects. A worker turn is sent from
// its own goroutine after the journal says it was dispatched, so the journal
// reaching "dispatched" does not mean the adapter has seen it yet.
func (f *restartEffects) awaitKinds(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if kinds := f.kinds(); len(kinds) >= n {
			return kinds
		}
		if time.Now().After(deadline) {
			t.Fatalf("the adapter ran %v, want at least %d effects", f.kinds(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// awaitTail waits until the effects the adapter last ran are want, in order, and
// returns the whole run; nil means it never got there. A step is dispatched from
// its own goroutine, so what a test has seen at any instant is a prefix of the
// run: a step that follows a park may be one poll behind it.
func (f *restartEffects) awaitTail(t *testing.T, want ...string) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		kinds := f.kinds()
		if len(kinds) >= len(want) && strings.Join(kinds[len(kinds)-len(want):], ",") == strings.Join(want, ",") {
			return kinds
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// awaitEffect waits until Execute has run an effect of the named kind, and
// returns everything it has run.
//
// A count is not enough to find a turn: how many effects a recovery runs before
// it — a park, a resume, or both — depends on the tick the controller found the
// worker in, so waiting for n of them can return before the turn in question has
// been seen, and a test that then reads the last n reads the wrong window.
func (f *restartEffects) awaitEffect(t *testing.T, kind string) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		kinds := f.kinds()
		for _, ran := range kinds {
			if ran == kind {
				return kinds
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the adapter ran %v, want %s", f.kinds(), kind)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func effectKinds(i FactoryItem) string {
	kinds := make([]string, len(i.Effects))
	for n, e := range i.Effects {
		kinds[n] = e.Kind
	}
	return strings.Join(kinds, ",")
}

// restartItem is an item a restart took a live worker of. role names the worker
// whose next step is pending: an implementer about to start its first round, or a
// reviewer about to review the round that published. The worker is recorded live;
// nothing is in flight, and the journal holds no decision.
func restartItem(t *testing.T, s *FactoryStore, request, role string) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatalf("create %s: %v", request, err)
	}
	item, err := s.Update(created.ID, request+"-shape", created.Version, json.RawMessage(`{"restart":true}`), func(dst *FactoryItem) error {
		branch := "marshal/factory/" + created.ID
		impl := FactoryWorker{AgentID: "implementer", SessionID: "session-impl", Role: "implementer", SpawnEffectID: "spawn"}
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Branch = branch
		dst.BaseSHA = "base"
		dst.PRs = []FactoryPR{{Number: 1, HeadRef: branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		dst.Workers = []FactoryWorker{impl}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &impl}},
			{ID: "seed", Kind: "seed", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "seed", Confirmed: true, HeadSHA: "seed", TreeSHA: "seed-tree"}},
			{ID: "publish", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish", Confirmed: true, HeadSHA: "seed", TreeSHA: "seed-tree"}},
			{ID: "create_pr", Kind: "create_pr", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "create_pr", Confirmed: true}},
		}
		dst.State = "preparing"
		if role == "reviewer" {
			rev := FactoryWorker{AgentID: "reviewer", SessionID: "session-rev", Role: "reviewer", SpawnEffectID: "spawn-rev"}
			impl.Parked = true
			dst.Workers = []FactoryWorker{impl, rev}
			dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement", BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree", StartedAt: time.Now(), FinishedAt: time.Now()}}
			dst.Effects = append(dst.Effects,
				FactoryEffect{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &impl, Outcome: &FactoryOutcome{EffectID: "implement", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}},
				FactoryEffect{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &impl, Outcome: &FactoryOutcome{EffectID: "park", Confirmed: true}},
				FactoryEffect{ID: "spawn-rev", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-rev", Confirmed: true, Worker: &rev}},
			)
			dst.State = "reviewing"
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("shape %s: %v", request, err)
	}
	return item
}

func restartController(t *testing.T, role, request string, f *restartEffects) (*FactoryController, *FactoryStore, FactoryItem) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := restartItem(t, s, request, role)
	c := NewFactoryController(s, f, time.Now)
	return c, s, item
}

func tickUntil(t *testing.T, c *FactoryController, s *FactoryStore, id string, done func(FactoryItem) bool) FactoryItem {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if done(got) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("the item never got there: effects %s, state %s, decision %+v", effectKinds(got), got.State, got.Decision)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A restart that took a live, idle worker is invisible to the factory: the step
// the worker was about to run is not failed for a person, the worker is parked
// and resumed from its saved session, and the same step is sent again.
func TestFactoryRestartedWorkerResumesAndRunsItsPendingStep(t *testing.T) {
	for _, tc := range []struct {
		role, step, agent string
	}{
		{"implementer", "implement", "implementer"},
		{"reviewer", "review", "reviewer"},
	} {
		t.Run(tc.role, func(t *testing.T) {
			f := &restartEffects{lost: map[string]bool{tc.agent: true}, hold: make(chan struct{})}
			defer close(f.hold)
			c, s, item := restartController(t, tc.role, "restart-"+tc.role, f)
			c.admitAfterRecovery()
			rounds, grants := len(item.Rounds), len(item.Grants)

			got := tickUntil(t, c, s, item.ID, func(i FactoryItem) bool {
				last := i.Effects[len(i.Effects)-1]
				return last.Kind == tc.step && last.Status == "dispatched" && len(i.Effects) > len(item.Effects)+2
			})
			if want, ran := []string{tc.step, "park", "resume", tc.step}, f.awaitKinds(t, 4); strings.Join(ran, ",") != strings.Join(want, ",") {
				t.Fatalf("ran %v, want %v", ran, want)
			}
			if got.Decision != nil {
				t.Fatalf("a restart raised a decision for a person: %+v", got.Decision)
			}
			for _, w := range got.Workers {
				if w.Role == tc.role && w.Parked {
					t.Fatalf("the %s was left parked: %+v", tc.role, got.Workers)
				}
			}
			if len(got.Grants) != grants {
				t.Fatalf("a grant was spent: %+v", got.Grants)
			}
			if tc.step == "implement" {
				if len(got.Rounds) != rounds+1 || got.Rounds[len(got.Rounds)-1].Number != 1 {
					t.Fatalf("the restart spent a round: %+v", got.Rounds)
				}
			} else if len(got.Rounds) != rounds {
				t.Fatalf("the restart changed the rounds: %+v", got.Rounds)
			}
			var park *FactoryEffect
			for n := range got.Effects {
				if e := &got.Effects[n]; e.Kind == "park" && e.ResumeTo != "" {
					park = e
				}
			}
			if park == nil || park.ResumeTo != tc.step {
				t.Fatalf("the park does not resume into %s: %+v", tc.step, park)
			}
			restarted := false
			for _, ev := range got.History {
				restarted = restarted || ev.Kind == "worker_restarted"
			}
			if !restarted {
				t.Fatalf("the journal does not say the restart took the worker: %+v", got.History)
			}
		})
	}
}

// Only the item's own worker is settled this way. An unknown agent that is some
// other agent, or a refusal the fleet gave for a worker whose session cannot be
// found (the adapter then answers the plain refusal), is still the person's.
func TestFactoryUnknownAgentThatIsNotTheItemsWorkerStillRaisesADecision(t *testing.T) {
	for name, refuse := range map[string]func(FactoryEffect) error{
		"another agent's restart": func(FactoryEffect) error { return &FactoryWorkerRestartedError{AgentID: "someone-else"} },
		"plain unknown agent": func(e FactoryEffect) error {
			return fmt.Errorf("%w: %w", ErrFactoryRefused, fmt.Errorf("%w: agent %s", ErrUnknownAgent, "someone-else"))
		},
		"session missing": func(e FactoryEffect) error {
			// The adapter refuses plainly when the saved session is not there.
			return fmt.Errorf("%w: %w", ErrFactoryRefused, fmt.Errorf("%w: agent %s", ErrUnknownAgent, e.Worker.AgentID))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := &restartEffects{lost: map[string]bool{"implementer": true}, refuse: refuse, blind: name == "session missing"}
			c, s, item := restartController(t, "implementer", "refuse-"+strings.ReplaceAll(name, " ", "-"), f)
			c.admitAfterRecovery()
			got := tickUntil(t, c, s, item.ID, func(i FactoryItem) bool { return i.Decision != nil })
			if got.Decision.Kind != "worker_failed" {
				t.Fatalf("decision = %+v, want worker_failed", got.Decision)
			}
			// The controller may park the idle worker while the person decides, but
			// the worker never resumes and the turn is never sent again.
			if kinds := f.kinds(); kinds[0] != "implement" || strings.Contains(strings.Join(kinds, ","), "resume") || strings.Count(strings.Join(kinds, ","), "implement") != 1 {
				t.Fatalf("ran %v, want the refused implement and no resume", kinds)
			}
			if got.Decision == nil {
				t.Fatal("the decision was settled")
			}
		})
	}
}

// The adapter names a restart's loss only for the item's own interrupted worker
// whose saved session it holds. A worker that was not interrupted, or whose agent
// record carries no session, is refused plainly and stays a decision.
func TestFactoryWorkersExecuteNamesALostRuntimeOnlyWhenTheSessionIsSaved(t *testing.T) {
	run := func(t *testing.T, interrupted bool, session string) error {
		f, w := absentFleet(t, interrupted)
		a, _ := f.ws.Agent(w.AgentID)
		a.SessionID = session
		if err := f.ws.PutAgent(a); err != nil {
			t.Fatal(err)
		}
		item := FactoryItem{ID: "i1", Workers: []FactoryWorker{w}}
		_, err := newFactoryWorkers(f).Execute(context.Background(), item, FactoryEffect{ID: "e1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Worker: &w})
		return err
	}
	var lost *FactoryWorkerRestartedError
	if err := run(t, true, "s1"); !errors.As(err, &lost) || lost.AgentID != "a1" {
		t.Fatalf("an interrupted worker with its session = %v, want the restart error", err)
	}
	for name, tc := range map[string]struct {
		interrupted bool
		session     string
	}{"not interrupted": {false, "s1"}, "no saved session": {true, ""}} {
		err := run(t, tc.interrupted, tc.session)
		if err == nil || !errors.Is(err, ErrFactoryRefused) || isFactoryWorkerRestarted(err) {
			t.Fatalf("%s = %v, want a plain refusal", name, err)
		}
	}
}

// failedByRestart is the journal an earlier build left: the step was refused
// with the fleet's unknown-agent text and the item stopped for the person.
func failedByRestart(t *testing.T, s *FactoryStore, item FactoryItem, parked bool) FactoryItem {
	t.Helper()
	text := factoryUnknownAgentText("implementer")
	reason := ErrFactoryRefused.Error() + ": " + text
	saved, err := s.Update(item.ID, "failed-"+item.ID, item.Version, json.RawMessage(`{"failed":true}`), func(dst *FactoryItem) error {
		w := dst.Workers[0]
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w,
			Outcome: &FactoryOutcome{EffectID: "implement", Confirmed: true, Error: reason}})
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement", BaseSHA: "base", StartedAt: time.Now()}}
		factoryDecision(dst, "worker_failed", reason, time.Now())
		if parked {
			dst.Effects = append(dst.Effects, FactoryEffect{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, ResumeTo: "publish", Outcome: &FactoryOutcome{EffectID: "park", Confirmed: true}})
			dst.History = append(dst.History, FactoryEvent{At: time.Now(), Kind: "parked_waiting", EffectID: "park", Message: "publish"})
			dst.Workers[0].Parked = true
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// An item an earlier build left on the decision such a refusal raised recovers
// on a plain check, whether its worker is still recorded live or the controller
// had already parked it (to a publish the turn never made).
func TestFactoryItemOnARestartRefusalRecoversOnACheck(t *testing.T) {
	for _, parked := range []bool{false, true} {
		t.Run(fmt.Sprintf("parked=%v", parked), func(t *testing.T) {
			f := &restartEffects{lost: map[string]bool{"implementer": true}, hold: make(chan struct{})}
			defer close(f.hold)
			c, s, item := restartController(t, "implementer", fmt.Sprintf("check-%v", parked), f)
			item = failedByRestart(t, s, item, parked)
			c.admitAfterRecovery()

			got, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "check", ExpectedVersion: item.Version, Kind: "reconcile", Reason: "Continue"})
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision != nil {
				t.Fatalf("the check left the decision: %+v", got.Decision)
			}
			if len(got.Rounds) != 0 || len(got.Grants) != 1 {
				t.Fatalf("the refused round was kept or a grant spent: rounds %+v grants %+v", got.Rounds, got.Grants)
			}
			done := tickUntil(t, c, s, item.ID, func(i FactoryItem) bool {
				last := i.Effects[len(i.Effects)-1]
				return last.Kind == "implement" && last.Status == "dispatched" && last.ID != "implement"
			})
			if done.Decision != nil || len(done.Rounds) != 1 || done.Rounds[0].Number != 1 {
				t.Fatalf("after the resume: decision %+v rounds %+v", done.Decision, done.Rounds)
			}
			// The implement runs off the tick, so the test waits on that turn
			// itself rather than on a count of effects: a worker still
			// recorded live is parked first, and one the journal already
			// parked resumes straight away, so how many effects precede the
			// turn is not fixed. Waiting for the turn is what lets the
			// adapter's record of it be the thing this test reads.
			kinds := f.awaitEffect(t, "implement")
			// The expected run is the whole sequence, so comparing it still
			// says whether the park happened before the resume.
			want := []string{"resume", "implement"}
			if !parked {
				want = []string{"park", "resume", "implement"}
			}
			if strings.Join(kinds, ",") != strings.Join(want, ",") {
				t.Fatalf("ran %v, want exactly %s", kinds, strings.Join(want, ","))
			}
		})
	}
}

// A refusal that names another agent, or an item whose worker has a runtime, is
// not this restart: its decision stands through the same check.
func TestFactoryCheckLeavesOtherWorkerFailuresAlone(t *testing.T) {
	f := &restartEffects{lost: map[string]bool{}}
	c, s, item := restartController(t, "implementer", "check-other", f)
	item = failedByRestart(t, s, item, false)
	item, err := s.Update(item.ID, "other-agent", item.Version, json.RawMessage(`{"other":true}`), func(dst *FactoryItem) error {
		other := factoryUnknownAgentText("someone-else")
		dst.Effects[len(dst.Effects)-1].Outcome.Error = other
		dst.Decision.Reason = other
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.lost["implementer"] = true
	c.admitAfterRecovery()
	got, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "check-other-cmd", ExpectedVersion: item.Version, Kind: "reconcile", Reason: "Continue"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" || effectKinds(got) != effectKinds(item) {
		t.Fatalf("the check settled another agent's refusal: %+v effects %s", got.Decision, effectKinds(got))
	}
}

// Start-up recovery settles the step a restart left prepared for a worker that no
// longer has a runtime, and raises no recovery question for a worker that was
// merely idle.
func TestFactoryRecoverSettlesAPreparedStepForARestartedWorker(t *testing.T) {
	f := &restartEffects{lost: map[string]bool{"implementer": true}, hold: make(chan struct{})}
	defer close(f.hold)
	c, s, item := restartController(t, "implementer", "recover-prepared", f)
	item, err := s.Update(item.ID, "prepared", item.Version, json.RawMessage(`{"prepared":true}`), func(dst *FactoryItem) error {
		factoryNext(dst, "implement", "implementer", 1, time.Now())
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(item.ID)
	if got.Decision != nil || got.State == "recovering" {
		t.Fatalf("recovery asked a person about an idle worker: state %s decision %+v", got.State, got.Decision)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Kind != "park" || last.Status != "prepared" || last.ResumeTo != "implement" {
		t.Fatalf("recovery left %s/%s (resumeTo %q), want a prepared park into implement", last.Kind, last.Status, last.ResumeTo)
	}
	if len(got.Rounds) != 0 {
		t.Fatalf("the prepared step's round was kept: %+v", got.Rounds)
	}
	done := tickUntil(t, c, s, item.ID, func(i FactoryItem) bool {
		last := i.Effects[len(i.Effects)-1]
		return last.Kind == "implement" && last.Status == "dispatched"
	})
	if ran := f.awaitKinds(t, 3); done.Decision != nil || strings.Join(ran, ",") != "park,resume,implement" {
		t.Fatalf("ran %v, decision %+v", ran, done.Decision)
	}
}

func TestFactoryRecoverRaisesNoQuestionForAnIdleRestartedWorker(t *testing.T) {
	f := &restartEffects{lost: map[string]bool{"implementer": true}}
	c, s, item := restartController(t, "implementer", "recover-idle", f)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(item.ID)
	if got.Decision != nil || got.State == "recovering" || len(got.Effects) != len(item.Effects) {
		t.Fatalf("recovery wrote for an idle worker: state %s decision %+v effects %s", got.State, got.Decision, effectKinds(got))
	}
}
