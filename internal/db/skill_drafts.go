package db

import (
	"errors"
	"fmt"
)

// ErrStaleRevision reports that a draft's stored revision no longer matches
// the revision the caller last read.
var ErrStaleRevision = errors.New("db: stale revision")

// SkillDraftRow is one persisted /learn draft. Body is the marshalled draft
// and is stored and returned opaque.
type SkillDraftRow struct {
	ID        int64
	SessionID string
	Status    string
	Revision  int64
	Body      string
}

// SaveSkillDraft inserts one draft for sessionID and returns it with Revision
// 1. A distinct row is created every time: a new /learn run never replaces
// an existing pending draft.
func (db *DB) SaveSkillDraft(sessionID, status, body string) (SkillDraftRow, error) {
	res, err := db.sqlDB.Exec(
		`INSERT INTO skill_drafts (session_id, status, revision, body) VALUES (?, ?, 1, ?)`,
		sessionID, status, body,
	)
	if err != nil {
		return SkillDraftRow{}, fmt.Errorf("insert skill draft: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return SkillDraftRow{}, fmt.Errorf("skill draft last insert id: %w", err)
	}
	return SkillDraftRow{
		ID:        id,
		SessionID: sessionID,
		Status:    status,
		Revision:  1,
		Body:      body,
	}, nil
}

// UpdateSkillDraft replaces row id's status and body when its stored revision
// still equals revision and bumps the revision; otherwise it returns
// ErrStaleRevision and changes nothing.
func (db *DB) UpdateSkillDraft(id, revision int64, status, body string) (SkillDraftRow, error) {
	tx, err := db.sqlDB.Begin()
	if err != nil {
		return SkillDraftRow{}, fmt.Errorf("begin update skill draft: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		`UPDATE skill_drafts SET status = ?, body = ?, revision = revision + 1 WHERE id = ? AND revision = ?`,
		status, body, id, revision,
	)
	if err != nil {
		return SkillDraftRow{}, fmt.Errorf("update skill draft: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return SkillDraftRow{}, fmt.Errorf("skill draft rows affected: %w", err)
	}
	if n == 0 {
		return SkillDraftRow{}, ErrStaleRevision
	}

	var row SkillDraftRow
	err = tx.QueryRow(
		`SELECT id, session_id, status, revision, body FROM skill_drafts WHERE id = ?`, id,
	).Scan(&row.ID, &row.SessionID, &row.Status, &row.Revision, &row.Body)
	if err != nil {
		return SkillDraftRow{}, fmt.Errorf("read updated skill draft: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return SkillDraftRow{}, fmt.Errorf("commit update skill draft: %w", err)
	}
	return row, nil
}

// ListSkillDrafts returns sessionID's drafts, oldest first.
func (db *DB) ListSkillDrafts(sessionID string) ([]SkillDraftRow, error) {
	rows, err := db.sqlDB.Query(
		`SELECT id, session_id, status, revision, body FROM skill_drafts WHERE session_id = ? ORDER BY id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("query skill drafts: %w", err)
	}
	defer rows.Close()
	var out []SkillDraftRow
	for rows.Next() {
		var row SkillDraftRow
		if err := rows.Scan(&row.ID, &row.SessionID, &row.Status, &row.Revision, &row.Body); err != nil {
			return nil, fmt.Errorf("scan skill draft: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate skill drafts: %w", err)
	}
	return out, nil
}
