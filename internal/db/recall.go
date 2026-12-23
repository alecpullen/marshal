package db

import (
	"database/sql"
	"fmt"
	"time"
)

// RecallLiveTurn is one eligible live message of a project session.
type RecallLiveTurn struct {
	SessionID string
	MessageID int64
	Role      string
	Content   string
	CreatedAt time.Time
}

// RecallArchivedHit is one eligible archived turn with its generation facts.
type RecallArchivedHit struct {
	SessionID     string
	GenerationID  string
	GenerationSeq int
	TurnSeq       int
	Role          string
	Content       string
	CreatedAt     time.Time
}

// RecallProjectSessionIDs lists every session ID of a project.
func (db *DB) RecallProjectSessionIDs(projectID int64) ([]string, error) {
	rows, err := db.sqlDB.Query(
		`SELECT id FROM agent_sessions WHERE project_id = ? ORDER BY started_at ASC, id ASC`,
		projectID,
	)
	if err != nil {
		return nil, fmt.Errorf("recall project sessions: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan project session: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project sessions: %w", err)
	}
	return ids, nil
}

// RecallLiveTurns returns the project's eligible live messages (user plain
// non-blank, assistant final plain non-blank), oldest first.
func (db *DB) RecallLiveTurns(projectID int64) ([]RecallLiveTurn, error) {
	rows, err := db.sqlDB.Query(
		`SELECT m.id, m.session_id, m.role, m.content, m.created_at
		 FROM messages m
		 JOIN agent_sessions s ON s.id = m.session_id
		 WHERE s.project_id = ?
		   AND trim(m.content) <> ''
		   AND COALESCE(NULLIF(m.content_type, ''), 'plain') = 'plain'
		   AND (m.role = 'user' OR (m.role = 'assistant' AND m.final = 1))
		 ORDER BY m.created_at ASC, m.id ASC`,
		projectID,
	)
	if err != nil {
		return nil, fmt.Errorf("recall live turns: %w", err)
	}
	defer rows.Close()

	var out []RecallLiveTurn
	for rows.Next() {
		var t RecallLiveTurn
		var created string
		if err := rows.Scan(&t.MessageID, &t.SessionID, &t.Role, &t.Content, &created); err != nil {
			return nil, fmt.Errorf("scan recall live turn: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339, created)
		if err != nil {
			return nil, fmt.Errorf("parse recall live turn created_at: %w", err)
		}
		t.CreatedAt = parsed.UTC()
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recall live turns: %w", err)
	}
	return out, nil
}

// RecallArchivedPhrase returns archived turns of the project's sessions whose
// content contains phrase, using generation_turns_fts MATCH ftsPhrase(phrase)
// (the existing literal-phrase quoting). limit <= 0 means 200.
func (db *DB) RecallArchivedPhrase(projectID int64, phrase string, limit int) ([]RecallArchivedHit, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := db.sqlDB.Query(
		`SELECT t.turn_seq, t.role, t.content, t.content_blob_hash, t.created_at,
		        g.generation_id, g.seq, g.session_id
		 FROM generation_turns_fts f
		 JOIN generation_turns t ON t.id = f.rowid
		 JOIN session_generations g ON g.generation_id = t.generation_id
		 JOIN agent_sessions s ON s.id = g.session_id
		 WHERE generation_turns_fts MATCH ?
		   AND s.project_id = ?
		   AND t.compaction_scaffold = 0
		 ORDER BY g.started_at DESC, t.turn_seq ASC
		 LIMIT ?`,
		ftsPhrase(phrase), projectID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("recall archived phrase: %w", err)
	}

	type rawHit struct {
		TurnSeq       int
		Role          string
		Content       sql.NullString
		BlobHash      sql.NullString
		Created       string
		GenerationID  string
		GenerationSeq int
		SessionID     string
	}
	var raw []rawHit
	for rows.Next() {
		var r rawHit
		if err := rows.Scan(&r.TurnSeq, &r.Role, &r.Content, &r.BlobHash,
			&r.Created, &r.GenerationID, &r.GenerationSeq, &r.SessionID); err != nil {
			return nil, fmt.Errorf("scan recall archived hit: %w", err)
		}
		raw = append(raw, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recall archived hits: %w", err)
	}
	// rows is closed or fully read; issue blob reads only after it is done.
	rows.Close()

	out := make([]RecallArchivedHit, len(raw))
	for i, r := range raw {
		content := ""
		if r.BlobHash.Valid {
			resolved, err := db.GetBlob(r.BlobHash.String)
			if err != nil {
				return nil, fmt.Errorf("resolve blob %s: %w", r.BlobHash.String, err)
			}
			content = resolved
		} else if r.Content.Valid {
			content = r.Content.String
		}
		parsed, err := time.Parse(time.RFC3339, r.Created)
		if err != nil {
			return nil, fmt.Errorf("parse recall archived hit created_at: %w", err)
		}
		out[i] = RecallArchivedHit{
			SessionID:     r.SessionID,
			GenerationID:  r.GenerationID,
			GenerationSeq: r.GenerationSeq,
			TurnSeq:       r.TurnSeq,
			Role:          r.Role,
			Content:       content,
			CreatedAt:     parsed.UTC(),
		}
	}
	return out, nil
}

// RecallGenerationTurns returns one archived generation's turns in turn_seq
// order (resolving blob-backed content), read to decide eligibility and
// neighbours.
func (db *DB) RecallGenerationTurns(generationID string) ([]ArchivedTurn, error) {
	return db.TurnsForGeneration(generationID)
}
