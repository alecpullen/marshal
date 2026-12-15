package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// pendingConsentItem is a running reviewer whose approval froze its children's
// model, ready for the factory's consent pass. The approval is written once, as
// the record allows: a later rewrite of its history is refused.
func pendingConsentItem(t *testing.T, subagents FactorySubagentSettings, routing string) (*FactoryController, *FactoryStore, FactoryItem) {
	t.Helper()
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	req := factoryReq()
	req.RequestID, req.Title = "reviewer-consent", "reviewer-consent"
	req.Config.TargetBranch = "main"
	req.Config.ReviewerRouting = json.RawMessage(routing)
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "agent-reviewer", SessionID: "session-reviewer-consent", Role: "reviewer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec),
			Config: req.Config, ReviewerSubagents: subagents, ApprovedAt: now,
		}}
		dst.Workers = []FactoryWorker{w}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, Worker: &w, CreatedAt: now},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c.admitAfterRecovery()
	return c, s, item
}

// TestFactoryRefusesAChildOnAnotherModel: a factory worker's children run on the
// model its approval allows, so a subagent model-cost consent for any other
// model is refused by the factory within one pass, with the allowed model named,
// instead of parking the item on a person (design D7).
func TestFactoryRefusesAChildOnAnotherModel(t *testing.T) {
	c, s, item := pendingConsentItem(t, FactorySubagentSettings{Enabled: true, Model: "glm-5.3-flash", Concurrency: 1}, `{"model":"glm-5.3"}`)
	pending := FactoryWorkerRequest{
		Kind: contract.PendingApproval, SessionID: item.Workers[0].SessionID, RequestID: "consent-1",
		Tool: "agent.run", Risk: "model-cost-consent",
		Reason: "Subagent will use glm-5.4 @ ollama-cloud (different model/provider/cost than parent glm-5.3 @ ollama-cloud). Approve?",
	}
	var refused int
	c.SetWorkerRequest(func(agentID string) (FactoryWorkerRequest, bool) {
		if agentID != "agent-reviewer" || pending.RequestID == "" {
			return FactoryWorkerRequest{}, false
		}
		return pending, true
	}, func(sessionID, requestID string) error {
		refused++
		pending = FactoryWorkerRequest{}
		return nil
	})

	if err := c.refuseWorkerRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if refused != 1 {
		t.Fatalf("the consent was answered %d times, want once", refused)
	}
	saved := getItem(t, s, item.ID)
	var found *FactoryEvent
	for n, e := range saved.History {
		if e.Kind == "worker_model_refused" {
			found = &saved.History[n]
		}
	}
	if found == nil {
		t.Fatalf("no worker_model_refused event: %+v", saved.History)
	}
	if !strings.Contains(found.Message, "glm-5.3-flash") {
		t.Fatalf("the refusal does not name the model the approval allows: %q", found.Message)
	}
}

// TestFactoryWorkerChildModelIsTheWorkersOwnRoute: an approval that names no
// child model leaves the children on the worker's own route, which is the model
// a refusal names (design D7).
func TestFactoryWorkerChildModelIsTheWorkersOwnRoute(t *testing.T) {
	_, _, item := pendingConsentItem(t, FactorySubagentSettings{Enabled: true, Concurrency: 1}, `{"model":"p/rev"}`)
	if got := factoryWorkerChildModel(item, item.Workers[0]); got != "p/rev" {
		t.Fatalf("child model = %q, want the worker's own route p/rev", got)
	}
	item.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: true, Model: "p/child", Concurrency: 1}
	if got := factoryWorkerChildModel(item, item.Workers[0]); got != "p/child" {
		t.Fatalf("child model = %q, want the approval's own model p/child", got)
	}
	item.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 1}
	item.Approvals[0].Config.ReviewerRouting = nil
	if got := factoryWorkerChildModel(item, item.Workers[0]); got != "" {
		t.Fatalf("child model = %q, want none named", got)
	}
}

// TestFactoryDelegationNamesTheChildModel: a worker is told which model its
// children run on, so it does not ask for another (design D7).
func TestFactoryDelegationNamesTheChildModel(t *testing.T) {
	i := loopItem()
	i.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: true, Model: "glm-5.3-flash", Concurrency: 1}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1"}}
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Your children run on glm-5.3-flash.",
		"A child on another model is refused by the factory, so do not ask for one.",
	} {
		if !strings.Contains(review, want) {
			t.Fatalf("the reviewer's delegation does not say %q: %s", want, review)
		}
	}
	// An approval that names no model leaves the children on the worker's own
	// route, and the section says the rule that follows from it.
	i.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 1}
	impl := loopItem()
	impl.Approvals[0].ImplementerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 1}
	implement, err := BuildFactoryPrompt(impl, *factoryNext(&impl, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(implement, "Your children run on the model this session runs on.") {
		t.Fatalf("the implementer's delegation names no model: %s", implement)
	}
	// A worker whose snapshot disables subagents is told nothing about them.
	plain := loopItem()
	prompt, err := BuildFactoryPrompt(plain, *factoryNext(&plain, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "Your children run on") {
		t.Fatalf("a worker with no subagents was told about its children: %s", prompt)
	}
}
