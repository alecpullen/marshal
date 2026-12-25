package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The business-outcome tools (factory-manager design D6, plan 6 task 2):
// factory_merge and factory_complete, their admission, and the factory's
// unchanged gates underneath.

// mergeGrant is a client grant that also carries the merge capability, under
// the authority and record given.
func mergeGrant(authority string, standing *MergeStandingGrant) MCPFactoryProjectGrant {
	g := fullGrant()
	g.Merge = true
	g.MergeAuthority = authority
	g.MergeStanding = standing
	return g
}

// mergeStandingRecord is a grant a surface made, dated so a test can read it
// back out of the journal. GrantedAt is RFC3339 text: the form the bridge
// stores, the contract carries and the journal quotes.
func mergeStandingRecord() *MergeStandingGrant {
	return &MergeStandingGrant{GrantedAt: time.Unix(1_800_000_000, 0).UTC().Format(time.RFC3339), GrantedBy: "studio"}
}

// mergeAccess is a built-in project default that also lets one session merge
// under the authority given.
func mergeAccess(authority string) MarshalFactoryAccess {
	access := directionAccess(factoryAuthorityUserDirected)
	yes := true
	chosen := authority
	access.Merge = &yes
	access.MergeAuthority = &chosen
	return access
}

// mergeToolArgs is one factory_merge argument object for the reviewed pull
// requests given.
func mergeToolArgs(projectID, itemID string, version uint64, requestID, authority string, numbers ...int) map[string]any {
	prs := make([]map[string]any, 0, len(numbers))
	for _, n := range numbers {
		pr := reviewedPR(n)
		prs = append(prs, map[string]any{
			"repoId": "repo-1", "number": pr.Number, "nodeId": pr.NodeID,
			"headSha": pr.HeadSHA, "baseRef": pr.BaseRef,
		})
	}
	return map[string]any{
		"projectId": projectID, "itemId": itemID, "expectedVersion": version,
		"requestId": requestID, "pullRequests": prs, "strategy": "squash",
		"authority": authority,
	}
}

// completeToolArgs is one factory_complete argument object.
func completeToolArgs(projectID, itemID string, version uint64, requestID string, reopen bool, authority string) map[string]any {
	return map[string]any{
		"projectId": projectID, "itemId": itemID, "expectedVersion": version,
		"requestId": requestID, "reopen": reopen, "authority": authority,
	}
}

// seedMergeableItem rewrites one journal item into the shape a merge is
// reviewed from: approved, ready, linking the reviewed pull requests in order,
// with no run of its own left to account for.
func seedMergeableItem(t *testing.T, store *FactoryStore, item FactoryItem, numbers ...int) FactoryItem {
	t.Helper()
	return seedMergeableItemWith(t, store, item, nil, numbers...)
}

// seedMergeableItemWith is seedMergeableItem with one more change applied to
// the seeded item, for the tests that need a pull request the forge reports as
// conflicting or a head that moved.
func seedMergeableItemWith(t *testing.T, store *FactoryStore, item FactoryItem, change func(*FactoryItem), numbers ...int) FactoryItem {
	t.Helper()
	now := time.Now().UTC()
	saved, err := store.Update(item.ID, "seed-mergeable", item.Version,
		json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
			dst.State = "ready"
			dst.Decision = nil
			dst.Workers = nil
			dst.Effects = nil
			dst.Approvals = []FactoryApproval{{
				Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
				PlanHash: factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot),
				Config:   dst.Draft.Config, ApprovedAt: now,
			}}
			completion := factoryCompletionOf(*dst)
			completion.Links = nil
			for _, n := range numbers {
				completion.Links = append(completion.Links, FactoryPRLink{
					RepoID: "repo-1", PR: reviewedPR(n), Origin: "factory", ObservedAt: now, Fresh: true,
				})
			}
			dst.Completion = &completion
			if change != nil {
				change(dst)
			}
			return nil
		}, now)
	if err != nil {
		t.Fatalf("seed mergeable %s: %v", item.ID, err)
	}
	return saved
}

// builtinToolOK calls one tool as the verified built-in session and requires a
// successful domain result.
func builtinToolOK(t *testing.T, fx *marshalUserDirectionFixture, receipt, tool string, args any) map[string]any {
	t.Helper()
	reply, value := fx.callBuiltin(t, receipt, tool, args)
	if reply.IsError {
		t.Fatalf("%s: domain failure %v", tool, value)
	}
	return value
}

func TestFactoryMergeUnderAReceipt(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, mergeAccess(factoryAuthorityUserDirected))
	item := seedMergeableItem(t, fx.store, fx.createMarshalDraft(t, "merge-draft"), 1)
	args := mergeToolArgs(fx.projectID, item.ID, item.Version, "merge-1", factoryAuthorityUserDirected, 1)

	// Nothing a model says admits the merge: without a receipt this bridge
	// minted, the attempt is answered with one and nothing is written.
	reply, value := fx.callBuiltin(t, "", factoryToolMerge, args)
	if !reply.IsError {
		t.Fatalf("a merge with no receipt was admitted: %v", value)
	}
	receipt := challenge(t, reply, value)
	if saved := currentItem(t, fx.store, item.ID); saved.Completion != nil && saved.Completion.Batch != nil {
		t.Fatal("a challenge wrote a merge batch")
	}
	if summary, _ := value["summary"].(string); !strings.Contains(summary, "Merge") || !strings.Contains(summary, item.Title) {
		t.Fatalf("the confirmation does not say what it does: %q", summary)
	}

	// The receipt the person confirmed covers exactly this call.
	builtinToolOK(t, fx, receipt, factoryToolMerge, args)
	saved := currentItem(t, fx.store, item.ID)
	if saved.Completion == nil || saved.Completion.Batch == nil {
		t.Fatalf("an admitted merge stored no batch: %+v", saved.Completion)
	}
	// The batch is journalled under the session's scoped request identity, so
	// two sessions may name one request id; the caller's own id survives in the
	// provenance.
	if saved.Completion.Batch.State != "active" {
		t.Fatalf("the batch is %+v, want an active batch", saved.Completion.Batch)
	}
	provenance := saved.History[len(saved.History)-1].Provenance
	if provenance == nil || provenance.RequestID != "merge-1" || provenance.Action != factoryCapabilityMerge {
		t.Fatalf("the merge's provenance is %+v, want it to name merge-1 under merge", provenance)
	}
	if len(saved.Completion.Batch.Steps) != 1 || saved.Completion.Batch.Steps[0].HeadSHA != reviewedPR(1).HeadSHA {
		t.Fatalf("the batch steps are %+v", saved.Completion.Batch.Steps)
	}
}

func TestFactoryMergeReceiptCoversTheHead(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, mergeAccess(factoryAuthorityUserDirected))
	item := seedMergeableItem(t, fx.store, fx.createMarshalDraft(t, "merge-head-draft"), 1)
	args := mergeToolArgs(fx.projectID, item.ID, item.Version, "merge-head", factoryAuthorityUserDirected, 1)
	reply, value := fx.callBuiltin(t, "", factoryToolMerge, args)
	if !reply.IsError {
		t.Fatal("a merge with no receipt was admitted")
	}
	receipt := challenge(t, reply, value)

	// A receipt for one head is not evidence for another: a presented receipt
	// that does not cover the operation is a denial, and the item is untouched.
	// The confirmation bound the head, not just the item (design D6). The
	// attempt names its own request id, so this is about the head rather than
	// about reusing one confirmation's request.
	moved := mergeToolArgs(fx.projectID, item.ID, item.Version, "merge-head-moved", factoryAuthorityUserDirected, 1)
	moved["pullRequests"].([]map[string]any)[0]["headSha"] = "head-moved"
	reply, _ = fx.callBuiltin(t, receipt, factoryToolMerge, moved)
	if !reply.IsError {
		t.Fatal("a receipt minted for one head admitted a merge of another")
	}
	if saved := currentItem(t, fx.store, item.ID); saved.Completion != nil && saved.Completion.Batch != nil {
		t.Fatal("a refused merge wrote a batch")
	}

	// The original receipt was not spent by the mismatched attempt, so the
	// operation the person actually confirmed still runs.
	builtinToolOK(t, fx, receipt, factoryToolMerge, args)
	if saved := currentItem(t, fx.store, item.ID); saved.Completion == nil || saved.Completion.Batch == nil {
		t.Fatal("the confirmed head was not merged")
	}
}

func TestFactoryMergeUnderStanding(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	item := seedMergeableItem(t, f.store, f.seedItem(t, "standing-item", nil), 1)
	out := factoryToolOK(t, f.srv, f.token, factoryToolMerge,
		mergeToolArgs(f.projectID, item.ID, item.Version, "merge-standing", factoryAuthorityStanding, 1))
	if out["action"] != "merge_pr" {
		t.Fatalf("the answer names action %v, want merge_pr", out["action"])
	}
	saved := currentItem(t, f.store, item.ID)
	if saved.Completion == nil || saved.Completion.Batch == nil || saved.Completion.Batch.State != "active" {
		t.Fatalf("a standing merge wrote no active batch: %+v", saved.Completion)
	}
}

func TestFactoryMergeStandingRevokedIsRefused(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	item := seedMergeableItem(t, f.store, f.seedItem(t, "revoked-item", nil), 1)

	// The grant is revoked before the call: the merge capability is off, so
	// naming the authority the grant used to carry admits nothing.
	stored, ok := f.srv.factoryAuth.ws.FactoryGrant(f.clientID, f.projectID)
	if !ok {
		t.Fatal("the fixture holds no grant")
	}
	revoked := stored.Grant
	revoked.Merge = false
	if _, _, err := f.srv.factoryAuth.putGrant(f.clientID, f.projectID, revoked, stored.Version); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolMerge,
		mergeToolArgs(f.projectID, item.ID, item.Version, "merge-revoked", factoryAuthorityStanding, 1))
	if !reply.IsError {
		t.Fatalf("a revoked standing grant merged: %v", value)
	}
	if saved := currentItem(t, f.store, item.ID); saved.Completion != nil && saved.Completion.Batch != nil {
		t.Fatal("a refused merge wrote a batch")
	}

	// Nor may a session reach it through another capability: the same fixture
	// with standing approval and standing run control but no merge is refused.
	other := newMCPFactoryToolFixture(t, func() MCPFactoryProjectGrant {
		g := fullGrant()
		g.Operate = true
		g.OperateAuthority = factoryAuthorityStanding
		return g
	}())
	item = seedMergeableItem(t, other.store, other.seedItem(t, "no-merge-item", nil), 1)
	reply, value = runFactoryTool(t, other.srv, other.token, factoryToolMerge,
		mergeToolArgs(other.projectID, item.ID, item.Version, "merge-no-cap", factoryAuthorityStanding, 1))
	if !reply.IsError {
		t.Fatalf("standing approval and operate merged: %v", value)
	}
}

func TestFactoryMergeStillNeedsChecks(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	// The forge said the reviewed pull request conflicts with its base the
	// last time it was asked. Standing authority removes the confirmation, not
	// the factory's rules, so the merge is refused exactly as the button is.
	item := seedMergeableItemWith(t, f.store, f.seedItem(t, "conflicting-item", nil), func(dst *FactoryItem) {
		dst.Completion.Links[0].PR.Mergeable = "conflicting"
	}, 1)
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolMerge,
		mergeToolArgs(f.projectID, item.ID, item.Version, "merge-conflicting", factoryAuthorityStanding, 1))
	if !reply.IsError {
		t.Fatalf("a conflicting pull request merged under standing: %v", value)
	}
	if message, _ := value["message"].(string); !strings.Contains(message, "conflict") {
		t.Fatalf("the refusal does not say why: %q", message)
	}
	if saved := currentItem(t, f.store, item.ID); saved.Completion != nil && saved.Completion.Batch != nil {
		t.Fatal("a refused merge wrote a batch")
	}

	// A review that no longer describes the linked head is the same kind of
	// refusal: standing authority does not merge something nobody reviewed.
	moved := mergeToolArgs(f.projectID, item.ID, item.Version, "merge-moved", factoryAuthorityStanding, 1)
	moved["pullRequests"].([]map[string]any)[0]["headSha"] = "head-moved"
	reply, value = runFactoryTool(t, f.srv, f.token, factoryToolMerge, moved)
	if !reply.IsError {
		t.Fatalf("a moved head merged: %v", value)
	}
}

func TestStandingMergeIsRecordedAsStanding(t *testing.T) {
	record := mergeStandingRecord()
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, record))
	item := seedMergeableItem(t, f.store, f.seedItem(t, "recorded-item", nil), 1)
	factoryToolOK(t, f.srv, f.token, factoryToolMerge,
		mergeToolArgs(f.projectID, item.ID, item.Version, "merge-recorded", factoryAuthorityStanding, 1))
	saved := currentItem(t, f.store, item.ID)
	last := saved.History[len(saved.History)-1]
	if last.Kind != "completion_batch_authorized" {
		t.Fatalf("the merge journalled %q", last.Kind)
	}
	if last.Provenance == nil || last.Provenance.Authority != factoryAuthorityStanding {
		t.Fatalf("the entry's authority is %+v, want standing", last.Provenance)
	}
	want := "on standing merge authority granted " + record.GrantedAt + " via studio"
	if !strings.Contains(last.Message, want) {
		t.Fatalf("the entry does not name the grant:\n got %q\nwant it to contain %q", last.Message, want)
	}
}

func TestFactoryCompleteAndReopen(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	item := f.seedItem(t, "complete-item", nil)
	factoryToolOK(t, f.srv, f.token, factoryToolComplete,
		completeToolArgs(f.projectID, item.ID, item.Version, "complete-1", false, factoryAuthorityStanding))
	saved := currentItem(t, f.store, item.ID)
	if factoryCompletionStatus(saved) != "complete" {
		t.Fatalf("the item is %q, want complete", factoryCompletionStatus(saved))
	}
	if last := saved.History[len(saved.History)-1]; last.Kind != "completion_completed" || last.Provenance == nil {
		t.Fatalf("completing journalled %+v", last)
	}

	factoryToolOK(t, f.srv, f.token, factoryToolComplete,
		completeToolArgs(f.projectID, item.ID, saved.Version, "complete-2", true, factoryAuthorityStanding))
	reopened := currentItem(t, f.store, item.ID)
	if factoryCompletionStatus(reopened) != "open" {
		t.Fatalf("the item is %q, want open", factoryCompletionStatus(reopened))
	}
	if last := reopened.History[len(reopened.History)-1]; last.Kind != "completion_reopened" {
		t.Fatalf("reopening journalled %q", last.Kind)
	}

	// A client without the merge capability cannot state the outcome at all,
	// even though it may approve: the two authorities stay apart.
	other := newMCPFactoryToolFixture(t, fullGrant())
	draft := other.seedItem(t, "approve-only", nil)
	reply, value := runFactoryTool(t, other.srv, other.token, factoryToolComplete,
		completeToolArgs(other.projectID, draft.ID, draft.Version, "complete-denied", false, factoryAuthorityStanding))
	if !reply.IsError {
		t.Fatalf("a client without merge completed an item: %v", value)
	}
}

func TestActionsReportAnAdmittedMerge(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	item := seedMergeableItem(t, f.store, f.seedItem(t, "actions-item", nil), 1)
	now := time.Now().UTC()
	items := func() []FactoryItem { return f.store.List() }
	actions := factoryAdmittedActions(item, nil, items, now)
	for _, kind := range []string{"merge_pr", "merge_and_complete", "complete"} {
		if !factoryActionOffered(actions, kind) {
			t.Fatalf("a mergeable item does not offer %s: %v", kind, actions)
		}
	}
	// A draft never ran and links nothing: there is nothing to merge, and the
	// list says so rather than advertising a refusal.
	draft := f.seedItem(t, "actions-draft", nil)
	draftActions := factoryAdmittedActions(draft, nil, items, now)
	for _, kind := range []string{"merge_pr", "merge_and_complete", "reopen"} {
		if factoryActionOffered(draftActions, kind) {
			t.Fatalf("a draft offers %s: %v", kind, draftActions)
		}
	}
	if !factoryActionOffered(draftActions, "complete") {
		t.Fatalf("a draft does not offer complete: %v", draftActions)
	}
}

// TestFactoryMergeToolTakesAForgeID proves factory_merge accepts a pull request
// named by its forge id alone, the identity a Forgejo or Gitea link carries.
func TestFactoryMergeToolTakesAForgeID(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	item := seedMergeableItemWith(t, f.store, f.seedItem(t, "forge-id-item", nil), func(dst *FactoryItem) {
		dst.Completion.Links[0].PR.NodeID = ""
		dst.Completion.Links[0].PR.ForgeID = "847"
	}, 1)
	args := mergeToolArgs(f.projectID, item.ID, item.Version, "merge-forge-id", factoryAuthorityStanding, 1)
	pr := args["pullRequests"].([]map[string]any)[0]
	pr["nodeId"] = ""
	pr["forgeId"] = "847"
	factoryToolOK(t, f.srv, f.token, factoryToolMerge, args)
	saved := currentItem(t, f.store, item.ID)
	if saved.Completion == nil || saved.Completion.Batch == nil || len(saved.Completion.Batch.Steps) != 1 {
		t.Fatalf("the forge-id merge stored no batch step: %+v", saved.Completion)
	}
	if step := saved.Completion.Batch.Steps[0]; step.ForgeID != "847" {
		t.Fatalf("the batch step names %q, want the forge id 847", step.ForgeID)
	}
}

// TestFactoryMergeToolStillTakesANodeID proves a caller that sends only a node
// id is still served, as a client built before forgeId was.
func TestFactoryMergeToolStillTakesANodeID(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	item := seedMergeableItem(t, f.store, f.seedItem(t, "node-id-item", nil), 1)
	factoryToolOK(t, f.srv, f.token, factoryToolMerge,
		mergeToolArgs(f.projectID, item.ID, item.Version, "merge-node-id", factoryAuthorityStanding, 1))
	saved := currentItem(t, f.store, item.ID)
	if saved.Completion == nil || saved.Completion.Batch == nil || len(saved.Completion.Batch.Steps) != 1 {
		t.Fatalf("the node-id merge stored no batch step: %+v", saved.Completion)
	}
	if step := saved.Completion.Batch.Steps[0]; step.ForgeID != reviewedPR(1).NodeID {
		t.Fatalf("the batch step names %q, want the node id %q", step.ForgeID, reviewedPR(1).NodeID)
	}
}

// TestFactoryMergeToolRefusesNoIdentity proves a pull request with neither a
// forge id nor a node id is refused as invalid input naming the field.
func TestFactoryMergeToolRefusesNoIdentity(t *testing.T) {
	f := newMCPFactoryToolFixture(t, mergeGrant(factoryAuthorityStanding, mergeStandingRecord()))
	item := seedMergeableItem(t, f.store, f.seedItem(t, "no-id-item", nil), 1)
	args := mergeToolArgs(f.projectID, item.ID, item.Version, "merge-no-id", factoryAuthorityStanding, 1)
	args["pullRequests"].([]map[string]any)[0]["nodeId"] = ""
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolMerge, args)
	if !reply.IsError {
		t.Fatalf("a pull request with no identity merged: %v", value)
	}
	if value["code"] != factoryCodeInvalidInput {
		t.Fatalf("the refusal code is %v, want %q", value["code"], factoryCodeInvalidInput)
	}
	if value["field"] != "pullRequests[0]" {
		t.Fatalf("the refusal names the field %v, want pullRequests[0]", value["field"])
	}
}
