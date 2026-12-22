package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestNeedOnStoppedItemWaits proves a dependent whose need is paused waits for
// it instead of failing (factory pause and close D5): the need is a wait, never
// a failure, and the status says which need is paused and what to do about it.
func TestNeedOnStoppedItemWaits(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	paused := shapeNeed(t, s, need, "stopped", "", now)

	if got := factoryNeedStateOf(paused, true); got != factoryNeedWaiting {
		t.Fatalf("factoryNeedStateOf(stopped need) = %v, want waiting", got)
	}
	met, failed, waiting := factoryNeedsMet(c.factoryNeedView(), dependent)
	if met || len(failed) != 0 || len(waiting) != 1 || waiting[0] != need.ID {
		t.Fatalf("needs = met %v, failed %v, waiting %v, want only waiting on %s", met, failed, waiting, need.ID)
	}

	waited := startScheduled(t, c, s, dependent.ID)
	if waited.State != "queued" || waited.Decision != nil || len(waited.Effects) != 0 || waited.Stack != nil {
		t.Fatalf("a dependent of a paused need moved: state %q, decision %+v, effects %+v, stack %+v", waited.State, waited.Decision, waited.Effects, waited.Stack)
	}
	if historyHas(waited, "need_failed") {
		t.Fatalf("a paused need journaled need_failed: %+v", waited.History)
	}

	api := &factoryAPI{store: s, controller: c}
	st, ok := api.Statuses(context.Background()).Statuses[dependent.ID]
	if !ok {
		t.Fatal("no status for the dependent")
	}
	if st.WaitingOn != contract.FactoryWaitingNeed {
		t.Fatalf("waitingOn = %q, want %q", st.WaitingOn, contract.FactoryWaitingNeed)
	}
	if !strings.Contains(st.WaitingReason, "is paused; resume it or drop the need") || !strings.Contains(st.WaitingReason, need.ID) {
		t.Fatalf("waitingReason = %q, want the paused need named with what to do", st.WaitingReason)
	}
}

// TestNeedOnClosedItemStillFails proves a closed need still fails its
// dependent, with a need_failed decision naming the need: only a paused need
// waits (factory pause and close D5).
func TestNeedOnClosedItemStillFails(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	shapeNeed(t, s, need, "closed", "", now)

	asked := startScheduled(t, c, s, dependent.ID)
	if asked.Decision == nil || asked.Decision.Kind != "need_failed" || asked.Decision.NeedID != need.ID {
		t.Fatalf("the closed need raised %+v, want a need_failed decision naming %s", asked.Decision, need.ID)
	}
	if asked.State != "needs_input" {
		t.Fatalf("state = %q, want needs_input", asked.State)
	}
	if !strings.Contains(asked.Decision.Reason, "was closed without a merged delivery PR") {
		t.Fatalf("the decision reason = %q, want the closed-need words", asked.Decision.Reason)
	}
}

// TestStaleNeedFailedOnPausedNeedClears proves a dependent that already held
// a `need_failed` or `need_conflict` decision only because a need was stopped
// has it cleared on its next pass, with a `need_paused_wait` event (factory
// pause and close D5).
func TestStaleNeedFailedOnPausedNeedClears(t *testing.T) {
	for _, kind := range []string{"need_failed", "need_conflict"} {
		t.Run(kind, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
			c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
			need := queueItem(t, c, s, "need", now)
			dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
			shapeNeed(t, s, need, "stopped", "", now)
			asked, err := s.Update(dependent.ID, "stale-decision", dependent.Version, json.RawMessage(`{"stale":true}`), func(dst *FactoryItem) error {
				dst.State = "needs_input"
				dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: kind, Reason: "a need was stopped", NeedID: need.ID, CreatedAt: now}
				return nil
			}, now)
			if err != nil {
				t.Fatal(err)
			}

			cleared := startScheduled(t, c, s, asked.ID)
			if cleared.Decision != nil {
				t.Fatalf("the stale %s decision stood on a paused need: %+v", kind, cleared.Decision)
			}
			if cleared.State != "queued" {
				t.Fatalf("state = %q, want queued", cleared.State)
			}
			var event *FactoryEvent
			for n := len(cleared.History) - 1; n >= 0; n-- {
				if cleared.History[n].Kind == "need_paused_wait" {
					event = &cleared.History[n]
					break
				}
			}
			if event == nil {
				t.Fatalf("the cleared %s decision journaled no need_paused_wait: %+v", kind, cleared.History)
			}
			if !strings.Contains(event.Message, need.ID) || !strings.Contains(event.Message, "is paused") {
				t.Fatalf("the event message = %q, want the paused need named", event.Message)
			}
		})
	}
}
