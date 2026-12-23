package db

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// DB wraps a single-writer *sql.DB connection. Domain queries live in
// per-topic files (sessions.go, symbols.go, files.go, memories.go, …) as
// methods on *DB; SQLDB() exposes the raw *sql.DB for the few call sites
// that need it. Every query call site controls its own context lifecycle.
type DB struct {
	sqlDB *sql.DB
	locks *ProjectLocks
}

// Open opens a SQLite database with WAL mode and a single connection.
func Open(path string) (*DB, error) {
	sqlDB, err := openOneConnection(path)
	if err != nil {
		return nil, err
	}
	return &DB{sqlDB: sqlDB, locks: NewProjectLocks()}, nil
}

// OpenReadOnly opens an existing database that nothing may change through
// this handle: every write is refused, nothing is migrated, and the file is
// never created. It is how a reader that must not disturb a project's
// database — a transcript read for a session nobody is running — looks at it.
func OpenReadOnly(path string) (*DB, error) {
	sqlDB, err := openReadOnly(path)
	if err != nil {
		return nil, err
	}
	return &DB{sqlDB: sqlDB, locks: NewProjectLocks()}, nil
}

func (db *DB) SQLDB() *sql.DB { return db.sqlDB }

func (db *DB) Close() error {
	if db.sqlDB != nil {
		return db.sqlDB.Close()
	}
	return nil
}

// queryer is the querying subset of *sql.Tx and the connection adapter below.
type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// execer is the statement subset a schema check or migration needs. *sql.Tx
// satisfies it as it stands, which is why the migration functions take it: the
// same function body runs inside Migrate's explicit BEGIN IMMEDIATE
// transaction and inside a test's own *sql.Tx.
type execer interface {
	queryer
	Exec(query string, args ...any) (sql.Result, error)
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
// writer connection and commits it, rolling back on any error or panic.
//
// IMMEDIATE rather than the default deferred BEGIN is the point: it takes
// SQLite's write lock at BEGIN, so two processes (and two goroutines) doing
// read-then-write work serialize at the start instead of both reading stale
// state and then failing to upgrade their read lock — which busy_timeout
// cannot rescue, because both sides hold the lock the other needs.
func (db *DB) withImmediateTx(ctx context.Context, what string, fn func(execer) error) (err error) {
	conn, err := db.sqlDB.Conn(ctx)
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

// columnAdd is one backward-compatible column addition applied by Migrate
// when the column is absent (new databases already have it via schema).
type columnAdd struct {
	table string
	name  string
	def   string
}

var migrationColumns = []columnAdd{
	{"tool_calls", "command_exit_code", "INTEGER"},
	{"tool_calls", "files_changed", "TEXT"},
	{"tool_calls", "error", "TEXT"},
	{"tool_calls", "sandbox_backend", "TEXT"},
	{"tool_calls", "sandbox_network_isolated", "INTEGER"},
	{"tool_calls", "sandbox_limits_json", "TEXT"},
	{"tool_calls", "sandbox_killed_reason", "TEXT"},
	{"tool_calls", "duration_ms", "INTEGER"},
	{"tool_calls", "hooks_json", "TEXT NOT NULL DEFAULT '[]'"},
	{"tool_calls", "original_args_json", "TEXT"},
	{"tool_calls", "rewritten", "INTEGER DEFAULT 0"},
	{"tool_calls", "finish_reason", "TEXT"},
	{"tool_calls", "sandbox_enabled", "INTEGER NOT NULL DEFAULT 0"},
	{"tool_calls", "resource_limits", "INTEGER NOT NULL DEFAULT 0"},
	{"tool_calls", "output_truncated", "INTEGER NOT NULL DEFAULT 0"},
	{"tool_calls", "notice_json", "TEXT"},
	{"files", "summary", "TEXT"},
	{"messages", "content_type", "TEXT"},
	{"messages", "reasoning", "TEXT"},
	{"messages", "think_duration_ms", "INTEGER"},
	{"messages", "final", "INTEGER DEFAULT 0"},
	// F14: message tree + session leaf.
	{"messages", "parent_id", "INTEGER REFERENCES messages(id) ON DELETE SET NULL"},
	{"agent_sessions", "leaf_message_id", "INTEGER"},
	// The empty root: the branch tip was explicitly rewound to before the
	// first turn. leaf_message_id cannot store that, because it references
	// messages(id) and no message has id 0 (AUD-09).
	{"agent_sessions", "branch_emptied", "INTEGER NOT NULL DEFAULT 0"},
	{"agent_sessions", "active_root", "TEXT"},
	{"agent_sessions", "worktree_branch", "TEXT"},
	{"agent_sessions", "worktree_target_branch", "TEXT"},
	{"agent_sessions", "worktree_base_sha", "TEXT"},
	{"agent_sessions", "title_manual", "INTEGER DEFAULT 0"},
	{"turn_metrics", "reasoning_tokens", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "cache_read_tokens", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "cache_write_tokens", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "estimated_cost_cents", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "estimated_cost_micro_usd", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "parse_fail_kind", "TEXT NOT NULL DEFAULT ''"},
	{"turn_metrics", "parse_fail_sample", "TEXT NOT NULL DEFAULT ''"},
	{"turn_metrics", "parse_repairs", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "failed_repeat_streak", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "highest_failed_repeat_tier", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "quota_used_percent", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "quota_reset_after_secs", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "quota_plan_type", "TEXT NOT NULL DEFAULT ''"},
	{"symbols", "source", "TEXT"},
	// Step identity: which model response produced a message or tool call.
	{"messages", "step_seq", "INTEGER"},
	{"tool_calls", "step_seq", "INTEGER"},
	{"tool_calls", "tool_call_id", "TEXT"},
	{"turn_metrics", "intent_nudges", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "progress_nudges", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "reasoning_replayed_chars", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "reasoning_trimmed", "INTEGER NOT NULL DEFAULT 0"},
	// Trusted Factory dispatch attribution and coverage. Rows written before
	// these columns read back with empty attribution, requests_known 0 and
	// priced 0: unknown, never a known zero or a free model.
	{"turn_metrics", "driver_item_id", "TEXT NOT NULL DEFAULT ''"},
	{"turn_metrics", "driver_approval_revision", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "driver_effect_id", "TEXT NOT NULL DEFAULT ''"},
	{"turn_metrics", "driver_phase", "TEXT NOT NULL DEFAULT ''"},
	{"turn_metrics", "requests", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "requests_known", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "usage_gaps", "INTEGER NOT NULL DEFAULT 0"},
	{"turn_metrics", "priced", "INTEGER NOT NULL DEFAULT 0"},
	// Compaction-generated archive rows are marked so Recall skips them.
	{"generation_turns", "compaction_scaffold", "INTEGER NOT NULL DEFAULT 0"},
	// Which agent committed a write, so a stale-file error can name the writer.
	{"file_writes", "written_by", "TEXT NOT NULL DEFAULT ''"},
	{"file_reads", "revision", "INTEGER NOT NULL DEFAULT 0"},
	{"file_writes", "written_id", "TEXT NOT NULL DEFAULT ''"},
	{"file_writes", "revision", "INTEGER NOT NULL DEFAULT 0"},
}

func (db *DB) Migrate() error {
	// One BEGIN IMMEDIATE transaction for the whole sequence. IMMEDIATE takes
	// SQLite's write lock at BEGIN, so a second process opening the same
	// project database waits for this one instead of reading pre-migration
	// state and then colliding ("duplicate column name", a duplicate
	// schema_migrations row, UNIQUE constraint failed). A deferred transaction
	// would read first and then fail on the lock upgrade with SQLITE_BUSY,
	// which busy_timeout cannot resolve.
	return db.withImmediateTx(context.Background(), "migrate database", func(tx execer) error {
		if _, err := tx.Exec(schema); err != nil {
			return fmt.Errorf("execute database schema migrations: %w", err)
		}

		// Backward-compatible schema extensions: add any columns introduced
		// after the initial table creation. New databases already contain
		// these columns, so the additions are no-ops in that case. Each table
		// is introspected once.
		checked := map[string]map[string]bool{}
		// The parent_id backfill is a one-time migration for legacy databases
		// that existed before the column was added. It must run exactly once,
		// because a rewind-to-root deliberately stores NULL parent_id for new
		// roots and re-running the backfill would re-attach them (B-04).
		addedParentID := false
		for _, c := range migrationColumns {
			cols, ok := checked[c.table]
			if !ok {
				var err error
				cols, err = tableColumns(tx, c.table)
				if err != nil {
					return fmt.Errorf("inspect %s columns: %w", c.table, err)
				}
				checked[c.table] = cols
			}
			if cols[c.name] {
				continue
			}
			query := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c.table, c.name, c.def)
			if _, err := tx.Exec(query); err != nil {
				return fmt.Errorf("add column %s to %s: %w", c.name, c.table, err)
			}
			cols[c.name] = true
			if c.table == "messages" && c.name == "parent_id" {
				addedParentID = true
			}
		}

		// Backfill existing linear rows: parent = previous row in the same session.
		if addedParentID {
			if _, err := tx.Exec(`
				UPDATE messages SET parent_id = (
					SELECT m2.id FROM messages m2
					WHERE m2.session_id = messages.session_id AND m2.id < messages.id
					ORDER BY m2.id DESC LIMIT 1
				) WHERE parent_id IS NULL
			`); err != nil {
				return fmt.Errorf("backfill parent_id: %w", err)
			}
		}
		// Set each session's leaf to its max message id. branch_emptied = 0 keeps
		// this away from a session whose branch was explicitly rewound to the
		// empty root (AUD-09): the backfill runs on every startup, so without the
		// guard it would resurrect the branch the user rewound away from.
		if _, err := tx.Exec(`
			UPDATE agent_sessions SET leaf_message_id = (
				SELECT MAX(id) FROM messages WHERE messages.session_id = agent_sessions.id
			) WHERE leaf_message_id IS NULL AND branch_emptied = 0 AND EXISTS (
				SELECT 1 FROM messages WHERE messages.session_id = agent_sessions.id
			)
		`); err != nil {
			return fmt.Errorf("backfill leaf_message_id: %w", err)
		}

		return db.runMigrations(tx)
	})
}

// runMigrations applies any registered migrations that have not yet been
// recorded in schema_migrations. It runs inside the caller's transaction: the
// versions it records and the schema it changes commit together, so a failure
// leaves neither half applied and a concurrent process sees a consistent
// version list.
func (db *DB) runMigrations(tx execer) error {
	var maxVersion int
	err := tx.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&maxVersion)
	if err != nil {
		return fmt.Errorf("check schema migrations version: %w", err)
	}

	for i, m := range migrations {
		version := i + 1
		if version <= maxVersion {
			continue
		}

		if err := m(tx); err != nil {
			return fmt.Errorf("run migration %d: %w", version, err)
		}

		if _, err := tx.Exec("INSERT INTO schema_migrations (version) VALUES (?)", version); err != nil {
			return fmt.Errorf("record migration %d: %w", version, err)
		}
	}

	return nil
}

// allowedTableInfo lists the tables whose schema may be introspected via
// tableColumns. The list is the union of every table referenced by
// Migrate()'s column-add backfill branches.
var allowedTableInfo = map[string]bool{
	"tool_calls":          true,
	"files":               true,
	"messages":            true,
	"agent_sessions":      true,
	"turn_metrics":        true,
	"symbols":             true,
	"file_writes":         true,
	"file_reads":          true,
	"project_suggestions": true,
	"generation_turns":    true,
}

// tableColumns returns the set of column names for the given table, read
// through q — the transaction or connection the caller holds. It takes a
// querier rather than using db.sqlDB because with a single pooled connection,
// a Migrate inside its own transaction must introspect through that
// transaction; using the pool there would wait on itself.
func tableColumns(q queryer, table string) (map[string]bool, error) {
	if !allowedTableInfo[table] {
		return nil, fmt.Errorf("tableColumns: table %q is not in the introspection allowlist", table)
	}
	// The table name is now provably constant; the Sprintf is still used
	// for clarity but the value is no longer user-controllable.
	rows, err := q.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return nil, fmt.Errorf("pragma table_info for %s: %w", table, err)
	}
	defer rows.Close()

	columns := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dfltValue sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dfltValue, &pk); err != nil {
			return nil, fmt.Errorf("scan table_info row: %w", err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate table_info rows: %w", err)
	}
	return columns, nil
}
