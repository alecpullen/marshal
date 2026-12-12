package bridge

import (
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
