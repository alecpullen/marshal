package bridge

import (
	"errors"
	"testing"
	"time"
)

// TestFleetRoutesAnAnswerToTheAgentThatAsked: two agents parked on a request
// at once (three factory reviewers parked on a model-cost consent, in the
// field) are told apart by the ID their request carries, so each answer must
// reach the agent that asked and no other. This holds only while the IDs are
// distinct; a consent that reused one constant ID made the answer land on
// whichever agent the fleet walked first.
func TestFleetRoutesAnAnswerToTheAgentThatAsked(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()

	type parked struct {
		callID string
		ch     chan Decision
	}
	ids := []string{"subagent-model-consent-aaa", "subagent-model-consent-bbb", "subagent-model-consent-ccc"}
	var asks []parked
	for i, callID := range ids {
		id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "reviewer-" + string(rune('a'+i)), Mode: "edit"})
		if err != nil {
			t.Fatal(err)
		}
		rt, err := f.runtimeForAgent(id)
		if err != nil {
			t.Fatal(err)
		}
		ch := make(chan Decision, 1)
		rt.reg.permMu.Lock()
		rt.reg.permissions[requestKey{Session: rt.sessionID, ID: callID}] = ch
		rt.reg.permMu.Unlock()
		asks = append(asks, parked{callID, ch})
	}

	// Answer in reverse of spawn order, each with a different decision, so a
	// misroute shows as a wrong decision or a channel that stayed empty.
	for i := len(asks) - 1; i >= 0; i-- {
		d := Decision{Approved: i%2 == 0}
		if err := f.ResolvePermission("", asks[i].callID, d); err != nil {
			t.Fatalf("resolve %s: %v", asks[i].callID, err)
		}
		select {
		case got := <-asks[i].ch:
			if got.Approved != d.Approved {
				t.Fatalf("%s got %+v, want %+v", asks[i].callID, got, d)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s never got its answer", asks[i].callID)
		}
		for j := range asks {
			if j < i {
				select {
				case got := <-asks[j].ch:
					t.Fatalf("answering %s also answered %s with %+v", asks[i].callID, asks[j].callID, got)
				default:
				}
			}
		}
	}
	for _, a := range asks {
		if err := f.ResolvePermission("", a.callID, Decision{}); !errors.Is(err, ErrGone) {
			t.Fatalf("a second answer to %s = %v, want ErrGone", a.callID, err)
		}
	}
}
