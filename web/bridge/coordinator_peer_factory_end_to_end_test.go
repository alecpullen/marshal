package bridge

// Multi-host factory 4, task 6: one item run end to end across two bridges,
// with the host named by the test.
//
// The home's factory effects run on one daemon and name a worker host on the
// other (`peer-a`). Every worker operation — the spawn, the seed, the turn,
// the commit, the result and its release — is called on the host through the
// factory family, under the grant that host's owner issued, armed with the
// credential the home's private store holds. The host's own fleet runs the
// worker and its checkout, and its fake ACP child answers the turns.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// factoryPeerTurnStack is a worker session's transcript with one final
// message: the report its turn wrote.
func factoryPeerTurnStack(t *testing.T, turn, final string) json.RawMessage {
	t.Helper()
	nodes := []any{
		map[string]any{"id": turn, "kind": "turn"},
		map[string]any{"id": "final:" + turn, "kind": "final", "parent": turn, "message": map[string]any{"content": final}},
	}
	raw, err := json.Marshal(map[string]any{"roots": []any{turn}, "nodes": nodes})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// scriptFactoryPeerWorker scripts one worker's fake ACP child: it answers the
// stack reads, the prompt, the turn and the end-of-work a factory turn makes,
// and it commits its change in the checkout on session/commit.
func scriptFactoryPeerWorker(t *testing.T, fa *fakeAgent, checkout, report string) {
	t.Helper()
	stack := factoryPeerTurnStack(t, "turn-1", report)
	var stackAfter map[string]any
	if err := json.Unmarshal(stack, &stackAfter); err != nil {
		t.Fatal(err)
	}
	prompts := 0
	fa.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		switch method {
		case "session/stack":
			if prompts == 0 {
				return map[string]any{"roots": []any{}, "nodes": []any{}}, nil, true
			}
			return stackAfter, nil, true
		case "session/prompt":
			// The turn writes its work and stages it; the commit comes next.
			prompts++
			if err := os.WriteFile(filepath.Join(checkout, "work.txt"), []byte("the work\n"), 0o644); err != nil {
				return nil, &rpcError{Code: -32000, Message: err.Error()}, true
			}
			gitText(t, checkout, "add", "work.txt")
			return map[string]any{"stopReason": "end_turn"}, nil, true
		case "session/turn":
			return map[string]any{"running": map[string]any{"turnId": "turn-1"}}, nil, true
		case "session/end_work":
			return map[string]any{"items": []any{}}, nil, true
		case "session/commit":
			// Whatever is staged is committed: the seed's approved inputs or
			// the turn's own work.
			gitText(t, checkout, "commit", "-m", "the agent's work")
			return map[string]any{}, nil, true
		}
		return nil, nil, false
	}
}

// scriptFactoryPeerSynth scripts the host's control agent: the turn's report
// is synthesized from what the turn wrote.
func scriptFactoryPeerSynth(fa *fakeAgent, summary string) {
	fa.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method != factorySynthesizeMethod {
			return nil, nil, false
		}
		return map[string]any{
			"outcome":          "complete",
			"summary":          summary,
			"inputsAccessible": true,
			"narration":        map[string]any{"issue": "the issue", "approach": "the approach"},
		}, nil, true
	}
}

// TestPeerFactoryRunsOneItemEndToEnd runs one item across two bridges: seed,
// implement, publish through the home, review, park and release, with the host
// named by the test.
func TestPeerFactoryRunsOneItemEndToEnd(t *testing.T) {
	prev := stopGrace
	stopGrace = 20 * time.Millisecond
	t.Cleanup(func() { stopGrace = prev })

	ctx := context.Background()
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	repo := sharedRepo(t, home, host)
	// The item's branch starts at the base on the forge, so the first
	// publication is a fast-forward of it.
	gitText(t, repo.bare, "update-ref", "refs/heads/marshal/factory/item-1", repo.base)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	home.recordCredential(t, host.instanceID(), host.projectA, token)
	homeMirror := home.f.mirrorDirForSource("shared")
	gitText(t, "", "clone", "--mirror", repo.bare, homeMirror)

	// The home's factory effects, with the host named by the test and the
	// credential in the home's private store.
	effects := NewFactoryEffects(home.f).(*factoryEffects)
	effects.SetPeerHost(home.srv, "peer-a", host.instanceID(), host.projectA)

	item := factoryPeerItem(host, "item-1")
	item.RepoID = "shared"
	item.BaseSHA = repo.base
	item.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: repo.base}}

	// 1. Seed: the worker is spawned on the host, from its mirror fed by the
	// home's bundle, and the approved inputs are committed in its checkout.
	spawnOut, err := effects.Execute(ctx, item, FactoryEffect{ID: "spawn-1", Kind: "spawn", WorkerRole: "implementer", Status: "prepared", Round: 1, ApprovalRevision: 1})
	if err != nil || spawnOut.Worker == nil {
		t.Fatalf("the spawn on the peer = %+v, %v", spawnOut.Worker, err)
	}
	worker := *spawnOut.Worker
	if worker.Host != "peer-a" {
		t.Fatalf("the worker names host %q, want the home's own host id", worker.Host)
	}
	item.Workers = append(item.Workers, worker)
	agent, ok := host.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("the host holds no worker %s", worker.AgentID)
	}
	if agent.FactoryOrigin != home.instanceID() {
		t.Fatalf("the host's worker carries origin %q, want %q", agent.FactoryOrigin, home.instanceID())
	}
	checkout := agent.Project
	for _, dir := range []string{checkout} {
		gitText(t, dir, "config", "user.email", "worker@example.com")
		gitText(t, dir, "config", "user.name", "Factory worker")
	}
	scriptFactoryPeerWorker(t, host.agentFor(worker.AgentID), checkout, "the plan is implemented")

	seedOut, err := effects.Execute(ctx, item, FactoryEffect{ID: "seed-1", Kind: "seed", Worker: &worker, WorkerRole: "implementer", Status: "prepared", Round: 1, ApprovalRevision: 1})
	if err != nil || seedOut.HeadSHA == "" || seedOut.TreeSHA == "" {
		t.Fatalf("seed on the peer = %+v, %v", seedOut, err)
	}
	if got := gitText(t, checkout, "rev-parse", "HEAD"); got != seedOut.HeadSHA {
		t.Fatalf("the host's checkout stands at %s after the seed, want %s", got, seedOut.HeadSHA)
	}

	// 2. Implement: the worker's turn runs on its session on the host, and
	// its report is synthesized from what the turn wrote.
	scriptFactoryPeerSynth(host.ctl, "implemented")
	implOut, err := effects.Execute(ctx, item, FactoryEffect{ID: "implement-1", Kind: "implement", Worker: &worker, WorkerRole: "implementer", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: repo.base})
	if err != nil || !implOut.Confirmed || implOut.Report == nil || implOut.Report.Outcome != "complete" {
		t.Fatalf("implement on the peer = %+v, %v", implOut, err)
	}

	// 3. Publish through the home: the host commits, checks and streams its
	// result, and the home verifies it and pushes it to the forge.
	pubOut, err := effects.Execute(ctx, item, FactoryEffect{ID: "publish-1", Kind: "publish", Worker: &worker, WorkerRole: "implementer", Status: "prepared", Round: 1, ApprovalRevision: 1})
	if err != nil || pubOut.HeadSHA == "" || pubOut.TreeSHA == "" {
		t.Fatalf("publish through the home = %+v, %v", pubOut, err)
	}
	if got := gitText(t, repo.bare, "rev-parse", "refs/heads/marshal/factory/item-1"); got != pubOut.HeadSHA {
		t.Fatalf("the forge's branch stands at %s, want the published %s", got, pubOut.HeadSHA)
	}
	item.Rounds[0].HeadSHA, item.Rounds[0].TreeSHA = pubOut.HeadSHA, pubOut.TreeSHA

	// 4. Review: the reviewer runs on the host from the published head, and
	// its turn finds nothing to send back.
	reviewSpawn, err := effects.Execute(ctx, item, FactoryEffect{ID: "spawn-2", Kind: "spawn", WorkerRole: "reviewer", Status: "prepared", Round: 1, ApprovalRevision: 1})
	if err != nil || reviewSpawn.Worker == nil {
		t.Fatalf("the reviewer's spawn on the peer = %+v, %v", reviewSpawn.Worker, err)
	}
	reviewer := *reviewSpawn.Worker
	item.Workers = append(item.Workers, reviewer)
	reviewerCheckout := ""
	if a, ok := host.ws.Agent(reviewer.AgentID); ok {
		reviewerCheckout = a.Project
	}
	gitText(t, reviewerCheckout, "config", "user.email", "worker@example.com")
	gitText(t, reviewerCheckout, "config", "user.name", "Factory worker")
	scriptFactoryPeerWorker(t, host.agentFor(reviewer.AgentID), reviewerCheckout, "the change is sound")
	scriptFactoryPeerSynth(host.ctl, "no findings")
	reviewOut, err := effects.Execute(ctx, item, FactoryEffect{ID: "review-1", Kind: "review", Worker: &reviewer, WorkerRole: "reviewer", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: repo.base, ExpectedHead: pubOut.HeadSHA})
	if err != nil || !reviewOut.Confirmed || reviewOut.Report == nil {
		t.Fatalf("review on the peer = %+v, %v", reviewOut, err)
	}

	// 5. Park: both workers stop on the host, their checkouts kept.
	for n, w := range []FactoryWorker{worker, reviewer} {
		w := w
		e := FactoryEffect{ID: "park-" + string(rune('1'+n)), Kind: "park", Worker: &w, WorkerRole: w.Role, Status: "prepared"}
		if _, err := effects.Execute(ctx, item, e); err != nil {
			t.Fatalf("park %s on the peer: %v", w.AgentID, err)
		}
		if a, ok := host.ws.Agent(w.AgentID); !ok || !a.FactoryParked {
			t.Fatalf("the parked worker %s = %+v, want it parked", w.AgentID, a)
		}
		if _, err := host.f.runtimeForAgent(w.AgentID); err == nil {
			t.Fatalf("the parked worker %s still runs on the host", w.AgentID)
		}
	}

	// 6. Release: the finished item's retirement releases the host's checkouts
	// over the family, and the host keeps no worker and no checkout.
	item.State = "closed"
	for n, w := range []FactoryWorker{worker, reviewer} {
		w := w
		e := FactoryEffect{ID: "retire-" + string(rune('1'+n)), Kind: factoryRetireKind, Worker: &w, WorkerRole: w.Role, Status: "prepared"}
		if _, err := effects.Execute(ctx, item, e); err != nil {
			t.Fatalf("release %s on the peer: %v", w.AgentID, err)
		}
		if _, ok := host.ws.Agent(w.AgentID); ok {
			t.Fatalf("the release kept the host's worker record %s", w.AgentID)
		}
	}
	if _, err := os.Stat(checkout); !os.IsNotExist(err) {
		t.Fatalf("the release kept the host's checkout at %s: %v", checkout, err)
	}
	if _, err := os.Stat(reviewerCheckout); !os.IsNotExist(err) {
		t.Fatalf("the release kept the reviewer's checkout at %s: %v", reviewerCheckout, err)
	}
}
