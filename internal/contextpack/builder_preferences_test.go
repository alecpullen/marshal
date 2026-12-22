package contextpack

import (
	"strings"
	"testing"
	"time"
)

func TestMergePreferencesAddsASectionAfterMemories(t *testing.T) {
	now := time.Unix(200, 0).UTC()
	pack := Pack{
		Sections: []Section{
			{Kind: SectionRepoCard, Title: "Repo Card", Content: "Project: marshal", EstimatedTokens: 4},
			{Kind: SectionMemory, Title: "Project Memories", Content: "[fact] Uses SQLite", EstimatedTokens: 3},
			{Kind: SectionSessionSummaries, Title: "Session Summaries", Content: "Earlier work", EstimatedTokens: 3},
			{Kind: SectionPlan, Title: "Current Plan", Content: "1. Inspect", EstimatedTokens: 3},
		},
		TokenUsage: TokenUsage{MaxTokens: 12000, EstimatedTokens: 13},
	}
	updated := MergePreferences(pack, []PreferenceNote{{Text: "Prefer terse answers"}}, 12000, func() time.Time { return now })
	wantKinds := []SectionKind{SectionRepoCard, SectionMemory, SectionSessionSummaries, SectionPreferences, SectionPlan}
	if len(updated.Sections) != len(wantKinds) {
		t.Fatalf("sections = %d, want %d: %#v", len(updated.Sections), len(wantKinds), updated.Sections)
	}
	for i, want := range wantKinds {
		if updated.Sections[i].Kind != want {
			t.Fatalf("section %d kind = %q, want %q", i, updated.Sections[i].Kind, want)
		}
	}
	render := Render(updated)
	memIdx := strings.Index(render, "## Project Memories")
	prefIdx := strings.Index(render, "## Personal preferences")
	planIdx := strings.Index(render, "## Current Plan")
	if memIdx < 0 || prefIdx < 0 || planIdx < 0 || !(memIdx < prefIdx && prefIdx < planIdx) {
		t.Fatalf("rendered order wrong:\n%s", render)
	}
}

func TestMergePreferencesWithNoNotesRemovesAStaleSection(t *testing.T) {
	pack := Pack{
		Sections: []Section{
			{Kind: SectionRepoCard, Title: "Repo Card", Content: "Project: marshal", EstimatedTokens: 4},
			{Kind: SectionPreferences, Title: "Personal preferences", Content: "stale", EstimatedTokens: 3},
			{Kind: SectionPlan, Title: "Current Plan", Content: "1. Inspect", EstimatedTokens: 3},
		},
		TokenUsage: TokenUsage{MaxTokens: 12000, EstimatedTokens: 10},
	}
	for _, notes := range [][]PreferenceNote{nil, {{Text: "   "}}} {
		updated := MergePreferences(pack, notes, 12000, func() time.Time { return time.Unix(300, 0).UTC() })
		for _, s := range updated.Sections {
			if s.Kind == SectionPreferences {
				t.Fatalf("stale preferences section survived: %+v", updated.Sections)
			}
		}
		if strings.Contains(Render(updated), "stale") {
			t.Fatal("stale preference wording rendered")
		}
	}
}

func TestPreferencesSectionCarriesThePrecedenceLine(t *testing.T) {
	pack := MergePreferences(Pack{}, []PreferenceNote{
		{Text: "Prefer terse answers"},
		{Text: "  "},
		{Text: " Prefer package tests first "},
	}, 12000, func() time.Time { return time.Unix(300, 0).UTC() })
	if len(pack.Sections) != 1 {
		t.Fatalf("sections = %+v, want one", pack.Sections)
	}
	sec := pack.Sections[0]
	if sec.Title != "Personal preferences" || sec.Priority != 17 {
		t.Fatalf("title=%q priority=%d", sec.Title, sec.Priority)
	}
	if !strings.HasPrefix(sec.Content, preferencePrecedence+"\n") {
		t.Fatalf("content does not start with the precedence line:\n%s", sec.Content)
	}
	if !strings.Contains(sec.Content, "- Prefer terse answers\n- Prefer package tests first") {
		t.Fatalf("notes missing or reordered:\n%s", sec.Content)
	}
	if strings.Contains(sec.Content, "rationale") {
		t.Fatalf("rationale leaked into the section:\n%s", sec.Content)
	}
}

func TestSectionPreferencesIsStable(t *testing.T) {
	if IsVolatile(SectionPreferences) {
		t.Fatal("IsVolatile(SectionPreferences) = true, want false")
	}
	pack := MergePreferences(Pack{}, []PreferenceNote{{Text: "Prefer terse answers"}}, 12000, func() time.Time { return time.Unix(300, 0).UTC() })
	if RenderStable(pack) == "" {
		t.Fatal("preferences section is not rendered in the stable part")
	}
	if RenderVolatile(pack) != "" {
		t.Fatalf("preferences section rendered volatile:\n%s", RenderVolatile(pack))
	}
}
