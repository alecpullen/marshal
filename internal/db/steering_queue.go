package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// SaveSteeringQueue writes the messages waiting for a session's next step under
// the session_state key "steering_queue", replacing those before. No messages
// removes the row.
func (db *DB) SaveSteeringQueue(sessionID string, messages []string) error {
	if len(messages) == 0 {
		_, err := db.sqlDB.Exec(
			`DELETE FROM session_state WHERE session_id=? AND key='steering_queue'`,
			sessionID,
		)
		if err != nil {
			return fmt.Errorf("clear steering queue: %w", err)
		}
		return nil
	}
	data, err := json.Marshal(messages)
	if err != nil {
		return fmt.Errorf("marshal steering queue: %w", err)
	}
	_, err = db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'steering_queue', ?)
		 ON CONFLICT(session_id, key) DO UPDATE SET value=excluded.value`,
		sessionID, string(data),
	)
	if err != nil {
		return fmt.Errorf("save steering queue: %w", err)
	}
	return nil
}

// LoadSteeringQueue reads them, oldest first; none is an empty list. A value
// that cannot be read back is an error rather than an absence.
func (db *DB) LoadSteeringQueue(sessionID string) ([]string, error) {
	row := db.sqlDB.QueryRow(
		`SELECT value FROM session_state WHERE session_id=? AND key='steering_queue'`,
		sessionID,
	)
	var raw string
	if err := row.Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return []string{}, nil
		}
		return nil, fmt.Errorf("load steering queue: %w", err)
	}
	var messages []string
	if err := json.Unmarshal([]byte(raw), &messages); err != nil {
		return nil, fmt.Errorf("unmarshal steering queue: %w", err)
	}
	if messages == nil {
		messages = []string{}
	}
	return messages, nil
}
