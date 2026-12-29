package trustpanel

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpwire"
)

func hookPrompt() acpwire.TrustPromptResult {
	return acpwire.TrustPromptResult{
		Dir: "/work",
		Hooks: []acpwire.HookInfo{
			{
				Source: "project", ID: "lint", Fingerprint: "fp-lint",
				Definition: acpwire.HookDefinition{Event: "turn_end", Command: "./lint.sh"},
			},
			{
				Source: "project", ID: "guard", Fingerprint: "fp-guard",
				Definition: acpwire.HookDefinition{Event: "pre_tool_use", Command: "./guard.sh", DataAccess: "full", OnError: "block"},
			},
		},
	}
}

func press(p *Panel, key string) tea.Cmd {
	switch key {
	case "esc":
		return p.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	case "tab":
		return p.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	case "enter":
		return p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	case "space":
		return p.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	default:
		r := []rune(key)[0]
		return p.Update(tea.KeyPressMsg{Code: r, Text: key})
	}
}

// TestHookTrustDetailsEnterNeverDecides pins that focusing the non-decision
// "▾ Details" heading on a project with no selectable hooks cannot consent:
// Enter and Space there must never send a folder-trust decision.
func TestHookTrustDetailsEnterNeverDecides(t *testing.T) {
	var calls int
	prompt := acpwire.TrustPromptResult{Dir: "/repo", Hooks: []acpwire.HookInfo{
		{Source: "project", ID: "lint", State: "unavailable", Reason: "script missing"},
	}}
	p := NewWithHooks(prompt, func(acpwire.TrustDecideParams) { calls++ })
	if out := p.View(80, 20); !strings.Contains(out, "▾ Details") {
		t.Fatalf("unselectable details heading missing:\n%s", out)
	}
	press(p, "tab")
	if p.focus != focusDetails {
		t.Fatalf("tab focus = %d, want focusDetails", p.focus)
	}
	if cmd := press(p, "enter"); cmd != nil || calls != 0 {
		t.Fatalf("Enter on Details decided trust: cmd=%v calls=%d", cmd, calls)
	}
	if cmd := press(p, "space"); cmd != nil || calls != 0 {
		t.Fatalf("Space on Details decided trust: cmd=%v calls=%d", cmd, calls)
	}
	// The numeric choices still decide from that focus.
	if cmd := press(p, "1"); cmd == nil || calls != 1 {
		t.Fatalf("numeric choice from Details focus = cmd %v calls %d", cmd, calls)
	}
}

// TestHookTrustOverscrollClamps pins that scrolling past the end of the rows
// cannot wedge the window: one Up afterwards moves it again, and the focused
// heading never leaves the frame.
func TestHookTrustOverscrollClamps(t *testing.T) {
	p := NewWithHooks(trustHookPrompt(), nil)
	p.detailsOpen = true
	p.focus = focusDetails
	p.View(80, 9)
	for i := 0; i < 30; i++ {
		press(p, "down")
	}
	p.View(80, 9)
	end := p.detailScroll
	if end == 0 {
		t.Fatal("details never scrolled")
	}
	press(p, "up")
	if p.detailScroll != end-1 {
		t.Fatalf("one Up after overscroll moved %d -> %d", end, p.detailScroll)
	}
	out := p.View(80, 9)
	if !strings.Contains(out, "▾ Details") {
		t.Fatalf("focused Details control scrolled out of view:\n%s", out)
	}
}

func TestHookTrustSubset(t *testing.T) {
	// Selected all, then clear the first hook.
	selectAllThenClearOne := func(p *Panel) {
		press(p, "tab")   // choices -> master
		press(p, "space") // select all
		press(p, "tab")   // master -> details
		press(p, "enter") // open details
		press(p, "tab")   // details -> hooks
		press(p, "space") // clear hook 0
	}
	check := func(t *testing.T, sels []acpwire.HookSelection) {
		t.Helper()
		if len(sels) != 2 {
			t.Fatalf("selections = %+v, want two", sels)
		}
		byID := map[string]acpwire.HookSelection{}
		for _, s := range sels {
			byID[s.ID] = s
			if s.Source != "project" || s.Fingerprint == "" {
				t.Fatalf("selection lost identity: %+v", s)
			}
		}
		if byID["lint"].Decision != "decline" || byID["lint"].Fingerprint != "fp-lint" {
			t.Fatalf("lint selection = %+v, want fingerprint-bound decline", byID["lint"])
		}
		if byID["guard"].Decision != "approve" || byID["guard"].Fingerprint != "fp-guard" {
			t.Fatalf("guard selection = %+v, want approve", byID["guard"])
		}
	}

	t.Run("callback", func(t *testing.T) {
		var got acpwire.TrustDecideParams
		p := NewWithHooks(hookPrompt(), func(params acpwire.TrustDecideParams) { got = params })
		selectAllThenClearOne(p)
		press(p, "1")
		if got.Dir != "/work" || got.Decision != acpwire.TrustPermanent {
			t.Fatalf("answer = %+v", got)
		}
		check(t, got.HookSelections)
	})

	t.Run("in-place", func(t *testing.T) {
		p := NewWithHooks(hookPrompt(), nil)
		selectAllThenClearOne(p)
		cmd := press(p, "2")
		if cmd == nil {
			t.Fatal("in-place trust produced no command")
		}
		msg, ok := cmd().(DecidedMsg)
		if !ok {
			t.Fatalf("command produced %T, want DecidedMsg", cmd())
		}
		if msg.Dir != "/work" || msg.Decision != acpwire.TrustSession || msg.Answer.Decision != acpwire.TrustSession {
			t.Fatalf("DecidedMsg = %+v", msg)
		}
		check(t, msg.Answer.HookSelections)
	})
}

func TestHookTrustDefault(t *testing.T) {
	t.Run("trust alone", func(t *testing.T) {
		var got acpwire.TrustDecideParams
		p := NewWithHooks(hookPrompt(), func(params acpwire.TrustDecideParams) { got = params })
		press(p, "1")
		if len(got.HookSelections) != 2 {
			t.Fatalf("selections = %+v, want every displayed fingerprint declined", got.HookSelections)
		}
		for _, s := range got.HookSelections {
			if s.Decision != "decline" {
				t.Fatalf("trust alone approved %+v", s)
			}
		}
	})
	t.Run("esc after selection", func(t *testing.T) {
		var got acpwire.TrustDecideParams
		p := NewWithHooks(hookPrompt(), func(params acpwire.TrustDecideParams) { got = params })
		press(p, "tab")
		press(p, "space")
		cmd := press(p, "esc")
		if cmd == nil {
			t.Fatal("esc produced no command")
		}
		if _, ok := cmd().(ClosedMsg); !ok {
			t.Fatal("esc should close the panel")
		}
		if got.Decision != acpwire.TrustDecline {
			t.Fatalf("decision = %v, want decline", got.Decision)
		}
		for _, s := range got.HookSelections {
			if s.Decision == "approve" {
				t.Fatalf("esc after selection approved %+v", s)
			}
		}
	})
}

func TestHookTrustAbsent(t *testing.T) {
	p := New("/repo", func(acpwire.TrustDecision) {})
	out := p.View(80, 20)
	for _, want := range []string{"config.toml", "Trust", "model selection", "/repo"} {
		if !strings.Contains(out, want) {
			t.Errorf("view missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"executable hooks", "Transitive", "Details"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("no-hook view should not contain %q:\n%s", unwanted, out)
		}
	}
	var got acpwire.TrustDecideParams
	p2 := NewWithHooks(acpwire.TrustPromptResult{Dir: "/repo"}, func(params acpwire.TrustDecideParams) { got = params })
	press(p2, "1")
	if len(got.HookSelections) != 0 {
		t.Fatalf("no hooks should carry no selections: %+v", got.HookSelections)
	}
}

// TestHookTrustDetailsScrollsPastFocus pins that the details body scrolls
// past one row while the heading is focused, so the inline command/scope
// lines and the transitive-dependency note stay reachable.
func TestHookTrustDetailsScrollsPastFocus(t *testing.T) {
	p := NewWithHooks(trustHookPrompt(), nil)
	p.detailsOpen = true
	p.focus = focusDetails
	p.View(80, 9)
	for i := 0; i < 3; i++ {
		press(p, "down")
		p.View(80, 9)
	}
	if p.detailScroll <= 1 {
		t.Fatalf("scroll pinned at %d after three Downs", p.detailScroll)
	}
	for i := 0; i < 20; i++ {
		press(p, "down")
		out := p.View(80, 9)
		if strings.Contains(out, "command: ./guard.sh") {
			return
		}
	}
	t.Fatalf("guard's command line unreachable by scrolling:\n%s", p.View(80, 9))
}

// TestHookTrustFocusedHookShowsItsCommand pins that focusing a hook row
// brings that hook's own event/command lines into the window.
func TestHookTrustFocusedHookShowsItsCommand(t *testing.T) {
	p := NewWithHooks(trustHookPrompt(), nil)
	p.detailsOpen = true
	p.focus = focusHooks
	p.hookCursor = 1
	out := p.View(80, 9)
	if !strings.Contains(out, "[ ] project:guard") {
		t.Fatalf("focused hook row missing:\n%s", out)
	}
	if !strings.Contains(out, "command: ./guard.sh") {
		t.Fatalf("focused hook's command hidden:\n%s", out)
	}
}

// TestHookTrustTinyHeightKeepsChoices pins that Panel.View never clips a
// numeric choice at its smallest permitted heights.
func TestHookTrustTinyHeightKeepsChoices(t *testing.T) {
	p := NewWithHooks(trustHookPrompt(), nil)
	for _, h := range []int{5, 6, 7} {
		out := p.View(80, h)
		for _, want := range []string{"1) Trust permanently", "2) Trust this session only", "3) Don't trust"} {
			if !strings.Contains(out, want) {
				t.Fatalf("height %d clipped %q:\n%s", h, want, out)
			}
		}
	}
}

// TestHookTrustEventSanitised pins that an unknown event string in the header
// summary cannot carry raw terminal control sequences.
func TestHookTrustEventSanitised(t *testing.T) {
	p := NewWithHooks(acpwire.TrustPromptResult{Dir: "/repo", Hooks: []acpwire.HookInfo{{
		Source: "project", ID: "lint", State: "needs_approval", Fingerprint: "fp",
		Definition: acpwire.HookDefinition{Event: "turn_end\x1b[2J", Command: "./lint.sh"},
	}}}, nil)
	out := p.View(100, 30)
	if strings.Contains(out, "\x1b[2J") {
		t.Fatalf("raw control sequence reached the header:\n%q", out)
	}
	if !strings.Contains(out, `turn_end\x1b[2J`) {
		t.Fatalf("event escape should be visible as a literal:\n%s", out)
	}
}
