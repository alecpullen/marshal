package db

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"
)

func TestListCursorRoundTrip(t *testing.T) {
	for _, offset := range []int{0, 1, 42, 1000} {
		cursor := encodeListCursor(offset)
		// Cursor should be the plain integer, not base64-encoded.
		if cursor != strconv.Itoa(offset) {
			t.Errorf("encodeListCursor(%d) = %q, want %q", offset, cursor, strconv.Itoa(offset))
		}
		got, err := decodeListCursor(cursor)
		if err != nil {
			t.Fatalf("decodeListCursor(%q): %v", cursor, err)
		}
		if got != offset {
			t.Errorf("decodeListCursor(%q) = %d, want %d", cursor, got, offset)
		}
	}
}

func TestRecentSessionSummaries(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pid, err := db.GetOrCreateProject("/tmp/proj-summ", "proj-summ")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	t0 := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	mk := func(id, title string, started, ended time.Time, summary string) {
		if err := db.CreateSession(id, pid, title, started); err != nil {
			t.Fatalf("CreateSession %s: %v", id, err)
		}
		if err := db.EndSession(id, ended, summary); err != nil {
			t.Fatalf("EndSession %s: %v", id, err)
		}
	}
	mk("s1", "First", t0, t0.Add(time.Hour), "Built the parser.")
	mk("s2", "Second", t0.Add(2*time.Hour), t0.Add(3*time.Hour), "Added tests.")
	mk("s3", "Third", t0.Add(4*time.Hour), t0.Add(5*time.Hour), "Fixed the bug.")
	mk("s4", "Empty", t0.Add(6*time.Hour), t0.Add(7*time.Hour), "") // skipped: empty summary
	if err := db.CreateSession("current", pid, "Current", t0.Add(8*time.Hour)); err != nil {
		t.Fatalf("CreateSession current: %v", err)
	} // not ended → not returned

	got, err := db.RecentSessionSummaries(pid, "current", 3)
	if err != nil {
		t.Fatalf("RecentSessionSummaries: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3 (s4 skipped: empty summary)", len(got))
	}
	if got[0].SessionID != "s3" || got[1].SessionID != "s2" || got[2].SessionID != "s1" {
		t.Fatalf("order = %v, want newest ended first [s3 s2 s1]", []string{got[0].SessionID, got[1].SessionID, got[2].SessionID})
	}
	if got[0].Summary != "Fixed the bug." || got[0].Title != "Third" {
		t.Fatalf("row = %+v", got[0])
	}

	limited, err := db.RecentSessionSummaries(pid, "", 2)
	if err != nil {
		t.Fatalf("RecentSessionSummaries limit: %v", err)
	}
	if len(limited) != 2 {
		t.Fatalf("limit: len = %d, want 2", len(limited))
	}
	// Exclusion actually excludes.
	excl, err := db.RecentSessionSummaries(pid, "s3", 5)
	if err != nil {
		t.Fatalf("RecentSessionSummaries exclude: %v", err)
	}
	for _, s := range excl {
		if s.SessionID == "s3" {
			t.Fatal("excluded session s3 was returned")
		}
	}
}

func TestDecodeListCursorEmpty(t *testing.T) {
	got, err := decodeListCursor("")
	if err != nil || got != 0 {
		t.Fatalf("decodeListCursor(\"\") = (%d, %v), want (0, nil)", got, err)
	}
}

func TestCreateSessionAndMessages(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	projectID, err := db.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject failed: %v", err)
	}

	sessionID := "session-abc"
	now := time.Now().UTC()
	if err := db.CreateSession(sessionID, projectID, "test session", now); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	if _, err := db.SaveMessage(sessionID, "user", "hello", "plain", now.Add(time.Second), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}
	if _, err := db.SaveMessage(sessionID, "assistant", "hi there", "markdown", now.Add(2*time.Second), "considering the greeting", 4*time.Second, false, 0); err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}

	messages, err := db.GetMessages(sessionID)
	if err != nil {
		t.Fatalf("GetMessages failed: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(messages))
	}
	if messages[0].Role != "user" || messages[0].Content != "hello" {
		t.Errorf("message 0 mismatch: %+v", messages[0])
	}
	if messages[0].Reasoning != "" || messages[0].ThinkDurationMs != 0 {
		t.Errorf("message 0 should have no reasoning: %+v", messages[0])
	}
	if messages[1].Role != "assistant" || messages[1].Content != "hi there" {
		t.Errorf("message 1 mismatch: %+v", messages[1])
	}
	if messages[1].Reasoning != "considering the greeting" {
		t.Errorf("message 1 reasoning = %q, want %q", messages[1].Reasoning, "considering the greeting")
	}
	if messages[1].ThinkDurationMs != 4000 {
		t.Errorf("message 1 think duration = %d ms, want 4000", messages[1].ThinkDurationMs)
	}
}

func TestGetMessagesEmptySession(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	messages, err := db.GetMessages("nonexistent")
	if err != nil {
		t.Fatalf("GetMessages failed: %v", err)
	}
	if len(messages) != 0 {
		t.Fatalf("expected 0 messages, got %d", len(messages))
	}
}

func TestEndSessionSetsEndedAtAndSummary(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	projectID, err := db.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject failed: %v", err)
	}
	sessionID := "sess-end"
	startedAt := time.Unix(100, 0).UTC()
	if err := db.CreateSession(sessionID, projectID, "", startedAt); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	endedAt := time.Unix(200, 0).UTC()
	if err := db.EndSession(sessionID, endedAt, "Fixed the login bug."); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}

	got, err := db.GetSession(sessionID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if got.Summary != "Fixed the login bug." {
		t.Fatalf("Summary = %q, want %q", got.Summary, "Fixed the login bug.")
	}
	if got.EndedAt == nil || !got.EndedAt.Equal(endedAt) {
		t.Fatalf("EndedAt = %v, want %v", got.EndedAt, endedAt)
	}
	if got.ProjectID != projectID {
		t.Fatalf("ProjectID = %d, want %d", got.ProjectID, projectID)
	}
}

func TestGetSessionBeforeEndHasNilEndedAt(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	projectID, err := db.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject failed: %v", err)
	}
	sessionID := "sess-open"
	if err := db.CreateSession(sessionID, projectID, "", time.Unix(100, 0).UTC()); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	got, err := db.GetSession(sessionID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if got.EndedAt != nil {
		t.Fatalf("EndedAt = %v, want nil", got.EndedAt)
	}
	if got.Summary != "" {
		t.Fatalf("Summary = %q, want empty", got.Summary)
	}
}

func TestGetSessionNotFound(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	_, err = db.GetSession("does-not-exist")
	if err == nil {
		t.Fatal("expected an error for a missing session")
	}
}

// TestGetLeafMessageIDDistinguishesEmptyRootFromUnset pins the three states
// the active branch tip can be in (AUD-09): a real message, an explicitly
// emptied root (rewound before the first turn), and a legacy NULL that must
// keep falling back to MAX(id).
func TestGetLeafMessageIDDistinguishesEmptyRootFromUnset(t *testing.T) {
	now := time.Now().UTC()

	t.Run("explicit empty root", func(t *testing.T) {
		db := newTestDB(t)
		defer db.Close()
		sid := createTestSession(t, db)
		if _, err := db.SaveMessage(sid, "user", "a", "plain", now, "", 0, false, 0); err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
		newest, err := db.SaveMessage(sid, "assistant", "b", "plain", now, "", 0, false, 0)
		if err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
		// The write itself must succeed. leaf_message_id references
		// messages(id) and foreign keys are enforced, so a literal 0 is
		// rejected: the empty root has to be stored some other way.
		if err := db.SetBranchLeaf(sid, 0); err != nil {
			t.Fatalf("SetBranchLeaf(0): %v", err)
		}
		got, err := db.GetLeafMessageID(sid)
		if err != nil {
			t.Fatalf("GetLeafMessageID: %v", err)
		}
		if got != 0 {
			t.Fatalf("leaf after rewind to the root = %d, want 0 (stale leaf %d resurrects the branch)", got, newest)
		}
	})

	t.Run("legacy null falls back to newest", func(t *testing.T) {
		db := newTestDB(t)
		defer db.Close()
		sid := createTestSession(t, db)
		if _, err := db.SaveMessage(sid, "user", "a", "plain", now, "", 0, false, 0); err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
		newest, err := db.SaveMessage(sid, "assistant", "b", "plain", now, "", 0, false, 0)
		if err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
		// Never call SetBranchLeaf: the column stays NULL, which for a
		// legacy session means "the tip was never recorded".
		got, err := db.GetLeafMessageID(sid)
		if err != nil {
			t.Fatalf("GetLeafMessageID: %v", err)
		}
		if got != newest {
			t.Fatalf("legacy NULL leaf = %d, want MAX(id) %d", got, newest)
		}
	})

	t.Run("non-zero leaf round trips", func(t *testing.T) {
		db := newTestDB(t)
		defer db.Close()
		sid := createTestSession(t, db)
		first, err := db.SaveMessage(sid, "user", "a", "plain", now, "", 0, false, 0)
		if err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
		if _, err := db.SaveMessage(sid, "assistant", "b", "plain", now, "", 0, false, 0); err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
		if err := db.SetBranchLeaf(sid, first); err != nil {
			t.Fatalf("SetBranchLeaf(%d): %v", first, err)
		}
		got, err := db.GetLeafMessageID(sid)
		if err != nil {
			t.Fatalf("GetLeafMessageID: %v", err)
		}
		if got != first {
			t.Fatalf("leaf = %d, want %d", got, first)
		}
	})
}

func newTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	return db
}

func createTestSession(t *testing.T, db *DB) string {
	t.Helper()
	projectID, err := db.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject failed: %v", err)
	}
	sessionID := "test-session-1"
	if err := db.CreateSession(sessionID, projectID, "test", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	return sessionID
}

func TestSaveMessageWithFinalFlag(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	now := time.Now().UTC()
	if _, err := db.SaveMessage(sessionID, "assistant", "the answer", "markdown", now, "", 0, true, 0); err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}

	msgs, err := db.GetMessages(sessionID)
	if err != nil {
		t.Fatalf("GetMessages failed: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len(messages) = %d, want 1", len(msgs))
	}
	if !msgs[0].Final {
		t.Fatal("Final = false, want true")
	}
}

func TestSaveMessageWithoutFinalFlag(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	now := time.Now().UTC()
	if _, err := db.SaveMessage(sessionID, "user", "hello", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}

	msgs, err := db.GetMessages(sessionID)
	if err != nil {
		t.Fatalf("GetMessages failed: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len(messages) = %d, want 1", len(msgs))
	}
	if msgs[0].Final {
		t.Fatal("Final = true, want false")
	}
}

func TestMessageTreeBranching(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	projectID, _ := db.GetOrCreateProject("/r", "r")
	sid := "sess-tree"
	if err := db.CreateSession(sid, projectID, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	id1, _ := db.SaveMessage(sid, "user", "turn1", "plain", time.Now().UTC(), "", 0, false, 0)
	id2, _ := db.SaveMessage(sid, "assistant", "a1", "markdown", time.Now().UTC(), "", 0, true, id1)
	id3, _ := db.SaveMessage(sid, "user", "turn2", "plain", time.Now().UTC(), "", 0, false, id2)
	id4, _ := db.SaveMessage(sid, "assistant", "a2", "markdown", time.Now().UTC(), "", 0, true, id3)
	id5, _ := db.SaveMessage(sid, "user", "turn3", "plain", time.Now().UTC(), "", 0, false, id2)
	if err := db.SetBranchLeaf(sid, id5); err != nil {
		t.Fatal(err)
	}

	branches, err := db.ListBranches(sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 2 {
		t.Fatalf("branches = %v, want 2 leaves (id4, id5)", branches)
	}

	branchMsgs, err := db.MessagesOnBranch(sid, id5)
	if err != nil {
		t.Fatal(err)
	}
	if len(branchMsgs) != 3 || branchMsgs[2].Content != "turn3" {
		t.Fatalf("branch path = %+v, want turn1->a1->turn3", branchMsgs)
	}

	orig, err := db.MessagesOnBranch(sid, id4)
	if err != nil {
		t.Fatal(err)
	}
	if len(orig) != 4 || orig[3].Content != "a2" {
		t.Fatalf("original branch = %+v, want 4 msgs ending a2", orig)
	}
}

func TestUpdateSessionTitle(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	projectID, _ := db.GetOrCreateProject("/r", "r")
	sid := "sess-title"
	if err := db.CreateSession(sid, projectID, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateSessionTitle(sid, "Fix parser bug", false); err != nil {
		t.Fatalf("UpdateSessionTitle: %v", err)
	}
	s, err := db.GetSession(sid)
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Fix parser bug" {
		t.Fatalf("title = %q, want %q", s.Title, "Fix parser bug")
	}
	if s.TitleManual {
		t.Fatalf("TitleManual = true, want false for manual=false")
	}

	// Manual title is persisted and readable again.
	if err := db.UpdateSessionTitle(sid, "Manually named", true); err != nil {
		t.Fatalf("UpdateSessionTitle manual: %v", err)
	}
	s, err = db.GetSession(sid)
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Manually named" {
		t.Fatalf("title = %q, want %q", s.Title, "Manually named")
	}
	if !s.TitleManual {
		t.Fatalf("TitleManual = false, want true for manual=true")
	}
}

func TestGetLeafMessageIDFallsBackToMax(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pid, err := db.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	sid := "leaf-fallback"
	if err := db.CreateSession(sid, pid, "t", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// No messages yet → 0.
	got, err := db.GetLeafMessageID(sid)
	if err != nil {
		t.Fatalf("GetLeafMessageID: %v", err)
	}
	if got != 0 {
		t.Fatalf("empty session leaf = %d, want 0", got)
	}

	// Add a few messages but never call SetBranchLeaf — leaf_message_id
	// stays NULL. Fallback should return MAX(id).
	if _, err := db.SaveMessage(sid, "user", "a", "plain", time.Now().UTC(), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	if _, err := db.SaveMessage(sid, "assistant", "b", "plain", time.Now().UTC(), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	got, err = db.GetLeafMessageID(sid)
	if err != nil {
		t.Fatalf("GetLeafMessageID: %v", err)
	}
	all, _ := db.GetMessages(sid)
	if got != all[len(all)-1].ID {
		t.Fatalf("fallback leaf = %d, want MAX id %d", got, all[len(all)-1].ID)
	}

	// After SetBranchLeaf, returns the explicit value.
	if err := db.SetBranchLeaf(sid, all[0].ID); err != nil {
		t.Fatalf("SetBranchLeaf: %v", err)
	}
	got, err = db.GetLeafMessageID(sid)
	if err != nil {
		t.Fatalf("GetLeafMessageID: %v", err)
	}
	if got != all[0].ID {
		t.Fatalf("explicit leaf = %d, want %d", got, all[0].ID)
	}
}

func TestListSessions(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cwd := "/home/user/project"
	pid, err := d.GetOrCreateProject(cwd, "project")
	if err != nil {
		t.Fatalf("get or create project: %v", err)
	}

	otherCwd := "/home/user/other"
	pid2, err := d.GetOrCreateProject(otherCwd, "other")
	if err != nil {
		t.Fatalf("get or create project 2: %v", err)
	}
	t0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := d.CreateSession("sess_old", pid, "", t0); err != nil {
		t.Fatalf("create old: %v", err)
	}
	if err := d.CreateSession("sess_new", pid, "Implement list", t0.Add(2*time.Hour)); err != nil {
		t.Fatalf("create new: %v", err)
	}
	if _, err := d.SaveMessage("sess_new", "user", "hello", "plain", t0.Add(3*time.Hour), "", 0, false, 0); err != nil {
		t.Fatalf("save msg: %v", err)
	}
	// Session in a different project must never appear.
	if err := d.CreateSession("sess_other", pid2, "other", t0.Add(time.Hour)); err != nil {
		t.Fatalf("create other: %v", err)
	}

	// Filter by cwd, default limit.
	got, next, err := d.ListSessions(context.Background(), cwd, "", 0)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if next != "" {
		t.Fatalf("nextCursor = %q, want empty", next)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].SessionID != "sess_new" || got[1].SessionID != "sess_old" {
		t.Fatalf("order = %+v, want [sess_new sess_old]", got)
	}
	if got[0].Title != "Implement list" {
		t.Fatalf("title = %q", got[0].Title)
	}
	if got[0].Cwd != cwd {
		t.Fatalf("cwd = %q", got[0].Cwd)
	}
	if !got[0].UpdatedAt.Equal(t0.Add(3 * time.Hour)) {
		t.Fatalf("updatedAt = %v, want %v", got[0].UpdatedAt, t0.Add(3*time.Hour))
	}
	if got[0].MessageCount != 1 {
		t.Fatalf("messageCount = %d, want 1", got[0].MessageCount)
	}
	// old session has no messages: updatedAt falls back to started_at.
	if !got[1].UpdatedAt.Equal(t0) {
		t.Fatalf("updatedAt fallback = %v, want %v", got[1].UpdatedAt, t0)
	}
	if got[1].MessageCount != 0 {
		t.Fatalf("messageCount = %d, want 0", got[1].MessageCount)
	}

	// Unknown cwd returns empty slice, no error.
	unknown, _, err := d.ListSessions(context.Background(), "/no/such/project", "", 0)
	if err != nil {
		t.Fatalf("unknown cwd: %v", err)
	}
	if len(unknown) != 0 {
		t.Fatalf("unknown cwd returned %+v", unknown)
	}
}

func TestDeleteSessionCleansOrphanedBlobs(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()

	projectID, _ := db.GetOrCreateProject("/r", "r")
	sid := "sess-blob-cleanup"
	if err := db.CreateSession(sid, projectID, "cleanup", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	now := time.Now().UTC()

	if err := db.BeginGeneration(Generation{
		ID: "gen-blob-cleanup", SessionID: sid, Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	// Large content (threshold=4) so it becomes a blob.
	if err := db.ArchiveTurns("gen-blob-cleanup", []ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "large content for blob storage", CreatedAt: now},
	}, 4, now); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}

	// Find the blob hash.
	var blobHash string
	if err := db.sqlDB.QueryRow(
		`SELECT gt.content_blob_hash FROM generation_turns gt
		 JOIN session_generations sg ON sg.generation_id = gt.generation_id
		 WHERE sg.session_id = ?`, sid,
	).Scan(&blobHash); err != nil {
		t.Fatalf("query blob hash: %v", err)
	}
	if blobHash == "" {
		t.Fatal("expected content_blob_hash to be set")
	}

	// Verify blob exists.
	if _, err := db.GetBlob(blobHash); err != nil {
		t.Fatalf("blob should exist before delete: %v", err)
	}

	// Delete the session.
	existed, err := db.DeleteSession(context.Background(), sid)
	if err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if !existed {
		t.Fatal("expected existed=true")
	}

	// The blob should now be gone (no other session references it).
	if _, err := db.GetBlob(blobHash); err == nil {
		t.Fatal("expected blob to be deleted after session deletion")
	}
}

func TestDeleteSessionCascadesMessages(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	now := time.Now().UTC()
	if _, err := db.SaveMessage(sessionID, "user", "msg1", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	if _, err := db.SaveMessage(sessionID, "assistant", "msg2", "markdown", now.Add(time.Second), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}

	var before int
	if err := db.sqlDB.QueryRow("SELECT COUNT(*) FROM messages WHERE session_id = ?", sessionID).Scan(&before); err != nil {
		t.Fatalf("count before: %v", err)
	}
	if before != 2 {
		t.Fatalf("expected 2 messages before delete, got %d", before)
	}

	existed, err := db.DeleteSession(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if !existed {
		t.Fatal("expected existed=true")
	}

	var after int
	if err := db.sqlDB.QueryRow("SELECT COUNT(*) FROM messages WHERE session_id = ?", sessionID).Scan(&after); err != nil {
		t.Fatalf("count after: %v", err)
	}
	if after != 0 {
		t.Fatalf("expected 0 messages after cascade delete, got %d", after)
	}

	var sessionCount int
	if err := db.sqlDB.QueryRow("SELECT COUNT(*) FROM agent_sessions WHERE id = ?", sessionID).Scan(&sessionCount); err != nil {
		t.Fatalf("session count: %v", err)
	}
	if sessionCount != 0 {
		t.Fatal("expected session row to be deleted")
	}
}

func TestDeleteSessionUnknownIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()

	existed, err := db.DeleteSession(context.Background(), "nonexistent-session-id")
	if err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if existed {
		t.Fatal("expected existed=false for unknown session")
	}
}

// TestDeleteSessionCleansOrphanedData verifies that deleting a session removes
// rows in tables that do not FK to agent_sessions, and that the contentless
// FTS5 index for generation turns is cleaned up via the delete trigger.
func TestDeleteSessionCleansOrphanedData(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()

	projectID, _ := db.GetOrCreateProject("/r", "r")
	sid := "sess-cleanup"
	if err := db.CreateSession(sid, projectID, "cleanup", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	now := time.Now().UTC()

	if _, err := db.SaveSnapshot(sid, 1, "hash1", []string{"a.go"}, now); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	if err := db.SaveTodos(sid, []TodoItem{{Content: "todo", Status: "open"}}); err != nil {
		t.Fatalf("SaveTodos: %v", err)
	}
	if _, err := db.sqlDB.Exec(
		"INSERT INTO file_reads (session_id, path, read_at) VALUES (?, ?, ?)",
		sid, "read.go", now.Format(time.RFC3339),
	); err != nil {
		t.Fatalf("insert file_reads: %v", err)
	}
	if _, err := db.sqlDB.Exec(
		"INSERT INTO file_writes (session_id, path, written_at) VALUES (?, ?, ?)",
		sid, "write.go", now.Format(time.RFC3339),
	); err != nil {
		t.Fatalf("insert file_writes: %v", err)
	}

	if err := db.BeginGeneration(Generation{
		ID:        "gen-cleanup",
		SessionID: sid,
		Seq:       1,
		StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	if err := db.ArchiveTurns("gen-cleanup", []ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "find me", CreatedAt: now},
	}, 1024, now); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}

	var ftsBefore int
	if err := db.sqlDB.QueryRow("SELECT COUNT(*) FROM generation_turns_fts").Scan(&ftsBefore); err != nil {
		t.Fatalf("count fts before: %v", err)
	}
	if ftsBefore != 1 {
		t.Fatalf("fts rows before delete = %d, want 1", ftsBefore)
	}

	existed, err := db.DeleteSession(context.Background(), sid)
	if err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if !existed {
		t.Fatal("expected existed=true")
	}

	cases := []struct {
		name  string
		query string
	}{
		{"snapshots", "SELECT COUNT(*) FROM snapshots WHERE session_id = ?"},
		{"file_reads", "SELECT COUNT(*) FROM file_reads WHERE session_id = ?"},
		{"file_writes", "SELECT COUNT(*) FROM file_writes WHERE session_id = ?"},
		{"session_state", "SELECT COUNT(*) FROM session_state WHERE session_id = ?"},
		{"session_generations", "SELECT COUNT(*) FROM session_generations WHERE session_id = ?"},
		{"agent_sessions", "SELECT COUNT(*) FROM agent_sessions WHERE id = ?"},
	}
	for _, c := range cases {
		var count int
		if err := db.sqlDB.QueryRow(c.query, sid).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", c.name, err)
		}
		if count != 0 {
			t.Errorf("%s still has %d row(s) after DeleteSession", c.name, count)
		}
	}

	var ftsAfter int
	if err := db.sqlDB.QueryRow("SELECT COUNT(*) FROM generation_turns_fts").Scan(&ftsAfter); err != nil {
		t.Fatalf("count fts after: %v", err)
	}
	if ftsAfter != 0 {
		t.Errorf("generation_turns_fts still has %d row(s) after DeleteSession", ftsAfter)
	}
}

func TestMessagesOnBranchLongChain(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	projectID, err := db.GetOrCreateProject("/r", "r")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	sid := "long-chain"
	if err := db.CreateSession(sid, projectID, "long chain test", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	const n = 1500
	var prevID int64
	baseTime := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		now := baseTime.Add(time.Duration(i) * time.Second)
		id, err := db.SaveMessage(sid, "user", fmt.Sprintf("msg-%d", i), "plain", now, "", 0, false, prevID)
		if err != nil {
			t.Fatalf("SaveMessage %d: %v", i, err)
		}
		prevID = id
	}

	// MessagesOnBranch from the leaf should return all 1500.
	msgs, err := db.MessagesOnBranch(sid, prevID)
	if err != nil {
		t.Fatalf("MessagesOnBranch: %v", err)
	}
	if len(msgs) != n {
		t.Fatalf("got %d messages, want %d", len(msgs), n)
	}
	for i, m := range msgs {
		if m.Content != fmt.Sprintf("msg-%d", i) {
			t.Fatalf("message %d content = %q, want %q", i, m.Content, fmt.Sprintf("msg-%d", i))
		}
	}
}

func TestListSessionsPagination(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cwd := "/home/user/pp"
	pid, err := d.GetOrCreateProject(cwd, "pp")
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	t0 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		if err := d.CreateSession(fmt.Sprintf("sess_%d", i), pid, "", t0.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}

	// Page size 2 from the top (newest first).
	page1, next1, err := d.ListSessions(context.Background(), cwd, "", 2)
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if len(page1) != 2 || page1[0].SessionID != "sess_4" || page1[1].SessionID != "sess_3" {
		t.Fatalf("page1 = %+v", page1)
	}
	if next1 == "" {
		t.Fatalf("expected nextCursor on page1")
	}
	page2, next2, err := d.ListSessions(context.Background(), cwd, next1, 2)
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if len(page2) != 2 || page2[0].SessionID != "sess_2" || page2[1].SessionID != "sess_1" {
		t.Fatalf("page2 = %+v", page2)
	}
	if next2 == "" {
		t.Fatalf("expected nextCursor on page2")
	}
	page3, next3, err := d.ListSessions(context.Background(), cwd, next2, 2)
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if len(page3) != 1 || page3[0].SessionID != "sess_0" {
		t.Fatalf("page3 = %+v", page3)
	}
	if next3 != "" {
		t.Fatalf("next3 = %q, want empty", next3)
	}

	// Invalid cursor is an error.
	if _, _, err := d.ListSessions(context.Background(), cwd, "not-base64!!!", 2); err == nil {
		t.Fatalf("expected error for invalid cursor")
	}
}

// TestListSessionsNamesTheExternalAgent: a session list says which sessions
// run on an external agent — the binding's title, else its agent name — and
// Marshal's own sessions name none.
func TestListSessionsNamesTheExternalAgent(t *testing.T) {
	d := newTestDB(t)
	defer d.Close()

	cwd := "/home/user/project"
	pid, err := d.GetOrCreateProject(cwd, "project")
	if err != nil {
		t.Fatalf("get or create project: %v", err)
	}
	t0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"sess_titled", "sess_named", "sess_own"} {
		if err := d.CreateSession(id, pid, "", t0); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	if err := d.SaveExternalAgentSession("sess_titled", ExternalAgentSession{Agent: "claude", Title: "Fix the parser"}); err != nil {
		t.Fatalf("save titled binding: %v", err)
	}
	if err := d.SaveExternalAgentSession("sess_named", ExternalAgentSession{Agent: "codex"}); err != nil {
		t.Fatalf("save named binding: %v", err)
	}

	got, _, err := d.ListSessions(context.Background(), cwd, "", 0)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	byID := make(map[string]SessionEntry, len(got))
	for _, e := range got {
		byID[e.SessionID] = e
	}
	if label := byID["sess_titled"].ExternalAgent; label != "Fix the parser" {
		t.Fatalf("external agent = %q, want the binding's title %q", label, "Fix the parser")
	}
	if label := byID["sess_named"].ExternalAgent; label != "codex" {
		t.Fatalf("external agent = %q, want the binding's agent %q", label, "codex")
	}
	if label := byID["sess_own"].ExternalAgent; label != "" {
		t.Fatalf("a Marshal session names external agent %q, want none", label)
	}
}

// TestListSessionsToleratesAnUnreadableBinding: one row whose binding does not
// decode leaves that row's agent empty rather than failing the list.
func TestListSessionsToleratesAnUnreadableBinding(t *testing.T) {
	d := newTestDB(t)
	defer d.Close()

	cwd := "/home/user/project"
	pid, err := d.GetOrCreateProject(cwd, "project")
	if err != nil {
		t.Fatalf("get or create project: %v", err)
	}
	t0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := d.CreateSession("sess_bad", pid, "", t0); err != nil {
		t.Fatalf("create sess_bad: %v", err)
	}
	if _, err := d.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'external_agent', ?)`,
		"sess_bad", "{not json",
	); err != nil {
		t.Fatalf("write unreadable binding: %v", err)
	}

	got, _, err := d.ListSessions(context.Background(), cwd, "", 0)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want the one session (%+v)", len(got), got)
	}
	if got[0].ExternalAgent != "" {
		t.Fatalf("unreadable binding named %q, want none", got[0].ExternalAgent)
	}
}

// TestSessionTitles answers only the titled sessions of one project: an
// untitled session, a missing session and another project's session are left
// out.
func TestSessionTitles(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	projectID, err := db.GetOrCreateProject("/proj-titles", "proj-titles")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	otherProject, err := db.GetOrCreateProject("/proj-other", "proj-other")
	if err != nil {
		t.Fatalf("GetOrCreateProject other: %v", err)
	}
	now := time.Now().UTC()
	for _, s := range []struct {
		id        string
		projectID int64
		title     string
	}{
		{"s1", projectID, "First title"},
		{"s2", projectID, ""},
		{"s3", projectID, "  "},
		{"s4", otherProject, "Other project"},
	} {
		if err := db.CreateSession(s.id, s.projectID, s.title, now); err != nil {
			t.Fatalf("CreateSession %s: %v", s.id, err)
		}
	}

	got, err := db.SessionTitles(projectID, []string{"s1", "s2", "s3", "s4", "missing"})
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	if len(got) != 1 || got["s1"] != "First title" {
		t.Fatalf("SessionTitles = %v, want only s1:First title", got)
	}

	empty, err := db.SessionTitles(projectID, nil)
	if err != nil {
		t.Fatalf("SessionTitles(nil): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("SessionTitles(nil) = %v, want empty", empty)
	}
}

// TestWorkReportRequiresExactSessionAndReportType pins the report lookup: only
// the exact (session_id, id) pair whose message carries the subagent-report
// content type is returned; a wrong session, wrong id or wrong type is an
// unavailable error, never a report.
func TestWorkReportRequiresExactSessionAndReportType(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	now := time.Now().UTC()
	reportID, err := db.SaveMessage(sessionID, "assistant", "the report body", "subagent_report", now, "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage(report) failed: %v", err)
	}
	plainID, err := db.SaveMessage(sessionID, "assistant", "ordinary text", "markdown", now, "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage(plain) failed: %v", err)
	}

	content, err := db.WorkReport(sessionID, reportID)
	if err != nil {
		t.Fatalf("WorkReport(report) failed: %v", err)
	}
	if content != "the report body" {
		t.Fatalf("WorkReport content = %q, want %q", content, "the report body")
	}

	// The right id under a different session is unavailable.
	if _, err := db.WorkReport("other-session", reportID); err == nil {
		t.Fatal("WorkReport with the wrong session returned a report, want an error")
	}
	// A message that is not a subagent report is unavailable.
	if _, err := db.WorkReport(sessionID, plainID); err == nil {
		t.Fatal("WorkReport on a non-report message returned content, want an error")
	}
	// A missing id and an empty session are unavailable.
	if _, err := db.WorkReport(sessionID, reportID+9999); err == nil {
		t.Fatal("WorkReport on a missing id returned content, want an error")
	}
	if _, err := db.WorkReport("", reportID); err == nil {
		t.Fatal("WorkReport with an empty session returned content, want an error")
	}
}
