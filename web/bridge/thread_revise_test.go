package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// startedThreadPlan creates a thread, saves a spec and a plan, makes the card
// and presses start, so the plan is an approved work item owned by the thread.
func startedThreadPlan(t *testing.T) (*threadAccessFixture, threadRecord, string, string, string, string) {
	t.Helper()
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	specID := fx.saveReadyDoc(t, token, "spec", "Spec", "the specification", 0)
	planID := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	result := fx.makeReadyCard(t, token, "The work", readyPlan(planID, "one", nil))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	if cardID == "" {
		t.Fatalf("thread_ready = %v, want a card", result)
	}
	if resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressStart); resp.Code != 200 {
		t.Fatalf("press start = %d %s: %v", resp.Code, resp.Body.String(), body)
	}
	item := fx.itemByPlan(t, "do the first thing")
	if item.State == "draft" || len(item.Approvals) == 0 {
		t.Fatalf("item after press = state %q approvals %d, want approved", item.State, len(item.Approvals))
	}
	return fx, rec, token, specID, planID, item.ID
}

func savePlanVersion(t *testing.T, fx *threadAccessFixture, token, planID, text string, expected int) {
	t.Helper()
	fx.saveDocument(t, token, map[string]any{
		"document": planID, "kind": "plan", "title": "Plan 1",
		"text": text, "order": 1, "expected": expected,
	})
}

func reviseThreadPlan(t *testing.T, fx *threadAccessFixture, token, document, reason string) (string, bool, string) {
	t.Helper()
	reply, value := runFactoryTool(t, fx.srv, token, threadToolRevise, map[string]any{
		"document": document, "reason": reason,
	})
	message, _ := value["message"].(string)
	id, _ := value["proposalId"].(string)
	return id, reply.IsError, message
}

func TestAThreadProposesAChangeToItsItem(t *testing.T) {
	fx, rec, token, _, planID, itemID := startedThreadPlan(t)
	before, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	savePlanVersion(t, fx, token, planID, "do the better thing", 1)

	id, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr || id == "" {
		t.Fatalf("thread_revise_plan = (id %q, error %v, %q), want a proposal", id, isErr, msg)
	}
	after, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Proposals) != 1 {
		t.Fatalf("proposals = %d, want 1", len(after.Proposals))
	}
	proposal := after.Proposals[0]
	if proposal.ID != id {
		t.Fatalf("proposal id = %q, want %q", proposal.ID, id)
	}
	if proposal.Plan != "do the better thing" || proposal.Spec != "the specification" {
		t.Fatalf("proposal text = %q / %q, want the latest plan and spec", proposal.Plan, proposal.Spec)
	}
	if proposal.Reason != "The first plan missed the cache." {
		t.Fatalf("proposal reason = %q", proposal.Reason)
	}
	if proposal.CreatedBy != "thread:"+rec.ID {
		t.Fatalf("proposal createdBy = %q, want the thread's principal", proposal.CreatedBy)
	}
	if proposal.Status != "proposed" {
		t.Fatalf("proposal status = %q, want proposed", proposal.Status)
	}
	if len(after.Approvals) != len(before.Approvals) || after.Approvals[len(after.Approvals)-1].Plan != before.Approvals[len(before.Approvals)-1].Plan {
		t.Fatalf("the active approval changed: %+v -> %+v", before.Approvals, after.Approvals)
	}
	if after.State != before.State {
		t.Fatalf("item state changed %q -> %q", before.State, after.State)
	}
}

func TestRepeatingAProposalMakesOne(t *testing.T) {
	fx, _, token, _, planID, itemID := startedThreadPlan(t)
	savePlanVersion(t, fx, token, planID, "do the better thing", 1)

	first, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr {
		t.Fatalf("first revise: %s", msg)
	}
	second, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr {
		t.Fatalf("second revise: %s", msg)
	}
	if first != second {
		t.Fatalf("repeat made a second proposal: %q vs %q", first, second)
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(item.Proposals) != 1 {
		t.Fatalf("proposals = %d, want 1", len(item.Proposals))
	}
}

func TestRepeatingAProposalAfterARouteChangeMakesOne(t *testing.T) {
	fx, _, token, _, planID, itemID := startedThreadPlan(t)
	savePlanVersion(t, fx, token, planID, "do the better thing", 1)

	first, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr {
		t.Fatalf("first revise: %s", msg)
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	// A route change advances the approval revision without changing the
	// approved work; the repeat still stands for the same change.
	if _, err := fx.api.Command(context.Background(), itemID, FactoryCommand{
		RequestID:       "move-a-route",
		Kind:            "set_route",
		ExpectedVersion: item.Version,
		ReviewerRouting: json.RawMessage(`{"model":"test/other"}`),
	}); err != nil {
		t.Fatalf("set_route: %v", err)
	}
	routed, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(routed.Approvals) != 2 {
		t.Fatalf("approvals = %d after a route change, want 2", len(routed.Approvals))
	}
	second, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr {
		t.Fatalf("repeat revise: %s", msg)
	}
	if first != second {
		t.Fatalf("a route change made the repeat a second proposal: %q vs %q", first, second)
	}
	after, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Proposals) != 1 {
		t.Fatalf("proposals = %d, want 1", len(after.Proposals))
	}
}

func TestANewerProposalReplacesTheThreadsOwn(t *testing.T) {
	fx, _, token, _, planID, itemID := startedThreadPlan(t)
	savePlanVersion(t, fx, token, planID, "do the better thing", 1)
	first, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr {
		t.Fatalf("first revise: %s", msg)
	}
	savePlanVersion(t, fx, token, planID, "do the best thing", 2)
	second, isErr, msg := reviseThreadPlan(t, fx, token, planID, "A better approach.")
	if isErr {
		t.Fatalf("second revise: %s", msg)
	}
	if second == first {
		t.Fatalf("a newer proposal kept the same id %q", second)
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(item.Proposals) != 2 {
		t.Fatalf("proposals = %d, want 2", len(item.Proposals))
	}
	if item.Proposals[0].ID != first || item.Proposals[0].Status != "superseded" {
		t.Fatalf("first proposal = %+v, want superseded", item.Proposals[0])
	}
	if item.Proposals[1].ID != second || item.Proposals[1].Status != "proposed" {
		t.Fatalf("second proposal = %+v, want proposed", item.Proposals[1])
	}
}

func TestAThreadLeavesAnotherProposalAlone(t *testing.T) {
	fx, _, token, _, planID, itemID := startedThreadPlan(t)
	savePlanVersion(t, fx, token, planID, "do the better thing", 1)
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	active := item.Approvals[len(item.Approvals)-1]
	if _, err := fx.api.Command(context.Background(), itemID, FactoryCommand{
		RequestID: "studio-change", Kind: "revision_propose", ExpectedVersion: item.Version,
		Revision: &FactoryRevisionCommand{
			BaseRevision: active.Revision, BaseHash: active.PlanHash,
			Plan: "the studio's plan", Spec: active.Spec,
			CandidateHash: FactoryPlanHash("the studio's plan", active.Spec),
		},
	}); err != nil {
		t.Fatalf("studio propose: %v", err)
	}

	_, isErr, msg := reviseThreadPlan(t, fx, token, planID, "A better approach.")
	if !isErr || msg != "Another change to this work item is waiting for an answer." {
		t.Fatalf("thread revise = (error %v, %q), want the waiting refusal", isErr, msg)
	}
	after, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Proposals) != 1 || after.Proposals[0].CreatedBy != "studio" || after.Proposals[0].Status != "proposed" {
		t.Fatalf("proposals = %+v, want the studio's proposal untouched", after.Proposals)
	}
}

func TestAThreadCannotChangeAnotherThreadsItem(t *testing.T) {
	fx, _, _, _, _, itemID := startedThreadPlan(t)
	other := fx.newThread(fx.projectID)
	otherToken := fx.enroll(t, other)
	otherPlan := fx.saveReadyDoc(t, otherToken, "plan", "Other Plan", "other plan text", 1)
	if err := fx.threads().store.SetDocumentItem(other.ID, otherPlan, itemID); err != nil {
		t.Fatalf("point document at another thread's item: %v", err)
	}

	if code := factoryToolErrorCode(t, fx.srv, otherToken, threadToolRevise, map[string]any{
		"document": otherPlan, "reason": "A better approach.",
	}); code != factoryCodeNotFound {
		t.Fatalf("revise another thread's item = %q, want not_found", code)
	}
	after, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Proposals) != 0 {
		t.Fatalf("another thread proposed onto the item: %+v", after.Proposals)
	}
}

func TestAThreadCannotAuthorizeItsChange(t *testing.T) {
	fx, rec, token, _, planID, itemID := startedThreadPlan(t)
	savePlanVersion(t, fx, token, planID, "do the better thing", 1)
	id, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr {
		t.Fatalf("thread revise: %s", msg)
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	proposal := item.Proposals[0]
	active := item.Approvals[len(item.Approvals)-1]

	// Over the command path, a thread's own principal is refused.
	_, err = fx.api.CommandAuthorized(context.Background(), itemID, FactoryCommand{
		RequestID: "thread-authorize", Kind: "revision_authorize", ExpectedVersion: item.Version,
		Revision: &FactoryRevisionCommand{
			ProposalID: proposal.ID, ProposalVersion: proposal.Version,
			BaseRevision: active.Revision, BaseHash: active.PlanHash,
			CandidateHash: proposal.CandidateHash, Routing: "amend", Strategy: "wait_safe",
		},
	}, factoryPrincipal{
		ClientID: "thread:" + rec.ID, ProjectID: fx.projectID,
		Action: threadRevisionAction, ThreadID: rec.ID,
	})
	if err == nil {
		t.Fatal("a thread authorized its own change over the command path")
	}
	after, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Proposals[0].Status != "proposed" || after.Proposals[0].AuthorizedBy != "" {
		t.Fatalf("proposal after failed authorization = %+v, want still proposed", after.Proposals[0])
	}

	// Over the tool path, a thread is refused approval and has no authorize tool.
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolApproveAndQueue, map[string]any{
		"projectId": fx.projectID, "itemId": itemID, "requestId": "thread-approve",
		"expectedVersion": item.Version, "authority": factoryAuthorityUserDirected,
	}); code != factoryCodeDenied {
		t.Fatalf("factory_approve_and_queue from a thread = %q, want denied", code)
	}
	for name := range threadTools {
		if strings.Contains(name, "authoriz") {
			t.Fatalf("threadTools offers %q, an authorization tool", name)
		}
	}
	_ = id
}

func TestReviseRefusals(t *testing.T) {
	t.Run("plan has not started", func(t *testing.T) {
		fx := newThreadReadyFixture(t)
		rec := fx.newThread(fx.projectID)
		token := fx.enroll(t, rec)
		planID := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
		_, isErr, msg := reviseThreadPlan(t, fx, token, planID, "A reason.")
		if !isErr || msg != "This plan has not started. Change it and show the card again." {
			t.Fatalf("revise = (error %v, %q)", isErr, msg)
		}
	})

	t.Run("item is still a draft", func(t *testing.T) {
		fx := newThreadReadyFixture(t)
		rec := fx.newThread(fx.projectID)
		token := fx.enroll(t, rec)
		planID := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
		result := fx.makeReadyCard(t, token, "The work", readyPlan(planID, "one", nil))
		card, _ := result["card"].(map[string]any)
		cardID, _ := card["id"].(string)
		if resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts); resp.Code != 200 {
			t.Fatalf("press drafts = %d %s", resp.Code, resp.Body.String())
		}
		_, isErr, msg := reviseThreadPlan(t, fx, token, planID, "A reason.")
		if !isErr || msg != "This work item is still a draft. Its text can be changed on the Work page." {
			t.Fatalf("revise = (error %v, %q)", isErr, msg)
		}
	})

	t.Run("item can no longer be changed", func(t *testing.T) {
		fx, _, token, _, planID, itemID := startedThreadPlan(t)
		savePlanVersion(t, fx, token, planID, "do the better thing", 1)
		item, err := fx.store.Get(itemID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fx.store.Update(itemID, "close-item", item.Version, []byte(`{}`), func(dst *FactoryItem) error {
			dst.State = "closed"
			return nil
		}, time.Now().UTC()); err != nil {
			t.Fatalf("close item: %v", err)
		}
		_, isErr, msg := reviseThreadPlan(t, fx, token, planID, "A reason.")
		if !isErr || msg != "This work item can no longer be changed." {
			t.Fatalf("revise = (error %v, %q)", isErr, msg)
		}
	})

	t.Run("text is what was approved", func(t *testing.T) {
		fx, _, token, _, planID, _ := startedThreadPlan(t)
		_, isErr, msg := reviseThreadPlan(t, fx, token, planID, "A reason.")
		if !isErr || msg != "The saved text is the same as the approved plan." {
			t.Fatalf("revise = (error %v, %q)", isErr, msg)
		}
	})

	t.Run("another change waits", func(t *testing.T) {
		fx, _, token, _, planID, itemID := startedThreadPlan(t)
		savePlanVersion(t, fx, token, planID, "do the better thing", 1)
		item, err := fx.store.Get(itemID)
		if err != nil {
			t.Fatal(err)
		}
		active := item.Approvals[len(item.Approvals)-1]
		if _, err := fx.api.Command(context.Background(), itemID, FactoryCommand{
			RequestID: "studio-change", Kind: "revision_propose", ExpectedVersion: item.Version,
			Revision: &FactoryRevisionCommand{
				BaseRevision: active.Revision, BaseHash: active.PlanHash,
				Plan: "the studio's plan", Spec: active.Spec,
				CandidateHash: FactoryPlanHash("the studio's plan", active.Spec),
			},
		}); err != nil {
			t.Fatalf("studio propose: %v", err)
		}
		_, isErr, msg := reviseThreadPlan(t, fx, token, planID, "A reason.")
		if !isErr || msg != "Another change to this work item is waiting for an answer." {
			t.Fatalf("revise = (error %v, %q)", isErr, msg)
		}
	})
}

func TestAThreadProposesAgainAfterItsChangeWasDeclined(t *testing.T) {
	fx, _, token, _, planID, itemID := startedThreadPlan(t)
	savePlanVersion(t, fx, token, planID, "do the better thing", 1)
	first, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr || first == "" {
		t.Fatalf("first revise = (id %q, error %v, %q)", first, isErr, msg)
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	proposal := item.Proposals[0]
	if _, err := fx.api.Command(context.Background(), itemID, FactoryCommand{
		RequestID: "decline-change", Kind: "revision_reject", ExpectedVersion: item.Version,
		Revision: &FactoryRevisionCommand{
			ProposalID: proposal.ID, ProposalVersion: proposal.Version,
		},
	}); err != nil {
		t.Fatalf("decline proposal: %v", err)
	}

	second, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr || second == "" {
		t.Fatalf("revise after decline = (id %q, error %v, %q), want a proposal", second, isErr, msg)
	}
	if second == first {
		t.Fatalf("revise after decline reused the declined proposal's id %q", second)
	}
	again, isErr, msg := reviseThreadPlan(t, fx, token, planID, "The first plan missed the cache.")
	if isErr || again != second {
		t.Fatalf("repeat after decline = (id %q, error %v, %q), want %q", again, isErr, msg, second)
	}
	after, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Proposals) != 2 {
		t.Fatalf("proposals = %d, want 2", len(after.Proposals))
	}
	if after.Proposals[0].ID != first || after.Proposals[0].Status != "rejected" {
		t.Fatalf("first proposal = %+v, want rejected", after.Proposals[0])
	}
	if after.Proposals[1].ID != second || after.Proposals[1].Status != "proposed" {
		t.Fatalf("second proposal = %+v, want proposed", after.Proposals[1])
	}
}

func TestBothRunnersHaveTheReviseTool(t *testing.T) {
	for _, p := range []mcpPrincipal{
		{Builtin: true, Binding: MarshalSessionBinding{ThreadID: "thr-1"}},
		{Builtin: true, Binding: MarshalSessionBinding{ThreadID: "thr-1", External: true}},
	} {
		found := false
		for _, def := range mcpToolDefinitionsFor(p, nil) {
			if name, _ := def["name"].(string); name == threadToolRevise {
				found = true
			}
		}
		if !found {
			t.Fatalf("a thread runner (%+v) is not offered %s", p, threadToolRevise)
		}
	}
	if !threadTools[threadToolRevise] {
		t.Fatalf("threadTools lacks %s", threadToolRevise)
	}
	for _, def := range factoryMCPToolDefinitions() {
		if name, _ := def["name"].(string); name == threadToolRevise {
			t.Fatalf("%s is offered outside a thread", threadToolRevise)
		}
	}
}

func TestAProposalWithoutAReasonKeepsItsBytes(t *testing.T) {
	f := newRevisionFixture(t)
	saved, err := f.propose("no-reason", "revised plan\n", "revised spec")
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Proposals) != 1 || saved.Proposals[0].Reason != "" {
		t.Fatalf("proposal = %+v, want an empty reason", saved.Proposals)
	}
	raw, err := json.Marshal(saved.Proposals[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"reason"`) {
		t.Fatalf("a proposal without a reason marshalled one: %s", raw)
	}
	// A reason is cut to 500 characters, and it never changes the hash.
	superseded, err := f.command(FactoryCommand{
		RequestID: "supersede-no-reason", Kind: "revision_supersede",
		Revision: revisionAt(saved, 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	active := superseded.Approvals[len(superseded.Approvals)-1]
	long := strings.Repeat("x", 600)
	withReason, err := f.command(FactoryCommand{
		RequestID: "long-reason", Kind: "revision_propose",
		Revision: &FactoryRevisionCommand{
			BaseRevision: active.Revision, BaseHash: active.PlanHash,
			Plan: "another plan\n", Spec: "revised spec",
			CandidateHash: FactoryPlanHash("another plan\n", "revised spec"),
			Reason:        long,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len([]rune(withReason.Proposals[1].Reason)); got != 500 {
		t.Fatalf("reason length = %d, want 500", got)
	}
	if withReason.Proposals[1].CandidateHash != FactoryPlanHash("another plan\n", "revised spec") {
		t.Fatal("the reason changed the candidate hash")
	}
}

var _ = errors.Is
