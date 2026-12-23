package agentskill

import (
	"os"
	"strings"
	"testing"
)

const (
	writingPlansPath = "../skills/builtin/marshal-writing-plans.md"
	sharedHeading    = "## How much code to write"
	sharedEnd        = "This is the difference from"
)

// writingPlanReplacements maps Marshal's own tool names in
// marshal-writing-plans.md to wording an outside agent can follow.
var writingPlanReplacements = []struct{ from, to string }{
	{
		from: "via `symbols` (find / definition / hover) or `repo.search` ",
		to:   "by searching the code ",
	},
}

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func writingPlansSection(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(writingPlansPath)
	if err != nil {
		t.Fatalf("reading %s: %v", writingPlansPath, err)
	}
	text := string(data)
	start := strings.Index(text, sharedHeading)
	if start < 0 {
		t.Fatalf("%s has no %q section", writingPlansPath, sharedHeading)
	}
	rest := text[start:]
	end := strings.Index(rest, sharedEnd)
	if end < 0 {
		t.Fatalf("%s: no paragraph starting %q after %q", writingPlansPath, sharedEnd, sharedHeading)
	}
	return rest[:end]
}

func TestPlanRulesMatchWritingPlans(t *testing.T) {
	shared := normalizeSpace(writingPlansSection(t))
	for _, r := range writingPlanReplacements {
		if !strings.Contains(shared, r.from) {
			t.Errorf("replacement row %q is missing from %s; update writingPlanReplacements", r.from, writingPlansPath)
			continue
		}
		shared = strings.ReplaceAll(shared, r.from, r.to)
	}

	plan := normalizeSpace(string(Files()["plan.md"]))
	if !strings.Contains(plan, shared) {
		t.Fatalf("internal/agentskill/bundle/plan.md does not contain the %q section of %s; copy the section again",
			sharedHeading, writingPlansPath)
	}
}
