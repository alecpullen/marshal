package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// ctrlTKey presses Ctrl+T and returns the model with its flash command.
func ctrlTKey(m Model) (Model, tea.Cmd) {
	updated, cmd := m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	return updated.(Model), cmd
}

// TestCtrlTIsUnbound: the plan-layout cycle went with the live box, so Ctrl+T
// reaches the input and does nothing else.
func TestCtrlTIsUnbound(t *testing.T) {
	m := newTestModel(t)
	m.resize(100, 40)
	m.refreshViewport()

	m, cmd := ctrlTKey(m)
	if m.flash != "" {
		t.Fatalf("Ctrl+T must not flash: %q", m.flash)
	}
	if cmd != nil {
		t.Fatal("Ctrl+T must not return a command")
	}
	if m.dock.IsOpen() {
		t.Fatalf("Ctrl+T must not open a dock panel, got %T", m.dock.Panel())
	}
}

// TestSkillSteerRefusalRestoresDraft pins that a steering text refused for an
// unloadable :<skill> token steers nothing: the queue stays empty, the note
// carries the refusal's own message, and the composer gets the line back.
func TestSkillSteerRefusalRestoresDraft(t *testing.T) {
	m := newViewTestModel(t, 80, 24)
	m.busy = true
	m.input.SetValue("use :tdd here")
	m = sendKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})

	if got := stateOf(m).SteeringQueue(); len(got) != 0 {
		t.Fatalf("SteeringQueue() = %v, want empty after a refused steer", got)
	}
	if got := m.input.Value(); got != "use :tdd here" {
		t.Fatalf("composer = %q, want the refused line back with its token", got)
	}
	if note := lastMessageContent(stateOf(m).Messages()); !strings.Contains(note, "no skill index") {
		t.Fatalf("note = %q, want the refusal's own message", note)
	}
}
