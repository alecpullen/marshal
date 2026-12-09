package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func TestTodosUpdateCarriesTheSummary(t *testing.T) {
	d, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"todos","done":3,"total":7,"current":"Write the failing test"}}`))
	if !ok || d.Kind != contract.DeltaTodos {
		t.Fatalf("todos update was dropped: %+v ok=%v", d, ok)
	}
	if d.TodosDone == nil || *d.TodosDone != 3 || d.TodosTotal == nil || *d.TodosTotal != 7 ||
		d.TodoCurrent == nil || *d.TodoCurrent != "Write the failing test" {
		t.Fatalf("delta = %+v", d.FleetDelta)
	}
	live := newLiveState()
	live.apply(d)
	got := live.get("s1")
	if got.todosDone != 3 || got.todosTotal != 7 || got.todoCurrent != "Write the failing test" {
		t.Fatalf("live = %+v", got)
	}

	// A cleared list reports a zero total, which replaces the summary whole.
	cleared, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"todos","done":0,"total":0}}`))
	if !ok {
		t.Fatal("a cleared list was dropped")
	}
	live.apply(cleared)
	got = live.get("s1")
	if got.todosDone != 0 || got.todosTotal != 0 || got.todoCurrent != "" {
		t.Fatalf("live after clear = %+v", got)
	}
}

func TestTelemetryCarriesTodosOnlyWhenItReportsThem(t *testing.T) {
	live := newLiveState()
	with, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"session_telemetry","todos":{"done":1,"total":4,"current":"Run the tests"}}}`))
	if !ok || with.Kind != "telemetry" || with.TodosTotal == nil || *with.TodosTotal != 4 {
		t.Fatalf("delta = %+v ok=%v", with.FleetDelta, ok)
	}
	live.apply(with)
	if got := live.get("s1"); got.todosDone != 1 || got.todosTotal != 4 || got.todoCurrent != "Run the tests" {
		t.Fatalf("live = %+v", got)
	}

	// A telemetry payload with no todos key says nothing about the list: the
	// summary the agent reported stays.
	without, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"session_telemetry","changedFiles":[]}}`))
	if !ok || without.TodosTotal != nil || without.TodosDone != nil || without.TodoCurrent != nil {
		t.Fatalf("a keyless telemetry delta carries todos: %+v", without.FleetDelta)
	}
	out, _ := json.Marshal(without)
	if strings.Contains(string(out), "todos") || strings.Contains(string(out), "todoCurrent") {
		t.Fatalf("a keyless telemetry delta encodes todos: %s", out)
	}
	live.apply(without)
	if got := live.get("s1"); got.todosTotal != 4 {
		t.Fatalf("live after keyless telemetry = %+v", got)
	}
}

func TestSnapshotReportsTheTodoSummary(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(t.Context(), "/home/u/a", SpawnOptions{Name: "agent one", Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	if st := f.Snapshot()[0]; st.TodosTotal != 0 || st.TodosDone != 0 || st.TodoCurrent != "" {
		t.Fatalf("an agent that reported nothing shows todos: %+v", st)
	}
	d, _ := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"`+id+`","update":{"kind":"todos","done":2,"total":5,"current":"Wire the delta"}}`))
	d.SessionID = id
	f.live.apply(d)
	st := f.Snapshot()[0]
	if st.TodosDone != 2 || st.TodosTotal != 5 || st.TodoCurrent != "Wire the delta" {
		t.Fatalf("snapshot todos = %d of %d, current %q", st.TodosDone, st.TodosTotal, st.TodoCurrent)
	}
}
