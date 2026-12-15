package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// openReadOnly opens path for reading only: SQLite refuses every write, the
// file is never created, and no pragma that rewrites it (the WAL switch) is
// run. A missing file is an error rather than an empty database.
func openReadOnly(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open sqlite db read-only: %w", err)
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	sqlDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open sqlite db read-only: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	for _, p := range []string{"PRAGMA busy_timeout = 5000", "PRAGMA query_only = ON"} {
		if _, err := sqlDB.Exec(p); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	return sqlDB, nil
}

// openOneConnection opens a single *sql.DB pinned to one connection and runs
// the standard set of SQLite pragmas (busy_timeout, foreign_keys, WAL, synchronous).
func openOneConnection(path string) (*sql.DB, error) {
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite db: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	pragmas := []string{
		"PRAGMA busy_timeout = 5000",
		"PRAGMA foreign_keys = ON",
	}
	for _, p := range pragmas {
		if _, err := sqlDB.Exec(p); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	// The WAL switch is handled separately because it is the one pragma that
	// needs a cross-process lock: see enableWAL.
	if err := enableWAL(sqlDB); err != nil {
		sqlDB.Close()
		return nil, err
	}
	if _, err := sqlDB.Exec("PRAGMA synchronous = NORMAL"); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("PRAGMA synchronous = NORMAL: %w", err)
	}

	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	return sqlDB, nil
}

// enableWAL puts a database in WAL mode, tolerating a concurrent opener.
//
// Changing the journal mode needs a lock no other connection may hold, and
// SQLite reports that contention as SQLITE_BUSY from the pragma itself rather
// than waiting out busy_timeout — so two marshal processes starting against one
// project database could fail at open time ("database is locked") even though
// only one of them needs to perform the switch. The switch is retried briefly
// and each attempt is followed by a read of the current mode, so a loser of the
// race sees the winner's result and stops.
func enableWAL(sqlDB *sql.DB) error {
	if mode, err := journalMode(sqlDB); err == nil && strings.EqualFold(mode, "wal") {
		return nil
	}
	deadline := time.Now().Add(walSwitchTimeout)
	backoff := 5 * time.Millisecond
	var lastErr error
	for {
		if _, err := sqlDB.Exec("PRAGMA journal_mode = WAL"); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if mode, err := journalMode(sqlDB); err == nil && strings.EqualFold(mode, "wal") {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("PRAGMA journal_mode = WAL: %w", lastErr)
		}
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff *= 2
		}
	}
}

// walSwitchTimeout bounds how long openOneConnection waits for another process
// to finish the journal-mode switch. It is short: the switch itself is
// instantaneous once the other connection is done with it.
const walSwitchTimeout = 2 * time.Second

// journalMode reports the connection's current journal mode.
func journalMode(sqlDB *sql.DB) (string, error) {
	var mode string
	if err := sqlDB.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		return "", err
	}
	return mode, nil
}
