package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// statusItem creates one item in the store whose journal the status route reads,
// and returns the stored record so a test can name its id.
func statusItem(t *testing.T, s *FactoryStore, request string, mutate func(*FactoryItem) error) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	i, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if mutate == nil {
		return i
	}
	saved, err := s.Update(i.ID, request+"-fixture", i.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
		mutate(dst)
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestFactoryStatusesRouteAnswersEveryItem proves the route answers one status
// per item the factory holds, with the cause and the next step derived from the
// journal (legibility spec D1, D2, D4).
func TestFactoryStatusesRouteAnswersEveryItem(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, nil, fleet))

	// One item stopped because its worker's report was rejected, after a
	// completed implement: it continues into that round again, because the turn
	// never published a branch for a later step to read.
	stopped := statusItem(t, store, "stopped", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "worker_failed", Reason: "the report was rejected"}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer"}}
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "effect-implement", Error: ErrFactoryInvalidResult.Error() + ": factory: completed implementer report requires a narration"},
		}}
		return nil
	})
	// One item that never stopped: an empty cause is how a client tells the two
	// apart.
	queued := statusItem(t, store, "queued", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})

	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	if len(got.Statuses) != 2 {
		t.Fatalf("statuses = %d entries, want one per item: %+v", len(got.Statuses), got.Statuses)
	}
	stoppedStatus, ok := got.Statuses[stopped.ID]
	if !ok {
		t.Fatalf("the stopped item has no status: %+v", got.Statuses)
	}
	if stoppedStatus.Cause != factoryCauseReportRejected {
		t.Fatalf("cause = %q, want %q", stoppedStatus.Cause, factoryCauseReportRejected)
	}
	if stoppedStatus.Next != "implement" {
		t.Fatalf("next = %q, want the round the refused report never published", stoppedStatus.Next)
	}
	if queuedStatus, ok := got.Statuses[queued.ID]; !ok {
		t.Fatalf("the queued item has no status: %+v", got.Statuses)
	} else if queuedStatus.Cause != "" {
		t.Fatalf("a running item reported the cause %q", queuedStatus.Cause)
	}
}

// statuslessFactoryAPI is a factory service that only serves the journal
// routes: it implements FactoryAPI and nothing else, which is what an older or
// narrower transport looks like to the status route.
type statuslessFactoryAPI struct{ items []FactoryItem }

func (f *statuslessFactoryAPI) Create(FactoryCreate) (FactoryItem, error) {
	return FactoryItem{}, nil
}
func (f *statuslessFactoryAPI) Get(string) (FactoryItem, error) { return FactoryItem{}, nil }
func (f *statuslessFactoryAPI) List() []FactoryItem             { return f.items }
func (f *statuslessFactoryAPI) Command(context.Context, string, FactoryCommand) (FactoryItem, error) {
	return FactoryItem{}, nil
}
func (f *statuslessFactoryAPI) PrepareDraft(c FactoryCreate) (FactoryCreate, error) {
	return c, nil
}
func (f *statuslessFactoryAPI) CreateDraftAuthorized(FactoryCreate, FactoryCreate, factoryPrincipal) (FactoryItem, error) {
	return FactoryItem{}, nil
}
func (f *statuslessFactoryAPI) ReplaceDraftAuthorized(string, FactoryCreate, FactoryCreate, uint64, *string, factoryPrincipal) (FactoryItem, error) {
	return FactoryItem{}, nil
}
func (f *statuslessFactoryAPI) CommandAuthorized(context.Context, string, FactoryCommand, factoryPrincipal) (FactoryItem, error) {
	return FactoryItem{}, nil
}

// TestFactoryStatusesDeriveAtTheControllersClock proves the route derives each
// item's next step at the controller's clock rather than at a second instant of
// its own (legibility spec D1).
//
// The controller derives the same step from the same item when it decides
// whether a retry needs rounds, so the note a client prints under Retry and the
// rule that enforces it are read at one moment. Pinning the clock also makes
// the route's derivation testable, which the wall clock never was.
func TestFactoryStatusesDeriveAtTheControllersClock(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		return resilienceGoodObservation(it), nil
	})
	api := &factoryAPI{store: x.s, controller: x.c}
	if got := api.statusNow(); !got.Equal(x.clock.now()) {
		t.Fatalf("statuses derive at %s, want the controller's clock %s", got, x.clock.now())
	}
	// A clock that moves moves the route with it, which is what "the same
	// instant" means: a captured value at construction would pass the check
	// above and still answer at a stale time.
	x.clock.advance(90 * time.Minute)
	if got := api.statusNow(); !got.Equal(x.clock.now()) {
		t.Fatalf("statuses still derive at %s after the controller's clock moved to %s", got, x.clock.now())
	}
	// A transport with no controller keeps working: the wall clock is all it
	// has, and it is never the frozen fixture time.
	if got := (&factoryAPI{store: x.s}).statusNow(); time.Since(got) > time.Minute {
		t.Fatalf("a controllerless route derives at %s, which is not the wall clock", got)
	}
}

// TestFactoryStatusesRouteWithoutAReaderIsEmpty proves a service that does not
// derive statuses answers an empty map rather than a failure: a newer client
// reads it as "this bridge does not say", and the item routes keep working.
func TestFactoryStatusesRouteWithoutAReaderIsEmpty(t *testing.T) {
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(&statuslessFactoryAPI{items: []FactoryItem{{ID: "item-1"}}})

	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	if got.Statuses == nil {
		t.Fatalf("statuses = %s, want an empty map", resp.Body.String())
	}
	if len(got.Statuses) != 0 {
		t.Fatalf("a service without the reader answered %+v", got.Statuses)
	}
}
