package bridge

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// factory_act and the item lists (factory-manager design D4, decision 3 and 5).
//
// One tool runs the run controls the status serves, the bridge says which of
// them an item takes, and several items are one call: checked before anything is
// written, confirmed once, and replayed as one.

// actItem is one item of a factory_act call, at the version the caller read.
func actItem(id string, version uint64, extra map[string]any) map[string]any {
	entry := map[string]any{"itemId": id, "expectedVersion": version}
	for key, value := range extra {
		entry[key] = value
	}
	return entry
}

// actArgs is one factory_act argument object.
func actArgs(projectID, requestID, action string, items ...map[string]any) map[string]any {
	return map[string]any{
		"projectId": projectID, "requestId": requestID, "action": action, "items": items,
	}
}

// operateDirectionAccess is a project default that lets one built-in session run
// the run controls under the given authority, beside the approvals
// directionAccess already grants. The two authorities are set apart on purpose:
// one grant never stands in for the other.
func operateDirectionAccess(authority string) MarshalFactoryAccess {
	access := directionAccess(authority)
	yes := true
	access.Operate = &yes
	chosen := authority
	access.OperateAuthority = &chosen
	return access
}

func TestFactoryActRetries(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	item := f.seedItem(t, "stoppable", stoppedReadItem(t))

	args := actArgs(f.projectID, "act-retry", "retry", actItem(item.ID, item.Version, map[string]any{"rounds": 1}))
	out := factoryToolOK(t, f.srv, f.token, factoryToolAct, args)
	items, _ := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("a retry of one item answered %v", out)
	}
	if out["action"] != "retry" {
		t.Fatalf("the answer names action %v", out["action"])
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The retry cleared the decision and put the item back on its work.
	if saved.Decision != nil || saved.State != "repairing" {
		t.Fatalf("the item is %s with decision %+v, want it repairing with none", saved.State, saved.Decision)
	}
	if saved.Version <= item.Version {
		t.Fatalf("the retry left the item at version %d", saved.Version)
	}
}

func TestFactoryActRefusesAnActionNotAdmitted(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	// A draft never ran, so it has nothing to retry: the served actions say
	// which kinds it does take, and a retry is refused before anything is
	// written.
	draft := f.seedItem(t, "draft", nil)
	args := actArgs(f.projectID, "act-not-admitted", "retry", actItem(draft.ID, draft.Version, nil))
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolAct, args)
	if !reply.IsError || value["code"] != factoryCodeConflict {
		t.Fatalf("a retry on a draft answered %v, want a conflict", value)
	}
	if message, _ := value["message"].(string); !strings.Contains(message, "draft") {
		t.Fatalf("the refusal does not say why: %q", message)
	}
	if saved, err := f.store.Get(draft.ID); err != nil || saved.State != "draft" || saved.Version != draft.Version {
		t.Fatalf("a refused retry moved the draft: %+v (%v)", saved, err)
	}
}

func TestFactoryActRefusesApprove(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	draft := f.seedItem(t, "draft", nil)
	args := actArgs(f.projectID, "act-approve", "approve", actItem(draft.ID, draft.Version, nil))
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolAct, args)
	if !reply.IsError || value["code"] != factoryCodeInvalidInput {
		t.Fatalf("factory_act accepted an approval: %v", value)
	}
	// The refusal points at the tool that does run it, so a caller is not left
	// guessing which of the two it meant.
	if message, _ := value["message"].(string); !strings.Contains(message, factoryToolApproveAndQueue) {
		t.Fatalf("the refusal does not name %s: %q", factoryToolApproveAndQueue, message)
	}
}

func TestFactoryActManyIsAllOrNothing(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	stoppable := f.seedItem(t, "stoppable", stoppedReadItem(t))
	draft := f.seedItem(t, "draft", nil)

	// The second item does not admit a retry, so the whole call is refused and
	// the first item is left exactly as it was.
	args := actArgs(f.projectID, "act-many", "retry",
		actItem(stoppable.ID, stoppable.Version, map[string]any{"rounds": 1}),
		actItem(draft.ID, draft.Version, nil))
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolAct, args)
	if !reply.IsError || value["code"] != factoryCodeConflict {
		t.Fatalf("a call naming one item it cannot act on answered %v", value)
	}
	if field, _ := value["field"].(string); field != "items[1].itemId" {
		t.Fatalf("the refusal names field %q, want the second item", field)
	}
	saved, err := f.store.Get(stoppable.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Version != stoppable.Version || saved.Decision == nil {
		t.Fatalf("a refused call wrote the first item anyway: version %d, decision %+v", saved.Version, saved.Decision)
	}

	// The same call with both items admitted applies both, in the call's order.
	second := f.seedItem(t, "stoppable-2", stoppedReadItem(t))
	args = actArgs(f.projectID, "act-many-ok", "retry",
		actItem(stoppable.ID, stoppable.Version, map[string]any{"rounds": 1}),
		actItem(second.ID, second.Version, map[string]any{"rounds": 1}))
	out := factoryToolOK(t, f.srv, f.token, factoryToolAct, args)
	if items, _ := out["items"].([]any); len(items) != 2 {
		t.Fatalf("a call of two items answered %v", out)
	}
	for _, id := range []string{stoppable.ID, second.ID} {
		saved, err := f.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Decision != nil {
			t.Fatalf("item %s kept its decision after the call", id)
		}
	}
}

func TestFactoryActReplays(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	item := f.seedItem(t, "stoppable", stoppedReadItem(t))
	args := actArgs(f.projectID, "act-replay", "retry", actItem(item.ID, item.Version, map[string]any{"rounds": 1}))

	first := factoryToolOK(t, f.srv, f.token, factoryToolAct, args)
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The same call again is the same operation: the journal replays it instead
	// of retrying a second time.
	second := factoryToolOK(t, f.srv, f.token, factoryToolAct, args)
	after, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != saved.Version {
		t.Fatalf("a repeated call moved the item from %d to %d", saved.Version, after.Version)
	}
	if grants := len(after.Grants); grants != len(saved.Grants) {
		t.Fatalf("a repeated call journalled %d grants, want %d", grants, len(saved.Grants))
	}
	firstItems, _ := first["items"].([]any)
	secondItems, _ := second["items"].([]any)
	if len(firstItems) != 1 || len(secondItems) != 1 {
		t.Fatalf("the replay answered %v, then %v", firstItems, secondItems)
	}
}

func TestFactoryActNeedsOperate(t *testing.T) {
	// Everything approval needs, and no run control.
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.seedItem(t, "stoppable", stoppedReadItem(t))
	args := actArgs(f.projectID, "act-no-operate", "retry", actItem(item.ID, item.Version, map[string]any{"rounds": 1}))
	// A denial is answered as not found, as every factory tool answers one: it
	// may not be used to learn which items exist.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAct, args); code != factoryCodeNotFound {
		t.Fatalf("a call without operate answered %q, want %q", code, factoryCodeNotFound)
	}
	if saved, err := f.store.Get(item.ID); err != nil || saved.Decision == nil {
		t.Fatalf("a refused call retried the item: %+v (%v)", saved, err)
	}
}

// TestFactoryActUserDirectedNeedsOneReceiptForTheList proves a list is one
// confirmation: the first call is answered with one challenge, and the receipt
// it minted covers every item of that call and nothing else.
func TestFactoryActUserDirectedNeedsOneReceiptForTheList(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, operateDirectionAccess(factoryAuthorityUserDirected))
	first := fx.createMarshalDraft(t, "act-list-1")
	first = marshalSeed(t, fx, first, stoppedReadItem(t))
	second := fx.createMarshalDraft(t, "act-list-2")
	second = marshalSeed(t, fx, second, stoppedReadItem(t))

	args := map[string]any{
		"projectId": fx.projectID, "requestId": "act-list", "action": "retry",
		"items": []map[string]any{
			{"itemId": first.ID, "expectedVersion": first.Version, "rounds": 1},
			{"itemId": second.ID, "expectedVersion": second.Version, "rounds": 1},
		},
	}
	reply, failure := fx.callBuiltin(t, "", factoryToolAct, args)
	receipt := challenge(t, reply, failure)
	if pending := fx.srv.factoryAuth.pendingUserDirections(); pending != 1 {
		t.Fatalf("a call of two items minted %d receipts, want one", pending)
	}

	// The same list with the receipt applied it: one confirmation, one call.
	fx.callBuiltin(t, receipt, factoryToolAct, args)
	for _, item := range []FactoryItem{first, second} {
		saved, err := fx.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Decision != nil || saved.State != "repairing" {
			t.Fatalf("item %s is %s with decision %+v after the confirmed call", item.ID, saved.State, saved.Decision)
		}
	}
	if pending := fx.srv.factoryAuth.pendingUserDirections(); pending != 0 {
		t.Fatalf("%d receipts are left after the call", pending)
	}
}

// TestApproveManyItemsUnderOneReceipt proves a list of drafts is approved as one
// operation: one confirmation names both, and the receipt covers exactly it.
func TestApproveManyItemsUnderOneReceipt(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, directionAccess(factoryAuthorityUserDirected))
	first := fx.createMarshalDraft(t, "approve-list-1")
	second := fx.createMarshalDraft(t, "approve-list-2")

	args := map[string]any{
		"projectId": fx.projectID, "requestId": "approve-list", "authority": factoryAuthorityUserDirected,
		"items": []map[string]any{
			{"itemId": first.ID, "expectedVersion": first.Version},
			{"itemId": second.ID, "expectedVersion": second.Version},
		},
	}
	reply, failure := fx.callBuiltin(t, "", factoryToolApproveAndQueue, args)
	receipt := challenge(t, reply, failure)
	if pending := fx.srv.factoryAuth.pendingUserDirections(); pending != 1 {
		t.Fatalf("approving two drafts minted %d receipts, want one", pending)
	}

	out, _ := fx.callBuiltin(t, receipt, factoryToolApproveAndQueue, args)
	if out.IsError {
		t.Fatalf("the confirmed approval failed: %v", out)
	}
	for _, item := range []FactoryItem{first, second} {
		saved, err := fx.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.State != "queued" {
			t.Fatalf("item %s is %s after the approval, want it queued", item.ID, saved.State)
		}
	}
}

// marshalSeed applies a fixture mutation to an item the built-in path created,
// so the draft's own identity and approval facts are kept.
func marshalSeed(t *testing.T, fx *marshalUserDirectionFixture, item FactoryItem, mutate func(*FactoryItem) error) FactoryItem {
	t.Helper()
	saved, err := fx.store.Update(item.ID, item.ID+"-seed", item.Version, []byte(`{"seed":true}`), mutate, time.Now().UTC())
	if err != nil {
		t.Fatalf("seed %s: %v", item.ID, err)
	}
	return saved
}

// operateOnlyAccess is a project default that carries the run controls and one
// authority, with approval left exactly as the caller sets it. It is how a
// built-in session's two authorities are told apart.
func operateOnlyAccess(authority string, approval *string) MarshalFactoryAccess {
	yes := true
	chosen := authority
	return MarshalFactoryAccess{
		Read: &yes, CreateDraft: &yes,
		ApproveAndQueue: &yes, ApprovalAuthority: approval,
		Operate: &yes, OperateAuthority: &chosen,
	}
}

// TestRunControlsUseTheirOwnAuthority proves the run controls are decided under
// operate's authority for a built-in session too, never approval's
// (factory-manager design D4, decision 4). Before that, approval's value
// selected what admitted a retry: an unset one denied it outright, and a
// standing one ran it unconfirmed.
func TestRunControlsUseTheirOwnAuthority(t *testing.T) {
	stopped := func(t *testing.T, fx *marshalUserDirectionFixture, request string) FactoryItem {
		t.Helper()
		return marshalSeed(t, fx, fx.createMarshalDraft(t, request), stoppedReadItem(t))
	}

	// Approval is off; the run controls are the person's to direct. The call is
	// challenged rather than denied, and the receipt it mints admits it.
	fx := newMarshalUserDirectionFixture(t, operateOnlyAccess(factoryAuthorityUserDirected, strPtr(factoryAuthorityNone)))
	item := stopped(t, fx, "own-1")
	args := actArgs(fx.projectID, "own-1", "retry", actItem(item.ID, item.Version, map[string]any{"rounds": 1}))
	reply, failure := fx.callBuiltin(t, "", factoryToolAct, args)
	receipt := challenge(t, reply, failure)
	if out, applied := fx.callBuiltin(t, receipt, factoryToolAct, args); out.IsError {
		t.Fatalf("the confirmed retry failed: %v", applied)
	}
	if saved, err := fx.store.Get(item.ID); err != nil || saved.Decision != nil {
		t.Fatalf("the retry did not clear the decision: %+v (%v)", saved, err)
	}

	// Standing approval is not a standing retry: with the run controls
	// user-directed, the same call still owes a confirmation, and the item is
	// left exactly as it was until one is given.
	standingApproval := newMarshalUserDirectionFixture(t, operateOnlyAccess(factoryAuthorityUserDirected, strPtr(factoryAuthorityStanding)))
	other := stopped(t, standingApproval, "own-2")
	args = actArgs(standingApproval.projectID, "own-2", "retry", actItem(other.ID, other.Version, map[string]any{"rounds": 1}))
	reply, failure = standingApproval.callBuiltin(t, "", factoryToolAct, args)
	challenge(t, reply, failure)
	if saved, err := standingApproval.store.Get(other.ID); err != nil || saved.Decision == nil {
		t.Fatalf("a standing approval ran the retry unconfirmed: %+v (%v)", saved, err)
	}

	// Standing operate is what runs without a confirmation, whatever approval
	// holds — and approval's `none` denies nothing here.
	standingOperate := newMarshalUserDirectionFixture(t, operateOnlyAccess(factoryAuthorityStanding, strPtr(factoryAuthorityNone)))
	third := stopped(t, standingOperate, "own-3")
	args = actArgs(standingOperate.projectID, "own-3", "retry", actItem(third.ID, third.Version, map[string]any{"rounds": 1}))
	out, value := standingOperate.callBuiltin(t, "", factoryToolAct, args)
	if out.IsError {
		t.Fatalf("a standing run control owed a confirmation: %v", value)
	}
	if saved, err := standingOperate.store.Get(third.ID); err != nil || saved.Decision != nil {
		t.Fatalf("the standing retry did not clear the decision: %+v (%v)", saved, err)
	}
	if n := standingOperate.srv.factoryAuth.pendingUserDirections(); n != 0 {
		t.Fatalf("standing operate minted %d receipts", n)
	}
}

// TestFactoryActSaysWhereARetryReasonGoes pins design D4: the tool the built-in
// Marshal session is offered says that a retry's reason is shown to the worker
// that continues the item.
func TestFactoryActSaysWhereARetryReasonGoes(t *testing.T) {
	for _, definition := range factoryMCPToolDefinitions() {
		if definition["name"] != factoryToolAct {
			continue
		}
		description, _ := definition["description"].(string)
		schema, _ := definition["inputSchema"].(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		reason, _ := properties["reason"].(map[string]any)
		reasonText, _ := reason["description"].(string)
		if !strings.Contains(description+reasonText, "shown to the worker that continues the item") {
			t.Fatalf("factory_act does not say where a retry's reason goes: description %q reason %q", description, reasonText)
		}
		return
	}
	t.Fatal("tools/list does not name factory_act")
}

// TestFactoryActIsAdvertised proves the tool a client has to call is in the
// list a client reads, naming the run controls and the capability it needs.
func TestFactoryActIsAdvertised(t *testing.T) {
	var found map[string]any
	for _, definition := range factoryMCPToolDefinitions() {
		if definition["name"] == factoryToolAct {
			found = definition
		}
	}
	if found == nil {
		t.Fatal("tools/list does not name factory_act")
	}
	description, _ := found["description"].(string)
	if !strings.Contains(description, factoryCapabilityOperate) {
		t.Fatalf("the description does not say it needs %s: %q", factoryCapabilityOperate, description)
	}
	schema, _ := found["inputSchema"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	action, _ := properties["action"].(map[string]any)
	if enum, _ := action["enum"].([]string); !reflect.DeepEqual(enum, factoryActActions()) {
		t.Fatalf("the action enum = %v, want the run controls and host actions %v", action["enum"], factoryActActions())
	}
	// The host-scoped kinds are advertised, because a client that validates the
	// enum against what the tool accepts would otherwise never offer them. A
	// kind that is both a run control and host-scoped — `resume` — is named
	// once, so no word appears twice in the enum.
	enum, _ := action["enum"].([]string)
	for _, kind := range factoryHostActions {
		named := false
		for _, candidate := range enum {
			if candidate == kind {
				named = true
			}
		}
		if !named {
			t.Fatalf("the action enum does not name the host action %q: %v", kind, enum)
		}
	}
	seen := make(map[string]bool, len(enum))
	for _, kind := range enum {
		if seen[kind] {
			t.Fatalf("the action enum names %q twice: %v", kind, enum)
		}
		seen[kind] = true
	}
	for _, name := range []string{"projectId", "requestId", "action", "items"} {
		if _, ok := properties[name]; !ok {
			t.Fatalf("the schema does not name %q: %v", name, properties)
		}
	}
}

// TestFactoryActAttestationNamesTheEffectWorker proves the default recover
// reason the tool writes names the worker the unconfirmed effect names, not the
// item's last worker, and falls back to the last worker only when the effect
// names none (factory-polish R4).
func TestFactoryActAttestationNamesTheEffectWorker(t *testing.T) {
	implementer := FactoryWorker{AgentID: "implementer-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1"}
	reviewer := FactoryWorker{AgentID: "later-reviewer", SessionID: "session-2", Role: "reviewer", SpawnEffectID: "spawn-2"}
	item := FactoryItem{
		ID:       "i1",
		Decision: &FactoryDecision{ID: "d1", Kind: "recovery"},
		Workers:  []FactoryWorker{implementer, reviewer},
		Effects:  []FactoryEffect{{ID: "impl-1", Kind: "implement", Status: "uncertain", Worker: &implementer}},
	}
	cmd := factoryActCommand("recover", factoryToolActItemArg{ItemID: "i1", ExpectedVersion: 3}, item, "", "r1")
	if !cmd.ConfirmPreviousWorkerStopped {
		t.Fatal("the attestation does not confirm the previous worker stopped")
	}
	if !strings.Contains(cmd.Reason, implementer.AgentID) || strings.Contains(cmd.Reason, reviewer.AgentID) {
		t.Fatalf("the attestation names the wrong worker: %q", cmd.Reason)
	}

	// With every effect completed the attestation falls back to the last worker.
	settled := item
	settled.Effects = []FactoryEffect{{ID: "impl-1", Kind: "implement", Status: "completed", Worker: &implementer}}
	cmd = factoryActCommand("recover", factoryToolActItemArg{ItemID: "i1", ExpectedVersion: 3}, settled, "", "r2")
	if !strings.Contains(cmd.Reason, reviewer.AgentID) || strings.Contains(cmd.Reason, implementer.AgentID) {
		t.Fatalf("the attestation does not fall back to the item's last worker: %q", cmd.Reason)
	}
}

// TestFactoryActCarriesTheDeliveryChoice proves the choice and the brief a
// caller sent reach the command, bound to the decision the item is stopped on.
func TestFactoryActCarriesTheDeliveryChoice(t *testing.T) {
	item := FactoryItem{ID: "i1", Decision: &FactoryDecision{ID: "d1", Kind: "delivery_decision"}}
	cmd := factoryActCommand("delivery_choice", factoryToolActItemArg{ItemID: "i1", ExpectedVersion: 3, Choice: "new_pr", Brief: "keep going"},
		item, "", "r1")
	if cmd.Delivery == nil || cmd.Delivery.Choice != "new_pr" || cmd.Delivery.Brief != "keep going" {
		t.Fatalf("command delivery = %+v, want the choice and the brief the call named", cmd.Delivery)
	}
	if cmd.DecisionID != "d1" {
		t.Fatalf("command decision = %q, want the decision the item is stopped on", cmd.DecisionID)
	}
}

// TestFactoryActRefusesAMisplacedDeliveryChoice proves the choice and the brief
// belong to the delivery choice alone, and that the choice names one of the
// three the factory knows.
func TestFactoryActRefusesAMisplacedDeliveryChoice(t *testing.T) {
	item := FactoryItem{ID: "i1", Decision: &FactoryDecision{ID: "d1", Kind: "delivery_decision"}}
	if _, refused := factoryActArgsRefusal("stop", factoryToolActItemArg{ItemID: "i1", Choice: "finish"}, item, 0); !refused {
		t.Fatalf("a stop carried a delivery choice")
	}
	if _, refused := factoryActArgsRefusal("retry", factoryToolActItemArg{ItemID: "i1", Brief: "keep going"}, item, 0); !refused {
		t.Fatalf("a retry carried a delivery brief")
	}
	if _, refused := factoryActArgsRefusal("delivery_choice", factoryToolActItemArg{ItemID: "i1", Choice: "ship_it"}, item, 0); !refused {
		t.Fatalf("a delivery choice named a choice the factory does not know")
	}
	if _, refused := factoryActArgsRefusal("delivery_choice", factoryToolActItemArg{ItemID: "i1"}, item, 0); !refused {
		t.Fatalf("a delivery choice with no choice was admitted")
	}
}

// TestFactoryActCarriesTheHeadItNames proves the head a caller confirmed reaches
// the command, so the adoption binds it rather than adopting whatever the forge
// reports at apply time (factory-manager design D5).
func TestFactoryActCarriesTheHeadItNames(t *testing.T) {
	item := FactoryItem{ID: "i1", Decision: &FactoryDecision{ID: "d1", Kind: "conflict"}}
	cmd := factoryActCommand("adopt_head", factoryToolActItemArg{ItemID: "i1", ExpectedVersion: 3, Head: "abc123"},
		item, "", "r1")
	if cmd.Head != "abc123" {
		t.Fatalf("command head = %q, want the head the call named", cmd.Head)
	}
}

// TestStatusServesActionsWithoutDetail proves what an item admits is on the
// compact status a caller reads first, not only under detail: it is the list a
// caller acts on (factory-manager design D3, decision 1).
func TestStatusServesActionsWithoutDetail(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.seedItem(t, "actions-compact", stoppedReadItem(t))
	view := statusViews(t, factoryToolOK(t, f.srv, f.token, factoryToolStatus, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
	}))[0]
	actions, ok := view["actions"].([]any)
	if !ok || len(actions) == 0 {
		t.Fatalf("the compact status carries no actions: %v", view)
	}
	if _, ok := view["detail"]; ok {
		t.Fatalf("the compact status carried detail: %v", view)
	}
}

// TestFactoryActTargetBindsTheDeliveryChoice proves the confirmation a
// delivery choice asks for is bound to the choice and the brief it names: a
// direction confirmed for one choice does not authorise the same call with
// another, exactly as a retry's rounds and an adoption's head are bound.
func TestFactoryActTargetBindsTheDeliveryChoice(t *testing.T) {
	base := factoryToolActArgs{Items: []factoryToolActItemArg{{ItemID: "i1", ExpectedVersion: 3, Choice: "finish"}}}
	same := factoryToolActArgs{Items: []factoryToolActItemArg{{ItemID: "i1", ExpectedVersion: 3, Choice: "finish"}}}
	if got, want := factoryActTargetArguments("delivery_choice", base), factoryActTargetArguments("delivery_choice", same); !reflect.DeepEqual(got, want) {
		t.Fatalf("the same choice gave two targets %v and %v", got, want)
	}
	for name, args := range map[string]factoryToolActArgs{
		"another choice": {Items: []factoryToolActItemArg{{ItemID: "i1", ExpectedVersion: 3, Choice: "new_pr"}}},
		"a brief":        {Items: []factoryToolActItemArg{{ItemID: "i1", ExpectedVersion: 3, Choice: "finish", Brief: "keep going"}}},
	} {
		if reflect.DeepEqual(factoryActTargetArguments("delivery_choice", base), factoryActTargetArguments("delivery_choice", args)) {
			t.Fatalf("%s gave the target of a bare finish: %v", name, factoryActTargetArguments("delivery_choice", args))
		}
	}
}

// TestFactoryActCarriesTheMergeGrant proves the merge grant a caller sends
// reaches the command, so an MCP retry can continue an item stopped on the
// merge cap as the status advertises (design D3).
func TestFactoryActCarriesTheMergeGrant(t *testing.T) {
	item := FactoryItem{ID: "i1", Decision: &FactoryDecision{ID: "d1", Kind: "merge_cap"}}
	cmd := factoryActCommand("retry", factoryToolActItemArg{ItemID: "i1", ExpectedVersion: 3, Rounds: 1, Merges: 3},
		item, "main moved faster than the work", "r1")
	if cmd.AdditionalMerges != 3 {
		t.Fatalf("command merges = %d, want the three the call named", cmd.AdditionalMerges)
	}
	if cmd.AdditionalRounds != 1 {
		t.Fatalf("command rounds = %d, want the one the call named", cmd.AdditionalRounds)
	}
}

// TestFactoryActRefusesAMisplacedMergeGrant proves merges belong to a retry
// alone, and that a negative grant is refused.
func TestFactoryActRefusesAMisplacedMergeGrant(t *testing.T) {
	item := FactoryItem{ID: "i1", Decision: &FactoryDecision{ID: "d1", Kind: "merge_cap"}}
	if _, refused := factoryActArgsRefusal("retry", factoryToolActItemArg{ItemID: "i1", Merges: -1}, item, 0); !refused {
		t.Fatal("a retry with negative merges was admitted")
	}
	if _, refused := factoryActArgsRefusal("stop", factoryToolActItemArg{ItemID: "i1", Merges: 1}, item, 0); !refused {
		t.Fatal("a stop carried a merge grant")
	}
}

// TestFactoryActTargetBindsTheMergeGrant proves a user-direction receipt binds
// the merge grant: a receipt confirmed for one grant is no evidence for another.
func TestFactoryActTargetBindsTheMergeGrant(t *testing.T) {
	base := factoryToolActArgs{Items: []factoryToolActItemArg{{ItemID: "i1", ExpectedVersion: 3, Rounds: 1, Merges: 1}}}
	same := factoryToolActArgs{Items: []factoryToolActItemArg{{ItemID: "i1", ExpectedVersion: 3, Rounds: 1, Merges: 1}}}
	if got, want := factoryActTargetArguments("retry", base), factoryActTargetArguments("retry", same); !reflect.DeepEqual(got, want) {
		t.Fatalf("the same merge grant gave two targets %v and %v", got, want)
	}
	more := factoryToolActArgs{Items: []factoryToolActItemArg{{ItemID: "i1", ExpectedVersion: 3, Rounds: 1, Merges: 3}}}
	if reflect.DeepEqual(factoryActTargetArguments("retry", base), factoryActTargetArguments("retry", more)) {
		t.Fatal("a receipt confirmed for one merge grant covered another")
	}
}
