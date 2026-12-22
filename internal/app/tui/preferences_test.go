package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acp/service"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/app/tui/memory"
	"marshal/internal/db"
	"marshal/internal/preferences"
)

type tuiPreferenceLedger struct {
	records []preferences.Record
}

var _ preferences.Ledger = (*tuiPreferenceLedger)(nil)

func (s *tuiPreferenceLedger) HostID() string { return "host-1" }

func (s *tuiPreferenceLedger) List(context.Context) ([]preferences.Record, error) {
	return s.records, nil
}

func (s *tuiPreferenceLedger) Active(context.Context) ([]preferences.Record, error) {
	return s.records, nil
}

func (s *tuiPreferenceLedger) Propose(context.Context, preferences.ProposeInput) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *tuiPreferenceLedger) ProposalFor(context.Context, int64, string, string, int) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *tuiPreferenceLedger) CreateManual(context.Context, string) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *tuiPreferenceLedger) Edit(context.Context, string, int64, string) (preferences.Record, error) {
	return preferences.Record{}, nil
}

func (s *tuiPreferenceLedger) Approve(context.Context, preferences.ApproveInput) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *tuiPreferenceLedger) Dismiss(context.Context, string, int64) (preferences.Record, error) {
	return preferences.Record{}, nil
}

func (s *tuiPreferenceLedger) Forget(context.Context, string, int64) (preferences.Record, error) {
	return preferences.Record{}, nil
}

func (s *tuiPreferenceLedger) Convert(context.Context, int64, int64, string) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func tuiSessionState(t *testing.T) (*session.State, int64) {
	t.Helper()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatal(err)
	}
	pid, err := database.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.CreateSession("sess-1", pid, "work", time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	state := session.New(config.Default(), "/repo", time.Unix(100, 0),
		session.Persistence{DB: database, SessionID: "sess-1"})
	return state, pid
}

func TestMemoryBrowserOpensThePreferencesMode(t *testing.T) {
	state, pid := tuiSessionState(t)
	now := time.Unix(100, 0).UTC()
	ledger := &tuiPreferenceLedger{records: []preferences.Record{{
		ID: "a1", State: preferences.StateActive, Origin: preferences.OriginManual,
		Text: "Prefer terse answers", OriginalText: "Prefer terse answers",
		Fingerprint: preferences.Fingerprint("Prefer terse answers"), Revision: 1,
		CreatedAt: now, UpdatedAt: now,
	}}}
	model := testModelWith(t, service.Deps{State: state, ProjectID: pid, Preferences: ledger})
	updated, _ := model.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	model = updated.(Model)
	if !model.dock.IsOpen() {
		t.Fatal("Ctrl+K did not open memory browser")
	}
	// The view cycle is memory → Suggestions → Preferences: the Suggestions
	// browser stays reachable with a ledger, and Preferences needs the second
	// tab.
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(Model)
	panel, ok := model.dock.Panel().(*memory.BrowserPanel)
	if !ok {
		t.Fatalf("docked panel = %T, want *memory.BrowserPanel", model.dock.Panel())
	}
	view := panel.View(100, 30)
	if !strings.Contains(view, "Preferences") || !strings.Contains(view, "Prefer terse answers") {
		t.Fatalf("preferences view = %q, want the active preference", view)
	}
}

func TestPreferencesModeWithoutALedgerShowsUnavailable(t *testing.T) {
	state, pid := tuiSessionState(t)
	model := testModelWith(t, service.Deps{State: state, ProjectID: pid})
	updated, _ := model.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	model = updated.(Model)
	if !model.dock.IsOpen() {
		t.Fatal("Ctrl+K did not open memory browser")
	}
	// With suggestions attached the cycle reaches Preferences on the second
	// tab: a project with suggestions and no ledger still shows the
	// unavailable state rather than hiding the view.
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(Model)
	panel, ok := model.dock.Panel().(*memory.BrowserPanel)
	if !ok {
		t.Fatalf("docked panel = %T, want *memory.BrowserPanel", model.dock.Panel())
	}
	view := panel.View(100, 30)
	if !strings.Contains(view, "unavailable") && !strings.Contains(view, "no host-local preference ledger") {
		t.Fatalf("preferences view = %q, want the unavailable state", view)
	}
}
