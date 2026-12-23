package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// SessionInteraction is the mode a conversation was last set to.
type SessionInteraction struct {
	Mode string `json:"mode"`
	Auto bool   `json:"auto,omitempty"`
	// Verify is Ask's leave to run build and test commands.
	Verify bool `json:"verify,omitempty"`
}

// SaveSessionInteraction writes the session's mode under the session_state key
// "session_interaction", replacing the one before it.
func (db *DB) SaveSessionInteraction(sessionID string, i SessionInteraction) error {
	data, err := json.Marshal(i)
	if err != nil {
		return fmt.Errorf("marshal session interaction: %w", err)
	}
	_, err = db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'session_interaction', ?)
		 ON CONFLICT(session_id, key) DO UPDATE SET value=excluded.value`,
		sessionID, string(data),
	)
	if err != nil {
		return fmt.Errorf("save session interaction: %w", err)
	}
	return nil
}

// LoadSessionInteraction reads it; ok is false when the session has none. A
// value that cannot be read back is an error rather than an absence.
func (db *DB) LoadSessionInteraction(sessionID string) (i SessionInteraction, ok bool, err error) {
	row := db.sqlDB.QueryRow(
		`SELECT value FROM session_state WHERE session_id=? AND key='session_interaction'`,
		sessionID,
	)
	var raw string
	if err := row.Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return SessionInteraction{}, false, nil
		}
		return SessionInteraction{}, false, fmt.Errorf("load session interaction: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &i); err != nil {
		return SessionInteraction{}, false, fmt.Errorf("unmarshal session interaction: %w", err)
	}
	return i, true, nil
}

// DeleteSessionInteraction forgets it. Forgetting one that is not there is not
// an error.
func (db *DB) DeleteSessionInteraction(sessionID string) error {
	_, err := db.sqlDB.Exec(
		`DELETE FROM session_state WHERE session_id=? AND key='session_interaction'`,
		sessionID,
	)
	if err != nil {
		return fmt.Errorf("delete session interaction: %w", err)
	}
	return nil
}
