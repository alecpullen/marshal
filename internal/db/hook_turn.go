package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// HookTurn holds versioned JSON; Recovery is private, nil after acceptance.
//
// Public is the client-visible record of the turn's hook evaluation. Recovery
// is the harness-private state kept while a completion is blocked (draft,
// pending findings, budget, fingerprints) and cleared on acceptance. Both are
// versioned JSON documents owned by the hooks engine; the storage layer only
// checks that they are well-formed JSON.
type HookTurn struct {
	SessionID     string
	TurnID        string
	UserMessageID int64
	Revision      int64
	Public        json.RawMessage
	Recovery      json.RawMessage
}

// ErrHookRevision indicates stale state, including competing initial writes.
var ErrHookRevision = errors.New("stale hook turn revision")

// migrateHookTurns installs the table and lookup index or aborts migration.
//
// A turn record is scoped to its session and to the user message that opened
// the turn: both references cascade, so checkpoints are retained only as long
// as the owning history. The revision column makes a compare-and-swap a single
// conditional statement.
func migrateHookTurns(tx execer) error {
	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS hook_turns (
			session_id TEXT NOT NULL CHECK (length(session_id) > 0)
				REFERENCES agent_sessions(id) ON DELETE CASCADE,
			turn_id TEXT NOT NULL CHECK (length(turn_id) > 0),
			user_message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			revision INTEGER NOT NULL CHECK (revision > 0),
			public_json TEXT NOT NULL CHECK (length(public_json) > 0),
			recovery_json TEXT,
			PRIMARY KEY (session_id, turn_id)
		)`); err != nil {
		return err
	}
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_hook_turns_session_user
		ON hook_turns(session_id, user_message_id)`)
	return err
}

// validateHookTurn checks identifiers and JSON before any write happens.
func validateHookTurn(t HookTurn) error {
	if t.SessionID == "" {
		return errors.New("hook turn: session id is empty")
	}
	if t.TurnID == "" {
		return errors.New("hook turn: turn id is empty")
	}
	if t.UserMessageID <= 0 {
		return fmt.Errorf("hook turn %s/%s: user message id %d is not positive", t.SessionID, t.TurnID, t.UserMessageID)
	}
	if t.Revision < 0 {
		return fmt.Errorf("hook turn %s/%s: revision %d is negative", t.SessionID, t.TurnID, t.Revision)
	}
	if len(t.Public) == 0 || !json.Valid(t.Public) {
		return fmt.Errorf("hook turn %s/%s: public record is not valid JSON", t.SessionID, t.TurnID)
	}
	if len(t.Recovery) > 0 && !json.Valid(t.Recovery) {
		return fmt.Errorf("hook turn %s/%s: recovery state is not valid JSON", t.SessionID, t.TurnID)
	}
	return nil
}

// SaveHookTurn compares Revision (0 creates), returning the committed revision
// or error. A stale expectation, a competing initial write or a change to the
// originating message binding answers ErrHookRevision.
//
// An empty Recovery stores NULL, which is how a terminal update clears the
// private payload after acceptance. The binding of a turn to its user message
// is verified on insert and immutable afterwards.
func (db *DB) SaveHookTurn(t HookTurn) (int64, error) {
	if db == nil || db.sqlDB == nil {
		return 0, errors.New("hook turn: database is not open")
	}
	if err := validateHookTurn(t); err != nil {
		return 0, err
	}
	recovery := sql.NullString{String: string(t.Recovery), Valid: len(t.Recovery) > 0}

	var committed int64
	err := db.withImmediateTx(context.Background(), "save hook turn", func(tx execer) error {
		if t.Revision == 0 {
			// Ownership is checked on insert; afterwards the binding is
			// immutable and the update matches on the parent in its WHERE, so a
			// deleted or foreign parent is reported as stale revision below.
			var msgSession string
			err := tx.QueryRow(`SELECT session_id FROM messages WHERE id = ?`, t.UserMessageID).Scan(&msgSession)
			if err == sql.ErrNoRows {
				return fmt.Errorf("hook turn %s/%s: user message %d not found", t.SessionID, t.TurnID, t.UserMessageID)
			}
			if err != nil {
				return fmt.Errorf("hook turn %s/%s: look up user message: %w", t.SessionID, t.TurnID, err)
			}
			if msgSession != t.SessionID {
				return fmt.Errorf("hook turn %s/%s: user message %d belongs to session %q", t.SessionID, t.TurnID, t.UserMessageID, msgSession)
			}

			var exists int
			if err := tx.QueryRow(
				`SELECT COUNT(*) FROM hook_turns WHERE session_id = ? AND turn_id = ?`,
				t.SessionID, t.TurnID,
			).Scan(&exists); err != nil {
				return fmt.Errorf("hook turn %s/%s: check existing record: %w", t.SessionID, t.TurnID, err)
			}
			if exists > 0 {
				return ErrHookRevision
			}
			if _, err := tx.Exec(
				`INSERT INTO hook_turns (session_id, turn_id, user_message_id, revision, public_json, recovery_json)
				 VALUES (?, ?, ?, 1, ?, ?)`,
				t.SessionID, t.TurnID, t.UserMessageID, string(t.Public), recovery,
			); err != nil {
				return fmt.Errorf("hook turn %s/%s: insert: %w", t.SessionID, t.TurnID, err)
			}
			committed = 1
			return nil
		}

		res, err := tx.Exec(
			`UPDATE hook_turns
			 SET public_json = ?, recovery_json = ?, revision = revision + 1
			 WHERE session_id = ? AND turn_id = ? AND user_message_id = ? AND revision = ?`,
			string(t.Public), recovery, t.SessionID, t.TurnID, t.UserMessageID, t.Revision,
		)
		if err != nil {
			return fmt.Errorf("hook turn %s/%s: update: %w", t.SessionID, t.TurnID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("hook turn %s/%s: rows affected: %w", t.SessionID, t.TurnID, err)
		}
		if n == 0 {
			return ErrHookRevision
		}
		committed = t.Revision + 1
		return nil
	})
	if err != nil {
		return 0, err
	}
	return committed, nil
}

// HookTurn returns the scoped checkpoint or sql.ErrNoRows. The private
// recovery state is read only here, by explicit session and turn.
func (db *DB) HookTurn(sessionID, turnID string) (HookTurn, error) {
	if db == nil || db.sqlDB == nil {
		return HookTurn{}, errors.New("hook turn: database is not open")
	}
	var t HookTurn
	var public string
	var recovery sql.NullString
	err := db.sqlDB.QueryRow(
		`SELECT session_id, turn_id, user_message_id, revision, public_json, recovery_json
		 FROM hook_turns WHERE session_id = ? AND turn_id = ?`,
		sessionID, turnID,
	).Scan(&t.SessionID, &t.TurnID, &t.UserMessageID, &t.Revision, &public, &recovery)
	if err != nil {
		if err == sql.ErrNoRows {
			return HookTurn{}, sql.ErrNoRows
		}
		return HookTurn{}, fmt.Errorf("read hook turn %s/%s: %w", sessionID, turnID, err)
	}
	t.Public = json.RawMessage(public)
	if recovery.Valid && recovery.String != "" {
		t.Recovery = json.RawMessage(recovery.String)
	}
	return t, nil
}

// HookHistory returns ordered public records only or a read error. Recovery
// state is never selected here, and no bodies are logged. Ordering is by the
// originating user message and then the turn identifier.
func (db *DB) HookHistory(sessionID string) ([]HookTurn, error) {
	if db == nil || db.sqlDB == nil {
		return nil, errors.New("hook turn: database is not open")
	}
	rows, err := db.sqlDB.Query(
		`SELECT session_id, turn_id, user_message_id, revision, public_json
		 FROM hook_turns WHERE session_id = ? ORDER BY user_message_id ASC, turn_id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("read hook history for session %s: %w", sessionID, err)
	}
	defer rows.Close()
	var out []HookTurn
	for rows.Next() {
		var t HookTurn
		var public string
		if err := rows.Scan(&t.SessionID, &t.TurnID, &t.UserMessageID, &t.Revision, &public); err != nil {
			return nil, fmt.Errorf("scan hook history for session %s: %w", sessionID, err)
		}
		t.Public = json.RawMessage(public)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate hook history for session %s: %w", sessionID, err)
	}
	return out, nil
}
