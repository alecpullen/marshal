package bridge

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// These tests are the links the conversation hands out (factory-manager design
// D10, decision 5): every item Marshal mentions opens on the Floor, in the one
// format the Studio parses. The format is pinned against testdata/floor_links.json,
// which app/test/model/floor_link_test.dart reads with the same cases, so the
// writer and the reader cannot drift apart.

// floorLinkCases reads the shared fixture both sides of the link format are
// pinned against.
func floorLinkCases(t *testing.T) []struct {
	Host string `json:"host"`
	ID   string `json:"id"`
	Link string `json:"link"`
} {
	t.Helper()
	raw, err := os.ReadFile("testdata/floor_links.json")
	if err != nil {
		t.Fatalf("read the shared link fixture: %v", err)
	}
	var doc struct {
		Links []struct {
			Host string `json:"host"`
			ID   string `json:"id"`
			Link string `json:"link"`
		} `json:"links"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode the shared link fixture: %v", err)
	}
	if len(doc.Links) == 0 {
		t.Fatal("the shared link fixture holds no cases")
	}
	return doc.Links
}

// TestFactoryLinksOpenTheFloor pins decision 5's first half: the link an item is
// answered with opens it on the Floor, in the format the app parses.
func TestFactoryLinksOpenTheFloor(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	for _, c := range floorLinkCases(t) {
		if got := factoryFloorLink(c.Host, c.ID); got != c.Link {
			t.Errorf("factoryFloorLink(%q, %q) = %q, want the fixture's %q", c.Host, c.ID, got, c.Link)
		}
	}
	// The served link is this daemon's own item on its public origin — the local
	// case, whichever host the fixture names — so a conversation's link is one a
	// browser can open.
	id := floorLinkCases(t)[0].ID
	served := f.srv.factoryToolLink(id)
	if want := f.srv.publicURL(factoryFloorLink("", id)); served != want {
		t.Errorf("factoryToolLink(%q) = %q, want %q", id, served, want)
	}
	if strings.Contains(served, "#factory/") {
		t.Errorf("the served link still names the old item page: %q", served)
	}
}

// TestDecisionEntriesOpenTheFloor is decision 5's second half: an entry for an
// item waiting on the person links to the Floor too, so an attention list and a
// tool answer name one place.
func TestDecisionEntriesOpenTheFloor(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store := fx.withFactory(t)
	item := fx.factoryItem(t, store, fx.rootA, "floor-decision",
		waitingOnPerson("worker_failed", "the report was rejected", "", fx.now))
	task := fx.create(contract.CoordinatorCreateRequest{
		RequestID: "floor-link", Title: "Restack work", Projects: []string{fx.projectA},
	})

	entries := decisionEntries(fx.attention(task.ID))
	if len(entries) != 1 {
		t.Fatalf("attention holds %d decision entries, want one", len(entries))
	}
	want := factoryFloorLink(occurrenceLocalHost, item.ID)
	if entries[0].Destination != want {
		t.Fatalf("destination = %q, want the item's Floor link %q", entries[0].Destination, want)
	}
	// It names the item, so the link opens that one and not the Floor's list.
	if !strings.Contains(want, item.ID) {
		t.Fatalf("the Floor link %q names no item", want)
	}
}
