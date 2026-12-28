package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// hookTurnFixture creates a project, a session and a user message to anchor
// hook turn records.
func hookTurnFixture(t *testing.T, d *DB, sessionID string) int64 {
	t.Helper()
	projectID, err := d.GetOrCreateProject("/repo-"+sessionID, "repo-"+sessionID)
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := d.CreateSession(sessionID, projectID, "hooks", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession(%s): %v", sessionID, err)
	}
	msgID, err := d.SaveMessage(sessionID, "user", "do the task", "text", time.Now().UTC(), "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	return msgID
}

func TestHookTurnMigration(t *testing.T) {
	t.Run("empty store", func(t *testing.T) {
		d, err := Open(":memory:")
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer d.Close()
		if err := d.Migrate(); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		var name string
		if err := d.sqlDB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='hook_turns'`).Scan(&name); err != nil {
			t.Fatalf("hook_turns table missing: %v", err)
		}
		var idx string
		if err := d.sqlDB.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_hook_turns_session_user'`).Scan(&idx); err != nil {
			t.Fatalf("lookup index missing: %v", err)
		}
		var version int
		if err := d.sqlDB.QueryRow(`SELECT version FROM schema_migrations WHERE version = ?`, len(migrations)).Scan(&version); err != nil {
			t.Fatalf("hook turn migration not recorded at version %d: %v", len(migrations), err)
		}
	})

	t.Run("upgraded store keeps audit rows", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "marshal.db")
		d, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		// Build the previous schema: base tables plus every migration but the
		// last one, and record those versions.
		if _, err := d.sqlDB.Exec(schema); err != nil {
			t.Fatalf("apply schema: %v", err)
		}
		tx, err := d.sqlDB.Begin()
		if err != nil {
			t.Fatalf("begin pre-upgrade: %v", err)
		}
		for i := 1; i < len(migrations); i++ {
			if err := migrations[i-1](tx); err != nil {
				tx.Rollback()
				t.Fatalf("apply migration %d: %v", i, err)
			}
			if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, i); err != nil {
				tx.Rollback()
				t.Fatalf("record version %d: %v", i, err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit pre-upgrade: %v", err)
		}
		// The pre-upgrade database has no hook_turns table yet, but it has an
		// existing audit row from the hooks-free path.
		if _, err := d.sqlDB.Exec(
			`INSERT INTO projects (root_path, name, created_at, updated_at) VALUES ('/repo-upgrade', 'repo', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		); err != nil {
			t.Fatalf("project: %v", err)
		}
		if _, err := d.sqlDB.Exec(
			`INSERT INTO agent_sessions (id, project_id, started_at) VALUES ('s-old', 1, '2026-01-01T00:00:00Z')`,
		); err != nil {
			t.Fatalf("session: %v", err)
		}
		res, err := d.sqlDB.Exec(
			`INSERT INTO messages (session_id, role, content, created_at, final) VALUES ('s-old', 'assistant', 'answer', '2026-01-01T00:00:00Z', 1)`,
		)
		if err != nil {
			t.Fatalf("message: %v", err)
		}
		msgID, err := res.LastInsertId()
		if err != nil {
			t.Fatalf("message id: %v", err)
		}
		if _, err := d.sqlDB.Exec(
			`INSERT INTO turn_tool_audit (session_id, message_db_id, seq, tool, summary, ok, tokens, content, failed, verification)
			 VALUES ('s-old', ?, 1, 'file.read', 'a.go', 1, 12, '', 0, '')`, msgID,
		); err != nil {
			t.Fatalf("seed audit: %v", err)
		}

		if err := d.Migrate(); err != nil {
			t.Fatalf("Migrate upgrade: %v", err)
		}
		if _, err := d.sqlDB.Exec(`SELECT 1 FROM hook_turns`); err != nil {
			t.Fatalf("hook_turns not created by upgrade: %v", err)
		}
		audit, err := d.LoadTurnToolAudit("s-old", msgID)
		if err != nil {
			t.Fatalf("LoadTurnToolAudit after upgrade: %v", err)
		}
		if len(audit) != 1 || audit[0].Tool != "file.read" {
			t.Fatalf("audit rows changed by upgrade: %+v", audit)
		}
		d.Close()

		// Twice-migrated: opening again records nothing new and leaves the
		// existing rows intact.
		d2, err := Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer d2.Close()
		if err := d2.Migrate(); err != nil {
			t.Fatalf("second Migrate: %v", err)
		}
		var recorded int
		if err := d2.sqlDB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&recorded); err != nil {
			t.Fatalf("count migrations: %v", err)
		}
		if recorded != len(migrations) {
			t.Fatalf("recorded %d migrations, want %d", recorded, len(migrations))
		}
		audit, err = d2.LoadTurnToolAudit("s-old", msgID)
		if err != nil {
			t.Fatalf("LoadTurnToolAudit after second migrate: %v", err)
		}
		if len(audit) != 1 {
			t.Fatalf("audit rows after second migrate = %d, want 1", len(audit))
		}
	})
}

func TestHookTurnRetention(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "marshal.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s1 := "session-one"
	s2 := "session-two"
	m1 := hookTurnFixture(t, d, s1)
	m2, err := d.SaveMessage(s1, "user", "second task", "text", time.Now().UTC(), "", 0, false, 0)
	if err != nil {
		t.Fatalf("save second message: %v", err)
	}
	m3 := hookTurnFixture(t, d, s2)

	create := func(session, turn string, msg int64) {
		t.Helper()
		if _, err := d.SaveHookTurn(HookTurn{
			SessionID:     session,
			TurnID:        turn,
			UserMessageID: msg,
			Revision:      0,
			Public:        json.RawMessage(`{"version":1}`),
		}); err != nil {
			t.Fatalf("SaveHookTurn(%s/%s): %v", session, turn, err)
		}
	}
	create(s1, "t1", m1)
	create(s1, "t2", m2)
	create(s2, "t1", m3)

	// Removing the originating user message removes its checkpoint only.
	if _, err := d.sqlDB.Exec(`DELETE FROM messages WHERE id = ?`, m1); err != nil {
		t.Fatalf("delete message: %v", err)
	}
	if _, err := d.HookTurn(s1, "t1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("HookTurn after parent delete: err = %v, want sql.ErrNoRows", err)
	}
	if _, err := d.HookTurn(s1, "t2"); err != nil {
		t.Fatalf("sibling turn lost with parent: %v", err)
	}
	if _, err := d.HookTurn(s2, "t1"); err != nil {
		t.Fatalf("other session turn lost with parent: %v", err)
	}

	// Removing the session removes its remaining checkpoints and leaves the
	// other session alone.
	if _, err := d.sqlDB.Exec(`DELETE FROM agent_sessions WHERE id = ?`, s2); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := d.HookTurn(s2, "t1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("HookTurn after session delete: err = %v, want sql.ErrNoRows", err)
	}
	if _, err := d.HookTurn(s1, "t2"); err != nil {
		t.Fatalf("surviving session turn lost: %v", err)
	}
}

func TestHookTurnCAS(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "marshal.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s1 := "session-cas"
	m1 := hookTurnFixture(t, d, s1)
	foreignSession := "session-foreign"
	mForeign := hookTurnFixture(t, d, foreignSession)

	base := HookTurn{
		SessionID:     s1,
		TurnID:        "turn-1",
		UserMessageID: m1,
		Revision:      0,
		Public:        json.RawMessage(`{"version":1,"status":"pending"}`),
		Recovery:      json.RawMessage(`{"draft":"wip"}`),
	}
	rev, err := d.SaveHookTurn(base)
	if err != nil {
		t.Fatalf("initial create: %v", err)
	}
	if rev != 1 {
		t.Fatalf("initial revision = %d, want 1", rev)
	}

	// Stale creation: a competing write at revision zero is rejected.
	stale := base
	stale.Public = json.RawMessage(`{"version":1,"status":"other"}`)
	if _, err := d.SaveHookTurn(stale); !errors.Is(err, ErrHookRevision) {
		t.Fatalf("stale create err = %v, want ErrHookRevision", err)
	}

	// Racing two updates from the same revision: exactly one succeeds.
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	revs := make([]int64, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			next := base
			next.Revision = 1
			next.Public = json.RawMessage(`{"version":1,"status":"race-` + string(rune('a'+i)) + `"}`)
			revs[i], errs[i] = d.SaveHookTurn(next)
		}(i)
	}
	close(start)
	wg.Wait()
	successes, conflicts := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			successes++
			if revs[i] != 2 {
				t.Fatalf("winner revision = %d, want 2", revs[i])
			}
		case errors.Is(err, ErrHookRevision):
			conflicts++
		default:
			t.Fatalf("unexpected race error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("race results: %d successes, %d conflicts; want 1 and 1", successes, conflicts)
	}

	// Updating past the committed revision is stale, not an error to retry.
	missing := base
	missing.Revision = 5
	if _, err := d.SaveHookTurn(missing); !errors.Is(err, ErrHookRevision) {
		t.Fatalf("future revision err = %v, want ErrHookRevision", err)
	}
	// Missing expected row is also stale.
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-absent", UserMessageID: m1, Revision: 1,
		Public: json.RawMessage(`{"version":1}`),
	}); !errors.Is(err, ErrHookRevision) {
		t.Fatalf("missing row update err = %v, want ErrHookRevision", err)
	}

	// A foreign user message is rejected and cannot be bound.
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-foreign", UserMessageID: mForeign, Revision: 0,
		Public: json.RawMessage(`{"version":1}`),
	}); err == nil {
		t.Fatalf("foreign message accepted")
	}
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-foreign", UserMessageID: 999999, Revision: 0,
		Public: json.RawMessage(`{"version":1}`),
	}); err == nil {
		t.Fatalf("nonexistent message accepted")
	}
	// The parent binding is immutable: an update naming another session's
	// message matches no row and reports stale revision, not a foreign error.
	rebind := base
	rebind.Revision = 2
	rebind.UserMessageID = mForeign
	if _, err := d.SaveHookTurn(rebind); !errors.Is(err, ErrHookRevision) {
		t.Fatalf("rebinding an existing turn's parent err = %v, want ErrHookRevision", err)
	}
	// A deleted parent cascades the row away, so a retained revision is stale.
	goneMsg, err := d.SaveMessage(s1, "user", "soon deleted", "text", time.Now().UTC(), "", 0, false, 0)
	if err != nil {
		t.Fatalf("save deletable message: %v", err)
	}
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-gone", UserMessageID: goneMsg, Revision: 0,
		Public: json.RawMessage(`{"version":1}`),
	}); err != nil {
		t.Fatalf("create turn-gone: %v", err)
	}
	if _, err := d.sqlDB.Exec(`DELETE FROM messages WHERE id = ?`, goneMsg); err != nil {
		t.Fatalf("delete parent message: %v", err)
	}
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-gone", UserMessageID: goneMsg, Revision: 1,
		Public: json.RawMessage(`{"version":1,"status":"done"}`),
	}); !errors.Is(err, ErrHookRevision) {
		t.Fatalf("update after parent delete err = %v, want ErrHookRevision", err)
	}
	// A foreign message cannot be used to create a turn.
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-foreign", UserMessageID: mForeign, Revision: 0,
		Public: json.RawMessage(`{"version":1}`),
	}); err == nil {
		t.Fatalf("foreign message accepted")
	}

	// Validation happens before any write.
	for name, bad := range map[string]HookTurn{
		"empty session": {SessionID: "", TurnID: "t", UserMessageID: m1, Public: json.RawMessage(`{}`)},
		"empty turn":    {SessionID: s1, TurnID: "", UserMessageID: m1, Public: json.RawMessage(`{}`)},
		"zero message":  {SessionID: s1, TurnID: "t", UserMessageID: 0, Public: json.RawMessage(`{}`)},
		"negative rev":  {SessionID: s1, TurnID: "t", UserMessageID: m1, Revision: -1, Public: json.RawMessage(`{}`)},
		"bad public":    {SessionID: s1, TurnID: "t", UserMessageID: m1, Public: json.RawMessage(`{not json`)},
		"empty public":  {SessionID: s1, TurnID: "t", UserMessageID: m1, Public: nil},
		"bad recovery":  {SessionID: s1, TurnID: "t", UserMessageID: m1, Public: json.RawMessage(`{}`), Recovery: json.RawMessage(`{oops`)},
	} {
		if _, err := d.SaveHookTurn(bad); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if _, err := d.HookTurn(s1, "t"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("rejected write left a row behind: %v", err)
	}
}

func TestHookHistoryPrivacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := d.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s1 := "session-a"
	s2 := "session-b"
	m1 := hookTurnFixture(t, d, s1)
	m2, err := d.SaveMessage(s1, "user", "later turn", "text", time.Now().UTC(), "", 0, false, 0)
	if err != nil {
		t.Fatalf("save message m2: %v", err)
	}
	mOther := hookTurnFixture(t, d, s2)

	const draftSentinel = "DRAFT-SENTINEL-9f3c"
	recovery := json.RawMessage(`{"draft":"` + draftSentinel + `","budget":{"used":0,"limit":1}}`)

	// Two turns on one message order by turn ID; a later message sorts after.
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-b", UserMessageID: m1, Public: json.RawMessage(`{"version":1,"turn":"b"}`),
	}); err != nil {
		t.Fatalf("create turn-b: %v", err)
	}
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-a", UserMessageID: m1, Public: json.RawMessage(`{"version":1,"turn":"a"}`), Recovery: recovery,
	}); err != nil {
		t.Fatalf("create turn-a: %v", err)
	}
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-z", UserMessageID: m2, Public: json.RawMessage(`{"version":1,"turn":"z"}`),
	}); err != nil {
		t.Fatalf("create turn-z: %v", err)
	}
	// Identical turn ID in a separate session stays isolated.
	if _, err := d.SaveHookTurn(HookTurn{
		SessionID: s2, TurnID: "turn-a", UserMessageID: mOther, Public: json.RawMessage(`{"version":1,"turn":"other"}`),
	}); err != nil {
		t.Fatalf("create other session turn: %v", err)
	}
	d.Close()

	// Reopen: everything persisted across a fresh handle.
	d2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer d2.Close()
	if err := d2.Migrate(); err != nil {
		t.Fatalf("Migrate after reopen: %v", err)
	}

	full, err := d2.HookTurn(s1, "turn-a")
	if err != nil {
		t.Fatalf("HookTurn(s1, turn-a): %v", err)
	}
	if string(full.Recovery) != string(recovery) {
		t.Fatalf("recovery = %s, want %s", full.Recovery, recovery)
	}
	if full.Revision != 1 || full.UserMessageID != m1 {
		t.Fatalf("scoped read = %+v", full)
	}
	other, err := d2.HookTurn(s2, "turn-a")
	if err != nil {
		t.Fatalf("HookTurn(s2, turn-a): %v", err)
	}
	if other.UserMessageID != mOther || strings.Contains(string(other.Public), `"turn":"a"`) {
		t.Fatalf("sessions share a record: %+v", other)
	}
	if _, err := d2.HookTurn(s1, "absent"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing row err = %v, want sql.ErrNoRows", err)
	}
	// Bad JSON is rejected before any write, and leaves no row behind.
	if _, err := d2.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-bad", UserMessageID: m1,
		Public: json.RawMessage(`{not json`),
	}); err == nil {
		t.Fatalf("bad public JSON accepted")
	}
	if _, err := d2.SaveHookTurn(HookTurn{
		SessionID: s1, TurnID: "turn-bad", UserMessageID: m1,
		Public: json.RawMessage(`{}`), Recovery: json.RawMessage(`{oops`),
	}); err == nil {
		t.Fatalf("bad recovery JSON accepted")
	}
	if _, err := d2.HookTurn(s1, "turn-bad"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("bad JSON write left a row: %v", err)
	}

	history, err := d2.HookHistory(s1)
	if err != nil {
		t.Fatalf("HookHistory: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("history len = %d, want 3", len(history))
	}
	gotOrder := []string{history[0].TurnID, history[1].TurnID, history[2].TurnID}
	wantOrder := []string{"turn-a", "turn-b", "turn-z"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("history order = %v, want %v", gotOrder, wantOrder)
		}
	}
	for _, rec := range history {
		if rec.SessionID != s1 {
			t.Fatalf("history leaked session %q", rec.SessionID)
		}
		if len(rec.Recovery) != 0 {
			t.Fatalf("history exposes recovery state: %s", rec.Recovery)
		}
		if strings.Contains(string(rec.Public), draftSentinel) {
			t.Fatalf("draft sentinel in public record: %s", rec.Public)
		}
	}
	history2, err := d2.HookHistory(s2)
	if err != nil {
		t.Fatalf("HookHistory(s2): %v", err)
	}
	if len(history2) != 1 || history2[0].TurnID != "turn-a" {
		t.Fatalf("history for s2 = %+v", history2)
	}

	// A terminal update with no recovery payload clears the private state.
	terminal := full
	terminal.Revision = full.Revision
	terminal.Public = json.RawMessage(`{"version":1,"turn":"a","status":"passed"}`)
	terminal.Recovery = nil
	rev, err := d2.SaveHookTurn(terminal)
	if err != nil {
		t.Fatalf("terminal update: %v", err)
	}
	if rev != 2 {
		t.Fatalf("terminal revision = %d, want 2", rev)
	}
	cleared, err := d2.HookTurn(s1, "turn-a")
	if err != nil {
		t.Fatalf("HookTurn after terminal: %v", err)
	}
	if len(cleared.Recovery) != 0 {
		t.Fatalf("recovery not cleared after acceptance: %s", cleared.Recovery)
	}
	var raw sql.NullString
	if err := d2.sqlDB.QueryRow(`SELECT recovery_json FROM hook_turns WHERE session_id = ? AND turn_id = ?`, s1, "turn-a").Scan(&raw); err != nil {
		t.Fatalf("read raw recovery: %v", err)
	}
	if raw.Valid {
		t.Fatalf("recovery_json = %q, want NULL", raw.String)
	}
}
