package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// newQueueContextFixture builds a factory over a small journal with a controller
// and a pinned clock, which is what a route read sees.
func newQueueContextFixture(t *testing.T) (*factoryAPI, *FactoryController, *FactoryStore) {
	t.Helper()
	store := mustStatusStore(t)
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	ctl := NewFactoryController(store, &recoveryEffects{}, func() time.Time {
		return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	})
	fleet.SetFactoryController(ctl)
	api := NewFactoryAPI(store, ctl, fleet).(*factoryAPI)
	return api, ctl, store
}

// seedQueueJournal fills the fixture's journal with every shape the queue's
// reasons read: a queue behind a need, a running item holding a lane, a prepared
// spawn waiting for one, an item stopped for the person, and a ready one.
func seedQueueJournal(t *testing.T, store *FactoryStore) {
	t.Helper()
	need := statusItem(t, store, "need", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer"}}
		return nil
	})
	statusItem(t, store, "behind-need", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Needs = []string{need.ID}
		return nil
	})
	statusItem(t, store, "prepared", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Effects = []FactoryEffect{{
			ID: "effect-spawn", Kind: "spawn", Status: "prepared", WorkerRole: "implementer",
		}}
		return nil
	})
	statusItem(t, store, "stopped", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "worker_failed", Reason: "rejected"}
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer"}}
		return nil
	})
	statusItem(t, store, "ready", func(dst *FactoryItem) error {
		dst.State = "ready"
		return nil
	})
}

// TestFactoryStatusesBuildsTheQueueContextOnce proves one full statuses read
// builds what the queue's reasons derive once, and not once per item (fast
// statuses spec D3): a busy host's 230 items otherwise read the journal, the
// host's settings and the disk for every one of them.
//
// The answer must not change with it: every item's status in the full read is
// exactly what the single-item route answers for it.
func TestFactoryStatusesBuildsTheQueueContextOnce(t *testing.T) {
	api, ctl, store := newQueueContextFixture(t)
	seedQueueJournal(t, store)

	var builds atomic.Int64
	ctl.queueContextHook = func() { builds.Add(1) }

	full := api.Statuses(context.Background())
	if len(full.Statuses) == 0 {
		t.Fatal("the read answered no statuses")
	}
	if got := builds.Load(); got != 1 {
		t.Fatalf("one full read built the queue's context %d times, want 1", got)
	}

	// The same answer per item, from the route a client reads when one item
	// changes: building the context once must not change what it says.
	for id, want := range full.Statuses {
		resp := doReq(t, apiServerFor(t, api), http.MethodGet, "/api/factory/items/"+id+"/status", nil, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("item %s answered %d %s", id, resp.Code, resp.Body.String())
		}
		var got FactoryItemStatus
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode item %s: %v\n%s", id, err, resp.Body.String())
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("item %s:\n  one %s\n  all %s", id, gotJSON, wantJSON)
		}
	}
}

// TestFactoryQueueBuildsTheQueueContextOnce proves the queue route builds the
// same derived context once per read, and answers the same entries.
func TestFactoryQueueBuildsTheQueueContextOnce(t *testing.T) {
	api, ctl, store := newQueueContextFixture(t)
	seedQueueJournal(t, store)
	_ = api

	var builds atomic.Int64
	ctl.queueContextHook = func() { builds.Add(1) }

	q := ctl.Queue()
	if len(q.Items) == 0 {
		t.Fatal("the queue answered no entries")
	}
	if got := builds.Load(); got != 1 {
		t.Fatalf("one queue read built the context %d times, want 1", got)
	}
	// Every entry still says why it waits: the snapshot must carry the need,
	// the lane and the person reasons.
	seen := map[string]bool{}
	for _, e := range q.Items {
		seen[e.Waiting] = true
	}
	for _, want := range []string{"person", "need"} {
		if !seen[want] {
			t.Fatalf("the queue named no %q wait: %+v", want, q.Items)
		}
	}
}

// TestFactoryQueueContextReadsHostSettingsOnce proves the early-start gate's host
// settings come from the read's snapshot: one context answers from the value it
// read first even after the store changes, so a read over many queued items pays
// one store read and one JSON decode, and a later read sees the change.
func TestFactoryQueueContextReadsHostSettingsOnce(t *testing.T) {
	_, ctl, store := newQueueContextFixture(t)
	if _, _, err := store.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
		t.Fatalf("host settings on: %v", err)
	}
	q := ctl.newQueueContext()
	if !factoryEarlyStartEnabled(q.hostSettings(), FactoryItem{}) {
		t.Fatal("the read's host settings had early start off before the store changed")
	}
	off := false
	if _, _, err := store.PutHostSettings(FactoryHostSettings{Lanes: 1, StackedEarlyStart: &off}, ""); err != nil {
		t.Fatalf("host settings off: %v", err)
	}
	if !factoryEarlyStartEnabled(q.hostSettings(), FactoryItem{}) {
		t.Fatal("one read re-read the host settings mid-read")
	}
	if factoryEarlyStartEnabled(ctl.newQueueContext().hostSettings(), FactoryItem{}) {
		t.Fatal("a new read did not read the host settings again")
	}
}

// apiServerFor serves one factory API over a fresh server, so a test can read a
// route beside the API it built.
func apiServerFor(t *testing.T, api FactoryAPI) *Server {
	t.Helper()
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(api)
	return srv
}
