package reflection

import (
	"strings"
	"testing"

	"marshal/internal/app/session"
)

func TestRenderCandidatesAndAdvisory(t *testing.T) {
	ev := Evidence{Generation: "gen-1", FirstTurn: "12", LastTurn: "16"}
	lessons := []session.ReflectionLesson{
		{Lesson: "verify in isolation", Rationale: "user requested and test passed", Turns: []string{"12", "16"}},
	}
	prefs := []session.ReflectionPreference{
		{Preference: "prefer package tests first", Rationale: "may apply locally", Turns: []string{"16"}},
	}
	out := Render(ev, lessons, prefs)
	lines := strings.Split(out, "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %q, want 4 lines", lines)
	}
	if lines[0] != "Reflection · Turns 12–16" {
		t.Fatalf("heading = %q, want Reflection · Turns 12–16", lines[0])
	}
	if lines[1] != "Candidate: verify in isolation user requested and test passed [Turns 12, 16]" {
		t.Fatalf("candidate line = %q", lines[1])
	}
	if lines[2] != "Possible preference: prefer package tests first may apply locally [Turns 16]" {
		t.Fatalf("preference line = %q", lines[2])
	}
	if lines[3] != "Advisory only. No knowledge changed." {
		t.Fatalf("advisory line = %q", lines[3])
	}
}

func TestRenderSingleTurnAndNoCandidates(t *testing.T) {
	ev := Evidence{Generation: "gen-1", FirstTurn: "5", LastTurn: "5"}
	out := Render(ev, nil, nil)
	lines := strings.Split(out, "\n")
	if lines[0] != "Reflection · Turn 5" {
		t.Fatalf("heading = %q, want Reflection · Turn 5", lines[0])
	}
	if lines[1] != "No project lessons or preference candidates found" {
		t.Fatalf("no-candidate line = %q", lines[1])
	}
	if lines[len(lines)-1] != "Advisory only. No knowledge changed." {
		t.Fatalf("advisory line = %q", lines[len(lines)-1])
	}

	// A preference-only result is not the no-candidate case.
	prefs := []session.ReflectionPreference{{Preference: "p", Rationale: "r", Turns: []string{"5"}}}
	only := Render(ev, nil, prefs)
	if strings.Contains(only, "No project lessons or preference candidates found") {
		t.Fatalf("preference-only render includes no-candidate sentence: %q", only)
	}
}

func TestRenderClippingNotice(t *testing.T) {
	ev := Evidence{Generation: "gen-1", FirstTurn: "5", LastTurn: "5", Clipped: true, Omitted: true}
	out := Render(ev, nil, nil)
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[1], "clipped") || !strings.Contains(lines[1], "omitted") {
		t.Fatalf("clipping notice = %q, want both clipped and omitted", lines[1])
	}
	if lines[len(lines)-1] != "Advisory only. No knowledge changed." {
		t.Fatalf("advisory line = %q", lines[len(lines)-1])
	}
}
