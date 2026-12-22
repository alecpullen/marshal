package db

import "fmt"

// migrateSkillDrafts (version 11) creates skill_drafts: one persisted /learn
// draft, owned by a session. It checks whether the table already exists so
// re-running the migration is a no-op.
func migrateSkillDrafts(tx execer) error {
	_, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS skill_drafts (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
			status     TEXT NOT NULL,
			revision   INTEGER NOT NULL DEFAULT 1,
			body       TEXT NOT NULL
		)
	`)
	if err != nil {
		return fmt.Errorf("create skill_drafts table: %w", err)
	}
	return nil
}
