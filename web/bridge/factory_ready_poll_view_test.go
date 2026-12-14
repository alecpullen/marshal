package bridge

import (
	"testing"
	"time"
)

// TestFactoryOneItemAdvanceNeverCallsAMissingViewAConflict holds the ready
// poll and the closed-PR observation, which advance one item without the
// journal's view, to what advanceFactory promises a caller with no view: the
// stack's own record is its evidence, and a need it cannot look up is not
// missing from the factory. A stacked item whose base moved, or whose pull
// request the forge calls conflicting, used to stop for a person with "need
// … is not in this factory" the moment the ready poll read it, although its
// need had merged and closed normally. The restack is the scheduler's to plan,
// with the view, on its own pass.
func TestFactoryOneItemAdvanceNeverCallsAMissingViewAConflict(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for name, mergeable := range map[string]string{
		"base moved":  "clean",
		"conflicting": "conflicting",
	} {
		t.Run(name, func(t *testing.T) {
			i, obs := reviewedItemOnAdvancedBase()
			i.Stack = targetStack()
			i.Needs = []string{"need"}
			pr := *obs.PR
			pr.Mergeable = mergeable
			obs.PR = &pr
			n, _, err := AdvanceFactory(i, obs, now)
			if err != nil {
				t.Fatal(err)
			}
			if n.Decision != nil && n.Decision.Kind == "need_conflict" {
				t.Fatalf("an advance with no view raised %q", n.Decision.Reason)
			}
		})
	}
}
