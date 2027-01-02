package trustpanel

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpwire"
)

func TestNumberKeysChooseDecision(t *testing.T) {
	cases := map[string]acpwire.TrustDecision{
		"1": acpwire.TrustPermanent,
		"2": acpwire.TrustSession,
		"3": acpwire.TrustDecline,
	}
	for key, want := range cases {
		var got acpwire.TrustDecision
		p := New("/repo", func(d acpwire.TrustDecision) { got = d })
		p.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
		if got != want {
			t.Errorf("key %s: decision = %v, want %v", key, got, want)
		}
	}
}

func TestEscDeclines(t *testing.T) {
	var got acpwire.TrustDecision
	p := New("/repo", func(d acpwire.TrustDecision) { got = d })
	cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got != acpwire.TrustDecline {
		t.Fatalf("esc decision = %v, want dont_trust", got)
	}
	if cmd == nil {
		t.Fatal("esc should emit ClosedMsg")
	}
	if _, ok := cmd().(ClosedMsg); !ok {
		t.Fatalf("esc produced %T, want ClosedMsg", cmd())
	}
}

func TestTrustChoiceQuitsForReload(t *testing.T) {
	p := New("/repo", func(acpwire.TrustDecision) {})
	cmd := p.Update(tea.KeyPressMsg{Code: '1', Text: "1"})
	if cmd == nil {
		t.Fatal("trust choice should quit the program for reload")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("trust choice produced %T, want tea.QuitMsg", cmd())
	}
}

// TestAnInPlaceChoiceSendsTheDecision pins the in-place panel: every terminal
// choice, a decline included, calls nothing and reports the decision to the
// model instead of quitting (P4 D8, decision 7).
func TestAnInPlaceChoiceSendsTheDecision(t *testing.T) {
	cases := map[string]acpwire.TrustDecision{
		"1":   acpwire.TrustPermanent,
		"2":   acpwire.TrustSession,
		"3":   acpwire.TrustDecline,
		"esc": acpwire.TrustDecline,
	}
	for key, want := range cases {
		p := NewInPlace("/repo")
		var cmd tea.Cmd
		if key == "esc" {
			cmd = p.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		} else {
			cmd = p.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
		}
		if cmd == nil {
			t.Fatalf("key %s produced no command", key)
		}
		msg := cmd()
		if _, ok := msg.(tea.QuitMsg); ok {
			t.Fatalf("key %s quit the program from an in-place panel", key)
		}
		got, ok := msg.(DecidedMsg)
		if !ok {
			t.Fatalf("key %s produced %T, want DecidedMsg", key, msg)
		}
		if got.Dir != "/repo" || got.Decision != want {
			t.Errorf("key %s produced %+v, want %s at /repo", key, got, want)
		}
	}
}

func TestViewExplainsRisk(t *testing.T) {
	p := New("/repo", func(acpwire.TrustDecision) {})
	out := p.View(80, 10)
	for _, want := range []string{"config.toml", "Trust", "model selection", "/repo"} {
		if !strings.Contains(out, want) {
			t.Errorf("view missing %q:\n%s", want, out)
		}
	}
}

func trustHookPrompt() acpwire.TrustPromptResult {
	return acpwire.TrustPromptResult{Dir: "/repo", Hooks: []acpwire.HookInfo{
		{Source: "project", ID: "lint", State: "needs_approval", Fingerprint: "fp-lint", Approval: "pending",
			Definition: acpwire.HookDefinition{ID: "lint", Event: "turn_end", Command: "./lint.sh"}},
		{Source: "project", ID: "guard", State: "needs_approval", Fingerprint: "fp-guard", Approval: "pending",
			Definition: acpwire.HookDefinition{ID: "guard", Event: "pre_tool_use", Command: "./guard.sh"}},
	}}
}

// TestHookTrustClipping pins that a short terminal keeps the three numeric
// choices visible and never hides the focused hook row below the cut.
func TestHookTrustClipping(t *testing.T) {
	p := NewWithHooks(trustHookPrompt(), nil)
	p.detailsOpen = true
	p.focus = focusHooks
	p.hookCursor = 1
	out := p.View(80, 9)
	for _, want := range []string{"1) Trust permanently", "2) Trust this session only", "3) Don't trust"} {
		if !strings.Contains(out, want) {
			t.Fatalf("height 9 clipped the choices (%q missing):\n%s", want, out)
		}
	}
	if !strings.Contains(out, "guard") {
		t.Fatalf("height 9 hid the focused hook row:\n%s", out)
	}
	// With details open the focused row stays after scrolling the details.
	p.detailScroll = 4
	out = p.View(80, 12)
	for _, want := range []string{"3) Don't trust", "[ ] project:guard"} {
		if !strings.Contains(out, want) {
			t.Fatalf("height 12 missing %q:\n%s", want, out)
		}
	}
}

// TestHookTrustFocusNotScrolledAway pins that scrolling the details and then
// tabbing onto the hook rows never leaves the focused row above the window: a
// Space on an unseen row would approve something the person cannot see.
func TestHookTrustFocusNotScrolledAway(t *testing.T) {
	p := NewWithHooks(trustHookPrompt(), nil)
	p.detailsOpen = true
	p.focus = focusDetails
	for i := 0; i < 40; i++ {
		press(p, "down")
	}
	// Tab from details reaches the hook rows; the focused row is cursor 0.
	press(p, "tab")
	if p.focus != focusHooks || p.hookCursor != 0 {
		t.Fatalf("focus = %d cursor = %d, want hook rows at 0", p.focus, p.hookCursor)
	}
	out := p.View(80, 9)
	if !strings.Contains(out, "[ ] project:lint") {
		t.Fatalf("focused hook row scrolled out of view:\n%s", out)
	}
	if !strings.Contains(out, "3) Don't trust") {
		t.Fatalf("choices clipped:\n%s", out)
	}
}

// TestHookTrustUnselectableScrolls pins that named but unselectable hooks stay
// reachable in a short terminal instead of being cut off with no way to scroll.
func TestHookTrustUnselectableScrolls(t *testing.T) {
	prompt := acpwire.TrustPromptResult{Dir: "/repo", Hooks: []acpwire.HookInfo{
		{Source: "project", ID: "lint", State: "unavailable", Reason: "script missing"},
		{Source: "project", ID: "guard", State: "unavailable", Reason: "script missing"},
	}}
	p := NewWithHooks(prompt, nil)
	out := p.View(80, 9)
	if strings.Contains(out, "project:guard") {
		t.Fatalf("test needs the second hook below the cut:\n%s", out)
	}
	press(p, "tab")
	seen := false
	for i := 0; i < 8; i++ {
		press(p, "down")
		out = p.View(80, 9)
		if strings.Contains(out, "project:guard") {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("second unselectable hook could not be scrolled into view:\n%s", out)
	}
	if !strings.Contains(out, "▾ Details") {
		t.Fatalf("focused heading scrolled out of view:\n%s", out)
	}
	if !strings.Contains(out, "3) Don't trust") {
		t.Fatalf("choices clipped while scrolling:\n%s", out)
	}
}

// TestHookTrustSanitised keeps terminal control sequences from a project's
// own config visible as escapes on the screen shown before consent.
func TestHookTrustSanitised(t *testing.T) {
	prompt := acpwire.TrustPromptResult{Dir: "/repo\x1b[31m", Hooks: []acpwire.HookInfo{{
		Source: "project", ID: "lint\x1b]8;;https://evil\x07", State: "needs_approval",
		Fingerprint: "fp", Approval: "pending", Reason: "why\x1b[2J",
		Definition: acpwire.HookDefinition{ID: "lint", Event: "turn_end", Command: "sh -c '\x1b[31mrm'"},
	}}}
	p := NewWithHooks(prompt, nil)
	p.detailsOpen = true
	out := p.View(100, 30)
	for _, raw := range []string{"\x1b[31m", "\x1b]8;;", "\x1b[2J", "\x07"} {
		if strings.Contains(out, raw) {
			t.Fatalf("raw control sequence %q reached the trust prompt:\n%q", raw, out)
		}
	}
	for _, visible := range []string{`\x1b[31m`, `\x1b]8;;https://evil`, `\x1b[2J`} {
		if !strings.Contains(out, visible) {
			t.Fatalf("control sequence %q should be shown as a visible escape:\n%s", visible, out)
		}
	}
}

// TestHookTrustUnselectable covers a discovery failure (unnamed, unavailable)
// and a named hook whose fingerprint could not be computed: neither shows an
// active master toggle or checkbox.
func TestHookTrustUnselectable(t *testing.T) {
	failed := NewWithHooks(acpwire.TrustPromptResult{Dir: "/repo", Hooks: []acpwire.HookInfo{
		{State: "unavailable", Reason: "discovery failed"},
	}}, nil)
	out := failed.View(80, 20)
	if strings.Contains(out, "Enable this project's executable hooks") {
		t.Fatalf("discovery failure should show the old view without hook controls:\n%s", out)
	}
	if !strings.Contains(out, "1) Trust permanently") {
		t.Fatalf("old view lost its choices:\n%s", out)
	}

	named := NewWithHooks(acpwire.TrustPromptResult{Dir: "/repo", Hooks: []acpwire.HookInfo{
		{Source: "project", ID: "lint", State: "unavailable", Reason: "script missing"},
	}}, nil)
	out = named.View(80, 20)
	if !strings.Contains(out, "project:lint") {
		t.Fatalf("unavailable named hook should stay visible:\n%s", out)
	}
	if strings.Contains(out, "Enable this project's executable hooks") {
		t.Fatalf("no selectable hook should show a master toggle:\n%s", out)
	}
	if strings.Contains(out, "[ ] project:lint") || strings.Contains(out, "[x] project:lint") {
		t.Fatalf("unavailable hook should carry no checkbox:\n%s", out)
	}
}
