package session

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/db"
)

func TestIsHarnessNotice(t *testing.T) {
	if IsHarnessNotice(nil) {
		t.Fatal("nil is not a harness notice")
	}
	if !IsHarnessNotice(&Message{Role: RoleSystem, ContentType: ContentTypeHarnessNotice, Content: "anything"}) {
		t.Fatal("ContentTypeHarnessNotice must be a harness notice")
	}
	openings := []string{
		"Pre-write snapshot unavailable in /ws",
		"Pre-write snapshot not recorded for /ws",
		"Turn-start snapshot unavailable in /ws",
		"Turn-start snapshot not recorded for /ws",
		"Snapshot maintenance unavailable in /ws",
		"Restarting on a new build",
		"A new marshal build could not start (err)",
	}
	for _, text := range openings {
		for _, ct := range []ContentType{ContentTypePlain, ""} {
			if !IsHarnessNotice(&Message{Role: RoleSystem, ContentType: ct, Content: text}) {
				t.Errorf("stored notice %q (type %q) was not recognised", text, ct)
			}
		}
	}
	if IsHarnessNotice(&Message{Role: RoleUser, ContentType: ContentTypePlain, Content: "Pre-write snapshot unavailable in /ws"}) {
		t.Error("a user message with a notice's text is not a harness notice")
	}
	if IsHarnessNotice(&Message{Role: RoleSystem, ContentType: ContentTypePlain, Content: "rolled back"}) {
		t.Error("a plain system message is not a harness notice")
	}
}

func TestLatestNarrationLine(t *testing.T) {
	s := newTestState()

	if got := s.LatestNarrationLine(); got != "" {
		t.Fatalf("empty session: got %q, want \"\"", got)
	}

	s.AddMessage(RoleAssistant, "first narration", ContentTypeNarration)
	s.AddMessage(RoleAssistant, "plain answer", ContentTypePlain)
	if got := s.LatestNarrationLine(); got != "first narration" {
		t.Fatalf("got %q, want %q", got, "first narration")
	}

	s.AddMessage(RoleAssistant, "second narration\nwith detail", ContentTypeNarration)
	if got := s.LatestNarrationLine(); got != "second narration" {
		t.Fatalf("multi-line: got %q, want first line only", got)
	}
}

// TestAppendMessageSteppedNoCollisionAfterDBFailure pins the in-memory id
// invariant: ids must stay strictly monotonic and disjoint even when a message
// that could not be persisted is followed by one whose SQLite rowid has already
// been handed out.
//
// The failure mode: an unpersisted message takes the transient counter's id, and
// because a failed insert consumes no rowid, the NEXT successful insert can
// return that same number. Taking the rowid as the in-memory id then overwrites
// the existing msgByID entry and, when that entry is the leaf, records
// parentOf[id] == id — a self-cycle in the transcript tree.
func TestAppendMessageSteppedNoCollisionAfterDBFailure(t *testing.T) {
	dbConn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = dbConn.Close() })
	if err := dbConn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("get or create project: %v", err)
	}
	const sessionID = "collision-sess"
	if err := dbConn.CreateSession(sessionID, projectID, "", time.Unix(100, 0)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{DB: dbConn, SessionID: sessionID, Logger: logger})

	// The first message persists and takes SQLite's first rowid.
	s.AddMessage(RoleUser, "first", ContentTypePlain)

	// A message whose write fails degrades to the transient counter. Clearing
	// the session id is exactly that path: persistenceEnabled() turns false and
	// no write is attempted, so the rowid the insert would have consumed is
	// still free for the next message.
	s.sessionID = ""
	s.AddMessage(RoleAssistant, "unpersisted", ContentTypePlain)
	s.sessionID = sessionID

	// The next successful insert therefore returns the rowid the degraded
	// message was given.
	s.AddMessage(RoleUser, "third", ContentTypePlain)

	msgs := s.Messages()
	if len(msgs) != 3 {
		t.Fatalf("message count = %d, want 3", len(msgs))
	}
	seen := make(map[int64]string, len(msgs))
	for _, m := range msgs {
		if prev, ok := seen[m.ID]; ok {
			t.Fatalf("message %q reused in-memory id %d already held by %q", m.Content, m.ID, prev)
		}
		seen[m.ID] = m.Content
	}
	for _, m := range msgs {
		if m.ParentID == m.ID {
			t.Fatalf("message %q (id %d) is its own parent: parentOf[id] == id", m.Content, m.ID)
		}
	}

	// The tree stays acyclic and reaches every message.
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.msgByID {
		steps := 0
		for cur := id; cur != 0; cur = s.parentOf[cur] {
			steps++
			if steps > len(s.msgByID) {
				t.Fatalf("parentOf cycle reachable from id %d", id)
			}
		}
	}
	if len(s.msgByID) != 3 {
		t.Fatalf("msgByID holds %d entries, want 3 distinct messages", len(s.msgByID))
	}
	if got := s.leafID; got != msgs[len(msgs)-1].ID {
		t.Fatalf("leafID = %d, want the newest message %d", got, msgs[len(msgs)-1].ID)
	}
	if got := s.parentOf[s.leafID]; got != msgs[1].ID {
		t.Fatalf("leaf parent = %d, want the preceding message %d", got, msgs[1].ID)
	}
}
