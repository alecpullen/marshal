package preferences

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const recordColumns = `id, state, origin, text, original_text, rationale, fingerprint, revision, sources_json, created_at, updated_at, resolved_at`

// Open opens or creates the ledger, applies its own schema, and returns the
// store. The host identity is a random 32-hex value written into the ledger's
// meta table on first open; it is never taken from a caller.
func Open(in OpenInput) (*Store, error) {
	sqlDB, err := openLedgerDB(in.Path)
	if err != nil {
		return nil, err
	}
	if err := applyLedgerMigrations(sqlDB); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	now := in.Now
	if now == nil {
		now = time.Now
	}
	hostID, err := ensureHostID(sqlDB)
	if err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return &Store{db: sqlDB, hostID: hostID, now: now}, nil
}

// ensureHostID reads the ledger's host identity, generating one on first open
// in the same transaction that writes it.
func ensureHostID(db *sql.DB) (string, error) {
	var id string
	err := withImmediateTx(context.Background(), db, "preferences host id", func(tx execer) error {
		err := tx.QueryRow(`SELECT value FROM meta WHERE key = 'host_id'`).Scan(&id)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read preferences host id: %w", err)
		}
		id, err = newID()
		if err != nil {
			return fmt.Errorf("generate preferences host id: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES ('host_id', ?)`, id); err != nil {
			return fmt.Errorf("write preferences host id: %w", err)
		}
		return nil
	})
	return id, err
}

// newID returns a fresh random 16-byte hex identifier (32 characters).
func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// HostID is the ledger's server-generated host identity.
func (s *Store) HostID() string { return s.hostID }

// SQLDB exposes the raw connection for tests that inject a failing trigger.
func (s *Store) SQLDB() *sql.DB { return s.db }

func (s *Store) Close() error {
	if s.db != nil {
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}

func (s *Store) clock() time.Time { return s.now().UTC() }

func formatStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseStamp(v string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("preferences: parse timestamp %q: %w", v, err)
	}
	return t, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRecord(sc rowScanner) (Record, error) {
	var (
		rec                              Record
		state, origin                    string
		sourcesJSON                      string
		createdAt, updatedAt, resolvedAt string
	)
	if err := sc.Scan(&rec.ID, &state, &origin, &rec.Text, &rec.OriginalText, &rec.Rationale,
		&rec.Fingerprint, &rec.Revision, &sourcesJSON, &createdAt, &updatedAt, &resolvedAt); err != nil {
		return Record{}, err
	}
	rec.State = State(state)
	rec.Origin = Origin(origin)
	if sourcesJSON != "" {
		if err := json.Unmarshal([]byte(sourcesJSON), &rec.Sources); err != nil {
			return Record{}, fmt.Errorf("preferences: decode sources: %w", err)
		}
	}
	var err error
	if rec.CreatedAt, err = parseStamp(createdAt); err != nil {
		return Record{}, err
	}
	if rec.UpdatedAt, err = parseStamp(updatedAt); err != nil {
		return Record{}, err
	}
	if resolvedAt != "" {
		t, err := parseStamp(resolvedAt)
		if err != nil {
			return Record{}, err
		}
		rec.ResolvedAt = &t
	}
	return rec, nil
}

func marshalSources(sources []Source) (string, error) {
	if len(sources) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return "", fmt.Errorf("preferences: encode sources: %w", err)
	}
	return string(raw), nil
}

func marshalSourceRefs(sources []Source) (string, error) {
	refs := make([]SourceRef, 0, len(sources))
	for _, s := range sources {
		refs = append(refs, s.SourceRef)
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return "", fmt.Errorf("preferences: encode source refs: %w", err)
	}
	return string(raw), nil
}

func getRecordTx(tx execer, id string) (Record, bool, error) {
	row := tx.QueryRow(`SELECT `+recordColumns+` FROM preferences WHERE id = ?`, id)
	rec, err := scanRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("preferences: read record: %w", err)
	}
	return rec, true, nil
}

// proposalForTx reads the record committed under one idempotency tuple.
func proposalForTx(tx execer, projectID int64, sessionID, reflectionID string, candidateIdx int) (Record, bool, error) {
	row := tx.QueryRow(`SELECT `+recordColumns+` FROM preferences
		WHERE project_id = ? AND session_id = ? AND reflection_id = ? AND candidate_index = ?`,
		projectID, sessionID, reflectionID, candidateIdx)
	rec, err := scanRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("preferences: read proposal: %w", err)
	}
	return rec, true, nil
}

func sourceSame(a, b SourceRef) bool {
	return a.Origin == b.Origin && a.SessionID == b.SessionID &&
		a.ReflectionID == b.ReflectionID && a.SuggestionID == b.SuggestionID
}

// duplicateTx finds an existing record whose exact wording covers incoming:
// an active preference first, then a pending proposal (by current fingerprint
// or its immutable original wording), then resolved history.
func duplicateTx(tx execer, normalized, fingerprint string) (Record, bool, error) {
	// Active preference: exact current wording only.
	rows, err := tx.Query(`SELECT `+recordColumns+` FROM preferences WHERE state = 'active' AND fingerprint = ?`, fingerprint)
	if err != nil {
		return Record{}, false, fmt.Errorf("preferences: find active duplicate: %w", err)
	}
	var active []Record
	for rows.Next() {
		rec, err := scanRecord(rows)
		if err != nil {
			rows.Close()
			return Record{}, false, err
		}
		active = append(active, rec)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Record{}, false, fmt.Errorf("preferences: scan active duplicates: %w", err)
	}
	rows.Close()
	if len(active) > 0 {
		return active[0], true, nil
	}

	// Pending proposals: current fingerprint or immutable original wording,
	// so a candidate arriving again after an edit still merges into the same
	// proposal without overwriting the edit.
	pending, err := queryRecords(tx, `SELECT `+recordColumns+` FROM preferences WHERE state = 'pending'`)
	if err != nil {
		return Record{}, false, err
	}
	var matches []Record
	for _, rec := range pending {
		if rec.Fingerprint == fingerprint || (rec.OriginalText != "" && Normalize(rec.OriginalText) == normalized) {
			matches = append(matches, rec)
		}
	}
	if len(matches) > 0 {
		sort.SliceStable(matches, func(i, j int) bool {
			if !matches[i].CreatedAt.Equal(matches[j].CreatedAt) {
				return matches[i].CreatedAt.Before(matches[j].CreatedAt)
			}
			return matches[i].ID < matches[j].ID
		})
		return matches[0], true, nil
	}

	// Resolved history: do not automatically reopen a decision.
	resolved, err := queryRecords(tx, `SELECT `+recordColumns+` FROM preferences WHERE state NOT IN ('active', 'pending')`)
	if err != nil {
		return Record{}, false, err
	}
	var resolvedMatches []Record
	for _, rec := range resolved {
		if rec.Fingerprint == fingerprint || (rec.OriginalText != "" && Normalize(rec.OriginalText) == normalized) {
			resolvedMatches = append(resolvedMatches, rec)
		}
	}
	if len(resolvedMatches) > 0 {
		sort.SliceStable(resolvedMatches, func(i, j int) bool {
			if !resolvedMatches[i].UpdatedAt.Equal(resolvedMatches[j].UpdatedAt) {
				return resolvedMatches[i].UpdatedAt.After(resolvedMatches[j].UpdatedAt)
			}
			return resolvedMatches[i].ID < resolvedMatches[j].ID
		})
		return resolvedMatches[0], true, nil
	}
	return Record{}, false, nil
}

func queryRecords(q execer, query string, args ...any) ([]Record, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("preferences: query records: %w", err)
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		rec, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("preferences: iterate records: %w", err)
	}
	return out, nil
}

// appendSourceToPendingTx adds src to rec's sources when its identity tuple is
// absent, leaving text, original_text, rationale and revision unchanged.
func appendSourceToPendingTx(tx execer, rec Record, src Source, now time.Time) (Record, error) {
	for _, existing := range rec.Sources {
		if sourceSame(existing.SourceRef, src.SourceRef) {
			return rec, nil
		}
	}
	rec.Sources = append(append([]Source(nil), rec.Sources...), src)
	raw, err := marshalSources(rec.Sources)
	if err != nil {
		return Record{}, err
	}
	if _, err := tx.Exec(`UPDATE preferences SET sources_json = ?, updated_at = ? WHERE id = ?`,
		raw, formatStamp(now), rec.ID); err != nil {
		return Record{}, fmt.Errorf("preferences: merge pending source: %w", err)
	}
	rec.UpdatedAt = now
	return rec, nil
}

// insertPendingTx inserts one pending proposal for src and returns it.
func insertPendingTx(tx execer, src Source, text string, now time.Time) (Record, error) {
	id, err := newID()
	if err != nil {
		return Record{}, err
	}
	fingerprint := Fingerprint(text)
	sources := []Source{src}
	raw, err := marshalSources(sources)
	if err != nil {
		return Record{}, err
	}
	if _, err := tx.Exec(`INSERT INTO preferences
		(id, state, origin, text, original_text, rationale, fingerprint, revision,
		 project_id, session_id, reflection_id, candidate_index, sources_json,
		 created_at, updated_at, resolved_at)
		VALUES (?, 'pending', ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, '')`,
		id, string(src.Origin), text, text, src.Rationale, fingerprint,
		src.ProjectID, src.SessionID, src.ReflectionID, src.CandidateIdx,
		raw, formatStamp(now), formatStamp(now)); err != nil {
		return Record{}, fmt.Errorf("preferences: insert proposal: %w", err)
	}
	return Record{
		ID:           id,
		State:        StatePending,
		Origin:       src.Origin,
		Text:         text,
		OriginalText: text,
		Rationale:    src.Rationale,
		Fingerprint:  fingerprint,
		Revision:     1,
		Sources:      sources,
		CreatedAt:    now,
		UpdatedAt:    now,
	}, nil
}

// Propose commits a pending proposal, or merges into the exact record the
// normalized text already has. created reports a newly committed pending row. It
// is idempotent on (ProjectID, SessionID, ReflectionID, CandidateIdx): a repeat
// commits nothing and returns the existing record with created false. A pending
// duplicate gains the new source and citations without changing Text,
// OriginalText, Rationale or Revision; a resolved duplicate keeps its state; an
// exact active preference returns that record with StateActive and created false,
// which the caller reports as covered.
func (s *Store) Propose(ctx context.Context, in ProposeInput) (Record, bool, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return Record{}, false, ErrEmptyText
	}
	src := in.Source
	now := s.clock()
	var (
		out     Record
		created bool
	)
	err := withImmediateTx(ctx, s.db, "propose preference", func(tx execer) error {
		if src.ReflectionID != "" {
			rec, ok, err := proposalForTx(tx, src.ProjectID, src.SessionID, src.ReflectionID, src.CandidateIdx)
			if err != nil {
				return err
			}
			if ok {
				out = rec
				return nil
			}
		}
		rec, ok, err := duplicateTx(tx, Normalize(text), Fingerprint(text))
		if err != nil {
			return err
		}
		if ok {
			if rec.State == StatePending {
				rec, err = appendSourceToPendingTx(tx, rec, src, now)
				if err != nil {
					return err
				}
			}
			out = rec
			return nil
		}
		rec, err = insertPendingTx(tx, src, text, now)
		if err != nil {
			return err
		}
		out = rec
		created = true
		return nil
	})
	if err != nil {
		return Record{}, false, err
	}
	return out, created, nil
}

// ProposalFor reports the record the idempotency tuple committed.
func (s *Store) ProposalFor(ctx context.Context, projectID int64, sessionID, reflectionID string, candidateIdx int) (Record, bool, error) {
	if reflectionID == "" {
		return Record{}, false, nil
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return Record{}, false, fmt.Errorf("preferences: proposal lookup connection: %w", err)
	}
	defer conn.Close()
	return proposalForTx(connExecer{ctx: ctx, conn: conn}, projectID, sessionID, reflectionID, candidateIdx)
}

// Active returns the active preferences in creation order: the prompt snapshot
// and nothing else.
func (s *Store) Active(ctx context.Context) ([]Record, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("preferences: active connection: %w", err)
	}
	defer conn.Close()
	records, err := queryRecords(connExecer{ctx: ctx, conn: conn}, `SELECT `+recordColumns+` FROM preferences WHERE state = 'active'`)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(records, func(i, j int) bool {
		if !records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].CreatedAt.Before(records[j].CreatedAt)
		}
		return records[i].ID < records[j].ID
	})
	if records == nil {
		records = []Record{}
	}
	return records, nil
}

// List returns every record: pending proposals, then active preferences, then
// resolved history (dismissed, covered, forgotten), each newest first.
func (s *Store) List(ctx context.Context) ([]Record, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("preferences: list connection: %w", err)
	}
	defer conn.Close()
	records, err := queryRecords(connExecer{ctx: ctx, conn: conn}, `SELECT `+recordColumns+` FROM preferences`)
	if err != nil {
		return nil, err
	}
	rank := func(st State) int {
		switch st {
		case StatePending:
			return 0
		case StateActive:
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		ri, rj := rank(records[i].State), rank(records[j].State)
		if ri != rj {
			return ri < rj
		}
		if !records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].CreatedAt.After(records[j].CreatedAt)
		}
		return records[i].ID < records[j].ID
	})
	if records == nil {
		records = []Record{}
	}
	return records, nil
}

// CreateManual saves a person's own preference as active at once: that action is
// the authorization and no citation is recorded. An exact active duplicate
// returns that record with StateActive and created false.
func (s *Store) CreateManual(ctx context.Context, text string) (Record, bool, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Record{}, false, ErrEmptyText
	}
	now := s.clock()
	fingerprint := Fingerprint(text)
	var (
		out     Record
		created bool
	)
	err := withImmediateTx(ctx, s.db, "create manual preference", func(tx execer) error {
		existing, err := queryRecords(tx, `SELECT `+recordColumns+` FROM preferences WHERE state = 'active' AND fingerprint = ?`, fingerprint)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			out = existing[0]
			return nil
		}
		id, err := newID()
		if err != nil {
			return err
		}
		sources := []Source{{SourceRef: SourceRef{Origin: OriginManual}}}
		raw, err := marshalSources(sources)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO preferences
			(id, state, origin, text, original_text, rationale, fingerprint, revision,
			 project_id, session_id, reflection_id, candidate_index, sources_json,
			 created_at, updated_at, resolved_at)
			VALUES (?, 'active', 'manual', ?, ?, '', ?, 1, 0, '', '', 0, ?, ?, ?, '')`,
			id, text, text, fingerprint, raw, formatStamp(now), formatStamp(now)); err != nil {
			return fmt.Errorf("preferences: insert manual preference: %w", err)
		}
		out = Record{
			ID:           id,
			State:        StateActive,
			Origin:       OriginManual,
			Text:         text,
			OriginalText: text,
			Fingerprint:  fingerprint,
			Revision:     1,
			Sources:      sources,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		created = true
		return nil
	})
	if err != nil {
		return Record{}, false, err
	}
	return out, created, nil
}

// Edit changes a pending proposal's or an active preference's Text when revision
// matches. It never changes OriginalText, Rationale or Sources.
func (s *Store) Edit(ctx context.Context, id string, revision int64, text string) (Record, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Record{}, ErrEmptyText
	}
	now := s.clock()
	fingerprint := Fingerprint(text)
	var out Record
	err := withImmediateTx(ctx, s.db, "edit preference", func(tx execer) error {
		rec, ok, err := getRecordTx(tx, id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if rec.Revision != revision {
			return ErrStale
		}
		if rec.State != StatePending && rec.State != StateActive {
			return ErrWrongState
		}
		others, err := queryRecords(tx, `SELECT `+recordColumns+` FROM preferences WHERE state = 'active' AND fingerprint = ? AND id <> ?`, fingerprint, id)
		if err != nil {
			return err
		}
		if len(others) > 0 {
			return ErrStale
		}
		if _, err := tx.Exec(`UPDATE preferences SET text = ?, fingerprint = ?, revision = ?, updated_at = ? WHERE id = ? AND revision = ?`,
			text, fingerprint, rec.Revision+1, formatStamp(now), id, revision); err != nil {
			return fmt.Errorf("preferences: update record: %w", err)
		}
		rec.Text = text
		rec.Fingerprint = fingerprint
		rec.Revision++
		rec.UpdatedAt = now
		out = rec
		return nil
	})
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

// Approve resolves a pending proposal inside one transaction: a stale revision is
// ErrStale, a non-pending record is ErrWrongState, an inaccessible inferred
// source is ErrSourceGone. When an identical active preference exists the
// proposal resolves as StateCovered without touching that preference (covered
// true); otherwise the proposal becomes active with the reviewed Text (covered
// false).
func (s *Store) Approve(ctx context.Context, in ApproveInput) (Record, bool, error) {
	now := s.clock()
	var (
		out     Record
		covered bool
	)
	err := withImmediateTx(ctx, s.db, "approve preference", func(tx execer) error {
		rec, ok, err := getRecordTx(tx, in.ID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if rec.Revision != in.Revision {
			return ErrStale
		}
		if rec.State != StatePending {
			return ErrWrongState
		}
		if !in.SourceAvailable && rec.Origin == OriginReflection {
			return ErrSourceGone
		}
		text := strings.TrimSpace(in.Text)
		if text == "" {
			text = rec.Text
		}
		if text == "" {
			return ErrEmptyText
		}
		fingerprint := Fingerprint(text)
		active, err := queryRecords(tx, `SELECT `+recordColumns+` FROM preferences WHERE state = 'active' AND fingerprint = ?`, fingerprint)
		if err != nil {
			return err
		}
		nextRevision := rec.Revision + 1
		if len(active) > 0 {
			if _, err := tx.Exec(`UPDATE preferences SET state = 'covered', text = ?, fingerprint = ?, revision = ?, updated_at = ?, resolved_at = ? WHERE id = ? AND revision = ?`,
				text, fingerprint, nextRevision, formatStamp(now), formatStamp(now), in.ID, in.Revision); err != nil {
				return fmt.Errorf("preferences: cover proposal: %w", err)
			}
			covered = true
			rec.State = StateCovered
		} else {
			if _, err := tx.Exec(`UPDATE preferences SET state = 'active', text = ?, fingerprint = ?, revision = ?, updated_at = ?, resolved_at = ? WHERE id = ? AND revision = ?`,
				text, fingerprint, nextRevision, formatStamp(now), formatStamp(now), in.ID, in.Revision); err != nil {
				return fmt.Errorf("preferences: activate proposal: %w", err)
			}
			rec.State = StateActive
		}
		rec.Text = text
		rec.Fingerprint = fingerprint
		rec.Revision = nextRevision
		rec.UpdatedAt = now
		rec.ResolvedAt = &now
		out = rec
		return nil
	})
	if err != nil {
		return Record{}, false, err
	}
	return out, covered, nil
}

// Dismiss resolves a pending proposal as StateDismissed.
func (s *Store) Dismiss(ctx context.Context, id string, revision int64) (Record, error) {
	now := s.clock()
	var out Record
	err := withImmediateTx(ctx, s.db, "dismiss preference", func(tx execer) error {
		rec, ok, err := getRecordTx(tx, id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if rec.Revision != revision {
			return ErrStale
		}
		if rec.State != StatePending {
			return ErrWrongState
		}
		nextRevision := rec.Revision + 1
		if _, err := tx.Exec(`UPDATE preferences SET state = 'dismissed', revision = ?, updated_at = ?, resolved_at = ? WHERE id = ? AND revision = ?`,
			nextRevision, formatStamp(now), formatStamp(now), id, revision); err != nil {
			return fmt.Errorf("preferences: dismiss proposal: %w", err)
		}
		rec.State = StateDismissed
		rec.Revision = nextRevision
		rec.UpdatedAt = now
		rec.ResolvedAt = &now
		out = rec
		return nil
	})
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

// Forget erases an active preference's Text, OriginalText, Rationale and its
// sources' rationale and citations in one transaction, leaving the text-free
// tombstone. The idempotency tuple is cleared so a later identical proposal is
// not an idempotent no-op against a tombstone; the fingerprint is kept so an
// identical automatic proposal is refused.
func (s *Store) Forget(ctx context.Context, id string, revision int64) (Record, error) {
	now := s.clock()
	var out Record
	err := withImmediateTx(ctx, s.db, "forget preference", func(tx execer) error {
		rec, ok, err := getRecordTx(tx, id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if rec.Revision != revision {
			return ErrStale
		}
		if rec.State != StateActive {
			return ErrWrongState
		}
		raw, err := marshalSourceRefs(rec.Sources)
		if err != nil {
			return err
		}
		nextRevision := rec.Revision + 1
		if _, err := tx.Exec(`UPDATE preferences
			SET state = 'forgotten', text = '', original_text = '', rationale = '',
				sources_json = ?, reflection_id = '', candidate_index = 0,
				revision = ?, updated_at = ?, resolved_at = ?
			WHERE id = ? AND revision = ?`,
			raw, nextRevision, formatStamp(now), formatStamp(now), id, revision); err != nil {
			return fmt.Errorf("preferences: forget preference: %w", err)
		}
		refs := make([]Source, 0, len(rec.Sources))
		for _, src := range rec.Sources {
			refs = append(refs, Source{SourceRef: src.SourceRef})
		}
		rec.State = StateForgotten
		rec.Text = ""
		rec.OriginalText = ""
		rec.Rationale = ""
		rec.Sources = refs
		rec.Revision = nextRevision
		rec.UpdatedAt = now
		rec.ResolvedAt = &now
		out = rec
		return nil
	})
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

// Convert records a separate pending proposal from an ML-02 suggestion's reviewed
// lesson. It never mutates that suggestion.
func (s *Store) Convert(ctx context.Context, projectID, suggestionID int64, lesson string) (Record, bool, error) {
	text := strings.TrimSpace(lesson)
	if text == "" {
		return Record{}, false, ErrEmptyText
	}
	src := Source{SourceRef: SourceRef{
		Origin:       OriginProjectSuggestion,
		ProjectID:    projectID,
		SuggestionID: suggestionID,
	}}
	now := s.clock()
	var (
		out     Record
		created bool
	)
	err := withImmediateTx(ctx, s.db, "convert suggestion", func(tx execer) error {
		rec, ok, err := duplicateTx(tx, Normalize(text), Fingerprint(text))
		if err != nil {
			return err
		}
		if ok {
			if rec.State == StatePending {
				rec, err = appendSourceToPendingTx(tx, rec, src, now)
				if err != nil {
					return err
				}
			}
			out = rec
			return nil
		}
		rec, err = insertPendingTx(tx, src, text, now)
		if err != nil {
			return err
		}
		out = rec
		created = true
		return nil
	})
	if err != nil {
		return Record{}, false, err
	}
	return out, created, nil
}

var _ Ledger = (*Store)(nil)
