package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

// sentPolicy is the starting policy a method's last frame carried, or nil when
// it sent none.
func sentPolicy(t *testing.T, tr *captureTransport, method string) map[string]any {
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
	policy, _ := params["policy"].(map[string]any)
	return policy
}

// spawnVerifyFixture starts one worker of role in a real bare repository and
// answers the transport its spawn talked to.
func spawnVerifyFixture(t *testing.T, role string) *captureTransport {
	t.Helper()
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
			NoRequiredCIAcknowledged: true,
			MaxRounds:                5,
		}}},
		Rounds: []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: base}},
	}
	if _, err := f.SpawnFactoryWorker(context.Background(), item, role, "spawn-1"); err != nil {
		t.Fatal(err)
	}
	return tr
}

// TestFactoryReviewerSpawnsWithVerify: a reviewer starts in Ask with the
// verify grant and auto off, because running a check is ordinary review work
// and must not park on the person (design D3). An implementer is unchanged.
func TestFactoryReviewerSpawnsWithVerify(t *testing.T) {
	reviewer := sentPolicy(t, spawnVerifyFixture(t, "reviewer"), "session/new")
	if reviewer["mode"] != "ask" {
		t.Fatalf("reviewer policy = %v, want ask", reviewer)
	}
	if auto, ok := reviewer["auto"]; !ok || auto != false {
		t.Fatalf("reviewer policy auto = %v, want an explicit false", reviewer)
	}
	if verify, ok := reviewer["verify"]; !ok || verify != true {
		t.Fatalf("reviewer policy = %v, want the verify grant", reviewer)
	}

	implementer := sentPolicy(t, spawnVerifyFixture(t, "implementer"), "session/new")
	if implementer["mode"] != "act" {
		t.Fatalf("implementer policy = %v, want act", implementer)
	}
	if _, ok := implementer["verify"]; ok {
		t.Fatalf("implementer policy = %v, want no verify grant", implementer)
	}
}

// TestFactoryReviewerRecoveryResumeKeepsVerify: the fresh resume that replaces a
// lost reviewer session starts it the way the spawn did, so a recovered reviewer
// does not lose the grant and start asking the person for Act (design D3).
func TestFactoryReviewerRecoveryResumeKeepsVerify(t *testing.T) {
	f, item, parked := routedParkedWorker(t)
	parked.Role = "reviewer"
	a, _ := f.ws.Agent(parked.AgentID)
	a.FactoryRole = "reviewer"
	a.FactoryParked = true
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	tr := &captureTransport{}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if _, err := f.ResumeFactoryWorkerFresh(context.Background(), item, parked); err != nil {
		t.Fatal(err)
	}
	policy := sentPolicy(t, tr, "session/new")
	if policy["mode"] != "ask" {
		t.Fatalf("recovered reviewer policy = %v, want ask", policy)
	}
	if verify, ok := policy["verify"]; !ok || verify != true {
		t.Fatalf("recovered reviewer policy = %v, want the verify grant", policy)
	}
}
