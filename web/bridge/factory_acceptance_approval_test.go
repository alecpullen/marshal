package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// approveCriteriaDraft approves one draft through the Studio command path with
// the settings version the review displayed, so the catalog digest check and
// the criteria freeze both run the production way.
func approveCriteriaDraft(t *testing.T, fx *mcpFactoryToolFixture, id, requestID string) FactoryItem {
	t.Helper()
	api := fx.api.(*factoryAPI)
	item, err := fx.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	version, err := api.FactorySettingsVersion(item.ProjectRoot)
	if err != nil {
		t.Fatalf("settings version: %v", err)
	}
	saved, err := api.Command(context.Background(), id, FactoryCommand{
		RequestID: requestID, Kind: "approve", ExpectedVersion: item.Version, SettingsVersion: version,
	})
	if err != nil {
		t.Fatalf("approve %s: %v", id, err)
	}
	return saved
}

// criteriaDraft creates one draft carrying the build/observe criterion.
func criteriaDraft(t *testing.T, fx *mcpFactoryToolFixture, requestID string, criteria ...FactoryAcceptanceCriterion) FactoryItem {
	t.Helper()
	req := fx.handoff(requestID)
	if criteria == nil {
		criteria = []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
		}
	}
	req.AcceptanceCriteria = criteria
	return fx.createDraft(t, fx.clientID, req)
}

// TestFactoryAcceptanceCriteriaApproval covers plan task 2: an approval freezes
// the resolved criteria and digest, a changed catalog before approval is
// refused, a revision that changes mode or case is bound by its authorization
// and activated exactly, a route-only amendment preserves criteria, two-item
// approval freezes each item's own criteria, replay is idempotent, and legacy
// approvals stay byte-stable.
func TestFactoryAcceptanceCriteriaApproval(t *testing.T) {
	t.Run("approval freezes resolved criteria and digest with replay", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		item := criteriaDraft(t, fx, "approval-freeze", testCriterion("build", "marshal-prepush", "prepublish-case", "observe"), testCriterion("smoke", "marshal-prepush", "second-case", "required"))

		saved := approveCriteriaDraft(t, fx, item.ID, "approve-freeze")
		if len(saved.Approvals) != 1 {
			t.Fatalf("approvals = %d, want 1", len(saved.Approvals))
		}
		approval := saved.Approvals[0]
		if len(approval.AcceptanceCriteria) != 2 {
			t.Fatalf("frozen criteria = %+v", approval.AcceptanceCriteria)
		}
		for _, c := range approval.AcceptanceCriteria {
			if c.ProfileDigest != "sha256:profile-one" {
				t.Fatalf("frozen profile digest = %q, want sha256:profile-one", c.ProfileDigest)
			}
		}
		if approval.AcceptanceCriteriaDigest == "" || approval.AcceptanceCriteriaDigest != factoryAcceptanceCriteriaDigest(approval.AcceptanceCriteria) {
			t.Fatalf("acceptance criteria digest = %q", approval.AcceptanceCriteriaDigest)
		}
		if approval.PlanHash != factoryApprovalHashWithCriteria(approval.Plan, approval.Spec, approval.EditSnapshot, approval.AcceptanceCriteriaDigest) {
			t.Fatalf("plan hash does not bind the frozen criteria")
		}
		if err := validateFactoryItem(saved); err != nil {
			t.Fatalf("approved item does not validate: %v", err)
		}

		// Replaying the same request answers the same approval and writes no
		// second one.
		api := fx.api.(*factoryAPI)
		version, err := api.FactorySettingsVersion(item.ProjectRoot)
		if err != nil {
			t.Fatal(err)
		}
		replayed, err := api.Command(context.Background(), item.ID, FactoryCommand{
			RequestID: "approve-freeze", Kind: "approve", ExpectedVersion: item.Version,
			SettingsVersion: version,
		})
		if err == nil {
			// The request id is spent: the replay answers the stored item
			// regardless of the version the caller read.
			if len(replayed.Approvals) != 1 {
				t.Fatalf("replay appended an approval: %+v", replayed.Approvals)
			}
			if len(replayed.Approvals[0].AcceptanceCriteria) != 2 || replayed.Approvals[0].AcceptanceCriteriaDigest != approval.AcceptanceCriteriaDigest {
				t.Fatalf("replay lost the frozen criteria: %+v", replayed.Approvals[0])
			}
		} else {
			t.Fatalf("replay refused: %v", err)
		}
	})

	t.Run("changed catalog digest before approval is refused", func(t *testing.T) {
		fx, root, canonical := acceptanceCriteriaFixture(t)
		item := criteriaDraft(t, fx, "approval-catalog")
		api := fx.api.(*factoryAPI)
		version, err := api.FactorySettingsVersion(root)
		if err != nil {
			t.Fatalf("settings version: %v", err)
		}
		// The catalog moves between review and approval.
		fx.agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
			if method == "host/verification_profiles" {
				return acceptanceCriteriaProfileResult(canonical, "sha256:profile-two", "sha256:catalog-two", true), nil, true
			}
			return nil, nil, false
		}
		_, err = api.Command(context.Background(), item.ID, FactoryCommand{
			RequestID: "approve-stale-catalog", Kind: "approve", ExpectedVersion: item.Version, SettingsVersion: version,
		})
		if err == nil || !strings.Contains(err.Error(), "settings changed since review") {
			t.Fatalf("approval after a catalog change = %v, want a settings conflict", err)
		}
		// Reread the version and approve: the new descriptor digest is frozen.
		version, err = api.FactorySettingsVersion(root)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := api.Command(context.Background(), item.ID, FactoryCommand{
			RequestID: "approve-new-catalog", Kind: "approve", ExpectedVersion: item.Version, SettingsVersion: version,
		})
		if err != nil {
			t.Fatalf("approve after reread: %v", err)
		}
		if got := saved.Approvals[0].AcceptanceCriteria[0].ProfileDigest; got != "sha256:profile-two" {
			t.Fatalf("frozen profile digest = %q, want the current catalog's", got)
		}
	})

	t.Run("revision changes mode and case through authorization", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		item := criteriaDraft(t, fx, "approval-revision")
		approved := approveCriteriaDraft(t, fx, item.ID, "approve-revision")
		active := approved.Approvals[0]
		if active.AcceptanceCriteria[0].Mode != FactoryAcceptanceModeObserve {
			t.Fatalf("active mode = %q, want observe", active.AcceptanceCriteria[0].Mode)
		}

		api := fx.api.(*factoryAPI)
		revPlan := "revised plan text"
		revSpec := approved.Draft.Spec
		newCriteria := []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "second-case", "required"),
		}
		proposed, err := api.Command(context.Background(), approved.ID, FactoryCommand{
			RequestID: "rev-propose-criteria", Kind: "revision_propose", ExpectedVersion: approved.Version,
			Revision: &FactoryRevisionCommand{
				Plan: revPlan, Spec: revSpec,
				BaseRevision:       active.Revision,
				BaseHash:           active.PlanHash,
				CandidateHash:      FactoryPlanHash(revPlan, revSpec),
				AcceptanceCriteria: newCriteria,
			},
		})
		if err != nil {
			t.Fatalf("propose revision: %v", err)
		}
		if len(proposed.Proposals) != 1 {
			t.Fatalf("proposals = %+v", proposed.Proposals)
		}
		proposal := proposed.Proposals[0]
		if len(proposal.AcceptanceCriteria) != 1 ||
			proposal.AcceptanceCriteria[0].Mode != FactoryAcceptanceModeRequired ||
			proposal.AcceptanceCriteria[0].CaseID != "second-case" {
			t.Fatalf("proposal criteria = %+v", proposal.AcceptanceCriteria)
		}
		if !factoryCriteriaChanged(active.AcceptanceCriteria, proposal.AcceptanceCriteria) {
			t.Fatal("a criteria change was not visible in the revision comparison")
		}
		if proposal.AcceptanceCriteriaDigest == "" || proposal.AcceptanceCriteriaDigest != factoryAcceptanceCriteriaDigest(proposal.AcceptanceCriteria) {
			t.Fatalf("proposal digest = %q", proposal.AcceptanceCriteriaDigest)
		}

		authorize := func(requestID string, mutate func(*FactoryRevisionCommand)) error {
			r := &FactoryRevisionCommand{
				ProposalID: proposal.ID, ProposalVersion: proposal.Version,
				BaseRevision: active.Revision, BaseHash: active.PlanHash,
				CandidateHash: proposal.CandidateHash,
				Routing:       "amend", Strategy: "wait_safe",
				AcceptanceCriteriaDigest: proposal.AcceptanceCriteriaDigest,
			}
			if mutate != nil {
				mutate(r)
			}
			_, err := api.Command(context.Background(), proposed.ID, FactoryCommand{
				RequestID: requestID, Kind: "revision_authorize", ExpectedVersion: proposed.Version, Revision: r,
			})
			return err
		}
		// An authorization naming another criteria digest conflicts.
		if err := authorize("rev-auth-wrong-digest", func(r *FactoryRevisionCommand) {
			r.AcceptanceCriteriaDigest = "sha256:not-this-proposals-criteria"
		}); err == nil || !strings.Contains(err.Error(), "acceptance criteria") {
			t.Fatalf("authorization with another digest = %v, want conflict", err)
		}
		// And so does one naming another criteria list.
		if err := authorize("rev-auth-wrong-list", func(r *FactoryRevisionCommand) {
			r.AcceptanceCriteria = []FactoryAcceptanceCriterion{
				testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
			}
		}); err == nil || !strings.Contains(err.Error(), "acceptance criteria") {
			t.Fatalf("authorization with another criteria list = %v, want conflict", err)
		}
		if err := authorize("rev-auth-ok", nil); err != nil {
			t.Fatalf("authorize revision: %v", err)
		}
		authorized, err := fx.store.Get(proposed.ID)
		if err != nil {
			t.Fatal(err)
		}
		if authorized.Proposals[0].Status != "authorized" {
			t.Fatalf("proposal status = %q, want authorized", authorized.Proposals[0].Status)
		}

		// Activation appends exactly the authorized criteria.
		activated, err := fx.api.(*factoryAPI).controller.activateRevision(authorized, 0)
		if err != nil {
			t.Fatalf("activate revision: %v", err)
		}
		if len(activated.Approvals) != 2 {
			t.Fatalf("approvals = %d, want 2", len(activated.Approvals))
		}
		next := activated.Approvals[1]
		if len(next.AcceptanceCriteria) != 1 || next.AcceptanceCriteria[0].Mode != FactoryAcceptanceModeRequired || next.AcceptanceCriteria[0].CaseID != "second-case" {
			t.Fatalf("activated criteria = %+v", next.AcceptanceCriteria)
		}
		if next.AcceptanceCriteriaDigest != proposal.AcceptanceCriteriaDigest {
			t.Fatalf("activated digest = %q, want proposal's %q", next.AcceptanceCriteriaDigest, proposal.AcceptanceCriteriaDigest)
		}
		if next.PlanHash != factoryApprovalHashWithCriteria(next.Plan, next.Spec, next.EditSnapshot, next.AcceptanceCriteriaDigest) {
			t.Fatal("activated plan hash does not bind the changed criteria")
		}
		// The previous approval keeps what it approved.
		if activated.Approvals[0].AcceptanceCriteria[0].Mode != FactoryAcceptanceModeObserve ||
			activated.Approvals[0].AcceptanceCriteria[0].CaseID != "prepublish-case" {
			t.Fatalf("old approval was rewritten: %+v", activated.Approvals[0].AcceptanceCriteria)
		}
		if factoryRevisionsAlike(activated, 1, 2) {
			t.Fatal("a criteria change was treated as a route-only revision")
		}
		if err := validateFactoryItem(activated); err != nil {
			t.Fatalf("activated item does not validate: %v", err)
		}

		// A later proposal that omits criteria inherits the active approval's,
		// so a plan-only revision cannot silently lower them.
		inherited, err := api.Command(context.Background(), activated.ID, FactoryCommand{
			RequestID: "rev-propose-inherit", Kind: "revision_propose", ExpectedVersion: activated.Version,
			Revision: &FactoryRevisionCommand{
				Plan: "another plan", Spec: revSpec,
				BaseRevision: next.Revision, BaseHash: next.PlanHash,
				CandidateHash: FactoryPlanHash("another plan", revSpec),
			},
		})
		if err != nil {
			t.Fatalf("propose inherited revision: %v", err)
		}
		last := inherited.Proposals[len(inherited.Proposals)-1]
		if !factoryCriteriaResolvedEqual(last.AcceptanceCriteria, next.AcceptanceCriteria) {
			t.Fatalf("inherited criteria = %+v, want %+v", last.AcceptanceCriteria, next.AcceptanceCriteria)
		}
	})

	t.Run("route-only amendment preserves criteria", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		item := criteriaDraft(t, fx, "approval-route")
		approved := approveCriteriaDraft(t, fx, item.ID, "approve-route")
		active := approved.Approvals[0]
		api := fx.api.(*factoryAPI)
		routed, err := api.Command(context.Background(), approved.ID, FactoryCommand{
			RequestID: "route-only", Kind: "set_route", ExpectedVersion: approved.Version,
			ReviewerRouting: json.RawMessage(`{"model":"test/other"}`),
		})
		if err != nil {
			t.Fatalf("set_route: %v", err)
		}
		if len(routed.Approvals) != 2 {
			t.Fatalf("approvals = %d, want 2", len(routed.Approvals))
		}
		next := routed.Approvals[1]
		if !next.RouteOnly {
			t.Fatal("route change was not marked route-only")
		}
		if next.AcceptanceCriteriaDigest != active.AcceptanceCriteriaDigest || !factoryCriteriaResolvedEqual(next.AcceptanceCriteria, active.AcceptanceCriteria) {
			t.Fatalf("route-only revision altered criteria: %+v", next.AcceptanceCriteria)
		}
		if next.PlanHash != active.PlanHash {
			t.Fatal("route-only revision moved the plan hash")
		}
		if !factoryRevisionsAlike(routed, 1, 2) {
			t.Fatal("route-only revision was not alike for evidence")
		}
		if err := validateFactoryItem(routed); err != nil {
			t.Fatalf("routed item does not validate: %v", err)
		}
		// A revision that moves criteria can never be read as route-only.
		fake := next
		fake.RouteOnly = true
		fake.AcceptanceCriteria = []FactoryResolvedAcceptanceCriterion{{
			ID: "build", Assertion: "changed", Profile: "marshal-prepush", ProfileDigest: "sha256:profile-one",
			CaseID: "prepublish-case", Mode: FactoryAcceptanceModeRequired,
		}}
		if factoryApprovalRouteOnlyStep(active, fake) {
			t.Fatal("a criteria change with RouteOnly set passed as route-only")
		}
	})

	t.Run("two-item approval freezes each item's criteria", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		first := criteriaDraft(t, fx, "approval-two-a", testCriterion("build", "marshal-prepush", "prepublish-case", "observe"))
		second := criteriaDraft(t, fx, "approval-two-b", testCriterion("smoke", "marshal-prepush", "second-case", "required"))
		args := map[string]any{
			"projectId": fx.projectID, "requestId": "approve-two", "authority": factoryAuthorityUserDirected,
			"items": []map[string]any{
				{"itemId": first.ID, "expectedVersion": first.Version},
				{"itemId": second.ID, "expectedVersion": second.Version},
			},
		}
		factoryToolOK(t, fx.srv, fx.token, factoryToolApproveAndQueue, args)
		for _, pair := range []struct {
			id     string
			caseID string
			mode   string
		}{
			{first.ID, "prepublish-case", FactoryAcceptanceModeObserve},
			{second.ID, "second-case", FactoryAcceptanceModeRequired},
		} {
			saved, err := fx.store.Get(pair.id)
			if err != nil {
				t.Fatal(err)
			}
			if saved.State != "queued" || len(saved.Approvals) != 1 {
				t.Fatalf("item %s state/approvals = %s/%d", pair.id, saved.State, len(saved.Approvals))
			}
			approval := saved.Approvals[0]
			if len(approval.AcceptanceCriteria) != 1 {
				t.Fatalf("item %s criteria = %+v", pair.id, approval.AcceptanceCriteria)
			}
			c := approval.AcceptanceCriteria[0]
			if c.CaseID != pair.caseID || c.Mode != pair.mode || c.ProfileDigest != "sha256:profile-one" {
				t.Fatalf("item %s frozen criterion = %+v", pair.id, c)
			}
			if approval.AcceptanceCriteriaDigest != factoryAcceptanceCriteriaDigest(approval.AcceptanceCriteria) {
				t.Fatalf("item %s digest mismatch", pair.id)
			}
		}
	})

	t.Run("backward compatibility", func(t *testing.T) {
		// A legacy item with no criteria still validates and marshals without
		// the criteria keys.
		legacy := loopItem()
		if err := validateFactoryItem(legacy); err != nil {
			t.Fatalf("legacy item rejected: %v", err)
		}
		raw, err := json.Marshal(legacy.Approvals[0])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "acceptanceCriteria") {
			t.Fatalf("legacy approval wrote criteria keys: %s", raw)
		}
		// An approval whose criteria digest does not bind its criteria is
		// corrupt rather than approved.
		bad := loopItem()
		bad.Approvals[0].AcceptanceCriteria = []FactoryResolvedAcceptanceCriterion{{
			ID: "build", Assertion: "it passes", Profile: "marshal-prepush", ProfileDigest: "sha256:profile-one",
			CaseID: "prepublish-case", Mode: FactoryAcceptanceModeObserve,
		}}
		bad.Approvals[0].AcceptanceCriteriaDigest = "sha256:wrong"
		bad.Approvals[0].PlanHash = factoryApprovalHashWithCriteria(bad.Approvals[0].Plan, bad.Approvals[0].Spec, nil, bad.Approvals[0].AcceptanceCriteriaDigest)
		if err := validateFactoryItem(bad); err == nil {
			t.Fatal("an approval with a mismatched criteria digest was accepted")
		}
		// A criteria-bearing approval round-trips its resolved digest.
		fx, _, _ := acceptanceCriteriaFixture(t)
		item := criteriaDraft(t, fx, "approval-roundtrip")
		saved := approveCriteriaDraft(t, fx, item.ID, "approve-roundtrip")
		raw, err = json.Marshal(saved.Approvals[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"acceptanceCriteria":[{`) || !strings.Contains(string(raw), `"acceptanceCriteriaDigest":"sha256:`) {
			t.Fatalf("criteria approval lost its keys: %s", raw)
		}
		var roundTrip FactoryApproval
		if err := json.Unmarshal(raw, &roundTrip); err != nil {
			t.Fatal(err)
		}
		if roundTrip.AcceptanceCriteriaDigest != saved.Approvals[0].AcceptanceCriteriaDigest ||
			!factoryCriteriaResolvedEqual(roundTrip.AcceptanceCriteria, saved.Approvals[0].AcceptanceCriteria) {
			t.Fatalf("criteria round-trip = %+v", roundTrip)
		}
	})
}
