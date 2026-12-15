package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are the second half of the catch-up (factory-manager design D9,
// decision 4): the cursor lives with the Marshal task, so a conversation opened
// the next day answers "while you were away" without the client having kept
// anything. The bridge writes it, and only a session bound to the task gets that
// behaviour — an explicit cursor is the caller's own.

// changesTaskFixture is one bridge holding a factory journal, a coordinator
// store and a built-in session enrolled against one of the tasks.
type changesTaskFixture struct {
	*coordinatorFixture
	store   *FactoryStore
	binding MarshalSessionBinding
	task    contract.CoordinatorTask
}

// newChangesTaskFixture builds that fixture: one project's factory, one task,
// and the verified binding the control plane establishes for the session that
// task runs on.
func newChangesTaskFixture(t *testing.T) *changesTaskFixture {
	t.Helper()
	fx := &changesTaskFixture{coordinatorFixture: newCoordinatorFixture(t)}
	fx.store = fx.withFactory(t)

	// The project's built-in default is what lets this session read the works.
	yes := true
	version := marshalAccessState(fx.projectA, "", "", MarshalFactoryAccess{}).Version
	if state, ok := fx.ws.marshalAccessDefault(fx.projectA); ok {
		version = state.Version
	}
	if _, _, err := fx.srv.factoryAuth.putMarshalAccessDefault(fx.projectA,
		MarshalFactoryAccess{Read: &yes}, version); err != nil {
		t.Fatalf("put project access: %v", err)
	}

	fx.task = fx.create(contract.CoordinatorCreateRequest{
		RequestID: "catch-up", Title: "Catch up", Projects: []string{fx.projectA},
	})
	fx.binding = MarshalSessionBinding{
		InstanceID: "instance-1",
		ProjectID:  fx.projectA,
		SessionID:  fx.task.SessionID,
		Generation: marshalGeneration(testMarshalPID, testMarshalStarted),
	}
	now := time.Now().UTC()
	fx.srv.marshalEnroll.put(marshalEnrollmentClientID(fx.binding), fx.binding, now.Add(time.Hour), now)
	return fx
}

// changes calls factory_changes the way the built-in transport does: the verified
// principal travels on the request context, never in an argument.
func (fx *changesTaskFixture) changes(t *testing.T, args map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req = withMCPPrincipal(req, mcpPrincipal{
		Client:  MCPClient{ID: marshalEnrollmentClientID(fx.binding)},
		Binding: fx.binding,
		Builtin: true,
	})
	rec := httptest.NewRecorder()
	fx.srv.factoryToolCall(rec, req, MCPClient{ID: marshalEnrollmentClientID(fx.binding)},
		json.RawMessage(`1`), factoryToolChanges, raw)
	var out rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode rpc response: %v (%s)", err, rec.Body)
	}
	if out.Error != nil {
		t.Fatalf("factory_changes: rpc error %d: %s", out.Error.Code, out.Error.Message)
	}
	result, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var reply factoryToolReply
	if err := json.Unmarshal(result, &reply); err != nil {
		t.Fatalf("decode tool result: %v (%s)", err, result)
	}
	if len(reply.Content) != 1 || reply.Content[0].Type != "text" {
		t.Fatalf("tool result has %d content blocks, want one text block: %s", len(reply.Content), result)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(reply.Content[0].Text), &value); err != nil {
		t.Fatalf("tool result text is not a JSON object: %v (%s)", err, reply.Content[0].Text)
	}
	if reply.IsError {
		t.Fatalf("factory_changes: domain failure %v", value)
	}
	return value
}

// storedCursor is the cursor the task holds now.
func (fx *changesTaskFixture) storedCursor(t *testing.T) string {
	t.Helper()
	task, err := fx.srv.coordinator.store.Get(fx.task.ID)
	if err != nil {
		t.Fatalf("read the task: %v", err)
	}
	return task.FactoryCursor
}

// TestTaskCursorAdvances is decision 4's first claim: a bound session that asks
// with no cursor resumes from the task's, and the answer's cursor is stored on
// the task, so the next day's question needs nothing from the client.
func TestTaskCursorAdvances(t *testing.T) {
	fx := newChangesTaskFixture(t)
	item := fx.factoryItem(t, fx.store, fx.rootA, "cursor-item", nil)

	first := fx.changes(t, map[string]any{"projectId": fx.projectA})
	if changes := changesOf(t, first); len(changes) != 0 {
		t.Fatalf("a first call answered %d changes, want none", len(changes))
	}
	established := cursorOf(t, first)
	if stored := fx.storedCursor(t); stored != established {
		t.Fatalf("the task holds cursor %q, want the one just answered %q", stored, established)
	}

	// The item moves, and the next call asks with nothing at all.
	if _, err := fx.store.Update(item.ID, "cursor-item-2", item.Version,
		json.RawMessage(`{"touch":true}`), func(dst *FactoryItem) error {
			dst.History = append(dst.History, FactoryEvent{
				At: fx.now.Add(time.Minute), Kind: "retry", Message: "retried",
			})
			return nil
		}, fx.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	second := fx.changes(t, map[string]any{"projectId": fx.projectA})
	changes := changesOf(t, second)
	if len(changes) != 1 || changes[0]["itemId"] != item.ID {
		t.Fatalf("changes = %v, want the item that moved while the conversation was away", changes)
	}
	advanced := cursorOf(t, second)
	if advanced == established {
		t.Fatal("the answer's cursor did not advance")
	}
	if stored := fx.storedCursor(t); stored != advanced {
		t.Fatalf("the task holds cursor %q, want the answer's %q", stored, advanced)
	}
}

// TestExplicitCursorIsNotStored is decision 4's second claim: a cursor the caller
// states is used as given and written nowhere, so a client reading from a point
// of its own cannot move the task's.
func TestExplicitCursorIsNotStored(t *testing.T) {
	fx := newChangesTaskFixture(t)
	item := fx.factoryItem(t, fx.store, fx.rootA, "explicit-item", nil)

	established := cursorOf(t, fx.changes(t, map[string]any{"projectId": fx.projectA}))

	if _, err := fx.store.Update(item.ID, "explicit-item-2", item.Version,
		json.RawMessage(`{"touch":true}`), func(dst *FactoryItem) error {
			dst.Title = "moved"
			return nil
		}, fx.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	out := fx.changes(t, map[string]any{"projectId": fx.projectA, "cursor": established})
	if changes := changesOf(t, out); len(changes) != 1 {
		t.Fatalf("an explicit cursor answered %d changes, want the one item", len(changes))
	}
	if stored := fx.storedCursor(t); stored != established {
		t.Fatalf("an explicit cursor moved the task's to %q, want the task's own %q", stored, established)
	}
}

// TestTaskCursorSurvivesRestart is decision 2's promise about the journal: the
// cursor a conversation holds is durable, so a bridge that restarted still knows
// where the conversation read to.
func TestTaskCursorSurvivesRestart(t *testing.T) {
	fx := newChangesTaskFixture(t)
	fx.factoryItem(t, fx.store, fx.rootA, "restart-item", nil)

	established := cursorOf(t, fx.changes(t, map[string]any{"projectId": fx.projectA}))

	reopened, err := openCoordinatorStore(fx.srv.coordinator.store.dir, func() time.Time { return fx.now })
	if err != nil {
		t.Fatalf("reopen the coordinator store: %v", err)
	}
	defer reopened.Close()
	task, err := reopened.Get(fx.task.ID)
	if err != nil {
		t.Fatalf("read the task after a restart: %v", err)
	}
	if task.FactoryCursor != established {
		t.Fatalf("the reopened task holds cursor %q, want %q", task.FactoryCursor, established)
	}
}
