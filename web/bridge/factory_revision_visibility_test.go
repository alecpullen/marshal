package bridge

import (
	"context"
	"testing"
	"time"
)

// TestProposeWithoutPlannerIsNotRequested proves task 1 of the revision
// visibility plan: a host with no planner installed records no assessment
// intent, so the proposal is already the person's in the very next status
// read, with no pass in between.
func TestProposeWithoutPlannerIsNotRequested(t *testing.T) {
	api, store, ctl := revisionWaitingAPI(t)
	fixed := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	req := factoryReq()
	req.RequestID = "no-planner"
	req.Config.TargetBranch = "main"
	created, err := store.Create(req, fixed)
	if err != nil {
		t.Fatal(err)
	}
	approved, err := ctl.Command(context.Background(), created.ID, FactoryCommand{RequestID: "approve", Kind: "approve", ExpectedVersion: created.Version})
	if err != nil {
		t.Fatal(err)
	}
	active := approved.Approvals[len(approved.Approvals)-1]
	plan, spec := "revised plan\n", "revised spec"
	proposed, err := ctl.Command(context.Background(), approved.ID, FactoryCommand{
		RequestID: "propose", Kind: "revision_propose", ExpectedVersion: approved.Version,
		Revision: &FactoryRevisionCommand{
			BaseRevision: active.Revision, BaseHash: active.PlanHash,
			Plan: plan, Spec: spec, CandidateHash: FactoryPlanHash(plan, spec),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := proposed.Proposals[0].AssessmentState; got != "not_requested" {
		t.Fatalf("assessmentState = %q, want not_requested: no planner is installed to honour an intent", got)
	}
	st, err := api.Status(context.Background(), approved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.PendingRevision == nil {
		t.Fatal("pendingRevision is nil straight after the command: the person cannot see the change")
	}
	if st.PendingRevision.ID != proposed.Proposals[0].ID {
		t.Fatalf("pendingRevision.id = %q, want %q", st.PendingRevision.ID, proposed.Proposals[0].ID)
	}
}

// TestProposeWithPlannerIsPending proves an installed planner keeps the
// assessment intent: the proposal starts pending until a pass answers it.
func TestProposeWithPlannerIsPending(t *testing.T) {
	f := newRevisionFixture(t)
	planner := &fakeRevisionPlanner{available: true, store: f.store, itemID: f.item.ID}
	planner.assess = func(req RevisionAssessmentRequest) (FactoryRevisionAssessment, error) {
		return judgementFor(req, "routine_clarification", "amend", "interrupt"), nil
	}
	f.ctl.setRevisionPlanner(planner)

	saved, err := f.propose("rev-1", "plan v2\n", "spec v2")
	if err != nil {
		t.Fatal(err)
	}
	proposal := saved.Proposals[0]
	if proposal.AssessmentState != "pending" {
		t.Fatalf("assessmentState = %q, want pending: a planner is installed", proposal.AssessmentState)
	}
	if proposal.AssessmentAttemptID != factoryRevisionAssessmentAttemptID(proposal.ID) {
		t.Fatalf("assessmentAttemptId = %q, want the proposal's first attempt", proposal.AssessmentAttemptID)
	}
}
