package bridge

import (
	"strings"
	"testing"
)

// TestThePlanningPromptEndsWithTheRequest: what the person typed is the last
// thing a planning thread reads, after a blank line, so the plan is always
// about the request rather than about the prompt that asks for it.
func TestThePlanningPromptEndsWithTheRequest(t *testing.T) {
	const request = "Add a --json flag to the status command."
	got := planningPrompt(request)
	if !strings.HasSuffix(got, "\n\n"+request) {
		t.Fatalf("prompt does not end with a blank line and the request:\n%s", got)
	}
	if !strings.HasPrefix(got, "Plan the work below.") {
		t.Fatalf("prompt does not open by asking for a plan:\n%s", got)
	}
	// The sections are content, so their order and their words are pinned:
	// a plan is read by someone who sees only the plan and the repository.
	want := []string{
		"Do not change any files and do not run anything that\nchanges the repository.",
		"ask before\nyou write the plan.",
		"reply with the complete plan and nothing else.",
		"## Task 1: …",
		"name the files, what changes in them, the tests to add, and the command that\nshows it worked.",
		"If the user asks for changes to the plan, reply with the whole plan again, not\nwith the changes alone.",
		"The work:",
	}
	at := 0
	for _, section := range want {
		next := strings.Index(got[at:], section)
		if next < 0 {
			t.Fatalf("prompt is missing %q after byte %d:\n%s", section, at, got)
		}
		at += next + len(section)
	}
}
