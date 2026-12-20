package bridge

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestFactoryChecksRefusalIsOneWording pins module D1: one predicate answers
// whether an approval's CI configuration is settled, and one refusal says why an
// unsettled approval is refused, naming both fields a caller can state.
func TestFactoryChecksRefusalIsOneWording(t *testing.T) {
	if !factoryChecksSettled(FactoryConfig{ExpectedChecks: []FactoryCheckKey{{Kind: "check_run", Name: "build", AppID: 7}}}) {
		t.Fatal("one expected check is settled")
	}
	if !factoryChecksSettled(FactoryConfig{NoRequiredCIAcknowledged: true}) {
		t.Fatal("acknowledging that none are required is settled")
	}
	if factoryChecksSettled(FactoryConfig{ExpectedChecks: []FactoryCheckKey{}, NoRequiredCIAcknowledged: false}) {
		t.Fatal("an explicitly empty list with no acknowledgement is unsettled")
	}
	if factoryChecksSettled(FactoryConfig{}) {
		t.Fatal("no list and no acknowledgement is unsettled")
	}
	err := factoryChecksRefusal()
	if !errors.Is(err, errFactoryConfig) {
		t.Fatalf("the refusal is %v, want errFactoryConfig", err)
	}
	for _, want := range []string{"expectedChecks", "noRequiredCIAcknowledged"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal %q does not name %s", err.Error(), want)
		}
	}
	if !strings.Contains(factoryChecksRefusalText, "expectedChecks") ||
		!strings.Contains(factoryChecksRefusalText, "noRequiredCIAcknowledged") {
		t.Fatalf("the refusal text %q does not name both fields", factoryChecksRefusalText)
	}
}

// TestApprovalOfAnUnsettledDraftIsRefusedEverywhere pins module D1: the same
// draft — no expected checks, and no acknowledgement that the repository
// requires none — is refused by the HTTP command route and the
// factory_approve_and_queue tool in one wording, and the status withholds
// approve from the actions it offers.
func TestApprovalOfAnUnsettledDraftIsRefusedEverywhere(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	req := f.handoff("unsettled-draft")
	req.Config.ExpectedChecks = nil
	req.Config.NoRequiredCIAcknowledged = false
	draft := f.created(t, req)
	if factoryChecksSettled(draft.Draft.Config) {
		t.Fatalf("the draft is settled: %+v", draft.Draft.Config)
	}

	// POST /api/factory/items/{id}/commands names the reason the bridge wrote.
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+draft.ID+"/commands",
		FactoryCommand{RequestID: "unsettled/approve", Kind: "approve", ExpectedVersion: draft.Version}, f.headers())
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("the HTTP approval: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	decodeBody(t, rec, &body)
	if body.Code != factoryCodeUnsupported {
		t.Fatalf("the HTTP refusal code = %q, want %q", body.Code, factoryCodeUnsupported)
	}
	if !strings.Contains(body.Error, factoryChecksRefusalText) {
		t.Fatalf("the HTTP refusal %q does not carry the one wording", body.Error)
	}

	// factory_approve_and_queue reports the same code and the one wording.
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolApproveAndQueue,
		f.approve(draft.ID, "unsettled-tool", draft.Version, factoryAuthorityUserDirected))
	if !reply.IsError {
		t.Fatalf("the tool approved an unsettled draft: %v", value)
	}
	if value["code"] != factoryCodeUnsupported {
		t.Fatalf("the tool refusal code = %v, want %q", value["code"], factoryCodeUnsupported)
	}
	if value["field"] != "items[0].itemId" {
		t.Fatalf("the tool refusal field = %v, want items[0].itemId", value["field"])
	}
	if value["message"] != factoryChecksRefusalText {
		t.Fatalf("the tool refusal message = %q, want %q", value["message"], factoryChecksRefusalText)
	}

	// The status withholds approve from the actions it offers.
	now := time.Now().UTC()
	items := func() []FactoryItem { return f.store.List() }
	if actions := factoryAdmittedActions(draft, nil, items, now); factoryActionOffered(actions, "approve") {
		t.Fatalf("the status offers approve for an unsettled draft: %v", actions)
	}
	if factoryAdmitsAction("approve", draft, func() FactoryItem { return draft }, nil, items, now) {
		t.Fatal("the admission probe admits approve for an unsettled draft")
	}

	// The controller's own error is the sentinel carrying the one refusal.
	api, ok := f.srv.factory.(*factoryAPI)
	if !ok {
		t.Fatalf("the server's factory is %T, not *factoryAPI", f.srv.factory)
	}
	_, err := api.CommandAuthorized(context.Background(), draft.ID,
		FactoryCommand{RequestID: "unsettled-direct", Kind: "approve", ExpectedVersion: draft.Version},
		f.principal("c1", factoryCapabilityApproveAndQueue))
	if !errors.Is(err, errFactoryConfig) {
		t.Fatalf("the controller refusal is %v, want errFactoryConfig", err)
	}
	if err.Error() != factoryChecksRefusal().Error() {
		t.Fatalf("the controller refusal is %q, want %q", err.Error(), factoryChecksRefusal().Error())
	}

	// Nothing was approved: the draft is still at version 1.
	stored, err := f.store.Get(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "draft" || stored.Version != draft.Version || len(stored.Approvals) != 0 {
		t.Fatalf("a refused approval changed the item: %s at version %d, %d approvals",
			stored.State, stored.Version, len(stored.Approvals))
	}
}

// TestApprovalOfSettledChecksIsUnchanged pins the three ways a draft's CI
// configuration is settled: one expected check, or the acknowledgement, approves
// through the HTTP route as it always did.
func TestApprovalOfSettledChecksIsUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name    string
		checks  []FactoryCheckKey
		acknow  bool
		refused bool
	}{
		{name: "an explicit empty list with no acknowledgement is still refused", checks: []FactoryCheckKey{}, acknow: false, refused: true},
		{name: "one expected check", checks: []FactoryCheckKey{{Kind: "commit_status", Name: "gate"}}, acknow: false},
		{name: "an acknowledgement that none are required", checks: []FactoryCheckKey{}, acknow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMCPFactoryToolFixture(t, fullGrant())
			req := f.handoff("settled-draft")
			req.Config.ExpectedChecks = tc.checks
			req.Config.NoRequiredCIAcknowledged = tc.acknow
			draft := f.created(t, req)

			rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+draft.ID+"/commands",
				FactoryCommand{RequestID: "settled/approve", Kind: "approve", ExpectedVersion: draft.Version}, f.headers())
			if tc.refused {
				if rec.Code != http.StatusUnprocessableEntity {
					t.Fatalf("the refused approval: status %d, body %s", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), factoryChecksRefusalText) {
					t.Fatalf("the refusal %q does not carry the one wording", rec.Body.String())
				}
				stored, err := f.store.Get(draft.ID)
				if err != nil {
					t.Fatal(err)
				}
				if stored.State != "draft" || stored.Version != draft.Version {
					t.Fatalf("a refused approval changed the item: %s at version %d", stored.State, stored.Version)
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("the approval: status %d, body %s", rec.Code, rec.Body.String())
			}
			stored, err := f.store.Get(draft.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.State != "queued" || len(stored.Approvals) != 1 {
				t.Fatalf("the item is %s with %d approvals, want queued with one", stored.State, len(stored.Approvals))
			}
		})
	}
}
