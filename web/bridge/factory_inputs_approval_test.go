// web/bridge/factory_inputs_approval_test.go — an approval refuses a draft
// whose approved inputs the repository cannot supply (design D5).
package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// rewriteDraft states a draft whose recorded input the repository no longer
// holds. The record was written while the file was readable, so moving it is
// what a force-push, a prune or a mirror that never held the commit looks like
// from the journal's side.
func (fx *sourceCreateFixture) rewriteDraft(t *testing.T, item FactoryItem, mutate func(*FactoryCreate)) FactoryItem {
	t.Helper()
	updated, err := fx.store.Update(item.ID, "rewrite-draft", item.Version, json.RawMessage(`{"rewrite":true}`), func(dst *FactoryItem) error {
		mutate(&dst.Draft)
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("rewrite draft: %v", err)
	}
	return updated
}

// TestApprovalRefusesAnUnreachableInput is the incident this plan answers: two
// items could not read a design document at a commit their checkouts never
// held, and found out mid-run. The approval is where a person can still act, so
// the refusal belongs there, and it names the input and the commit.
func TestApprovalRefusesAnUnreachableInput(t *testing.T) {
	missingCommit := strings.Repeat("1a", 20)
	for _, tc := range []struct {
		name   string
		mutate func(*FactoryCreate)
		want   []string
	}{
		{
			name:   "a commit the mirror cannot fetch",
			mutate: func(d *FactoryCreate) { d.PlanFrom.Commit = missingCommit },
			want:   []string{"docs/plan.md", missingCommit[:12]},
		},
		{
			name:   "a file missing at a reachable commit",
			mutate: func(d *FactoryCreate) { d.PlanFrom.Path = "docs/missing.md" },
			want:   []string{"docs/missing.md"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newSourceCreateFixture(t)
			commit := fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})

			req := fx.handoffWith("sourced-1")
			req.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
			item := fx.created(t, req)
			if item.Draft.PlanFrom == nil || item.Draft.PlanFrom.Commit != commit {
				t.Fatalf("the draft records %+v, want commit %s", item.Draft.PlanFrom, commit)
			}
			item = fx.rewriteDraft(t, item, tc.mutate)

			rec := fx.approve(t, item.ID, FactoryCommand{
				RequestID: "approve-1", Kind: "approve", ExpectedVersion: item.Version,
			})
			if rec.Code != 422 {
				t.Fatalf("approve: status %d, body %s", rec.Code, rec.Body.String())
			}
			var body struct {
				Error  string `json:"error"`
				Reason string `json:"reason"`
				Field  string `json:"field"`
			}
			decodeBody(t, rec, &body)
			if body.Field != "planSource" {
				t.Fatalf("refusal field = %q, want planSource (body %s)", body.Field, rec.Body.String())
			}
			if !strings.Contains(body.Reason, "commit") {
				t.Fatalf("the reason does not name the commit: %q", body.Reason)
			}
			// A file named in the reason is the one the draft recorded, and a
			// commit is the one the approval would have bound.
			for _, want := range tc.want {
				if !strings.Contains(body.Reason, want) {
					t.Fatalf("reason %q does not carry %q", body.Reason, want)
				}
			}
			// Nothing was approved, and the draft is still where a person can
			// fix it.
			stored, err := fx.store.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(stored.Approvals) != 0 || stored.State != "draft" {
				t.Fatalf("the item was approved anyway: state %s, %d approvals", stored.State, len(stored.Approvals))
			}
		})
	}
}

// TestApprovalOfReachableInputsIsUnchanged proves the check refuses only what
// the repository cannot supply: an approval whose inputs are where the draft
// says they are is applied as it always was.
func TestApprovalOfReachableInputsIsUnchanged(t *testing.T) {
	fx := newSourceCreateFixture(t)
	commit := fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})

	req := fx.handoffWith("sourced-1")
	req.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
	item := fx.created(t, req)

	rec := fx.approve(t, item.ID, FactoryCommand{
		RequestID: "approve-1", Kind: "approve", ExpectedVersion: item.Version,
	})
	if rec.Code != 200 {
		t.Fatalf("approve: status %d, body %s", rec.Code, rec.Body.String())
	}
	stored, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "queued" || len(stored.Approvals) != 1 {
		t.Fatalf("state %s, %d approvals, want queued with one", stored.State, len(stored.Approvals))
	}
	if stored.Approvals[0].PlanFrom == nil || stored.Approvals[0].PlanFrom.Commit != commit {
		t.Fatalf("approval record = %+v, want commit %s", stored.Approvals[0].PlanFrom, commit)
	}
}
