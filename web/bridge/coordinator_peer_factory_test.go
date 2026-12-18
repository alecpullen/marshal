package bridge

// The factory family of the peer interface (multi-host factory design H4).
//
// These tests are written against two real bridge instances: each fixture is a
// whole daemon with its own private state directory, its own instance identity,
// its own coordinator and peer stores, two registered projects whose agents are
// fake ACP children, and a unix socket serving its own socket handler. That
// socket is what a tunnel terminates at, so the home reaches the host the way it
// reaches a host it is enrolled with, and no SSH, no second process and no
// provider call is involved.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryAuthorityIsIndependent pins the first decision: FactoryWorker is a
// fourth authority on the grant, independent of CreateWorker, LinkThread and
// SteerThread. A grant issued with it alone is admitted by the factory family
// and refused by the assignment interface; a grant issued with the assignment
// authorities alone is refused by the factory family.
func TestFactoryAuthorityIsIndependent(t *testing.T) {
	origin := newCoordinatorPeerFixture(t)
	dest := newCoordinatorPeerFixture(t)
	origin.reach(t, "box", dest)

	// The factory authority alone: it admits the factory family and nothing of
	// the assignment interface.
	grant, token := dest.issueGrant(t, origin.instanceID(), dest.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	if !grant.FactoryWorker || grant.CreateWorker || grant.LinkThread || grant.SteerThread {
		t.Fatalf("the issued grant = %+v, want FactoryWorker alone", grant)
	}
	if _, err := dest.srv.coordinatorPeers.store.AuthorizeFactory(dest.instanceID(), token, origin.instanceID(), dest.projectA); err != nil {
		t.Fatalf("the factory family refused a grant that carries its authority: %v", err)
	}
	// The same credential does not admit a worker of the assignment interface:
	// the destination refuses the assignment with the grant's own missing
	// authority, and starts nothing.
	submission := contract.CoordinatorPeerAssignment{
		Origin: origin.instanceID(), Host: dest.instanceID(),
		TaskID: "task-auth", AssignmentID: "asg-auth", ProjectID: dest.projectA,
		Instruction: "Fix the parser", Relationship: contract.CoordinatorAssignmentWorker,
	}
	receipt, rec := dest.submitPeer(t, submission, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("the assignment POST = %d %s", rec.Code, rec.Body)
	}
	if receipt.State != contract.CoordinatorAssignmentFailed || receipt.Failure != contract.CoordinatorFailureUnauthorized {
		t.Fatalf("the assignment answered %s (%s), want failed unauthorized", receipt.State, receipt.Failure)
	}
	if workers := dest.agentsIn(dest.rootA); len(workers) != 0 {
		t.Fatalf("a grant that carries FactoryWorker alone started %d workers", len(workers))
	}

	// The other three authorities alone: they admit the assignment interface
	// and no factory work.
	_, assignToken := dest.issueGrant(t, origin.instanceID(), dest.projectA, contract.CoordinatorPeerGrantRequest{
		CreateWorker: true, LinkThread: true, SteerThread: true,
	})
	if _, err := dest.srv.coordinatorPeers.store.AuthorizeFactory(dest.instanceID(), assignToken, origin.instanceID(), dest.projectA); err == nil {
		t.Fatal("the factory family admitted a grant without its authority")
	}
	// The assignment interface still admits it, so the two families really are
	// separate authorities on the same credential store. A fresh assignment
	// identity names a fresh assignment: the first one already has its receipt.
	second := submission
	second.AssignmentID = "asg-auth-2"
	working, rec := dest.submitPeer(t, second, assignToken)
	if rec.Code != http.StatusOK || working.State != contract.CoordinatorAssignmentRunning {
		t.Fatalf("the assignment answered %s (%s) at %d, want running", working.State, working.Failure, rec.Code)
	}

	// Revocation takes both away, as it did before.
	issued, held, err := dest.srv.coordinatorPeers.store.RevokeGrant(grant.ID)
	if err != nil || !held || !issued.Revoked {
		t.Fatalf("revoke = %+v, %v, %v; want a revoked grant", issued, held, err)
	}
	if _, err := dest.srv.coordinatorPeers.store.AuthorizeFactory(dest.instanceID(), token, origin.instanceID(), dest.projectA); err == nil {
		t.Fatal("a revoked grant still admitted the factory family")
	}
}

// TestFactoryFamilyRefusesAGrantWithoutIt pins the refusal a grant without the
// FactoryWorker authority gets from the factory family: the same opaque refusal
// as a missing grant, whatever else the grant carries.
func TestFactoryFamilyRefusesAGrantWithoutIt(t *testing.T) {
	origin := newCoordinatorPeerFixture(t)
	dest := newCoordinatorPeerFixture(t)
	origin.reach(t, "box", dest)

	_, token := dest.issueGrant(t, origin.instanceID(), dest.projectA, contract.CoordinatorPeerGrantRequest{CreateWorker: true})
	if _, err := dest.srv.coordinatorPeers.store.AuthorizeFactory(dest.instanceID(), token, origin.instanceID(), dest.projectA); !errors.Is(err, errCoordinatorPeerNoGrant) {
		t.Fatalf("the factory family admitted a grant without the FactoryWorker authority: %v", err)
	}
	// And with no credential at all there is no grant to read.
	if _, err := dest.srv.coordinatorPeers.store.AuthorizeFactory(dest.instanceID(), "", origin.instanceID(), dest.projectA); !errors.Is(err, errCoordinatorPeerNoGrant) {
		t.Fatalf("the factory family admitted a request with no credential: %v", err)
	}
}

// factoryPeerFixture is one daemon in the factory family's tests: the peer
// fixture a home reaches, and a registered repository whose main branch the
// factory's mirror is cloned from.
type factoryPeerFixture struct {
	*coordinatorPeerFixture
	repo string // the registered repository a factory item names
	base string // its main branch head
}

// newFactoryPeerFixture builds one daemon with a registered repository, so the
// factory's host operations can spawn a worker on a real checkout.
func newFactoryPeerFixture(t *testing.T) *factoryPeerFixture {
	t.Helper()
	fx := &factoryPeerFixture{coordinatorPeerFixture: newCoordinatorPeerFixture(t)}
	bare := newBareRepoFixture(t)
	fx.repo, fx.base = "repo-1", gitText(t, bare, "rev-parse", "main")
	if err := fx.ws.PutRepo(Repo{ID: fx.repo, URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatalf("register repo: %v", err)
	}
	return fx
}

// factoryPeerItem is one approved item of a home, whose approval froze the
// routes and the native mode its worker runs under. Its project root is the
// home's, which means nothing on the host: the host resolves the project by
// the grant's ID.
func factoryPeerItem(fx *factoryPeerFixture, id string) FactoryItem {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	plan, spec := "the approved plan\n", "the approved spec\n"
	config := FactoryConfig{
		RepoID: fx.repo, ProjectRoot: "/home/elsewhere/project", TargetBranch: "main", Native: true,
		ImplementerRouting:       json.RawMessage(`{"model":"test/frontier"}`),
		ReviewerRouting:          json.RawMessage(`{"model":"test/cheap"}`),
		NoRequiredCIAcknowledged: true, MaxRounds: 5,
	}
	return FactoryItem{
		ID: id, Title: "A peer factory item", State: "implementing",
		RepoID: fx.repo, ProjectRoot: "/home/elsewhere/project", HostID: "peer-a",
		Branch: "marshal/factory/" + id, BaseSHA: fx.base,
		Approvals: []FactoryApproval{{
			Revision: 1, Plan: plan, Spec: spec, PlanHash: FactoryPlanHash(plan, spec),
			Config: config, ApprovedAt: now,
		}},
		Rounds: []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: fx.base}},
	}
}

// factoryPeerSpawnRequest is one spawn the home asks the host to perform.
func factoryPeerSpawnRequest(t *testing.T, home, host *factoryPeerFixture, item FactoryItem, effectID, role string) contract.CoordinatorPeerFactoryRequest {
	t.Helper()
	payload, err := json.Marshal(struct {
		Role string `json:"role"`
	}{role})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	return contract.CoordinatorPeerFactoryRequest{
		Origin: home.instanceID(), Host: host.instanceID(), ProjectID: host.projectA,
		ItemID: item.ID, EffectID: effectID, Operation: "spawn", Item: raw, Payload: payload,
	}
}

// factoryPeerCall posts one factory request to the host's socket and returns the
// receipt, or the recorder when the host refused.
func factoryPeerCall(t *testing.T, host *factoryPeerFixture, op, token string, req contract.CoordinatorPeerFactoryRequest) (contract.CoordinatorPeerFactoryReceipt, *httptest.ResponseRecorder) {
	t.Helper()
	rec := doPeerReq(t, host.srv, http.MethodPost, contract.CoordinatorPeerFactoryPrefix+op, token, req)
	if rec.Code != http.StatusOK {
		return contract.CoordinatorPeerFactoryReceipt{}, rec
	}
	var out contract.CoordinatorPeerFactoryReceipt
	decodeBody(t, rec, &out)
	return out, rec
}

// factoryPeers lists the factory workers the host holds for one home's origin.
func factoryPeers(fx *factoryPeerFixture, origin string) []Agent {
	var out []Agent
	for _, a := range fx.ws.Agents() {
		if a.FactoryItemID != "" && a.FactoryOrigin == origin {
			out = append(out, a)
		}
	}
	return out
}

// factoryPeerWorker decodes a spawn receipt's worker.
func factoryPeerWorker(t *testing.T, receipt contract.CoordinatorPeerFactoryReceipt) FactoryWorker {
	t.Helper()
	var out struct {
		Worker FactoryWorker `json:"worker"`
	}
	if err := json.Unmarshal(receipt.Result, &out); err != nil {
		t.Fatalf("decode spawn result %s: %v", receipt.Result, err)
	}
	return out.Worker
}

// TestRepeatedFactorySpawnReturnsTheSameWorker pins the durable receipt the
// family writes before its side effect: a repeated spawn with the same payload
// answers the same receipt and the same worker, and the host holds one worker.
func TestRepeatedFactorySpawnReturnsTheSameWorker(t *testing.T) {
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	item := factoryPeerItem(host, "item-1")
	req := factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer")

	first, rec := factoryPeerCall(t, host, "spawn", token, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("the first spawn = %d %s", rec.Code, rec.Body)
	}
	if first.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the first spawn's receipt = %s (%s), want done", first.State, first.Failure)
	}
	if first.Origin != home.instanceID() || first.Host != host.instanceID() || first.ItemID != item.ID || first.EffectID != "spawn-1" {
		t.Fatalf("the receipt binds %+v, want the request's identities", first)
	}
	worker := factoryPeerWorker(t, first)
	if worker.AgentID == "" || worker.SessionID == "" || worker.SpawnEffectID != "spawn-1" || worker.Role != "implementer" {
		t.Fatalf("the spawn answered worker %+v", worker)
	}
	workers := factoryPeers(host, home.instanceID())
	if len(workers) != 1 {
		t.Fatalf("the host holds %d workers, want 1", len(workers))
	}
	if workers[0].ID != worker.AgentID || workers[0].FactoryItemID != item.ID || workers[0].SourceRef != host.repo {
		t.Fatalf("the worker is %+v, want %s on repo %s", workers[0], worker.AgentID, host.repo)
	}
	if workers[0].FactoryOrigin != home.instanceID() {
		t.Fatalf("the worker carries origin %q, want %q", workers[0].FactoryOrigin, home.instanceID())
	}

	// The same payload twice is the same operation: the receipt the first
	// request wrote is the answer, with the same worker, and no second worker
	// is started on the host.
	second, rec := factoryPeerCall(t, host, "spawn", token, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("the repeated spawn = %d %s", rec.Code, rec.Body)
	}
	if again := factoryPeerWorker(t, second); again != worker {
		t.Fatalf("the repeat answered worker %+v, want %+v", again, worker)
	}
	if second.State != contract.CoordinatorPeerFactoryDone || !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("the repeat answered receipt %+v, want the first's", second)
	}
	if workers := factoryPeers(host, home.instanceID()); len(workers) != 1 {
		t.Fatalf("two identical spawns left %d workers, want 1", len(workers))
	}
}

// TestChangedPayloadIsAConflict pins the fingerprint: the same key with
// different content is a conflict, and starts nothing more.
func TestChangedPayloadIsAConflict(t *testing.T) {
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	item := factoryPeerItem(host, "item-1")
	req := factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer")
	if _, rec := factoryPeerCall(t, host, "spawn", token, req); rec.Code != http.StatusOK {
		t.Fatalf("the first spawn = %d %s", rec.Code, rec.Body)
	}
	// One key, one payload: a different role under the same key is the
	// conflict, never a second worker.
	changed := factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "reviewer")
	if _, rec := factoryPeerCall(t, host, "spawn", token, changed); rec.Code != http.StatusConflict {
		t.Fatalf("a changed payload = %d %s, want 409", rec.Code, rec.Body)
	}
	if workers := factoryPeers(host, home.instanceID()); len(workers) != 1 {
		t.Fatalf("a conflicting spawn left %d workers, want 1", len(workers))
	}
}

// TestWrongHostRefuses pins the destination's identity: a request that names
// another daemon is refused before anything runs, and so is one with no
// credential, a project outside the grant or another origin's credential.
func TestWrongHostRefuses(t *testing.T) {
	home, other := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	host := newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	other.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	item := factoryPeerItem(host, "item-1")

	wrongHost := factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer")
	wrongHost.Host = other.instanceID()
	if _, rec := factoryPeerCall(t, host, "spawn", token, wrongHost); rec.Code != http.StatusConflict {
		t.Fatalf("a request for another daemon = %d %s, want 409", rec.Code, rec.Body)
	}
	if _, rec := factoryPeerCall(t, host, "spawn", "", factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer")); rec.Code != http.StatusForbidden {
		t.Fatalf("a request with no credential = %d %s, want 403", rec.Code, rec.Body)
	}
	outOfScope := factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer")
	outOfScope.ProjectID = host.projectB
	if _, rec := factoryPeerCall(t, host, "spawn", token, outOfScope); rec.Code != http.StatusForbidden {
		t.Fatalf("a project outside the grant = %d %s, want 403", rec.Code, rec.Body)
	}
	otherOrigin := factoryPeerSpawnRequest(t, other, host, item, "spawn-1", "implementer")
	if _, rec := factoryPeerCall(t, host, "spawn", token, otherOrigin); rec.Code != http.StatusForbidden {
		t.Fatalf("another origin's request = %d %s, want 403", rec.Code, rec.Body)
	}
	if workers := factoryPeers(host, home.instanceID()); len(workers) != 0 {
		t.Fatalf("the refused requests left %d workers, want none", len(workers))
	}
}

// TestTwoHomesReusingAnItemIDDoNotCollide pins the key: the origin is part of
// it, so two homes that reuse one item ID and one effect ID each get their own
// receipt and start their own worker.
func TestTwoHomesReusingAnItemIDDoNotCollide(t *testing.T) {
	home1, home2 := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	host := newFactoryPeerFixture(t)
	home1.reach(t, "box", host.coordinatorPeerFixture)
	home2.reach(t, "box", host.coordinatorPeerFixture)
	_, token1 := host.issueGrant(t, home1.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	_, token2 := host.issueGrant(t, home2.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	item := factoryPeerItem(host, "item-1")

	first, rec := factoryPeerCall(t, host, "spawn", token1, factoryPeerSpawnRequest(t, home1, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK || first.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the first home's spawn = %d %s (%s)", rec.Code, rec.Body, first.State)
	}
	second, rec := factoryPeerCall(t, host, "spawn", token2, factoryPeerSpawnRequest(t, home2, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK || second.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the second home's spawn = %d %s (%s)", rec.Code, rec.Body, second.State)
	}
	firstWorker, secondWorker := factoryPeerWorker(t, first), factoryPeerWorker(t, second)
	if firstWorker.AgentID == "" || secondWorker.AgentID == "" || firstWorker.AgentID == secondWorker.AgentID {
		t.Fatalf("two homes reusing an item ID got workers %+v and %+v, want one each", firstWorker, secondWorker)
	}
	if workers := append(factoryPeers(host, home1.instanceID()), factoryPeers(host, home2.instanceID())...); len(workers) != 2 {
		t.Fatalf("the host holds %d workers, want 2", len(workers))
	}
	// Each home's repeat is its own receipt: the worker its first request wrote.
	again1, rec := factoryPeerCall(t, host, "spawn", token1, factoryPeerSpawnRequest(t, home1, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK || factoryPeerWorker(t, again1) != firstWorker {
		t.Fatalf("the first home's repeat = %d %s %+v", rec.Code, rec.Body, again1)
	}
	again2, rec := factoryPeerCall(t, host, "spawn", token2, factoryPeerSpawnRequest(t, home2, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK || factoryPeerWorker(t, again2) != secondWorker {
		t.Fatalf("the second home's repeat = %d %s %+v", rec.Code, rec.Body, again2)
	}
	if workers := append(factoryPeers(host, home1.instanceID()), factoryPeers(host, home2.instanceID())...); len(workers) != 2 {
		t.Fatalf("the repeats left %d workers, want 2", len(workers))
	}
}

// TestPeerSpawnRunsUnderTheHostsTrust pins the host's own trust on a peer
// spawn (design H4, decision 4): a project with its own config that the host
// does not trust refuses the spawn, and one it trusts starts the worker.
func TestPeerSpawnRunsUnderTheHostsTrust(t *testing.T) {
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	item := factoryPeerItem(host, "item-1")

	// The host does not trust the project: the spawn is refused, and nothing
	// is started on the host. The decision is read when the child answers, so
	// the one child sees a project's trust flip between the two requests.
	trusted := false
	scriptedTrust(host.f, func(string) bool { return trusted })
	refused, rec := factoryPeerCall(t, host, "spawn", token, factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK {
		t.Fatalf("the untrusted spawn = %d %s", rec.Code, rec.Body)
	}
	if refused.State != contract.CoordinatorPeerFactoryRefused {
		t.Fatalf("the untrusted spawn's receipt = %s, want refused", refused.State)
	}
	if workers := factoryPeers(host, home.instanceID()); len(workers) != 0 {
		t.Fatalf("an untrusted project started %d workers", len(workers))
	}

	// The host trusts it: the spawn starts the worker there.
	trusted = true
	started, rec := factoryPeerCall(t, host, "spawn", token, factoryPeerSpawnRequest(t, home, host, item, "spawn-2", "implementer"))
	if rec.Code != http.StatusOK || started.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the trusted spawn = %d %s (%s)", rec.Code, rec.Body, started.State)
	}
	if workers := factoryPeers(host, home.instanceID()); len(workers) != 1 {
		t.Fatalf("a trusted project started %d workers, want 1", len(workers))
	}
}

// TestRevocationStopsTheOriginsWorkers pins decision 5: revoking a grant with
// the FactoryWorker authority stops that origin's running factory workers for
// the project on the host, their receipts say revoked, and their checkouts
// follow the release rule (they are kept until the release pass).
func TestRevocationStopsTheOriginsWorkers(t *testing.T) {
	prev := stopGrace
	stopGrace = 20 * time.Millisecond
	t.Cleanup(func() { stopGrace = prev })

	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	grant, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	item := factoryPeerItem(host, "item-1")
	spawned, rec := factoryPeerCall(t, host, "spawn", token, factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK || spawned.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the spawn = %d %s (%s)", rec.Code, rec.Body, spawned.State)
	}
	worker := factoryPeerWorker(t, spawned)
	if _, err := host.f.runtimeForAgent(worker.AgentID); err != nil {
		t.Fatalf("the worker has no runtime before the revocation: %v", err)
	}

	// A grant covers one project: another project of the same home keeps its
	// worker when this project's grant is revoked.
	_, tokenB := host.issueGrant(t, home.instanceID(), host.projectB, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	itemB := factoryPeerItem(host, "item-2")
	reqB := factoryPeerSpawnRequest(t, home, host, itemB, "spawn-1", "implementer")
	reqB.ProjectID = host.projectB
	spawnedB, rec := factoryPeerCall(t, host, "spawn", tokenB, reqB)
	if rec.Code != http.StatusOK || spawnedB.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the other project's spawn = %d %s (%s)", rec.Code, rec.Body, spawnedB.State)
	}
	workerB := factoryPeerWorker(t, spawnedB)

	// Revoking the grant stops the origin's worker on the host.
	revokeRec := doSocketReq(t, host.srv, http.MethodDelete, coordinatorPeerGrantsPath+"/"+grant.ID, nil, nil)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("revoke = %d %s", revokeRec.Code, revokeRec.Body)
	}
	if _, err := host.f.runtimeForAgent(worker.AgentID); err == nil {
		t.Fatal("a revoked grant left the origin's worker running")
	}
	if _, err := host.f.runtimeForAgent(workerB.AgentID); err != nil {
		t.Fatal("revoking one project's grant stopped another project's worker")
	}
	// The receipt says revoked, so a repeated request reads that rather than
	// running again, and the worker's checkout is kept until the grace.
	rec2, held, err := host.srv.coordinatorPeers.factory.store.Receipt(home.instanceID(), item.ID, "spawn-1", "spawn")
	if err != nil || !held {
		t.Fatalf("the receipt = %+v, %v, %v", rec2, held, err)
	}
	if !rec2.Receipt.Revoked || rec2.Receipt.State != contract.CoordinatorPeerFactoryRevoked {
		t.Fatalf("the receipt = %s, revoked=%v; want revoked", rec2.Receipt.State, rec2.Receipt.Revoked)
	}
	// The revocation is durable: a store reopened from disk reads the same
	// receipt revoked.
	reopened, err := openCoordinatorPeerFactoryStore(filepath.Join(host.f.stateDir, coordinatorPeerFactoryStateSubpath), nil)
	if err != nil {
		t.Fatalf("reopen the factory store: %v", err)
	}
	persisted, held, err := reopened.Receipt(home.instanceID(), item.ID, "spawn-1", "spawn")
	if err != nil || !held || !persisted.Receipt.Revoked || persisted.Receipt.State != contract.CoordinatorPeerFactoryRevoked {
		t.Fatalf("the reopened store reads %+v, %v, %v; want the receipt revoked", persisted.Receipt, held, err)
	}
	agent, ok := host.ws.Agent(worker.AgentID)
	if !ok || !agent.FactoryParked {
		t.Fatalf("the stopped worker's record = %+v, want it parked with its checkout kept", agent)
	}
	// The checkouts are released once the grace has passed, by the release
	// pass (design H4, decision 6).
	host.srv.coordinatorPeerFactoryReleaseRevoked(context.Background(), time.Now().Add(factoryDefaultCheckoutGrace+time.Hour))
	if _, ok := host.ws.Agent(worker.AgentID); ok {
		t.Fatal("the release pass kept a revoked origin's checkout after the grace")
	}
	if _, ok := host.ws.Agent(workerB.AgentID); !ok {
		t.Fatal("the release pass reclaimed another project's worker")
	}
}

// TestRetirementReleasesOnThePeer pins decision 6 and decision 7: a finished
// item's retirement on the home is a release call to the host that holds the
// checkout, made over the family with the home's credential. The host stops the
// worker and reclaims its checkout through the ordinary path.
func TestRetirementReleasesOnThePeer(t *testing.T) {
	prev := stopGrace
	stopGrace = 20 * time.Millisecond
	t.Cleanup(func() { stopGrace = prev })

	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	home.recordCredential(t, host.instanceID(), host.projectA, token)
	item := factoryPeerItem(host, "item-1")
	spawned, rec := factoryPeerCall(t, host, "spawn", token, factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK || spawned.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the spawn = %d %s (%s)", rec.Code, rec.Body, spawned.State)
	}
	worker := factoryPeerWorker(t, spawned)
	if worker.Host != "peer-a" {
		t.Fatalf("the worker names host %q, want the home's own host id", worker.Host)
	}
	agent, ok := host.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("the host holds no worker %s", worker.AgentID)
	}
	checkout := agent.Project

	// The home's factory runs on its own effects adapter, with the host named
	// by the test: the credential is the home's private one and the tunnel is
	// the one its enrollment keeps.
	effects := NewFactoryEffects(home.f).(*factoryEffects)
	effects.SetPeerHost(home.srv, "peer-a", host.instanceID(), host.projectA)

	// The item is finished, and its retirement reclaims the host's checkout.
	item.State = "closed"
	effect := FactoryEffect{ID: "retire-1", Kind: factoryRetireKind, Status: "prepared", WorkerRole: "implementer", Worker: &worker}
	if _, err := effects.Execute(context.Background(), item, effect); err != nil {
		t.Fatalf("the retirement was refused: %v", err)
	}
	if _, ok := host.ws.Agent(worker.AgentID); ok {
		t.Fatal("the retirement kept the host's worker record")
	}
	if _, err := host.f.runtimeForAgent(worker.AgentID); err == nil {
		t.Fatal("the retirement left the host's worker running")
	}
	if _, err := os.Stat(checkout); !os.IsNotExist(err) {
		t.Fatalf("the retirement kept the host's checkout at %s: %v", checkout, err)
	}
}

// TestSerializedControlsOverTheFamily pins the two keyless controls that
// change the host: reattach and settle-lost. The home sends neither an effect
// identity (both call workerCall, and nothing on those paths attaches one), so
// each is admitted without a key and serialized by its item rather than
// refused for a missing effect identity, and a repeated request is satisfied
// by the state the first left.
func TestSerializedControlsOverTheFamily(t *testing.T) {
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	item := factoryPeerItem(host, "item-1")
	spawned, rec := factoryPeerCall(t, host, "spawn", token, factoryPeerSpawnRequest(t, home, host, item, "spawn-1", "implementer"))
	if rec.Code != http.StatusOK || spawned.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the spawn = %d %s (%s)", rec.Code, rec.Body, spawned.State)
	}
	worker := factoryPeerWorker(t, spawned)

	// The request the home sends for either control: the worker, and no
	// effect identity.
	control := func(op string) contract.CoordinatorPeerFactoryRequest {
		payload, err := json.Marshal(struct {
			Worker *FactoryWorker `json:"worker"`
		}{&worker})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		return contract.CoordinatorPeerFactoryRequest{
			Origin: home.instanceID(), Host: host.instanceID(), ProjectID: host.projectA,
			ItemID: item.ID, Operation: op, Item: raw, Payload: payload,
		}
	}

	// reattach on a live worker is admitted, not a 400 for a missing effect
	// identity, and it changes nothing.
	reattached, rec := factoryPeerCall(t, host, "reattach", token, control("reattach"))
	if rec.Code != http.StatusOK {
		t.Fatalf("reattach = %d %s, want 200", rec.Code, rec.Body)
	}
	if reattached.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("reattach's receipt = %s (%s), want done", reattached.State, reattached.Failure)
	}
	if _, err := host.f.runtimeForAgent(worker.AgentID); err != nil {
		t.Fatalf("reattach stopped a live worker: %v", err)
	}

	// settle-lost parks the live worker, and a repeated settle-lost is
	// satisfied by the parked worker and changes nothing.
	settled, rec := factoryPeerCall(t, host, "settle-lost", token, control("settle-lost"))
	if rec.Code != http.StatusOK {
		t.Fatalf("settle-lost = %d %s, want 200", rec.Code, rec.Body)
	}
	if settled.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("settle-lost's receipt = %s (%s), want done", settled.State, settled.Failure)
	}
	if _, err := host.f.runtimeForAgent(worker.AgentID); err == nil {
		t.Fatal("settle-lost left the worker's runtime running")
	}
	a, ok := host.ws.Agent(worker.AgentID)
	if !ok || !a.FactoryParked {
		t.Fatalf("settle-lost's worker record = %+v, want it parked", a)
	}
	again, rec := factoryPeerCall(t, host, "settle-lost", token, control("settle-lost"))
	if rec.Code != http.StatusOK || again.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the repeated settle-lost = %d %s (%s)", rec.Code, rec.Body, again.State)
	}
}
