package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func parkedFixture(t *testing.T, work json.RawMessage, signalErr error) (*Fleet, FactoryWorker, *captureTransport, string) {
	t.Helper()
	root := t.TempDir()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	// A factory worker spawns against a repo (factoryWorkers.spawn passes
	// RepoID), so it is a git-sourced agent and keeps a child of its own
	// (P4 D10 decision 2) rather than joining a project's child.
	a := Agent{ID: w.AgentID, Project: root, SessionID: w.SessionID, SourceKind: "git",
		FactoryItemID: "i1", FactoryRole: w.Role, FactorySpawnEffectID: w.SpawnEffectID}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": work}, signalErr: signalErr}
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.track(w.SessionID, AgentPath(root))
	f.runtimes[w.AgentID] = &agentRuntime{id: w.AgentID, root: root, sessionID: w.SessionID, child: c, reg: r}
	f.sessionAgent[w.SessionID] = w.AgentID
	if err := f.slots.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f, w, tr, root
}

func TestFactoryParkRetainsWorkspace(t *testing.T) {
	t.Run("confirmed idle retains workspace and restores session", func(t *testing.T) {
		f, w, _, root := parkedFixture(t, json.RawMessage(`{}`), nil)
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{w}})
		if err != nil || !obs.ActiveWorkKnown || !obs.WorkIdle {
			t.Fatalf("omitempty empty work must be known idle: %+v, %v", obs, err)
		}
		if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
			t.Fatal(err)
		}
		a, ok := f.ws.Agent(w.AgentID)
		if !ok || !a.FactoryParked || a.Project != root {
			t.Fatalf("saved agent lost: %+v", a)
		}
		if n, _ := f.slots.stats(); n != 0 {
			t.Fatalf("slot retained: %d", n)
		}
		f.newRuntime = func(Agent) (*Child, error) {
			return &Child{Transport: &captureTransport{results: map[string]json.RawMessage{"session/load": json.RawMessage(`{}`)}}}, nil
		}
		if err := f.Resume(context.Background(), w.AgentID); err != nil {
			t.Fatal(err)
		}
		a, _ = f.ws.Agent(w.AgentID)
		if a.FactoryParked {
			t.Fatal("resume did not clear parked flag")
		}
		if n, _ := f.slots.stats(); n != 1 {
			t.Fatalf("resumed slot count: %d", n)
		}
	})
	t.Run("active or unknown work refuses", func(t *testing.T) {
		for _, work := range []json.RawMessage{json.RawMessage(`null`), json.RawMessage(`{"items":null}`)} {
			f, w, _, _ := parkedFixture(t, work, nil)
			if err := f.ParkFactoryWorker(context.Background(), w); err == nil {
				t.Fatalf("parked with work %s", work)
			}
			obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{w}})
			if err != nil || obs.ActiveWorkKnown || obs.WorkIdle {
				t.Fatalf("observation claims known idle work %s: %+v, %v", work, obs, err)
			}
			if n, _ := f.slots.stats(); n != 1 {
				t.Fatalf("freed slot with work %s", work)
			}
		}
		f, w, _, _ := parkedFixture(t, json.RawMessage(`{"items":[{"id":"job"}]}`), nil)
		if err := f.ParkFactoryWorker(context.Background(), w); err == nil {
			t.Fatal("parked active work")
		}
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{w}})
		if err != nil || !obs.ActiveWorkKnown || obs.WorkIdle {
			t.Fatalf("active work observation: %+v, %v", obs, err)
		}
	})
	t.Run("unavailable work snapshot refuses", func(t *testing.T) {
		f, w, tr, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
		tr.errs = map[string]*rpcError{"session/end_work": {Code: -32000, Message: "unavailable"}}
		if err := f.ParkFactoryWorker(context.Background(), w); err == nil {
			t.Fatal("parked without work evidence")
		}
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{w}})
		if err != nil || obs.ActiveWorkKnown || obs.WorkIdle {
			t.Fatalf("unavailable work observation: %+v, %v", obs, err)
		}
	})
	t.Run("stop failure retains capacity", func(t *testing.T) {
		f, w, _, _ := parkedFixture(t, json.RawMessage(`{"items":[]}`), errors.New("stop failed"))
		if err := f.ParkFactoryWorker(context.Background(), w); err == nil {
			t.Fatal("stop failure ignored")
		}
		if n, _ := f.slots.stats(); n != 1 {
			t.Fatalf("freed slot after stop failure: %d", n)
		}
	})
}

func TestFactoryResumeLoadFailureRetainsWorkspaceAndCapacity(t *testing.T) {
	f, w, _, root := parkedFixture(t, json.RawMessage(`{"items":[]}`), nil)
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	f.newRuntime = func(Agent) (*Child, error) {
		return &Child{Transport: &captureTransport{errs: map[string]*rpcError{"session/load": {Code: -32000, Message: "cannot load"}}}}, nil
	}
	if err := f.Resume(context.Background(), w.AgentID); err == nil {
		t.Fatal("saved session load failure ignored")
	}
	if n, _ := f.slots.stats(); n != 0 {
		t.Fatalf("failed load retained slot: %d", n)
	}
	if _, err := f.runtimeForAgent(w.AgentID); err == nil {
		t.Fatal("failed load left live runtime addressable")
	}
	a, ok := f.ws.Agent(w.AgentID)
	if !ok || !a.FactoryParked || a.Project != root {
		t.Fatalf("retained workspace lost: %+v", a)
	}
	f.newRuntime = func(Agent) (*Child, error) {
		return &Child{Transport: &captureTransport{results: map[string]json.RawMessage{"session/load": json.RawMessage(`{}`)}}}, nil
	}
	if err := f.Resume(context.Background(), w.AgentID); err != nil {
		t.Fatalf("retry load: %v", err)
	}
}

func TestFactoryResumeLoadFailureStopUnconfirmed(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{"items":[]}`), nil)
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	f.newRuntime = func(Agent) (*Child, error) {
		return &Child{Transport: &captureTransport{errs: map[string]*rpcError{"session/load": {Code: -32000, Message: "cannot load"}}, signalErr: errors.New("stop failed")}}, nil
	}
	if err := f.Resume(context.Background(), w.AgentID); err == nil {
		t.Fatal("failed load and stop reported success")
	}
	if n, _ := f.slots.stats(); n != 1 {
		t.Fatalf("unconfirmed stop freed slot: %d", n)
	}
	if err := f.Resume(context.Background(), w.AgentID); err == nil {
		t.Fatal("uncertain runtime reported as successfully resumed")
	}
	a, _ := f.ws.Agent(w.AgentID)
	if !a.FactoryParked {
		t.Fatal("uncertain resumed worker marked active")
	}
}

func TestFactoryPromptFreshFinalAndStopReason(t *testing.T) {
	for _, tc := range []struct {
		name, reason                string
		fresh, emptyFinal, accepted bool
	}{
		{"new end turn", "end_turn", true, false, true},
		{"previous turn report", "end_turn", false, false, false},
		{"new empty final after old valid report", "end_turn", true, true, false},
		{"cancelled", "cancelled", true, false, false},
		{"max tokens", "max_tokens", true, false, false},
		{"unknown reason", "provider_limit", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, w, tr, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
			message := "```json\n{\"operationId\":\"op1\",\"outcome\":\"needs_input\",\"question\":\"Need input\",\"reason\":\"infrastructure_suspected\"}\n```"
			old, _ := json.Marshal(map[string]any{"nodes": []any{map[string]any{"id": "final:old", "kind": "final", "message": map[string]any{"content": message}}}})
			fresh, _ := json.Marshal(map[string]any{"nodes": []any{map[string]any{"id": "final:old", "kind": "final", "message": map[string]any{"content": message}}, map[string]any{"id": "final:new", "kind": "final", "message": map[string]any{"content": message}}}})
			if tc.emptyFinal {
				fresh, _ = json.Marshal(map[string]any{"nodes": []any{map[string]any{"id": "final:old", "kind": "final", "message": map[string]any{"content": message}}, map[string]any{"id": "final:new", "kind": "final"}}})
			}
			tr.stackResult = old
			tr.results = map[string]json.RawMessage{"session/prompt": json.RawMessage(`{"stopReason":"` + tc.reason + `"}`)}
			tr.onRequest = func(method string) error {
				if method == "session/prompt" && tc.fresh {
					tr.stackResult = fresh
				}
				return nil
			}
			item := FactoryItem{ID: "i1", Approvals: []FactoryApproval{{Plan: "plan", Spec: "spec"}}}
			effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &w}
			result, err := newFactoryWorkers(f).Execute(context.Background(), item, effect)
			if (err == nil) != tc.accepted {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tc.accepted && (result.Report == nil || result.Report.Outcome != "needs_input" || result.StopReason != "end_turn") {
				t.Fatalf("wrong accepted result: %+v", result)
			}
		})
	}
}

// factoryObservationIdle is the idle conjunction the safe boundary reads, stated
// as one value so a test asserts the whole of it rather than one flag.
func factoryObservationIdle(o FactoryObservation) bool {
	return o.RuntimeKnown && o.TurnIdle && o.ActiveWorkKnown && o.WorkIdle
}

// observerFixture is the smallest workspace Observe can read: a saved workspace
// file and the fleet over it, with no runtime started. It is enough for every
// shape whose workers are all parked, because a parked worker has no runtime.
func observerFixture(t *testing.T) (*Fleet, *Workspace) {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(f.Close)
	return f, ws
}

// observerWorker puts the agent a worker row names into the registry, which is
// the only thing Observe matches a row against.
func observerWorker(t *testing.T, ws *Workspace, w FactoryWorker, itemID string, parked bool) {
	t.Helper()
	err := ws.PutAgent(Agent{
		ID: w.AgentID, Project: t.TempDir(), SessionID: w.SessionID,
		OwnerID: DefaultOwnerID, Origin: OriginUI,
		FactoryItemID: itemID, FactoryRole: w.Role, FactorySpawnEffectID: w.SpawnEffectID,
		FactoryParked: parked,
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestFactoryWorkersObserveParkedShortcut drives the production Observe over
// real workspace agents and pins what its parked shortcut may claim.
//
// The shortcut exists because a parked worker has no runtime to contribute a
// turn or active-work reading, so when every worker the registry can account for
// is parked there is nothing to be busy. It may only speak for rows it can
// account for: a row with no agent behind it, which the item's own record does
// not already record as parked, may be running, and the shortcut must not call
// that item known-idle.
func TestFactoryWorkersObserveParkedShortcut(t *testing.T) {
	implementer := FactoryWorker{AgentID: "a-impl", SessionID: "s-impl", Role: "implementer", SpawnEffectID: "spawn-1"}

	t.Run("every matched worker parked is known idle", func(t *testing.T) {
		f, ws := observerFixture(t)
		observerWorker(t, ws, implementer, "i-1", true)
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i-1", Workers: []FactoryWorker{implementer}})
		if err != nil {
			t.Fatal(err)
		}
		if !factoryObservationIdle(obs) {
			t.Fatalf("a fully parked item is not known idle: %+v", obs)
		}
	})

	t.Run("live worker with active work is not idle", func(t *testing.T) {
		// A real runtime makes the flags evidence rather than a default: the
		// turn reads idle while the worker's running work does not, so only the
		// work half of the conjunction keeps the item off a safe boundary.
		f, w, _, _ := parkedFixture(t, json.RawMessage(`{"items":[{"id":"job"}]}`), nil)
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{w}})
		if err != nil {
			t.Fatal(err)
		}
		if !obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || obs.WorkIdle {
			t.Fatalf("the live worker's evidence is not what was stated: %+v", obs)
		}
		if factoryObservationIdle(obs) {
			t.Fatalf("an item running active work was reported idle: %+v", obs)
		}
	})

	for _, tc := range []struct {
		name      string
		rowParked bool
		wantIdle  bool
	}{
		// The regression guard: the shortcut must not over-claim for a row the
		// registry cannot match and the journal does not record as parked.
		{"unaccounted row not recorded as parked is not idle", false, false},
		// The row survives its agent being pruned; without this the shortcut
		// would never fire and a ready item could not reach a safe boundary.
		{"unaccounted row recorded as parked is idle", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, ws := observerFixture(t)
			observerWorker(t, ws, implementer, "i-1", true)
			// No agent exists for this row at all: it was pruned after the item
			// recorded it.
			gone := FactoryWorker{
				AgentID: "a-gone", SessionID: "s-gone", Role: "reviewer",
				SpawnEffectID: "spawn-2", Parked: tc.rowParked,
			}
			obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{
				ID: "i-1", Workers: []FactoryWorker{implementer, gone},
			})
			if err != nil {
				t.Fatal(err)
			}
			if idle := factoryObservationIdle(obs); idle != tc.wantIdle {
				t.Fatalf("known idle = %v, want %v: %+v", idle, tc.wantIdle, obs)
			}
			if !tc.wantIdle && (obs.RuntimeKnown || obs.TurnIdle || obs.ActiveWorkKnown || obs.WorkIdle) {
				t.Fatalf("the shortcut claimed a flag for a row it cannot account for: %+v", obs)
			}
		})
	}
}

// TestFactorySpawnFactoryWorkerUsesTheLatestApprovalRouting proves the routing
// source the factory relies on: a worker reads the latest approval's route and
// it reaches the agent verbatim in the session/new frame.
//
// The spawn is driven through the real Fleet.spawn, so the fleet is extended
// with what that path resolves before session/new — a registered repository,
// pointed at a local bare repository so the clone is offline, and a runtime
// whose transport records the frames the bridge sends.
func TestFactorySpawnFactoryWorkerUsesTheLatestApprovalRouting(t *testing.T) {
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
	reviewerRoute := json.RawMessage(`{"model":"test/cheap-review"}`)
	item := FactoryItem{
		ID:      "item-1",
		RepoID:  "repo-1",
		BaseSHA: base,
		Approvals: []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"), Config: FactoryConfig{
			RepoID:                   "repo-1",
			ProjectRoot:              t.TempDir(),
			TargetBranch:             "main",
			Native:                   true,
			ImplementerRouting:       json.RawMessage(`{"model":"test/frontier"}`),
			ReviewerRouting:          reviewerRoute,
			NoRequiredCIAcknowledged: true,
			MaxRounds:                5,
		}}},
		Rounds: []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: base}},
	}
	if _, err := f.SpawnFactoryWorker(context.Background(), item, "reviewer", "spawn-1"); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	frames := append([]capturedFrame(nil), tr.seen...)
	tr.mu.Unlock()
	var params map[string]any
	for _, frame := range frames {
		if frame.method != "session/new" {
			continue
		}
		if err := json.Unmarshal([]byte(frame.params), &params); err != nil {
			t.Fatalf("decode session/new params: %v", err)
		}
	}
	if params == nil {
		t.Fatalf("no session/new frame was sent: %+v", frames)
	}
	routing, _ := params["routing"].(map[string]any)
	if routing["model"] != "test/cheap-review" {
		t.Fatalf("session/new routing = %v, want the reviewer route from the latest approval", params["routing"])
	}
	// The route names the role the session's turns run as, so the engine does
	// not resolve them from a task class to a different binding.
	if routing["role"] != "reviewer" {
		t.Fatalf("session/new routing role = %v, want reviewer", routing["role"])
	}
}

// factorySubagentWorkerFixture is the smallest world a factory worker spawn
// needs: a registered repository it can clone offline, one runtime per agent
// whose session/new frames a test can read, and a control agent that reports
// whether the runtime binds per-session child settings.
type factorySubagentWorkerFixture struct {
	f   *Fleet
	ctl *fakeAgent
	// mu guards runtimes, which the spawn path records as it starts each agent.
	mu       sync.Mutex
	runtimes map[string]*captureTransport
	base     string
	root     string
}

func newFactorySubagentWorkerFixture(t *testing.T) *factorySubagentWorkerFixture {
	t.Helper()
	bare := newBareRepoFixture(t)
	fx := &factorySubagentWorkerFixture{
		runtimes: map[string]*captureTransport{},
		base:     gitText(t, bare, "rev-parse", "main"),
		root:     t.TempDir(),
	}
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	if err := ws.PutRepo(Repo{ID: "repo-1", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fx.f = NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	fx.ctl = newFakeAgent()
	fx.f.newControl = func() (*Child, error) { return &Child{Transport: fx.ctl}, nil }
	fx.f.newRuntime = func(a Agent) (*Child, error) {
		tr := &captureTransport{results: map[string]json.RawMessage{
			"session/new": json.RawMessage(`{"sessionId":"session-` + a.ID + `"}`),
		}}
		fx.mu.Lock()
		fx.runtimes[a.ID] = tr
		fx.mu.Unlock()
		return &Child{Transport: tr}, nil
	}
	t.Cleanup(fx.f.Close)
	return fx
}

// reportSettings is the control session's session/status answer: whether the
// runtime binds per-session child settings, and the ordinary defaults it would
// apply to a session that bound none.
func (fx *factorySubagentWorkerFixture) reportSettings(t *testing.T, settings bool, defaults FactorySubagentSettings) {
	t.Helper()
	fx.ctl.results["session/status"] = map[string]any{
		"subagentControls": map[string]any{"settings": settings},
		"subagentDefaults": map[string]any{
			"settings": map[string]any{"enabled": defaults.Enabled, "model": defaults.Model, "concurrency": defaults.Concurrency},
			"digest":   "digest",
		},
	}
}

// silenceSettings is a runtime that does not report the capability at all,
// which is what an agent that does not know session/status answers.
func (fx *factorySubagentWorkerFixture) silenceSettings() { delete(fx.ctl.results, "session/status") }

// approval is one approved revision carrying the two role snapshots a test
// states, with the configuration a worker spawn needs.
func (fx *factorySubagentWorkerFixture) approval(impl, rev FactorySubagentSettings) FactoryApproval {
	return FactoryApproval{
		Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"),
		Config: FactoryConfig{
			RepoID: "repo-1", ProjectRoot: fx.root, TargetBranch: "main", Native: true,
			ImplementerRouting:       json.RawMessage(`{"model":"test/frontier"}`),
			ReviewerRouting:          json.RawMessage(`{"model":"test/cheap-review"}`),
			NoRequiredCIAcknowledged: true,
			MaxRounds:                5,
		},
		ImplementerSubagents: impl,
		ReviewerSubagents:    rev,
	}
}

// item is one approved handoff whose approvals are numbered in the order given,
// which is the order an approval is appended in.
func (fx *factorySubagentWorkerFixture) item(id string, approvals ...FactoryApproval) FactoryItem {
	for n := range approvals {
		approvals[n].Revision = uint64(n + 1)
	}
	return FactoryItem{
		ID: id, RepoID: "repo-1", BaseSHA: fx.base, Approvals: approvals,
		Branch: "marshal/factory/" + id,
		Rounds: []FactoryRound{{Number: 1, ApprovalRevision: uint64(len(approvals)), HeadSHA: fx.base}},
	}
}

// recoverableWorker saves the agent one worker row names over a real checkout
// in the state the factory leaves it, which is what the fresh-session path
// verifies before it recreates a session: an implementer's on the item's
// branch, and a reviewer's detached at the head it reviews, as the spawn seats
// it. bound carries the identity the worker had before it was lost.
func (fx *factorySubagentWorkerFixture) recoverableWorker(t *testing.T, item FactoryItem, role string, bound FactoryWorker) FactoryWorker {
	t.Helper()
	project := t.TempDir()
	mustGit(t, project, "init", "--initial-branch="+item.Branch)
	mustGit(t, project, "config", "user.email", "test@example.com")
	mustGit(t, project, "config", "user.name", "Test")
	mustGit(t, project, "commit", "--allow-empty", "-m", "seed")
	if role == "reviewer" {
		mustGit(t, project, "checkout", "--detach", "HEAD")
	}
	worker := bound
	worker.AgentID, worker.SessionID = "a-"+role, "session-lost-"+role
	worker.Role, worker.SpawnEffectID = role, "spawn-1"
	if err := fx.f.ws.PutAgent(Agent{
		ID: worker.AgentID, Project: project, SessionID: worker.SessionID,
		SourceKind: "git",
		OwnerID:    DefaultOwnerID, Origin: OriginUI,
		FactoryItemID: item.ID, FactoryRole: role, FactorySpawnEffectID: worker.SpawnEffectID,
	}); err != nil {
		t.Fatal(err)
	}
	return worker
}

// sentSettings returns the subagentSettings one worker's session/new carried,
// and whether the frame carried the key at all.
func (fx *factorySubagentWorkerFixture) sentSettings(t *testing.T, agentID string) (map[string]any, bool) {
	t.Helper()
	fx.mu.Lock()
	tr := fx.runtimes[agentID]
	fx.mu.Unlock()
	if tr == nil {
		t.Fatalf("no runtime was started for agent %s", agentID)
	}
	tr.mu.Lock()
	frames := append([]capturedFrame(nil), tr.seen...)
	tr.mu.Unlock()
	var params map[string]any
	for _, frame := range frames {
		if frame.method != "session/new" {
			continue
		}
		if err := json.Unmarshal([]byte(frame.params), &params); err != nil {
			t.Fatalf("decode session/new params %s: %v", frame.params, err)
		}
	}
	if params == nil {
		t.Fatalf("agent %s was sent no session/new: %+v", agentID, frames)
	}
	settings, ok := params["subagentSettings"].(map[string]any)
	return settings, ok
}

// wantSubagentSettings pins a frame's subagentSettings to the snapshot a role's
// approval froze, and to the shape the session accepts.
func wantSubagentSettings(t *testing.T, got map[string]any, want FactorySubagentSettings) {
	t.Helper()
	if got == nil {
		t.Fatalf("session/new carried no subagentSettings, want %+v", want)
	}
	for key := range got {
		switch key {
		case "enabled", "model", "concurrency", "pinned":
		default:
			t.Fatalf("subagentSettings carried %q, which the session does not accept", key)
		}
	}
	// Every factory worker's snapshot pins its children to the approved model
	// (design D7), so the frame must say so: without the pin the session would
	// only ask about another model instead of refusing it.
	if pinned, _ := got["pinned"].(bool); !pinned {
		t.Fatalf("subagentSettings pinned = %v, want true for a factory worker", got["pinned"])
	}
	if enabled, _ := got["enabled"].(bool); enabled != want.Enabled {
		t.Fatalf("subagentSettings enabled = %v, want %v", got["enabled"], want.Enabled)
	}
	model, _ := got["model"].(string)
	if model != want.Model {
		t.Fatalf("subagentSettings model = %v, want %q", got["model"], want.Model)
	}
	concurrency, _ := got["concurrency"].(float64)
	if int(concurrency) != want.Concurrency {
		t.Fatalf("subagentSettings concurrency = %v, want %d", got["concurrency"], want.Concurrency)
	}
}

// TestFactoryWorkerAppliesApprovedSubagents proves a spawned worker binds the
// snapshot its own role's approval froze, rather than the runtime's global
// defaults, and that an approval that froze nothing still sends nothing.
func TestFactoryWorkerAppliesApprovedSubagents(t *testing.T) {
	t.Run("a spawn applies the settings its approval froze", func(t *testing.T) {
		fx := newFactorySubagentWorkerFixture(t)
		// The runtime's own defaults are not what was approved, so a fallback
		// to them is visible in the frame.
		fx.reportSettings(t, true, FactorySubagentSettings{Enabled: true, Model: "test/default", Concurrency: 8})
		approved := FactorySubagentSettings{Enabled: true, Model: "test/big", Concurrency: 2}
		item := fx.item("i-1", fx.approval(approved, FactorySubagentSettings{Enabled: false, Concurrency: 1}))
		worker, err := fx.f.SpawnFactoryWorker(context.Background(), item, "implementer", "spawn-1")
		if err != nil {
			t.Fatal(err)
		}
		settings, ok := fx.sentSettings(t, worker.AgentID)
		if !ok {
			t.Fatal("session/new carried no subagentSettings")
		}
		wantSubagentSettings(t, settings, approved)
		if worker.Subagents != approved {
			t.Fatalf("worker bound %+v, want the approved %+v", worker.Subagents, approved)
		}
		if worker.ApprovalRevision != 1 {
			t.Fatalf("worker bound approval revision %d, want 1", worker.ApprovalRevision)
		}
	})

	t.Run("a later approval replaces the settings a worker binds", func(t *testing.T) {
		fx := newFactorySubagentWorkerFixture(t)
		fx.reportSettings(t, true, FactorySubagentSettings{Enabled: true, Concurrency: 4})
		first := FactorySubagentSettings{Enabled: true, Model: "test/first", Concurrency: 2}
		second := FactorySubagentSettings{Enabled: false, Concurrency: 3}
		item := fx.item("i-1",
			fx.approval(first, FactorySubagentSettings{}),
			fx.approval(second, FactorySubagentSettings{}))
		worker, err := fx.f.SpawnFactoryWorker(context.Background(), item, "implementer", "spawn-1")
		if err != nil {
			t.Fatal(err)
		}
		settings, ok := fx.sentSettings(t, worker.AgentID)
		if !ok {
			t.Fatal("session/new carried no subagentSettings")
		}
		wantSubagentSettings(t, settings, second)
		if worker.ApprovalRevision != 2 || worker.Subagents != second {
			t.Fatalf("worker bound revision %d settings %+v, want revision 2 settings %+v",
				worker.ApprovalRevision, worker.Subagents, second)
		}
	})

	t.Run("an approval that froze nothing sends nothing", func(t *testing.T) {
		fx := newFactorySubagentWorkerFixture(t)
		// A legacy approval never asks for the capability, so a runtime that
		// reports none is still enough to spawn on.
		fx.silenceSettings()
		item := fx.item("i-1", fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{}))
		worker, err := fx.f.SpawnFactoryWorker(context.Background(), item, "implementer", "spawn-1")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := fx.sentSettings(t, worker.AgentID); ok {
			t.Fatal("a legacy approval sent subagentSettings")
		}
		if worker.Subagents != (FactorySubagentSettings{}) {
			t.Fatalf("a legacy worker bound %+v", worker.Subagents)
		}
	})

	t.Run("a runtime that cannot bind the settings refuses before any worker starts", func(t *testing.T) {
		approved := FactorySubagentSettings{Enabled: true, Model: "test/big", Concurrency: 2}
		for _, tc := range []struct {
			name  string
			setup func(*factorySubagentWorkerFixture, *testing.T)
		}{
			{"no session status at all", func(fx *factorySubagentWorkerFixture, _ *testing.T) { fx.silenceSettings() }},
			{"status without subagent controls", func(fx *factorySubagentWorkerFixture, t *testing.T) {
				fx.reportSettings(t, true, FactorySubagentSettings{Enabled: true, Concurrency: 4})
				delete(fx.ctl.results["session/status"].(map[string]any), "subagentControls")
			}},
			{"settings reported false", func(fx *factorySubagentWorkerFixture, t *testing.T) {
				fx.reportSettings(t, false, FactorySubagentSettings{Enabled: true, Concurrency: 4})
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fx := newFactorySubagentWorkerFixture(t)
				tc.setup(fx, t)
				item := fx.item("i-1", fx.approval(approved, FactorySubagentSettings{}))
				if _, err := fx.f.SpawnFactoryWorker(context.Background(), item, "implementer", "spawn-1"); !errors.Is(err, ErrFactoryUnsupported) {
					t.Fatalf("spawn err = %v, want ErrFactoryUnsupported", err)
				}
				// Nothing started: no runtime, no slot.
				fx.mu.Lock()
				started := len(fx.runtimes)
				fx.mu.Unlock()
				if started != 0 {
					t.Fatalf("refused spawn started %d runtimes", started)
				}
				if n, _ := fx.f.slots.stats(); n != 0 {
					t.Fatalf("refused spawn took %d slots", n)
				}
			})
		}
	})
}

// TestFactoryWorkerSubagentSettingsAreRoleScoped proves each role's session
// binds that role's own snapshot: an implementer never runs under the reviewer's
// settings, and neither spawn writes the other role's approval.
func TestFactoryWorkerSubagentSettingsAreRoleScoped(t *testing.T) {
	fx := newFactorySubagentWorkerFixture(t)
	fx.reportSettings(t, true, FactorySubagentSettings{Enabled: true, Concurrency: 4})
	implementerSettings := FactorySubagentSettings{Enabled: true, Model: "test/big", Concurrency: 2}
	reviewerSettings := FactorySubagentSettings{Enabled: false, Model: "test/cheap", Concurrency: 6}
	item := fx.item("i-1", fx.approval(implementerSettings, reviewerSettings))
	ctx := context.Background()
	implementer, err := fx.f.SpawnFactoryWorker(ctx, item, "implementer", "spawn-1")
	if err != nil {
		t.Fatal(err)
	}
	reviewer, err := fx.f.SpawnFactoryWorker(ctx, item, "reviewer", "spawn-2")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := fx.sentSettings(t, implementer.AgentID)
	if !ok {
		t.Fatal("the implementer session carried no subagentSettings")
	}
	wantSubagentSettings(t, got, implementerSettings)
	got, ok = fx.sentSettings(t, reviewer.AgentID)
	if !ok {
		t.Fatal("the reviewer session carried no subagentSettings")
	}
	wantSubagentSettings(t, got, reviewerSettings)
	if implementer.Subagents != implementerSettings || reviewer.Subagents != reviewerSettings {
		t.Fatalf("bound settings implementer=%+v reviewer=%+v", implementer.Subagents, reviewer.Subagents)
	}
	// Neither spawn rewrote the approval it read: the frozen pair is what each
	// worker was measured against.
	if item.Approvals[0].ImplementerSubagents != implementerSettings || item.Approvals[0].ReviewerSubagents != reviewerSettings {
		t.Fatalf("the approval was rewritten: %+v", item.Approvals[0])
	}
}

// delegatedReport is the accepted report a worker turn wrote. Written before the
// children that turn launched settled, it is an early report: it must never
// become the effect's result while those children are unproven.
func delegatedReport(effectID string) string {
	return "```json\n{\"operationId\":\"" + effectID + "\",\"outcome\":\"needs_input\",\"question\":\"Which approach?\",\"reason\":\"ambiguous\"}\n```"
}

// delegatedWorkers is the smallest world a delegated turn needs: one live worker
// session per name, each with its own transport, so a test scripts a turn for one
// session and the bridge reads that session's own child projection. Child ids are
// session-local, so two sessions can both contain child 1.
type delegatedWorkers struct {
	fleet      *Fleet
	item       FactoryItem
	workers    []FactoryWorker
	transports []*captureTransport
}

func newDelegatedWorkers(t *testing.T, itemID string, sessions ...string) *delegatedWorkers {
	t.Helper()
	root := t.TempDir()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: len(sessions)}, "")
	dw := &delegatedWorkers{fleet: f, item: FactoryItem{ID: itemID, Approvals: []FactoryApproval{{Plan: "plan", Spec: "spec"}}}}
	for _, session := range sessions {
		w := FactoryWorker{AgentID: "agent-" + session, SessionID: session, Role: "implementer", SpawnEffectID: "spawn-" + session}
		a := Agent{ID: w.AgentID, Project: root, SessionID: session, FactoryItemID: itemID, FactoryRole: w.Role, FactorySpawnEffectID: w.SpawnEffectID}
		if err := ws.PutAgent(a); err != nil {
			t.Fatal(err)
		}
		tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": json.RawMessage(`{"items":[]}`)}}
		c := &Child{Transport: tr}
		r := NewRegistry(c)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Stop)
		r.track(session, AgentPath(root))
		f.runtimes[w.AgentID] = &agentRuntime{id: w.AgentID, root: root, sessionID: session, child: c, reg: r}
		f.sessionAgent[session] = w.AgentID
		if err := f.slots.acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
		dw.workers = append(dw.workers, w)
		dw.transports = append(dw.transports, tr)
		dw.item.Workers = append(dw.item.Workers, w)
	}
	return dw
}

// effect is the implement effect a turn of the n-th worker session runs under.
func (d *delegatedWorkers) effect(n int, effectID string) FactoryEffect {
	w := d.workers[n]
	return FactoryEffect{ID: effectID, Kind: "implement", Worker: &w}
}

// sentPrompt is the text of the last session/prompt one worker's transport was
// sent, which is how a test reads what the bridge actually asked the worker.
func (d *delegatedWorkers) sentPrompt(t *testing.T, n int) string {
	t.Helper()
	tr := d.transports[n]
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for i := len(tr.seen) - 1; i >= 0; i-- {
		if tr.seen[i].method != "session/prompt" {
			continue
		}
		var params struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if err := json.Unmarshal([]byte(tr.seen[i].params), &params); err != nil {
			t.Fatalf("session/prompt params are not readable: %v", err)
		}
		var b strings.Builder
		for _, part := range params.Prompt {
			b.WriteString(part.Text)
		}
		return b.String()
	}
	t.Fatalf("the worker was never prompted")
	return ""
}

// script states one worker's turn: the stack its session reported before the
// prompt, the stack it reports after it, and the children its own status
// projects. The child projection is read after the turn, as a dispatched turn
// reads it.
func (d *delegatedWorkers) script(t *testing.T, n int, before, after, children json.RawMessage) {
	t.Helper()
	tr := d.transports[n]
	tr.stackResult = before
	tr.results = map[string]json.RawMessage{
		"session/prompt":   json.RawMessage(`{"stopReason":"end_turn"}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
	}
	if children != nil {
		tr.results["session/status"] = children
	}
	tr.onRequest = func(method string) error {
		if method == "session/prompt" {
			tr.stackResult = after
		}
		return nil
	}
}

// delegatedTurnStack is a session/stack snapshot naming one turn, the children
// its rows started, and the final report the turn wrote.
func delegatedTurnStack(t *testing.T, turn string, childIDs []int64, report string) json.RawMessage {
	t.Helper()
	nodes := []any{map[string]any{"id": turn, "kind": "turn"}}
	for _, id := range childIDs {
		nodes = append(nodes, map[string]any{
			"id": fmt.Sprintf("%s:child:%d", turn, id), "kind": "tool", "parent": turn,
			"tool": map[string]any{"name": "agent.run", "display": "agent.run", "subagentId": id},
		})
	}
	if report != "" {
		nodes = append(nodes, map[string]any{
			"id": "final:" + turn, "kind": "final", "parent": turn,
			"message": map[string]any{"content": report},
		})
	}
	raw, err := json.Marshal(map[string]any{"roots": []string{turn}, "nodes": nodes})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// delegatedChild is one child a worker session reports in its own status.
func delegatedChild(id int64, status string) map[string]any {
	return map[string]any{"id": id, "label": "child", "status": status}
}

// delegatedChildWorkspace is one child that carries the workspace evidence the
// agent sends as SubagentWorkspace: the plan task it was bound to, the mode it
// ran in, its branch and candidate commit, the branch it was to be integrated
// into, and what became of the integration.
func delegatedChildWorkspace(id int64, status string, workspace map[string]any) map[string]any {
	child := delegatedChild(id, status)
	child["workspace"] = workspace
	return child
}

// isolatedWorkspace is the isolated-mode evidence a child that committed its
// own task leaves behind, with the integration state the caller names.
func isolatedWorkspace(taskKey, branch, candidate, integration string) map[string]any {
	return map[string]any{
		"taskKey": taskKey, "mode": "isolated", "branch": branch,
		"baseSha": "base", "candidateSha": candidate, "targetBranch": "marshal/factory/i1",
		"execution": "done", "integration": integration, "reason": "",
	}
}

// TestFactoryChildProjectionKeepsWorkspaceEvidence pins what the child
// projection carries: the workspace object the agent sends is decoded into the
// child's own fields, because the integration check reads nothing else. A child
// with no workspace object keeps empty fields, and its status and terminal flag
// are decided exactly as before.
func TestFactoryChildProjectionKeepsWorkspaceEvidence(t *testing.T) {
	t.Run("a child's workspace evidence is kept", func(t *testing.T) {
		status := delegatedStatus(t, true,
			delegatedChildWorkspace(2, "done", isolatedWorkspace("task 3", "marshal/sub/task-3", "c0ffee", "conflict")),
			delegatedChild(5, "running"))
		children, known := factoryChildProjection(status)
		if !known || len(children) != 2 {
			t.Fatalf("projection = %+v known=%v", children, known)
		}
		got := children[0]
		if got.ID != 2 || got.Label != "child" || got.Status != "done" || !got.Terminal {
			t.Fatalf("child identity or status changed: %+v", got)
		}
		if got.TaskKey != "task 3" || got.Mode != "isolated" || got.Branch != "marshal/sub/task-3" || got.Candidate != "c0ffee" || got.TargetBranch != "marshal/factory/i1" || got.Integration != "conflict" {
			t.Fatalf("the workspace evidence was dropped: %+v", got)
		}
		// A child with no workspace object keeps empty fields and the status
		// rules it always had.
		bare := children[1]
		if bare.Mode != "" || bare.TaskKey != "" || bare.Candidate != "" || bare.Integration != "" {
			t.Fatalf("a child without a workspace object carries evidence: %+v", bare)
		}
		if bare.Terminal {
			t.Fatalf("a running child was reported terminal: %+v", bare)
		}
	})

	t.Run("a child with no workspace object leaves the fields empty", func(t *testing.T) {
		children, known := factoryChildProjection(delegatedStatus(t, true, delegatedChild(7, "done")))
		if !known || len(children) != 1 {
			t.Fatalf("projection = %+v known=%v", children, known)
		}
		want := FactoryChild{ID: 7, Label: "child", Status: "done", Terminal: true}
		if children[0] != want {
			t.Fatalf("child = %+v, want %+v", children[0], want)
		}
	})

	t.Run("a malformed workspace object makes the projection unknown", func(t *testing.T) {
		// The answer cannot be read as a whole, so none of it is read: an
		// unreadable projection is never a settled set.
		for _, tc := range []struct {
			name      string
			workspace any
		}{
			{"a string", "isolated"},
			{"a number", 7},
			{"an array", []any{"isolated"}},
			{"a field of the wrong type", map[string]any{"mode": 7}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				child := delegatedChild(7, "done")
				child["workspace"] = tc.workspace
				if children, known := factoryChildProjection(delegatedStatus(t, true, child)); known {
					t.Fatalf("a %s workspace object was read as known: %+v", tc.name, children)
				}
			})
		}
	})

	t.Run("a workspace null is a child with no evidence", func(t *testing.T) {
		// null is an absent object, not a malformed one: a child that owns no
		// workspace reports it that way.
		child := delegatedChild(7, "done")
		child["workspace"] = nil
		children, known := factoryChildProjection(delegatedStatus(t, true, child))
		if !known || len(children) != 1 {
			t.Fatalf("projection = %+v known=%v", children, known)
		}
		if children[0].Mode != "" || children[0].Integration != "" {
			t.Fatalf("a null workspace object carries evidence: %+v", children[0])
		}
	})
}

// delegatedStatus is a worker session's session/status answer: whether it
// projects its children at all, and the children it reports. A session that does
// not advertise observation is unknown, never a settled empty set.
func delegatedStatus(t *testing.T, observe bool, children ...map[string]any) json.RawMessage {
	t.Helper()
	status := map[string]any{"subagents": children}
	if observe {
		status["subagentControls"] = map[string]any{"settings": true, "steer": true, "stop": true, "observe": true}
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestFactoryWaitsForDelegatedWork pins the gate at the worker turn: a turn that
// launched children it has not proven settled hands back a waiting turn instead
// of a result, and a turn whose children are all finished keeps the normal path.
func TestFactoryWaitsForDelegatedWork(t *testing.T) {
	t.Run("a child this turn launched and left running holds the turn", func(t *testing.T) {
		dw := newDelegatedWorkers(t, "i1", "s1")
		dw.script(t, 0,
			delegatedTurnStack(t, "turn:1", nil, ""),
			delegatedTurnStack(t, "turn:2", []int64{7}, delegatedReport("op1")),
			delegatedStatus(t, true, delegatedChild(7, "running")))
		out, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, dw.effect(0, "op1"))
		if err != nil {
			t.Fatalf("a turn waiting on its children failed: %v", err)
		}
		if out.Report != nil || out.Confirmed {
			t.Fatalf("the early report was accepted: %+v", out)
		}
		d := out.Delegated
		if d == nil {
			t.Fatalf("a turn that launched a running child did not wait: %+v", out)
		}
		if d.State != "waiting" || d.EffectID != "op1" || d.WorkerID != dw.workers[0].AgentID || d.SessionID != "s1" {
			t.Fatalf("delegated turn = %+v", d)
		}
		if len(d.ChildIDs) != 1 || d.ChildIDs[0] != 7 {
			t.Fatalf("delegated children = %v, want child 7", d.ChildIDs)
		}
		if d.ParentTurnID != "turn:2" {
			t.Fatalf("delegated parent turn = %q, want the turn the stack names", d.ParentTurnID)
		}
	})

	t.Run("a child that finished settles so the turn advances", func(t *testing.T) {
		for _, status := range []string{"done", "failed"} {
			t.Run(status, func(t *testing.T) {
				dw := newDelegatedWorkers(t, "i1", "s1")
				dw.script(t, 0,
					delegatedTurnStack(t, "turn:1", nil, ""),
					delegatedTurnStack(t, "turn:2", []int64{7}, delegatedReport("op1")),
					delegatedStatus(t, true, delegatedChild(7, status)))
				out, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, dw.effect(0, "op1"))
				if err != nil {
					t.Fatal(err)
				}
				if out.Delegated != nil {
					t.Fatalf("a %s child was not terminal: %+v", status, out.Delegated)
				}
				if out.Report == nil || out.Report.Outcome != "needs_input" || !out.Confirmed {
					t.Fatalf("a settled turn lost its normal path: %+v", out)
				}
			})
		}
	})

	t.Run("child work from an earlier turn is not this turn's", func(t *testing.T) {
		dw := newDelegatedWorkers(t, "i1", "s1")
		// Child 4 was already in the transcript before the prompt and is still
		// running, so it belongs to an earlier turn: only children the pre-turn
		// stack did not already show are this turn's.
		dw.script(t, 0,
			delegatedTurnStack(t, "turn:1", []int64{4}, ""),
			delegatedTurnStack(t, "turn:2", []int64{4}, delegatedReport("op1")),
			delegatedStatus(t, true, delegatedChild(4, "running")))
		out, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, dw.effect(0, "op1"))
		if err != nil {
			t.Fatal(err)
		}
		if out.Delegated != nil {
			t.Fatalf("an earlier turn's child held this turn: %+v", out.Delegated)
		}
		if out.Report == nil || !out.Confirmed {
			t.Fatalf("the turn did not take its normal path: %+v", out)
		}
	})

	t.Run("two worker sessions with identical child ids are not conflated", func(t *testing.T) {
		dw := newDelegatedWorkers(t, "i1", "s1", "s2")
		// Both sessions contain child 1. Session s1 launched it this turn and it
		// is still running; session s2's child 1 was launched by an earlier turn
		// and has finished. Identity is the pair, so neither answers the other.
		dw.script(t, 0,
			delegatedTurnStack(t, "turn:1", nil, ""),
			delegatedTurnStack(t, "turn:2", []int64{1}, delegatedReport("op1")),
			delegatedStatus(t, true, delegatedChild(1, "running")))
		dw.script(t, 1,
			delegatedTurnStack(t, "turn:1", []int64{1}, ""),
			delegatedTurnStack(t, "turn:2", []int64{1}, delegatedReport("op2")),
			delegatedStatus(t, true, delegatedChild(1, "done")))
		workers := newFactoryWorkers(dw.fleet)
		first, err := workers.Execute(context.Background(), dw.item, dw.effect(0, "op1"))
		if err != nil {
			t.Fatal(err)
		}
		if first.Delegated == nil || first.Delegated.SessionID != "s1" || first.Delegated.ChildIDs[0] != 1 {
			t.Fatalf("session s1's running child 1 did not hold its own turn: %+v", first)
		}
		second, err := workers.Execute(context.Background(), dw.item, dw.effect(1, "op2"))
		if err != nil {
			t.Fatal(err)
		}
		if second.Delegated != nil {
			t.Fatalf("session s2's finished child 1 was read as s1's running one: %+v", second.Delegated)
		}
		if second.Report == nil || !second.Confirmed {
			t.Fatalf("session s2 did not take its normal path: %+v", second)
		}
		obs, err := workers.Observe(context.Background(), dw.item)
		if err != nil {
			t.Fatal(err)
		}
		if len(obs.Children) != 2 {
			t.Fatalf("child projections = %+v, want one per session", obs.Children)
		}
		for _, projection := range obs.Children {
			if !projection.Known || len(projection.Children) != 1 || projection.Children[0].ID != 1 {
				t.Fatalf("session %q projection = %+v", projection.SessionID, projection)
			}
			if projection.SessionID == "s1" && projection.Children[0].Terminal {
				t.Fatalf("s1's running child was reported terminal: %+v", projection)
			}
			if projection.SessionID == "s2" && !projection.Children[0].Terminal {
				t.Fatalf("s2's finished child was not reported terminal: %+v", projection)
			}
		}
	})
}

// TestFactoryUnknownChildStateDoesNotAdvance pins what unknown means at the gate:
// a child the projection does not name, a state it does not name as finished, an
// ambiguous identity, and a session that cannot be read all hold the turn. None
// of them counts as a settled empty set.
func TestFactoryUnknownChildStateDoesNotAdvance(t *testing.T) {
	for _, tc := range []struct {
		name     string
		children json.RawMessage
		errs     map[string]*rpcError
	}{
		{"a session that does not project its children", delegatedStatus(t, false, delegatedChild(7, "done")), nil},
		{"a state the projection does not name", delegatedStatus(t, true, delegatedChild(7, "queued")), nil},
		{"an ambiguous child identity", delegatedStatus(t, true, delegatedChild(7, "done"), delegatedChild(7, "done")), nil},
		{"a child the projection does not name", delegatedStatus(t, true), nil},
		{"a status the session could not answer", delegatedStatus(t, true, delegatedChild(7, "done")), map[string]*rpcError{"session/status": {Code: -32000, Message: "unavailable"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dw := newDelegatedWorkers(t, "i1", "s1")
			dw.script(t, 0,
				delegatedTurnStack(t, "turn:1", nil, ""),
				delegatedTurnStack(t, "turn:2", []int64{7}, delegatedReport("op1")),
				tc.children)
			dw.transports[0].errs = tc.errs
			out, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, dw.effect(0, "op1"))
			if err != nil {
				t.Fatalf("unknown child state failed the turn: %v", err)
			}
			if out.Report != nil || out.Confirmed {
				t.Fatalf("an early report advanced on unknown child state: %+v", out)
			}
			if out.Delegated == nil || out.Delegated.State != "waiting" {
				t.Fatalf("unknown child state did not wait: %+v", out.Delegated)
			}
			if len(out.Delegated.ChildIDs) != 1 || out.Delegated.ChildIDs[0] != 7 {
				t.Fatalf("delegated children = %v, want child 7", out.Delegated.ChildIDs)
			}
		})
	}
}

// TestFactoryNoChildrenUnchanged pins the ordinary turn: one that launched no
// child is not deferred, and its result is exactly what the effect always took.
func TestFactoryNoChildrenUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name     string
		children json.RawMessage
	}{
		{"a session that projects no children", delegatedStatus(t, true)},
		{"a session that does not project children at all", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dw := newDelegatedWorkers(t, "i1", "s1")
			dw.script(t, 0,
				delegatedTurnStack(t, "turn:1", nil, ""),
				delegatedTurnStack(t, "turn:2", nil, delegatedReport("op1")),
				tc.children)
			out, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, dw.effect(0, "op1"))
			if err != nil {
				t.Fatal(err)
			}
			if out.Delegated != nil {
				t.Fatalf("a turn that launched no child was deferred: %+v", out.Delegated)
			}
			if out.Report == nil || out.Report.Outcome != "needs_input" || !out.Confirmed || out.EffectID != "op1" {
				t.Fatalf("the normal path changed: %+v", out)
			}
			if out.StopReason != "end_turn" {
				t.Fatalf("stop reason = %q", out.StopReason)
			}
		})
	}
}

// TestFactoryWorkerBoundSnapshotKeepsLegacyRecordsByteIdentical proves the two
// fields a worker now binds do not change the record a worker that bound
// nothing writes. The journal replays by re-marshalling each record and
// comparing it with the stored bytes, so this is what keeps an older journal
// loadable.
func TestFactoryWorkerBoundSnapshotKeepsLegacyRecordsByteIdentical(t *testing.T) {
	legacy := func() json.RawMessage {
		raw, err := json.Marshal(struct {
			AgentID       string `json:"agentId"`
			SessionID     string `json:"sessionId"`
			Role          string `json:"role"`
			SpawnEffectID string `json:"spawnEffectId"`
			Parked        bool   `json:"parked"`
		}{"a1", "s1", "implementer", "spawn-1", false})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}()
	unbound := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn-1"}
	raw, err := json.Marshal(unbound)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(legacy) {
		t.Fatalf("unbound worker record = %s, want %s", raw, legacy)
	}
	// A bound worker states the snapshot it runs under, and reads back as one.
	bound := unbound
	bound.ApprovalRevision, bound.Subagents = 2, FactorySubagentSettings{Enabled: true, Model: "test/big", Concurrency: 2}
	raw, err = json.Marshal(bound)
	if err != nil {
		t.Fatal(err)
	}
	var back FactoryWorker
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back != bound {
		t.Fatalf("bound worker round-tripped as %+v, want %+v", back, bound)
	}
}

func TestFactoryReplacementImplementerOwnsDeliveryBranch(t *testing.T) {
	for _, tc := range []struct {
		name, role                      string
		published, candidate, continued bool
	}{
		{"round head", "implementer", true, true, false},
		{"restack head", "implementer", true, false, false},
		{"continued delivery", "implementer", true, true, true},
		{"reviewer", "reviewer", true, true, false},
		{"first seed", "implementer", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFactorySubagentWorkerFixture(t)
			item := fx.item("i-1", fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{}))
			if tc.continued {
				item.Branch = factoryDeliveryBranch(item.ID, 2)
				item.Delivery = &FactoryDeliveryRecord{Choice: "new_pr", Branch: item.Branch}
			}
			item.Rounds = nil
			start := item.BaseSHA
			if tc.published {
				repo, _ := fx.f.ws.Repo(item.RepoID)
				source := t.TempDir()
				mustGit(t, source, "clone", repo.URL, ".")
				mustGit(t, source, "checkout", "-b", item.Branch, item.BaseSHA)
				if err := os.WriteFile(filepath.Join(source, "seed"), []byte("seed\n"), 0600); err != nil {
					t.Fatal(err)
				}
				mustGit(t, source, "add", "seed")
				mustGit(t, source, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "seed")
				published := gitText(t, source, "rev-parse", "HEAD")
				start = published
				item.PRs = []FactoryPR{{HeadRef: item.Branch, HeadSHA: published}}
				item.Effects = []FactoryEffect{{Kind: "restack", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true, HeadSHA: published}}}
				if tc.candidate {
					mustGit(t, source, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "candidate")
					start = gitText(t, source, "rev-parse", "HEAD")
					item.Rounds = []FactoryRound{{Number: 1, HeadSHA: start}}
				}
				mustGit(t, source, "push", "origin", item.Branch)
			}
			wantBranch := "HEAD"
			if tc.published && tc.role == "implementer" {
				wantBranch = item.Branch
			}
			// Capture the checkout at runtime creation, before session/new.
			startRuntime := fx.f.newRuntime
			var gotHead, gotBranch string
			fx.f.newRuntime = func(a Agent) (*Child, error) {
				gotHead = gitText(t, a.Project, "rev-parse", "HEAD")
				gotBranch = gitText(t, a.Project, "rev-parse", "--abbrev-ref", "HEAD")
				child, err := startRuntime(a)
				if err == nil && !tc.published {
					child.Transport.(*captureTransport).onRequest = func(method string) error {
						if method == "session/commit" {
							mustGit(t, a.Project, "add", "docs/marshal-factory")
							mustGit(t, a.Project, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "seed")
						}
						return nil
					}
				}
				return child, err
			}
			w, err := fx.f.SpawnFactoryWorker(context.Background(), item, tc.role, "spawn-1")
			if err != nil {
				t.Fatal(err)
			}
			if gotHead != start || gotBranch != wantBranch {
				t.Fatalf("runtime started at %s on %s, want %s on %s", gotHead, gotBranch, start, wantBranch)
			}
			if !tc.published {
				if _, _, err := newFactoryGit(fx.f).Seed(context.Background(), item, w); err != nil {
					t.Fatalf("first worker could not seed: %v", err)
				}
			}
		})
	}
}

// staleReviewerFixture is a reviewer with a real checkout and a live runtime:
// the checkout stands at one head and the review effect was dispatched for
// another. The worker row is owned and its session matches, so the head the
// checkout stands on is the only difference.
func staleReviewerFixture(t *testing.T, expected string) (*Fleet, *captureTransport, FactoryItem, FactoryEffect, *factoryWorkers) {
	t.Helper()
	root := t.TempDir()
	mustGit(t, root, "init", "--initial-branch=main")
	mustGit(t, root, "config", "user.email", "test@example.com")
	mustGit(t, root, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "add", "-A")
	mustGitAt(t, root, "2026-01-01T00:00:00Z", "commit", "-m", "seed")
	worker := FactoryWorker{AgentID: "rev-1", SessionID: "s-rev", Role: "reviewer", SpawnEffectID: "spawn-1", ApprovalRevision: 1}
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	a := Agent{ID: worker.AgentID, Project: root, SessionID: worker.SessionID, SourceKind: "local",
		FactoryItemID: "item-1", FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	t.Cleanup(f.Close)
	tr := &captureTransport{stackResult: turnStack(t, "turn-0", "the previous turn"), results: map[string]json.RawMessage{
		"session/prompt":   json.RawMessage(`{"stopReason":"end_turn"}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
	}}
	tr.onRequest = func(method string) error {
		if method == "session/prompt" {
			tr.stackResult = turnStack(t, "turn-1", "the report")
		}
		return nil
	}
	child := &Child{Transport: tr}
	reg := NewRegistry(child)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.Stop)
	reg.track(worker.SessionID, AgentPath(root))
	f.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: root, sessionID: worker.SessionID, child: child, reg: reg}
	f.sessionAgent[worker.SessionID] = worker.AgentID
	if err := f.slots.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	item := FactoryItem{ID: "item-1", State: "reviewing",
		Approvals: []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec"}},
		Rounds:    []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-now"}},
		Workers:   []FactoryWorker{worker}}
	effect := FactoryEffect{ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
		Round: 1, ApprovalRevision: 1, Worker: &worker, ExpectedBase: "base", ExpectedHead: expected}
	w := newFactoryWorkers(f)
	accessible := true
	w.synthesize = func(context.Context, factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{Outcome: "complete", Summary: "looks fine",
			InputsAccessible: &accessible, Findings: []factorySynthFinding{}}, nil
	}
	return f, tr, item, effect, w
}

// TestFactoryCompletedReviewOnWrongCheckoutIsDefinitive proves that a review
// whose own turn completed with the exact reviewer owned and idle, its checkout
// readable and off the head the review was dispatched for, is a definite invalid
// review and not an unknown outcome (factory stop recovery F2, R2, R3). The
// report is discarded as evidence no one can use.
func TestFactoryCompletedReviewOnWrongCheckoutIsDefinitive(t *testing.T) {
	_, _, item, effect, w := staleReviewerFixture(t, "expected-head")
	out, err := w.Execute(context.Background(), item, effect)
	if err == nil {
		t.Fatalf("a review on the wrong checkout completed: %+v", out)
	}
	if !errors.Is(err, ErrFactoryInvalidResult) {
		t.Fatalf("the mismatch was not a definite invalid review: %v", err)
	}
	if errors.Is(err, ErrFactoryUncertain) {
		t.Fatalf("the mismatch was classified as an unknown outcome: %v", err)
	}
	if out.Report != nil {
		t.Fatalf("the stale report was kept: %+v", out.Report)
	}
	if out.FailureCode != factoryFailureReviewCheckoutChanged {
		t.Fatalf("failure code = %q, want %q", out.FailureCode, factoryFailureReviewCheckoutChanged)
	}
}
