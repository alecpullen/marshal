package skilldraft

import "testing"

func TestSeedsPutsTheTopicFirstAndDeduplicates(t *testing.T) {
	turns := []TurnCitation{
		{Ref: "T1", User: "read internal/skills/skill.go", Answer: "the Snapshot type lives there"},
	}
	seeds := Seeds("skill types", turns)
	if len(seeds) == 0 || seeds[0] != "skill types" {
		t.Fatalf("Seeds = %v, want the topic first", seeds)
	}
	seen := make(map[string]bool)
	for _, s := range seeds {
		if seen[s] {
			t.Errorf("duplicate seed %q in %v", s, seeds)
		}
		seen[s] = true
	}
	if len(seeds) > MaxSearches {
		t.Errorf("len(Seeds) = %d, want at most %d", len(seeds), MaxSearches)
	}

	// A token the topic already named appears once.
	dup := Seeds("internal/skills/skill.go", []TurnCitation{
		{Ref: "T1", User: "open internal/skills/skill.go"},
	})
	count := 0
	for _, s := range dup {
		if s == "internal/skills/skill.go" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("internal/skills/skill.go appeared %d times, want 1", count)
	}
}

func TestSeedsTakesTheNewestTurnsFirstAndCaps(t *testing.T) {
	turns := []TurnCitation{
		{Ref: "T1", User: "first internal/old.go", Answer: "ok"},
		{Ref: "T2", User: "newer internal/new.go", Answer: "ok"},
		{Ref: "T3", User: "one/a.go two/b.go three/c.go four/d.go", Answer: ""},
	}
	seeds := Seeds("", turns)
	if len(seeds) != MaxSearches {
		t.Fatalf("len(Seeds) = %d, want %d (capped): %v", len(seeds), MaxSearches, seeds)
	}
	if seeds[0] != "one/a.go" || seeds[1] != "two/b.go" || seeds[2] != "three/c.go" {
		t.Fatalf("Seeds = %v, want tokens from the newest turn capped at %d", seeds, MaxSearches)
	}

	newer := Seeds("", turns[:2])
	if len(newer) == 0 || newer[0] != "internal/new.go" {
		t.Fatalf("Seeds = %v, want the newest turn's path first", newer)
	}
}
