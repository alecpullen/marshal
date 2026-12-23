package memory

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpwire"
)

func prefEntry(id, state, origin, text, rationale string, turns ...string) acpwire.PreferenceEntry {
	e := acpwire.PreferenceEntry{
		ID: id, State: state, Origin: origin, Text: text, Rationale: rationale, Revision: 1,
	}
	if len(turns) > 0 {
		var citations []acpwire.PreferenceCitation
		for _, turn := range turns {
			citations = append(citations, acpwire.PreferenceCitation{Turn: turn, Accessible: true})
		}
		e.Sources = []acpwire.PreferenceSource{{Origin: origin, Rationale: rationale, Citations: citations}}
	}
	return e
}

func TestEntryLineShowsAllThreeStates(t *testing.T) {
	pending := prefEntry("p1", "pending", "reflection", "Prefer terse answers", "user corrected twice", "12")
	active := prefEntry("a1", "active", "reflection", "Prefer package tests first", "tests passed twice", "16")
	forgotten := acpwire.PreferenceEntry{ID: "f1", State: "forgotten", Origin: "reflection", Revision: 3}
	forgotten.Sources = []acpwire.PreferenceSource{{Origin: "reflection", Citations: []acpwire.PreferenceCitation{{Turn: "99"}}}}

	pLine := EntryLine(pending, 80)
	for _, want := range []string{"pending", "tentative", "Prefer terse answers", "user corrected twice", "12"} {
		if !strings.Contains(pLine, want) {
			t.Fatalf("pending line = %q, want %q", pLine, want)
		}
	}
	activeLine := EntryLine(active, 80)
	if !strings.Contains(activeLine, "active") || !strings.Contains(activeLine, "Prefer package tests first") {
		t.Fatalf("active line = %q", activeLine)
	}
	fLine := EntryLine(forgotten, 80)
	if !strings.Contains(fLine, "forgotten · no wording kept") {
		t.Fatalf("tombstone line = %q, want the forgotten text", fLine)
	}
	if strings.Contains(fLine, "99") || strings.Contains(fLine, "user corrected") {
		t.Fatalf("tombstone line kept rationale or citations: %q", fLine)
	}
}

func TestManualEntryNamesTheAuthorAndShowsNoEvidence(t *testing.T) {
	manual := prefEntry("m1", "active", "manual", "Prefer terse answers", "do not show this", "77")
	line := EntryLine(manual, 80)
	if !strings.Contains(line, "Prefer terse answers") || !strings.Contains(line, "author: you") {
		t.Fatalf("manual line = %q, want wording and author: you", line)
	}
	if strings.Contains(line, "do not show this") || strings.Contains(line, "cited:") || strings.Contains(line, "77") {
		t.Fatalf("manual line shows evidence: %q", line)
	}
}

func TestUnavailableIsShownInPreferencesMode(t *testing.T) {
	p := NewPanel([]acpwire.MemoryEntry{listed(1, "fact", "Uses SQLite", time.Unix(100, 0))}, nil,
		func(int64) error { return nil },
		PreferenceSource{List: func() (acpwire.PreferencesResult, error) {
			return acpwire.PreferencesResult{Unavailable: "preference ledger locked"}, nil
		}})
	p.Update(keyTab())
	v := p.View(80, 20)
	if !strings.Contains(v, "Preferences") || !strings.Contains(v, "preference ledger locked") {
		t.Fatalf("preferences view = %q, want the unavailable line", v)
	}
	p.Update(keyTab())
	v = p.View(80, 12)
	if !strings.Contains(v, "Uses SQLite") {
		t.Fatalf("memory view after tab back = %q, want the memory list", v)
	}
}

func TestPreferencesEditTypesTheNewWording(t *testing.T) {
	var editedID, editedText string
	var editedRevision int64
	var edits int
	p := NewPanel([]acpwire.MemoryEntry{listed(1, "fact", "Uses SQLite", time.Unix(100, 0))}, nil,
		func(int64) error { return nil },
		PreferenceSource{
			List: func() (acpwire.PreferencesResult, error) {
				return acpwire.PreferencesResult{Entries: []acpwire.PreferenceEntry{
					prefEntry("a1", "active", "manual", "Prefer terse answers", "", "1"),
				}}, nil
			},
			Edit: func(id string, revision int64, text string) (acpwire.PreferenceMutationResult, error) {
				edits++
				editedID, editedRevision, editedText = id, revision, text
				return acpwire.PreferenceMutationResult{
					Entry: prefEntry("a1", "active", "manual", text, "", "1"),
				}, nil
			},
		})
	// The memory filter must never become the active preference's draft.
	p.Update(keyRune('q'))
	p.Update(keyTab())
	p.Update(keyRune('e'))
	v := p.View(80, 20)
	if !strings.Contains(ansi.Strip(v), "/ > Prefer terse answers") {
		t.Fatalf("composer view = %q, want the prefilled wording", v)
	}
	for _, r := range " now" {
		p.Update(keyRune(r))
	}
	if edits != 0 {
		t.Fatal("typing must not write before enter confirms it")
	}
	cmd := p.Update(keyEnter())
	if cmd == nil {
		t.Fatal("enter in the composer must emit PreferenceActionMsg")
	}
	if msg, ok := cmd().(PreferenceActionMsg); !ok || msg.Err != nil {
		t.Fatalf("edit msg = %+v, want an edit receipt", msg)
	}
	if edits != 1 || editedID != "a1" || editedRevision != 1 {
		t.Fatalf("Edit(%q, %d, %q), want a1 at revision 1", editedID, editedRevision, editedText)
	}
	if editedText == "q" || !strings.Contains(editedText, "Prefer terse answers") || !strings.Contains(editedText, "now") {
		t.Fatalf("Edit text = %q, want the edited wording with the typed text, never the memory filter", editedText)
	}
	if got := p.FilterValue(); got != "q" {
		t.Fatalf("memory filter = %q, want it restored after the commit", got)
	}
}

func TestPreferencesComposerCancelLeavesTheEntryUnchanged(t *testing.T) {
	edits := 0
	p := NewPanel(nil, nil, func(int64) error { return nil },
		PreferenceSource{
			List: func() (acpwire.PreferencesResult, error) {
				return acpwire.PreferencesResult{Entries: []acpwire.PreferenceEntry{
					prefEntry("a1", "active", "manual", "Prefer terse answers", "", "1"),
				}}, nil
			},
			Edit: func(id string, revision int64, text string) (acpwire.PreferenceMutationResult, error) {
				edits++
				return acpwire.PreferenceMutationResult{}, nil
			},
		})
	p.Update(keyTab())
	p.Update(keyRune('e'))
	p.Update(keyRune('x'))
	p.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if edits != 0 {
		t.Fatal("esc must cancel without calling Edit")
	}
	v := p.View(80, 20)
	if !strings.Contains(v, "Prefer terse answers") {
		t.Fatalf("view after cancel = %q, want the unchanged preference", v)
	}
}

func TestPreferencesComposerCreatesAManualPreference(t *testing.T) {
	var created []string
	p := NewPanel(nil, nil, func(int64) error { return nil },
		PreferenceSource{
			List: func() (acpwire.PreferencesResult, error) {
				return acpwire.PreferencesResult{}, nil
			},
			Create: func(text string) (acpwire.PreferenceMutationResult, error) {
				created = append(created, text)
				return acpwire.PreferenceMutationResult{
					Entry:   prefEntry("a2", "active", "manual", text, "", "1"),
					Created: true,
				}, nil
			},
		})
	p.Update(keyTab())
	p.Update(keyRune('n'))
	p.Update(keyRune('x'))
	cmd := p.Update(keyEnter())
	if cmd == nil {
		t.Fatal("enter in the composer must emit PreferenceActionMsg")
	}
	msg, ok := cmd().(PreferenceActionMsg)
	if !ok || msg.Action != "create" || msg.Err != nil {
		t.Fatalf("create msg = %+v, want a create receipt", msg)
	}
	if len(created) != 1 || created[0] != "x" {
		t.Fatalf("created = %v, want the typed wording", created)
	}
}

func TestSuggestionsModeConvertsToAPreferenceProposal(t *testing.T) {
	stub := &suggestionStub{list: acpwire.SuggestionsResult{
		Pending: []acpwire.SuggestionEntry{suggestionEntry(7, "pending", "fact", "check the package first")},
	}}
	var converted []int64
	p := newPanel(listed(1, "fact", "Uses SQLite", time.Unix(100, 0))).WithSuggestions(stub.source())
	p.prefs = PreferenceSource{
		List: func() (acpwire.PreferencesResult, error) {
			return acpwire.PreferencesResult{Entries: []acpwire.PreferenceEntry{
				prefEntry("p1", "pending", "project-suggestion", "check the package first", "", "1"),
			}}, nil
		},
		Convert: func(suggestionID int64) (acpwire.PreferenceMutationResult, error) {
			converted = append(converted, suggestionID)
			return acpwire.PreferenceMutationResult{
				Entry:   prefEntry("p1", "pending", "project-suggestion", "check the package first", "", "1"),
				Created: true,
			}, nil
		},
	}
	p.Update(keyTab()) // memory → suggestions
	cmd := p.Update(keyRune('c'))
	if cmd == nil {
		t.Fatal("c on a pending suggestion must emit PreferenceActionMsg")
	}
	msg, ok := cmd().(PreferenceActionMsg)
	if !ok || msg.Action != "convert" || msg.Err != nil {
		t.Fatalf("convert msg = %+v, want a convert receipt", msg)
	}
	if len(converted) != 1 || converted[0] != 7 {
		t.Fatalf("converted = %v, want [7]", converted)
	}
	v := p.View(80, 20)
	if !strings.Contains(v, "Preferences") || !strings.Contains(v, "Pending proposals") ||
		!strings.Contains(v, "check the package first") {
		t.Fatalf("view after convert = %q, want the new pending proposal", v)
	}
}

func TestTabCyclesMemorySuggestionsAndPreferences(t *testing.T) {
	stub := &suggestionStub{list: acpwire.SuggestionsResult{
		Pending: []acpwire.SuggestionEntry{suggestionEntry(7, "pending", "fact", "check the package first")},
	}}
	p := newPanel(listed(1, "fact", "Uses SQLite", time.Unix(100, 0))).WithSuggestions(stub.source())
	p.prefs = PreferenceSource{
		List: func() (acpwire.PreferencesResult, error) {
			return acpwire.PreferencesResult{Entries: []acpwire.PreferenceEntry{
				prefEntry("a1", "active", "manual", "Prefer terse answers", "", "1"),
			}}, nil
		},
	}
	p.Update(keyTab())
	if v := p.View(80, 20); !strings.Contains(v, "Suggestions") {
		t.Fatalf("first tab = %q, want the Suggestions view", v)
	}
	p.Update(keyTab())
	if v := p.View(80, 20); !strings.Contains(v, "Preferences") || !strings.Contains(v, "Prefer terse answers") {
		t.Fatalf("second tab = %q, want the Preferences view", v)
	}
	p.Update(keyTab())
	if v := p.View(80, 20); !strings.Contains(v, "Uses SQLite") {
		t.Fatalf("third tab = %q, want the memory view", v)
	}
}
