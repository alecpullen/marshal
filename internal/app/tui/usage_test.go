package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/app/tui/agents"
	"marshal/internal/app/tui/dock"
	"marshal/internal/commands"
)

// usageFakeHost is an acpclient.Host whose ProviderUsage answers a canned
// result or error and records the providers it was asked for. The embedded
// interface supplies the methods these tests never call.
type usageFakeHost struct {
	acpclient.Host
	mu     sync.Mutex
	asked  []string
	result acpwire.ProviderUsageResult
	err    error
}

func (h *usageFakeHost) ProviderUsage(_ context.Context, provider string) (acpwire.ProviderUsageResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, provider)
	if h.err != nil {
		return acpwire.ProviderUsageResult{}, h.err
	}
	return h.result, nil
}

func (h *usageFakeHost) askedProviders() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.asked...)
}

// TestUsageTickAsksForTheActiveProvider: a usage tick returns a command,
// and the ask it makes carries the active route's provider.
func TestUsageTickAsksForTheActiveProvider(t *testing.T) {
	m := newStatusTestModel(t)
	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "opencode-go"})
	fake := &usageFakeHost{result: acpwire.ProviderUsageResult{
		Providers: []acpwire.ProviderUsage{{Provider: "opencode-go"}},
	}}
	m.host = fake

	_, cmd := m.Update(usageTickMsg{})
	if cmd == nil {
		t.Fatal("a usage tick returned no command")
	}

	// Drive the ask itself: the tick's command waits a minute.
	ask := m.askUsage()
	if ask == nil {
		t.Fatal("askUsage returned no command")
	}
	for _, msg := range runCallCmds(ask) {
		m = feedCallMsg(t, m, msg)
	}
	if got := fake.askedProviders(); len(got) != 1 || got[0] != "opencode-go" {
		t.Fatalf("asked providers = %v, want [opencode-go]", got)
	}
	if m.usage == nil || m.usage.Provider != "opencode-go" {
		t.Fatalf("m.usage = %+v, want the opencode-go reading", m.usage)
	}
}

// TestUsageProviderChangeClearsTheReading: moving to another provider
// clears the reading the previous one left and numbers the new one.
func TestUsageProviderChangeClearsTheReading(t *testing.T) {
	m := newStatusTestModel(t)
	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "a"})
	m.host = &usageFakeHost{}
	m.usage = &acpwire.ProviderUsage{Provider: "a", Plan: "plus"}
	m.usageProvider = "a"
	gen := m.usageGen

	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "b"})
	m.askUsage()
	if m.usage != nil {
		t.Fatalf("m.usage = %+v after a provider change, want nil", m.usage)
	}
	if m.usageGen != gen+1 {
		t.Fatalf("usageGen = %d after a provider change, want %d", m.usageGen, gen+1)
	}
	if m.usageProvider != "b" {
		t.Fatalf("usageProvider = %q, want b", m.usageProvider)
	}
}

// TestUsageFailedCallKeepsTheLastReading: a call that fails leaves the
// reading the model already holds in place.
func TestUsageFailedCallKeepsTheLastReading(t *testing.T) {
	m := newStatusTestModel(t)
	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "a"})
	fake := &usageFakeHost{err: errors.New("transport gone")}
	m.host = fake
	last := &acpwire.ProviderUsage{Provider: "a", Plan: "plus"}
	m.usage = last
	m.usageProvider = "a"

	ask := m.askUsage()
	if ask == nil {
		t.Fatal("askUsage returned no command")
	}
	for _, msg := range runCallCmds(ask) {
		m = feedCallMsg(t, m, msg)
	}
	if len(fake.askedProviders()) != 1 {
		t.Fatalf("asked %v, want one ask", fake.askedProviders())
	}
	if m.usage != last {
		t.Fatalf("m.usage = %+v after a failed call, want the last reading", m.usage)
	}
}

// TestUsageSupersededGenerationIsDropped: an answer for a generation the
// model has left is dropped and the current reading stays.
func TestUsageSupersededGenerationIsDropped(t *testing.T) {
	m := newStatusTestModel(t)
	m.usageGen = 2
	last := &acpwire.ProviderUsage{Provider: "a", Plan: "plus"}
	m.usage = last
	m.handleUsage(1, &acpwire.ProviderUsage{Provider: "a", Plan: "other"})
	if m.usage != last {
		t.Fatalf("m.usage = %+v after a superseded answer, want the last reading", m.usage)
	}
}

// TestUsageLiveUpdatesAnOpenRoster: a reading filed while the roster is
// open reaches it, and a provider change clears the old one's line, so the
// roster does not keep drawing what it opened with.
func TestUsageLiveUpdatesAnOpenRoster(t *testing.T) {
	m := newStatusTestModel(t)
	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "a"})
	m.usageProvider = "a"
	m.usageGen = 1

	m.openAgentsRoster("")
	roster, ok := m.dock.Panel().(*agents.Panel)
	if !ok {
		t.Fatalf("openAgentsRoster opened %T, want an agents roster", m.dock.Panel())
	}
	if view := ansi.Strip(roster.View(100, 30)); strings.Contains(view, "⚡") {
		t.Fatalf("roster should have no usage line before a reading:\n%s", view)
	}

	m.handleUsage(1, &acpwire.ProviderUsage{
		Provider: "a",
		Windows:  []acpwire.UsageWindow{{Label: "week", Used: 0.61}},
	})
	if view := ansi.Strip(roster.View(100, 30)); !strings.Contains(view, "⚡ week 61%") {
		t.Fatalf("an open roster should draw the reading:\n%s", view)
	}

	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "b"})
	m.askUsage()
	if view := ansi.Strip(roster.View(100, 30)); strings.Contains(view, "⚡") {
		t.Fatalf("an open roster should clear the old provider's line:\n%s", view)
	}
}

// TestUsageEffectIsRegistered: /usage is a TUIOnly command in the settings
// group and carries a TUI effect.
func TestUsageEffectIsRegistered(t *testing.T) {
	if tuiCommandEffects["usage"] == nil {
		t.Fatal("tuiCommandEffects has no usage effect")
	}
	reg := commands.New()
	if err := commands.RegisterAll(reg, nil); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	cmd, ok := reg.Lookup("usage")
	if !ok {
		t.Fatal("/usage not registered")
	}
	if !cmd.TUIOnly {
		t.Error("/usage should be TUIOnly")
	}
	if cmd.Group != "Settings & info" {
		t.Errorf("/usage group = %q, want Settings & info", cmd.Group)
	}
}

// TestUsageReportPrintsTheActiveProviderInFull: /usage notes the active
// provider in full and every other reporting provider in one line each.
func TestUsageReportPrintsTheActiveProviderInFull(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	limited := true
	res := acpwire.ProviderUsageResult{Providers: []acpwire.ProviderUsage{
		{
			Provider:   "opencode-go",
			Plan:       "go",
			ObservedAt: now.Add(-3 * time.Minute).Format(time.RFC3339),
			Source:     "poll",
			Windows: []acpwire.UsageWindow{
				{Label: "5 hours", Used: 1, ResetAt: now.Add(2 * time.Hour).Format(time.RFC3339), Limited: &limited},
				{Label: "week", Used: 0.74, ResetAt: now.Add(3 * 24 * time.Hour).Format(time.RFC3339)},
				{Label: "month", Used: 0.61, ResetAt: now.Add(20 * 24 * time.Hour).Format(time.RFC3339)},
			},
		},
		{
			Provider: "ollama-cloud",
			Windows:  []acpwire.UsageWindow{{Label: "month", Used: 0.5}},
		},
	}}

	got := usageReport("opencode-go", res, nil, now)
	for _, want := range []string{
		"Plan usage for opencode-go",
		"5 hours 100% limited",
		"week 74%",
		"month 61%",
		"Other providers:",
		"  ollama-cloud ",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("usageReport missing %q:\n%s", want, got)
		}
	}

	callErr := errors.New("transport gone")
	if got := usageReport("opencode-go", res, callErr, now); !strings.Contains(got, "Could not read plan usage: transport gone") {
		t.Fatalf("usageReport error = %q, want the call sentence", got)
	}

	if got := usageReport("opencode-go", acpwire.ProviderUsageResult{}, nil, now); got != "No configured provider reports plan usage." {
		t.Fatalf("usageReport empty = %q", got)
	}
}

func TestUsagePanelRendersFramedContentAndClips(t *testing.T) {
	p := newUsagePanel("first\nsecond\nthird\nfourth\nfifth")
	if got := p.Sizing(); got != dock.Docked {
		t.Fatalf("Sizing() = %v, want Docked", got)
	}

	view := ansi.Strip(p.View(80, 4))
	rows := strings.Split(view, "\n")
	if len(rows) > 4 {
		t.Fatalf("panel rendered %d rows above its 4-row budget:\n%s", len(rows), view)
	}
	if len(rows) == 0 {
		t.Fatal("panel rendered no rows")
	}
	if !strings.HasPrefix(rows[0], "╭─ Usage") || !strings.Contains(rows[0], "esc close") {
		t.Fatalf("panel header = %q, want titled Usage frame and close hint", rows[0])
	}
	if !strings.Contains(view, "first") || strings.Contains(view, "fifth") {
		t.Fatalf("panel content was not clipped to its height budget:\n%s", view)
	}
}

func TestUsagePanelEscapeRequestsClose(t *testing.T) {
	p := newUsagePanel("report")
	cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd == nil {
		t.Fatal("Escape returned no close command")
	}
	if msg, ok := cmd().(usagePanelClosedMsg); !ok {
		t.Fatalf("Escape emitted %T, want usagePanelClosedMsg", msg)
	}
	if cmd := p.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}); cmd != nil {
		t.Fatal("read-only panel handled unrelated input")
	}
}

func TestUsageCommandShowsLoadingThenResultInPanel(t *testing.T) {
	cases := []struct {
		name   string
		result acpwire.ProviderUsageResult
		err    error
		want   string
	}{
		{
			name: "success",
			result: acpwire.ProviderUsageResult{Providers: []acpwire.ProviderUsage{{
				Provider: "opencode-go",
				Windows:  []acpwire.UsageWindow{{Label: "5 hours", Used: 0.61}},
			}}},
			want: "Plan usage for opencode-go",
		},
		{name: "provider error", err: errors.New("transport gone"), want: "Could not read plan usage: transport gone"},
		{name: "empty", want: "No configured provider reports plan usage."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newStatusTestModel(t)
			stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "opencode-go"})
			m.host = &usageFakeHost{result: tc.result, err: tc.err}

			updated, _ := tuiCommandEffects["usage"](&m, nil)
			m = asModel(t, updated)
			p, ok := m.dock.Panel().(*usagePanel)
			if !ok {
				t.Fatalf("loading panel = %T, want *usagePanel", m.dock.Panel())
			}
			if view := ansi.Strip(p.View(100, 10)); !strings.Contains(view, "Reading provider plan usage…") {
				t.Fatalf("loading panel does not show its loading message:\n%s", view)
			}

			for _, msg := range runCallCmds(m.serveCalls()) {
				m = feedCallMsg(t, m, msg)
			}
			p, ok = m.dock.Panel().(*usagePanel)
			if !ok {
				t.Fatalf("completed panel = %T, want *usagePanel", m.dock.Panel())
			}
			if view := ansi.Strip(p.View(100, 10)); !strings.Contains(view, tc.want) {
				t.Fatalf("completed panel is missing %q:\n%s", tc.want, view)
			}

			for _, msg := range stateOf(m).Messages() {
				if strings.Contains(msg.Content, "Plan usage for ") ||
					strings.Contains(msg.Content, "Could not read plan usage: ") ||
					strings.Contains(msg.Content, "No configured provider reports plan usage.") {
					t.Fatalf("/usage result was added to the transcript: %q", msg.Content)
				}
			}
		})
	}
}
