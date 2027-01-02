package bridge

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// These tests pin the health route (legibility spec D8): it answers the
// controller's own health beside the daemon's pending restart, and a service
// that does not derive it says so with 404 rather than claiming a healthy
// factory.

func healthTestServer(t *testing.T, api FactoryAPI) *Server {
	t.Helper()
	fleet := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(api)
	return srv
}

// TestFactoryHealthRouteAnswersTheController proves a real service serves the
// scheduler it holds: one that has never run is waiting, not stopped.
func TestFactoryHealthRouteAnswersTheController(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	clock := newResilienceClock()
	controller := NewFactoryController(store, &loopEffects{store: store}, clock.now)
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, controller, fleet))

	resp := doReq(t, srv, http.MethodGet, "/api/factory/health", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("health answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryHealth
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode health: %v\n%s", err, resp.Body.String())
	}
	if got.Scheduler != factorySchedulerWaiting {
		t.Fatalf("scheduler = %q, want %q", got.Scheduler, factorySchedulerWaiting)
	}
	if got.Restart != nil {
		t.Fatalf("a daemon with no pending restart reported %+v", got.Restart)
	}
}

// TestFactoryHealthRouteCarriesAPendingRestart proves the daemon's own restart
// rides in the same read, so a client can say both in one poll.
func TestFactoryHealthRouteCarriesAPendingRestart(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	fleet.setOwnRestart(&DaemonRestart{Reasons: []string{"new build"}, WaitingFor: "a running turn"})
	controller := NewFactoryController(store, &loopEffects{store: store}, time.Now)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, controller, fleet))

	resp := doReq(t, srv, http.MethodGet, "/api/factory/health", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("health answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryHealth
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode health: %v\n%s", err, resp.Body.String())
	}
	if got.Restart == nil {
		t.Fatal("the pending restart was not served")
	}
	if got.Restart.WaitingFor != "a running turn" {
		t.Fatalf("waitingFor = %q, want %q", got.Restart.WaitingFor, "a running turn")
	}
}

// TestFactoryHealthRouteWithoutAReaderIs404 proves a service that only serves
// the journal routes answers 404: a newer client reads that as "this bridge
// does not say", which is not the same as a healthy factory.
func TestFactoryHealthRouteWithoutAReaderIs404(t *testing.T) {
	srv := healthTestServer(t, &statuslessFactoryAPI{items: []FactoryItem{{ID: "item-1"}}})
	resp := doReq(t, srv, http.MethodGet, "/api/factory/health", nil, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("health answered %d %s, want 404", resp.Code, resp.Body.String())
	}
}
