package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Message struct {
	ID              int64
	Role            string
	Content         string
	ContentType     string
	Reasoning       string
	ThinkDurationMs int64
	CreatedAt       time.Time
	Final           bool
	ParentID        int64
	// StepSeq is the step that produced the message (narration only); 0 when
	// the message belongs to no step.
	StepSeq int64
	// ImagesJSON is the JSON array of image refs the message carried; ""
	// means none. It is stored and returned raw: the session parses it.
	ImagesJSON string
	// ReflectionJSON is the message's validated ReflectionCandidate, when
	// ContentType is "reflection". Empty for every other message.
	ReflectionJSON string
}

type Session struct {
	ID          string
	ProjectID   int64
	Title       string
	TitleManual bool
	StartedAt   time.Time
	EndedAt     *time.Time
	Summary     string
	// ActiveRoot and WorktreeBranch record the session's worktree rebind.
	// Both empty when the session operates at the project root.
	ActiveRoot     string
	WorktreeBranch string
	// WorktreeTargetBranch is the project branch the isolated session's
	// worktree branch is destined to merge into. Persisted so a later
	// session/merge can reject a caller-supplied target that differs.
	// Empty when the session operates at the project root.
	WorktreeTargetBranch string
	// WorktreeBaseSha is the commit the worktree branch started from.
	// Persisted so a resumed isolated session can diff stably against the
	// original base rather than recomputing a merge-base that may have
	// moved. Empty when the session operates at the project root.
	WorktreeBaseSha string
}

// CreateSession inserts a new agent_sessions row. The session id is generated
// by the caller (session.State) and is the primary key.
func (db *DB) CreateSession(sessionID string, projectID int64, title string, startedAt time.Time) error {
	_, err := db.sqlDB.Exec(
		`INSERT INTO agent_sessions (id, project_id, title, started_at)
		 VALUES (?, ?, ?, ?)`,
		sessionID, projectID, title, startedAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSession returns the session row for the given ID.
func (db *DB) GetSession(sessionID string) (Session, error) {
	var s Session
	var startedAt string
	var titleManual int
	var endedAt, summary, activeRoot, worktreeBranch, worktreeTargetBranch, worktreeBaseSha sql.NullString
	row := db.sqlDB.QueryRow(
		`SELECT id, project_id, title, title_manual, started_at, ended_at, summary, active_root, worktree_branch, worktree_target_branch, worktree_base_sha FROM agent_sessions WHERE id = ?`,
		sessionID,
	)
	if err := row.Scan(&s.ID, &s.ProjectID, &s.Title, &titleManual, &startedAt, &endedAt, &summary, &activeRoot, &worktreeBranch, &worktreeTargetBranch, &worktreeBaseSha); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, fmt.Errorf("session not found: %s", sessionID)
		}
		return Session{}, fmt.Errorf("load session: %w", err)
	}
	s.TitleManual = titleManual != 0
	parsedStarted, err := time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return Session{}, fmt.Errorf("parse started_at: %w", err)
	}
	s.StartedAt = parsedStarted.UTC()
	if endedAt.Valid {
		parsedEnded, err := time.Parse(time.RFC3339, endedAt.String)
		if err != nil {
			return Session{}, fmt.Errorf("parse ended_at: %w", err)
		}
		parsedEnded = parsedEnded.UTC()
		s.EndedAt = &parsedEnded
	}
	if summary.Valid {
		s.Summary = summary.String
	}
	if activeRoot.Valid {
		s.ActiveRoot = activeRoot.String
	}
	if worktreeBranch.Valid {
		s.WorktreeBranch = worktreeBranch.String
	}
	if worktreeTargetBranch.Valid {
		s.WorktreeTargetBranch = worktreeTargetBranch.String
	}
	if worktreeBaseSha.Valid {
		s.WorktreeBaseSha = worktreeBaseSha.String
	}
	return s, nil
}

// UpdateSessionTitle sets the title on an existing session row (F13) and
// records whether the title was set manually, so re-titling treats
// manual names as authoritative across restarts.
func (db *DB) UpdateSessionTitle(sessionID string, title string, manual bool) error {
	manualInt := 0
	if manual {
		manualInt = 1
	}
	_, err := db.sqlDB.Exec(
		`UPDATE agent_sessions SET title = ?, title_manual = ? WHERE id = ?`,
		title, manualInt, sessionID,
	)
	if err != nil {
		return fmt.Errorf("update session title: %w", err)
	}
	return nil
}

// SessionTitles answers the titles of the named sessions of one project. A
// session with no title, or not in the project, is left out.
func (db *DB) SessionTitles(projectID int64, ids []string) (map[string]string, error) {
	titles := make(map[string]string, len(ids))
	unique := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return titles, nil
	}
	placeholders := make([]string, len(unique))
	args := make([]any, 0, len(unique)+1)
	args = append(args, projectID)
	for i, id := range unique {
		placeholders[i] = "?"
		args = append(args, id)
	}
	rows, err := db.sqlDB.Query(
		`SELECT id, COALESCE(title, '') FROM agent_sessions
		 WHERE project_id = ? AND id IN (`+strings.Join(placeholders, ",")+`)`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("query session titles: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, fmt.Errorf("scan session title: %w", err)
		}
		if strings.TrimSpace(title) != "" {
			titles[id] = title
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session titles: %w", err)
	}
	return titles, nil
}

// EndSession sets ended_at and summary on an existing session row.
func (db *DB) EndSession(sessionID string, endedAt time.Time, summary string) error {
	_, err := db.sqlDB.Exec(
		`UPDATE agent_sessions SET ended_at = ?, summary = ? WHERE id = ?`,
		endedAt.UTC().Format(time.RFC3339), summary, sessionID,
	)
	if err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	return nil
}

// SessionSummary is a lightweight projection of an ended session for
// start-of-session orientation injection.
type SessionSummary struct {
	SessionID string
	Title     string
	EndedAt   time.Time
	Summary   string
}

// RecentSessionSummaries returns ended sessions with a non-empty summary for
// the project, newest ended_at first. excludeSessionID (typically the
// just-started session) is skipped; pass "" to exclude nothing.
func (db *DB) RecentSessionSummaries(projectID int64, excludeSessionID string, limit int) ([]SessionSummary, error) {
	if limit <= 0 {
		limit = 3
	}
	rows, err := db.sqlDB.Query(
		`SELECT id, COALESCE(title, ''), ended_at, summary
		 FROM agent_sessions
		 WHERE project_id = ? AND id != ? AND ended_at IS NOT NULL
		   AND summary IS NOT NULL AND summary != ''
		 ORDER BY ended_at DESC LIMIT ?`,
		projectID, excludeSessionID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query session summaries: %w", err)
	}
	defer rows.Close()
	var out []SessionSummary
	for rows.Next() {
		var s SessionSummary
		var endedAt string
		if err := rows.Scan(&s.SessionID, &s.Title, &endedAt, &s.Summary); err != nil {
			return nil, fmt.Errorf("scan session summary: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339, endedAt)
		if err != nil {
			return nil, fmt.Errorf("parse ended_at: %w", err)
		}
		s.EndedAt = parsed.UTC()
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session summaries: %w", err)
	}
	return out, nil
}

// UpdateSessionWorkspace records the session's active workspace root,
// worktree branch, the branch the worktree is destined to merge into, and
// the commit the worktree branch started from. All four are stored empty
// when the session operates at the project root.
func (db *DB) UpdateSessionWorkspace(sessionID, activeRoot, branch, targetBranch, baseSha string) error {
	_, err := db.sqlDB.Exec(
		`UPDATE agent_sessions SET active_root = ?, worktree_branch = ?, worktree_target_branch = ?, worktree_base_sha = ? WHERE id = ?`,
		activeRoot, branch, targetBranch, baseSha, sessionID,
	)
	if err != nil {
		return fmt.Errorf("update session workspace: %w", err)
	}
	return nil
}

// SaveMessage appends a message to the session transcript. reasoning and
// thinkDuration are the model's captured reasoning/thinking text and how
// long it took, if any (empty string / zero duration otherwise) — both
// stored as SQL NULL so a message with no captured reasoning round-trips
// identically to how it did before these columns existed. parentID is the
// parent message's DB id (0 = root, stored as NULL). Returns the inserted
// row id.
func (db *DB) SaveMessage(sessionID string, role string, content string, contentType string, createdAt time.Time, reasoning string, thinkDuration time.Duration, final bool, parentID int64) (int64, error) {
	return db.SaveMessageStep(sessionID, role, content, contentType, createdAt, reasoning, thinkDuration, final, parentID, 0)
}

// SaveMessageStep is SaveMessage plus the step the message belongs to
// (stepSeq 0 stores NULL).
func (db *DB) SaveMessageStep(sessionID string, role string, content string, contentType string, createdAt time.Time, reasoning string, thinkDuration time.Duration, final bool, parentID int64, stepSeq int64) (int64, error) {
	return db.SaveMessageWithImages(sessionID, role, content, contentType, createdAt, reasoning, thinkDuration, final, parentID, stepSeq, "")
}

// SaveMessageWithImages is SaveMessageStep plus the message's image refs,
// already marshalled to JSON. An empty imagesJSON stores ”.
func (db *DB) SaveMessageWithImages(sessionID, role, content, contentType string, createdAt time.Time, reasoning string, thinkDuration time.Duration, final bool, parentID, stepSeq int64, imagesJSON string) (int64, error) {
	var reasoningArg sql.NullString
	if reasoning != "" {
		reasoningArg = sql.NullString{String: reasoning, Valid: true}
	}
	var thinkDurationArg sql.NullInt64
	if thinkDuration > 0 {
		thinkDurationArg = sql.NullInt64{Int64: thinkDuration.Milliseconds(), Valid: true}
	}
	var contentTypeArg sql.NullString
	if contentType != "" && contentType != "plain" {
		contentTypeArg = sql.NullString{String: contentType, Valid: true}
	}
	var parentArg sql.NullInt64
	if parentID > 0 {
		parentArg = sql.NullInt64{Int64: parentID, Valid: true}
	}
	var stepArg sql.NullInt64
	if stepSeq > 0 {
		stepArg = sql.NullInt64{Int64: stepSeq, Valid: true}
	}
	res, err := db.sqlDB.Exec(
		`INSERT INTO messages (session_id, role, content, content_type, reasoning, think_duration_ms, created_at, final, parent_id, step_seq, images_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, role, content, contentTypeArg, reasoningArg, thinkDurationArg, createdAt.UTC().Format(time.RFC3339), final, parentArg, stepArg, imagesJSON,
	)
	if err != nil {
		return 0, fmt.Errorf("save message: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("last insert id: %w", err)
	}
	return id, nil
}

// GetLeafMessageID returns the session's current active-branch leaf id.
//
// The stored state distinguishes three cases (AUD-09):
//
//   - leaf_message_id = N (> 0): the tip is message N.
//   - branch_emptied = 1 (or a legacy stored 0): the branch was explicitly
//     rewound to before the first turn, so there is no active branch and 0 is
//     returned. This must not fall back to MAX(id), which would resurrect the
//     branch the user rewound away from.
//   - leaf_message_id IS NULL and branch_emptied = 0: the tip was never
//     recorded (e.g. a session where SetBranchLeaf was never called), so fall
//     back to MAX(id) of the session's messages for cold-start
//     reconstruction.
//
// Returns 0 if the session has no messages.
func (db *DB) GetLeafMessageID(sessionID string) (int64, error) {
	var leaf sql.NullInt64
	var emptied int64
	row := db.sqlDB.QueryRow(`SELECT leaf_message_id, branch_emptied FROM agent_sessions WHERE id = ?`, sessionID)
	if err := row.Scan(&leaf, &emptied); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("get leaf message id: %w", err)
	}
	if emptied != 0 {
		// The branch was explicitly rewound to the empty root.
		return 0, nil
	}
	if leaf.Valid {
		if leaf.Int64 > 0 {
			return leaf.Int64, nil
		}
		// A stored zero (legacy databases, from before the empty root was
		// representable) is also an intentional empty root, not "unset".
		return 0, nil
	}
	// Fallback: newest message id in the session.
	var maxID sql.NullInt64
	if err := db.sqlDB.QueryRow(`SELECT MAX(id) FROM messages WHERE session_id = ?`, sessionID).Scan(&maxID); err != nil {
		return 0, fmt.Errorf("get max message id: %w", err)
	}
	if !maxID.Valid {
		return 0, nil
	}
	return maxID.Int64, nil
}

// SetBranchLeaf records leafID as the session's current active branch tip.
// A leafID <= 0 means "no active branch" (the branch was rewound to before
// the first turn): it is stored as an explicitly emptied root rather than as
// leaf_message_id = 0, because that column references messages(id) and a
// literal 0 violates the foreign key (AUD-09).
func (db *DB) SetBranchLeaf(sessionID string, leafID int64) error {
	if leafID > 0 {
		if _, err := db.sqlDB.Exec(
			`UPDATE agent_sessions SET leaf_message_id = ?, branch_emptied = 0 WHERE id = ?`,
			leafID, sessionID); err != nil {
			return fmt.Errorf("set branch leaf: %w", err)
		}
		return nil
	}
	if _, err := db.sqlDB.Exec(
		`UPDATE agent_sessions SET leaf_message_id = NULL, branch_emptied = 1 WHERE id = ?`,
		sessionID); err != nil {
		return fmt.Errorf("clear branch leaf: %w", err)
	}
	return nil
}

const branchCTE = `
WITH RECURSIVE chain(id, parent_id) AS (
    SELECT id, parent_id FROM messages
     WHERE id = ? AND session_id = ?
    UNION ALL
    SELECT m.id, m.parent_id FROM messages m
      JOIN chain c ON m.id = c.parent_id
     WHERE m.session_id = ?
)
SELECT m.id, m.role, m.content, m.content_type, m.reasoning, m.think_duration_ms,
       m.created_at, m.final, m.parent_id, m.step_seq, m.images_json, m.reflection_json
  FROM messages m
  JOIN chain c ON m.id = c.id
 ORDER BY m.id ASC`

// scanMessage scans one message row, resolving nullable columns and
// parsing the RFC3339 timestamp.
func scanMessage(rows *sql.Rows) (Message, error) {
	var m Message
	var created string
	var reasoning sql.NullString
	var thinkDurationMs sql.NullInt64
	var contentType sql.NullString
	var final sql.NullInt64
	var parentID sql.NullInt64
	var stepSeq sql.NullInt64
	if err := rows.Scan(&m.ID, &m.Role, &m.Content, &contentType, &reasoning, &thinkDurationMs, &created, &final, &parentID, &stepSeq, &m.ImagesJSON, &m.ReflectionJSON); err != nil {
		return Message{}, fmt.Errorf("scan message: %w", err)
	}
	if contentType.Valid {
		m.ContentType = contentType.String
	}
	if reasoning.Valid {
		m.Reasoning = reasoning.String
	}
	if thinkDurationMs.Valid {
		m.ThinkDurationMs = thinkDurationMs.Int64
	}
	m.Final = final.Valid && final.Int64 != 0
	if parentID.Valid {
		m.ParentID = parentID.Int64
	}
	if stepSeq.Valid {
		m.StepSeq = stepSeq.Int64
	}
	parsed, err := time.Parse(time.RFC3339, created)
	if err != nil {
		return Message{}, fmt.Errorf("parse created_at: %w", err)
	}
	m.CreatedAt = parsed.UTC()
	return m, nil
}

// MessagesOnBranch returns the message rows from the root down to leafID
// (inclusive), following parent_id links. The slice is in chronological order.
func (db *DB) MessagesOnBranch(sessionID string, leafID int64) ([]Message, error) {
	if leafID <= 0 {
		return nil, nil
	}
	rows, err := db.sqlDB.Query(branchCTE, leafID, sessionID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("query branch messages: %w", err)
	}
	defer rows.Close()

	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListBranches returns the distinct leaf message ids reachable in the session
// (every message with no children is a leaf = a branch tip). The current leaf
// is included.
func (db *DB) ListBranches(sessionID string) ([]int64, error) {
	rows, err := db.sqlDB.Query(
		`SELECT m.id FROM messages m
		 WHERE m.session_id = ?
		   AND NOT EXISTS (SELECT 1 FROM messages c WHERE c.session_id = ? AND c.parent_id = m.id)
		 ORDER BY m.id ASC`,
		sessionID, sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list branches: %w", err)
	}
	defer rows.Close()
	var leaves []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		leaves = append(leaves, id)
	}
	return leaves, rows.Err()
}

// GetMessages returns all messages for a session in chronological order.
func (db *DB) GetMessages(sessionID string) ([]Message, error) {
	rows, err := db.sqlDB.Query(
		`SELECT id, role, content, content_type, reasoning, think_duration_ms, created_at, final, parent_id, step_seq, images_json, reflection_json
		 FROM messages
		 WHERE session_id = ?
		 ORDER BY id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	defer rows.Close()

	var messages []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate message rows: %w", err)
	}
	return messages, nil
}

// WorkReport returns the content of one persisted subagent report, identified
// by its exact session and message id. It loads one row and requires the
// message to carry the subagent-report content type; a missing row, wrong
// session or wrong type is an unavailable error, never a fabricated report.
// It never loads message history or parses narration to locate a report.
func (db *DB) WorkReport(sessionID string, messageID int64) (string, error) {
	if sessionID == "" || messageID <= 0 {
		return "", fmt.Errorf("work report unavailable")
	}
	var content string
	var contentType sql.NullString
	err := db.sqlDB.QueryRow(
		`SELECT content, content_type FROM messages WHERE session_id=? AND id=?`,
		sessionID, messageID).Scan(&content, &contentType)
	if err != nil {
		return "", fmt.Errorf("work report unavailable: %w", err)
	}
	if !contentType.Valid || contentType.String != "subagent_report" {
		return "", fmt.Errorf("work report unavailable: message is not a subagent report")
	}
	return content, nil
}

// DeleteSession deletes a session and its messages (via CASCADE). It also
// removes session-scoped rows in tables that do not declare an FK back to
// agent_sessions: snapshots, file_reads, file_writes, session_state, and
// scratchpad_entries. FTS rows for generation turns are removed by the AFTER
// DELETE trigger on generation_turns (see migrations.go).
func (db *DB) DeleteSession(ctx context.Context, sessionID string) (bool, error) {
	tx, err := db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("delete session: begin tx: %w", err)
	}
	defer tx.Rollback()

	// Explicitly clean up tables without a foreign-key relationship to
	// agent_sessions so deleting a session does not leave orphaned metadata.
	if _, err := tx.ExecContext(ctx, "DELETE FROM snapshots WHERE session_id = ?", sessionID); err != nil {
		return false, fmt.Errorf("delete session snapshots: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM file_reads WHERE session_id = ?", sessionID); err != nil {
		return false, fmt.Errorf("delete session file reads: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM file_writes WHERE session_id = ?", sessionID); err != nil {
		return false, fmt.Errorf("delete session file writes: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM session_state WHERE session_id = ?", sessionID); err != nil {
		return false, fmt.Errorf("delete session state: %w", err)
	}
	// The scratchpad has no FK either, so a deleted session's notes would stay
	// behind for the lifetime of the database and keep resurfacing under the
	// same session id.
	if _, err := tx.ExecContext(ctx, "DELETE FROM scratchpad_entries WHERE session_id = ?", sessionID); err != nil {
		return false, fmt.Errorf("delete session scratchpad: %w", err)
	}

	res, err := tx.ExecContext(ctx, "DELETE FROM agent_sessions WHERE id = ?", sessionID)
	if err != nil {
		return false, fmt.Errorf("delete session: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete session rows affected: %w", err)
	}
	// Clean up content_blobs that are no longer referenced by any
	// generation_turn. The cascade delete above removed this session's
	// turns, so any blobs only referenced by this session are now orphans.
	if err := db.DeleteSessionBlobs(tx); err != nil {
		return false, fmt.Errorf("delete session blobs: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("delete session: commit: %w", err)
	}
	return n > 0, nil
}

// SessionEntry is a single row returned by ListSessions, projected from an
// agent_sessions row joined to its project root and message activity.
type SessionEntry struct {
	SessionID    string
	Cwd          string
	Title        string
	UpdatedAt    time.Time
	MessageCount int
	EndedAt      *time.Time
	// ExternalAgent names the external agent the session runs on: the
	// binding's Title, else its Agent. Empty for Marshal's own sessions, and
	// for a binding that cannot be read back (a list must not fail on one
	// row).
	ExternalAgent string
}

const (
	listSessionsDefaultLimit = 50
	listSessionsMaxLimit     = 200
)

const listSessionsSQL = `
WITH session_stats AS (
    SELECT session_id, MAX(created_at) AS updated_at, COUNT(*) AS message_count
      FROM messages
     GROUP BY session_id
)
SELECT s.id, p.root_path, s.title,
       COALESCE(ss.updated_at, s.started_at) AS updated_at,
       COALESCE(ss.message_count, 0)        AS message_count,
       s.ended_at,
       xs.value                             AS external_agent
  FROM agent_sessions s
  JOIN projects p ON p.id = s.project_id
  LEFT JOIN session_stats ss ON ss.session_id = s.id
  LEFT JOIN session_state xs ON xs.session_id = s.id AND xs.key = 'external_agent'
 WHERE p.root_path = ?
 ORDER BY updated_at DESC, s.id DESC
 LIMIT ? OFFSET ?`

// ListSessions returns sessions whose project root matches cwd, newest
// activity first. cursor is an opaque decimal offset returned by a previous
// nextCursor; pass "" to start from the beginning. limit defaults to 50 and
// is clamped to [1, 200]. The returned nextCursor is empty when no more rows
// remain. A cursor that cannot be decoded returns an error.
func (db *DB) ListSessions(ctx context.Context, cwd, cursor string, limit int) ([]SessionEntry, string, error) {
	if limit <= 0 {
		limit = listSessionsDefaultLimit
	}
	if limit > listSessionsMaxLimit {
		limit = listSessionsMaxLimit
	}

	offset, err := decodeListCursor(cursor)
	if err != nil {
		return nil, "", fmt.Errorf("decode session list cursor: %w", err)
	}

	rows, err := db.sqlDB.QueryContext(ctx, listSessionsSQL, cwd, limit+1, offset)
	if err != nil {
		return nil, "", fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	var out []SessionEntry
	for rows.Next() {
		var (
			e         SessionEntry
			updatedAt string
			title     sql.NullString
			endedAt   sql.NullString
			binding   sql.NullString
		)
		if err := rows.Scan(&e.SessionID, &e.Cwd, &title, &updatedAt, &e.MessageCount, &endedAt, &binding); err != nil {
			return nil, "", fmt.Errorf("scan session row: %w", err)
		}
		if title.Valid {
			e.Title = title.String
		}
		if binding.Valid {
			e.ExternalAgent = externalAgentLabel(binding.String)
		}
		parsed, perr := time.Parse(time.RFC3339, updatedAt)
		if perr != nil {
			return nil, "", fmt.Errorf("parse updated_at %q: %w", updatedAt, perr)
		}
		e.UpdatedAt = parsed.UTC()
		if endedAt.Valid {
			et, perr := time.Parse(time.RFC3339, endedAt.String)
			if perr != nil {
				return nil, "", fmt.Errorf("parse ended_at %q: %w", endedAt.String, perr)
			}
			et = et.UTC()
			e.EndedAt = &et
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("iterate session rows: %w", err)
	}

	var nextCursor string
	if len(out) > limit {
		nextCursor = encodeListCursor(offset + limit)
		out = out[:limit]
	}
	return out, nextCursor, nil
}

// externalAgentLabel reads an external-agent binding's stored session_state
// value: the agent's title, else its name, so a list names the agent even
// after the entry is renamed or removed. A value that does not decode yields
// "" — a list must not fail on one row.
func externalAgentLabel(raw string) string {
	var binding ExternalAgentSession
	if err := json.Unmarshal([]byte(raw), &binding); err != nil {
		return ""
	}
	if binding.Title != "" {
		return binding.Title
	}
	return binding.Agent
}

func encodeListCursor(offset int) string {
	return strconv.Itoa(offset)
}

func decodeListCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(cursor)
	if err != nil {
		return 0, err
	}
	if n < 0 {
		return 0, fmt.Errorf("negative cursor offset: %d", n)
	}
	return n, nil
}
