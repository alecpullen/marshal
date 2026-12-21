package reflection

import (
	"strings"
	"testing"
)

func validEvidence() Evidence {
	return Evidence{
		Generation: "gen-1",
		FirstTurn:  "12",
		LastTurn:   "16",
		Turns: []TurnRef{
			{Ref: "12", User: "verify in isolation", Answer: "will do"},
			{Ref: "16", User: "run the package test", Answer: "passed"},
		},
	}
}

func TestValidateAcceptsCitedReply(t *testing.T) {
	reply := `{"lessons":[{"lesson":"verify in isolation","rationale":"user asked and test passed","turns":["12","16"]}],"possible_preferences":[{"preference":"prefer package tests first","rationale":"may apply to local changes","turns":["16"]}]}`
	lessons, prefs, err := Validate(reply, validEvidence(), true)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(lessons) != 1 || lessons[0].Lesson != "verify in isolation" || lessons[0].Rationale != "user asked and test passed" {
		t.Fatalf("lessons = %+v", lessons)
	}
	if len(lessons[0].Turns) != 2 || lessons[0].Turns[0] != "12" || lessons[0].Turns[1] != "16" {
		t.Fatalf("lesson citations = %+v, want [12 16]", lessons[0].Turns)
	}
	if len(prefs) != 1 || prefs[0].Preference != "prefer package tests first" || len(prefs[0].Turns) != 1 || prefs[0].Turns[0] != "16" {
		t.Fatalf("preferences = %+v", prefs)
	}
}

func TestValidateStripsWholeReplyCodeFence(t *testing.T) {
	reply := "```json\n{\"lessons\":[]}\n```"
	lessons, prefs, err := Validate(reply, validEvidence(), false)
	if err != nil {
		t.Fatalf("Validate fenced reply: %v", err)
	}
	if len(lessons) != 0 || len(prefs) != 0 {
		t.Fatalf("lessons=%+v prefs=%+v, want empty", lessons, prefs)
	}
}

func TestValidateRejectsUncitedCandidate(t *testing.T) {
	reply := `{"lessons":[{"lesson":"l","rationale":"r","turns":[]}]}`
	if _, _, err := Validate(reply, validEvidence(), false); err == nil {
		t.Fatal("Validate accepted an uncited lesson, want error")
	}
}

func TestValidateRejectsForeignCitation(t *testing.T) {
	reply := `{"lessons":[{"lesson":"l","rationale":"r","turns":["99"]}]}`
	if _, _, err := Validate(reply, validEvidence(), false); err == nil {
		t.Fatal("Validate accepted a foreign citation, want error")
	}
}

func TestValidateRejectsDuplicateCitations(t *testing.T) {
	reply := `{"lessons":[{"lesson":"l","rationale":"r","turns":["12","12"]}]}`
	if _, _, err := Validate(reply, validEvidence(), false); err == nil {
		t.Fatal("Validate accepted duplicate citations, want error")
	}
}

func TestValidateRejectsFourLessons(t *testing.T) {
	reply := `{"lessons":[` +
		`{"lesson":"a","rationale":"r","turns":["12"]},` +
		`{"lesson":"b","rationale":"r","turns":["12"]},` +
		`{"lesson":"c","rationale":"r","turns":["12"]},` +
		`{"lesson":"d","rationale":"r","turns":["12"]}]}`
	if _, _, err := Validate(reply, validEvidence(), false); err == nil {
		t.Fatal("Validate accepted four lessons, want error")
	}
}

func TestValidateRejectsMalformedJSON(t *testing.T) {
	for _, reply := range []string{
		`{"lessons":[`,
		`{"lessons":[]} trailing`,
		`[]`,
		`{"rationale":"missing lessons"}`,
	} {
		if _, _, err := Validate(reply, validEvidence(), false); err == nil {
			t.Fatalf("Validate accepted malformed reply %q, want error", reply)
		}
	}
}

func TestValidateRejectsNonJSONReply(t *testing.T) {
	reply := "Here is my review: check the package first."
	if _, _, err := Validate(reply, validEvidence(), false); err == nil {
		t.Fatal("Validate accepted a non-JSON reply, want error")
	}
}

func TestValidateRejectsReplyOverResponseBudget(t *testing.T) {
	reply := strings.Repeat(" ", MaxResponseBytes+1)
	if _, _, err := Validate(reply, validEvidence(), false); err == nil {
		t.Fatal("Validate accepted an oversized reply, want error")
	}
}

func TestValidateRejectsPreferenceWhenDisabled(t *testing.T) {
	reply := `{"lessons":[],"possible_preferences":[{"preference":"p","rationale":"r","turns":["12"]}]}`
	if _, _, err := Validate(reply, validEvidence(), false); err == nil {
		t.Fatal("Validate accepted a preference candidate while preference inference is disabled, want error")
	}
}

func TestValidateRejectsExcessPreferenceCandidates(t *testing.T) {
	reply := `{"lessons":[],"possible_preferences":[` +
		`{"preference":"p1","rationale":"r","turns":["12"]},` +
		`{"preference":"p2","rationale":"r","turns":["16"]}]}`
	if _, _, err := Validate(reply, validEvidence(), true); err == nil {
		t.Fatal("Validate accepted two preference candidates, want error")
	}
}
