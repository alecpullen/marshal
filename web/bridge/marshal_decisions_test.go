package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are MA-2 task 4: answering a decision and letting one lapse. A
// press is the person's act — it runs through the Studio's own command path as
// the request's person — a card whose facts moved settles as superseded, and a
// refused command leaves the question open in the bridge's own words.

// marshalDecisionOptions builds the option list of one decision: one factory
// command, one place to open and one reply.
func marshalDecisionOptions(itemID, kind string) []map[string]any {
	return []map[string]any{
		{"id": "act", "label": "Do it now", "command": map[string]any{
			"kind": kind, "itemId": itemID, "reason": "the card says so",
		}},
		{"id": "open", "label": "Open the item", "openItem": itemID},
		{"id": "hold", "label": "Hold off", "reply": "Leave it for now"},
	}
}

// raiseDecision raises one question through marshal_decide, the way the
// conversation does, and returns the decision the bridge stored.
func (fx *marshalWatchFixture) raiseDecision(t *testing.T, itemID, kind, question string) contract.MarshalDecision {
	t.Helper()
	out := factoryToolOK(t, fx.s, fx.token, coordinatorToolDecide, map[string]any{
		"question":     question,
		"why":          "Because the bridge enforces what the prompt only explains.",
		"recommended":  "act",
		"options":      marshalDecisionOptions(itemID, kind),
		"basisItemIds": []string{itemID},
	})
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("marshal_decide answered %v, want a stored decision", out)
	}
	watch := fx.watch(t)
	for _, decision := range watch.Decisions {
		if decision.ID == id {
			return decision
		}
	}
	t.Fatalf("the decision %s is not in the watch: %+v", id, watch.Decisions)
	return contract.MarshalDecision{}
}

// answer posts one option to the answer route the Studio uses.
func (fx *marshalWatchFixture) answer(t *testing.T, decisionID, optionID string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return doReq(t, fx.s, http.MethodPost, "/api/marshal/decisions/"+decisionID+"/answer",
		contract.MarshalAnswerRequest{OptionID: optionID}, headers)
}

// seedReviewed turns one item into work a merge may finish: approved, with a
// reviewed pull request linked at the head the person was shown.
func (fx *marshalWatchFixture) seedReviewed(t *testing.T, item FactoryItem) FactoryItem {
	t.Helper()
	pr := reviewedPR(12)
	saved, err := fx.store.Update(item.ID, item.ID+"-reviewed", item.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
			PlanHash: FactoryPlanHash(dst.Draft.Plan, dst.Draft.Spec),
			Config:   dst.Draft.Config, ApprovedAt: time.Now().UTC(),
		}}
		completion := factoryCompletionOf(*dst)
		completion.Links = append(completion.Links, FactoryPRLink{
			RepoID: "repo-1", PR: pr, Origin: "user", ObservedAt: time.Now().UTC(), Fresh: true,
		})
		dst.Completion = &completion
		dst.PRs = []FactoryPR{pr}
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("seed the reviewed item: %v", err)
	}
	return saved
}

// TestDecisionMergeRunsAsPerson pins D13: a merge pressed on a card is a merge by
// the person — it goes through the Studio's own command path under the actor
// the request carries, and leaves the factory holding the batch the press
// authorized.
func TestDecisionMergeRunsAsPerson(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	// The bridge believes the name the proxy sends on the daemon's own socket.
	fx.s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Forwarded-User"})
	item := fx.seedReviewed(t, fx.stopped(t, "merge-card"))
	decision := fx.raiseDecision(t, item.ID, "merge_pr", "Merge the pull request?")
	if len(decision.Basis) != 1 || decision.Basis[0].State != item.State {
		t.Fatalf("the decision's basis = %+v, want %s at %s", decision.Basis, item.ID, item.State)
	}

	rec := fx.answer(t, decision.ID, "act", map[string]string{"X-Forwarded-User": "ada"})
	if rec.Code != http.StatusOK {
		t.Fatalf("answering the merge card = %d %s", rec.Code, rec.Body)
	}
	var settled contract.MarshalDecision
	if err := json.Unmarshal(rec.Body.Bytes(), &settled); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if settled.Status != contract.MarshalDecisionAnswered || settled.Answer != "act" || settled.SettledAt == nil {
		t.Fatalf("the answered decision = %+v, want it answered with the option pressed", settled)
	}

	// The factory holds the batch the press authorized, at the reviewed head.
	saved, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatalf("read the item back: %v", err)
	}
	if saved.Completion == nil || saved.Completion.Batch == nil {
		t.Fatalf("the merge was not authorized: %+v", saved.Completion)
	}
	batch := saved.Completion.Batch
	if len(batch.Steps) != 1 || batch.Steps[0].HeadSHA != "head-12" || batch.Steps[0].Strategy != "squash" {
		t.Fatalf("the merge batch = %+v, want the reviewed head 12 squashed", batch)
	}
	// And the journal says a person did it, not the bridge.
	actor := ""
	for _, event := range saved.History {
		if event.Kind != "completion_batch_authorized" || event.Provenance == nil {
			continue
		}
		actor = event.Provenance.Actor.Name
	}
	if actor != "ada" {
		t.Errorf("the merge was journalled as %q, want the person who pressed it", actor)
	}
}

// TestDecisionSupersededOnStateChange pins D14: a decision whose basis has moved
// lapses by itself, in the bridge's own words, and its buttons stop working.
func TestDecisionSupersededOnStateChange(t *testing.T) {
	t.Run("the answer reads the basis again", func(t *testing.T) {
		fx := newMarshalWatchFixture(t)
		item := fx.stopped(t, "lapse-answer")
		decision := fx.raiseDecision(t, item.ID, "reconcile", "Check the item again?")

		// The item goes back to draft while the card is still on screen.
		if _, err := fx.store.Update(item.ID, item.ID+"-back-to-draft", item.Version, json.RawMessage(`{"seed":true}`),
			func(dst *FactoryItem) error { dst.State = "draft"; dst.Decision = nil; return nil }, time.Now().UTC()); err != nil {
			t.Fatalf("move the item back to draft: %v", err)
		}

		rec := fx.answer(t, decision.ID, "act", nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("answering a lapsed card = %d %s, want 409", rec.Code, rec.Body)
		}
		var failure map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil {
			t.Fatalf("decode the refusal: %v", err)
		}
		if !strings.Contains(failure["detail"], "went back to draft") {
			t.Errorf("the detail = %q, want it to name the item and the change", failure["detail"])
		}
		// The decision is settled as superseded, with that detail, and nothing ran.
		watch := fx.watch(t)
		if len(watch.Decisions) != 1 || watch.Decisions[0].Status != contract.MarshalDecisionSuperseded {
			t.Fatalf("the decision = %+v, want it superseded", watch.Decisions)
		}
		if watch.Decisions[0].Detail != failure["detail"] {
			t.Errorf("the recorded detail = %q, want %q", watch.Decisions[0].Detail, failure["detail"])
		}
	})

	t.Run("the coordinator pass settles it", func(t *testing.T) {
		fx := newMarshalWatchFixture(t)
		item := fx.stopped(t, "lapse-pass")
		fx.raiseDecision(t, item.ID, "reconcile", "Check the item again?")

		if _, err := fx.store.Update(item.ID, item.ID+"-closed", item.Version, json.RawMessage(`{"seed":true}`),
			func(dst *FactoryItem) error { dst.State = "closed"; dst.Decision = nil; return nil }, time.Now().UTC()); err != nil {
			t.Fatalf("close the item: %v", err)
		}
		fx.s.coordinatorSuperviseOnce(context.Background())

		watch := fx.watch(t)
		if len(watch.Decisions) != 1 || watch.Decisions[0].Status != contract.MarshalDecisionSuperseded {
			t.Fatalf("the pass left the decision %+v, want it superseded", watch.Decisions)
		}
		if !strings.Contains(watch.Decisions[0].Detail, "closed") {
			t.Errorf("the detail = %q, want it to name the change", watch.Decisions[0].Detail)
		}
		// A card whose facts did not move is left alone.
		fresh := fx.stopped(t, "lapse-pass-fresh")
		open := fx.raiseDecision(t, fresh.ID, "reconcile", "Check this one too?")
		fx.s.coordinatorSuperviseOnce(context.Background())
		if got, ok := mustDecision(t, fx, open.ID); !ok || got.Status != contract.MarshalDecisionOpen {
			t.Fatalf("a pass settled a decision whose basis still holds: %+v", got)
		}
	})
}

// mustDecision reads one decision out of the watch.
func mustDecision(t *testing.T, fx *marshalWatchFixture, id string) (contract.MarshalDecision, bool) {
	t.Helper()
	for _, decision := range fx.watch(t).Decisions {
		if decision.ID == id {
			return decision, true
		}
	}
	return contract.MarshalDecision{}, false
}

// TestDecisionRefusalStaysOpen pins D13: a command the factory refuses leaves
// the question open and answers the bridge's own reason, so the person can read
// why on a card that is still theirs to answer.
func TestDecisionRefusalStaysOpen(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	// A draft has nothing to retry: the journal refuses the command.
	item := fx.item
	decision := fx.raiseDecision(t, item.ID, "retry", "Retry this draft?")

	rec := fx.answer(t, decision.ID, "act", nil)
	if rec.Code == http.StatusOK {
		t.Fatalf("a refused command answered %d %s, want a refusal", rec.Code, rec.Body)
	}
	var failure map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil {
		t.Fatalf("decode the refusal: %v", err)
	}
	if strings.TrimSpace(failure["detail"]) == "" || failure["detail"] == "invalid_input" {
		t.Errorf("the refusal carries no reason: %v", failure)
	}
	got, ok := mustDecision(t, fx, decision.ID)
	if !ok || got.Status != contract.MarshalDecisionOpen || got.Answer != "" {
		t.Fatalf("a refused answer settled the decision: %+v", got)
	}
}

// TestDecisionAnswerIsIdempotent pins D13's repeat rule: the same press answers
// the same settled decision and runs nothing a second time, while a different
// answer to a settled decision is a conflict.
func TestDecisionAnswerIsIdempotent(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	fx.withEffects(t)
	item := fx.stopped(t, "answer-once")
	decision := fx.raiseDecision(t, item.ID, "reconcile", "Check the item again?")

	first := fx.answer(t, decision.ID, "act", nil)
	if first.Code != http.StatusOK {
		t.Fatalf("the first press = %d %s", first.Code, first.Body)
	}
	var once contract.MarshalDecision
	if err := json.Unmarshal(first.Body.Bytes(), &once); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	actions := len(fx.watch(t).Actions)

	again := fx.answer(t, decision.ID, "act", nil)
	if again.Code != http.StatusOK {
		t.Fatalf("the repeat press = %d %s", again.Code, again.Body)
	}
	var twice contract.MarshalDecision
	if err := json.Unmarshal(again.Body.Bytes(), &twice); err != nil {
		t.Fatalf("decode the repeat: %v", err)
	}
	if twice.Status != once.Status || twice.Answer != once.Answer || !twice.SettledAt.Equal(*once.SettledAt) {
		t.Fatalf("a repeat answered %+v, want the settled record %+v", twice, once)
	}
	// The command ran once: one action was recorded, not two.
	if got := len(fx.watch(t).Actions); got != actions {
		t.Fatalf("a repeat recorded %d more actions, want none", got-actions)
	}

	// A different answer to a settled question is a conflict.
	other := fx.answer(t, decision.ID, "hold", nil)
	if other.Code != http.StatusConflict {
		t.Fatalf("a different answer to a settled decision = %d %s, want 409", other.Code, other.Body)
	}
	got, ok := mustDecision(t, fx, decision.ID)
	if !ok || got.Answer != "act" {
		t.Fatalf("a refused second answer rewrote the settled decision: %+v", got)
	}
}

// TestOpenItemOptionLeavesDecisionOpen pins D12: opening a place is not
// answering the question. The answer route refuses an openItem option with 400
// and the decision stays open — the page opens the item itself and sends
// nothing.
func TestOpenItemOptionLeavesDecisionOpen(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	item := fx.stopped(t, "open-place")
	decision := fx.raiseDecision(t, item.ID, "reconcile", "Look at the item?")

	rec := fx.answer(t, decision.ID, "open", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("answering with an openItem option = %d %s, want 400", rec.Code, rec.Body)
	}
	got, ok := mustDecision(t, fx, decision.ID)
	if !ok || got.Status != contract.MarshalDecisionOpen || got.Answer != "" || got.SettledAt != nil {
		t.Fatalf("an openItem answer settled the decision: %+v", got)
	}
	// And the item was not touched either.
	if saved, err := fx.store.Get(item.ID); err != nil || saved.State != item.State {
		t.Fatalf("an openItem answer ran something: %+v (%v)", saved, err)
	}
}

// TestDecisionNotAnswerableOverMCP pins that answering is the person's own act
// and no tool's: the bridge serves no MCP tool that answers a Marshal decision,
// and the coordinator tool dispatcher refuses one asked for by name.
func TestDecisionNotAnswerableOverMCP(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	item := fx.stopped(t, "not-over-mcp")
	decision := fx.raiseDecision(t, item.ID, "reconcile", "Check the item again?")

	// No tool the conversation is offered answers a decision.
	for name := range listedToolNames(t, fx.s, fx.token) {
		if strings.Contains(name, "marshal_") && strings.Contains(name, "answer") {
			t.Errorf("the primary conversation is offered %q, which answers a decision", name)
		}
	}
	// Asking for one by name is not a tool the coordinator dispatcher serves.
	raw := json.RawMessage(`{"decisionId":"` + decision.ID + `","optionId":"act"}`)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	rec := httptest.NewRecorder()
	if fx.s.coordinatorToolCall(rec, req, MCPClient{ID: "c-1"}, json.RawMessage(`1`), "marshal_answer", raw) {
		t.Fatal("the coordinator tool dispatcher served marshal_answer")
	}
	got, ok := mustDecision(t, fx, decision.ID)
	if !ok || got.Status != contract.MarshalDecisionOpen {
		t.Fatalf("a decision was answered through the tool surface: %+v", got)
	}
}

// TestMarshalMergeCommandNamesAForgeID proves a merge chosen on a thread's card
// names a pull request with only a forge id, as a Forgejo or Gitea link has.
func TestMarshalMergeCommandNamesAForgeID(t *testing.T) {
	item := FactoryItem{
		RepoID:  "repo-1",
		Version: 3,
		PRs: []FactoryPR{{
			Number: 7, ForgeID: "847", HeadSHA: "head-7", BaseRef: "main", State: "open",
		}},
	}
	cmd, err := marshalMergeCommand(item, "req-1", "merge it")
	if err != nil {
		t.Fatalf("a pull request with only a forge id was refused: %v", err)
	}
	if len(cmd.Completion.PRs) != 1 {
		t.Fatalf("the command names %d pull requests, want 1", len(cmd.Completion.PRs))
	}
	if id := factoryCompletionPRID(cmd.Completion.PRs[0]); id != "847" {
		t.Fatalf("the merge names %q, want the forge id 847", id)
	}
}
