package bridge

import (
	"encoding/json"
	"testing"
	"time"
)

// itemsArchivedStore appends one item closed 25 hours before now, then updates
// it with mutate at that same old instant so it stays archived, and one live
// item, so a test can tell the hot set from the journal.
func itemsArchivedStore(t *testing.T, now time.Time, mutate func(*FactoryItem) error) (*FactoryStore, FactoryItem) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	at := now.Add(-25 * time.Hour)
	item := hotSetItem(t, s, "archived", "closed", "", 1, at)
	if mutate != nil {
		updated, err := s.Update(item.ID, "archived-update", item.Version, json.RawMessage(`{}`), mutate, at)
		if err != nil {
			t.Fatalf("update %s: %v", item.ID, err)
		}
		item = updated
	}
	hotSetItem(t, s, "live", "queued", "", 1, at)
	s.now = func() time.Time { return now }
	return s, item
}

// TestItemsAnswersTheJournal pins that Items() reads every item, archived ones
// included: the reconciler's adoption pass, the usage owner map and the pull
// index all resolve work an item holds long after it closed.
func TestItemsAnswersTheJournal(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	s, archived := itemsArchivedStore(t, now, nil)
	c := NewFactoryController(s, nil, func() time.Time { return now })

	ids := hotSetIDs(c.Items())
	if len(ids) != 2 || ids[0] != "archived" || ids[1] != "live" {
		t.Fatalf("Items = %v, want archived,live", ids)
	}
	if hot := hotSetIDs(s.List()); len(hot) != 1 || hot[0] != "live" {
		t.Fatalf("List = %v, want the hot set only", hot)
	}
	if archived.ID != "archived" {
		t.Fatalf("archived item id = %q", archived.ID)
	}
}

// TestBacklogFindsAnArchivedItem pins that the reconciler's adoption pass sees
// an item closed more than 24 hours ago: its backlog entry is still adopted.
func TestBacklogFindsAnArchivedItem(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	s, archived := itemsArchivedStore(t, now, func(it *FactoryItem) error {
		it.BacklogEntryID = "entry-1"
		return nil
	})
	f := testFleet(t)
	f.SetFactoryController(NewFactoryController(s, nil, f.now))

	items := f.backlogItems()
	found := false
	for _, it := range items {
		if it.ID == archived.ID && it.BacklogEntryID == "entry-1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("backlogItems = %v, want the archived item naming entry-1", hotSetIDs(items))
	}
}

// TestUsageOwnersResolveArchivedItems pins that an agent's spend still resolves
// to the work item it ran on after the item is archived with its workers.
func TestUsageOwnersResolveArchivedItems(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	s, archived := itemsArchivedStore(t, now, func(it *FactoryItem) error {
		it.Workers = []FactoryWorker{{AgentID: "w1", Role: "implementer"}}
		it.ProjectRoot = "/home/me/projects/marshal"
		return nil
	})
	f := testFleet(t)
	f.SetFactoryController(NewFactoryController(s, nil, f.now))

	owner, ok := f.usageOwners()["w1"]
	if !ok || owner.itemID != archived.ID || owner.projectRoot != "/home/me/projects/marshal" {
		t.Fatalf("usageOwners[w1] = %+v, %v, want the archived item", owner, ok)
	}
}

// TestBackfillFindsAnArchivedItemsPull pins that an open pull request an
// archived item holds is still recorded in the fleet's pull index.
func TestBackfillFindsAnArchivedItemsPull(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	s, archived := itemsArchivedStore(t, now, func(it *FactoryItem) error {
		it.PRs = []FactoryPR{{Number: 7, URL: "https://github.com/Owner/Repo/pull/7", State: "open"}}
		return nil
	})
	if archived.RepoID == "" {
		archived.RepoID = "repo-1"
	}
	f := testFleet(t)
	f.SetFactoryController(NewFactoryController(s, nil, f.now))

	f.backfillFactoryPulls()

	if rec, ok := f.pull(pullID(archived.RepoID, 7)); !ok || rec.FactoryItem != archived.ID {
		t.Fatalf("pull = %+v, %v, want the archived item's pull request", rec, ok)
	}
}
