package db

import (
	"context"
	"testing"
	"time"
)

func commitForTest(t *testing.T, d *DB, sessionID string, projectID int64, queue ...SuggestionQueue) (int64, []QueueOutcome) {
	t.Helper()
	now := time.Unix(2000, 0).UTC()
	reflectionID, outcomes, err := d.SaveReflectionCommit(ReflectionCommit{
		SessionID:      sessionID,
		Content:        "Reflection body",
		CreatedAt:      now,
		ParentID:       0,
		ReflectionJSON: `{"generation":"gen-1"}`,
		ProjectID:      projectID,
		Queue:          queue,
	})
	if err != nil {
		t.Fatalf("SaveReflectionCommit: %v", err)
	}
	return reflectionID, outcomes
}

func TestSaveReflectionCommitWritesRowTipAndSuggestions(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(2000, 0).UTC()
	if err := d.CreateSession("sess-commit", a, "reflect", now); err != nil {
		t.Fatal(err)
	}
	reflectionID, outcomes := commitForTest(t, d, "sess-commit", a,
		suggestionQueue("check the package first", 0, "Turns 1"),
		suggestionQueue("run the tests twice", 0, "Turns 2"),
	)
	if reflectionID == 0 {
		t.Fatal("reflection row id = 0, want a persisted row")
	}
	if len(outcomes) != 2 || outcomes[0].Action != QueueQueued || outcomes[1].Action != QueueQueued {
		t.Fatalf("outcomes = %+v, want two queued", outcomes)
	}
	msgs, err := d.GetMessages("sess-commit")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ContentType != "reflection" {
		t.Fatalf("messages = %+v, want one reflection row", msgs)
	}
	tip, err := d.GetLeafMessageID("sess-commit")
	if err != nil {
		t.Fatal(err)
	}
	if tip != reflectionID {
		t.Fatalf("branch tip = %d, want %d", tip, reflectionID)
	}
	rows := listForTest(t, d, a)
	if len(rows) != 2 {
		t.Fatalf("suggestions = %d, want 2", len(rows))
	}
	for _, s := range rows {
		if s.State != SuggestionStatePending {
			t.Fatalf("suggestion state = %q, want pending", s.State)
		}
		if len(s.Sources) != 1 || s.Sources[0].ReflectionID != reflectionID {
			t.Fatalf("source = %+v, want the reflection row id %d", s.Sources, reflectionID)
		}
	}
}

func TestReflectionCommitRoundTripsCitationIdentity(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(2000, 0).UTC()
	if err := d.CreateSession("sess-cite", a, "reflect", now); err != nil {
		t.Fatal(err)
	}
	q := suggestionQueue("check the package first", 0, "Turns 1", "Turns 2")
	q.Source.MessageIDs = map[string]int64{"Turns 1": 42}
	_, outcomes := commitForTest(t, d, "sess-cite", a, q)
	if len(outcomes) != 1 || outcomes[0].Action != QueueQueued {
		t.Fatalf("outcomes = %+v, want one queued", outcomes)
	}
	rows := listForTest(t, d, a)
	if len(rows) != 1 || len(rows[0].Sources) != 1 {
		t.Fatalf("rows = %+v, want one source", rows)
	}
	got := rows[0].Sources[0].MessageIDs
	if len(got) != 1 || got["Turns 1"] != 42 {
		t.Fatalf("message ids = %+v, want Turns 1 -> 42", got)
	}

	// A legacy source JSON without a messageIds map still parses, leaving no
	// durable proof.
	legacy := `[{"reflectionId":7,"sessionId":"sess-cite","generation":"gen-1","rationale":"old","turns":["Turns 1"]}]`
	if _, err := d.SQLDB().Exec(`UPDATE project_suggestions SET sources_json = ? WHERE id = ?`, legacy, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	rows = listForTest(t, d, a)
	if len(rows) != 1 || len(rows[0].Sources) != 1 {
		t.Fatalf("legacy rows = %+v, want one source", rows)
	}
	if len(rows[0].Sources[0].MessageIDs) != 0 {
		t.Fatalf("legacy message ids = %+v, want none", rows[0].Sources[0].MessageIDs)
	}
	if len(rows[0].Sources[0].Turns) != 1 || rows[0].Sources[0].Turns[0] != "Turns 1" {
		t.Fatalf("legacy turns = %+v, want the cited turn", rows[0].Sources[0].Turns)
	}
}

func TestSaveReflectionCommitRollsBackEverythingOnSuggestionFailure(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(2000, 0).UTC()
	if err := d.CreateSession("sess-rollback", a, "reflect", now); err != nil {
		t.Fatal(err)
	}
	bad := suggestionQueue("a valid lesson", 0, "Turns 1")
	bad.Kind = "nonsense"
	if _, _, err := d.SaveReflectionCommit(ReflectionCommit{
		SessionID:      "sess-rollback",
		Content:        "Reflection body",
		CreatedAt:      now,
		ProjectID:      a,
		ReflectionJSON: `{}`,
		Queue:          []SuggestionQueue{bad},
	}); err == nil {
		t.Fatal("SaveReflectionCommit succeeded with an invalid kind, want an error")
	}
	msgs, err := d.GetMessages("sess-rollback")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 0 {
		t.Fatalf("messages = %+v, want none after a rollback", msgs)
	}
	tip, err := d.GetLeafMessageID("sess-rollback")
	if err != nil {
		t.Fatal(err)
	}
	if tip != 0 {
		t.Fatalf("branch tip = %d, want unchanged 0", tip)
	}
	if rows := listForTest(t, d, a); len(rows) != 0 {
		t.Fatalf("suggestions = %+v, want none after a rollback", rows)
	}
}

func TestSaveReflectionCommitReportsCoveredWithoutARow(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(2000, 0).UTC()
	if err := d.CreateSession("sess-covered", a, "reflect", now); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveMemory(a, "fact", "check the package first", "", now); err != nil {
		t.Fatal(err)
	}
	if err := d.SetMemoryConfidence(memoryIDOf(t, d, a, "check the package first"), MemoryConfidenceConfirmed, now); err != nil {
		t.Fatal(err)
	}
	_, outcomes := commitForTest(t, d, "sess-covered", a,
		suggestionQueue("Check the Package First", 0, "Turns 1"),
		suggestionQueue("run the tests twice", 0, "Turns 2"),
	)
	if len(outcomes) != 2 || outcomes[0].Action != QueueCovered || outcomes[1].Action != QueueQueued {
		t.Fatalf("outcomes = %+v, want covered then queued", outcomes)
	}
	rows := listForTest(t, d, a)
	if len(rows) != 1 || rows[0].Lesson != "run the tests twice" {
		t.Fatalf("suggestions = %+v, want only the new lesson", rows)
	}
}

func TestSuggestionSummaryCountsEveryOutcome(t *testing.T) {
	if got := SuggestionSummary(nil); got != "" {
		t.Fatalf("empty summary = %q, want empty", got)
	}
	got := SuggestionSummary([]QueueOutcome{
		{Lesson: "a", Action: QueueQueued},
		{Lesson: "b", Action: QueueMerged},
		{Lesson: "c", Action: QueueMerged},
		{Lesson: "d", Action: QueueCovered},
		{Lesson: "e", Action: QueueReviewed},
	})
	want := "queued 1 new, merged 2, already covered 1, already reviewed 1"
	if got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}

// sanity: QueueSuggestion on its own transaction still applies the same rules.
func TestQueueSuggestionAloneMatchesTheCommitRules(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(2000, 0).UTC()
	outcome := queueForTest(t, d, a, "", suggestionQueue("standalone lesson", 9, "Turns 1"), now)
	if outcome.Action != QueueQueued {
		t.Fatalf("outcome = %+v, want queued", outcome)
	}
	if rows := listForTest(t, d, a); len(rows) != 1 || rows[0].Sources[0].ReflectionID != 9 {
		t.Fatalf("rows = %+v, want one with the source's own Reflection id", rows)
	}
	_ = context.Background()
}
