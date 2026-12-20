package db

import (
	"database/sql"
	"fmt"
)

// migrateMessageReflection (version 7) adds reflection_json to messages: the
// validated ReflectionCandidate persisted beside the display entry. The default ''
// parses to no candidate, which is what every existing row holds. It checks
// whether the column already exists so re-running the migration is a no-op.
func migrateMessageReflection(tx execer) error {
	rows, err := tx.Query("PRAGMA table_info(messages)")
	if err != nil {
		return fmt.Errorf("check messages columns: %w", err)
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("scan table_info: %w", err)
		}
		if name == "reflection_json" {
			rows.Close()
			return nil // Column already exists — no-op.
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate table_info: %w", err)
	}
	rows.Close()
	_, err = tx.Exec(`ALTER TABLE messages ADD COLUMN reflection_json TEXT NOT NULL DEFAULT ''`)
	return err
}
