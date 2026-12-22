package preferences

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// execer is the statement subset a schema migration needs. *sql.Tx and the
// connection adapter below both satisfy it: the same function body runs inside
// the ledger's own BEGIN IMMEDIATE transaction and inside a test's *sql.Tx.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// connExecer adapts one *sql.Conn to execer, binding a context that the
// context-free interface has nowhere to carry.
type connExecer struct {
	ctx  context.Context
	conn *sql.Conn
}

func (c connExecer) Exec(query string, args ...any) (sql.Result, error) {
	return c.conn.ExecContext(c.ctx, query, args...)
}

func (c connExecer) Query(query string, args ...any) (*sql.Rows, error) {
	return c.conn.QueryContext(c.ctx, query, args...)
}

func (c connExecer) QueryRow(query string, args ...any) *sql.Row {
	return c.conn.QueryRowContext(c.ctx, query, args...)
}

// withImmediateTx runs fn inside one `BEGIN IMMEDIATE` transaction on the
// ledger's single connection and commits it, rolling back on any error or panic.
// IMMEDIATE takes SQLite's write lock at BEGIN, so two processes (and two
// goroutines) doing read-then-write work serialize at the start instead of both
// reading stale state and then failing to upgrade a deferred read lock.
func withImmediateTx(ctx context.Context, db *sql.DB, what string, fn func(execer) error) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("%s: acquire connection: %w", what, err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("%s: begin immediate transaction: %w", what, err)
	}
	committed := false
	defer func() {
		if !committed {
			// Roll back on the same connection, with a fresh context: the
			// caller's may be what failed.
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	if err := fn(connExecer{ctx: ctx, conn: conn}); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("%s: commit: %w", what, err)
	}
	committed = true
	return nil
}

// openLedgerDB opens the ledger's own SQLite file with one connection and a
// busy timeout. The parent directory is created when it is missing, so the path
// config.PreferenceLedgerPath names always opens.
func openLedgerDB(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("open preferences ledger: empty path")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("preferences ledger dir: %w", err)
		}
	}
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open preferences ledger: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if _, err := sqlDB.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("PRAGMA busy_timeout: %w", err)
	}
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping preferences ledger: %w", err)
	}
	return sqlDB, nil
}

// ledgerMigrations is the ledger's own versioned schema list. Version 1 creates
// every table and index; the project database's migrations list is untouched.
var ledgerMigrations = []func(execer) error{
	migrateLedgerV1,
}

func migrateLedgerV1(tx execer) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS preferences (
			id TEXT PRIMARY KEY,
			state TEXT NOT NULL,
			origin TEXT NOT NULL,
			text TEXT NOT NULL DEFAULT '',
			original_text TEXT NOT NULL DEFAULT '',
			rationale TEXT NOT NULL DEFAULT '',
			fingerprint TEXT NOT NULL,
			revision INTEGER NOT NULL,
			project_id INTEGER NOT NULL DEFAULT 0,
			session_id TEXT NOT NULL DEFAULT '',
			reflection_id TEXT NOT NULL DEFAULT '',
			candidate_index INTEGER NOT NULL DEFAULT 0,
			sources_json TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			resolved_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS preferences_active_fingerprint
			ON preferences(fingerprint) WHERE state = 'active'`,
		`CREATE UNIQUE INDEX IF NOT EXISTS preferences_idempotency
			ON preferences(project_id, session_id, reflection_id, candidate_index)
			WHERE reflection_id <> ''`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("preferences schema: %w", err)
		}
	}
	return nil
}

// applyLedgerMigrations applies the remaining schema migrations in one
// BEGIN IMMEDIATE transaction and writes the new user_version with them.
func applyLedgerMigrations(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read preferences schema version: %w", err)
	}
	if version >= len(ledgerMigrations) {
		return nil
	}
	return withImmediateTx(context.Background(), db, "preferences schema", func(tx execer) error {
		for i := version; i < len(ledgerMigrations); i++ {
			if err := ledgerMigrations[i](tx); err != nil {
				return err
			}
			if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
				return fmt.Errorf("write preferences schema version: %w", err)
			}
		}
		return nil
	})
}
