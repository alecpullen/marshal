package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are MA-2 task 2: Marshal's two tools. The primary conversation
// records what it watches and asks the person one question at a time; nothing
// else is offered either tool, and what a model may not be trusted with — an
// identity, a timestamp, the state a question rests on — the bridge fills in.

// marshalWatchFixture is one daemon with Marshal's primary conversation enrolled
// as a coordinator and one factory item inside its scope.
type marshalWatchFixture struct {
	*coordinatorBindingFixture
	primary contract.CoordinatorTask
	token   string
	item    FactoryItem
}

// newMarshalWatchFixture enrolls the primary conversation and gives it one item
// of work to watch.
func newMarshalWatchFixture(t *testing.T) *marshalWatchFixture {
	t.Helper()
	fx := newCoordinatorBindingFixture(t)
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	task, _, err := svc.store.EnsurePrimary()
	if err != nil {
		t.Fatalf("EnsurePrimary: %v", err)
	}
	if _, err := svc.store.SetTaskSession(task.ID, "s-primary"); err != nil {
		t.Fatalf("SetTaskSession: %v", err)
	}
	end := fx.open(task.ID)
	code, enrolled, body := fx.enroll(fx.workDir(task.ID), "s-primary")
	end()
	if code != http.StatusOK || enrolled.State != marshalStateConnected {
		t.Fatalf("enrolling the primary conversation = %d %+v (%s)", code, enrolled, body)
	}
	req := factoryReqNamed("item-a", "Restack the CLI")
	req.Config.ProjectRoot = fx.root
	item, err := fx.store.Create(req, time.Now().UTC())
	if err != nil {
		t.Fatalf("create factory item: %v", err)
	}
	return &marshalWatchFixture{coordinatorBindingFixture: fx, primary: task, token: enrolled.Token, item: item}
}

// watch reads GET /api/marshal/watch the way the Studio does.
func (fx *marshalWatchFixture) watch(t *testing.T) contract.MarshalWatch {
	t.Helper()
	rec := doReq(t, fx.s, http.MethodGet, "/api/marshal/watch", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/marshal/watch = %d %s", rec.Code, rec.Body)
	}
	var out contract.MarshalWatch
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode watch: %v", err)
	}
	return out
}

// TestMarshalCommitTool pins that the conversation records what it watches,
// updates it by id without erasing what it did not name, and cannot name an item
// it cannot read.
func TestMarshalCommitTool(t *testing.T) {
	fx := newMarshalWatchFixture(t)

	created := factoryToolOK(t, fx.s, fx.token, coordinatorToolCommit, map[string]any{
		"title":     "Ship the parser fix",
		"goal":      "The parser stops eating comments at end of line",
		"waitingOn": "The review of the pull request",
		"next":      "Reconcile when the checks settle",
		"itemIds":   []string{fx.item.ID},
	})
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatalf("marshal_commit answered %v, want a minted id", created)
	}
	if created["status"] != string(contract.MarshalCommitmentWatching) {
		t.Fatalf("a new commitment is %v, want watching", created["status"])
	}
	if created["title"] != "Ship the parser fix" {
		t.Errorf("commitment title = %v", created["title"])
	}

	// It is the watch the Studio reads, not a private note.
	watch := fx.watch(t)
	if len(watch.Commitments) != 1 || watch.Commitments[0].ID != id || len(watch.Commitments[0].ItemIDs) != 1 {
		t.Fatalf("the watch holds %+v, want the commitment just recorded", watch.Commitments)
	}

	// An update says only what changed and keeps the rest, and settles it when
	// the work is done.
	updated := factoryToolOK(t, fx.s, fx.token, coordinatorToolCommit, map[string]any{
		"id":        id,
		"waitingOn": "Nothing — the pull request merged",
		"status":    string(contract.MarshalCommitmentDone),
		"outcome":   "Merged by the person",
	})
	if updated["id"] != id {
		t.Fatalf("an update minted a new commitment: %v, want %s", updated["id"], id)
	}
	if updated["status"] != string(contract.MarshalCommitmentDone) || updated["outcome"] != "Merged by the person" {
		t.Errorf("the update = %v, want it settled with its outcome", updated)
	}
	if updated["goal"] != "The parser stops eating comments at end of line" {
		t.Errorf("an update erased the goal it did not name: %v", updated["goal"])
	}

	// An item this conversation cannot read is refused, not stored.
	failure, value := runFactoryTool(t, fx.s, fx.token, coordinatorToolCommit, map[string]any{
		"title":   "Watch something else",
		"itemIds": []string{"item-nope"},
	})
	if !failure.IsError {
		t.Fatal("a commitment naming an item nobody can read was stored")
	}
	if msg, _ := value["message"].(string); !strings.Contains(msg, "item-nope") {
		t.Errorf("the refusal = %v, want it to name the item", value)
	}
	// A project the conversation may not read is refused the same way.
	state, held := fx.fleet.ws.marshalAccessDefault(fx.projectID)
	expected := state.Version
	if !held {
		expected = marshalAccessState(fx.projectID, "", "", MarshalFactoryAccess{}).Version
	}
	if _, _, err := fx.fleet.ws.putMarshalAccessDefaultIfMatch(fx.projectID, MarshalFactoryAccess{Read: boolPtr(false)}, expected); err != nil {
		t.Fatalf("deny read on the project: %v", err)
	}
	if reply, value := runFactoryTool(t, fx.s, fx.token, coordinatorToolCommit, map[string]any{
		"title":   "Watch work I cannot read",
		"itemIds": []string{fx.item.ID},
	}); !reply.IsError || !strings.Contains(value["message"].(string), "cannot be read") {
		t.Fatalf("a commitment naming an item in a project that denies read = %v %v, want refused", reply, value)
	}
	if watch := fx.watch(t); len(watch.Commitments) != 1 {
		t.Fatalf("a refused commitment reached the watch: %+v", watch.Commitments)
	}
}

// TestMarshalDecideFillsBasis pins that the bridge, not the model, writes the
// state each item the question rests on is in, which is what lets the question
// lapse by itself when that state changes.
func TestMarshalDecideFillsBasis(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	// The item is stopped, which is what the question rests on.
	if _, err := fx.store.Update(fx.item.ID, "seed-stopped", fx.item.Version, []byte(`{"seed":true}`),
		func(dst *FactoryItem) error { dst.State = "stopped"; return nil }, time.Now().UTC()); err != nil {
		t.Fatalf("seed the item stopped: %v", err)
	}

	raised := factoryToolOK(t, fx.s, fx.token, coordinatorToolDecide, map[string]any{
		"question":    "Retry the parser fix?",
		"why":         "It stopped on a retryable cause and Marshal has already retried it twice today.",
		"recommended": "retry",
		"options": []map[string]any{
			{"id": "retry", "label": "Retry it now", "command": map[string]any{
				"kind": "retry", "itemId": fx.item.ID, "reason": "the worker stopped on a retryable cause",
			}},
			{"id": "open", "label": "Open the item", "openItem": fx.item.ID},
			{"id": "hold", "label": "Hold off", "reply": "Leave it until tomorrow"},
		},
		"basisItemIds": []string{fx.item.ID},
	})
	id, _ := raised["id"].(string)
	if id == "" {
		t.Fatalf("marshal_decide answered %v, want a minted id", raised)
	}
	if raised["status"] != string(contract.MarshalDecisionOpen) {
		t.Fatalf("a raised decision is %v, want open", raised["status"])
	}

	watch := fx.watch(t)
	if len(watch.Decisions) != 1 || watch.Decisions[0].ID != id {
		t.Fatalf("the watch holds %+v, want the question just raised", watch.Decisions)
	}
	basis := watch.Decisions[0].Basis
	if len(basis) != 1 || basis[0].ItemID != fx.item.ID || basis[0].State != "stopped" {
		t.Fatalf("the basis = %+v, want the item's state as it is now", basis)
	}
	// A second question offering the same command on the same item is refused:
	// one card per question.
	failure, value := runFactoryTool(t, fx.s, fx.token, coordinatorToolDecide, map[string]any{
		"question":    "Retry it again?",
		"why":         "The same question, asked twice.",
		"recommended": "retry",
		"options": []map[string]any{
			{"id": "retry", "label": "Retry it now", "command": map[string]any{
				"kind": "retry", "itemId": fx.item.ID, "reason": "the worker stopped on a retryable cause",
			}},
			{"id": "hold", "label": "Hold off", "reply": "Leave it until tomorrow"},
		},
	})
	if !failure.IsError {
		t.Fatal("a second open decision offering the same command on the same item was stored")
	}
	if code, _ := value["code"].(string); code != factoryCodeConflict {
		t.Errorf("the refusal code = %q, want %q (%v)", code, factoryCodeConflict, value)
	}
}

// TestMarshalDecideRefusesBadOption pins the three refusals the plan names: an
// option that sets other than exactly one of its fields, a command kind outside
// the list, and a question that offers too few options to be a question.
func TestMarshalDecideRefusesBadOption(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	cases := map[string]map[string]any{
		"two fields": {
			"question": "Which way?", "why": "Because one field is not enough.", "recommended": "a",
			"options": []map[string]any{
				{"id": "a", "label": "Do it", "openItem": fx.item.ID, "reply": "yes please"},
				{"id": "b", "label": "Do not", "reply": "no"},
			},
		},
		"no field": {
			"question": "Which way?", "why": "Because an option must do something.", "recommended": "a",
			"options": []map[string]any{
				{"id": "a", "label": "Do it"},
				{"id": "b", "label": "Do not", "reply": "no"},
			},
		},
		"command kind": {
			"question": "Which way?", "why": "Because that kind is not a command.", "recommended": "a",
			"options": []map[string]any{
				{"id": "a", "label": "Force it", "command": map[string]any{
					"kind": "force_push", "itemId": fx.item.ID, "reason": "I want to",
				}},
				{"id": "b", "label": "Do not", "reply": "no"},
			},
		},
		"one option": {
			"question": "Which way?", "why": "Because one option is a statement.", "recommended": "a",
			"options": []map[string]any{
				{"id": "a", "label": "Do it", "reply": "yes"},
			},
		},
		"recommended missing": {
			"question": "Which way?", "why": "Because a recommendation must exist.", "recommended": "c",
			"options": []map[string]any{
				{"id": "a", "label": "Do it", "reply": "yes"},
				{"id": "b", "label": "Do not", "reply": "no"},
			},
		},
		"too long a label": {
			"question": "Which way?", "why": "Because a label is a verb and an object.", "recommended": "a",
			"options": []map[string]any{
				{"id": "a", "label": strings.Repeat("x", marshalWatchLabelLimit+1), "reply": "yes"},
				{"id": "b", "label": "Do not", "reply": "no"},
			},
		},
	}
	for name, args := range cases {
		reply, value := runFactoryTool(t, fx.s, fx.token, coordinatorToolDecide, args)
		if !reply.IsError {
			t.Errorf("%s: the decision was stored, want a refusal: %v", name, value)
			continue
		}
		if code, _ := value["code"].(string); code != factoryCodeInvalidInput {
			t.Errorf("%s: refusal code %q, want %q (%v)", name, code, factoryCodeInvalidInput, value)
		}
	}
	if watch := fx.watch(t); len(watch.Decisions) != 0 {
		t.Fatalf("a refused decision reached the watch: %+v", watch.Decisions)
	}
}

// TestMarshalToolsOnlyForPrimary pins that the two watching tools belong to the
// host's one Marshal conversation: another coordinated task is offered neither
// and is refused both, whatever its scope.
func TestMarshalToolsOnlyForPrimary(t *testing.T) {
	fx := newMarshalWatchFixture(t)

	// The primary conversation is offered both.
	listed := listedToolNames(t, fx.s, fx.token)
	for _, name := range []string{coordinatorToolCommit, coordinatorToolDecide} {
		if !listed[name] {
			t.Errorf("the primary conversation is not offered %s: %v", name, listed)
		}
	}

	// Another coordinated task, opened for something else, is offered neither.
	other := fx.task("req-other", fx.projectID)
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	if _, err := svc.store.SetTaskSession(other.ID, "s-other"); err != nil {
		t.Fatalf("set the other task's session: %v", err)
	}
	end := fx.open(other.ID)
	code, enrolled, body := fx.enroll(fx.workDir(other.ID), "s-other")
	end()
	if code != http.StatusOK || enrolled.State != marshalStateConnected {
		t.Fatalf("enrolling the other task = %d %+v (%s)", code, enrolled, body)
	}
	otherListed := listedToolNames(t, fx.s, enrolled.Token)
	for _, name := range []string{coordinatorToolCommit, coordinatorToolDecide} {
		if otherListed[name] {
			t.Errorf("a coordinated task that is not primary is offered %s", name)
		}
	}
	// It is still offered what any coordinated task is.
	if !otherListed[coordinatorToolAttention] || !otherListed[coordinatorToolAssignments] {
		t.Errorf("the other task lost its own tools: %v", otherListed)
	}

	// And calling one is refused by the bridge, not only hidden from the list.
	for name, args := range map[string]any{
		coordinatorToolCommit: map[string]any{"title": "Watch it anyway", "goal": "to see if I am refused"},
		coordinatorToolDecide: map[string]any{
			"question": "Ask anyway?", "why": "Because the tool list is not the only gate.", "recommended": "yes",
			"options": []map[string]any{
				{"id": "yes", "label": "Yes", "reply": "yes"},
				{"id": "no", "label": "No", "reply": "no"},
			},
		},
	} {
		reply, value := runFactoryTool(t, fx.s, enrolled.Token, name, args)
		if !reply.IsError {
			t.Errorf("%s succeeded for a task that is not primary: %v", name, value)
			continue
		}
		if code, _ := value["code"].(string); code != factoryCodeDenied {
			t.Errorf("%s refusal code = %q, want %q (%v)", name, code, factoryCodeDenied, value)
		}
	}
	if watch := fx.watch(t); len(watch.Commitments) != 0 || len(watch.Decisions) != 0 {
		t.Fatalf("a refused call reached the watch: %+v", watch)
	}
}

// listedToolNames asks tools/list for the names one session is offered.
func listedToolNames(t *testing.T, s *Server, token string) map[string]bool {
	t.Helper()
	out := callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if out.Error != nil {
		t.Fatalf("tools/list: %s", out.Error.Message)
	}
	raw, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool, len(listed.Tools))
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	return names
}
