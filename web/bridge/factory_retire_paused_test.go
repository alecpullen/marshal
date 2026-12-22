package bridge

import (
	"testing"
	"time"
)

// pausedRetireItem is a paused item whose checkout grace runs from its newest
// stopped event, with one parked implementer.
func pausedRetireItem(t *testing.T, s *FactoryStore, at time.Time) FactoryItem {
	t.Helper()
	return statusItem(t, s, "retire-paused", func(dst *FactoryItem) error {
		dst.State = "stopped"
		dst.Workers = []FactoryWorker{{AgentID: "agent-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", Parked: true}}
		dst.History = append(dst.History, FactoryEvent{At: at, Kind: "stopped", Message: "the item is paused"})
		return nil
	})
}

// TestPausedItemCheckoutRetiredAfterGrace proves a paused item's checkout is
// retired once the grace has passed since its newest stopped event (factory
// pause and close D6).
func TestPausedItemCheckoutRetiredAfterGrace(t *testing.T) {
	at := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	item := pausedRetireItem(t, actionStore(t), at)
	if got := factoryClosedAt(item); !got.Equal(at) {
		t.Fatalf("factoryClosedAt = %s, want the stopped event's %s", got, at)
	}
	if !factoryRetirementDue(item, at.Add(time.Hour), time.Hour) {
		t.Fatal("a paused item's checkout was not due once the grace had passed")
	}
	// A journal written before this change dates the grace from its last write.
	older := item
	older.History = nil
	older.UpdatedAt = at
	if got := factoryClosedAt(older); !got.Equal(at) {
		t.Fatalf("a paused item with no stopped event dated %s, want its last write %s", got, at)
	}
}

// TestPausedItemNotRetiredBeforeGrace proves a paused item's checkout is kept
// until the grace has passed (factory pause and close D6).
func TestPausedItemNotRetiredBeforeGrace(t *testing.T) {
	at := time.Date(2026, 12, 24, 17, 0, 0, 0, time.UTC)
	item := pausedRetireItem(t, actionStore(t), at)
	if factoryRetirementDue(item, at, time.Hour) {
		t.Fatal("a paused item's checkout was due at the stopped instant")
	}
	if factoryRetirementDue(item, at.Add(59*time.Minute), time.Hour) {
		t.Fatal("a paused item's checkout was due before the grace had passed")
	}
}

// TestRetiredPausedWorkerKeptAndMarked proves a paused item's retirement keeps
// the worker record and marks it retired, and the item's state does not change
// (factory pause and close D6).
func TestRetiredPausedWorkerKeptAndMarked(t *testing.T) {
	at := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)
	item := pausedRetireItem(t, actionStore(t), at)
	w := item.Workers[0]
	e := FactoryEffect{ID: "retire-1", Kind: factoryRetireKind, Status: "completed", WorkerRole: w.Role, Worker: &w, CreatedAt: at}
	out, err := completeRetirement(item, e, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, at.Add(time.Hour))
	if err != nil {
		t.Fatalf("complete the retirement: %v", err)
	}
	if out.State != "stopped" {
		t.Fatalf("state = %q, want it left stopped", out.State)
	}
	if len(out.Workers) != 1 || out.Workers[0].AgentID != w.AgentID || !out.Workers[0].Retired {
		t.Fatalf("the worker record is %+v, want it kept and marked retired", out.Workers)
	}
	if !historyHas(out, "checkout_retired") {
		t.Fatalf("the retirement journaled no checkout_retired: %+v", out.History)
	}
	if out.Decision != nil {
		t.Fatalf("a retirement raised a decision: %+v", out.Decision)
	}
}
