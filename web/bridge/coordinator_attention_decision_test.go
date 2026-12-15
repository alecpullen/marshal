package bridge

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are the factory half of Marshal's attention read
// (factory-manager design D1, decision 8): an item stopped on a decision is one
// of the things that need the person, it is grouped under its project root like
// every other entry, and adding it changes nothing about when the answer is an
// all-clear.

// withFactory gives the coordinator fixture a factory journal of its own, so its
// projects can hold work items. The clock is the fixture's, so an age is exact.
func (fx *coordinatorFixture) withFactory(t *testing.T) *FactoryStore {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	fx.srv.factory = NewFactoryAPI(store, NewFactoryController(store, nil, func() time.Time { return fx.now }), fx.f)
	return store
}

// factoryItem creates one item of one of this fixture's projects and applies
// mutate to it.
func (fx *coordinatorFixture) factoryItem(t *testing.T, store *FactoryStore, root, requestID string, mutate func(*FactoryItem) error) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = requestID, "Restack the CLI "+requestID
	req.Config.ProjectRoot = root
	item, err := store.Create(req, fx.now)
	if err != nil {
		t.Fatalf("create %s: %v", requestID, err)
	}
	if mutate == nil {
		return item
	}
	saved, err := store.Update(item.ID, requestID+"-seed", item.Version,
		[]byte(`{"seed":true}`), mutate, fx.now)
	if err != nil {
		t.Fatalf("seed %s: %v", requestID, err)
	}
	return saved
}

// waitingOnPerson seeds an item stopped on a decision of the given kind.
func waitingOnPerson(kind, reason, question string, since time.Time) func(*FactoryItem) error {
	return func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{
			ID: "decision-" + dst.ID, Kind: kind, Reason: reason, Question: question, CreatedAt: since,
		}
		return nil
	}
}

// decisionEntries keeps the decision entries of one attention read.
func decisionEntries(attention contract.CoordinatorAttention) []contract.CoordinatorAttentionEntry {
	var out []contract.CoordinatorAttentionEntry
	for _, entry := range attention.Entries {
		if entry.Kind == contract.CoordinatorAttentionDecision {
			out = append(out, entry)
		}
	}
	return out
}

func TestAttentionIncludesItemsWaitingOnThePerson(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store := fx.withFactory(t)
	since := fx.now.Add(-20 * time.Minute)
	item := fx.factoryItem(t, store, fx.rootA, "attention-waiting",
		waitingOnPerson("worker_failed", "the report was rejected", "", since))
	task := fx.create(contract.CoordinatorCreateRequest{
		RequestID: "req", Title: "Restack work", Projects: []string{fx.projectA},
	})

	attention := fx.attention(task.ID)
	entries := decisionEntries(attention)
	if len(entries) != 1 {
		t.Fatalf("attention holds %d decision entries, want one: %+v", len(entries), attention.Entries)
	}
	entry := entries[0]
	if entry.Source.ProjectID != fx.projectA || entry.Source.ID != item.ID || entry.Source.Kind != "item" {
		t.Fatalf("entry source = %+v, want the item in its own project", entry.Source)
	}
	// The text is the item's title, a colon, and the decision's own words.
	if want := item.Title + ": the report was rejected"; entry.Text != want {
		t.Fatalf("text = %q, want %q", entry.Text, want)
	}
	if want := factoryFloorLink(occurrenceLocalHost, item.ID); entry.Destination != want {
		t.Fatalf("destination = %q, want the item's Floor link %q", entry.Destination, want)
	}
	if attention.AllClear {
		t.Fatal("an item waiting on the person produced an all-clear")
	}
}

func TestAttentionLeavesOutDraftsAndWorkingItems(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store := fx.withFactory(t)
	// A draft is never an entry: it waits on nobody.
	draft := fx.factoryItem(t, store, fx.rootA, "attention-draft", nil)
	// An item the factory is working has its next move in the factory's hands.
	working := fx.factoryItem(t, store, fx.rootA, "attention-working", func(dst *FactoryItem) error {
		dst.State = "implementing"
		return nil
	})
	task := fx.create(contract.CoordinatorCreateRequest{
		RequestID: "req", Title: "Read only", Projects: []string{fx.projectA},
	})

	attention := fx.attention(task.ID)
	if entries := decisionEntries(attention); len(entries) != 0 {
		t.Fatalf("attention holds %d decision entries for %s and %s, want none",
			len(entries), draft.State, working.State)
	}
	if !attention.AllClear {
		t.Fatalf("a project with no decision reported partial coverage: %+v", attention)
	}
}

func TestAttentionDecisionAgeIsFromWaitingSince(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store := fx.withFactory(t)
	item := fx.factoryItem(t, store, fx.rootA, "attention-age",
		waitingOnPerson("question", "which branch?", "which branch should this land on?", fx.now.Add(-30*time.Minute)))
	task := fx.create(contract.CoordinatorCreateRequest{
		RequestID: "req", Title: "Restack work", Projects: []string{fx.projectA},
	})

	entries := decisionEntries(fx.attention(task.ID))
	if len(entries) != 1 {
		t.Fatalf("attention holds %d decision entries, want one", len(entries))
	}
	if got := entries[0].AgeSeconds; got != 30*60 {
		t.Fatalf("age = %d seconds, want the 30 minutes since the wait began", got)
	}
	// A question decision reads as the worker's question, not the reason.
	if want := item.Title + ": which branch should this land on?"; entries[0].Text != want {
		t.Fatalf("text = %q, want %q", entries[0].Text, want)
	}
}

func TestAttentionStillSaysPartialForAnUnreadSource(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store := fx.withFactory(t)
	fx.factoryItem(t, store, fx.rootA, "attention-partial",
		waitingOnPerson("worker_failed", "the report was rejected", "", fx.now.Add(-time.Minute)))
	task := fx.create(contract.CoordinatorCreateRequest{
		RequestID: "req", Title: "Both projects", Projects: []string{fx.projectA, fx.projectB},
	})

	// Revoke project B's read, which is what makes this read cover less than
	// its whole scope. The all-clear rule is unchanged by the new kind: a
	// source nobody could read is never part of one.
	expected := marshalAccessState(fx.projectB, "", "", MarshalFactoryAccess{}).Version
	if current, ok := fx.ws.marshalAccessDefault(fx.projectB); ok {
		expected = current.Version
	}
	if _, _, err := fx.srv.factoryAuth.putMarshalAccessDefault(fx.projectB, MarshalFactoryAccess{Read: boolPtr(false)}, expected); err != nil {
		t.Fatalf("revoke read: %v", err)
	}

	attention := fx.attention(task.ID)
	if !attention.Partial || attention.AllClear {
		t.Fatalf("partial=%v allClear=%v, want partial and no all-clear", attention.Partial, attention.AllClear)
	}
	if sources := sourcesOf(attention); sources[fx.projectB].State != contract.CoordinatorSourceUnauthorized {
		t.Fatalf("project B source = %+v, want unauthorized", sources[fx.projectB])
	}
	// The decision entry survives: the source that could be read still answers.
	entries := decisionEntries(attention)
	if len(entries) != 1 {
		t.Fatalf("attention holds %d decision entries, want the readable project's one", len(entries))
	}
	if entries[0].Source.ProjectID != fx.projectA {
		t.Fatalf("the decision entry names %q, want project A", entries[0].Source.ProjectID)
	}
}

// TestAttentionDecisionRouteCarriesTheKind pins that the kind reaches a client
// over the API the Studio reads, because an unknown kind must render as an ask
// until plan 3 draws it.
func TestAttentionDecisionRouteCarriesTheKind(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store := fx.withFactory(t)
	fx.factoryItem(t, store, fx.rootA, "attention-route",
		waitingOnPerson("worker_failed", "the report was rejected", "", fx.now.Add(-time.Minute)))
	task := fx.create(contract.CoordinatorCreateRequest{
		RequestID: "req", Title: "Restack work", Projects: []string{fx.projectA},
	})

	rec := doReq(t, fx.srv, http.MethodGet, "/api/coordinator/tasks/"+task.ID+"/attention", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("attention route answered %d %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, `"kind":"decision"`) {
		t.Fatalf("the route's answer carries no decision kind: %s", body)
	}
}
