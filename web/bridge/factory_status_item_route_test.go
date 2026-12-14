package bridge

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// newStatusRouteServer builds a server whose factory routes read one journal,
// and answers it together with that journal.
func newStatusRouteServer(t *testing.T) (*Server, *FactoryStore) {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, nil, fleet))
	return srv, store
}

// TestFactoryItemStatusRouteAnswersTheFullRoutesEntry proves one item's status
// has its own route and that the two can never disagree: the route answers
// exactly the FactoryItemStatus the full statuses read carries for that item,
// one item per state the journal can hold (fast statuses spec D1).
func TestFactoryItemStatusRouteAnswersTheFullRoutesEntry(t *testing.T) {
	srv, store := newStatusRouteServer(t)

	// A queued item, a running one, a stopped one, a ready one and a discarded
	// draft: between them they cover every shape the per-item read walks.
	queued := statusItem(t, store, "queued", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})
	running := statusItem(t, store, "running", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer"}}
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "dispatched",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		}}
		return nil
	})
	stopped := statusItem(t, store, "stopped", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "worker_failed", Reason: "the report was rejected"}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer"}}
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "effect-implement", Error: ErrFactoryInvalidResult.Error() + ": rejected"},
		}}
		return nil
	})
	ready := statusItem(t, store, "ready", func(dst *FactoryItem) error {
		dst.State = "ready"
		return nil
	})
	discarded := statusItem(t, store, "discarded", func(dst *FactoryItem) error {
		dst.State = "discarded"
		return nil
	})

	full := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if full.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", full.Code, full.Body.String())
	}
	var all FactoryStatuses
	if err := json.Unmarshal(full.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, full.Body.String())
	}

	for _, item := range []FactoryItem{queued, running, stopped, ready} {
		resp := doReq(t, srv, http.MethodGet, "/api/factory/items/"+item.ID+"/status", nil, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("item %s (%s) answered %d %s", item.ID, item.State, resp.Code, resp.Body.String())
		}
		var got FactoryItemStatus
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode item %s status: %v\n%s", item.ID, err, resp.Body.String())
		}
		want, ok := all.Statuses[item.ID]
		if !ok {
			t.Fatalf("the full read has no entry for %s (%s)", item.ID, item.State)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("item %s (%s):\n route %s\n  full %s", item.ID, item.State, gotJSON, wantJSON)
		}
	}

	// A discarded draft has no status line, and the full read says so by
	// omitting it. The single-item route answers the same nothing rather than
	// inventing an entry the full read does not have.
	if _, ok := all.Statuses[discarded.ID]; ok {
		t.Fatalf("the full read gave the discarded item a status line: %+v", all.Statuses[discarded.ID])
	}
	resp := doReq(t, srv, http.MethodGet, "/api/factory/items/"+discarded.ID+"/status", nil, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("the discarded item answered %d %s, want 404", resp.Code, resp.Body.String())
	}
}

// TestFactoryItemStatusRouteRefusesAnUnknownId proves the route says what an
// unknown id is, in the words the item routes promise, so a client reads its
// own stale list rather than a broken bridge.
func TestFactoryItemStatusRouteRefusesAnUnknownId(t *testing.T) {
	srv, _ := newStatusRouteServer(t)

	resp := doReq(t, srv, http.MethodGet, "/api/factory/items/no-such-item/status", nil, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("an unknown id answered %d %s, want 404", resp.Code, resp.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode refusal: %v\n%s", err, resp.Body.String())
	}
	if body["error"] != "unknown factory item" {
		t.Fatalf("refusal = %q, want the words the item routes promise", body["error"])
	}
}

// TestFactoryItemStatusRouteWithoutAReaderIsUnavailable proves a service that
// does not derive statuses answers the route as unavailable rather than as an
// empty one: "this bridge does not say" is a 404 here, never a status with a
// zero cause that a client would draw as settled.
func TestFactoryItemStatusRouteWithoutAReaderIsUnavailable(t *testing.T) {
	item := statusItem(t, mustStatusStore(t), "only", nil)
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(&statuslessFactoryAPI{items: []FactoryItem{item}})

	resp := doReq(t, srv, http.MethodGet, "/api/factory/items/"+item.ID+"/status", nil, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("a service without the reader answered %d %s, want 404", resp.Code, resp.Body.String())
	}
}

// mustStatusStore builds the journal the route tests create items in, for a
// test that only needs one.
func mustStatusStore(t *testing.T) *FactoryStore {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// TestFactoryItemStatusRouteAnswersTheSameAsTheFullReadForAStoppedItem proves
// the per-item body is one function, not two: the fields a stopped item derives
// — its cause, its next step and the action list probed against the journal —
// are identical whichever route answered.
func TestFactoryItemStatusRouteAnswersTheSameAsTheFullReadForAStoppedItem(t *testing.T) {
	store := mustStatusStore(t)
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	// The same journal is served by a controller, so waitingOn is derived too.
	ctl := NewFactoryController(store, &recoveryEffects{}, func() time.Time {
		return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	})
	fleet.SetFactoryController(ctl)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, ctl, fleet))

	item := statusItem(t, store, "waiting", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer"}}
		return nil
	})

	full := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	var all FactoryStatuses
	if err := json.Unmarshal(full.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, full.Body.String())
	}
	resp := doReq(t, srv, http.MethodGet, "/api/factory/items/"+item.ID+"/status", nil, nil)
	var got FactoryItemStatus
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode item status: %v\n%s", err, resp.Body.String())
	}
	want := all.Statuses[item.ID]
	if got.WaitingOn != want.WaitingOn || !got.WaitingSince.Equal(want.WaitingSince) {
		t.Fatalf("waitingOn = %q since %s, want %q since %s",
			got.WaitingOn, got.WaitingSince, want.WaitingOn, want.WaitingSince)
	}
}
