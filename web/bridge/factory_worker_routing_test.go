package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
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
		{"implementer", `{"profile":"single","overrides":{"implementer":"p/a"}}`, "implementer", `{"model":"p/a","role":"implementer"}`},
		{"reviewer", `{"profile":"single","overrides":{"reviewer":"p/b","implementer":"p/b"}}`, "reviewer", `{"model":"p/b","role":"reviewer"}`},
		{"the role the approval carried is replaced by the worker's", `{"profile":"single","role":"planner"}`, "reviewer", `{"role":"reviewer"}`},
		{"absent", ``, "reviewer", ``},
		{"null", `null`, "reviewer", ``},
		{"not an object", `"single"`, "reviewer", `"single"`},
		{"no worker role", `{"model":"test/single"}`, "", `{"model":"test/single"}`},
		{"a direct route keeps its model and gains the role", `{"model":"test/single"}`, "reviewer", `{"model":"test/single","role":"reviewer"}`},
		{"a direct route keeps its thinking level too", `{"model":"test/single","thinking":"low"}`, "implementer", `{"model":"test/single","role":"implementer","thinking":"low"}`},
		{"a preset-era route's thinking level survives resolution", `{"profile":"p","thinking":"high","overrides":{"reviewer":"a/b"}}`, "reviewer", `{"model":"a/b","thinking":"high","role":"reviewer"}`},
		{"the overrides name only the other role", `{"profile":"single","overrides":{"implementer":"p/a"}}`, "reviewer", `{"role":"reviewer"}`},
		{"no overrides at all", `{"profile":"single"}`, "implementer", `{"role":"implementer"}`},
		{"the override is not a provider/model reference", `{"profile":"single","overrides":{"reviewer":"glm-5.4"}}`, "reviewer", `{"role":"reviewer"}`},
		{"the override's provider is not a token", `{"profile":"single","overrides":{"reviewer":"bad provider/x"}}`, "reviewer", `{"role":"reviewer"}`},
		{"the override is empty", `{"profile":"single","overrides":{"reviewer":""}}`, "reviewer", `{"role":"reviewer"}`},
		{"the override names no model", `{"profile":"single","overrides":{"reviewer":"p/"}}`, "reviewer", `{"role":"reviewer"}`},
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

// assertCanonicalWorkerRoute checks the routing a session is sent: it names the
// worker's role, runs on wantModel (or states no model at all when wantModel is
// empty, which leaves the engine on models.default), and carries none of the
// preset era's keys — the engine's routing param decodes only model, thinking
// and role, so a stale key would be dropped silently all over again.
func assertCanonicalWorkerRoute(t *testing.T, routing map[string]any, role, wantModel string) {
	t.Helper()
	if routing == nil {
		t.Fatalf("no routing was sent, want the %s route", role)
	}
	if routing["role"] != role {
		t.Fatalf("routing = %v, want the %s role", routing, role)
	}
	if model, _ := routing["model"].(string); model != wantModel {
		t.Fatalf("routing = %v, want model %q", routing, wantModel)
	}
	for _, key := range []string{"profile", "overrides"} {
		if _, ok := routing[key]; ok {
			t.Fatalf("routing = %v, want the canonical shape: %q is not read by the wire", routing, key)
		}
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
	return routedParkedWorkerWith(t, nil)
}

// routedParkedWorkerWith is routedParkedWorker with the item's first approval
// config changed by edit before the approval is stored.
func routedParkedWorkerWith(t *testing.T, edit func(*FactoryConfig)) (*Fleet, FactoryItem, FactoryWorker) {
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
	if edit != nil {
		edit(&approvals[0].Config)
	}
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
	assertCanonicalWorkerRoute(t, routing, "implementer", "p/impl")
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
	assertCanonicalWorkerRoute(t, routing, "implementer", "p/impl")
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
	if got := string(f.factoryRestoreRoute(a)); got != `{"model":"p/impl","role":"implementer"}` {
		t.Fatalf("implementer restore route = %s", got)
	}
	a.FactoryRole = "reviewer"
	if got := string(f.factoryRestoreRoute(a)); got != `{"model":"p/rev","role":"reviewer"}` {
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
			wantModel := "p/impl"
			if role == "reviewer" {
				wantModel = "p/rev"
			}
			assertCanonicalWorkerRoute(t, routing, role, wantModel)
		})
	}
}

func TestFactoryFollowUpReviewerRoutingLifecycle(t *testing.T) {
	bare := newBareRepoFixture(t)
	base := gitText(t, bare, "rev-parse", "main")
	r1Route := json.RawMessage(`{"model":"test/frontier-review"}`)
	r2Route := json.RawMessage(`{"model":"test/flash-review"}`)
	implRoute := json.RawMessage(`{"model":"test/impl"}`)

	newItem := func(followUp json.RawMessage) FactoryItem {
		return FactoryItem{
			ID:      "item-1",
			RepoID:  "repo-1",
			BaseSHA: base,
			Approvals: []FactoryApproval{{
				Revision: 1,
				Plan:     "plan",
				Spec:     "spec",
				PlanHash: FactoryPlanHash("plan", "spec"),
				Config: FactoryConfig{
					RepoID:                   "repo-1",
					ProjectRoot:              t.TempDir(),
					TargetBranch:             "main",
					Native:                   true,
					ImplementerRouting:       implRoute,
					ReviewerRouting:          r1Route,
					FollowUpReviewerRouting:  followUp,
					NoRequiredCIAcknowledged: true,
					MaxRounds:                5,
				},
			}},
			Rounds: []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: base}},
		}
	}

	spawnModel := func(t *testing.T, item FactoryItem, effectID string) string {
		t.Helper()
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
		if _, err := f.SpawnFactoryWorker(context.Background(), item, "reviewer", effectID); err != nil {
			t.Fatal(err)
		}
		routing := sentRouting(t, tr, "session/new")
		if routing["role"] != "reviewer" {
			t.Fatalf("session/new routing role = %v, want reviewer", routing["role"])
		}
		model, _ := routing["model"].(string)
		return model
	}

	t.Run("unset followUpReviewerRouting falls back to reviewerRouting for R1 and R2+", func(t *testing.T) {
		item := newItem(nil)
		if got := spawnModel(t, item, "spawn-r1"); got != "test/frontier-review" {
			t.Fatalf("R1 model = %q, want test/frontier-review", got)
		}
		item.Rounds[0].Review = &FactoryReport{Outcome: "complete", BaseSHA: base, HeadSHA: base, InputsAccessible: true}
		item.Rounds = append(item.Rounds, FactoryRound{Number: 2, ApprovalRevision: 1, HeadSHA: base})
		if got := spawnModel(t, item, "spawn-r2"); got != "test/frontier-review" {
			t.Fatalf("R2 model without followUpReviewerRouting = %q, want test/frontier-review", got)
		}
	})

	t.Run("set followUpReviewerRouting routes R1 to reviewerRouting, R2+ to followUp, and resets on new approval revision", func(t *testing.T) {
		item := newItem(r2Route)
		if got := spawnModel(t, item, "spawn-r1"); got != "test/frontier-review" {
			t.Fatalf("R1 model = %q, want test/frontier-review", got)
		}

		// A needs_input review in R1 is not complete, so retrying/re-spawning R1 still uses reviewerRouting.
		item.Rounds[0].Review = &FactoryReport{Outcome: "needs_input", Question: "which?", Reason: "scope"}
		if got := spawnModel(t, item, "spawn-r1-retry"); got != "test/frontier-review" {
			t.Fatalf("R1 after needs_input model = %q, want test/frontier-review", got)
		}

		// Once R1 completes under revision 1, R2 uses followUpReviewerRouting.
		item.Rounds[0].Review = &FactoryReport{Outcome: "complete", BaseSHA: base, HeadSHA: base, InputsAccessible: true}
		item.Rounds = append(item.Rounds, FactoryRound{Number: 2, ApprovalRevision: 1, HeadSHA: base})
		if got := spawnModel(t, item, "spawn-r2"); got != "test/flash-review" {
			t.Fatalf("R2 model = %q, want test/flash-review", got)
		}

		// R3 under the same approval revision also uses followUpReviewerRouting.
		item.Rounds[1].Review = &FactoryReport{Outcome: "complete", BaseSHA: base, HeadSHA: base, InputsAccessible: true}
		item.Rounds = append(item.Rounds, FactoryRound{Number: 3, ApprovalRevision: 1, HeadSHA: base})
		if got := spawnModel(t, item, "spawn-r3"); got != "test/flash-review" {
			t.Fatalf("R3 model = %q, want test/flash-review", got)
		}

		// A new approval revision (revision 2) resets to reviewerRouting for its first review,
		// then uses followUpReviewerRouting again once revision 2 has a completed review.
		rev2 := item.Approvals[0]
		rev2.Revision = 2
		item.Approvals = append(item.Approvals, rev2)
		item.Rounds[2].ApprovalRevision = 2
		if got := spawnModel(t, item, "spawn-rev2-r1"); got != "test/frontier-review" {
			t.Fatalf("rev 2 first review model = %q, want test/frontier-review", got)
		}
		item.Rounds[2].Review = &FactoryReport{Outcome: "complete", BaseSHA: base, HeadSHA: base, InputsAccessible: true}
		item.Rounds = append(item.Rounds, FactoryRound{Number: 4, ApprovalRevision: 2, HeadSHA: base})
		if got := spawnModel(t, item, "spawn-rev2-r2"); got != "test/flash-review" {
			t.Fatalf("rev 2 follow-up review model = %q, want test/flash-review", got)
		}
	})

	t.Run("restore route and fresh resume use followUpReviewerRouting for R2+", func(t *testing.T) {
		f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
		f.git = nil
		if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
			t.Fatal(err)
		}
		s, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		created, err := s.Create(factoryReq(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		a, ok := f.ws.Agent(w.AgentID)
		if !ok {
			t.Fatal("missing agent")
		}
		a.FactoryItemID = created.ID
		a.FactoryRole = "reviewer"
		if err := f.ws.PutAgent(a); err != nil {
			t.Fatal(err)
		}
		approvals := loopItem().Approvals
		approvals[0].Config.ImplementerRouting = implRoute
		approvals[0].Config.ReviewerRouting = r1Route
		approvals[0].Config.FollowUpReviewerRouting = r2Route
		parked := w
		parked.Role = "reviewer"
		parked.Parked = true
		updated, err := s.Update(created.ID, "r2-setup", created.Version, json.RawMessage(`{"kind":"r2"}`), func(dst *FactoryItem) error {
			dst.State = "reviewing"
			dst.Approvals = approvals
			dst.Branch = "marshal/factory/" + dst.ID
			dst.BaseSHA = "base"
			dst.Rounds = []FactoryRound{
				{Number: 1, ApprovalRevision: 1, HeadSHA: "h1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "b", HeadSHA: "h1", InputsAccessible: true}},
				{Number: 2, ApprovalRevision: 1, HeadSHA: "h2"},
			}
			dst.Workers = []FactoryWorker{parked}
			return nil
		}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		f.SetFactoryController(NewFactoryController(s, nil, time.Now))
		if got := string(f.factoryRestoreRoute(a)); got != `{"model":"test/flash-review","role":"reviewer"}` {
			t.Fatalf("restore route for R2 = %s, want test/flash-review", got)
		}
		tr := &captureTransport{}
		f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
		if _, err := f.ResumeFactoryWorkerFresh(context.Background(), updated, parked); err != nil {
			t.Fatal(err)
		}
		routing := sentRouting(t, tr, "session/new")
		if routing["model"] != "test/flash-review" || routing["role"] != "reviewer" {
			t.Fatalf("fresh resume routing = %v, want test/flash-review", routing)
		}
	})

	t.Run("new approval revision after R2 failure detects route change from followUp back to reviewerRouting", func(t *testing.T) {
		now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
		item := newItem(r2Route)
		item.State = "reviewing"
		item.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, HeadSHA: "h1", Review: &FactoryReport{Outcome: "complete", BaseSHA: base, HeadSHA: "h1", InputsAccessible: true}},
			{Number: 2, ApprovalRevision: 1, HeadSHA: "h2"},
		}
		item.Workers = []FactoryWorker{{AgentID: "rev-2", Role: "reviewer", ApprovalRevision: 1, Parked: true}}
		item.Effects = []FactoryEffect{{ID: "e-park", Kind: "park", WorkerRole: "reviewer", ApprovalRevision: 1, ResumeTo: "review", Status: "completed"}}
		// Retry changes only implementerRouting, appending approval revision 2.
		// Because rev 1's R2 worker ran on followUpReviewerRouting and rev 2's first review runs on reviewerRouting,
		// factoryReviewerRouteChanged must spawn a fresh reviewer rather than resuming the R2 worker.
		rev2 := item.Approvals[0]
		rev2.Revision = 2
		rev2.Config.ImplementerRouting = json.RawMessage(`{"model":"test/impl-2"}`)
		item.Approvals = append(item.Approvals, rev2)

		if !factoryReviewerRouteChanged(item, 1) {
			t.Fatal("factoryReviewerRouteChanged(item, 1) = false, want true when moving from rev 1 follow-up route to rev 2 first-review route")
		}
		_, e, err := AdvanceFactory(item, FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.ApprovalRevision != 2 {
			t.Fatalf("effect = %+v, want fresh reviewer spawn on revision 2", e)
		}
	})
}

// TestFactoryResumeRestoresTheApprovedMode: an implementer approved with Auto
// is loaded in Act without Auto, and no verify key, as its spawn sends none.
func TestFactoryResumeRestoresTheApprovedMode(t *testing.T) {
	f, _, parked := routedParkedWorkerWith(t, func(c *FactoryConfig) { c.ImplementerAuto = true })
	tr := &captureTransport{}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if err := f.Resume(context.Background(), parked.AgentID); err != nil {
		t.Fatal(err)
	}
	policy := sentPolicy(t, tr, "session/load")
	if policy == nil {
		t.Fatal("session/load carried no policy")
	}
	if policy["mode"] != "act" || policy["auto"] != false {
		t.Fatalf("policy = %v, want act with Auto off", policy)
	}
	if _, ok := policy["verify"]; ok {
		t.Fatalf("policy = %v, an implementer sends no verify key", policy)
	}
}

// TestFactoryResumeRestoresAReviewerInAsk: a parked reviewer is loaded in Ask,
// with no Auto and the build-and-test grant.
func TestFactoryResumeRestoresAReviewerInAsk(t *testing.T) {
	f, _, parked := routedParkedWorkerWith(t, func(c *FactoryConfig) { c.ImplementerAuto = true })
	a, ok := f.ws.Agent(parked.AgentID)
	if !ok {
		t.Fatal("no agent")
	}
	a.FactoryRole = "reviewer"
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	tr := &captureTransport{}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if err := f.Resume(context.Background(), parked.AgentID); err != nil {
		t.Fatal(err)
	}
	policy := sentPolicy(t, tr, "session/load")
	if policy == nil {
		t.Fatal("session/load carried no policy")
	}
	if policy["mode"] != "ask" || policy["auto"] != false || policy["verify"] != true {
		t.Fatalf("policy = %v, want ask, auto off, verify", policy)
	}
}

// TestFactoryResumeKeepsAutoOff: an approval without Auto restores it as an
// explicit false, not as an absent key the agent would read as its default.
func TestFactoryResumeKeepsAutoOff(t *testing.T) {
	f, _, parked := routedParkedWorkerWith(t, func(c *FactoryConfig) { c.ImplementerAuto = false })
	tr := &captureTransport{}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if err := f.Resume(context.Background(), parked.AgentID); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	var raw string
	for _, frame := range tr.seen {
		if frame.method == "session/load" {
			raw = frame.params
		}
	}
	tr.mu.Unlock()
	if !strings.Contains(raw, `"auto":false`) {
		t.Fatalf("session/load params %s carry no explicit auto false", raw)
	}
}

// TestARestoredOrdinaryAgentSendsNoPolicy: an agent that is not a factory worker
// is loaded with no policy, as before.
func TestARestoredOrdinaryAgentSendsNoPolicy(t *testing.T) {
	f, _, parked := routedParkedWorker(t)
	a, ok := f.ws.Agent(parked.AgentID)
	if !ok {
		t.Fatal("no agent")
	}
	a.FactoryItemID = ""
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	tr := &captureTransport{}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if err := f.Resume(context.Background(), parked.AgentID); err != nil {
		t.Fatal(err)
	}
	if policy := sentPolicy(t, tr, "session/load"); policy != nil {
		t.Fatalf("an ordinary agent's load carried policy %v", policy)
	}
}

// TestAFreshResumeSendsTheSameMode: the attested fresh resume opens its new
// session in the same mode a spawn gives that role.
func TestAFreshResumeSendsTheSameMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		role string
		auto bool
		want map[string]any
	}{
		{"implementer with auto", "implementer", true, map[string]any{"mode": "act", "auto": false}},
		{"implementer without auto", "implementer", false, map[string]any{"mode": "act", "auto": false}},
		{"reviewer", "reviewer", true, map[string]any{"mode": "ask", "auto": false, "verify": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, item, parked := routedParkedWorkerWith(t, func(c *FactoryConfig) { c.ImplementerAuto = tc.auto })
			a, ok := f.ws.Agent(parked.AgentID)
			if !ok {
				t.Fatal("no agent")
			}
			a.FactoryRole = tc.role
			if err := f.ws.PutAgent(a); err != nil {
				t.Fatal(err)
			}
			parked.Role = tc.role
			tr := &captureTransport{}
			f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
			if _, err := f.ResumeFactoryWorkerFresh(context.Background(), item, parked); err != nil {
				t.Fatal(err)
			}
			policy := sentPolicy(t, tr, "session/new")
			if policy == nil {
				t.Fatal("session/new carried no policy")
			}
			if !reflect.DeepEqual(policy, tc.want) {
				t.Fatalf("policy = %v, want %v", policy, tc.want)
			}
		})
	}
}

// TestAProcessRestartRestoresTheMode: after a load that names a policy, a
// restart's resume sends the same policy, and none for a session that has none.
func TestAProcessRestartRestoresTheMode(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{"session/load": json.RawMessage(`{}`)}}
	child := &Child{Transport: tr}
	if err := child.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(child.Stop)
	reg := NewRegistry(child)
	ctx, cancel := testContext(t)
	defer cancel()
	want := &sessionPolicy{Mode: "ask", Auto: boolPtr(false), Verify: boolPtr(true)}
	if err := reg.LoadFleetRoutedOCR(ctx, AgentPath("/w"), "s-factory", nil, nil, want); err != nil {
		t.Fatalf("load factory session: %v", err)
	}
	if err := reg.LoadFleetRoutedOCR(ctx, AgentPath("/w"), "s-plain", nil, nil, nil); err != nil {
		t.Fatalf("load plain session: %v", err)
	}
	reg.resumeAll()

	resumed := map[string]map[string]any{}
	tr.mu.Lock()
	for _, frame := range tr.seen {
		if frame.method != "session/resume" {
			continue
		}
		var params map[string]any
		if err := json.Unmarshal([]byte(frame.params), &params); err != nil {
			t.Fatalf("decode session/resume: %v", err)
		}
		id, _ := params["sessionId"].(string)
		policy, _ := params["policy"].(map[string]any)
		resumed[id] = policy
	}
	tr.mu.Unlock()
	if got := resumed["s-factory"]; !reflect.DeepEqual(got, map[string]any{"mode": "ask", "auto": false, "verify": true}) {
		t.Fatalf("factory session resumed with policy %v", got)
	}
	if got, ok := resumed["s-plain"]; !ok || got != nil {
		t.Fatalf("plain session resumed with policy %v (present %v), want none", got, ok)
	}
}

// TestAPooledSeatRestoresWithoutAuto: an implementer the pool started on an
// agent is loaded in Act without Auto, and so is a worker on a model, even when
// the item's ImplementerAuto is true.
func TestAPooledSeatRestoresWithoutAuto(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	created, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	approvals := loopItem().Approvals
	approvals[0].Config.ImplementerAuto = true
	seat := FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}
	item, err := s.Update(created.ID, "prepare", created.Version, json.RawMessage(`{"kind":"prepare"}`), func(dst *FactoryItem) error {
		dst.State = "repairing"
		dst.Approvals = approvals
		dst.Effects = []FactoryEffect{{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", PoolRoute: &seat}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fx.f.SetFactoryController(NewFactoryController(s, nil, time.Now))

	seated := Agent{FactoryItemID: item.ID, FactoryRole: "implementer", FactorySpawnEffectID: "spawn-1"}
	if got := fx.f.factoryRestorePolicy(seated); got == nil || got.Auto == nil || *got.Auto || got.Mode != "act" {
		t.Fatalf("a pooled seat's restore policy = %+v, want act with Auto off", got)
	}
	modelled := Agent{FactoryItemID: item.ID, FactoryRole: "implementer", FactorySpawnEffectID: "spawn-2"}
	if got := fx.f.factoryRestorePolicy(modelled); got == nil || got.Auto == nil || *got.Auto || got.Mode != "act" {
		t.Fatalf("a model worker's restore policy = %+v, want act with Auto off", got)
	}
}
