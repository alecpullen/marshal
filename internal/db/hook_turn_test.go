package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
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
