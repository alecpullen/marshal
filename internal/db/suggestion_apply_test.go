package db

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"
)

// createSourceSessions creates the agent sessions a source record points at:
// memories.source_session_id references agent_sessions(id), so an approval
// that writes the suggestion's sessions needs them to exist.
func createSourceSessions(t *testing.T, d *DB, projectID int64, sessionIDs []string, now time.Time) {
	t.Helper()
	for _, id := range sessionIDs {
		if err := d.CreateSession(id, projectID, "reflect", now); err != nil {
			t.Fatalf("CreateSession(%s): %v", id, err)
		}
	}
}

func queuedForApprove(t *testing.T, d *DB, projectID int64, lesson string, now time.Time) int64 {
	t.Helper()
	createSourceSessions(t, d, projectID, []string{"sess-1"}, now)
	outcome := queueForTest(t, d, projectID, "", suggestionQueue(lesson, 7, "Turns 1"), now)
	if outcome.Action != QueueQueued {
		t.Fatalf("queue outcome = %+v, want queued", outcome)
	}
	return outcome.SuggestionID
}

func TestApproveCreatesOneConfirmedProjectMemory(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	id := queuedForApprove(t, d, a, "check the package first", now)
	approved, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	if approved.State != SuggestionStateApproved || approved.MemoryID == 0 {
		t.Fatalf("approved = %+v, want approved with a memory id", approved)
	}
	if !isZeroSnapshot(approved.BeforeMemory) {
		t.Fatalf("before snapshot = %+v, want zero for a created row", approved.BeforeMemory)
	}
	m, err := d.GetMemory(approved.MemoryID)
	if err != nil {
		t.Fatalf("GetMemory: %v", err)
	}
	if m.Confidence != MemoryConfidenceConfirmed || m.Scope != MemoryScopeProject || m.ProjectID != a {
		t.Fatalf("memory = %+v, want confirmed project row", m)
	}
	if m.Content != "check the package first" || m.Kind != "fact" {
		t.Fatalf("memory content/kind = %q/%q", m.Content, m.Kind)
	}
	if !sameMemorySnapshot(snapshotOfMemory(m), approved.AfterMemory) {
		t.Fatalf("after snapshot = %+v, want %+v", approved.AfterMemory, snapshotOfMemory(m))
	}
	scoped, err := d.GetScopedMemories(a, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped) != 1 || scoped[0].ID != approved.MemoryID {
		t.Fatalf("scoped memories = %+v, want the approved row", scoped)
	}
	if rows := listForTest(t, d, a); len(rows) != 1 || rows[0].State != SuggestionStateApproved {
		t.Fatalf("suggestions = %+v, want one approved", rows)
	}
}

func TestApproveReusesATentativeProjectRow(t *testing.T) {
	now := time.Unix(3000, 0).UTC()
	for _, confidence := range []string{MemoryConfidenceTentative, MemoryConfidenceStale} {
		t.Run(confidence, func(t *testing.T) {
			d := openMemDB(t)
			a, _ := twoProjects(t, d)
			createSourceSessions(t, d, a, []string{"old-session"}, now)
			if err := d.SaveMemory(a, "decision", "check the package first", "old-session", now); err != nil {
				t.Fatal(err)
			}
			oldID := memoryIDOf(t, d, a, "check the package first")
			if err := d.SetMemoryConfidence(oldID, confidence, now); err != nil {
				t.Fatal(err)
			}
			id := queuedForApprove(t, d, a, "check the package first", now)
			approved, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
			if err != nil {
				t.Fatalf("ApproveSuggestion: %v", err)
			}
			if approved.MemoryID != oldID {
				t.Fatalf("memory_id = %d, want reused %d", approved.MemoryID, oldID)
			}
			m, err := d.GetMemory(oldID)
			if err != nil {
				t.Fatal(err)
			}
			if m.Confidence != MemoryConfidenceConfirmed || m.Kind != "fact" {
				t.Fatalf("memory = %+v, want confirmed fact", m)
			}
			if m.SourceSessionID != "sess-1" {
				t.Fatalf("source session = %q, want sess-1", m.SourceSessionID)
			}
			if rows, err := d.GetMemories(a); err != nil || len(rows) != 1 {
				t.Fatalf("memories = %+v, %v, want one row", rows, err)
			}
		})
	}
}

func TestApproveRefreshesAConfirmedProjectRowAndKeepsItsWording(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	id := queuedForApprove(t, d, a, "check the package first", now)

	if err := d.SaveMemory(a, "decision", "check the package first", "", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	existingID := memoryIDOf(t, d, a, "check the package first")
	if err := d.SetMemoryConfidence(existingID, MemoryConfidenceConfirmed, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	before, err := d.GetMemory(existingID)
	if err != nil {
		t.Fatal(err)
	}
	approved, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	if approved.MemoryID != existingID {
		t.Fatalf("memory_id = %d, want refreshed %d", approved.MemoryID, existingID)
	}
	if approved.BeforeMemory.Kind != "decision" || approved.BeforeMemory.Confidence != MemoryConfidenceConfirmed {
		t.Fatalf("before snapshot = %+v, want the pre-approval state", approved.BeforeMemory)
	}
	m, err := d.GetMemory(existingID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Content != "check the package first" {
		t.Fatalf("content = %q, want the existing wording", m.Content)
	}
	if m.Kind != "fact" || !m.UpdatedAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("kind/updated_at = %q/%v, want refreshed", m.Kind, m.UpdatedAt)
	}
	if !m.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("updated_at did not move forward: %v -> %v", before.UpdatedAt, m.UpdatedAt)
	}
	if rows, err := d.GetMemories(a); err != nil || len(rows) != 1 {
		t.Fatalf("memories = %+v, %v, want one row", rows, err)
	}
}

func TestApproveResolvesCoveredForASharedScopeRow(t *testing.T) {
	now := time.Unix(3000, 0).UTC()
	t.Run("global row", func(t *testing.T) {
		d := openMemDB(t)
		a, b := twoProjects(t, d)
		id := queuedForApprove(t, d, a, "check the package first", now)
		if err := d.SaveMemory(b, "fact", "check the package first", "", now); err != nil {
			t.Fatal(err)
		}
		sharedID := memoryIDOf(t, d, b, "check the package first")
		if err := d.SetMemoryConfidence(sharedID, MemoryConfidenceConfirmed, now); err != nil {
			t.Fatal(err)
		}
		if err := d.PromoteMemory(sharedID, MemoryScopeGlobal, "", now); err != nil {
			t.Fatal(err)
		}
		before, err := d.GetMemory(sharedID)
		if err != nil {
			t.Fatal(err)
		}
		covered, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
		if err != nil {
			t.Fatalf("ApproveSuggestion: %v", err)
		}
		if covered.State != SuggestionStateCovered || covered.MemoryID != 0 {
			t.Fatalf("covered = %+v, want covered with no memory id", covered)
		}
		after, err := d.GetMemory(sharedID)
		if err != nil {
			t.Fatal(err)
		}
		if !sameMemorySnapshot(snapshotOfMemory(before), snapshotOfMemory(after)) {
			t.Fatalf("shared row changed: %+v -> %+v", before, after)
		}
		if rows, err := d.GetMemories(a); err != nil || len(rows) != 0 {
			t.Fatalf("project memories = %+v, %v, want none", rows, err)
		}
	})
	t.Run("workspace row for the passed workspace", func(t *testing.T) {
		d := openMemDB(t)
		a, b := twoProjects(t, d)
		id := queuedForApprove(t, d, a, "check the package first", now)
		if err := d.SaveMemory(b, "fact", "check the package first", "", now); err != nil {
			t.Fatal(err)
		}
		sharedID := memoryIDOf(t, d, b, "check the package first")
		if err := d.SetMemoryConfidence(sharedID, MemoryConfidenceConfirmed, now); err != nil {
			t.Fatal(err)
		}
		if err := d.PromoteMemory(sharedID, MemoryScopeWorkspace, "ws-a", now); err != nil {
			t.Fatal(err)
		}
		before, err := d.GetMemory(sharedID)
		if err != nil {
			t.Fatal(err)
		}
		covered, err := d.ApproveSuggestion(context.Background(), a, id, 1, "ws-a", now.Add(time.Minute))
		if err != nil {
			t.Fatalf("ApproveSuggestion: %v", err)
		}
		if covered.State != SuggestionStateCovered || covered.MemoryID != 0 {
			t.Fatalf("covered = %+v, want covered with no memory id", covered)
		}
		after, err := d.GetMemory(sharedID)
		if err != nil {
			t.Fatal(err)
		}
		if !sameMemorySnapshot(snapshotOfMemory(before), snapshotOfMemory(after)) {
			t.Fatalf("shared row changed: %+v -> %+v", before, after)
		}
		if rows, err := d.GetMemories(a); err != nil || len(rows) != 0 {
			t.Fatalf("project memories = %+v, %v, want none", rows, err)
		}
	})
}

func TestApproveRejectsAStaleRevisionAndANonPendingRow(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	id := queuedForApprove(t, d, a, "check the package first", now)
	if _, err := d.ApproveSuggestion(context.Background(), a, id, 99, "", now.Add(time.Minute)); !errors.Is(err, ErrSuggestionStale) {
		t.Fatalf("stale approve = %v, want ErrSuggestionStale", err)
	}
	if rows, err := d.GetMemories(a); err != nil || len(rows) != 0 {
		t.Fatalf("memories after a stale approve = %+v, %v, want none", rows, err)
	}
	if _, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute)); err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	if _, err := d.ApproveSuggestion(context.Background(), a, id, 2, "", now.Add(2*time.Minute)); !errors.Is(err, ErrSuggestionState) {
		t.Fatalf("repeated approve = %v, want ErrSuggestionState", err)
	}
	if rows, err := d.GetMemories(a); err != nil || len(rows) != 1 {
		t.Fatalf("memories after a repeated approve = %+v, %v, want one row", rows, err)
	}
}

func TestConcurrentApproveHasOneWinner(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	id := queuedForApprove(t, d, a, "check the package first", now)

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		wins      int
		conflicts int
		otherErr  error
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				wins++
			case errors.Is(err, ErrSuggestionStale) || errors.Is(err, ErrSuggestionState):
				conflicts++
			default:
				otherErr = err
			}
		}()
	}
	wg.Wait()
	if otherErr != nil {
		t.Fatalf("unexpected approve error: %v", otherErr)
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("wins = %d, conflicts = %d, want one each", wins, conflicts)
	}
	rows, err := d.GetMemories(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("memories = %+v, want one active row", rows)
	}
}

func TestUndoDeletesARowTheApprovalCreated(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	id := queuedForApprove(t, d, a, "check the package first", now)
	approved, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	undone, err := d.UndoSuggestion(context.Background(), a, id, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("UndoSuggestion: %v", err)
	}
	if undone.State != SuggestionStateUndone {
		t.Fatalf("state = %q, want undone", undone.State)
	}
	if rows, err := d.GetMemories(a); err != nil || len(rows) != 0 {
		t.Fatalf("memories = %+v, %v, want none", rows, err)
	}
	if _, err := d.GetMemory(approved.MemoryID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetMemory after undo = %v, want no row", err)
	}
}

func TestUndoRestoresAReusedRow(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	createSourceSessions(t, d, a, []string{"old-session"}, now)
	if err := d.SaveMemory(a, "decision", "check the package first", "old-session", now); err != nil {
		t.Fatal(err)
	}
	oldID := memoryIDOf(t, d, a, "check the package first")
	before, err := d.GetMemory(oldID)
	if err != nil {
		t.Fatal(err)
	}
	id := queuedForApprove(t, d, a, "check the package first", now)
	if _, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute)); err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	undone, err := d.UndoSuggestion(context.Background(), a, id, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("UndoSuggestion: %v", err)
	}
	if undone.State != SuggestionStateUndone {
		t.Fatalf("state = %q, want undone", undone.State)
	}
	after, err := d.GetMemory(oldID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Kind != before.Kind || after.Content != before.Content ||
		after.Confidence != before.Confidence || after.SourceSessionID != before.SourceSessionID {
		t.Fatalf("row not restored: before %+v, after %+v", before, after)
	}
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("updated_at not restored: before %v, after %v", before.UpdatedAt, after.UpdatedAt)
	}
}

func TestUndoRefusesAChangedSharedOrStaleRow(t *testing.T) {
	now := time.Unix(3000, 0).UTC()
	cases := []struct {
		name   string
		mutate func(t *testing.T, d *DB, a int64, memoryID int64)
	}{
		{
			name: "changed content",
			mutate: func(t *testing.T, d *DB, a int64, memoryID int64) {
				t.Helper()
				if _, err := d.SQLDB().Exec(`UPDATE memories SET content = ? WHERE id = ?`, "edited wording", memoryID); err != nil {
					t.Fatalf("change content: %v", err)
				}
			},
		},
		{
			name: "marked stale",
			mutate: func(t *testing.T, d *DB, a int64, memoryID int64) {
				t.Helper()
				if err := d.SetMemoryConfidence(memoryID, MemoryConfidenceStale, now.Add(2*time.Minute)); err != nil {
					t.Fatalf("mark stale: %v", err)
				}
			},
		},
		{
			name: "promoted",
			mutate: func(t *testing.T, d *DB, a int64, memoryID int64) {
				t.Helper()
				if err := d.PromoteMemory(memoryID, MemoryScopeGlobal, "", now.Add(2*time.Minute)); err != nil {
					t.Fatalf("promote: %v", err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := openMemDB(t)
			a, _ := twoProjects(t, d)
			id := queuedForApprove(t, d, a, "check the package first", now)
			approved, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
			if err != nil {
				t.Fatalf("ApproveSuggestion: %v", err)
			}
			tc.mutate(t, d, a, approved.MemoryID)
			before, err := d.GetMemory(approved.MemoryID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.UndoSuggestion(context.Background(), a, id, now.Add(2*time.Minute)); !errors.Is(err, ErrUndoUnsafe) {
				t.Fatalf("UndoSuggestion = %v, want ErrUndoUnsafe", err)
			}
			after, err := d.GetMemory(approved.MemoryID)
			if err != nil {
				t.Fatal(err)
			}
			if !sameMemorySnapshot(snapshotOfMemory(before), snapshotOfMemory(after)) {
				t.Fatalf("row changed on a refused undo: %+v -> %+v", before, after)
			}
			s, err := d.GetSuggestion(context.Background(), a, id)
			if err != nil {
				t.Fatal(err)
			}
			if s.State != SuggestionStateApproved {
				t.Fatalf("suggestion state = %q, want still approved", s.State)
			}
		})
	}
}

func TestUndoNeverDeletesOrRewritesASharedMemory(t *testing.T) {
	d := openMemDB(t)
	a, b := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	id := queuedForApprove(t, d, a, "check the package first", now)
	if err := d.SaveMemory(b, "fact", "check the package first", "", now); err != nil {
		t.Fatal(err)
	}
	sharedID := memoryIDOf(t, d, b, "check the package first")
	if err := d.SetMemoryConfidence(sharedID, MemoryConfidenceConfirmed, now); err != nil {
		t.Fatal(err)
	}
	if err := d.PromoteMemory(sharedID, MemoryScopeGlobal, "", now); err != nil {
		t.Fatal(err)
	}
	before, err := d.GetMemory(sharedID)
	if err != nil {
		t.Fatal(err)
	}
	covered, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	if covered.State != SuggestionStateCovered {
		t.Fatalf("state = %q, want covered", covered.State)
	}
	if _, err := d.UndoSuggestion(context.Background(), a, id, now.Add(2*time.Minute)); !errors.Is(err, ErrSuggestionState) {
		t.Fatalf("UndoSuggestion over a covered suggestion = %v, want ErrSuggestionState", err)
	}
	after, err := d.GetMemory(sharedID)
	if err != nil {
		t.Fatal(err)
	}
	if !sameMemorySnapshot(snapshotOfMemory(before), snapshotOfMemory(after)) {
		t.Fatalf("shared row changed: %+v -> %+v", before, after)
	}
}

func TestSuggestionMemoryStatusMatchesUndo(t *testing.T) {
	now := time.Unix(3000, 0).UTC()
	approvedRow := func(t *testing.T, d *DB, projectID int64) Suggestion {
		t.Helper()
		id := queuedForApprove(t, d, projectID, "check the package first", now)
		approved, err := d.ApproveSuggestion(context.Background(), projectID, id, 1, "", now.Add(time.Minute))
		if err != nil {
			t.Fatalf("ApproveSuggestion: %v", err)
		}
		return approved
	}

	t.Run("unchanged row", func(t *testing.T) {
		d := openMemDB(t)
		a, _ := twoProjects(t, d)
		row := approvedRow(t, d, a)
		if _, err := d.UndoSuggestion(context.Background(), a, row.ID, now.Add(2*time.Minute)); err != nil {
			t.Fatalf("undo should be safe for the same row: %v", err)
		}
		_ = row
	})
	t.Run("unchanged and metadata edit", func(t *testing.T) {
		d := openMemDB(t)
		a, _ := twoProjects(t, d)
		row := approvedRow(t, d, a)
		status, err := d.SuggestionMemoryStatus(context.Background(), row)
		if err != nil || status != SuggestionMemoryMatch {
			t.Fatalf("status = %q, %v, want %q", status, err, SuggestionMemoryMatch)
		}
		if _, err := d.SQLDB().Exec(`UPDATE memories SET kind = 'decision' WHERE id = ?`, row.MemoryID); err != nil {
			t.Fatal(err)
		}
		status, err = d.SuggestionMemoryStatus(context.Background(), row)
		if err != nil || status != SuggestionMemoryChanged {
			t.Fatalf("after metadata edit status = %q, %v, want %q", status, err, SuggestionMemoryChanged)
		}
	})
	t.Run("removed and unrelated same-text row", func(t *testing.T) {
		d := openMemDB(t)
		a, b := twoProjects(t, d)
		row := approvedRow(t, d, a)
		if _, err := d.SQLDB().Exec(`DELETE FROM memories WHERE id = ?`, row.MemoryID); err != nil {
			t.Fatal(err)
		}
		// The same lesson in another project is not the linked record.
		if err := d.SaveMemory(b, "fact", "check the package first", "", now.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		status, err := d.SuggestionMemoryStatus(context.Background(), row)
		if err != nil || status != SuggestionMemoryMissing {
			t.Fatalf("status = %q, %v, want %q", status, err, SuggestionMemoryMissing)
		}
	})
	t.Run("relocated outside the project scope", func(t *testing.T) {
		d := openMemDB(t)
		a, _ := twoProjects(t, d)
		row := approvedRow(t, d, a)
		if err := d.PromoteMemory(row.MemoryID, MemoryScopeGlobal, "", now.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		status, err := d.SuggestionMemoryStatus(context.Background(), row)
		if err != nil || status != SuggestionMemoryMissing {
			t.Fatalf("status = %q, %v, want %q", status, err, SuggestionMemoryMissing)
		}
	})
	t.Run("missing linkage and unusable snapshot", func(t *testing.T) {
		d := openMemDB(t)
		a, _ := twoProjects(t, d)
		row := approvedRow(t, d, a)
		unlinked := row
		unlinked.MemoryID = 0
		if status, err := d.SuggestionMemoryStatus(context.Background(), unlinked); err != nil || status != SuggestionMemoryUnknown {
			t.Fatalf("missing linkage status = %q, %v, want %q", status, err, SuggestionMemoryUnknown)
		}
		noSnapshot := row
		noSnapshot.AfterMemory = MemorySnapshot{}
		if status, err := d.SuggestionMemoryStatus(context.Background(), noSnapshot); err != nil || status != SuggestionMemoryUnknown {
			t.Fatalf("unusable snapshot status = %q, %v, want %q", status, err, SuggestionMemoryUnknown)
		}
	})
	t.Run("unapproved row has no status", func(t *testing.T) {
		d := openMemDB(t)
		a, _ := twoProjects(t, d)
		row := approvedRow(t, d, a)
		row.State = SuggestionStatePending
		if status, err := d.SuggestionMemoryStatus(context.Background(), row); err != nil || status != "" {
			t.Fatalf("pending status = %q, %v, want empty", status, err)
		}
	})
	t.Run("read failure is unknown and an error", func(t *testing.T) {
		d := openMemDB(t)
		a, _ := twoProjects(t, d)
		row := approvedRow(t, d, a)
		if err := d.sqlDB.Close(); err != nil {
			t.Fatal(err)
		}
		status, err := d.SuggestionMemoryStatus(context.Background(), row)
		if err == nil || status != SuggestionMemoryUnknown {
			t.Fatalf("closed db status = %q, %v, want %q with an error", status, err, SuggestionMemoryUnknown)
		}
	})
}

func TestApproveAndUndoAreAtomicOnInjectedFailure(t *testing.T) {
	d := openMemDB(t)
	a, _ := twoProjects(t, d)
	now := time.Unix(3000, 0).UTC()
	if err := d.SaveMemory(a, "fact", "check the package first", "", now); err != nil {
		t.Fatal(err)
	}
	oldID := memoryIDOf(t, d, a, "check the package first")
	id := queuedForApprove(t, d, a, "check the package first", now)

	if _, err := d.SQLDB().Exec(`CREATE TRIGGER fail_memories_update BEFORE UPDATE ON memories BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if _, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute)); err == nil {
		t.Fatal("approve succeeded with a failing trigger, want an error")
	}
	if s, err := d.GetSuggestion(context.Background(), a, id); err != nil || s.State != SuggestionStatePending {
		t.Fatalf("suggestion = %+v, %v, want still pending", s, err)
	}
	if m, err := d.GetMemory(oldID); err != nil || m.Confidence != MemoryConfidenceTentative {
		t.Fatalf("memory = %+v, %v, want unchanged tentative", m, err)
	}
	if _, err := d.SQLDB().Exec(`DROP TRIGGER fail_memories_update`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}

	approved, err := d.ApproveSuggestion(context.Background(), a, id, 1, "", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	rowBefore, err := d.GetMemory(approved.MemoryID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQLDB().Exec(`CREATE TRIGGER fail_suggestions_update BEFORE UPDATE ON project_suggestions BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("create suggestion trigger: %v", err)
	}
	if _, err := d.UndoSuggestion(context.Background(), a, id, now.Add(2*time.Minute)); err == nil {
		t.Fatal("undo succeeded with a failing trigger, want an error")
	}
	rowAfter, err := d.GetMemory(approved.MemoryID)
	if err != nil {
		t.Fatalf("memory missing after a failed undo: %v", err)
	}
	if !sameMemorySnapshot(snapshotOfMemory(rowBefore), snapshotOfMemory(rowAfter)) {
		t.Fatalf("memory changed on a failed undo: %+v -> %+v", rowBefore, rowAfter)
	}
	if s, err := d.GetSuggestion(context.Background(), a, id); err != nil || s.State != SuggestionStateApproved {
		t.Fatalf("suggestion = %+v, %v, want still approved", s, err)
	}
	if _, err := d.SQLDB().Exec(`DROP TRIGGER fail_suggestions_update`); err != nil {
		t.Fatalf("drop suggestion trigger: %v", err)
	}
}
