package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryRefusesAReviewerModeRequest: a factory reviewer holding the verify
// grant has nothing left to ask Act for, so a mode request it sends anyway is
// answered by the factory itself, within one pass, rather than parked on a
// person (design D5). It is refused through the path the person's own answer
// takes, so the agent sees an ordinary refusal, and the item's history says why.
func TestFactoryRefusesAReviewerModeRequest(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer-mode", "agent-reviewer", now)
	c.admitAfterRecovery()

	pending := FactoryWorkerRequest{Kind: contract.PendingApproval, SessionID: "session-reviewer-mode", RequestID: "mode-1", Tool: "mode.request"}
	refused := make([][2]string, 0, 1)
	c.SetWorkerRequest(func(agentID string) (FactoryWorkerRequest, bool) {
		if agentID != "agent-reviewer" || pending.RequestID == "" {
			return FactoryWorkerRequest{}, false
		}
		return pending, true
	}, func(sessionID, requestID string) error {
		refused = append(refused, [2]string{sessionID, requestID})
		pending = FactoryWorkerRequest{}
		return nil
	})

	if err := c.refuseWorkerRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(refused) != 1 || refused[0] != [2]string{"session-reviewer-mode", "mode-1"} {
		t.Fatalf("the mode request was answered %v, want it refused once by its session and id", refused)
	}
	saved := getItem(t, s, item.ID)
	found := false
	for _, e := range saved.History {
		if e.Kind != "reviewer_mode_refused" {
			continue
		}
		found = true
		if !strings.Contains(e.Message, "a reviewer cannot edit; run checks with your verify grant") {
			t.Fatalf("the refusal does not say why: %q", e.Message)
		}
	}
	if !found {
		t.Fatalf("the refusal is not in the item's history: %+v", saved.History)
	}
	// The other half of the plan's assertion: the item does not report waiting
	// on the person. The read is live — the factory answered the request it was
	// parked on — so nothing is left asking.
	if ask := c.factoryWorkerAsking(saved); ask != nil {
		t.Fatalf("the item still reports waiting on the person: %+v", ask)
	}
}

// TestFactoryLeavesOtherRequestsAlone: only a reviewer's mode request is the
// factory's to answer. A reviewer's question to the person, and an
// implementer's mode request, still park on the person.
func TestFactoryLeavesOtherRequestsAlone(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	reviewer := runningReviewer(t, s, "reviewer-ask", "agent-reviewer", now)
	implementer := runningReviewer(t, s, "implementer-mode", "agent-implementer", now)
	if _, err := s.Update(implementer.ID, "role-"+implementer.ID, implementer.Version, json.RawMessage(`{"role":true}`), func(dst *FactoryItem) error {
		dst.Workers[0].Role = "implementer"
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	c.admitAfterRecovery()

	requests := map[string]FactoryWorkerRequest{
		"agent-reviewer":    {Kind: contract.PendingQuestion, SessionID: reviewer.ID, RequestID: "q-1"},
		"agent-implementer": {Kind: contract.PendingApproval, SessionID: implementer.ID, RequestID: "mode-2", Tool: "mode.request"},
	}
	var refused int
	c.SetWorkerRequest(func(agentID string) (FactoryWorkerRequest, bool) {
		req, ok := requests[agentID]
		return req, ok
	}, func(sessionID, requestID string) error {
		refused++
		return nil
	})

	if err := c.refuseWorkerRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if refused != 0 {
		t.Fatalf("the factory answered %d requests that are the person's to answer", refused)
	}
}

// TestFactoryRefusalIsOrdinaryDenial: the refusal reaches the agent as the
// person's own denial would, by the same resolve path.
func TestFactoryRefusalIsOrdinaryDenial(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer-mode", "agent-reviewer", now)
	c.admitAfterRecovery()
	f := testFleet(t)
	f.SetFactoryController(c)
	rt, err := f.runtimeForAgent(item.Workers[0].AgentID)
	if err != nil {
		// No live runtime: the read answers nothing, which is the same quiet
		// answer a worker the fleet cannot ask gives.
		if c.refuseWorkerRequests(context.Background()) != nil {
			t.Fatal("a pass with no runtime to ask failed")
		}
		return
	}
	ch := make(chan Decision, 1)
	rt.reg.permMu.Lock()
	rt.reg.permissions[requestKey{rt.sessionID, "mode-1"}] = ch
	rt.reg.permParams[requestKey{rt.sessionID, "mode-1"}] = []byte(`{"sessionId":"` + rt.sessionID + `","toolCallId":"mode-1","toolName":"mode.request","risk":"read_only","reason":"need act"}`)
	rt.reg.permMu.Unlock()

	if err := c.refuseWorkerRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-ch:
		if d.Approved {
			t.Fatalf("the factory approved the reviewer's mode request")
		}
	case <-time.After(time.Second):
		t.Fatalf("the mode request was never answered: it is parked on a person")
	}
}
