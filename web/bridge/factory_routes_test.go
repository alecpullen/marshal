package bridge

import (
	"context"
	"errors"
	"testing"
)

// TestFactoryUnsettledEffectTextMatchesTheGate pins the sentence a bulk route
// change refuses an unsettled item with to the one the command gate gives for
// the same effect. The two are separate call sites — the controller's stays
// inline because that file belongs to another change — so this test is what
// keeps them from drifting.
func TestFactoryUnsettledEffectTextMatchesTheGate(t *testing.T) {
	store := actionStore(t)
	item := statusItem(t, store, "unsettled-route", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Effects = []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "dispatched",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		}}
		return nil
	})
	c := NewFactoryController(store, nil, nil)
	effect := item.Effects[len(item.Effects)-1]
	for _, verb := range []string{"retry", "accept"} {
		_, err := c.Command(context.Background(), item.ID, FactoryCommand{
			Kind: verb, RequestID: "gate-" + verb, ExpectedVersion: item.Version,
		})
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("%s: error = %v, want the unsettled refusal", verb, err)
		}
		want := ErrFactoryConflict.Error() + ": " + factoryUnsettledEffectText(&effect, verb)
		if err.Error() != want {
			t.Fatalf("%s: error = %q, want %q", verb, err.Error(), want)
		}
	}
}
