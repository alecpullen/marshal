package bridge

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// priorityHTTPFixture is a factory fixture whose project states the target
// branch and routing a create needs, so a test can make approved items through
// the controller and then move them with the batch route.
func priorityHTTPFixture(t *testing.T) (*factoryDefaultsFixture, *FactoryController) {
	t.Helper()
	f := discardHTTPFixture(t)
	concrete, ok := f.api.(*factoryAPI)
	if !ok || concrete.controller == nil {
		t.Fatal("the fixture's factory API has no controller")
	}
	return f, concrete.controller
}

// priorityRouteBody posts one batch priority move and answers the decoded body
// and status, so a test reads what a client reads.
func priorityRouteBody(t *testing.T, f *factoryDefaultsFixture, body FactorySetPriorityRequest) (int, map[string]any) {
	t.Helper()
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/priority", body, f.headers())
	var decoded map[string]any
	if rec.Body.Len() > 0 {
		decodeBody(t, rec, &decoded)
	}
	return rec.Code, decoded
}

// priorityItems answers the batch result's items as typed values.
func priorityItems(t *testing.T, body map[string]any) []FactoryItem {
	t.Helper()
	raw, ok := body["items"]
	if !ok {
		t.Fatalf("the route answered %v, want an items list", body)
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var items []FactoryItem
	if err := json.Unmarshal(encoded, &items); err != nil {
		t.Fatalf("decode the answered items: %v", err)
	}
	return items
}

// TestFactoryPriorityRouteMovesAGroupAndKeepsItsOrder proves the batch route
// moves a whole selection in one call and preserves the order its members read
// in, which is what makes "mark this programme high" one request rather than
// five rank calls (design D5).
func TestFactoryPriorityRouteMovesAGroupAndKeepsItsOrder(t *testing.T) {
	f, c := priorityHTTPFixture(t)
	clock := &scheduleClock{at: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	first := queueItem(t, c, f.store, "first", clock.advance(time.Minute))
	second := queueItem(t, c, f.store, "second", clock.advance(time.Minute))
	third := queueItem(t, c, f.store, "third", clock.advance(time.Minute))

	code, body := priorityRouteBody(t, f, FactorySetPriorityRequest{
		RequestID: "raise-the-programme",
		Priority:  contract.FactoryPriorityHigh,
		Reason:    "drop everything else",
		Items: []FactorySetPriorityItem{
			{ID: first.ID, ExpectedVersion: first.Version},
			{ID: second.ID, ExpectedVersion: second.Version},
			{ID: third.ID, ExpectedVersion: third.Version},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("priority route: status %d, body %v", code, body)
	}
	items := priorityItems(t, body)
	if len(items) != 3 {
		t.Fatalf("the route answered %d items, want three", len(items))
	}
	ranks := make([]string, len(items))
	for at, want := range []FactoryItem{first, second, third} {
		got := items[at]
		if got.ID != want.ID {
			t.Fatalf("item %d is %s, want %s in the request's order", at, got.ID, want.ID)
		}
		if got.Priority != contract.FactoryPriorityHigh {
			t.Fatalf("item %s priority = %q, want high", got.ID, got.Priority)
		}
		if got.Version != want.Version+1 {
			t.Fatalf("item %s version = %d, want one more than %d", got.ID, got.Version, want.Version)
		}
		ranks[at] = got.Rank
	}
	// The relative order is what the request was for: the plans stay in the
	// order they were submitted inside the tier they moved to.
	for at := 1; at < len(ranks); at++ {
		if ranks[at] <= ranks[at-1] {
			t.Fatalf("ranks = %v, want the group's order preserved after the move", ranks)
		}
	}
	last := items[0].History[len(items[0].History)-1]
	if last.Kind != "priority_changed" || last.Message != "normal -> high: drop everything else" {
		t.Fatalf("history event = %+v, want the move and its reason", last)
	}

	// Read back through the get route, which is what a client showing the item
	// does.
	for _, want := range []FactoryItem{first, second, third} {
		if got := readItem(t, f, want.ID); got.Priority != contract.FactoryPriorityHigh {
			t.Fatalf("item %s reads %q after the move, want high", want.ID, got.Priority)
		}
	}
}

// TestFactoryPriorityRouteRefusesAStaleVersionAndWritesNothing proves the whole
// request is checked before the first record is appended: one stale version
// refuses it, and no item moves (design D5).
func TestFactoryPriorityRouteRefusesAStaleVersionAndWritesNothing(t *testing.T) {
	f, c := priorityHTTPFixture(t)
	clock := &scheduleClock{at: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	first := queueItem(t, c, f.store, "first", clock.advance(time.Minute))
	second := queueItem(t, c, f.store, "second", clock.advance(time.Minute))

	code, body := priorityRouteBody(t, f, FactorySetPriorityRequest{
		RequestID: "stale-batch",
		Priority:  contract.FactoryPriorityLow,
		Items: []FactorySetPriorityItem{
			{ID: first.ID, ExpectedVersion: first.Version},
			{ID: second.ID, ExpectedVersion: second.Version + 7},
		},
	})
	if code != http.StatusConflict {
		t.Fatalf("stale version: status %d, body %v, want a conflict", code, body)
	}
	if body["itemId"] != second.ID {
		t.Fatalf("the refusal names %v, want the item that moved on (%s)", body["itemId"], second.ID)
	}
	if body["stale"] != true {
		t.Fatalf("the refusal = %v, want it marked stale", body)
	}
	for _, want := range []FactoryItem{first, second} {
		got := readItem(t, f, want.ID)
		if got.Priority != "" || got.Version != want.Version {
			t.Fatalf("item %s moved despite the refusal: priority=%q version=%d", want.ID, got.Priority, got.Version)
		}
	}
}

// TestFactoryPriorityRouteRefusesBadRequests pins the shape refusals: a tier
// outside the vocabulary is invalid input, and one item named twice is a
// conflict rather than being written twice.
func TestFactoryPriorityRouteRefusesBadRequests(t *testing.T) {
	f, c := priorityHTTPFixture(t)
	clock := &scheduleClock{at: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	item := queueItem(t, c, f.store, "only", clock.advance(time.Minute))

	code, body := priorityRouteBody(t, f, FactorySetPriorityRequest{
		RequestID: "bad-tier",
		Priority:  "critical",
		Items:     []FactorySetPriorityItem{{ID: item.ID, ExpectedVersion: item.Version}},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("unknown tier: status %d, body %v, want 400", code, body)
	}

	code, body = priorityRouteBody(t, f, FactorySetPriorityRequest{
		RequestID: "twice",
		Priority:  contract.FactoryPriorityHigh,
		Items: []FactorySetPriorityItem{
			{ID: item.ID, ExpectedVersion: item.Version},
			{ID: item.ID, ExpectedVersion: item.Version},
		},
	})
	if code != http.StatusConflict {
		t.Fatalf("duplicate item: status %d, body %v, want 409", code, body)
	}
	if got := readItem(t, f, item.ID); got.Priority != "" {
		t.Fatalf("a refused request moved the item to %q", got.Priority)
	}
}

// TestFactoryPriorityRouteReplaysOnARepeatedRequestID proves a client that
// retries after a lost answer is given the move it already made rather than a
// stale-version conflict: the derived per-item request ids are the journal's
// replay identity (design D5).
func TestFactoryPriorityRouteReplaysOnARepeatedRequestID(t *testing.T) {
	f, c := priorityHTTPFixture(t)
	clock := &scheduleClock{at: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	first := queueItem(t, c, f.store, "first", clock.advance(time.Minute))
	second := queueItem(t, c, f.store, "second", clock.advance(time.Minute))
	request := FactorySetPriorityRequest{
		RequestID: "retried-batch",
		Priority:  contract.FactoryPriorityUrgent,
		Items: []FactorySetPriorityItem{
			{ID: first.ID, ExpectedVersion: first.Version},
			{ID: second.ID, ExpectedVersion: second.Version},
		},
	}

	code, body := priorityRouteBody(t, f, request)
	if code != http.StatusOK {
		t.Fatalf("first call: status %d, body %v", code, body)
	}
	moved := priorityItems(t, body)

	// The same call again, with the versions the first call was made against.
	code, body = priorityRouteBody(t, f, request)
	if code != http.StatusOK {
		t.Fatalf("repeat call: status %d, body %v, want the first call's answer", code, body)
	}
	replayed := priorityItems(t, body)
	for at := range moved {
		if replayed[at].ID != moved[at].ID || replayed[at].Version != moved[at].Version || replayed[at].Rank != moved[at].Rank {
			t.Fatalf("repeat answered %+v, want the first call's %+v", replayed[at], moved[at])
		}
	}
	// A different call under the same request id is a conflict, not a replay.
	changed := request
	changed.Priority = contract.FactoryPriorityLow
	code, body = priorityRouteBody(t, f, changed)
	if code != http.StatusConflict {
		t.Fatalf("same id for a different move: status %d, body %v, want 409", code, body)
	}
}

// TestFactoryPriorityCarriesTheStudioActor proves the batch priority route
// journals its priority_changed event under the Studio actor, like the discard
// and sources/refresh routes already do (factory-polish R10).
func TestFactoryPriorityCarriesTheStudioActor(t *testing.T) {
	const header = "X-authentik-username"
	f, c := priorityHTTPFixture(t)
	// A unix web listener is one the identity header can be trusted on, so the
	// name in the header is the name the journal records.
	f.srv.SetWebIdentity(WebIdentity{Network: "unix", Header: header})
	clock := &scheduleClock{at: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	item := queueItem(t, c, f.store, "actor", clock.advance(time.Minute))

	headers := f.headers()
	headers[header] = "alice"
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/priority", FactorySetPriorityRequest{
		RequestID: "mark-with-actor",
		Priority:  contract.FactoryPriorityHigh,
		Items:     []FactorySetPriorityItem{{ID: item.ID, ExpectedVersion: item.Version}},
	}, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("priority route: status %d, body %s", rec.Code, rec.Body.String())
	}

	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatalf("read the moved item: %v", err)
	}
	for at := len(saved.History) - 1; at >= 0; at-- {
		event := saved.History[at]
		if event.Kind != "priority_changed" {
			continue
		}
		if event.Provenance == nil || event.Provenance.Actor == nil {
			t.Fatalf("the priority move names nobody: %+v", event)
		}
		if got := *event.Provenance.Actor; got.Kind != ActorPerson || got.Name != "alice" {
			t.Fatalf("the priority move is attributed to %+v, want person:alice", got)
		}
		return
	}
	t.Fatalf("the priority move journalled no priority_changed event: %+v", saved.History)
}
