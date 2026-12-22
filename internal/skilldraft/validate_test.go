package skilldraft

import (
	"encoding/json"
	"strings"
	"testing"
)

const validSkillMarkdown = "+++\nname = \"fix-build\"\ndescription = \"Fix a broken build\"\n+++\n\n# Fix build\n\nBody.\n"

// baseDraftEvidence is the supplied evidence the validation cases cite.
func baseDraftEvidence() Evidence {
	return Evidence{
		Generation: "g1",
		FirstTurn:  "T1",
		LastTurn:   "T1",
		Turns:      []TurnCitation{{Ref: "T1", User: "the build failed", Answer: "fixed internal/build.go"}},
		Files: []FileCitation{{
			Path: "internal/build.go", StartLine: 1, EndLine: 3, Text: "a\nb\nc\n", Hash: "hash-1",
		}},
		Targets: []Target{{
			Ref: "skill-1", Name: "fix-build", Scope: "project", Source: "fix-build.md",
			Path: "/tmp/fix-build.md",
			Body: "+++\nname = \"fix-build\"\ndescription = \"Fix a broken build\"\n+++\n\nOld body.\n",
		}},
	}
}

func newProposal(extra map[string]any) map[string]any {
	p := map[string]any{
		"kind":        "new",
		"type":        "troubleshooting",
		"purpose":     "Fix a broken build",
		"rationale":   "T1 showed the build failing",
		"turns":       []string{"T1"},
		"name":        "fix-build",
		"description": "Fix a broken build",
		"markdown":    validSkillMarkdown,
	}
	for k, v := range extra {
		if v == nil {
			delete(p, k)
			continue
		}
		p[k] = v
	}
	return p
}

func proposalReply(proposals ...any) string {
	b, err := json.Marshal(map[string]any{"drafts": proposals})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestValidateAcceptsAValidNewDraftAndARefinement(t *testing.T) {
	ev := baseDraftEvidence()
	diff := "--- a/fix-build.md\n+++ b/fix-build.md\n@@ -6 +6,2 @@\n Old body.\n+Added guidance.\n"
	refinement := newProposal(map[string]any{
		"kind": "refinement", "target": "skill-1", "diff": diff,
		"name": nil, "description": nil, "markdown": nil,
	})
	reply := proposalReply(newProposal(nil), refinement)
	drafts, rejections, err := Validate(reply, ev)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(rejections) != 0 {
		t.Fatalf("Rejections = %+v, want none", rejections)
	}
	if len(drafts) != 2 {
		t.Fatalf("len(Drafts) = %d, want 2", len(drafts))
	}
	if drafts[0].Kind != "new" || drafts[0].Name != "fix-build" || drafts[0].Markdown != validSkillMarkdown {
		t.Errorf("new draft = %+v", drafts[0])
	}
	if drafts[0].Type != "troubleshooting" {
		t.Errorf("new draft type = %q, want troubleshooting", drafts[0].Type)
	}
	if len(drafts[0].Turns) != 1 || drafts[0].Turns[0] != "T1" {
		t.Errorf("new draft turns = %v, want [T1]", drafts[0].Turns)
	}
	if drafts[1].Kind != "refinement" || drafts[1].Target != "skill-1" || drafts[1].Diff != diff {
		t.Errorf("refinement draft = %+v", drafts[1])
	}
}

func TestValidateRejectsEachInvalidProposalIndependently(t *testing.T) {
	ev := baseDraftEvidence()
	bad := []struct {
		name string
		p    map[string]any
	}{
		{"uncited", newProposal(map[string]any{"turns": nil, "files": nil})},
		{"foreign turn", newProposal(map[string]any{"turns": []string{"T9"}})},
		{"foreign file", newProposal(map[string]any{"files": []string{"other.go"}})},
	}
	for _, c := range bad {
		reply := proposalReply(c.p, newProposal(nil))
		drafts, rejections, err := Validate(reply, ev)
		if err != nil {
			t.Fatalf("%s: Validate = %v, want a per-proposal rejection", c.name, err)
		}
		if len(drafts) != 1 || drafts[0].Name != "fix-build" {
			t.Errorf("%s: valid draft was discarded: %+v", c.name, drafts)
		}
		if len(rejections) != 1 || rejections[0].Index != 0 {
			t.Errorf("%s: Rejections = %+v, want index 0", c.name, rejections)
		}
	}
}

func TestValidateRejectsARefinementWithUnknownTargetOrBadDiff(t *testing.T) {
	ev := baseDraftEvidence()
	for name, p := range map[string]map[string]any{
		"unknown target": newProposal(map[string]any{
			"kind": "refinement", "target": "skill-9", "diff": "@@ -6 +6,2 @@\n Old body.\n+Added.\n",
			"name": nil, "description": nil, "markdown": nil,
		}),
		"bad diff": newProposal(map[string]any{
			"kind": "refinement", "target": "skill-1", "diff": "@@ -6 +6,2 @@\n Nonexistent.\n+Added.\n",
			"name": nil, "description": nil, "markdown": nil,
		}),
	} {
		drafts, rejections, err := Validate(proposalReply(p), ev)
		if err != nil {
			t.Fatalf("%s: Validate = %v, want a per-proposal rejection", name, err)
		}
		if len(drafts) != 0 {
			msg := ""
			if len(rejections) > 0 {
				msg = rejections[0].Reason
			}
			t.Errorf("%s: got %d drafts (%q), want it rejected", name, len(drafts), msg)
		}
		if len(rejections) != 1 || rejections[0].Index != 0 {
			t.Errorf("%s: Rejections = %+v, want index 0", name, rejections)
		}
	}
}

func TestValidateIsOneErrorOnWholesaleFailure(t *testing.T) {
	ev := baseDraftEvidence()
	four := proposalReply(newProposal(nil), newProposal(nil), newProposal(nil), newProposal(nil))
	cases := map[string]string{
		"four proposals":  four,
		"malformed JSON":  `{"drafts":[`,
		"non-JSON reply":  "Here is a skill I thought of.",
		"oversized reply": strings.Repeat("x", MaxResponseBytes+1),
	}
	for name, reply := range cases {
		drafts, rejections, err := Validate(reply, ev)
		if err == nil {
			t.Errorf("%s: Validate = nil error, want one error", name)
		}
		if len(drafts) != 0 || len(rejections) != 0 {
			t.Errorf("%s: Validate yielded drafts %+v rejections %+v, want none", name, drafts, rejections)
		}
	}
}
