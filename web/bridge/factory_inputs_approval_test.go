// web/bridge/factory_inputs_approval_test.go — an approval refuses a draft
// whose approved inputs the repository cannot supply (design D5).
package bridge

import (
	"encoding/json"
	"path/filepath"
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

// newSourcedMCPFactoryFixture builds the submit tool's fixture over a reachable
// local repository, so a plan of a submission can name a source the bridge can
// read: the defaults fixture's own repository URL is a constructed forge that is
// never called.
func newSourcedMCPFactoryFixture(t *testing.T, grant MCPFactoryProjectGrant) (*mcpFactoryToolFixture, *sourceFixture) {
	t.Helper()
	sourced := newSourceCreateFixture(t)
	f := sourced.factoryDefaultsFixture
	projectID, ok := f.fleet.ws.ProjectID(f.root)
	if !ok {
		t.Fatal("a registered project has no factory id")
	}
	fx := &factoryMCPFixture{factoryDefaultsFixture: f, projectID: projectID, dir: filepath.Dir(f.store.file.Name())}
	fx.addClient(t, "c1", grant)
	grant.ProjectID = projectID
	id, token := testAddClient(t, f.srv, MCPClient{ID: "c1", Name: "claude", FactoryGrants: []MCPFactoryProjectGrant{grant}})
	return &mcpFactoryToolFixture{factoryMCPFixture: fx, clientID: id, token: token}, sourced.remote
}

// TestSubmitPlansRefusesAnUnreachableInputOnRepeat: a submission that approves
// is one more place a draft is approved. Its first attempt reads the sources it
// names, but a repeat of the same call replays each plan from the journal — no
// source is read again — and then approves whatever its draft has come to
// record. The check the other approval surfaces make has to run there too, or a
// draft whose recorded commit has gone is queued and its worker stops mid-run,
// which is exactly what design D5 keeps out of a run.
func TestSubmitPlansRefusesAnUnreachableInputOnRepeat(t *testing.T) {
	f, remote := newSourcedMCPFactoryFixture(t, fullGrant())
	remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the approved plan\n"})

	config := f.submitConfig()
	sourced := f.submittedPlan("ui", map[string]any{
		"config": config, "plan": "",
		"planSource": map[string]any{"ref": "docs/x", "path": "docs/plan.md"},
	})
	args := f.submitArgs("feature-input-check",
		f.submittedPlan("api", map[string]any{"config": config}), sourced)

	// The first call writes both drafts. The approval is asked for on the
	// repeat, whose plan-create is already spent — so its sources are not read
	// again — and the reachable plan is approved first, leaving the second for
	// the approval's own input check.
	plans := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if plans[0]["state"] != "draft" || plans[1]["state"] != "draft" {
		t.Fatalf("the first attempt answered %v, want both a draft", plans)
	}
	uiID := plans[1]["itemId"].(string)

	// The draft's recorded input moves to a commit the mirror cannot fetch — a
	// force-push between two attempts.
	missing := strings.Repeat("1a", 20)
	item, err := f.store.Get(uiID)
	if err != nil {
		t.Fatal(err)
	}
	written, err := f.store.Update(item.ID, "fix-ui", item.Version, json.RawMessage(`{"rewrite":true}`), func(dst *FactoryItem) error {
		dst.Draft.PlanFrom = &FactorySource{Ref: "docs/x", Path: "docs/plan.md", Commit: missing, Blob: "b10b"}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("fix the draft: %v", err)
	}

	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}
	resumed := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if resumed[0]["state"] != "approved" {
		t.Fatalf("the repeat did not approve the reachable plan: %v", resumed[0])
	}
	if resumed[1]["state"] != "draft" {
		t.Fatalf("the repeat approved a draft whose input the repository cannot supply: %v", resumed[1])
	}
	refused, _ := resumed[1]["refused"].(string)
	if !strings.Contains(refused, missing[:12]) || !strings.Contains(refused, "docs/plan.md") {
		t.Fatalf("the refusal %q does not name the input and the commit", refused)
	}
	stored, err := f.store.Get(uiID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "draft" || len(stored.Approvals) != 0 || stored.Version != written.Version {
		t.Fatalf("the refused approval left %s at version %d with %d approvals", stored.State, stored.Version, len(stored.Approvals))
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
