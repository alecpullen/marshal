package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestFactoryWorkerRouteNamesTheWorkersRole(t *testing.T) {
	cases := []struct {
		name  string
		route string
		role  string
		want  string
	}{
		{"implementer", `{"profile":"single","overrides":{"implementer":"p/a"}}`, "implementer", `{"overrides":{"implementer":"p/a"},"profile":"single","role":"implementer"}`},
		{"reviewer", `{"profile":"single","overrides":{"reviewer":"p/b","implementer":"p/b"}}`, "reviewer", `{"overrides":{"reviewer":"p/b","implementer":"p/b"},"profile":"single","role":"reviewer"}`},
		{"the role the approval carried is replaced by the worker's", `{"profile":"single","role":"planner"}`, "reviewer", `{"profile":"single","role":"reviewer"}`},
		{"absent", ``, "reviewer", ``},
		{"null", `null`, "reviewer", ``},
		{"not an object", `"single"`, "reviewer", `"single"`},
		{"no worker role", `{"model":"test/single"}`, "", `{"model":"test/single"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := factoryWorkerRoute(json.RawMessage(tc.route), tc.role)
			if string(got) != tc.want {
				t.Fatalf("route = %s, want %s", got, tc.want)
			}
		})
	}
}

// sentRouting is the routing member of the last frame of a method.
func sentRouting(t *testing.T, tr *captureTransport, method string) map[string]any {
	t.Helper()
	tr.mu.Lock()
	frames := append([]capturedFrame(nil), tr.seen...)
	tr.mu.Unlock()
	var params map[string]any
	for _, frame := range frames {
		if frame.method != method {
			continue
		}
		params = nil
		if err := json.Unmarshal([]byte(frame.params), &params); err != nil {
			t.Fatalf("decode %s params: %v", method, err)
		}
	}
	if params == nil {
		t.Fatalf("no %s frame was sent: %+v", method, frames)
	}
	routing, _ := params["routing"].(map[string]any)
	return routing
}

// routedParkedWorker is a parked factory implementer whose item's approval
// froze both routes, with the factory controller attached so the fleet can
// read them.
func routedParkedWorker(t *testing.T) (*Fleet, FactoryItem, FactoryWorker) {
	t.Helper()
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	f.git = nil // the retained checkout is a fixture, not a repository
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.ws.Agent(w.AgentID)
	a.FactoryItemID = i.ID
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	approvals := loopItem().Approvals
	approvals[0].Config.ImplementerRouting = json.RawMessage(`{"profile":"single","overrides":{"implementer":"p/impl"}}`)
	approvals[0].Config.ReviewerRouting = json.RawMessage(`{"profile":"single","overrides":{"reviewer":"p/rev"}}`)
	parked := w
	parked.Parked = true
	i, err = s.Update(i.ID, "prepare", i.Version, json.RawMessage(`{"kind":"prepare"}`), func(dst *FactoryItem) error {
		dst.State = "repairing"
		dst.Approvals = approvals
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{parked}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.SetFactoryController(NewFactoryController(s, nil, time.Now))
	return f, i, parked
}

// TestFactoryResumeRestoresTheSessionOnItsApprovedRoute: a parked worker comes
// back through session/load, which on its own starts a runtime that knows
// nothing of the route the session was created with. The load names it.
func TestFactoryResumeRestoresTheSessionOnItsApprovedRoute(t *testing.T) {
	f, _, parked := routedParkedWorker(t)
	tr := &captureTransport{}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if err := f.Resume(context.Background(), parked.AgentID); err != nil {
		t.Fatal(err)
	}
	routing := sentRouting(t, tr, "session/load")
	if routing["role"] != "implementer" {
		t.Fatalf("session/load routing = %v, want the implementer's route naming its role", routing)
	}
	overrides, _ := routing["overrides"].(map[string]any)
	if routing["profile"] != "single" || overrides["implementer"] != "p/impl" {
		t.Fatalf("session/load routing = %v, want the approved implementer route", routing)
	}
}

// TestFactoryFreshResumeStartsTheSessionOnItsApprovedRoute: the operator's
// attested retry opens a new session on the retained checkout, on the same
// route.
func TestFactoryFreshResumeStartsTheSessionOnItsApprovedRoute(t *testing.T) {
	f, item, parked := routedParkedWorker(t)
	tr := &captureTransport{}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if _, err := f.ResumeFactoryWorkerFresh(context.Background(), item, parked); err != nil {
		t.Fatal(err)
	}
	routing := sentRouting(t, tr, "session/new")
	overrides, _ := routing["overrides"].(map[string]any)
	if routing["role"] != "implementer" || overrides["implementer"] != "p/impl" {
		t.Fatalf("session/new routing = %v, want the approved implementer route naming its role", routing)
	}
}

// TestFactoryRestoreRouteIsTheWorkersOwnRole: each worker restores on the route
// its own role's approval froze, and nothing for an agent the factory does not
// own.
func TestFactoryRestoreRouteIsTheWorkersOwnRole(t *testing.T) {
	f, _, parked := routedParkedWorker(t)
	a, ok := f.ws.Agent(parked.AgentID)
	if !ok {
		t.Fatal("no agent")
	}
	if got := string(f.factoryRestoreRoute(a)); got != `{"overrides":{"implementer":"p/impl"},"profile":"single","role":"implementer"}` {
		t.Fatalf("implementer restore route = %s", got)
	}
	a.FactoryRole = "reviewer"
	if got := string(f.factoryRestoreRoute(a)); got != `{"overrides":{"reviewer":"p/rev"},"profile":"single","role":"reviewer"}` {
		t.Fatalf("reviewer restore route = %s", got)
	}
	a.FactoryItemID = ""
	if got := f.factoryRestoreRoute(a); got != nil {
		t.Fatalf("a non-factory agent restores with route %s", got)
	}
}

// TestFactorySpawnNamesEachWorkersRoleInItsRoute: the session/new a worker is
// started with carries the route its own role's approval froze, naming the
// role, so a reviewer's read-only turns run on the reviewer route.
func TestFactorySpawnNamesEachWorkersRoleInItsRoute(t *testing.T) {
	for _, role := range []string{"implementer", "reviewer"} {
		t.Run(role, func(t *testing.T) {
			bare := newBareRepoFixture(t)
			base := gitText(t, bare, "rev-parse", "main")
			ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
			if _, err := ws.Load(); err != nil {
				t.Fatal(err)
			}
			if err := ws.PutRepo(Repo{ID: "repo-1", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
				t.Fatal(err)
			}
			f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
			tr := &captureTransport{}
			f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
			t.Cleanup(f.Close)
			item := FactoryItem{
				ID:      "item-1",
				RepoID:  "repo-1",
				BaseSHA: base,
				Approvals: []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"), Config: FactoryConfig{
					RepoID:                   "repo-1",
					ProjectRoot:              t.TempDir(),
					TargetBranch:             "main",
					Native:                   true,
					ImplementerRouting:       json.RawMessage(`{"profile":"single","overrides":{"implementer":"p/impl"}}`),
					ReviewerRouting:          json.RawMessage(`{"profile":"single","overrides":{"reviewer":"p/rev"}}`),
					NoRequiredCIAcknowledged: true,
					MaxRounds:                5,
				}}},
				Rounds: []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: base}},
			}
			if _, err := f.SpawnFactoryWorker(context.Background(), item, role, "spawn-1"); err != nil {
				t.Fatal(err)
			}
			routing := sentRouting(t, tr, "session/new")
			overrides, _ := routing["overrides"].(map[string]any)
			wantPreset := "p/impl"
			if role == "reviewer" {
				wantPreset = "p/rev"
			}
			if routing["role"] != role || routing["profile"] != "single" || overrides[role] != wantPreset {
				t.Fatalf("session/new routing = %v, want the %s route naming its role", routing, role)
			}
		})
	}
}
