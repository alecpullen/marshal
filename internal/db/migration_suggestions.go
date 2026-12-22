package db

import (
	"database/sql"
	"fmt"
)

// migrateProjectSuggestions (version 12) creates project_suggestions and its two
// indexes. It reads PRAGMA table_info(project_suggestions) and returns nil when
// the table already exists, so re-running it is a no-op — the guard shape
// migrationToolAuditAddContent uses
// (internal/db/migration_toolaudit.go:40-64).
func migrateProjectSuggestions(tx execer) error {
	rows, err := tx.Query("PRAGMA table_info(project_suggestions)")
	if err != nil {
		return fmt.Errorf("check project_suggestions columns: %w", err)
	}
	exists := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("scan table_info: %w", err)
		}
		exists = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate table_info: %w", err)
	}
	rows.Close()
	if exists {
		return nil
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS project_suggestions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		original_hash TEXT NOT NULL,
		original_lesson TEXT NOT NULL,
		lesson TEXT NOT NULL,
		kind TEXT NOT NULL DEFAULT 'fact',
		state TEXT NOT NULL DEFAULT 'pending',
		revision INTEGER NOT NULL DEFAULT 1,
		sources_json TEXT NOT NULL DEFAULT '[]',
		memory_id INTEGER NOT NULL DEFAULT 0,
		before_memory_json TEXT NOT NULL DEFAULT '',
		after_memory_json TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		resolved_at TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		return fmt.Errorf("create project_suggestions: %w", err)
	}
	if _, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_project_suggestions_hash ON project_suggestions(project_id, original_hash)`); err != nil {
		return fmt.Errorf("create project_suggestions hash index: %w", err)
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_project_suggestions_state ON project_suggestions(project_id, state)`); err != nil {
		return fmt.Errorf("create project_suggestions state index: %w", err)
	}
	return nil
}
