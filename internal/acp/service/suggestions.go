package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/db"
)

// SuggestionStore is the project suggestion ledger the session's suggestion
// operations use. *db.DB satisfies it; a stub satisfies it in tests.
type SuggestionStore interface {
	ListSuggestions(ctx context.Context, projectID int64) ([]db.Suggestion, error)
	GetSuggestion(ctx context.Context, projectID, id int64) (db.Suggestion, error)
	EditSuggestion(ctx context.Context, projectID, id, revision int64, lesson, kind string, now time.Time) (db.Suggestion, error)
	ApproveSuggestion(ctx context.Context, projectID, id, revision int64, workspace string, now time.Time) (db.Suggestion, error)
	DismissSuggestion(ctx context.Context, projectID, id, revision int64, now time.Time) (db.Suggestion, error)
	UndoSuggestion(ctx context.Context, projectID, id int64, now time.Time) (db.Suggestion, error)
	ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error)
	GenerationTurnExists(generationID string, turnSeq int) (bool, error)
	SuggestionMemoryStatus(ctx context.Context, row db.Suggestion) (db.SuggestionMemoryStatus, error)
}

var _ SuggestionStore = (*db.DB)(nil)

// SuggestionLessonSource is the conversion seam a host preference ledger
// consumes: one suggestion's current reviewed lesson text, scoped to the owning
// project. It mutates nothing. Session satisfies it, and New assigns the session
// as its own suggestion source when the runtime supplied none.
type SuggestionLessonSource interface {
	ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error)
}

var _ SuggestionLessonSource = (*Session)(nil)

// suggestionStore returns the ledger this session's suggestion operations use:
// Deps.Suggestions when the runtime supplied one, else the state's project
// database, else nil (no database: every call refuses with CodeNoDatabase).
func (s *Session) suggestionStore() SuggestionStore {
	if s.suggestions != nil {
		return s.suggestions
	}
	if s.state == nil {
		return nil
	}
	database := s.state.DB()
	if database == nil {
		return nil
	}
	return database
}

// citationTurn parses the trailing decimal integer of a cited turn reference.
func citationTurn(turn string) (int, bool) {
	ref := strings.TrimSpace(turn)
	ref = strings.TrimPrefix(ref, "Turns ")
	n, err := strconv.Atoi(ref)
	if err != nil {
		return 0, false
	}
	return n, true
}

// citationAccessible reports whether a cited turn still resolves: the live
// transcript holds a message whose rendered reference is the cited string, or the
// source's generation still holds an archived turn with that sequence number.
func (s *Session) citationAccessible(store SuggestionStore, src db.SuggestionSource, turn string) bool {
	n, ok := citationTurn(turn)
	if !ok {
		return false
	}
	if s.state != nil {
		for _, m := range s.state.Messages() {
			if m.ID == int64(n) {
				return true
			}
		}
	}
	if store == nil || src.Generation == "" {
		return false
	}
	exists, err := store.GenerationTurnExists(src.Generation, n)
	return err == nil && exists
}

// sourceAvailable reports whether at least one cited turn of any source still
// resolves. A source with no turns contributes none; a suggestion with no cited
// turn at all is unavailable (a source-less item cannot be approved).
func (s *Session) sourceAvailable(store SuggestionStore, row db.Suggestion) bool {
	for _, src := range row.Sources {
		for _, turn := range src.Turns {
			if s.citationAccessible(store, src, turn) {
				return true
			}
		}
	}
	return false
}

// suggestionDB is the project database that owns the session's durable
// transcript records, or nil when none is attached.
func (s *Session) suggestionDB() *db.DB {
	if s.state == nil {
		return nil
	}
	return s.state.DB()
}

// turnBoundaryType mirrors reflection's submitted-user-message types: a turn
// citation always names one of these.
func turnBoundaryType(contentType string) bool {
	switch contentType {
	case "", "plain", "markdown":
		return true
	}
	return false
}

// candidateCites reports whether the stored reflection candidate cites turn in
// one of its lessons.
func candidateCites(c session.ReflectionCandidate, turn string) bool {
	for _, l := range c.Lessons {
		for _, t := range l.Turns {
			if t == turn {
				return true
			}
		}
	}
	return false
}

// resolvedCitation verifies stored provenance and opens the exact source;
// lack of proof yields an unavailable answer, not a fallback lookup.
func (s *Session) resolvedCitation(src db.SuggestionSource, turn string) (acpwire.SuggestionEvidence, error) {
	unavailable := acpwire.SuggestionEvidence{}
	database := s.suggestionDB()
	if database == nil || src.SessionID == "" || src.ReflectionID <= 0 || src.Generation == "" {
		return unavailable, nil
	}
	sessionIDs, err := database.RecallProjectSessionIDs(s.projectID)
	if err != nil {
		return unavailable, err
	}
	member := false
	for _, id := range sessionIDs {
		if id == src.SessionID {
			member = true
			break
		}
	}
	if !member {
		return unavailable, nil
	}
	sess, err := database.GetSession(src.SessionID)
	if err != nil {
		return unavailable, err
	}
	if sess.ProjectID != s.projectID {
		return unavailable, nil
	}
	generations, err := database.GenerationsForSession(src.SessionID)
	if err != nil {
		return unavailable, err
	}
	owner := false
	for _, g := range generations {
		if g.ID == src.Generation && g.SessionID == src.SessionID {
			owner = true
			break
		}
	}
	if !owner {
		return unavailable, nil
	}
	durableID, ok := src.MessageIDs[turn]
	if !ok || durableID <= 0 {
		return unavailable, nil
	}
	msgs, err := database.GetMessages(src.SessionID)
	if err != nil {
		return unavailable, err
	}
	var cited, reflection *db.Message
	for i := range msgs {
		switch msgs[i].ID {
		case durableID:
			cited = &msgs[i]
		case src.ReflectionID:
			reflection = &msgs[i]
		}
	}
	if cited == nil || reflection == nil {
		return unavailable, nil
	}
	if cited.Role != "user" || !turnBoundaryType(cited.ContentType) {
		return unavailable, nil
	}
	if reflection.Role != "system" || reflection.ContentType != "reflection" || reflection.ReflectionJSON == "" {
		return unavailable, nil
	}
	var candidate session.ReflectionCandidate
	if err := json.Unmarshal([]byte(reflection.ReflectionJSON), &candidate); err != nil {
		return unavailable, nil
	}
	if candidate.Generation != src.Generation || !candidateCites(candidate, turn) {
		return unavailable, nil
	}
	branch, err := database.MessagesOnBranch(src.SessionID, src.ReflectionID)
	if err != nil {
		return unavailable, err
	}
	onBranch := false
	for _, m := range branch {
		if m.ID == durableID {
			onBranch = true
			break
		}
	}
	if !onBranch {
		return unavailable, nil
	}
	return acpwire.SuggestionEvidence{Available: true, Role: cited.Role, Text: cited.Content}, nil
}

// SuggestionEvidence resolves a stored citation in this project's ledger or
// returns an unavailable answer; read failures return an error without text.
func (s *Session) SuggestionEvidence(ctx context.Context, id int64, sourceIndex, citationIndex int) (acpwire.SuggestionEvidence, error) {
	unavailable := acpwire.SuggestionEvidence{}
	store := s.suggestionStore()
	if store == nil {
		return unavailable, errNoDatabase
	}
	row, err := store.GetSuggestion(ctx, s.projectID, id)
	if errors.Is(err, db.ErrSuggestionNotFound) {
		return unavailable, nil
	}
	if err != nil {
		return unavailable, suggestionError(err)
	}
	if row.State == db.SuggestionStatePending {
		return unavailable, nil
	}
	if sourceIndex < 0 || sourceIndex >= len(row.Sources) {
		return unavailable, nil
	}
	src := row.Sources[sourceIndex]
	if citationIndex < 0 || citationIndex >= len(src.Turns) {
		return unavailable, nil
	}
	return s.resolvedCitation(src, src.Turns[citationIndex])
}

// entryOf maps one ledger row to its wire entry, rechecking every citation and
// setting SourceAvailable from that recheck. Resolved rows also report their
// linked-memory status and only expose verified evidence and rationale;
// pending rows keep the earlier path.
func (s *Session) entryOf(ctx context.Context, store SuggestionStore, row db.Suggestion) acpwire.SuggestionEntry {
	entry := acpwire.SuggestionEntry{
		ID:             row.ID,
		Kind:           row.Kind,
		State:          row.State,
		OriginalLesson: row.OriginalLesson,
		Lesson:         row.Lesson,
		Revision:       row.Revision,
		MemoryID:       row.MemoryID,
		CreatedAt:      acpwire.Millis(row.CreatedAt),
		UpdatedAt:      acpwire.Millis(row.UpdatedAt),
	}
	if row.ResolvedAt != nil {
		entry.ResolvedAt = acpwire.Millis(*row.ResolvedAt)
	}
	resolved := row.State != db.SuggestionStatePending
	if row.State == db.SuggestionStateApproved {
		status, err := store.SuggestionMemoryStatus(ctx, row)
		if err != nil || status == "" {
			entry.MemoryStatus = string(db.SuggestionMemoryUnknown)
		} else {
			entry.MemoryStatus = string(status)
		}
	}
	available := false
	for _, src := range row.Sources {
		wireSource := acpwire.SuggestionSource{
			ReflectionID: src.ReflectionID,
			SessionID:    src.SessionID,
			Generation:   src.Generation,
		}
		allVerified := len(src.Turns) > 0
		for _, turn := range src.Turns {
			var ok bool
			if resolved {
				ev, err := s.resolvedCitation(src, turn)
				ok = err == nil && ev.Available
			} else {
				ok = s.citationAccessible(store, src, turn)
			}
			if ok {
				available = true
			} else {
				allVerified = false
			}
			wireSource.Citations = append(wireSource.Citations, acpwire.SuggestionCitation{
				Generation: src.Generation,
				Turn:       turn,
				Accessible: ok,
			})
		}
		if resolved {
			wireSource.EvidenceVerified = allVerified
			if allVerified {
				wireSource.Rationale = src.Rationale
			}
		} else {
			wireSource.Rationale = src.Rationale
		}
		entry.Sources = append(entry.Sources, wireSource)
	}
	entry.SourceAvailable = available
	return entry
}

// suggestionError maps a ledger refusal to the client-facing error naming
// which refusal it was. A stale revision, an unavailable source, a wrong state
// or an unsafe undo is CodeInvalidParams; any other error travels unchanged.
func suggestionError(err error) error {
	switch {
	case errors.Is(err, db.ErrSuggestionStale):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "suggestion revision is stale"}
	case errors.Is(err, db.ErrSuggestionState):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "suggestion state does not allow this action"}
	case errors.Is(err, db.ErrUndoUnsafe):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "undo is unsafe: the memory changed since approval"}
	case errors.Is(err, db.ErrSuggestionKind):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "kind must be fact, architecture or decision"}
	case errors.Is(err, db.ErrSuggestionLesson):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "lesson text is empty"}
	case errors.Is(err, db.ErrSuggestionNotFound):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "unknown suggestion"}
	}
	return err
}

// Suggestions lists the session project's suggestions: pending first, then
// resolved history, newest first, each with its cited turns rechecked against
// the owning project. The project comes from the session, never from the
// caller. It refuses with CodeNoDatabase when there is no ledger.
func (s *Session) Suggestions(ctx context.Context) (acpwire.SuggestionsResult, error) {
	store := s.suggestionStore()
	if store == nil {
		return acpwire.SuggestionsResult{}, errNoDatabase
	}
	rows, err := store.ListSuggestions(ctx, s.projectID)
	if err != nil {
		return acpwire.SuggestionsResult{}, suggestionError(err)
	}
	out := acpwire.SuggestionsResult{
		Pending:  []acpwire.SuggestionEntry{},
		Resolved: []acpwire.SuggestionEntry{},
	}
	for _, row := range rows {
		entry := s.entryOf(ctx, store, row)
		if row.State == db.SuggestionStatePending {
			out.Pending = append(out.Pending, entry)
		} else {
			out.Resolved = append(out.Resolved, entry)
		}
	}
	return out, nil
}

// EditSuggestion changes a pending suggestion's lesson and kind at revision. A
// stale revision, a wrong state, an unknown kind or an empty lesson is
// CodeInvalidParams naming which, with nothing changed.
func (s *Session) EditSuggestion(ctx context.Context, id, revision int64, lesson, kind string) (acpwire.SuggestionResult, error) {
	store := s.suggestionStore()
	if store == nil {
		return acpwire.SuggestionResult{}, errNoDatabase
	}
	row, err := store.EditSuggestion(ctx, s.projectID, id, revision, lesson, kind, time.Now())
	if err != nil {
		return acpwire.SuggestionResult{}, suggestionError(err)
	}
	return acpwire.SuggestionResult{Entry: s.entryOf(ctx, store, row)}, nil
}

// ApproveSuggestion applies a pending suggestion to project memory. It first
// rechecks the cited turns: when every cited turn is gone it refuses with
// CodeInvalidParams and changes nothing. The project comes from the session.
func (s *Session) ApproveSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error) {
	store := s.suggestionStore()
	if store == nil {
		return acpwire.SuggestionResult{}, errNoDatabase
	}
	row, err := store.GetSuggestion(ctx, s.projectID, id)
	if err != nil {
		return acpwire.SuggestionResult{}, suggestionError(err)
	}
	if !s.sourceAvailable(store, row) {
		return acpwire.SuggestionResult{}, &acpwire.Error{
			Code:    acpwire.CodeInvalidParams,
			Message: "every cited source turn is unavailable",
		}
	}
	updated, err := store.ApproveSuggestion(ctx, s.projectID, id, revision, os.Getenv("MARSHAL_WORKSPACE"), time.Now())
	if err != nil {
		return acpwire.SuggestionResult{}, suggestionError(err)
	}
	return acpwire.SuggestionResult{Entry: s.entryOf(ctx, store, updated)}, nil
}

// DismissSuggestion resolves a pending suggestion as dismissed.
func (s *Session) DismissSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error) {
	store := s.suggestionStore()
	if store == nil {
		return acpwire.SuggestionResult{}, errNoDatabase
	}
	row, err := store.DismissSuggestion(ctx, s.projectID, id, revision, time.Now())
	if err != nil {
		return acpwire.SuggestionResult{}, suggestionError(err)
	}
	return acpwire.SuggestionResult{Entry: s.entryOf(ctx, store, row)}, nil
}

// UndoSuggestion undoes an approved suggestion when its linked project memory
// still matches the applied snapshot. Otherwise it refuses with
// CodeInvalidParams and changes nothing.
func (s *Session) UndoSuggestion(ctx context.Context, id int64) (acpwire.SuggestionResult, error) {
	store := s.suggestionStore()
	if store == nil {
		return acpwire.SuggestionResult{}, errNoDatabase
	}
	row, err := store.UndoSuggestion(ctx, s.projectID, id, time.Now())
	if err != nil {
		return acpwire.SuggestionResult{}, suggestionError(err)
	}
	return acpwire.SuggestionResult{Entry: s.entryOf(ctx, store, row)}, nil
}

// ReviewedLesson returns a suggestion's current reviewed lesson text, scoped to
// the owning project. Session therefore satisfies SuggestionLessonSource, and New
// assigns the session as its own suggestion source when Deps carries no other.
// It never mutates the suggestion.
func (s *Session) ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error) {
	store := s.suggestionStore()
	if store == nil {
		return "", errNoDatabase
	}
	return store.ReviewedLesson(ctx, projectID, suggestionID)
}
