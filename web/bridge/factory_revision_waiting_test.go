package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// revisionWaitingAPI is a status route over one journal whose clock is pinned,
// so a derived waiting time is the fixture's rather than the wall clock's.
func revisionWaitingAPI(t *testing.T) (*factoryAPI, *FactoryStore, *FactoryController) {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fixed := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	c := NewFactoryController(store, nil, func() time.Time { return fixed })
	return &factoryAPI{store: store, controller: c}, store, c
}

// savedProposal is one proposal as the journal holds it: a candidate against
// the item's active revision in the given status and assessment state.
func savedProposal(t *testing.T, store *FactoryStore, request, status, assessment string, at time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	created, err := store.Create(req, at)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Update(created.ID, request+"-fixture", created.Version, json.RawMessage(`{"kind":"fixture"}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		if len(dst.Approvals) == 0 {
			dst.Approvals = []FactoryApproval{{
				Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
				PlanHash: FactoryPlanHash(dst.Draft.Plan, dst.Draft.Spec),
				Config:   dst.Draft.Config, ApprovedAt: at,
			}}
		}
		active := dst.Approvals[len(dst.Approvals)-1]
		plan, spec := "a revised plan\n", "a spec"
		id := "proposal-" + request
		proposal := FactoryRevisionProposal{
			ID: id, Version: 3,
			BaseRevision: active.Revision, BaseHash: active.PlanHash,
			Plan: plan, Spec: spec, CandidateHash: FactoryPlanHash(plan, spec),
			CreatedBy: "studio", AutoAssess: true, Status: status,
			AssessmentState: assessment,
			CreatedAt:       at.Add(-time.Minute), UpdatedAt: at.Add(-time.Minute),
		}
		if assessment == "pending" || assessment == "assessing" {
			// A pending assessment must name the attempt it intends, which is
			// what the journal requires of one.
			proposal.AssessmentAttemptID = factoryRevisionAssessmentAttemptID(id)
		}
		dst.Proposals = []FactoryRevisionProposal{proposal}
		// A disabled worker's effect would otherwise put the next move with
		// the worker, which is the case these tests prove the proposal
		// overrides.
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "dispatched",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: active.Revision,
			CreatedAt: at,
		}}
		return nil
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestFactoryStatusReportsAPlanChangeWaitingForThePerson is task 1 of the plan
// change review plan: a proposal the person has to authorize is their move,
// whatever the item's work is doing, and the status names it so a client can
// open it.
func TestFactoryStatusReportsAPlanChangeWaitingForThePerson(t *testing.T) {
	for _, status := range []string{"proposed", "awaiting_authorization"} {
		for _, assessment := range []string{"not_requested", "assessed", "unavailable", "failed", "uncertain"} {
			t.Run(status+"/"+assessment, func(t *testing.T) {
				api, store, _ := revisionWaitingAPI(t)
				item := savedProposal(t, store, "plan-change", status, assessment, api.statusNow())

				st, err := api.Status(context.Background(), item.ID)
				if err != nil {
					t.Fatal(err)
				}
				if st.WaitingOn != contract.FactoryWaitingPerson {
					t.Fatalf("waitingOn = %q, want %q: the person has the plan change to authorize", st.WaitingOn, contract.FactoryWaitingPerson)
				}
				// The time is when the proposal was saved, not when its
				// effect was dispatched: the person has waited since the
				// change was proposed.
				if want := item.Proposals[0].CreatedAt; !st.WaitingSince.Equal(want) {
					t.Fatalf("waitingSince = %s, want the proposal's %s", st.WaitingSince, want)
				}
				if st.PendingRevision == nil {
					t.Fatal("the status names no pending revision, so a client cannot open it")
				}
				if st.PendingRevision.ID != item.Proposals[0].ID {
					t.Fatalf("pendingRevision.id = %q, want %q", st.PendingRevision.ID, item.Proposals[0].ID)
				}
				// The version is what an authorization names, so a client
				// that read the status can send it without a second read.
				if st.PendingRevision.Version != item.Proposals[0].Version {
					t.Fatalf("pendingRevision.version = %d, want %d", st.PendingRevision.Version, item.Proposals[0].Version)
				}
			})
		}
	}
}

// TestFactoryStatusDoesNotReportASettledPlanChange proves a proposal the
// person has already answered is not their move again: authorized (waiting to
// activate), activated, rejected and superseded all leave the item to the work
// it is doing.
func TestFactoryStatusDoesNotReportASettledPlanChange(t *testing.T) {
	for _, status := range []string{"authorized", "activated", "rejected", "superseded", "follow_up_pending", "followed_up"} {
		t.Run(status, func(t *testing.T) {
			api, store, _ := revisionWaitingAPI(t)
			item := savedProposal(t, store, "settled", status, "assessed", api.statusNow())

			st, err := api.Status(context.Background(), item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if st.WaitingOn == contract.FactoryWaitingPerson {
				t.Fatalf("waitingOn = %q: proposal %s is %s and no longer the person's", st.WaitingOn, item.Proposals[0].ID, status)
			}
			if st.PendingRevision != nil {
				t.Fatalf("pendingRevision names %s, which is %s", st.PendingRevision.ID, status)
			}
		})
	}
}

// TestFactoryStatusWaitsForTheSettlingAssessment proves a proposal whose
// planner is still judging it is not yet the person's: the assessment decides
// what is being asked, so offering it before it lands would ask the person to
// answer half a question.
func TestFactoryStatusWaitsForTheSettlingAssessment(t *testing.T) {
	for _, assessment := range []string{"pending", "assessing"} {
		t.Run(assessment, func(t *testing.T) {
			api, store, _ := revisionWaitingAPI(t)
			item := savedProposal(t, store, "assessing", "proposed", assessment, api.statusNow())

			st, err := api.Status(context.Background(), item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if st.WaitingOn == contract.FactoryWaitingPerson {
				t.Fatalf("waitingOn = %q, want the worker's: the assessment (%s) has not landed", st.WaitingOn, assessment)
			}
			if st.PendingRevision != nil {
				t.Fatal("pendingRevision named a proposal whose assessment is still running")
			}
		})
	}
}
