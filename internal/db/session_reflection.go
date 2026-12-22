package db

import (
	"database/sql"
	"fmt"
	"time"
)

// SaveReflectionMessage inserts the Reflection message and moves the session's
// branch tip to it in one transaction, returning the new row id.
// reflectionJSON is the marshalled session.ReflectionCandidate. An insert or
// tip-update failure rolls the transaction back, so no row is written and the
// stored branch tip is unchanged. The single-connection pool makes the one
// transaction the whole write.
func (db *DB) SaveReflectionMessage(sessionID, content string, createdAt time.Time, parentID int64, reflectionJSON string) (int64, error) {
	tx, err := db.sqlDB.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin save reflection message: %w", err)
	}
	defer tx.Rollback()

	var parentArg sql.NullInt64
	if parentID > 0 {
		parentArg = sql.NullInt64{Int64: parentID, Valid: true}
	}
	res, err := tx.Exec(
		`INSERT INTO messages (session_id, role, content, content_type, reasoning, think_duration_ms, created_at, final, parent_id, step_seq, images_json, reflection_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, "system", content, "reflection", nil, nil, createdAt.UTC().Format(time.RFC3339), 0, parentArg, nil, "", reflectionJSON,
	)
	if err != nil {
		return 0, fmt.Errorf("insert reflection message: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("reflection last insert id: %w", err)
	}
	if _, err := tx.Exec(`UPDATE agent_sessions SET leaf_message_id = ?, branch_emptied = 0 WHERE id = ?`, id, sessionID); err != nil {
		return 0, fmt.Errorf("set reflection branch tip: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit reflection message: %w", err)
	}
	return id, nil
}

// ReflectionRow is one stored Reflection message's validated candidate, read back
// so a proposal the host ledger never committed reconciles from the durable entry.
type ReflectionRow struct {
	MessageID      int64
	SessionID      string
	CreatedAt      time.Time
	ReflectionJSON string
}

// LoadReflectionRows returns the session's Reflection messages, newest first.
func (db *DB) LoadReflectionRows(sessionID string) ([]ReflectionRow, error) {
	rows, err := db.sqlDB.Query(
		`SELECT id, session_id, created_at, reflection_json FROM messages
		 WHERE session_id = ? AND content_type = 'reflection'
		 ORDER BY id DESC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("query reflection rows: %w", err)
	}
	defer rows.Close()
	var out []ReflectionRow
	for rows.Next() {
		var row ReflectionRow
		var created string
		if err := rows.Scan(&row.MessageID, &row.SessionID, &created, &row.ReflectionJSON); err != nil {
			return nil, fmt.Errorf("scan reflection row: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339, created)
		if err != nil {
			return nil, fmt.Errorf("parse reflection created_at: %w", err)
		}
		row.CreatedAt = parsed.UTC()
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reflection rows: %w", err)
	}
	return out, nil
}
