package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	publishRewindCheckoutHead = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	publishRewindDeliveryHead = "cccccccccccccccccccccccccccccccccccccccc"
	publishRewindTree         = "tttttttttttttttttttttttttttttttttttttttt"
)

// factoryPublishRewindJournal is a journal whose newest effect is the
// publication the implementer dispatched, so finishEffect settles a refusal and
// the derivation that follows derives the implementer's resume.
func factoryPublishRewindJournal(t *testing.T) (*FactoryStore, FactoryItem, FactoryEffect) {
	t.Helper()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1"}
	e := FactoryEffect{ID: "publish-1", Kind: "publish", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, ApprovalRevision: 1}
	item, err := s.Update(created.ID, "dispatch-publish", created.Version, json.RawMessage(`{"dispatch":"publish"}`), func(dst *FactoryItem) error {
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{worker}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: publishRewindCheckoutHead, BaseSHA: "base"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base", HeadSHA: publishRewindCheckoutHead, TreeSHA: publishRewindTree}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &worker}},
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1,
				Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, HeadSHA: publishRewindCheckoutHead, TreeSHA: publishRewindTree,
					Report: &FactoryReport{OperationID: "implement-1", Outcome: "complete"}}},
			e,
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return s, item, e
}

// TestPublishRewindRefusedResumesImplementer holds a refused publication to
// its own settlement: the outcome is a definite failure that records the two
// heads, the refusal is journalled, no person's decision is raised, and the
// derivation's next step is the implementer's resume.
func TestPublishRewindRefusedResumesImplementer(t *testing.T) {
	ctx := context.Background()
	s, item, e := factoryPublishRewindJournal(t)
	now := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	rewind := &factoryPublishRewindError{Head: publishRewindCheckoutHead, Remote: publishRewindDeliveryHead, Discard: "2 commits"}
	err := c.finishEffect(ctx, item, e, func(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true}, fmt.Errorf("%w: publish: %w", ErrFactoryUncertain, rewind)
	})
	if err != nil {
		t.Fatalf("the refused rewind was not settled: %v", err)
	}
	saved := currentItem(t, s, item.ID)
	last := saved.Effects[len(saved.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the refusal was not a confirmed failed outcome: %+v", last)
	}
	if last.FailureCode != factoryFailurePublishRewind {
		t.Fatalf("failure code = %q, want %q", last.FailureCode, factoryFailurePublishRewind)
	}
	if last.Outcome.PublishRewind == nil || last.Outcome.PublishRewind.Remote != rewind.Remote || last.Outcome.PublishRewind.Head != rewind.Head {
		t.Fatalf("the outcome did not record the two heads: %+v", last.Outcome.PublishRewind)
	}
	if saved.Decision != nil {
		t.Fatalf("the refused rewind asked a person to decide: %+v", saved.Decision)
	}
	if saved.State == "needs_input" {
		t.Fatalf("the refused rewind stopped the item for a person: %s", saved.State)
	}
	if factoryHistoryCount(saved, "publish_rewind_refused") != 1 {
		t.Fatalf("the refusal was not journalled: %+v", saved.History)
	}
	next, derived, err := AdvanceFactory(saved, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if derived == nil || derived.Kind != "resume" || derived.WorkerRole != "implementer" || derived.Worker == nil {
		t.Fatalf("the refused rewind derived %+v, want the implementer's resume", derived)
	}
	if derived.Worker.AgentID != "agent-1" {
		t.Fatalf("the resume names worker %q, want the implementer", derived.Worker.AgentID)
	}
	if next.Decision != nil {
		t.Fatalf("the derivation raised a decision: %+v", next.Decision)
	}
	if len(next.Rounds) != len(saved.Rounds) {
		t.Fatalf("the refused rewind spent a round: %d rounds, want %d", len(next.Rounds), len(saved.Rounds))
	}
}

// TestPublishRewindNotCountedForConvergence holds a refused rewind apart from
// the not-converging rule: the reviews have stopped falling, so another round
// would raise not_converging, and the refused rewind still derives the
// implementer's resume in the round the item already has instead.
func TestPublishRewindNotCountedForConvergence(t *testing.T) {
	ctx := context.Background()
	s, item, _ := factoryPublishRewindJournal(t)
	now := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	// Three reviews of this approval that each sent the work back with one
	// finding: the review counts are 1, 1, 1, which is not converging (design
	// C3).
	converging, err := s.Update(item.ID, "converging", item.Version, json.RawMessage(`{"converging":true}`), func(dst *FactoryItem) error {
		finding := ReviewFinding{Severity: "blocking", Title: "the test still fails", Path: "a.go", Line: 1, Body: "the test still fails"}
		dst.Rounds = nil
		for n := 1; n <= 3; n++ {
			finished := now.Add(-time.Duration(4-n) * time.Hour)
			r := FactoryRound{Number: n, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: publishRewindCheckoutHead, TreeSHA: publishRewindTree, FinishedAt: finished,
				Review: &FactoryReport{OperationID: fmt.Sprintf("review-%d", n), Outcome: "complete", Findings: []ReviewFinding{finding}}}
			if n == 3 {
				r.ImplementEffectID = "implement-1"
			}
			dst.Rounds = append(dst.Rounds, r)
		}
		dst.Effects[1].Round = 3
		dst.Effects[2].Round = 3
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	reviews := factoryApprovalReviews(converging)
	if !factoryReviewsNotConverging(reviews) {
		t.Fatalf("the fixture's reviews are not converging: %+v", reviews)
	}
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	rewind := &factoryPublishRewindError{Head: publishRewindCheckoutHead, Remote: publishRewindDeliveryHead, Discard: "2 commits"}
	dispatch := converging.Effects[len(converging.Effects)-1]
	if err := c.finishEffect(ctx, converging, dispatch, func(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
		return FactoryOutcome{EffectID: dispatch.ID, Confirmed: true}, fmt.Errorf("%w: publish: %w", ErrFactoryUncertain, rewind)
	}); err != nil {
		t.Fatalf("the refused rewind was not settled: %v", err)
	}
	saved := currentItem(t, s, item.ID)
	next, derived, err := AdvanceFactory(saved, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("the refused rewind raised %+v, want no not_converging decision", next.Decision)
	}
	if derived == nil || derived.Kind != "resume" || derived.WorkerRole != "implementer" {
		t.Fatalf("the refused rewind derived %+v, want the implementer's resume", derived)
	}
	if len(next.Rounds) != 3 {
		t.Fatalf("the refused rewind spent a round: %d rounds, want the three the journal held", len(next.Rounds))
	}
}

// factoryPublishRewindPromptItem is the item after a refused rewind was settled
// and the implementer's resume was dispatched: the refusal is the item's newest
// publication, and the resume effect stands after it. When synced is true the
// item also carries the checkout_synced event the bridge journals when it
// fast-forwards the checkout onto the adopted head.
func factoryPublishRewindPromptItem(synced bool) (FactoryItem, FactoryEffect) {
	now := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1"}
	i := loopItem()
	i.State = "repairing"
	i.Workers = []FactoryWorker{worker}
	i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: publishRewindDeliveryHead, BaseSHA: "base"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base", HeadSHA: publishRewindCheckoutHead, TreeSHA: publishRewindTree}}
	resume := FactoryEffect{ID: "implement-2", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1}
	i.Effects = []FactoryEffect{
		{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &worker}},
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, HeadSHA: publishRewindCheckoutHead, TreeSHA: publishRewindTree,
				Report: &FactoryReport{OperationID: "implement-1", Outcome: "complete"}}},
		{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", Worker: &worker, ApprovalRevision: 1,
			FailureCode: factoryFailurePublishRewind,
			Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, Error: "the publication would rewind the delivery branch",
				FailureCode:   factoryFailurePublishRewind,
				PublishRewind: &FactoryPublishRewind{Remote: publishRewindDeliveryHead, Head: publishRewindCheckoutHead}}},
		resume,
	}
	i.History = []FactoryEvent{{At: now, Kind: "publish_rewind_refused", EffectID: "publish-1", Message: "the publication would rewind the delivery branch"}}
	if synced {
		i.History = append(i.History, FactoryEvent{At: now.Add(time.Minute), Kind: "checkout_synced", EffectID: resume.ID, Message: "the checkout was fast-forwarded onto the adopted head"})
	}
	return i, resume
}

// TestPublishRewindPromptRetiredAfterCheckoutSynced pins the implementer's
// prompt after the bridge fast-forwards the checkout onto the adopted head: the
// checkout_synced event retires the refused rewind, so the prompt no longer
// tells the implementer to catch up a checkout that already stands on the head.
func TestPublishRewindPromptRetiredAfterCheckoutSynced(t *testing.T) {
	item, resume := factoryPublishRewindPromptItem(true)
	if factoryPublishRewindRefused(item) {
		t.Fatal("a refused rewind the checkout was synced past was still current")
	}
	if got := factoryPublishRewindSection(item, resume); got != "" {
		t.Fatalf("the synced implementer's prompt still names the refusal: %q", got)
	}
	prompt, err := buildFactoryPromptWithCheckout(item, resume, nil, nil, false, "", "", "", "", true, nil, "")
	if err != nil {
		t.Fatalf("building the synced implementer's prompt: %v", err)
	}
	if strings.Contains(prompt, "ahead of your checkout") {
		t.Fatalf("the synced implementer's prompt still tells it to catch up:\n%s", prompt)
	}

	// Without the sync the refusal is still current, and the prompt names both
	// heads once.
	item, resume = factoryPublishRewindPromptItem(false)
	if !factoryPublishRewindRefused(item) {
		t.Fatal("a refused rewind before any sync was retired")
	}
	prompt, err = buildFactoryPromptWithCheckout(item, resume, nil, nil, false, "", "", "", "", true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(prompt, "ahead of your checkout"); got != 1 {
		t.Fatalf("the implementer's prompt names the checkout behind the branch %d times, want once:\n%s", got, prompt)
	}
}

// TestPublishRewindPromptDedupedByLiveHeads pins the prompt when the bridge
// could not fast-forward the checkout (a dirty checkout or one with commits of
// its own): the worker's live read already names both heads, so the recorded
// refusal does not name the instruction a second time.
func TestPublishRewindPromptDedupedByLiveHeads(t *testing.T) {
	item, resume := factoryPublishRewindPromptItem(false)
	live := factoryCheckoutBehindSection(publishRewindDeliveryHead, publishRewindCheckoutHead, item.Branch)
	if got := factoryPublishRewindSection(item, resume); got != live {
		t.Fatalf("the recorded refusal = %q, want %q", got, live)
	}
	prompt, err := buildFactoryPromptWithCheckout(item, resume, nil, nil, false, "", live, "", "", true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(prompt, "ahead of your checkout"); got != 1 {
		t.Fatalf("the live heads and the recorded refusal rendered the instruction %d times, want once:\n%s", got, prompt)
	}
}

// TestRecordCheckoutSyncedJournalsTheSync pins the checkout_synced event the
// bridge journals when it fast-forwards the implementer's checkout before its
// turn: the event names the implement effect the sync ran in.
func TestRecordCheckoutSyncedJournalsTheSync(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1"}
	effect := FactoryEffect{ID: "implement-2", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1}
	item, err := s.Update(created.ID, "dispatch-implement", created.Version, json.RawMessage(`{"dispatch":"implement"}`), func(dst *FactoryItem) error {
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = []FactoryEffect{effect}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	w := &factoryWorkers{fleet: &Fleet{factory: c}}
	w.recordCheckoutSynced(item, effect, publishRewindDeliveryHead)
	saved := currentItem(t, s, item.ID)
	if factoryHistoryCount(saved, "checkout_synced") != 1 {
		t.Fatalf("the synced checkout was not journalled: %+v", saved.History)
	}
	ev := saved.History[0]
	if ev.Kind != "checkout_synced" || ev.EffectID != effect.ID {
		t.Fatalf("event = %+v, want checkout_synced for effect %q", ev, effect.ID)
	}
	if !strings.Contains(ev.Message, factorySeedShortSHA(publishRewindDeliveryHead)) {
		t.Fatalf("event message = %q, want it to name the adopted head", ev.Message)
	}
}
