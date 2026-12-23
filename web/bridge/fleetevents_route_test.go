package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func TestRouteUpdateCarriesTheModelAndPreset(t *testing.T) {
	d, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"route","preset":"ollama-cloud/deepseek-v4.1-flash:1017","provider":"ollama-cloud","model":"deepseek-v4.1-flash:1017"}}`))
	if !ok || d.Kind != contract.DeltaRoute {
		t.Fatalf("route update was dropped: %+v ok=%v", d, ok)
	}
	live := newLiveState()
	live.apply(d)
	got := live.get("s1")
	if got.model != "deepseek-v4.1-flash:1017" || got.provider != "ollama-cloud" || got.preset != "ollama-cloud/deepseek-v4.1-flash:1017" {
		t.Fatalf("live = %+v", got)
	}

	// A route change replaces all three: the preset the new route lacks does
	// not linger beside the new model.
	next, _ := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"route","provider":"openai","model":"gpt-x"}}`))
	live.apply(next)
	got = live.get("s1")
	if got.model != "gpt-x" || got.provider != "openai" || got.preset != "" {
		t.Fatalf("live after a route change = %+v", got)
	}

	// A route that names no model is not an update.
	if _, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"route","provider":"openai"}}`)); ok {
		t.Fatal("a route with no model was accepted")
	}
}

func TestTelemetryCarriesTheRouteOnlyWhenItReportsOne(t *testing.T) {
	live := newLiveState()
	with, _ := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"session_telemetry","route":{"model":"m","provider":"p"}}}`))
	if with.Model != "m" || with.Provider != "p" {
		t.Fatalf("delta = %+v", with.FleetDelta)
	}
	live.apply(with)
	without, _ := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"s1","update":{"kind":"session_telemetry","changedFiles":[]}}`))
	out, _ := json.Marshal(without)
	if strings.Contains(string(out), `"model"`) || strings.Contains(string(out), `"provider"`) {
		t.Fatalf("a routeless telemetry delta encodes a route: %s", out)
	}
	live.apply(without)
	if got := live.get("s1"); got.model != "m" || got.provider != "p" {
		t.Fatalf("a routeless telemetry delta cleared the route: %+v", got)
	}
}

func TestSnapshotReportsTheRoute(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(t.Context(), "/home/u/a", SpawnOptions{Name: "agent one", Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	if st := f.Snapshot()[0]; st.Model != "" || st.Provider != "" || st.Preset != "" {
		t.Fatalf("an agent that reported no route shows one: %+v", st)
	}
	d, _ := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"`+id+`","update":{"kind":"route","preset":"p/m","provider":"p","model":"m"}}`))
	f.live.apply(d)
	st := f.Snapshot()[0]
	if st.Model != "m" || st.Provider != "p" || st.Preset != "p/m" {
		t.Fatalf("snapshot route = %q %q %q", st.Model, st.Provider, st.Preset)
	}
}

// TestTheEffortTravelsWithTheRouteAndClears: an external agent's effort reaches
// the fleet row through the route update, and an update without it clears it
// with the provider and the preset.
func TestTheEffortTravelsWithTheRouteAndClears(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(t.Context(), "/home/u/a", SpawnOptions{Name: "agent one", Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"`+id+`","update":{"kind":"route","model":"Opus","effort":"High"}}`))
	if !ok {
		t.Fatal("the route update with an effort was dropped")
	}
	f.live.apply(d)
	if st := f.Snapshot()[0]; st.Model != "Opus" || st.Effort != "High" {
		t.Fatalf("snapshot = %+v, want Opus at High", st)
	}

	// An update without an effort replaces the route: the effort, provider
	// and preset do not linger.
	next, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"`+id+`","update":{"kind":"route","model":"Sonnet"}}`))
	if !ok {
		t.Fatal("the route update without an effort was dropped")
	}
	f.live.apply(next)
	if st := f.Snapshot()[0]; st.Model != "Sonnet" || st.Effort != "" || st.Provider != "" || st.Preset != "" {
		t.Fatalf("snapshot = %+v, want Sonnet with no effort, provider or preset", st)
	}
}

// TestMarshalSessionRouteUpdateMovesTheFleetRow: a model change on Marshal's
// own session sends the same route update, carrying the chosen model and its
// effort, and the fleet row follows it.
func TestMarshalSessionRouteUpdateMovesTheFleetRow(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(t.Context(), "/home/u/a", SpawnOptions{Name: "agent one", Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := classifyNotification("session/update", json.RawMessage(
		`{"sessionId":"`+id+`","update":{"kind":"route","model":"m2","effort":"high"}}`))
	if !ok {
		t.Fatal("the Marshal session's route update was dropped")
	}
	f.live.apply(d)
	if st := f.Snapshot()[0]; st.Model != "m2" || st.Effort != "high" {
		t.Fatalf("fleet row = %+v, want m2 at high", st)
	}
}
