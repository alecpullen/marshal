package bridge

import (
	"regexp"
	"strings"
	"testing"
)

// fullNeedID matches a 32-hex item id: a reason a person reads never carries one.
var fullNeedID = regexp.MustCompile(`[0-9a-f]{32}`)

// TestFactoryNeedConflictReasonsNameTheNeed raises each way a need stops an
// item's base and checks the reason a person reads: it names the need by its
// title and short id when the journal has the title, never the full id, and
// never the wrapped sentinel's words.
func TestFactoryNeedConflictReasonsNameTheNeed(t *testing.T) {
	const (
		missingID     = "5cfce3a08ed523cffc8cb052e72181f8"
		unpublishedID = "abcd1234ef567890abcd1234ef567890"
		pendingID     = "0123456789abcdef0123456789abcdef"
		firstID       = "a1b2c3d4e5f60718293a4b5c6d7e8f90"
		secondID      = "9f8e7d6c5b4a39281706f5e4d3c2b1a0"
	)
	item := func(id, title, state string, needs ...string) FactoryItem {
		return FactoryItem{ID: id, Title: title, State: state, Needs: needs}
	}
	dependentID := "dependent000000000000000000000000"
	plainView := func(items ...FactoryItem) factoryItemView {
		byID := map[string]FactoryItem{}
		for _, it := range items {
			byID[it.ID] = it
		}
		return func(id string) (FactoryItem, bool) { it, ok := byID[id]; return it, ok }
	}

	// A plan error, raised the way the controller raises it.
	planCase := func(name string, view factoryItemView, dependent FactoryItem, wantTitle string, needID string) {
		t.Run(name, func(t *testing.T) {
			_, _, err := factoryStackPlan(view, dependent)
			if err == nil {
				t.Fatal("the plan named a base, want a need it cannot build on")
			}
			reason := factoryNeedBlockReason(view, err)
			checkNeedReason(t, reason, wantTitle, needID)
		})
	}

	planCase("missing need, title unknown", plainView(item(dependentID, "dependent", "needs_input", missingID)),
		item(dependentID, "dependent", "needs_input", missingID), "", missingID)
	planCase("need with no published head", plainView(
		item(dependentID, "dependent", "queued", unpublishedID),
		item(unpublishedID, "Settings saves what it shows", "ready"),
	), item(dependentID, "dependent", "queued", unpublishedID), "Settings saves what it shows", unpublishedID)
	planCase("need not ready yet", plainView(
		item(dependentID, "dependent", "queued", pendingID),
		item(pendingID, "Pending work", "implementing"),
	), item(dependentID, "dependent", "queued", pendingID), "Pending work", pendingID)

	t.Run("needs whose branches conflict", func(t *testing.T) {
		view := plainView(item(firstID, "First need", "ready"), item(secondID, "Second need", "ready"))
		stack := FactoryStack{Needs: []FactoryStackNeed{
			{ItemID: firstID, HeadSHA: "head-first"},
			{ItemID: secondID, HeadSHA: "head-second"},
		}}
		reason := factoryStackConflictReason(view, stack, []string{"head-first", "head-second"})
		checkNeedReason(t, reason, "First need", firstID)
		checkNeedReason(t, reason, "Second need", secondID)
		if !strings.Contains(reason, "conflict with each other") || !strings.Contains(reason, "drop a need") {
			t.Fatalf("the conflict reason %q does not say what the needs' conflict is or what to do", reason)
		}
	})
}

// checkNeedReason asserts the person-facing rules every need reason meets.
func checkNeedReason(t *testing.T, reason, wantTitle, needID string) {
	t.Helper()
	if wantTitle != "" && !strings.Contains(reason, wantTitle) {
		t.Errorf("reason %q does not name the need's title %q", reason, wantTitle)
	}
	if !strings.Contains(reason, needID[:8]) {
		t.Errorf("reason %q does not name the need's short id %s", reason, needID[:8])
	}
	if fullNeedID.MatchString(reason) {
		t.Errorf("reason %q prints a full 32-hex id", reason)
	}
	if strings.Contains(reason, "factory conflict") {
		t.Errorf("reason %q carries the sentinel's wording", reason)
	}
}
