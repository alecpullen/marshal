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
