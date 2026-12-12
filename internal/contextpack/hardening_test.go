package contextpack

import (
	"strings"
	"testing"
	"time"
)

// TestVolatileSectionAlwaysSortsAfterStable pins the budget invariant: a
// volatile section numbered below a stable one must not be admitted to the
// budget first, because RenderStable must not depend on how large volatile
// content happens to be. Render order is unchanged (insertion order); only
// survival is affected.
func TestVolatileSectionAlwaysSortsAfterStable(t *testing.T) {
	now := func() time.Time { return time.Unix(100, 0) }
	// Todos is volatile and is given Priority 1; the stable section carries a
	// much worse number, so only the structural grouping can keep it alive.
	sections := []Section{
		{Kind: SectionTodos, Title: "Todos", Priority: 1, Content: strings.Repeat("todo ", 400)},
		{Kind: SectionRepoCard, Title: "Repo Card", Priority: 90, Content: "repo card body"},
	}

	// A generous budget admits both.
	roomy := buildPackFromSections(sections, 12000, now())
	if len(roomy.Sections) != 2 {
		t.Fatalf("sections = %+v, want both admitted under a large budget", roomy.Sections)
	}

	// A tight budget: the volatile section alone would eat it all, so under
	// priority-only allocation the stable section would be starved. It must
	// survive, and the volatile one must be dropped or truncated.
	tight := buildPackFromSections(sections, 40, now())
	var stable, volatile *Section
	for i := range tight.Sections {
		switch tight.Sections[i].Kind {
		case SectionRepoCard:
			stable = &tight.Sections[i]
		case SectionTodos:
			volatile = &tight.Sections[i]
		}
	}
	if stable == nil {
		t.Fatalf("stable section was starved by a volatile one: %+v", tight.Sections)
	}
	if stable.Content != "repo card body" {
		t.Fatalf("stable section was truncated: %q", stable.Content)
	}
	if volatile != nil && !strings.Contains(volatile.Content, "[truncated]") {
		t.Fatalf("volatile section survived a tight budget intact: %d tokens", volatile.EstimatedTokens)
	}
	if tight.TokenUsage.EstimatedTokens > tight.TokenUsage.MaxTokens {
		t.Fatalf("estimated %d tokens exceeds budget %d", tight.TokenUsage.EstimatedTokens, tight.TokenUsage.MaxTokens)
	}
}

// TestMergeMemoriesPreservesSessionSummaryOrder pins that re-merging memories
// keeps the memory block ahead of the session summaries, which were added by a
// separate merge and would otherwise be pushed behind it.
func TestMergeMemoriesPreservesSessionSummaryOrder(t *testing.T) {
	now := func() time.Time { return time.Unix(100, 0) }
	pack := MergeSessionSummaries(Pack{}, "Recent sessions (prior work):\n- a: did a", 0, now)
	pack = MergeMemories(pack, []MemoryNote{{Kind: "fact", Content: "a memory", Confidence: "confirmed", UpdatedAt: time.Unix(1, 0)}}, 0, now)

	var kinds []SectionKind
	for _, s := range pack.Sections {
		kinds = append(kinds, s.Kind)
	}
	if len(kinds) != 2 {
		t.Fatalf("sections = %v, want memory and session summaries", kinds)
	}
	if kinds[0] != SectionMemory {
		t.Fatalf("sections = %v, want memory (15) before session summaries (16)", kinds)
	}
	if kinds[1] != SectionSessionSummaries {
		t.Fatalf("sections = %v, want session summaries last", kinds)
	}

	// A second merge must be idempotent in ordering as well.
	pack = MergeMemories(pack, []MemoryNote{{Kind: "decision", Content: "another", Confidence: "confirmed", UpdatedAt: time.Unix(2, 0)}}, 0, now)
	kinds = kinds[:0]
	for _, s := range pack.Sections {
		kinds = append(kinds, s.Kind)
	}
	if len(kinds) != 2 || kinds[0] != SectionMemory || kinds[1] != SectionSessionSummaries {
		t.Fatalf("after re-merge sections = %v, want memory then session summaries", kinds)
	}
}
