package bridge_test

import (
	"testing"

	"marshal/web/bridge/factoryforgetest"
)

// TestGiteaObservationNamesItsKinds pins that the Gitea family's observation
// carries the kinds it can report, from the same helper the approval refusal
// reads, so the two cannot disagree.
func TestGiteaObservationNamesItsKinds(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1", factoryforgetest.Check{Kind: "commit_status", Name: "gate", Status: "completed", Conclusion: "success"})
	ci, err := observeCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	if len(ci.Kinds) != 1 || ci.Kinds[0] != "commit_status" {
		t.Fatalf("ci.Kinds = %v, want [commit_status]", ci.Kinds)
	}
}
