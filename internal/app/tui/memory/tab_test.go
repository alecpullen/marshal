package memory

import (
	"strings"
	"testing"
	"time"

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
