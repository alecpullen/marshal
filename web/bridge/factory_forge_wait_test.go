package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

type forgeWaitTestEffects struct {
	mu          sync.Mutex
	observation FactoryObservation
	observeErr  error
	observes    int
	name        string
	host        factoryHost
}

func (f *forgeWaitTestEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.observes++
	return f.observation, f.observeErr
}

func (f *forgeWaitTestEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{EffectID: e.ID, Confirmed: true}, nil
}

func (f *forgeWaitTestEffects) ForgeName(FactoryItem) string { return f.name }

func (f *forgeWaitTestEffects) factoryHosts() map[string]factoryHost {
	if f.host == nil {
		return nil
	}
	return map[string]factoryHost{factoryHostLocal: f.host}
}

func (f *forgeWaitTestEffects) set(err error) {
	f.mu.Lock()
	f.observeErr = err
	f.mu.Unlock()
}

func (f *forgeWaitTestEffects) observed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.observes
}

func forgeWaitRateLimit(now time.Time) *forgeAPIError {
	return &forgeAPIError{
		statusCode:    http.StatusForbidden,
		message:       "API rate limit exceeded",
		rateRemaining: "0",
		rateReset:     strconv.FormatInt(now.Add(10*time.Minute).Unix(), 10),
	}
}

func forgeWaitItem(t *testing.T, s *FactoryStore, request string, mutate func(*FactoryItem)) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	i, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if mutate == nil {
		mutate = func(*FactoryItem) {}
	}
	saved, err := s.Update(i.ID, request+"-fixture", i.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.State = "checking"
		dst.Branch = "marshal/factory/" + request
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{{AgentID: "w-" + request, SessionID: "s", Role: "implementer", Parked: true}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		mutate(dst)
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestARateLimitDuringRecoveryRaisesNoQuestion(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*FactoryItem)
	}{
		{
			name:   "settled item",
			mutate: func(*FactoryItem) {},
		},
		{
			name: "dispatched review",
			mutate: func(dst *FactoryItem) {
				dst.State = "reviewing"
				dst.Effects = []FactoryEffect{{ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1}}
			},
		},
		{
			name: "live worker",
			mutate: func(dst *FactoryItem) {
				dst.State = "implementing"
				dst.Workers[0].Parked = false
				dst.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
					Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}}}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := newResilienceClock()
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			item := forgeWaitItem(t, s, "rate-limit-recovery", tc.mutate)
			effects := &forgeWaitTestEffects{name: "GitHub", observeErr: forgeWaitRateLimit(clock.now())}
			c := NewFactoryController(s, effects, clock.now)
			if err := c.Recover(context.Background()); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			got, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision != nil {
				t.Fatalf("a rate limit during recovery raised a question: %+v", got.Decision)
			}
			if !c.isForgeWaiting(item.ID) {
				t.Fatal("the item was not recorded as waiting on the forge")
			}
		})
	}
}

func TestRecoverStopsReadingOnceLimited(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for n := 0; n < 5; n++ {
		forgeWaitItem(t, s, fmtRequest("limited", n), nil)
	}
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: forgeWaitRateLimit(clock.now())}
	c := NewFactoryController(s, effects, clock.now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if got := effects.observed(); got != 1 {
		t.Fatalf("Recover read the forge %d times, want once", got)
	}
	if got := len(c.forgeWaitingIDs()); got != 5 {
		t.Fatalf("recorded %d waiting items, want 5", got)
	}
}

func fmtRequest(prefix string, n int) string {
	return prefix + "-" + strconv.Itoa(n)
}

func TestCheckAgainOnARunningStepRaisesNothing(t *testing.T) {
	cases := []struct {
		name  string
		kind  string
		state string
		old   bool
	}{
		{"review automated pass", "review", "reviewing", false},
		{"review turn", "review", "reviewing", true},
		{"implement turn", "implement", "implementing", false},
		{"implement old recovery", "implement", "implementing", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := newResilienceClock()
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			effectID := tc.kind + "-running"
			item := forgeWaitItem(t, s, "running", func(dst *FactoryItem) {
				dst.State = tc.state
				if tc.old {
					dst.State = "recovering"
					dst.Decision = &FactoryDecision{ID: "old-recovery", Kind: "recovery", Reason: "old recovery question"}
				}
				dst.Effects = []FactoryEffect{{ID: effectID, Kind: tc.kind, Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
			})
			effects := &forgeWaitTestEffects{name: "GitHub", observeErr: forgeWaitRateLimit(clock.now())}
			c := NewFactoryController(s, effects, clock.now)
			c.mu.Lock()
			c.execCancels[effectID] = func() {}
			c.mu.Unlock()
			got, err := c.Command(context.Background(), item.ID, FactoryCommand{Kind: "reconcile", RequestID: "check-running", ExpectedVersion: item.Version})
			if err != nil {
				t.Fatalf("Check again: %v", err)
			}
			if got.Decision != nil {
				t.Fatalf("Check again raised a question for a running step: %+v", got.Decision)
			}
			if got.State != tc.state && tc.old {
				t.Fatalf("state = %q, want the step's own %q", got.State, tc.state)
			}
			if effects.observed() != 0 {
				t.Fatalf("Check again read the forge %d times for a running step", effects.observed())
			}
		})
	}
}

func TestAWaitingItemIsReconciledWhenThePauseLifts(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := forgeWaitItem(t, s, "waiting", nil)
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: forgeWaitRateLimit(clock.now())}
	c := NewFactoryController(s, effects, clock.now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if !c.isForgeWaiting(item.ID) {
		t.Fatal("the item is not waiting after recovery")
	}
	api := &factoryAPI{store: s, controller: c}
	st, err := api.Status(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn != contract.FactoryWaitingForge {
		t.Fatalf("waitingOn = %q, want forge", st.WaitingOn)
	}
	until := clock.now().Add(10*time.Minute + time.Second)
	wantReason := "GitHub is limiting requests until " + until.UTC().Format(time.RFC3339) + ". Marshal checks again by itself after that."
	if st.WaitingReason != wantReason {
		t.Fatalf("waitingReason = %q, want %q", st.WaitingReason, wantReason)
	}

	effects.set(nil)
	clock.advance(10*time.Minute + 2*time.Second)
	if err := c.reconcileForgeWaiters(context.Background()); err != nil {
		t.Fatalf("reconcile waiters: %v", err)
	}
	if c.isForgeWaiting(item.ID) {
		t.Fatal("the item is still waiting after the pause lifted")
	}
	st, err = api.Status(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn == contract.FactoryWaitingForge {
		t.Fatalf("waitingOn is still forge after the pause lifted: %+v", st)
	}
}

// finishingTurnHost completes a collected turn with the outcome a completed
// implement turn carries.
type finishingTurnHost struct {
	*recordingFactoryHost
}

func (h *finishingTurnHost) CollectTurn(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{
		EffectID:  "op1",
		Confirmed: true,
		Report:    &FactoryReport{OperationID: "op1", Outcome: "complete", Summary: "finished"},
		HeadSHA:   "head",
		TreeSHA:   "tree",
	}, nil
}

func TestAFinishedTurnIsCollectedDuringARateLimit(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := factoryReq()
	req.RequestID = "collect-during-limit"
	created, err := s.Create(req, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "implementer", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
	item, err := s.Update(created.ID, "collect-shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{worker}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", StartedAt: clock.now()}}
		dst.Effects = []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, Worker: &dst.Workers[0],
			TurnID: "turn-1", PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
		}}
		return nil
	}, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	host := &finishingTurnHost{recordingFactoryHost: &recordingFactoryHost{}}
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: forgeWaitRateLimit(clock.now()), host: host}
	c := NewFactoryController(s, effects, clock.now)
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		var wait *factoryForgeWait
		if errors.As(err, &wait) {
			t.Fatalf("reconcile stopped for the rate limit instead of collecting the finished turn: %v", err)
		}
		t.Fatalf("reconcile: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		last := got.Effects[len(got.Effects)-1]
		if last.Status == "completed" {
			if got.Decision != nil {
				t.Fatalf("collecting the turn raised a question: %+v", got.Decision)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the finished turn was not collected during the rate limit: effect %+v", last)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAnOutageBecomesAQuestionOnlyAfterTheWindow(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := forgeWaitItem(t, s, "outage", nil)
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: &forgeAPIError{statusCode: http.StatusServiceUnavailable, message: "unavailable"}}
	c := NewFactoryController(s, effects, clock.now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	got, _ := s.Get(item.ID)
	if got.Decision != nil {
		t.Fatalf("a fresh outage raised a question: %+v", got.Decision)
	}
	if !c.isForgeWaiting(item.ID) {
		t.Fatal("the item is not waiting after a fresh outage")
	}
	clock.advance(5 * time.Minute)
	if err := c.reconcileForgeWaiters(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(item.ID)
	if got.Decision != nil {
		t.Fatalf("an outage shorter than the window raised a question: %+v", got.Decision)
	}
	clock.advance(6 * time.Minute)
	if err := c.reconcileForgeWaiters(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(item.ID)
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("an outage past the window did not raise a recovery question: %+v", got.Decision)
	}
	if c.isForgeWaiting(item.ID) {
		t.Fatal("the item is still marked waiting after it became a question")
	}
}

func TestAPermanentFailureStillAsksAtOnce(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := forgeWaitItem(t, s, "permanent", nil)
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: &forgeAPIError{statusCode: http.StatusUnauthorized, message: "Bad credentials"}}
	c := NewFactoryController(s, effects, clock.now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	got, _ := s.Get(item.ID)
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("a rejected credential did not raise a recovery question at once: %+v", got.Decision)
	}
	if c.isForgeWaiting(item.ID) {
		t.Fatal("a permanent failure was recorded as waiting on the forge")
	}
}

func TestCheckAgainReplaysAfterItSucceeded(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := forgeWaitItem(t, s, "check-replay", func(dst *FactoryItem) {
		dst.State = "recovering"
		dst.Decision = &FactoryDecision{ID: "old-decision", Kind: "recovery", Reason: "the old question"}
	})
	c := NewFactoryController(s, &forgeWaitTestEffects{name: "GitHub"}, clock.now)
	cmd := FactoryCommand{Kind: "reconcile", RequestID: "check-replay-command", ExpectedVersion: item.Version}
	first, err := c.Command(context.Background(), item.ID, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if first.Version == item.Version {
		t.Fatalf("the first Check again did not move the item: %+v", first)
	}
	replayed, err := c.Command(context.Background(), item.ID, cmd)
	if err != nil {
		t.Fatalf("a retried Check again was refused: %v", err)
	}
	if replayed.Version != first.Version {
		t.Fatalf("replayed version = %d, want the first call's %d", replayed.Version, first.Version)
	}
	a, _ := json.Marshal(replayed)
	b, _ := json.Marshal(first)
	if string(a) != string(b) {
		t.Fatalf("the replayed item differs from the one the first call produced:\n got %s\nwant %s", a, b)
	}
}

func TestCheckAgainDuringARateLimitSaysWhen(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := forgeWaitItem(t, s, "check-limited", func(dst *FactoryItem) {
		dst.State = "recovering"
		dst.Decision = &FactoryDecision{ID: "old-decision", Kind: "recovery", Reason: "the old question"}
	})
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: forgeWaitRateLimit(clock.now())}
	c := NewFactoryController(s, effects, clock.now)
	_, err = c.Command(context.Background(), item.ID, FactoryCommand{Kind: "reconcile", RequestID: "check-limited-command", ExpectedVersion: item.Version})
	if err == nil {
		t.Fatal("Check again during a rate limit succeeded")
	}
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("Check again error = %v, want a conflict (HTTP 409)", err)
	}
	until := clock.now().Add(10*time.Minute + time.Second)
	want := "GitHub is limiting requests until " + until.UTC().Format(time.RFC3339) + ". Marshal checks again by itself after that."
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to say %q", err.Error(), want)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != item.Version {
		t.Fatalf("item version = %d, want unchanged %d", got.Version, item.Version)
	}
	if got.Decision == nil || got.Decision.ID != "old-decision" || got.Decision.Reason != "the old question" {
		t.Fatalf("the decision changed during a rate-limited check: %+v", got.Decision)
	}
}
