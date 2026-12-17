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
	"net/http"
	"testing"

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
	if _, err := dest.srv.coordinatorPeers.store.AuthorizeFactory(dest.instanceID(), token, origin.instanceID(), dest.projectA); err == nil {
		t.Fatal("the factory family admitted a grant without the FactoryWorker authority")
	}
	// And with no credential at all there is no grant to read.
	if _, err := dest.srv.coordinatorPeers.store.AuthorizeFactory(dest.instanceID(), "", origin.instanceID(), dest.projectA); err == nil {
		t.Fatal("the factory family admitted a request with no credential")
	}
}
