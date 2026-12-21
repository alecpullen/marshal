package db

import (
	"database/sql"
	"fmt"
)

// migrateToolAuditVerification (version 9) adds structured verification
// metadata to turn_tool_audit: the recorded command exit code, the tool-error
// flag, and a safe verification label. A reflection outcome reads these
// instead of the audit's Ok flag (not a test verdict) or its argument-bearing
// summary.
func migrateToolAuditVerification(tx execer) error {
	rows, err := tx.Query("PRAGMA table_info(turn_tool_audit)")
	if err != nil {
		return fmt.Errorf("check turn_tool_audit columns: %w", err)
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("scan table_info: %w", err)
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate table_info: %w", err)
	}
	rows.Close()
	cols := []struct{ name, def string }{
		{"exit_code", "INTEGER"},
		{"failed", "INTEGER NOT NULL DEFAULT 0"},
		{"verification", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range cols {
		if have[c.name] {
			continue
		}
		if _, err := tx.Exec(`ALTER TABLE turn_tool_audit ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return fmt.Errorf("add turn_tool_audit.%s: %w", c.name, err)
		}
	}
	return nil
}
