package bridge

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// Two waits the queue used to leave unnamed: an item the scheduler holds back
// for a paused model provider, and an item whose worker agent is parked on a
// request only a person answers. Both looked like running work.

func openVisibilityStore(t *testing.T) *FactoryStore {
	t.Helper()
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
		t.Fatal(err)
	}
	return s
}

func queueEntryOfItem(t *testing.T, c *FactoryController, id string) FactoryQueueEntry {
	t.Helper()
	for _, entry := range c.Queue().Items {
		if entry.ItemID == id {
			return entry
		}
	}
	t.Fatalf("item %s is not in the queue", id)
	return FactoryQueueEntry{}
}

// runningReviewer is an item whose reviewer turn is dispatched on a live
// worker: it holds the lane and, unless something says otherwise, is running.
func runningReviewer(t *testing.T, s *FactoryStore, request, agentID string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = request, request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: agentID, SessionID: "session-" + request, Role: "reviewer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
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
	return item
}

// TestQueueNamesAProviderWait: an item held back for a paused provider says
// `provider`, which provider and until when — not lane, and not nothing — and
// it says nothing once the pause has lifted.
func TestQueueNamesAProviderWait(t *testing.T) {
	s := openVisibilityStore(t)
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, nil, clock.now)
	limited := limitedItem(t, s, "limited", clock.now())
	c.admitAfterRecovery()

	if got := queueEntryOfItem(t, c, limited.ID); got.Waiting == "provider" || got.Provider != "" || got.Until != nil {
		t.Fatalf("an item whose provider is not paused is reported as waiting on it: %+v", got)
	}

	until := c.pauseProvider(limited.ID, factoryProviderLimitOf(&childError{Code: -32000, Message: strixLimitMessage}))
	got := queueEntryOfItem(t, c, limited.ID)
	if got.Waiting != contract.FactoryWaitingProvider || got.Provider != "ollama-cloud" {
		t.Fatalf("a paused provider's item is %+v, want waiting provider on ollama-cloud", got)
	}
	if got.Until == nil || !got.Until.Equal(until) {
		t.Fatalf("until = %v, want the pause's %s", got.Until, until)
	}
	if got.Ask != nil || len(got.On) != 0 {
		t.Fatalf("a provider wait carries a person's ask or items: %+v", got)
	}

	item := getItem(t, s, limited.ID)
	if on, _ := c.factoryWaitingOn(item, clock.now()); on != contract.FactoryWaitingProvider {
		t.Fatalf("waitingOn = %q, want provider", on)
	}

	clock.advance(factoryProviderPauseMin + time.Second)
	if got := queueEntryOfItem(t, c, limited.ID); got.Waiting == "provider" || got.Provider != "" || got.Until != nil {
		t.Fatalf("the pause lifted and the queue still says %+v", got)
	}
}

// TestQueueDoesNotCallAParkProviderWait: a prepared park runs whatever the
// provider's state, so the item is not waiting on the provider yet.
func TestQueueDoesNotCallAParkProviderWait(t *testing.T) {
	s := openVisibilityStore(t)
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, nil, clock.now)
	limited := limitedItem(t, s, "parking", clock.now())
	c.pauseProvider(limited.ID, factoryProviderLimitOf(&childError{Code: -32000, Message: strixLimitMessage}))
	if _, err := s.Update(limited.ID, "park", limited.Version, json.RawMessage(`{"park":true}`), func(dst *FactoryItem) error {
		dst.Effects[len(dst.Effects)-1].Kind = "park"
		return nil
	}, clock.now()); err != nil {
		t.Fatal(err)
	}
	c.admitAfterRecovery()
	if got := queueEntryOfItem(t, c, limited.ID); got.Waiting == "provider" {
		t.Fatalf("a prepared park is reported as waiting on the provider: %+v", got)
	}
}

// TestQueueNamesAWorkerAskedForAPerson: a reviewer parked on the subagent
// model-cost consent holds its lane and its effect stays dispatched, and the
// queue used to say nothing. It now says `person`, what is asked and which
// agent holds the request; and it stops saying so once the request is answered.
func TestQueueNamesAWorkerAskedForAPerson(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer", "agent-reviewer", now)
	c.admitAfterRecovery()

	if got := queueEntryOfItem(t, c, item.ID); got.Waiting != "" || got.Ask != nil || !got.Lane {
		t.Fatalf("a running reviewer with nothing pending is %+v, want a lane and no wait", got)
	}

	asked := now.Add(-10 * time.Hour)
	pending := true
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-reviewer" || !pending {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{Kind: contract.PendingApproval, RequestID: "subagent-model-consent", Text: "Subagent will use glm-5.3-flash @ ollama-cloud. Approve?", Since: asked}, true
	})

	got := queueEntryOfItem(t, c, item.ID)
	if got.Waiting != "person" || !got.Lane {
		t.Fatalf("an item whose reviewer asks for a person is %+v, want person, still on its lane", got)
	}
	if got.Ask == nil || got.Ask.AgentID != "agent-reviewer" || got.Ask.Role != "reviewer" ||
		got.Ask.RequestID != "subagent-model-consent" || !strings.Contains(got.Ask.Text, "glm-5.3-flash") {
		t.Fatalf("the ask does not say what is asked and who holds it: %+v", got.Ask)
	}
	on, since := c.factoryWaitingOn(getItem(t, s, item.ID), now)
	if on != contract.FactoryWaitingPerson || !since.Equal(asked) {
		t.Fatalf("waitingOn = %q since %s, want person since %s", on, since, asked)
	}

	pending = false
	if got := queueEntryOfItem(t, c, item.ID); got.Waiting != "" || got.Ask != nil {
		t.Fatalf("the request was answered and the queue still says %+v", got)
	}
}

// TestFleetReadsAWorkerAgentsPendingRequest drives the real read: an agent in
// the fleet parked on an approval, as the registry holds it, is what the
// factory's queue reports for the item whose worker it is.
func TestFleetReadsAWorkerAgentsPendingRequest(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "reviewer", Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatal(err)
	}

	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	f.SetFactoryController(c)
	item := runningReviewer(t, s, "fleet-reviewer", id, now)
	c.admitAfterRecovery()

	if got := queueEntryOfItem(t, c, item.ID); got.Waiting != "" {
		t.Fatalf("nothing is pending and the queue says %+v", got)
	}

	rt.reg.permMu.Lock()
	rt.reg.permissions[requestKey{rt.sessionID, "subagent-model-consent"}] = make(chan Decision, 1)
	rt.reg.permMu.Unlock()
	rt.reg.emitEvent(rt.sessionID, map[string]any{
		"type":       "permission_request",
		"toolCallId": "subagent-model-consent",
		"params": json.RawMessage(`{"sessionId":"` + rt.sessionID + `","toolCallId":"subagent-model-consent","toolName":"agent.run",` +
			`"risk":"model-cost-consent","reason":"Subagent will use glm-5.3-flash @ ollama-cloud (different model/provider/cost than parent glm-5.4 @ ollama-cloud). Approve?"}`),
	})

	got := queueEntryOfItem(t, c, item.ID)
	if got.Waiting != "person" || got.Ask == nil {
		t.Fatalf("a worker parked on an approval is %+v, want a person wait with the ask", got)
	}
	if got.Ask.AgentID != id || got.Ask.Kind != contract.PendingApproval || got.Ask.RequestID != "subagent-model-consent" {
		t.Fatalf("the ask names the wrong request: %+v", got.Ask)
	}
	if !strings.HasPrefix(got.Ask.Text, "Subagent will use glm-5.3-flash") || got.Ask.Since.IsZero() {
		t.Fatalf("the ask lost its words or its time: %+v", got.Ask)
	}
}

// TestMCPQueueCarriesWhatTheQueueSays: factory_queue is the served queue read
// again, so the provider and the person's ask a wait carries reach an MCP
// client as the HTTP queue serves them.
func TestMCPQueueCarriesWhatTheQueueSays(t *testing.T) {
	until := time.Date(2026, 12, 14, 1, 10, 0, 0, time.UTC)
	ask := &FactoryWorkerAsk{AgentID: "agent-r", Role: "reviewer", Kind: contract.PendingApproval, RequestID: "subagent-model-consent", Text: "Approve?", Since: until.Add(-time.Hour)}
	s := &Server{}
	for name, entry := range map[string]FactoryQueueEntry{
		"provider": {ItemID: "a", Waiting: "provider", Provider: "ollama-cloud", Until: &until},
		"person":   {ItemID: "b", Waiting: "person", Lane: true, Ask: ask},
	} {
		served, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		viewed, err := json.Marshal(s.factoryToolQueueItem(entry, FactoryItem{ID: entry.ItemID}))
		if err != nil {
			t.Fatal(err)
		}
		var want, got map[string]any
		_ = json.Unmarshal(served, &want)
		_ = json.Unmarshal(viewed, &got)
		for key, value := range want {
			if key == "itemId" {
				continue
			}
			if gotValue, ok := got[key]; !ok || !reflectDeepJSONEqual(gotValue, value) {
				t.Fatalf("%s: factory_queue reports %s = %v, the served queue says %v", name, key, gotValue, value)
			}
		}
	}
}

func reflectDeepJSONEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// TestStatusCarriesTheWorkersRequest: the item's derived status is what an item
// page reads, so the request a worker is parked on travels with it — what it
// asks, which agent and role hold it, and the session and id an answer names —
// and it is gone from the next read once the request is answered.
func TestStatusCarriesTheWorkersRequest(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer", "agent-reviewer", now)
	c.admitAfterRecovery()
	api := &factoryAPI{store: s, controller: c}

	if got := api.Statuses(t.Context()).Statuses[item.ID].Asks; len(got) != 0 {
		t.Fatalf("nothing is pending and the status carries %+v", got)
	}

	pending := true
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-reviewer" || !pending {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{
			Kind:      contract.PendingApproval,
			SessionID: "session-reviewer",
			RequestID: "subagent-model-consent",
			Text:      "Subagent will use glm-5.3-flash @ ollama-cloud. Approve?",
			Since:     now.Add(-time.Hour),
		}, true
	})

	got := api.Statuses(t.Context()).Statuses[item.ID]
	if got.WaitingOn != contract.FactoryWaitingPerson || len(got.Asks) != 1 {
		t.Fatalf("an item whose reviewer asks is %+v, want a person wait carrying the ask", got)
	}
	ask := got.Asks[0]
	if ask.AgentID != "agent-reviewer" || ask.Role != "reviewer" ||
		ask.SessionID != "session-reviewer" || ask.RequestID != "subagent-model-consent" ||
		ask.Kind != contract.PendingApproval {
		t.Fatalf("the status's ask does not identify the request: %+v", ask)
	}
	if !strings.Contains(ask.Text, "glm-5.3-flash") {
		t.Fatalf("the ask lost what it asks: %q", ask.Text)
	}

	pending = false
	if got := api.Statuses(t.Context()).Statuses[item.ID]; len(got.Asks) != 0 {
		t.Fatalf("the request was answered and the status still carries %+v", got.Asks)
	}
}

// TestStatusCarriesEveryParkedWorkerNewestFirst: an implementer and a reviewer
// can both be live on one item and both be parked, so the status carries a
// request for each, newest worker first, and leaves out a worker that is parked
// or retired and therefore holds no runtime.
func TestStatusCarriesEveryParkedWorkerNewestFirst(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	pending := map[string]FactoryWorkerAsk{
		"agent-implementer": {Kind: contract.PendingQuestion, SessionID: "session-implementer", RequestID: "q-1", Text: "Which branch?"},
		"agent-reviewer":    {Kind: contract.PendingApproval, SessionID: "session-reviewer", RequestID: "tc-9", Text: "Approve the subagent?"},
		"agent-parked":      {Kind: contract.PendingApproval, SessionID: "session-parked", RequestID: "tc-9", Text: "Parked"},
	}
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		ask, ok := pending[agentID]
		return ask, ok
	})
	item := FactoryItem{
		ID: "item-1",
		Workers: []FactoryWorker{
			{AgentID: "agent-implementer", Role: "implementer", SessionID: "session-implementer"},
			{AgentID: "agent-reviewer", Role: "reviewer", SessionID: "session-reviewer"},
			{AgentID: "agent-parked", Role: "reviewer", SessionID: "session-parked", Parked: true},
		},
	}

	asks := c.factoryWorkersAsking(item)
	if len(asks) != 2 {
		t.Fatalf("two live workers are parked and the status names %d asks: %+v", len(asks), asks)
	}
	if asks[0].AgentID != "agent-reviewer" || asks[0].Role != "reviewer" {
		t.Fatalf("asks are not newest worker first: %+v", asks)
	}
	if asks[1].AgentID != "agent-implementer" || asks[1].Kind != contract.PendingQuestion {
		t.Fatalf("the implementer's question was lost or reordered: %+v", asks[1])
	}
}

// TestStatusWithAHeldDecisionCarriesNoWorkerAsk: a worker's request is carried
// only while the item holds no decision of its own. With one, the decision is
// what the item waits on and what the page answers, so the request is not also
// offered beside it.
func TestStatusWithAHeldDecisionCarriesNoWorkerAsk(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer", "agent-reviewer", now)
	item, err := s.Update(item.ID, "decision", item.Version, json.RawMessage(`{"decision":true}`), func(dst *FactoryItem) error {
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "question", Question: "Which scope?", Reason: "the plan names two"}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c.admitAfterRecovery()
	api := &factoryAPI{store: s, controller: c}
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		return FactoryWorkerAsk{Kind: contract.PendingApproval, SessionID: "session-reviewer", RequestID: "tc-9", Text: "Approve?"}, true
	})

	if got := api.Statuses(t.Context()).Statuses[item.ID]; len(got.Asks) != 0 {
		t.Fatalf("an item holding its own decision also carries a worker ask: %+v", got.Asks)
	}
}

// TestWorkerAskQuestionsReadsTheAgentsOptions: a question's own options travel
// with the request so a card offers the choice the agent framed, in both shapes
// an option may take, rather than a free-text box for a choice it already
// named.
func TestWorkerAskQuestionsReadsTheAgentsOptions(t *testing.T) {
	req := contract.PendingRequest{
		Kind: contract.PendingQuestion,
		Params: json.RawMessage(`{"questions":[{"question":"Which branch?","multi":true,` +
			`"options":[{"label":"release/next","description":"The release branch"},"main"]}]}`),
	}

	questions := factoryWorkerAskQuestions(req)
	if len(questions) != 1 {
		t.Fatalf("one question was sent and %d were read: %+v", len(questions), questions)
	}
	question := questions[0]
	if question.Text != "Which branch?" || !question.Multi {
		t.Fatalf("the question lost its words or its multi flag: %+v", question)
	}
	if len(question.Options) != 2 {
		t.Fatalf("the question lost its options: %+v", question.Options)
	}
	first, second := question.Options[0], question.Options[1]
	if first.Label != "release/next" || first.Value != "release/next" || first.Description != "The release branch" {
		t.Fatalf("an object option was misread: %+v", first)
	}
	if second.Label != "main" || second.Value != "main" || second.Description != "" {
		t.Fatalf("a bare-string option was misread: %+v", second)
	}

	// An approval asks no questions, and an unreadable payload degrades to the
	// agent's words rather than failing the queue.
	if got := factoryWorkerAskQuestions(contract.PendingRequest{Kind: contract.PendingApproval, Params: req.Params}); got != nil {
		t.Fatalf("an approval carried questions: %+v", got)
	}
	if got := factoryWorkerAskQuestions(contract.PendingRequest{Kind: contract.PendingQuestion, Params: json.RawMessage(`{`)}); got != nil {
		t.Fatalf("an unreadable payload carried questions: %+v", got)
	}
}
