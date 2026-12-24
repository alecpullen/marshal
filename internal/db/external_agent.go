package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// ExternalAgentSession binds a session to the external agent that runs it.
type ExternalAgentSession struct {
	Agent string `json:"agent"`
	// Title is the agent's title when the session was created, so a list can
	// name it after the entry is renamed or removed.
	Title string `json:"title,omitempty"`
	// SessionID is the agent's own session, empty until it has one.
	SessionID string `json:"sessionId,omitempty"`
	// LastMessageID is the database ID (Message.DBID) of the newest message
	// the engine wrote for it. An in-memory ID would not survive a restart.
	LastMessageID int64 `json:"lastMessageId,omitempty"`
}

// SaveExternalAgentSession writes the binding.
func (db *DB) SaveExternalAgentSession(sessionID string, e ExternalAgentSession) error {
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal external agent session: %w", err)
	}
	_, err = db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'external_agent', ?)
		 ON CONFLICT(session_id, key) DO UPDATE SET value=excluded.value`,
		sessionID, string(data),
	)
	if err != nil {
		return fmt.Errorf("save external agent session: %w", err)
	}
	return nil
}

// SaveExternalAgentOptions writes the person's chosen agent options for a
// session: option id to value, under a key of their own so a running turn's
// binding write cannot lose them.
func (db *DB) SaveExternalAgentOptions(sessionID string, options map[string]string) error {
	if options == nil {
		options = map[string]string{}
	}
	data, err := json.Marshal(options)
	if err != nil {
		return fmt.Errorf("marshal external agent options: %w", err)
	}
	_, err = db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'external_agent_options', ?)
		 ON CONFLICT(session_id, key) DO UPDATE SET value=excluded.value`,
		sessionID, string(data),
	)
	if err != nil {
		return fmt.Errorf("save external agent options: %w", err)
	}
	return nil
}

// LoadExternalAgentOptions reads the session's chosen agent options. A session
// with none answers an empty map.
func (db *DB) LoadExternalAgentOptions(sessionID string) (map[string]string, error) {
	row := db.sqlDB.QueryRow(
		`SELECT value FROM session_state WHERE session_id=? AND key='external_agent_options'`,
		sessionID,
	)
	var raw string
	if err := row.Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("load external agent options: %w", err)
	}
	var stored map[string]string
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return nil, fmt.Errorf("unmarshal external agent options: %w", err)
	}
	if stored == nil {
		stored = map[string]string{}
	}
	return stored, nil
}

// SaveExternalAgentProject writes the project a session's external agent works
// for, under a key of its own so a running turn's binding write cannot lose it.
func (db *DB) SaveExternalAgentProject(sessionID, root string) error {
	data, err := json.Marshal(root)
	if err != nil {
		return fmt.Errorf("marshal external agent project: %w", err)
	}
	_, err = db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'external_agent_project', ?)
		 ON CONFLICT(session_id, key) DO UPDATE SET value=excluded.value`,
		sessionID, string(data),
	)
	if err != nil {
		return fmt.Errorf("save external agent project: %w", err)
	}
	return nil
}

// LoadExternalAgentProject reads it. A session with none answers "".
func (db *DB) LoadExternalAgentProject(sessionID string) (string, error) {
	row := db.sqlDB.QueryRow(
		`SELECT value FROM session_state WHERE session_id=? AND key='external_agent_project'`,
		sessionID,
	)
	var raw string
	if err := row.Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", fmt.Errorf("load external agent project: %w", err)
	}
	var stored string
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return "", fmt.Errorf("unmarshal external agent project: %w", err)
	}
	return stored, nil
}

// LoadExternalAgentSession reads it; ok is false when the session has none. A
// value that cannot be read back is an error, not a missing binding: a session
// that loses its agent must not quietly run on Marshal's own.
func (db *DB) LoadExternalAgentSession(sessionID string) (e ExternalAgentSession, ok bool, err error) {
	row := db.sqlDB.QueryRow(
		`SELECT value FROM session_state WHERE session_id=? AND key='external_agent'`,
		sessionID,
	)
	var raw string
	if err := row.Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return ExternalAgentSession{}, false, nil
		}
		return ExternalAgentSession{}, false, fmt.Errorf("load external agent session: %w", err)
	}
	var stored ExternalAgentSession
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return ExternalAgentSession{}, false, fmt.Errorf("unmarshal external agent session: %w", err)
	}
	return stored, true, nil
}
