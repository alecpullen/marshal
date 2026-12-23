package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Suggestion lifecycle states.
const (
	SuggestionStatePending   = "pending"
	SuggestionStateApproved  = "approved"
	SuggestionStateDismissed = "dismissed"
	SuggestionStateCovered   = "covered"
	SuggestionStateUndone    = "undone"
)

// SuggestionKinds are the kinds a reviewer may choose. A new suggestion starts
// as "fact".
var SuggestionKinds = []string{"fact", "architecture", "decision"}

// Queue actions a Reflection commit reports for one candidate.
const (
	// QueueQueued is a newly inserted pending suggestion.
	QueueQueued = "queued"
	// QueueMerged is a pending suggestion that gained the candidate's source
	// without its wording or kind changing.
	QueueMerged = "merged"
	// QueueReviewed is an already resolved suggestion that gained the
	// candidate's source and kept its state.
	QueueReviewed = "reviewed"
	// QueueCovered is a candidate an exact non-stale active memory already
	// covers: no suggestion row was created.
	QueueCovered = "covered"
)

// Suggestion errors. A failed mutation leaves the previous durable state
// unchanged.
var (
	ErrSuggestionNotFound = errors.New("db: no such suggestion")
	ErrSuggestionStale    = errors.New("db: stale suggestion revision")
	ErrSuggestionState    = errors.New("db: suggestion state does not allow this")
	ErrSuggestionKind     = errors.New("db: suggestion kind must be fact, architecture or decision")
	ErrSuggestionLesson   = errors.New("db: suggestion lesson is empty")
	ErrUndoUnsafe         = errors.New("db: the approved memory changed since approval")
)

// SuggestionMemoryStatus reports the state of an approved row's linked memory.
// Empty is reserved for unapproved rows; unknown means it could not be verified.
type SuggestionMemoryStatus string

// These values distinguish a match, an edit, absence in scope, and uncertainty.
const (
	SuggestionMemoryMatch   SuggestionMemoryStatus = "as_approved"
	SuggestionMemoryChanged SuggestionMemoryStatus = "changed"
	SuggestionMemoryMissing SuggestionMemoryStatus = "missing"
	SuggestionMemoryUnknown SuggestionMemoryStatus = "unverified"
)

// SuggestionSource is one immutable provenance record of a suggestion: the
// Reflection message row that proposed it, its session and generation, that
// candidate's model rationale (untrusted display text), and the stable turn
// references ML-01 validated. An exact duplicate appends a source; no source is
// ever edited.
type SuggestionSource struct {
	ReflectionID int64            `json:"reflectionId,omitempty"`
	SessionID    string           `json:"sessionId,omitempty"`
	Generation   string           `json:"generation,omitempty"`
	Rationale    string           `json:"rationale,omitempty"`
	Turns        []string         `json:"turns,omitempty"`
	MessageIDs   map[string]int64 `json:"messageIds,omitempty"`
}

// Suggestion is one project-scoped suggestion row. OriginalLesson is the
// immutable model wording the hash is over; Lesson is the reviewer's current,
// editable text. BeforeMemory is the zero snapshot when approval created a new
// memory row.
type Suggestion struct {
	ID             int64
	ProjectID      int64
	OriginalHash   string
	OriginalLesson string
	Lesson         string
	Kind           string
	State          string
	Revision       int64
	Sources        []SuggestionSource
	MemoryID       int64
	BeforeMemory   MemorySnapshot
	AfterMemory    MemorySnapshot
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ResolvedAt     *time.Time
}

// MemorySnapshot is the exact mutable state of one project memory row, stored by
// an approval so a later undo can verify and restore it. Zero when that side of
// the change does not exist.
type MemorySnapshot struct {
	Kind            string    `json:"kind"`
	Content         string    `json:"content"`
	Confidence      string    `json:"confidence"`
	SourceSessionID string    `json:"sourceSessionId"`
	Scope           string    `json:"scope"`
	ScopeKey        string    `json:"scopeKey"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// SuggestionQueue is one candidate lesson a Reflection commit queues.
type SuggestionQueue struct {
	ProjectID int64
	Lesson    string
	Kind      string
	Source    SuggestionSource
}

// QueueOutcome is what the ledger did with one queued candidate, in candidate
// order. SuggestionID is the row's id, 0 for QueueCovered.
type QueueOutcome struct {
	Lesson       string
	Action       string
	SuggestionID int64
}

// ReflectionCommit is everything one Reflection commit writes: the display
// entry, its validated candidate JSON, and the project lessons it queues.
// Workspace selects the shared-scope rows the suppression check reads.
type ReflectionCommit struct {
	SessionID      string
	Content        string
	CreatedAt      time.Time
	ParentID       int64
	ReflectionJSON string
	ProjectID      int64
	Workspace      string
	Queue          []SuggestionQueue
}

const suggestionColumns = `id, project_id, original_hash, original_lesson, lesson, kind, state, revision,
	sources_json, memory_id, before_memory_json, after_memory_json, created_at, updated_at, resolved_at`

// scanSuggestion reads one row selected with suggestionColumns and parses its
// RFC 3339 timestamps into UTC and its JSON columns ("", "[]" are zero).
func scanSuggestion(row rowScanner) (Suggestion, error) {
	var (
		s                                  Suggestion
		sourcesJSON, beforeJSON, afterJSON string
		createdAt, updatedAt               string
		resolvedAt                         sql.NullString
	)
	if err := row.Scan(&s.ID, &s.ProjectID, &s.OriginalHash, &s.OriginalLesson, &s.Lesson,
		&s.Kind, &s.State, &s.Revision, &sourcesJSON, &s.MemoryID, &beforeJSON, &afterJSON,
		&createdAt, &updatedAt, &resolvedAt); err != nil {
		return Suggestion{}, err
	}
	parsedCreated, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return s, fmt.Errorf("parse suggestion created_at: %w", err)
	}
	s.CreatedAt = parsedCreated.UTC()
	parsedUpdated, err := time.Parse(time.RFC3339, updatedAt)
	if err != nil {
		return s, fmt.Errorf("parse suggestion updated_at: %w", err)
	}
	s.UpdatedAt = parsedUpdated.UTC()
	if resolvedAt.Valid && resolvedAt.String != "" {
		parsedResolved, err := time.Parse(time.RFC3339, resolvedAt.String)
		if err != nil {
			return s, fmt.Errorf("parse suggestion resolved_at: %w", err)
		}
		resolved := parsedResolved.UTC()
		s.ResolvedAt = &resolved
	}
	s.Sources = []SuggestionSource{}
	if sourcesJSON != "" {
		if err := json.Unmarshal([]byte(sourcesJSON), &s.Sources); err != nil {
			return s, fmt.Errorf("parse suggestion sources_json: %w", err)
		}
	}
	if beforeJSON != "" {
		if err := json.Unmarshal([]byte(beforeJSON), &s.BeforeMemory); err != nil {
			return s, fmt.Errorf("parse suggestion before_memory_json: %w", err)
		}
	}
	if afterJSON != "" {
		if err := json.Unmarshal([]byte(afterJSON), &s.AfterMemory); err != nil {
			return s, fmt.Errorf("parse suggestion after_memory_json: %w", err)
		}
	}
	return s, nil
}

func validSuggestionKind(kind string) bool {
	for _, k := range SuggestionKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// sameSuggestionSource reports whether a and b are the same provenance source
// (same Reflection entry and equal cited turns).
func sameSuggestionSource(a, b SuggestionSource) bool {
	if a.ReflectionID != b.ReflectionID || len(a.Turns) != len(b.Turns) {
		return false
	}
	for i := range a.Turns {
		if a.Turns[i] != b.Turns[i] {
			return false
		}
	}
	return true
}

// queueSuggestionInTx is the one dedup implementation. It applies one
// candidate in the caller's transaction: exact pending rows merge the new
// source, exact resolved rows gain the source and stay resolved, an exact
// non-stale active shared or confirmed project memory suppresses the row, and
// otherwise a new pending row is inserted.
func queueSuggestionInTx(tx execer, projectID int64, workspace string, q SuggestionQueue, now time.Time) (QueueOutcome, error) {
	lesson := strings.TrimSpace(q.Lesson)
	if lesson == "" {
		return QueueOutcome{}, ErrSuggestionLesson
	}
	kind := q.Kind
	if kind == "" {
		kind = "fact"
	}
	if !validSuggestionKind(kind) {
		return QueueOutcome{}, ErrSuggestionKind
	}
	hash := MemoryContentHash(lesson)

	existing, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE project_id = ? AND original_hash = ?`,
		projectID, hash,
	))
	switch {
	case err == nil:
		merged := false
		for _, src := range existing.Sources {
			if sameSuggestionSource(src, q.Source) {
				merged = true
				break
			}
		}
		if !merged {
			existing.Sources = append(existing.Sources, q.Source)
			raw, err := json.Marshal(existing.Sources)
			if err != nil {
				return QueueOutcome{}, fmt.Errorf("marshal suggestion sources: %w", err)
			}
			if _, err := tx.Exec(`UPDATE project_suggestions SET sources_json = ? WHERE id = ?`, string(raw), existing.ID); err != nil {
				return QueueOutcome{}, fmt.Errorf("append suggestion source: %w", err)
			}
		}
		action := QueueReviewed
		if existing.State == SuggestionStatePending {
			action = QueueMerged
		}
		return QueueOutcome{Lesson: q.Lesson, Action: action, SuggestionID: existing.ID}, nil
	case !errors.Is(err, sql.ErrNoRows):
		return QueueOutcome{}, fmt.Errorf("query suggestion: %w", err)
	}

	var coveringID int64
	err = tx.QueryRow(
		`SELECT id FROM memories WHERE content_hash = ? AND confidence NOT IN ('tentative','stale')
		 AND ((scope = 'project' AND project_id = ?)
		   OR (scope = 'workspace' AND ? <> '' AND scope_key = ?)
		   OR scope = 'global')
		 LIMIT 1`,
		hash, projectID, workspace, workspace,
	).Scan(&coveringID)
	switch {
	case err == nil:
		return QueueOutcome{Lesson: q.Lesson, Action: QueueCovered}, nil
	case !errors.Is(err, sql.ErrNoRows):
		return QueueOutcome{}, fmt.Errorf("query covering memory: %w", err)
	}

	raw, err := json.Marshal([]SuggestionSource{q.Source})
	if err != nil {
		return QueueOutcome{}, fmt.Errorf("marshal suggestion source: %w", err)
	}
	nowStr := now.UTC().Format(time.RFC3339)
	res, err := tx.Exec(
		`INSERT INTO project_suggestions (project_id, original_hash, original_lesson, lesson, kind, state, revision, sources_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		projectID, hash, lesson, lesson, kind, SuggestionStatePending, string(raw), nowStr, nowStr,
	)
	if err != nil {
		return QueueOutcome{}, fmt.Errorf("insert suggestion: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return QueueOutcome{}, fmt.Errorf("suggestion last insert id: %w", err)
	}
	return QueueOutcome{Lesson: q.Lesson, Action: QueueQueued, SuggestionID: id}, nil
}

// QueueSuggestion applies one candidate in its own transaction with the same
// rules SaveReflectionCommit applies to one queue item.
func (db *DB) QueueSuggestion(ctx context.Context, projectID int64, workspace string, q SuggestionQueue, now time.Time) (QueueOutcome, error) {
	var outcome QueueOutcome
	err := db.withImmediateTx(context.Background(), "queue suggestion", func(tx execer) error {
		var err error
		outcome, err = queueSuggestionInTx(tx, projectID, workspace, q, now)
		return err
	})
	if err != nil {
		return QueueOutcome{}, err
	}
	return outcome, nil
}

// SaveReflectionCommit inserts the Reflection message, moves the session's branch
// tip to it, and applies Queue, all in ONE transaction: the dedup lookup for
// each candidate runs on that same transaction. Any failure rolls the
// transaction back: no Reflection row, no changed tip and no suggestion write
// is visible. It fills each queue item's Source.ReflectionID with the new
// message row id before queueing, and returns the new row id and the outcomes
// in Queue order.
func (db *DB) SaveReflectionCommit(c ReflectionCommit) (int64, []QueueOutcome, error) {
	tx, err := db.sqlDB.Begin()
	if err != nil {
		return 0, nil, fmt.Errorf("begin save reflection commit: %w", err)
	}
	defer tx.Rollback()

	var parentArg sql.NullInt64
	if c.ParentID > 0 {
		parentArg = sql.NullInt64{Int64: c.ParentID, Valid: true}
	}
	res, err := tx.Exec(
		`INSERT INTO messages (session_id, role, content, content_type, reasoning, think_duration_ms, created_at, final, parent_id, step_seq, images_json, reflection_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.SessionID, "system", c.Content, "reflection", nil, nil, c.CreatedAt.UTC().Format(time.RFC3339), 0, parentArg, nil, "", c.ReflectionJSON,
	)
	if err != nil {
		return 0, nil, fmt.Errorf("insert reflection message: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, nil, fmt.Errorf("reflection last insert id: %w", err)
	}
	if _, err := tx.Exec(`UPDATE agent_sessions SET leaf_message_id = ?, branch_emptied = 0 WHERE id = ?`, id, c.SessionID); err != nil {
		return 0, nil, fmt.Errorf("set reflection branch tip: %w", err)
	}
	var outcomes []QueueOutcome
	for _, q := range c.Queue {
		if q.ProjectID == 0 {
			q.ProjectID = c.ProjectID
		}
		q.Source.ReflectionID = id
		outcome, err := queueSuggestionInTx(tx, q.ProjectID, c.Workspace, q, c.CreatedAt)
		if err != nil {
			return 0, nil, err
		}
		outcomes = append(outcomes, outcome)
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, fmt.Errorf("commit reflection message: %w", err)
	}
	return id, outcomes, nil
}

// SuggestionSummary renders the server-generated result-time summary of one
// commit's outcomes: a fixed sentence naming the counts of newly queued, merged,
// already covered and already reviewed candidates. It is "" when outcomes is
// empty and never contains a lesson's wording.
func SuggestionSummary(outcomes []QueueOutcome) string {
	if len(outcomes) == 0 {
		return ""
	}
	var queued, merged, covered, reviewed int
	for _, o := range outcomes {
		switch o.Action {
		case QueueQueued:
			queued++
		case QueueMerged:
			merged++
		case QueueCovered:
			covered++
		case QueueReviewed:
			reviewed++
		}
	}
	return fmt.Sprintf("queued %d new, merged %d, already covered %d, already reviewed %d", queued, merged, covered, reviewed)
}

// ListSuggestions returns the project's suggestions newest first: pending rows
// first, then resolved history. It never reads another project's rows.
func (db *DB) ListSuggestions(ctx context.Context, projectID int64) ([]Suggestion, error) {
	rows, err := db.sqlDB.Query(
		`SELECT `+suggestionColumns+` FROM project_suggestions
		 WHERE project_id = ?
		 ORDER BY CASE state WHEN 'pending' THEN 0 ELSE 1 END, created_at DESC, id DESC`,
		projectID,
	)
	if err != nil {
		return nil, fmt.Errorf("query suggestions: %w", err)
	}
	defer rows.Close()
	var out []Suggestion
	for rows.Next() {
		s, err := scanSuggestion(rows)
		if err != nil {
			return nil, fmt.Errorf("scan suggestion: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate suggestions: %w", err)
	}
	return out, nil
}

// GetSuggestion reads one suggestion scoped to projectID.
func (db *DB) GetSuggestion(ctx context.Context, projectID, id int64) (Suggestion, error) {
	s, err := scanSuggestion(db.sqlDB.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if err != nil {
		return Suggestion{}, fmt.Errorf("query suggestion: %w", err)
	}
	return s, nil
}

// EditSuggestion changes a pending suggestion's Lesson and Kind when revision
// matches. OriginalLesson, OriginalHash, Sources and the Reflection provenance
// are untouched; revision increments. A non-pending row is ErrSuggestionState, a
// wrong revision ErrSuggestionStale, an unknown kind ErrSuggestionKind and an
// empty lesson ErrSuggestionLesson.
func (db *DB) EditSuggestion(ctx context.Context, projectID, id, revision int64, lesson, kind string, now time.Time) (Suggestion, error) {
	tx, err := db.sqlDB.Begin()
	if err != nil {
		return Suggestion{}, fmt.Errorf("begin edit suggestion: %w", err)
	}
	defer tx.Rollback()

	s, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if err != nil {
		return Suggestion{}, fmt.Errorf("query suggestion: %w", err)
	}
	if s.Revision != revision {
		return Suggestion{}, ErrSuggestionStale
	}
	if s.State != SuggestionStatePending {
		return Suggestion{}, ErrSuggestionState
	}
	lesson = strings.TrimSpace(lesson)
	if lesson == "" {
		return Suggestion{}, ErrSuggestionLesson
	}
	if kind == "" {
		kind = "fact"
	}
	if !validSuggestionKind(kind) {
		return Suggestion{}, ErrSuggestionKind
	}
	if _, err := tx.Exec(
		`UPDATE project_suggestions SET lesson = ?, kind = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND project_id = ?`,
		lesson, kind, now.UTC().Format(time.RFC3339), id, projectID,
	); err != nil {
		return Suggestion{}, fmt.Errorf("edit suggestion: %w", err)
	}
	out, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if err != nil {
		return Suggestion{}, fmt.Errorf("re-read suggestion: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Suggestion{}, fmt.Errorf("commit edit suggestion: %w", err)
	}
	return out, nil
}

// DismissSuggestion resolves a pending suggestion as dismissed.
func (db *DB) DismissSuggestion(ctx context.Context, projectID, id, revision int64, now time.Time) (Suggestion, error) {
	tx, err := db.sqlDB.Begin()
	if err != nil {
		return Suggestion{}, fmt.Errorf("begin dismiss suggestion: %w", err)
	}
	defer tx.Rollback()

	s, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if err != nil {
		return Suggestion{}, fmt.Errorf("query suggestion: %w", err)
	}
	if s.Revision != revision {
		return Suggestion{}, ErrSuggestionStale
	}
	if s.State != SuggestionStatePending {
		return Suggestion{}, ErrSuggestionState
	}
	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.Exec(
		`UPDATE project_suggestions SET state = ?, resolved_at = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND project_id = ?`,
		SuggestionStateDismissed, nowStr, nowStr, id, projectID,
	); err != nil {
		return Suggestion{}, fmt.Errorf("dismiss suggestion: %w", err)
	}
	out, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if err != nil {
		return Suggestion{}, fmt.Errorf("re-read suggestion: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Suggestion{}, fmt.Errorf("commit dismiss suggestion: %w", err)
	}
	return out, nil
}

// snapshotOfMemory reads the seven mutable fields of a project memory row.
func snapshotOfMemory(m Memory) MemorySnapshot {
	return MemorySnapshot{
		Kind:            m.Kind,
		Content:         m.Content,
		Confidence:      m.Confidence,
		SourceSessionID: m.SourceSessionID,
		Scope:           m.Scope,
		ScopeKey:        m.ScopeKey,
		UpdatedAt:       m.UpdatedAt,
	}
}

// applySnapshot writes a stored snapshot back onto the memory row.
func applySnapshot(tx execer, id int64, snap MemorySnapshot) error {
	_, err := tx.Exec(
		`UPDATE memories SET kind = ?, content = ?, content_hash = ?, confidence = ?,
		 source_session_id = NULLIF(?, ''), scope = 'project', scope_key = '', updated_at = ?
		 WHERE id = ?`,
		snap.Kind, snap.Content, MemoryContentHash(snap.Content), snap.Confidence,
		snap.SourceSessionID, snap.UpdatedAt.UTC().Format(time.RFC3339), id,
	)
	if err != nil {
		return fmt.Errorf("apply memory snapshot: %w", err)
	}
	return nil
}

func isZeroSnapshot(s MemorySnapshot) bool {
	return s.Kind == "" && s.Content == "" && s.Confidence == "" && s.SourceSessionID == "" &&
		s.Scope == "" && s.ScopeKey == "" && s.UpdatedAt.IsZero()
}

func sameMemorySnapshot(a, b MemorySnapshot) bool {
	return a.Kind == b.Kind && a.Content == b.Content && a.Confidence == b.Confidence &&
		a.SourceSessionID == b.SourceSessionID && a.Scope == b.Scope &&
		a.ScopeKey == b.ScopeKey && a.UpdatedAt.Equal(b.UpdatedAt)
}

func firstSourceSessionID(s Suggestion) string {
	if len(s.Sources) == 0 {
		return ""
	}
	return s.Sources[0].SessionID
}

// ApproveSuggestion applies the reviewed lesson to project memory in ONE
// transaction: a non-pending row is ErrSuggestionState and a wrong revision
// ErrSuggestionStale. With no exact memory in the project's context it creates a
// confirmed project-scoped memory; with an exact tentative or stale project row
// it reuses that row as confirmed with the reviewed kind, lesson and source
// session; with an exact confirmed project row it refreshes kind, source session
// and updated_at and keeps the existing wording; with an exact non-stale
// workspace or global row it resolves the suggestion as covered and mutates no
// memory. It stores memory_id and the exact before/after snapshots. No
// workspace or global row is ever written.
func (db *DB) ApproveSuggestion(ctx context.Context, projectID, id, revision int64, workspace string, now time.Time) (Suggestion, error) {
	tx, err := db.sqlDB.Begin()
	if err != nil {
		return Suggestion{}, fmt.Errorf("begin approve suggestion: %w", err)
	}
	defer tx.Rollback()

	s, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if err != nil {
		return Suggestion{}, fmt.Errorf("query suggestion: %w", err)
	}
	if s.Revision != revision {
		return Suggestion{}, ErrSuggestionStale
	}
	if s.State != SuggestionStatePending {
		return Suggestion{}, ErrSuggestionState
	}
	hash := MemoryContentHash(s.Lesson)
	nowStr := now.UTC().Format(time.RFC3339)
	sourceSessionID := firstSourceSessionID(s)

	// An exact non-stale workspace or global row resolves the suggestion as
	// covered and mutates no memory.
	var sharedID int64
	err = tx.QueryRow(
		`SELECT id FROM memories WHERE content_hash = ? AND confidence NOT IN ('tentative','stale')
		 AND ((scope = 'workspace' AND ? <> '' AND scope_key = ?) OR scope = 'global')
		 LIMIT 1`,
		hash, workspace, workspace,
	).Scan(&sharedID)
	if err == nil {
		if _, err := tx.Exec(
			`UPDATE project_suggestions SET state = ?, memory_id = 0, resolved_at = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND project_id = ?`,
			SuggestionStateCovered, nowStr, nowStr, id, projectID,
		); err != nil {
			return Suggestion{}, fmt.Errorf("resolve suggestion covered: %w", err)
		}
		out, err := scanSuggestion(tx.QueryRow(
			`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
			id, projectID,
		))
		if err != nil {
			return Suggestion{}, fmt.Errorf("re-read suggestion: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return Suggestion{}, fmt.Errorf("commit approve suggestion: %w", err)
		}
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, fmt.Errorf("query shared covering memory: %w", err)
	}

	// An exact project row: tentative/stale rows are reused, confirmed rows are
	// refreshed keeping their wording.
	memoryID := s.MemoryID
	var before, after MemorySnapshot
	row, err := scanMemory(tx.QueryRow(
		`SELECT `+memoryColumns+` FROM memories WHERE content_hash = ? AND project_id = ? AND scope = 'project' LIMIT 1`,
		hash, projectID,
	))
	switch {
	case err == nil:
		before = snapshotOfMemory(row)
		memoryID = row.ID
		if row.Confidence == MemoryConfidenceConfirmed {
			if _, err := tx.Exec(
				`UPDATE memories SET kind = ?, source_session_id = COALESCE(NULLIF(?, ''), source_session_id), updated_at = ? WHERE id = ?`,
				s.Kind, sourceSessionID, nowStr, row.ID,
			); err != nil {
				return Suggestion{}, fmt.Errorf("refresh confirmed memory: %w", err)
			}
		} else {
			if _, err := tx.Exec(
				`UPDATE memories SET kind = ?, content = ?, content_hash = ?, confidence = 'confirmed',
				 source_session_id = COALESCE(NULLIF(?, ''), source_session_id), updated_at = ?
				 WHERE id = ?`,
				s.Kind, s.Lesson, hash, sourceSessionID, nowStr, row.ID,
			); err != nil {
				return Suggestion{}, fmt.Errorf("reuse project memory: %w", err)
			}
		}
		updated, err := scanMemory(tx.QueryRow(`SELECT `+memoryColumns+` FROM memories WHERE id = ?`, row.ID))
		if err != nil {
			return Suggestion{}, fmt.Errorf("re-read project memory: %w", err)
		}
		after = snapshotOfMemory(updated)
	case errors.Is(err, sql.ErrNoRows):
		inserted, err := tx.Exec(
			`INSERT INTO memories (project_id, kind, content, content_hash, confidence, source_session_id, created_at, updated_at, scope, scope_key, owner_id, learned_agent, learned_step, confirmed_by)
			 VALUES (?, ?, ?, ?, 'confirmed', COALESCE(NULLIF(?, ''), ''), ?, ?, 'project', '', '', '', 0, '[]')`,
			projectID, s.Kind, s.Lesson, hash, sourceSessionID, nowStr, nowStr,
		)
		if err != nil {
			return Suggestion{}, fmt.Errorf("create project memory: %w", err)
		}
		memoryID, err = inserted.LastInsertId()
		if err != nil {
			return Suggestion{}, fmt.Errorf("project memory last insert id: %w", err)
		}
		if err := pruneMemories(tx, projectID); err != nil {
			return Suggestion{}, err
		}
		created, err := scanMemory(tx.QueryRow(`SELECT `+memoryColumns+` FROM memories WHERE id = ?`, memoryID))
		if err != nil {
			return Suggestion{}, fmt.Errorf("re-read created project memory: %w", err)
		}
		before = MemorySnapshot{}
		after = snapshotOfMemory(created)
	default:
		return Suggestion{}, fmt.Errorf("query project memory: %w", err)
	}

	beforeJSON, err := json.Marshal(before)
	if err != nil {
		return Suggestion{}, fmt.Errorf("marshal before memory snapshot: %w", err)
	}
	afterJSON, err := json.Marshal(after)
	if err != nil {
		return Suggestion{}, fmt.Errorf("marshal after memory snapshot: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE project_suggestions SET state = ?, memory_id = ?, before_memory_json = ?, after_memory_json = ?, resolved_at = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND project_id = ?`,
		SuggestionStateApproved, memoryID, string(beforeJSON), string(afterJSON), nowStr, nowStr, id, projectID,
	); err != nil {
		return Suggestion{}, fmt.Errorf("approve suggestion: %w", err)
	}
	out, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if err != nil {
		return Suggestion{}, fmt.Errorf("re-read suggestion: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Suggestion{}, fmt.Errorf("commit approve suggestion: %w", err)
	}
	return out, nil
}

// SuggestionMemoryStatus compares the stored approval snapshot with its linked
// record in project memory. Read errors produce unknown and an error. Only an
// approved suggestion has a status; any other state is the empty status. The
// linked row is read by id within the row's project-memory scope and project,
// never by lesson text or in another scope.
func (db *DB) SuggestionMemoryStatus(ctx context.Context, row Suggestion) (SuggestionMemoryStatus, error) {
	if row.State != SuggestionStateApproved {
		return "", nil
	}
	if row.MemoryID == 0 || isZeroSnapshot(row.AfterMemory) {
		return SuggestionMemoryUnknown, nil
	}
	m, err := scanMemory(db.sqlDB.QueryRow(
		`SELECT `+memoryColumns+` FROM memories WHERE id = ? AND scope = ? AND project_id = ?`,
		row.MemoryID, MemoryScopeProject, row.ProjectID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return SuggestionMemoryMissing, nil
	}
	if err != nil {
		return SuggestionMemoryUnknown, fmt.Errorf("query linked memory: %w", err)
	}
	if sameMemorySnapshot(snapshotOfMemory(m), row.AfterMemory) {
		return SuggestionMemoryMatch, nil
	}
	return SuggestionMemoryChanged, nil
}

// UndoSuggestion undoes an approved suggestion in ONE transaction. It reads the
// linked memory row and requires it to be project-scoped, owned by projectID and
// exactly equal to the stored after snapshot; anything else is ErrUndoUnsafe and
// changes nothing. It deletes a row the approval created, or restores the stored
// before snapshot of a row it reused or refreshed, then marks the suggestion
// undone. Undo never writes a workspace or global memory.
func (db *DB) UndoSuggestion(ctx context.Context, projectID, id int64, now time.Time) (Suggestion, error) {
	tx, err := db.sqlDB.Begin()
	if err != nil {
		return Suggestion{}, fmt.Errorf("begin undo suggestion: %w", err)
	}
	defer tx.Rollback()

	s, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if err != nil {
		return Suggestion{}, fmt.Errorf("query suggestion: %w", err)
	}
	if s.State != SuggestionStateApproved {
		return Suggestion{}, ErrSuggestionState
	}

	row, err := scanMemory(tx.QueryRow(`SELECT `+memoryColumns+` FROM memories WHERE id = ?`, s.MemoryID))
	if errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, ErrUndoUnsafe
	}
	if err != nil {
		return Suggestion{}, fmt.Errorf("query linked memory: %w", err)
	}
	if row.Scope != MemoryScopeProject || row.ProjectID != projectID || !sameMemorySnapshot(snapshotOfMemory(row), s.AfterMemory) {
		return Suggestion{}, ErrUndoUnsafe
	}

	if isZeroSnapshot(s.BeforeMemory) {
		if _, err := tx.Exec(`DELETE FROM memories WHERE id = ?`, s.MemoryID); err != nil {
			return Suggestion{}, fmt.Errorf("delete approved memory: %w", err)
		}
	} else {
		if err := applySnapshot(tx, s.MemoryID, s.BeforeMemory); err != nil {
			return Suggestion{}, err
		}
	}

	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.Exec(
		`UPDATE project_suggestions SET state = ?, resolved_at = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND project_id = ?`,
		SuggestionStateUndone, nowStr, nowStr, id, projectID,
	); err != nil {
		return Suggestion{}, fmt.Errorf("undo suggestion: %w", err)
	}
	out, err := scanSuggestion(tx.QueryRow(
		`SELECT `+suggestionColumns+` FROM project_suggestions WHERE id = ? AND project_id = ?`,
		id, projectID,
	))
	if err != nil {
		return Suggestion{}, fmt.Errorf("re-read suggestion: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Suggestion{}, fmt.Errorf("commit undo suggestion: %w", err)
	}
	return out, nil
}

// ReviewedLesson returns the suggestion's current reviewed lesson text, scoped to
// the owning project. It mutates nothing.
func (db *DB) ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error) {
	var lesson string
	err := db.sqlDB.QueryRow(
		`SELECT lesson FROM project_suggestions WHERE id = ? AND project_id = ?`,
		suggestionID, projectID,
	).Scan(&lesson)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrSuggestionNotFound
	}
	if err != nil {
		return "", fmt.Errorf("query reviewed lesson: %w", err)
	}
	return lesson, nil
}

// GenerationTurnExists reports whether generation still holds an archived turn
// whose turn_seq is turnSeq, so a citation that outlived the live branch can be
// rechecked.
func (db *DB) GenerationTurnExists(generationID string, turnSeq int) (bool, error) {
	var one int
	err := db.sqlDB.QueryRow(
		`SELECT 1 FROM generation_turns WHERE generation_id = ? AND turn_seq = ? LIMIT 1`,
		generationID, turnSeq,
	).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("query generation turn: %w", err)
	}
	return true, nil
}
