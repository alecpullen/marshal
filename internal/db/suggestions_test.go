package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func suggestionQueue(lesson string, reflectionID int64, turns ...string) SuggestionQueue {
	return SuggestionQueue{
		Lesson: lesson,
		Kind:   "fact",
		Source: SuggestionSource{
			ReflectionID: reflectionID,
			SessionID:    "sess-1",
			Generation:   "gen-1",
			Rationale:    "because the test passed",
			Turns:        turns,
		},
	}
}

func queueForTest(t *testing.T, d *DB, projectID int64, workspace string, q SuggestionQueue, now time.Time) QueueOutcome {
	t.Helper()
	outcome, err := d.QueueSuggestion(context.Background(), projectID, workspace, q, now)
	if err != nil {
		t.Fatalf("QueueSuggestion: %v", err)
	}
	return outcome
}

func listForTest(t *testing.T, d *DB, projectID int64) []Suggestion {
	t.Helper()
	rows, err := d.ListSuggestions(context.Background(), projectID)
	if err != nil {
		t.Fatalf("ListSuggestions: %v", err)
	}
	return rows
}

func TestQueueSuggestionInsertsOnePendingRow(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	outcome := queueForTest(t, d, a, "", suggestionQueue("check the package first", 7, "Turns 1"), now)
	if outcome.Action != QueueQueued || outcome.SuggestionID == 0 {
		t.Fatalf("outcome = %+v, want queued with an id", outcome)
	}
	rows := listForTest(t, d, a)
	if len(rows) != 1 {
		t.Fatalf("suggestions = %d, want 1", len(rows))
	}
	s := rows[0]
	if s.OriginalLesson != "check the package first" || s.Lesson != "check the package first" {
		t.Fatalf("lesson = %q / %q", s.OriginalLesson, s.Lesson)
	}
	if s.Kind != "fact" || s.State != SuggestionStatePending || s.Revision != 1 {
		t.Fatalf("kind/state/revision = %q/%q/%d", s.Kind, s.State, s.Revision)
	}
	if s.MemoryID != 0 {
		t.Fatalf("memory_id = %d, want 0", s.MemoryID)
	}
	if len(s.Sources) != 1 || s.Sources[0].ReflectionID != 7 || s.Sources[0].SessionID != "sess-1" {
		t.Fatalf("sources = %+v", s.Sources)
	}
	if s.ResolvedAt != nil {
		t.Fatalf("resolved_at = %v, want nil", s.ResolvedAt)
	}
}

func TestQueueSuggestionMergesPendingSourceWithoutOverwritingEdits(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	first := queueForTest(t, d, a, "", suggestionQueue("check the package first", 7, "Turns 1"), now)
	edited, err := d.EditSuggestion(context.Background(), a, first.SuggestionID, 1, "reviewed wording", "architecture", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("EditSuggestion: %v", err)
	}
	second := queueForTest(t, d, a, "", suggestionQueue("Check the package  first", 8, "Turns 1"), now.Add(2*time.Minute))
	if second.Action != QueueMerged || second.SuggestionID != first.SuggestionID {
		t.Fatalf("outcome = %+v, want merged into %d", second, first.SuggestionID)
	}
	rows := listForTest(t, d, a)
	if len(rows) != 1 {
		t.Fatalf("suggestions = %d, want 1", len(rows))
	}
	s := rows[0]
	if s.Lesson != "reviewed wording" || s.Kind != "architecture" {
		t.Fatalf("edits overwritten: lesson %q kind %q", s.Lesson, s.Kind)
	}
	if s.Revision != edited.Revision {
		t.Fatalf("revision = %d, want %d", s.Revision, edited.Revision)
	}
	if len(s.Sources) != 2 || s.Sources[1].ReflectionID != 8 {
		t.Fatalf("sources = %+v, want two with the second Reflection id", s.Sources)
	}
}

func TestQueueSuggestionKeepsResolvedSuggestionResolved(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	first := queueForTest(t, d, a, "", suggestionQueue("check the package first", 7, "Turns 1"), now)
	if _, err := d.DismissSuggestion(context.Background(), a, first.SuggestionID, 1, now.Add(time.Minute)); err != nil {
		t.Fatalf("DismissSuggestion: %v", err)
	}
	second := queueForTest(t, d, a, "", suggestionQueue("check the package first", 8, "Turns 1"), now.Add(2*time.Minute))
	if second.Action != QueueReviewed || second.SuggestionID != first.SuggestionID {
		t.Fatalf("outcome = %+v, want reviewed on %d", second, first.SuggestionID)
	}
	rows := listForTest(t, d, a)
	if len(rows) != 1 || rows[0].State != SuggestionStateDismissed {
		t.Fatalf("rows = %+v, want one dismissed", rows)
	}
	if len(rows[0].Sources) != 2 {
		t.Fatalf("sources = %+v, want two", rows[0].Sources)
	}
}

func TestQueueSuggestionSuppressesWhenAnActiveMemoryCoversIt(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	t.Run("confirmed project row", func(t *testing.T) {
		d := openMemDB(t)
		a, _ := twoProjects(t, d)
		if err := d.SaveMemory(a, "fact", "check the package first", "", now); err != nil {
			t.Fatal(err)
		}
		if err := d.SetMemoryConfidence(memoryIDOf(t, d, a, "check the package first"), MemoryConfidenceConfirmed, now); err != nil {
			t.Fatal(err)
		}
		outcome := queueForTest(t, d, a, "", suggestionQueue("Check the Package First", 7, "Turns 1"), now)
		if outcome.Action != QueueCovered || outcome.SuggestionID != 0 {
			t.Fatalf("outcome = %+v, want covered", outcome)
		}
		if rows := listForTest(t, d, a); len(rows) != 0 {
			t.Fatalf("suggestions = %+v, want none", rows)
		}
	})
	t.Run("global row", func(t *testing.T) {
		d := openMemDB(t)
		a, b := twoProjects(t, d)
		if err := d.SaveMemory(b, "fact", "check the package first", "", now); err != nil {
			t.Fatal(err)
		}
		id := memoryIDOf(t, d, b, "check the package first")
		if err := d.SetMemoryConfidence(id, MemoryConfidenceConfirmed, now); err != nil {
			t.Fatal(err)
		}
		if err := d.PromoteMemory(id, MemoryScopeGlobal, "", now); err != nil {
			t.Fatal(err)
		}
		outcome := queueForTest(t, d, a, "", suggestionQueue("check the package first", 7, "Turns 1"), now)
		if outcome.Action != QueueCovered {
			t.Fatalf("outcome = %+v, want covered", outcome)
		}
	})
	t.Run("workspace row for the passed workspace", func(t *testing.T) {
		d := openMemDB(t)
		a, b := twoProjects(t, d)
		if err := d.SaveMemory(b, "fact", "check the package first", "", now); err != nil {
			t.Fatal(err)
		}
		id := memoryIDOf(t, d, b, "check the package first")
		if err := d.SetMemoryConfidence(id, MemoryConfidenceConfirmed, now); err != nil {
			t.Fatal(err)
		}
		if err := d.PromoteMemory(id, MemoryScopeWorkspace, "ws-a", now); err != nil {
			t.Fatal(err)
		}
		if outcome := queueForTest(t, d, a, "ws-a", suggestionQueue("check the package first", 7, "Turns 1"), now); outcome.Action != QueueCovered {
			t.Fatalf("same workspace outcome = %+v, want covered", outcome)
		}
		if outcome := queueForTest(t, d, a, "ws-other", suggestionQueue("check the package first", 8, "Turns 1"), now); outcome.Action != QueueQueued {
			t.Fatalf("other workspace outcome = %+v, want queued", outcome)
		}
	})
}

func memoryIDOf(t *testing.T, d *DB, projectID int64, content string) int64 {
	t.Helper()
	rows, err := d.GetMemories(projectID)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	for _, m := range rows {
		if MemoryContentHash(m.Content) == MemoryContentHash(content) {
			return m.ID
		}
	}
	t.Fatalf("no memory with content %q in project %d", content, projectID)
	return 0
}

func TestQueueSuggestionStaysPendingOverATentativeProjectMemory(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	for _, confidence := range []string{MemoryConfidenceTentative, MemoryConfidenceStale} {
		t.Run(confidence, func(t *testing.T) {
			d := openMemDB(t)
			a, _ := twoProjects(t, d)
			if err := d.SaveMemory(a, "fact", "check the package first", "", now); err != nil {
				t.Fatal(err)
			}
			id := memoryIDOf(t, d, a, "check the package first")
			if err := d.SetMemoryConfidence(id, confidence, now); err != nil {
				t.Fatal(err)
			}
			outcome := queueForTest(t, d, a, "", suggestionQueue("check the package first", 7, "Turns 1"), now)
			if outcome.Action != QueueQueued {
				t.Fatalf("outcome = %+v, want queued over a %s row", outcome, confidence)
			}
			if rows := listForTest(t, d, a); len(rows) != 1 || rows[0].State != SuggestionStatePending {
				t.Fatalf("suggestions = %+v, want one pending", rows)
			}
		})
	}
}

func TestQueueSuggestionKeepsSimilarLessonsDistinct(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	first := queueForTest(t, d, a, "", suggestionQueue("check the package first", 7, "Turns 1"), now)
	second := queueForTest(t, d, a, "", suggestionQueue("check the module first", 8, "Turns 1"), now)
	third := queueForTest(t, d, a, "", suggestionQueue("check the package first.", 9, "Turns 1"), now)
	if second.Action != QueueQueued || third.Action != QueueQueued {
		t.Fatalf("outcomes = %+v / %+v, want distinct rows", second, third)
	}
	rows := listForTest(t, d, a)
	if len(rows) != 3 || rows[0].ID != third.SuggestionID || rows[1].ID != second.SuggestionID || rows[2].ID != first.SuggestionID {
		t.Fatalf("rows = %+v, want three newest first", rows)
	}
}

func TestSuggestionsAreScopedToTheOwningProject(t *testing.T) {
	d := openMemDB(t)
	a, b := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	mine := queueForTest(t, d, a, "", suggestionQueue("only in a", 7, "Turns 1"), now)
	queueForTest(t, d, b, "", suggestionQueue("only in b", 8, "Turns 1"), now)
	rows := listForTest(t, d, a)
	if len(rows) != 1 || rows[0].ID != mine.SuggestionID {
		t.Fatalf("project a rows = %+v, want only its own", rows)
	}
	if _, err := d.GetSuggestion(context.Background(), b, mine.SuggestionID); !errors.Is(err, ErrSuggestionNotFound) {
		t.Fatalf("cross-project GetSuggestion = %v, want ErrSuggestionNotFound", err)
	}
}

func TestEditSuggestionRejectsAStaleRevisionAndKeepsTheRow(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	queued := queueForTest(t, d, a, "", suggestionQueue("first wording", 7, "Turns 1"), now)
	edited, err := d.EditSuggestion(context.Background(), a, queued.SuggestionID, 1, "second wording", "decision", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("EditSuggestion: %v", err)
	}
	if edited.Revision != 2 || edited.Lesson != "second wording" || edited.Kind != "decision" {
		t.Fatalf("edited = %+v", edited)
	}
	if _, err := d.EditSuggestion(context.Background(), a, queued.SuggestionID, 1, "stale wording", "fact", now.Add(2*time.Minute)); !errors.Is(err, ErrSuggestionStale) {
		t.Fatalf("stale edit = %v, want ErrSuggestionStale", err)
	}
	row, err := d.GetSuggestion(context.Background(), a, queued.SuggestionID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Lesson != "second wording" || row.Kind != "decision" || row.Revision != 2 {
		t.Fatalf("row changed after a stale edit: %+v", row)
	}
}

func TestEditSuggestionRefusesAnEmptyLessonAndAnUnknownKind(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	queued := queueForTest(t, d, a, "", suggestionQueue("first wording", 7, "Turns 1"), now)
	if _, err := d.EditSuggestion(context.Background(), a, queued.SuggestionID, 1, "   ", "fact", now.Add(time.Minute)); !errors.Is(err, ErrSuggestionLesson) {
		t.Fatalf("empty lesson edit = %v, want ErrSuggestionLesson", err)
	}
	if _, err := d.EditSuggestion(context.Background(), a, queued.SuggestionID, 1, "ok wording", "nonsense", now.Add(time.Minute)); !errors.Is(err, ErrSuggestionKind) {
		t.Fatalf("unknown kind edit = %v, want ErrSuggestionKind", err)
	}
	row, err := d.GetSuggestion(context.Background(), a, queued.SuggestionID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Lesson != "first wording" || row.Kind != "fact" || row.Revision != 1 {
		t.Fatalf("row changed after a refused edit: %+v", row)
	}
}

func TestEditSuggestionKeepsOriginalLessonAndSources(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	queued := queueForTest(t, d, a, "", suggestionQueue("first wording", 7, "Turns 1"), now)
	before, err := d.GetSuggestion(context.Background(), a, queued.SuggestionID)
	if err != nil {
		t.Fatal(err)
	}
	after, err := d.EditSuggestion(context.Background(), a, queued.SuggestionID, 1, "edited wording", "architecture", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("EditSuggestion: %v", err)
	}
	if after.OriginalLesson != before.OriginalLesson || after.OriginalHash != before.OriginalHash {
		t.Fatalf("original changed: %+v -> %+v", before, after)
	}
	if len(after.Sources) != len(before.Sources) {
		t.Fatalf("sources changed: %+v -> %+v", before.Sources, after.Sources)
	}
	for i := range after.Sources {
		if after.Sources[i].ReflectionID != before.Sources[i].ReflectionID ||
			after.Sources[i].Rationale != before.Sources[i].Rationale ||
			after.Sources[i].SessionID != before.Sources[i].SessionID ||
			len(after.Sources[i].Turns) != len(before.Sources[i].Turns) {
			t.Fatalf("source %d changed: %+v -> %+v", i, before.Sources[i], after.Sources[i])
		}
	}
	if !after.CreatedAt.Equal(before.CreatedAt) {
		t.Fatalf("created_at changed: %v -> %v", before.CreatedAt, after.CreatedAt)
	}
}

func TestDismissSuggestionResolvesPendingAndRefusesAResolvedRow(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	queued := queueForTest(t, d, a, "", suggestionQueue("first wording", 7, "Turns 1"), now)
	dismissed, err := d.DismissSuggestion(context.Background(), a, queued.SuggestionID, 1, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("DismissSuggestion: %v", err)
	}
	if dismissed.State != SuggestionStateDismissed || dismissed.ResolvedAt == nil || dismissed.Revision != 2 {
		t.Fatalf("dismissed = %+v", dismissed)
	}
	if _, err := d.DismissSuggestion(context.Background(), a, queued.SuggestionID, dismissed.Revision, now.Add(2*time.Minute)); !errors.Is(err, ErrSuggestionState) {
		t.Fatalf("second dismiss = %v, want ErrSuggestionState", err)
	}
	if _, err := d.DismissSuggestion(context.Background(), a, queued.SuggestionID, 1, now.Add(2*time.Minute)); !errors.Is(err, ErrSuggestionStale) {
		t.Fatalf("stale dismiss = %v, want ErrSuggestionStale", err)
	}
}

func TestReviewedLessonIsScopedToTheProject(t *testing.T) {
	d := openMemDB(t)
	a, b := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	queued := queueForTest(t, d, a, "", suggestionQueue("first wording", 7, "Turns 1"), now)
	if _, err := d.EditSuggestion(context.Background(), a, queued.SuggestionID, 1, "reviewed wording", "fact", now.Add(time.Minute)); err != nil {
		t.Fatalf("EditSuggestion: %v", err)
	}
	lesson, err := d.ReviewedLesson(context.Background(), a, queued.SuggestionID)
	if err != nil {
		t.Fatalf("ReviewedLesson: %v", err)
	}
	if lesson != "reviewed wording" {
		t.Fatalf("lesson = %q, want the reviewed wording", lesson)
	}
	if _, err := d.ReviewedLesson(context.Background(), b, queued.SuggestionID); !errors.Is(err, ErrSuggestionNotFound) {
		t.Fatalf("cross-project ReviewedLesson = %v, want ErrSuggestionNotFound", err)
	}
}

func TestGenerationTurnExistsReadsArchivedTurns(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(1000, 0).UTC()
	if err := d.CreateSession("sess-arch", a, "arch", now); err != nil {
		t.Fatal(err)
	}
	if err := d.BeginGeneration(Generation{ID: "gen-a", SessionID: "sess-arch", Seq: 1, StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := d.BeginGeneration(Generation{ID: "gen-b", SessionID: "sess-arch", Seq: 2, StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := d.ArchiveTurns("gen-a", []ArchivedTurn{{TurnSeq: 3, Role: "user", Content: "hello"}}, 1<<20, now); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}
	exists, err := d.GenerationTurnExists("gen-a", 3)
	if err != nil {
		t.Fatalf("GenerationTurnExists: %v", err)
	}
	if !exists {
		t.Fatal("GenerationTurnExists(gen-a, 3) = false, want true")
	}
	if exists, err := d.GenerationTurnExists("gen-b", 3); err != nil || exists {
		t.Fatalf("GenerationTurnExists(gen-b, 3) = %v, %v, want false", exists, err)
	}
	if exists, err := d.GenerationTurnExists("gen-a", 4); err != nil || exists {
		t.Fatalf("GenerationTurnExists(gen-a, 4) = %v, %v, want false", exists, err)
	}
}

func TestProjectSuggestionsMigrationIsIdempotent(t *testing.T) {
	d := openMemDB(t)
	tx, err := d.sqlDB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateProjectSuggestions(tx); err != nil {
		tx.Rollback()
		t.Fatalf("second migrateProjectSuggestions = %v, want a no-op", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	cols, err := tableColumns(d.sqlDB, "project_suggestions")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"id", "project_id", "original_hash", "original_lesson", "lesson", "kind", "state", "revision", "sources_json", "memory_id", "before_memory_json", "after_memory_json", "created_at", "updated_at", "resolved_at"} {
		if !cols[want] {
			t.Fatalf("project_suggestions is missing column %q", want)
		}
	}
}
