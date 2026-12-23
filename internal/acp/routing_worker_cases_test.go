package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/interaction"
)

// turnPresets is the preset a turn of each task class runs on, through the
// runner's own resolver: the question a turn puts to it before any model call.
func turnPresets(t *testing.T, m *SessionManager, id string) map[string]string {
	t.Helper()
	rt, ok := m.Get(id)
	if !ok {
		t.Fatalf("session %s has no runtime", id)
	}
	out := map[string]string{}
	for _, class := range turnClasses {
		route, _, err := rt.Runner.RouteResolver.Resolve(class)
		if err != nil {
			t.Fatal(err)
		}
		out[class] = route.Preset.Ref()
	}
	return out
}

// forcedTurnPreset is the preset the session's next turn runs on when its
// mode forces the task class, as a started session's does.
func forcedTurnPreset(t *testing.T, m *SessionManager, id string) string {
	t.Helper()
	rt, ok := m.Get(id)
	if !ok {
		t.Fatalf("session %s has no runtime", id)
	}
	if rt.Runner.ForceClass == "" {
		t.Fatalf("session %s has no forced task class", id)
	}
	route, _, err := rt.Runner.RouteResolver.Resolve(rt.Runner.ForceClass)
	if err != nil {
		t.Fatal(err)
	}
	return route.Preset.Ref()
}

func requireEveryClassOn(t *testing.T, got map[string]string, want string) {
	t.Helper()
	for class, preset := range got {
		if preset != want {
			t.Errorf("a %q turn runs on %s, want %s", class, preset, want)
		}
	}
}

// reloadSession is session/load for an id a runtime already holds: the call
// the bridge makes to restore a worker's saved session after its child was
// restarted or the worker was parked and resumed.
func reloadSession(t *testing.T, m *SessionManager, work, id string) {
	t.Helper()
	params := `{"cwd":` + jsonString(work) + `,"sessionId":` + jsonString(id) + `,"mcpServers":[]}`
	if _, err := m.Load(context.Background(), json.RawMessage(params)); err != nil {
		t.Fatal(err)
	}
}

// TestImplementerWorkerRunsOnItsApprovedRoute: a worker started with the
// implementer route runs its turns on it.
func TestImplementerWorkerRunsOnItsApprovedRoute(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	id := newWorkerSession(t, m, work, "act", implementerRoute)
	if got := forcedTurnPreset(t, m, id); got != "cloud/default-model:pinned" {
		t.Fatalf("turn preset = %q, want cloud/default-model:pinned", got)
	}
	requireEveryClassOn(t, turnPresets(t, m, id), "cloud/default-model:pinned")
}

// TestReviewerWorkerRunsOnItsApprovedRoute: a reviewer is an ask-mode session,
// whose turns are questions. The route's reviewer binding is what it runs on,
// not whatever the host's default profile binds that task class to.
func TestReviewerWorkerRunsOnItsApprovedRoute(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	id := newWorkerSession(t, m, work, "ask", reviewerRoute)
	if got := forcedTurnPreset(t, m, id); got != "cloud/reviewer-model" {
		t.Fatalf("turn preset = %q, want cloud/reviewer-model", got)
	}
	requireEveryClassOn(t, turnPresets(t, m, id), "cloud/reviewer-model")
}

// TestRestoredWorkerKeepsItsRoute: session/load builds a new runtime for a
// saved session, as the bridge does for a worker whose child was restarted or
// that was parked and resumed. The worker keeps the route it was created with.
func TestRestoredWorkerKeepsItsRoute(t *testing.T) {
	for _, tc := range []struct {
		name, mode, route, want string
	}{
		{"implementer", "act", implementerRoute, "cloud/default-model:pinned"},
		{"reviewer", "ask", reviewerRoute, "cloud/reviewer-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, work := newWorkerRoutingManager(t)
			id := newWorkerSession(t, m, work, tc.mode, tc.route)
			reloadSession(t, m, work, id)
			requireEveryClassOn(t, turnPresets(t, m, id), tc.want)
		})
	}
}

// TestWorkerRouteSurvivesAChildRestart: the routing is kept with the session,
// not with the manager that built it, so a session restored by a different
// manager (a restarted child process) over the same project database keeps it.
func TestWorkerRouteSurvivesAChildRestart(t *testing.T) {
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".config", "marshal")
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(workerRoutingConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	first := startWorkerRoutingManager(home)
	id := newWorkerSession(t, first, work, "ask", reviewerRoute)
	if err := first.Close(context.Background(), id); err != nil {
		t.Fatal(err)
	}

	second := startWorkerRoutingManager(home)
	reloadSession(t, second, work, id)
	t.Cleanup(func() { _ = second.Close(context.Background(), id) })
	requireEveryClassOn(t, turnPresets(t, second, id), "cloud/reviewer-model")
}

// TestSessionWithoutRoutingIsStillUnrouted: a session started with no routing
// records none, and a restore runs it on the host's defaults, as before.
func TestSessionWithoutRoutingIsStillUnrouted(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	params := `{"cwd":` + jsonString(work) + `,"mcpServers":[]}`
	v, err := m.Create(context.Background(), json.RawMessage(params))
	if err != nil {
		t.Fatal(err)
	}
	id := v.(SessionResponse).SessionID
	reloadSession(t, m, work, id)
	t.Cleanup(func() { _ = m.Close(context.Background(), id) })
	requireEveryClassOn(t, turnPresets(t, m, id), "cloud/default-model")
}

// TestSessionLoadKeepsAskAndVerify: a session started in Ask with the verify
// grant is restored that way after its runtime is closed and loaded again.
func TestSessionLoadKeepsAskAndVerify(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	params := `{"cwd":` + jsonString(work) + `,"mcpServers":[],"policy":{"mode":"ask","verify":true}}`
	v, err := m.Create(context.Background(), json.RawMessage(params))
	if err != nil {
		t.Fatal(err)
	}
	id := v.(SessionResponse).SessionID
	if err := m.Close(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	reloadSession(t, m, work, id)
	t.Cleanup(func() { _ = m.Close(context.Background(), id) })

	rt, ok := m.Get(id)
	if !ok {
		t.Fatalf("session %s has no runtime after load", id)
	}
	st := rt.State.InteractionState()
	if st.Mode != interaction.ModeAsk || !st.Verify || st.Auto || st.System {
		t.Fatalf("loaded interaction state = %+v, want ask with Verify on and no other modifiers", st)
	}
}

// TestWorkerRouteRoleMustBeAKnownRole: a role the engine has no binding for is
// refused before any runtime starts.
func TestWorkerRouteRoleMustBeAKnownRole(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	params := `{"cwd":` + jsonString(work) + `,"mcpServers":[],"routing":{"role":"not_a_role"}}`
	_, err := m.Create(context.Background(), json.RawMessage(params))
	rpc, ok := err.(*jsonRPCError)
	if !ok || rpc.Code != invalidParams {
		t.Fatalf("err = %v, want invalid params", err)
	}
}

// TestLoadWithRoutingBringsALegacySessionOntoItsRoute: a session started
// before routing was recorded has none to restore. A load that names the route
// applies it and records it, so a later load that names none keeps it.
func TestLoadWithRoutingBringsALegacySessionOntoItsRoute(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	params := `{"cwd":` + jsonString(work) + `,"mcpServers":[],"policy":{"mode":"ask","auto":false}}`
	v, err := m.Create(context.Background(), json.RawMessage(params))
	if err != nil {
		t.Fatal(err)
	}
	id := v.(SessionResponse).SessionID
	t.Cleanup(func() { _ = m.Close(context.Background(), id) })
	requireEveryClassOn(t, turnPresets(t, m, id), "cloud/default-model")

	load := `{"cwd":` + jsonString(work) + `,"sessionId":` + jsonString(id) + `,"mcpServers":[],"routing":` + reviewerRoute + `}`
	if _, err := m.Load(context.Background(), json.RawMessage(load)); err != nil {
		t.Fatal(err)
	}
	requireEveryClassOn(t, turnPresets(t, m, id), "cloud/reviewer-model")

	reloadSession(t, m, work, id)
	requireEveryClassOn(t, turnPresets(t, m, id), "cloud/reviewer-model")
}

// TestLoadRefusesARouteTheConfigDoesNotHave: a route named on a load is
// validated as one named on a start is. With direct models the refusal is an
// unknown provider: any "<provider>/<model>" under a configured provider
// resolves without being pre-registered.
func TestLoadRefusesARouteTheConfigDoesNotHave(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	id := newWorkerSession(t, m, work, "ask", reviewerRoute)
	load := `{"cwd":` + jsonString(work) + `,"sessionId":` + jsonString(id) + `,"mcpServers":[],"routing":{"model":"nope-provider/gone"}}`
	_, err := m.Load(context.Background(), json.RawMessage(load))
	rpc, ok := err.(*jsonRPCError)
	if !ok || rpc.Code != invalidParams {
		t.Fatalf("err = %v, want invalid params", err)
	}
}

// TestReplacedSessionKeepsTheRuntimesRoute: a session swapped in beside the
// one a runtime started with runs under the same routing, and records it for
// its own restore.
func TestReplacedSessionKeepsTheRuntimesRoute(t *testing.T) {
	m, work := newWorkerRoutingManager(t)
	id := newWorkerSession(t, m, work, "ask", reviewerRoute)
	v, err := m.Create(context.Background(), json.RawMessage(`{"replaces":`+jsonString(id)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	next := v.(SessionResponse).SessionID
	t.Cleanup(func() { _ = m.Close(context.Background(), next) })
	requireEveryClassOn(t, turnPresets(t, m, next), "cloud/reviewer-model")

	reloadSession(t, m, work, next)
	requireEveryClassOn(t, turnPresets(t, m, next), "cloud/reviewer-model")
}
