package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// reviewerWaitingEffects records every effect kind/role executed by a
// controller tick and gates on review so a test can inspect the prompt and
// journal before the resumed review finishes.
type reviewerWaitingEffects struct {
	observation FactoryObservation
	mu          sync.Mutex
	seen        []FactoryEffect
	gate        *effectGate
	newReviewer FactoryWorker
}

func (f *reviewerWaitingEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.observation, nil
}

func (f *reviewerWaitingEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	f.seen = append(f.seen, e)
	gate := f.gate
	f.mu.Unlock()
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "spawn":
		w := f.newReviewer
		if w.AgentID == "" {
			w = FactoryWorker{AgentID: "reviewer-2", SessionID: "rev-session-2", Role: e.WorkerRole, SpawnEffectID: e.ID, ApprovalRevision: e.ApprovalRevision}
		} else {
			w.Role = e.WorkerRole
			w.SpawnEffectID = e.ID
			w.ApprovalRevision = e.ApprovalRevision
		}
		out.Worker = &w
	case "review":
		if gate != nil {
			gate.entered <- struct{}{}
			<-gate.release
		}
		out.Report = &FactoryReport{
			OperationID:      e.ID,
			Outcome:          "complete",
			Summary:          "reviewed cleanly",
			BaseSHA:          e.ExpectedBase,
			HeadSHA:          e.ExpectedHead,
			InputsAccessible: true,
			Findings:         []ReviewFinding{},
		}
		out.HeadSHA, out.TreeSHA, out.BaseSHA = e.ExpectedHead, "tree", e.ExpectedBase
	}
	return out, nil
}

func (f *reviewerWaitingEffects) summary() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.seen))
	for _, e := range f.seen {
		out = append(out, e.Kind+":"+e.WorkerRole)
	}
	return out
}

// waitingReviewerItem creates a stored factory item whose implementer is parked
// and whose live reviewer has just finished a review effect (either needs_input
// or worker_failed/invalid_result), raising a decision for the person.
func waitingReviewerItem(t *testing.T, s *FactoryStore, name string, mutate func(*FactoryItem, FactoryWorker)) FactoryItem {
	t.Helper()
	now := time.Now().UTC()
	req := factoryReq()
	req.RequestID = name
	req.Config.TargetBranch = "main"
	req.Config.NoRequiredCIAcknowledged = true
	req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/reviewer-1"}`)
	req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/implementer-1"}`)
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	impl := FactoryWorker{AgentID: "implementer-1", SessionID: "impl-session-1", Role: "implementer", SpawnEffectID: "spawn-impl", ApprovalRevision: 1, Parked: true}
	rev := FactoryWorker{AgentID: "reviewer-1", SessionID: "rev-session-1", Role: "reviewer", SpawnEffectID: "spawn-rev", ApprovalRevision: 1, Parked: false}
	item, err := s.Update(created.ID, name+"-shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{
			Revision:   1,
			Plan:       req.Plan,
			Spec:       req.Spec,
			PlanHash:   FactoryPlanHash(req.Plan, req.Spec),
			Config:     req.Config,
			ApprovedAt: now,
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base-sha"
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "pr-node-1", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-sha", BaseSHA: "base-sha"}}
		dst.Workers = []FactoryWorker{impl, rev}
		dst.Rounds = []FactoryRound{{
			Number:            1,
			ApprovalRevision:  1,
			ImplementEffectID: "implement-1",
			BaseSHA:           "base-sha",
			HeadSHA:           "head-sha",
			TreeSHA:           "tree-sha",
			CI:                &FactoryCI{HeadSHA: "head-sha", Complete: true},
		}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-impl", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &impl},
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &impl},
			{ID: "park-impl", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &impl},
			{ID: "spawn-rev", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Worker: &rev},
		}
		mutate(dst, rev)
		return nil
	}, now)
	if err != nil {
		t.Fatalf("shape %s: %v", name, err)
	}
	return item
}

func TestFactoryReviewerNeedsInputParksAndResumesIntoReviewWithAnswer(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	report, err := ParseFactoryReport(
		"```json\n{\"operationId\":\"review-1\",\"outcome\":\"complete\",\"summary\":\"could not read design\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":false,\"reason\":\"docs/design.md is missing\",\"findings\":[]}\n```",
		"review-1", "reviewer", "base-sha", "head-sha",
	)
	if err != nil {
		t.Fatal(err)
	}

	item := waitingReviewerItem(t, s, "rev-needs-input", func(dst *FactoryItem, rev FactoryWorker) {
		dst.State = "reviewing"
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
			ApprovalRevision: 1, Worker: &rev, ExpectedBase: "base-sha", ExpectedHead: "head-sha",
		})
	})
	completed, err := CompleteFactoryEffect(item, "review-1", FactoryOutcome{EffectID: "review-1", Confirmed: true, Report: &report}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	item, err = s.Update(item.ID, "complete-review", item.Version, json.RawMessage(`{"complete":true}`), func(dst *FactoryItem) error {
		*dst = completed
		dst.Version = item.Version
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if item.Decision == nil || item.Decision.Kind != "question" {
		t.Fatalf("decision = %+v, want question", item.Decision)
	}

	pr := item.PRs[0]
	ci := FactoryCI{HeadSHA: "head-sha", Complete: true}
	gate := newEffectGate()
	defer close(gate.release)
	fx := &reviewerWaitingEffects{
		observation: FactoryObservation{BaseSHA: "base-sha", PR: &pr, CI: &ci, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
		gate:        gate,
	}
	c := NewFactoryController(s, fx, time.Now)
	c.admitAfterRecovery()

	// Tick 1: parkWaiting parks the reviewer and records ResumeTo: "review".
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	parked, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := factoryLastEffect(parked)
	if last == nil || last.Kind != "park" || last.WorkerRole != "reviewer" || last.ResumeTo != "review" {
		t.Fatalf("last effect = %+v, want reviewer park with ResumeTo=review", last)
	}
	if w := factoryWorker(parked, "reviewer"); w == nil || !w.Parked {
		t.Fatalf("reviewer worker was not parked: %+v", w)
	}

	// User answers the reviewer's question.
	answered, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "answer-1", ExpectedVersion: parked.Version, Kind: "answer",
		DecisionID: parked.Decision.ID, Answer: "review against the approved plan alone",
	})
	if err != nil {
		t.Fatalf("answer failed: %v", err)
	}
	if answered.Decision != nil {
		t.Fatalf("answer did not clear decision: %+v", answered.Decision)
	}

	// Tick 2 resumes the parked reviewer; Tick 3 runs the review (not implement!).
	for pass := 0; pass < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	gate.awaitEntered(t, 1, "the review the answer resumed")

	if got, want := strings.Join(fx.summary(), ","), "park:reviewer,resume:reviewer,review:reviewer"; got != want {
		t.Fatalf("executed steps = %s, want %s", got, want)
	}
	resumed, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(resumed.Rounds) != 1 {
		t.Fatalf("rounds = %d, want 1 (must not open a new implement round)", len(resumed.Rounds))
	}
	revEffect := factoryLastEffect(resumed)
	if revEffect == nil || revEffect.Kind != "review" || revEffect.WorkerRole != "reviewer" {
		t.Fatalf("last effect = %+v, want review on reviewer", revEffect)
	}
	if revEffect.ExpectedBase != "base-sha" || revEffect.ExpectedHead != "head-sha" {
		t.Fatalf("review expectations = (%q, %q), want (base-sha, head-sha)", revEffect.ExpectedBase, revEffect.ExpectedHead)
	}
	prompt, err := BuildFactoryPrompt(resumed, *revEffect)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"You asked: " + report.Question,
		"The person answered: review against the approved plan alone",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("resumed reviewer prompt lacks %q:\n%s", want, prompt)
		}
	}
}

func TestFactoryReviewerWorkerFailedParksAndResumesIntoReview(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome FactoryOutcome
		wantDec string
	}{
		{
			name:    "rejected report error",
			outcome: FactoryOutcome{EffectID: "review-1", Confirmed: true, Error: ErrFactoryInvalidResult.Error() + ": factory: missing final JSON report"},
			wantDec: "worker_failed",
		},
		{
			name:    "non-complete report outcome",
			outcome: FactoryOutcome{EffectID: "review-1", Confirmed: true, Report: &FactoryReport{OperationID: "review-1", Outcome: "bogus"}},
			wantDec: "invalid_result",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()

			item := waitingReviewerItem(t, s, "rev-failed", func(dst *FactoryItem, rev FactoryWorker) {
				dst.State = "reviewing"
				dst.Effects = append(dst.Effects, FactoryEffect{
					ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
					ApprovalRevision: 1, Worker: &rev, ExpectedBase: "base-sha", ExpectedHead: "head-sha",
				})
			})
			completed, err := CompleteFactoryEffect(item, "review-1", tc.outcome, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			item, err = s.Update(item.ID, "complete-fail", item.Version, json.RawMessage(`{"complete":true}`), func(dst *FactoryItem) error {
				*dst = completed
				dst.Version = item.Version
				return nil
			}, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			if item.Decision == nil || item.Decision.Kind != tc.wantDec {
				t.Fatalf("decision = %+v, want %s", item.Decision, tc.wantDec)
			}

			pr := item.PRs[0]
			ci := FactoryCI{HeadSHA: "head-sha", Complete: true}
			gate := newEffectGate()
			defer close(gate.release)
			fx := &reviewerWaitingEffects{
				observation: FactoryObservation{BaseSHA: "base-sha", PR: &pr, CI: &ci, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
				gate:        gate,
			}
			c := NewFactoryController(s, fx, time.Now)
			c.admitAfterRecovery()

			if err := c.tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			parked, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if last := factoryLastEffect(parked); last == nil || last.Kind != "park" || last.WorkerRole != "reviewer" || last.ResumeTo != "review" {
				t.Fatalf("last effect = %+v, want reviewer park with ResumeTo=review", last)
			}

			// One-click retry (AdditionalRounds: 0) is admitted because next step is not implement.
			retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
				RequestID: "retry-1", ExpectedVersion: parked.Version, Kind: "retry",
				DecisionID: parked.Decision.ID, Reason: "retry review", AdditionalRounds: 0,
			})
			if err != nil {
				t.Fatalf("retry failed: %v", err)
			}
			if retried.Decision != nil {
				t.Fatalf("retry did not clear decision: %+v", retried.Decision)
			}

			for pass := 0; pass < 2; pass++ {
				if err := c.tick(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			gate.awaitEntered(t, 1, "the retried review")

			if got, want := strings.Join(fx.summary(), ","), "park:reviewer,resume:reviewer,review:reviewer"; got != want {
				t.Fatalf("executed steps = %s, want %s", got, want)
			}
			resumed, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(resumed.Rounds) != 1 {
				t.Fatalf("rounds = %d, want 1 (must not open a new implement round)", len(resumed.Rounds))
			}
			if last := factoryLastEffect(resumed); last == nil || last.Kind != "review" || last.WorkerRole != "reviewer" || last.ExpectedHead != "head-sha" || last.ExpectedBase != "base-sha" {
				t.Fatalf("last effect = %+v, want review on reviewer", last)
			}
		})
	}
}

func TestFactoryReviewerRetryWithChangedRouteSpawnsFreshReviewer(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	item := waitingReviewerItem(t, s, "rev-route-change", func(dst *FactoryItem, rev FactoryWorker) {
		dst.State = "reviewing"
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer",
			ApprovalRevision: 1, Worker: &rev, ExpectedBase: "base-sha", ExpectedHead: "head-sha",
			Outcome: &FactoryOutcome{EffectID: "review-1", Confirmed: true, Error: "worker turn ended with \"max_tokens\""},
		})
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "worker_failed", Reason: "worker turn ended with \"max_tokens\"", CreatedAt: time.Now().UTC()}
	})

	pr := item.PRs[0]
	ci := FactoryCI{HeadSHA: "head-sha", Complete: true}
	gate := newEffectGate()
	defer close(gate.release)
	fx := &reviewerWaitingEffects{
		observation: FactoryObservation{BaseSHA: "base-sha", PR: &pr, CI: &ci, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
		gate:        gate,
	}
	c := NewFactoryController(s, fx, time.Now)
	c.admitAfterRecovery()

	// Park the failed reviewer first.
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	parked, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := factoryLastEffect(parked); last == nil || last.Kind != "park" || last.ResumeTo != "review" {
		t.Fatalf("park effect = %+v", last)
	}

	// Retry with a different reviewer route -> advances ApprovalRevision to 2.
	retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "retry-route", ExpectedVersion: parked.Version, Kind: "retry",
		DecisionID: parked.Decision.ID, Reason: "switch reviewer model",
		ReviewerRouting: json.RawMessage(`{"model":"test/reviewer-2"}`),
	})
	if err != nil {
		t.Fatalf("retry with reviewer route change failed: %v", err)
	}
	if len(retried.Approvals) != 2 || retried.Approvals[1].Revision != 2 {
		t.Fatalf("approvals = %+v, want revision 2", retried.Approvals)
	}

	// Tick 1: spawns fresh reviewer (does NOT resume old parked reviewer).
	// Tick 2: runs review on the fresh reviewer.
	for pass := 0; pass < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	gate.awaitEntered(t, 1, "the fresh reviewer's review")

	if got, want := strings.Join(fx.summary(), ","), "park:reviewer,spawn:reviewer,review:reviewer"; got != want {
		t.Fatalf("executed steps = %s, want %s", got, want)
	}
	fresh, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh.Rounds) != 1 {
		t.Fatalf("rounds = %d, want 1", len(fresh.Rounds))
	}
	if last := factoryLastEffect(fresh); last == nil || last.Kind != "review" || last.WorkerRole != "reviewer" || last.ApprovalRevision != 2 || last.Worker == nil || last.Worker.AgentID != "reviewer-2" {
		t.Fatalf("last effect = %+v, want review on reviewer-2 under revision 2", last)
	}
}

func TestFactoryReviewerResumeIgnoresEarlierImplementerRouteChange(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	rev := FactoryWorker{AgentID: "reviewer-1", Role: "reviewer", ApprovalRevision: 2, Parked: false}
	i.Workers = []FactoryWorker{rev}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 2, BaseSHA: "base", HeadSHA: "head"}}
	a1 := factoryCopy(i.Approvals[0])
	a1.Revision = 1
	a1.Config.ImplementerRouting = json.RawMessage(`{"model":"test/impl-1"}`)
	a1.Config.ReviewerRouting = json.RawMessage(`{"model":"test/rev-1"}`)
	a2 := factoryCopy(a1)
	a2.Revision = 2
	a2.Config.ImplementerRouting = json.RawMessage(`{"model":"test/impl-2"}`)
	i.Approvals = []FactoryApproval{a1, a2}
	i.State = "repairing"
	i.Effects = []FactoryEffect{
		{ID: "park-rev", Kind: "park", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 2, Worker: &rev, ResumeTo: "review"},
		{ID: "resume-rev", Kind: "resume", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Worker: &rev},
	}

	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "review" || e.WorkerRole != "reviewer" {
		t.Fatalf("effect = %+v, want review on reviewer", e)
	}
}

func TestFactoryCompletedReviewStillParksReviewer(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name     string
		findings []ReviewFinding
		wantNext string
	}{
		{name: "clean", findings: []ReviewFinding{}, wantNext: "set_ready"},
		{name: "with findings", findings: []ReviewFinding{{Title: "fix bug", Severity: "should-fix"}}, wantNext: "resume"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := loopItem()
			i.State = "reviewing"
			i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
			rev := FactoryWorker{AgentID: "reviewer-1", Role: "reviewer", ApprovalRevision: 1}
			impl := FactoryWorker{AgentID: "impl-1", Role: "implementer", ApprovalRevision: 1, Parked: true}
			i.Workers = []FactoryWorker{impl, rev}
			i.Rounds = []FactoryRound{{
				Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
				CI:     &FactoryCI{HeadSHA: "head", Complete: true},
				Review: &FactoryReport{OperationID: "review-1", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: tc.findings},
			}}
			i.Effects = []FactoryEffect{{
				ID: "review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Worker: &rev,
				Outcome: &FactoryOutcome{EffectID: "review-1", Confirmed: true, Report: i.Rounds[0].Review},
			}}

			p := i.PRs[0]
			ci := FactoryCI{HeadSHA: "head", Complete: true}
			obs := FactoryObservation{PR: &p, CI: &ci}

			next, park, err := AdvanceFactory(i, obs, now)
			if err != nil || park == nil || park.Kind != "park" || park.WorkerRole != "reviewer" {
				t.Fatalf("after completed review: effect=%+v err=%v", park, err)
			}
			parked, err := CompleteFactoryEffect(next, park.ID, FactoryOutcome{EffectID: park.ID, Confirmed: true}, now)
			if err != nil {
				t.Fatal(err)
			}
			_, afterPark, err := AdvanceFactory(parked, obs, now)
			if err != nil || afterPark == nil || afterPark.Kind != tc.wantNext {
				t.Fatalf("after reviewer park: effect=%+v err=%v, want %s", afterPark, err, tc.wantNext)
			}
		})
	}
}
