package reflection

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"marshal/internal/app/session"
)

func turnMessages(userID, answerID, parentID int64, user, answer string) []session.Message {
	return []session.Message{
		{ID: userID, ParentID: parentID, Role: session.RoleUser, Content: user, ContentType: session.ContentTypePlain},
		{ID: answerID, ParentID: userID, Role: session.RoleAssistant, Content: answer, ContentType: session.ContentTypeMarkdown, Final: true},
	}
}

func linearTurns(n int) []session.Message {
	var out []session.Message
	var parent int64
	for i := 1; i <= n; i++ {
		uID := int64(i*2 - 1)
		aID := int64(i * 2)
		out = append(out, turnMessages(uID, aID, parent,
			fmt.Sprintf("question %d", i), fmt.Sprintf("answer %d", i))...)
		parent = aID
	}
	return out
}

func serializedEvidenceSize(t *testing.T, ev Evidence) int {
	t.Helper()
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal evidence: %v", err)
	}
	return len(raw)
}

func TestSnapshotCapsAtEightTurns(t *testing.T) {
	ev := Snapshot(linearTurns(10), "gen-1", nil)
	if len(ev.Turns) != MaxTurns {
		t.Fatalf("turns = %d, want %d", len(ev.Turns), MaxTurns)
	}
	if ev.FirstTurn != "5" || ev.LastTurn != "19" {
		t.Fatalf("range = %q..%q, want 5..19", ev.FirstTurn, ev.LastTurn)
	}
	if ev.Turns[0].User != "question 3" {
		t.Fatalf("first selected turn = %+v, want question 3", ev.Turns[0])
	}
	if ev.Turns[len(ev.Turns)-1].Answer != "answer 10" {
		t.Fatalf("last selected turn = %+v, want answer 10", ev.Turns[len(ev.Turns)-1])
	}
	if ev.Clipped || ev.Omitted {
		t.Fatalf("Clipped=%v Omitted=%v, want false false for the turn-ceiling selection", ev.Clipped, ev.Omitted)
	}
}

func TestSnapshotClipsMultibyteTextOnRuneBoundary(t *testing.T) {
	older := turnMessages(1, 2, 0, "old question", "old answer")
	big := strings.Repeat("界", 4000)
	newer := turnMessages(3, 4, 2, "new question", big)
	prior := append(older, newer...)
	ev := Snapshot(prior, "gen-1", map[int64][]Outcome{
		4: {{Tool: "test.run", Summary: "go test ./... passed", Passed: true}},
	})
	if len(ev.Turns) != 1 {
		t.Fatalf("turns = %d, want 1 clipped turn", len(ev.Turns))
	}
	turn := ev.Turns[0]
	if !ev.Clipped || !ev.Omitted {
		t.Fatalf("Clipped=%v Omitted=%v, want true true", ev.Clipped, ev.Omitted)
	}
	if turn.Ref != "3" || turn.User != "new question" {
		t.Fatalf("clipped turn = %+v, want ref 3 with user preserved", turn)
	}
	if turn.Answer == "" || len(turn.Answer) >= len(big) {
		t.Fatalf("answer was not clipped: len=%d (original %d)", len(turn.Answer), len(big))
	}
	if !utf8.ValidString(turn.Answer) {
		t.Fatal("clipped answer is not valid UTF-8")
	}
	if len(turn.Outcomes) != 1 || turn.Outcomes[0].Tool != "test.run" || !turn.Outcomes[0].Passed {
		t.Fatalf("outcomes = %+v, want the recorded test outcome", turn.Outcomes)
	}
	if got := serializedEvidenceSize(t, ev); got > MaxEvidenceBytes {
		t.Fatalf("serialized evidence = %d bytes, want <= %d", got, MaxEvidenceBytes)
	}
	if ev.FirstTurn != "3" || ev.LastTurn != "3" {
		t.Fatalf("range = %q..%q, want 3..3", ev.FirstTurn, ev.LastTurn)
	}
}

func TestSnapshotReportsNewestFirstSelectionChronologically(t *testing.T) {
	ev := Snapshot(linearTurns(3), "gen-1", nil)
	if len(ev.Turns) != 3 {
		t.Fatalf("turns = %d, want 3", len(ev.Turns))
	}
	for i, want := range []string{"1", "3", "5"} {
		if ev.Turns[i].Ref != want {
			t.Fatalf("turns[%d].Ref = %q, want %q (chronological order)", i, ev.Turns[i].Ref, want)
		}
	}
	if ev.Turns[0].User != "question 1" || ev.Turns[2].User != "question 3" {
		t.Fatalf("turn order = %+v, want question 1 then question 3", ev.Turns)
	}
	if ev.FirstTurn != "1" || ev.LastTurn != "5" {
		t.Fatalf("range = %q..%q, want 1..5", ev.FirstTurn, ev.LastTurn)
	}
}

func TestSnapshotExcludesInterruptedAndSalvagedTurns(t *testing.T) {
	prior := []session.Message{
		{ID: 1, ParentID: 0, Role: session.RoleUser, Content: "q1", ContentType: session.ContentTypePlain},
		{ID: 2, ParentID: 1, Role: session.RoleAssistant, Content: "interrupted", ContentType: session.ContentTypeMarkdown},
		{ID: 3, ParentID: 2, Role: session.RoleUser, Content: "q2", ContentType: session.ContentTypePlain},
		{ID: 4, ParentID: 3, Role: session.RoleAssistant, Content: "salvaged", ContentType: session.ContentTypeMarkdown, Final: true, Salvaged: true},
		{ID: 5, ParentID: 4, Role: session.RoleUser, Content: "q3", ContentType: session.ContentTypePlain},
		{ID: 6, ParentID: 5, Role: session.RoleAssistant, Content: "good answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{ID: 7, ParentID: 6, Role: session.RoleUser, Content: "q4 without answer", ContentType: session.ContentTypePlain},
	}
	ev := Snapshot(prior, "gen-1", nil)
	if len(ev.Turns) != 1 {
		t.Fatalf("turns = %d, want 1 completed turn", len(ev.Turns))
	}
	if ev.Turns[0].Ref != "5" || ev.Turns[0].User != "q3" || ev.Turns[0].Answer != "good answer" {
		t.Fatalf("turn = %+v, want q3/good answer at ref 5", ev.Turns[0])
	}
	for _, want := range []string{"interrupted", "salvaged", "q4 without answer"} {
		for _, m := range ev.Turns {
			if strings.Contains(m.Answer, want) || strings.Contains(m.User, want) {
				t.Fatalf("evidence includes %q: %+v", want, ev.Turns)
			}
		}
	}
}

func TestSnapshotStopsAtCompactionBoundary(t *testing.T) {
	prior := []session.Message{
		{ID: 1, ParentID: 0, Role: session.RoleUser, Content: "old q", ContentType: session.ContentTypePlain},
		{ID: 2, ParentID: 1, Role: session.RoleAssistant, Content: "old answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{ID: 3, ParentID: 2, Role: session.RoleSystem, Content: "compacted summary", ContentType: session.ContentTypeCompaction},
		{ID: 4, ParentID: 3, Role: session.RoleUser, Content: "new q", ContentType: session.ContentTypePlain},
		{ID: 5, ParentID: 4, Role: session.RoleAssistant, Content: "new answer", ContentType: session.ContentTypeMarkdown, Final: true},
	}
	ev := Snapshot(prior, "gen-2", nil)
	if len(ev.Turns) != 1 {
		t.Fatalf("turns = %d, want 1 (new generation only)", len(ev.Turns))
	}
	if ev.Turns[0].Ref != "4" || ev.Turns[0].Answer != "new answer" {
		t.Fatalf("turn = %+v, want new generation turn only", ev.Turns[0])
	}
	if ev.Generation != "gen-2" {
		t.Fatalf("generation = %q, want gen-2", ev.Generation)
	}
}

func TestSnapshotExcludesOtherBranchMessages(t *testing.T) {
	// Root -> branch A (ids 3,4) and branch B (ids 5,6). The active leaf is
	// the last message (id 6), so only root and branch B are active.
	prior := []session.Message{
		{ID: 1, ParentID: 0, Role: session.RoleUser, Content: "root q", ContentType: session.ContentTypePlain},
		{ID: 2, ParentID: 1, Role: session.RoleAssistant, Content: "root answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{ID: 3, ParentID: 2, Role: session.RoleUser, Content: "branch A q", ContentType: session.ContentTypePlain},
		{ID: 4, ParentID: 3, Role: session.RoleAssistant, Content: "branch A answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{ID: 5, ParentID: 2, Role: session.RoleUser, Content: "branch B q", ContentType: session.ContentTypePlain},
		{ID: 6, ParentID: 5, Role: session.RoleAssistant, Content: "branch B answer", ContentType: session.ContentTypeMarkdown, Final: true},
	}
	ev := Snapshot(prior, "gen-1", nil)
	if len(ev.Turns) != 2 {
		t.Fatalf("turns = %d, want root and branch B", len(ev.Turns))
	}
	for _, turn := range ev.Turns {
		if strings.Contains(turn.User, "branch A") || strings.Contains(turn.Answer, "branch A") {
			t.Fatalf("other-branch turn selected: %+v", turn)
		}
	}
	if ev.Turns[0].Ref != "1" || ev.Turns[1].Ref != "5" {
		t.Fatalf("refs = %q,%q, want 1,5", ev.Turns[0].Ref, ev.Turns[1].Ref)
	}
}

func TestSnapshotNeverSelectsReflectionAsEvidence(t *testing.T) {
	prior := []session.Message{
		{ID: 1, ParentID: 0, Role: session.RoleUser, Content: "q1", ContentType: session.ContentTypePlain},
		{ID: 2, ParentID: 1, Role: session.RoleSystem, Content: "Reflection body", ContentType: session.ContentTypeReflection},
		{ID: 3, ParentID: 2, Role: session.RoleAssistant, Content: "answer 1", ContentType: session.ContentTypeMarkdown, Final: true},
		{ID: 4, ParentID: 3, Role: session.RoleSystem, Content: "second reflection", ContentType: session.ContentTypeReflection},
		{ID: 5, ParentID: 4, Role: session.RoleUser, Content: "q2", ContentType: session.ContentTypePlain},
		{ID: 6, ParentID: 5, Role: session.RoleAssistant, Content: "answer 2", ContentType: session.ContentTypeMarkdown, Final: true},
	}
	ev := Snapshot(prior, "gen-1", nil)
	if len(ev.Turns) != 2 {
		t.Fatalf("turns = %d, want 2", len(ev.Turns))
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, unwanted := range []string{"Reflection body", "second reflection"} {
		if strings.Contains(string(raw), unwanted) {
			t.Fatalf("reflection text %q selected as evidence: %s", unwanted, raw)
		}
	}
	if ev.Turns[0].Answer != "answer 1" || ev.Turns[1].Answer != "answer 2" {
		t.Fatalf("turns = %+v, want real answers", ev.Turns)
	}

	// A reflection never stands in for a missing final answer.
	only := []session.Message{
		{ID: 10, ParentID: 0, Role: session.RoleUser, Content: "q", ContentType: session.ContentTypePlain},
		{ID: 11, ParentID: 10, Role: session.RoleSystem, Content: "Reflection body", ContentType: session.ContentTypeReflection},
	}
	if ev := Snapshot(only, "gen-1", nil); len(ev.Turns) != 0 {
		t.Fatalf("turns = %+v, want none without a completed answer", ev.Turns)
	}
}

func TestSnapshotAttachesRecordedOutcomes(t *testing.T) {
	prior := turnMessages(10, 11, 0, "question", "answer")
	outcomes := map[int64][]Outcome{
		11: {{Tool: "test.run", Summary: "go test ./pkg", Passed: true}},
		99: {{Tool: "shell.run", Summary: "ignored", Passed: true}},
	}
	ev := Snapshot(prior, "gen-1", outcomes)
	if len(ev.Turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(ev.Turns))
	}
	turn := ev.Turns[0]
	if len(turn.Outcomes) != 1 || turn.Outcomes[0].Tool != "test.run" || !turn.Outcomes[0].Passed {
		t.Fatalf("outcomes = %+v, want the recorded test.run outcome", turn.Outcomes)
	}
	if turn.Ref != strconv.FormatInt(10, 10) {
		t.Fatalf("ref = %q, want 10", turn.Ref)
	}
}
