package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// SessionRouting is the routing a session was started with: the model and
// thinking effort, the profile, the per-role presets and the role its own
// turns run as. It is kept with the session so that restoring the session —
// after a daemon or child restart, or a park and resume — runs it on the route
// it began with, not on the host's defaults.
type SessionRouting struct {
	Model     string            `json:"model,omitempty"`
	Thinking  string            `json:"thinking,omitempty"`
	Profile   string            `json:"profile,omitempty"`
	Overrides map[string]string `json:"overrides,omitempty"`
	Role      string            `json:"role,omitempty"`
}

// SaveSessionRouting writes the session's routing.
func (db *DB) SaveSessionRouting(sessionID string, r SessionRouting) error {
	data, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("marshal session routing: %w", err)
	}
	_, err = db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'session_routing', ?)
		 ON CONFLICT(session_id, key) DO UPDATE SET value=excluded.value`,
		sessionID, string(data),
	)
	if err != nil {
		return fmt.Errorf("save session routing: %w", err)
	}
	return nil
}

// LoadSessionRouting reads it; ok is false when the session has none. A value
// that cannot be read back is an error rather than an absence: a session must
// not quietly fall back to the host's default model.
func (db *DB) LoadSessionRouting(sessionID string) (r SessionRouting, ok bool, err error) {
	row := db.sqlDB.QueryRow(
		`SELECT value FROM session_state WHERE session_id=? AND key='session_routing'`,
		sessionID,
	)
	var raw string
	if err := row.Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return SessionRouting{}, false, nil
		}
		return SessionRouting{}, false, fmt.Errorf("load session routing: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return SessionRouting{}, false, fmt.Errorf("unmarshal session routing: %w", err)
	}
	return r, true, nil
}
