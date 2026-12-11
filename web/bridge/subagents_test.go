package bridge

import (
	"encoding/json"
	"testing"

	"marshal/web/bridge/contract"
)

// subagentsDeltas returns the "subagents" deltas on the fleet stream, in order.
func subagentsDeltas(f *Fleet) []contract.FleetDelta {
	var out []contract.FleetDelta
	for _, e := range f.fleetLog.Tail(fleetStreamKey) {
		var d fleetDelta
		if json.Unmarshal(e.Data, &d) == nil && d.Kind == contract.DeltaSubagents {
			out = append(out, d.FleetDelta)
		}
	}
	return out
}

// subagentsLanded reports whether the fleet has taken the nth child report:
// its deltas are on the fleet stream and the live list satisfies live.
//
// installClassifier applies a delta to the live state before it appends it to
// the stream (fleet.go), so the live list alone is not evidence that the delta
// was emitted: a test that polled only the list could read the stream before
// its own report had reached it. This waits on both, and the caller still
// asserts the exact delta count, so a bridge that emitted two deltas for one
// report fails rather than slipping through a "at least" wait.
func subagentsLanded(f *Fleet, n int, live func(agentLive) bool) bool {
	if len(subagentsDeltas(f)) < n {
		return false
	}
	return live(f.live.get("agent-a"))
}

// TestASubagentsUpdateSetsTheListAndEmitsOneDelta pins the path Task 1 chose:
// the agent's "subagents" session/update is what tells the bridge about a
// child, and one update produces exactly one delta and one live list.
func TestASubagentsUpdateSetsTheListAndEmitsOneDelta(t *testing.T) {
	f, fa, _ := classifierFixture(t)

	fa.notify("session/update", map[string]any{
		"sessionId": "s-1",
		"update": map[string]any{"kind": "subagents", "subagents": []any{
			map[string]any{
				"id": 3, "label": "scout", "status": "running",
				"model": "m", "provider": "p", "headline": "Reading the config.",
				"drill":     map[string]any{"sessionId": "child-3"},
				"workspace": map[string]any{"mode": "worktree", "integration": "ready"},
			},
			map[string]any{"id": 4, "label": "reviewer", "status": "done"},
		}},
	})

	eventually(t, "the child list and its delta", func() bool {
		return subagentsLanded(f, 1, func(a agentLive) bool { return len(a.subagents) == 2 })
	})
	live := f.live.get("agent-a").subagents
	if live[0].ID != 3 || live[0].Label != "scout" || live[0].Status != "running" {
		t.Fatalf("first child = %+v", live[0])
	}
	if live[0].Headline != "Reading the config." || !live[0].Drillable {
		t.Errorf("first child = %+v, want its headline and a drill", live[0])
	}
	if live[0].Mode != "worktree" || live[0].Integration != "ready" {
		t.Errorf("first child's workspace evidence = %+v", live[0])
	}
	// A child the agent sent no drill for is a status-only card.
	if live[1].Drillable {
		t.Errorf("a child with no drill is drillable: %+v", live[1])
	}

	deltas := subagentsDeltas(f)
	if len(deltas) != 1 {
		t.Fatalf("subagents deltas = %d, want exactly one: %+v", len(deltas), deltas)
	}
	if got := deltas[0]; got.SessionID != "agent-a" || len(got.Subagents) != 2 {
		t.Fatalf("delta = %+v, want the whole list under agent-a", got)
	}
	if got := deltas[0].Subagents[0]; got.ID != 3 || got.Status != "running" {
		t.Fatalf("the delta's first child = %+v", got)
	}
}

// TestASecondSubagentsUpdateReplacesTheList pins that the whole list travels:
// a changed headline replaces the list rather than adding to it, and a child
// the second report does not name is gone.
func TestASecondSubagentsUpdateReplacesTheList(t *testing.T) {
	f, fa, _ := classifierFixture(t)

	fa.notify("session/update", map[string]any{
		"sessionId": "s-1",
		"update": map[string]any{"kind": "subagents", "subagents": []any{
			map[string]any{"id": 3, "status": "running", "headline": "Reading the config."},
			map[string]any{"id": 4, "status": "running"},
		}},
	})
	eventually(t, "the first child list and its delta", func() bool {
		return subagentsLanded(f, 1, func(a agentLive) bool { return len(a.subagents) == 2 })
	})

	fa.notify("session/update", map[string]any{
		"sessionId": "s-1",
		"update": map[string]any{"kind": "subagents", "subagents": []any{
			map[string]any{"id": 3, "status": "running", "headline": "Running the tests."},
		}},
	})
	eventually(t, "the changed list and its delta", func() bool {
		return subagentsLanded(f, 2, func(a agentLive) bool {
			return len(a.subagents) == 1 && a.subagents[0].Headline == "Running the tests."
		})
	})

	deltas := subagentsDeltas(f)
	if len(deltas) != 2 {
		t.Fatalf("subagents deltas = %d, want two, one per change", len(deltas))
	}
	if got := deltas[1].Subagents; len(got) != 1 || got[0].ID != 3 {
		t.Fatalf("the second delta = %+v, want the replaced list", got)
	}
}

// TestASessionThatNeverReportsChildrenLeavesTheListNil pins that "not
// reported" stays distinct from "reported none": an agent that never sent a
// child list carries nil, never an empty list a client would read as "it has
// none".
func TestASessionThatNeverReportsChildrenLeavesTheListNil(t *testing.T) {
	f, fa, _ := classifierFixture(t)

	fa.notify("session/update", map[string]any{
		"sessionId": "s-1",
		"update":    map[string]any{"kind": "tool_call", "toolName": "file.read"},
	})
	eventually(t, "the activity delta", func() bool { return f.live.get("agent-a").activity == "file.read" })

	if got := f.live.get("agent-a").subagents; got != nil {
		t.Fatalf("a session that reported no children carries %+v, want nil", got)
	}
	if got := subagentsDeltas(f); len(got) != 0 {
		t.Fatalf("a session with no children emitted %d subagents deltas", len(got))
	}
}

// TestASnapshotCarriesTheChildren pins what a reloaded Studio reads on
// GET /api/agents: the session's children, and nil for one that never
// reported any.
func TestASnapshotCarriesTheChildren(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(t.Context(), "/home/u/a", SpawnOptions{Name: "agent one", Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	if st := f.Snapshot()[0]; st.Subagents != nil {
		t.Fatalf("an agent that reported no children shows %+v, want nil", st.Subagents)
	}

	d, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"`+id+`","update":{"kind":"subagents","subagents":[{"id":7,"label":"scout","status":"running"}]}}`))
	if !ok {
		t.Fatal("the agent's child list was dropped by the classifier")
	}
	f.live.apply(d)
	st := f.Snapshot()[0]
	if len(st.Subagents) != 1 || st.Subagents[0].ID != 7 || st.Subagents[0].Label != "scout" {
		t.Fatalf("snapshot children = %+v", st.Subagents)
	}
}

// TestAReattachedSessionShowsItsChildren pins the reattach path: a session the
// bridge has just reattached sends no update for the children it already had,
// so its first status read is what fills the list.
func TestAReattachedSessionShowsItsChildren(t *testing.T) {
	f := testFleet(t)
	fa := newFakeAgent()
	fa.results["session/status"] = map[string]any{"subagents": []any{
		map[string]any{"id": 1, "label": "scout", "status": "running"},
		map[string]any{"id": 2, "label": "reviewer", "status": "done", "drill": map[string]any{"sessionId": "c-2"}},
	}}
	child := &Child{Transport: fa}
	if err := child.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(child.Stop)

	rt := &agentRuntime{id: "agent-a", child: child}
	list, ok := f.readSubagents(t.Context(), rt, "s-1")
	if !ok {
		t.Fatal("the reattached session's children were not read")
	}
	if len(list) != 2 || list[0].ID != 1 || !list[1].Drillable {
		t.Fatalf("children = %+v", list)
	}

	f.live.setSubagents("agent-a", list)
	if got := f.live.get("agent-a").subagents; len(got) != 2 {
		t.Fatalf("the live list = %+v, want the two the status named", got)
	}
}

// TestAStatusWithoutChildrenReadsAsUnknown pins that a status the bridge
// cannot read a list from is "unknown", never an empty list: an empty list
// would clear children a row is still showing.
func TestAStatusWithoutChildrenReadsAsUnknown(t *testing.T) {
	f := testFleet(t)
	fa := newFakeAgent()
	fa.results["session/status"] = map[string]any{"subagents": nil}
	child := &Child{Transport: fa}
	if err := child.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(child.Stop)

	if list, ok := f.readSubagents(t.Context(), &agentRuntime{id: "agent-a", child: child}, "s-1"); ok {
		t.Fatalf("a status with no children read as %+v, want not-known", list)
	}
}

// The classifier must not turn a child list it cannot read into an empty one.
func TestAMalformedSubagentsUpdateIsDropped(t *testing.T) {
	for _, raw := range []string{
		`{"sessionId":"s1","update":{"kind":"subagents"}}`,
		`{"sessionId":"s1","update":{"kind":"subagents","subagents":{"id":1}}}`,
	} {
		if d, ok := classifyNotification("session/update", json.RawMessage(raw)); ok {
			t.Errorf("%s produced %+v, want it dropped", raw, d.FleetDelta)
		}
	}
	// An explicit empty list is a report, not a malformed one: the session
	// says it has no children, which a client may act on.
	d, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"subagents","subagents":[]}}`))
	if !ok || d.Kind != contract.DeltaSubagents || d.Subagents == nil || len(d.Subagents) != 0 {
		t.Fatalf("an empty child list = %+v ok=%v, want an empty report", d.FleetDelta, ok)
	}
}
