package bridge

import (
	"context"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestAPermissionWaitIsJournalledOnce: a worker parked on an approval is
// journalled when the pass first sees the wait, and the passes after it write
// nothing more while the same request is still held.
func TestAPermissionWaitIsJournalledOnce(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer-perm", "agent-reviewer", now)
	c.admitAfterRecovery()
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-reviewer" {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{Kind: contract.PendingApproval, RequestID: "perm-1", Text: "Run go test?"}, true
	})

	for n := 0; n < 3; n++ {
		if err := c.recordWorkerPermissions(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	saved := getItem(t, s, item.ID)
	count := 0
	for _, e := range saved.History {
		if e.Kind != factoryEventWorkerPermission {
			continue
		}
		count++
		if e.EffectID != item.Effects[1].ID {
			t.Fatalf("permission wait effectId = %q, want %q", e.EffectID, item.Effects[1].ID)
		}
		if e.Message != "Run go test?" {
			t.Fatalf("permission wait message = %q, want the request's text", e.Message)
		}
	}
	if count != 1 {
		t.Fatalf("wrote %d permission waits for one request, want 1", count)
	}
}

// TestAnAnsweredPermissionSettlesTheWait: once no worker holds the approval any
// more, the next pass records where the wait ended.
func TestAnAnsweredPermissionSettlesTheWait(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer-perm", "agent-reviewer", now)
	c.admitAfterRecovery()
	held := true
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-reviewer" || !held {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{Kind: contract.PendingApproval, RequestID: "perm-1", Text: "Run go test?"}, true
	})
	if err := c.recordWorkerPermissions(context.Background()); err != nil {
		t.Fatal(err)
	}

	held = false
	if err := c.recordWorkerPermissions(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved := getItem(t, s, item.ID)
	settled := 0
	for _, e := range saved.History {
		if e.Kind != factoryEventWorkerPermissionSettled {
			continue
		}
		settled++
		if e.EffectID != item.Effects[1].ID {
			t.Fatalf("settled effectId = %q, want %q", e.EffectID, item.Effects[1].ID)
		}
	}
	if settled != 1 {
		t.Fatalf("wrote %d settlements, want 1", settled)
	}
}

// TestARequestTheFactoryAnswersIsNotAWait: a reviewer's mode request is refused
// by the factory itself, so the pass records no permission wait for it.
func TestARequestTheFactoryAnswersIsNotAWait(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer-mode", "agent-reviewer", now)
	c.admitAfterRecovery()
	pending := FactoryWorkerRequest{Kind: contract.PendingApproval, SessionID: "session-reviewer-mode", RequestID: "mode-1", Tool: "mode.request"}
	c.SetWorkerRequest(func(agentID string) (FactoryWorkerRequest, bool) {
		if agentID != "agent-reviewer" || pending.RequestID == "" {
			return FactoryWorkerRequest{}, false
		}
		return pending, true
	}, func(sessionID, requestID string) error {
		pending = FactoryWorkerRequest{}
		return nil
	})
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-reviewer" || pending.RequestID == "" {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{Kind: contract.PendingApproval, RequestID: pending.RequestID, Text: "Switch to Act?"}, true
	})

	if err := c.refuseWorkerRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.recordWorkerPermissions(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved := getItem(t, s, item.ID)
	for _, e := range saved.History {
		if e.Kind == factoryEventWorkerPermission {
			t.Fatalf("a request the factory answers was journalled as a person's wait: %+v", e)
		}
	}
}

// TestAQuestionIsNotAPermissionWait: only an approval parks a worker on a
// permission; a question is already the person's time through its own kind.
func TestAQuestionIsNotAPermissionWait(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer-question", "agent-reviewer", now)
	c.admitAfterRecovery()
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-reviewer" {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{Kind: contract.PendingQuestion, RequestID: "q-1", Text: "Which branch?"}, true
	})

	if err := c.recordWorkerPermissions(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved := getItem(t, s, item.ID)
	for _, e := range saved.History {
		if e.Kind == factoryEventWorkerPermission {
			t.Fatalf("a question was journalled as a permission wait: %+v", e)
		}
	}
}
