package tui

import (
	"testing"

	"marshal/internal/acp/service"
	"marshal/internal/app/tui/mcpauth"
)

// TestLateMCPAuthDoneDoesNotCloseDifferentDockPanel: an authorization flow
// runs off the Update goroutine. If the user closes or replaces its panel
// before the result lands, the late completion must not close whatever is
// docked now.
func TestLateMCPAuthDoneDoesNotCloseDifferentDockPanel(t *testing.T) {
	m := newTestModelDeps(t, func(*service.Deps) {})
	m, stale, _ := mcpAuthFixture(t, m)

	// The user replaces the auth panel with another one while the flow runs.
	other := mcpauth.NewPanel("github", mcpauth.NewDisplay())
	m.dock.Open(other)
	m.mcpAuthServer = "linear"

	updated, _ := m.Update(mcpauth.AuthDoneMsg{Panel: stale})
	m = asModel(t, updated)

	if m.dock.Panel() != other {
		t.Fatal("a superseded authorization completion closed the panel the user opened")
	}
	if m.mcpAuthServer != "linear" {
		t.Fatalf("mcpAuthServer = %q, want the in-flight flow kept", m.mcpAuthServer)
	}
}

// TestMCPAuthDoneStillClosesItsOwnPanel: the guard must not stop the ordinary
// case — the flow that lands while its own panel is docked still closes it.
func TestMCPAuthDoneStillClosesItsOwnPanel(t *testing.T) {
	m := newTestModelDeps(t, func(*service.Deps) {})
	m, panel, _ := mcpAuthFixture(t, m)
	m.mcpAuthServer = "linear"
	if m.dock.Panel() != panel {
		t.Fatal("fixture did not dock the authorization panel")
	}

	updated, settle := m.Update(mcpauth.AuthDoneMsg{Panel: panel})
	m = asModel(t, updated)
	m = settleCalls(t, m, settle)

	if m.dock.Panel() != nil {
		t.Fatal("the flow's own panel should be closed on completion")
	}
	if m.mcpAuthServer != "" {
		t.Fatalf("mcpAuthServer = %q, want it cleared", m.mcpAuthServer)
	}
}
