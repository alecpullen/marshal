package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/preferences"
)

// errNoPreferenceLedger is the refusal when the session has no host-local
// preference ledger.
var errNoPreferenceLedger = &acpwire.Error{
	Code:    acpwire.CodeNoDatabase,
	Message: "preferences need a host-local ledger",
}

// preferenceEntry maps one ledger record onto the wire. A forgotten tombstone
// carries no wording, rationale or citations, only its source origin facts.
func preferenceEntry(rec preferences.Record) acpwire.PreferenceEntry {
	entry := acpwire.PreferenceEntry{
		ID:           rec.ID,
		State:        string(rec.State),
		Origin:       string(rec.Origin),
		Text:         rec.Text,
		OriginalText: rec.OriginalText,
		Rationale:    rec.Rationale,
		Revision:     rec.Revision,
		CreatedAt:    rec.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:    rec.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if rec.ResolvedAt != nil {
		entry.ResolvedAt = rec.ResolvedAt.UTC().Format(time.RFC3339)
	}
	tombstone := rec.State == preferences.StateForgotten
	if tombstone {
		entry.Text = ""
		entry.OriginalText = ""
		entry.Rationale = ""
	}
	for _, src := range rec.Sources {
		wireSource := acpwire.PreferenceSource{
			Origin:       string(src.Origin),
			SessionID:    src.SessionID,
			Generation:   src.Generation,
			ReflectionID: src.ReflectionID,
			SuggestionID: src.SuggestionID,
		}
		if !tombstone {
			wireSource.Rationale = src.Rationale
			for _, c := range src.Citations {
				wireSource.Citations = append(wireSource.Citations, acpwire.PreferenceCitation{
					Generation: c.Generation,
					Turn:       c.Turn,
					Accessible: c.Accessible,
				})
			}
		}
		entry.Sources = append(entry.Sources, wireSource)
	}
	return entry
}

func preferenceEntries(records []preferences.Record) []acpwire.PreferenceEntry {
	out := make([]acpwire.PreferenceEntry, 0, len(records))
	for _, rec := range records {
		out = append(out, preferenceEntry(rec))
	}
	return out
}

// preferenceError maps a ledger refusal to the client-facing error naming
// which refusal it was. A stale revision, a source-gone record, a wrong state,
// an unknown record and an empty text are CodeInvalidParams; any other error
// travels unchanged.
func preferenceError(err error) error {
	switch {
	case errors.Is(err, preferences.ErrStale):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "preference revision is stale"}
	case errors.Is(err, preferences.ErrSourceGone):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "preference source gone: every cited source turn is unavailable"}
	case errors.Is(err, preferences.ErrWrongState):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "preference state does not allow this action"}
	case errors.Is(err, preferences.ErrNotFound):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "unknown preference"}
	case errors.Is(err, preferences.ErrEmptyText):
		return &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "preference text is empty"}
	}
	return err
}

// preferenceTurnAccessible rechecks one cited turn against the session's stored
// branch and its archived generation turns.
func (s *Session) preferenceTurnAccessible(generation, turn string) bool {
	store := s.suggestionStore()
	return s.citationAccessible(store, db.SuggestionSource{Generation: generation}, turn)
}

// citationsAccessible reports whether a proposal can still be approved:
// non-reflection proposals need no transcript citation; an inferred proposal
// needs at least one cited turn that still resolves. An unknown record reports
// true so the ledger's Approve returns the not-found refusal.
func (s *Session) citationsAccessible(ctx context.Context, id string) (bool, error) {
	records, err := s.preferences.List(ctx)
	if err != nil {
		return false, preferenceError(err)
	}
	for _, rec := range records {
		if rec.ID != id {
			continue
		}
		if rec.Origin != preferences.OriginReflection {
			return true, nil
		}
		for _, src := range rec.Sources {
			for _, c := range src.Citations {
				generation := c.Generation
				if generation == "" {
					generation = src.Generation
				}
				if s.preferenceTurnAccessible(generation, c.Turn) {
					return true, nil
				}
			}
		}
		return false, nil
	}
	return true, nil
}

// Preferences lists the host ledger's records: pending proposals, active
// preferences, then resolved history. Before listing it reconciles stored
// Reflection candidates the ledger never committed, with no model call; a
// reconciliation or ledger failure returns the entries it could read with
// Unavailable set. A nil ledger refuses with CodeNoDatabase.
func (s *Session) Preferences(ctx context.Context) (acpwire.PreferencesResult, error) {
	if s.preferences == nil {
		return acpwire.PreferencesResult{}, errNoPreferenceLedger
	}
	records, err := s.preferences.List(ctx)
	if err != nil {
		return acpwire.PreferencesResult{}, preferenceError(err)
	}
	result := acpwire.PreferencesResult{Entries: preferenceEntries(records)}
	sessionID := s.state.SessionID()
	reconciled := false
	if dbConn := s.state.DB(); dbConn != nil {
		rows, rerr := dbConn.LoadReflectionRows(sessionID)
		if rerr != nil {
			result.Unavailable = fmt.Sprintf("preference reconciliation failed: %v", rerr)
			return result, nil
		}
		for _, row := range rows {
			var candidate session.ReflectionCandidate
			if err := json.Unmarshal([]byte(row.ReflectionJSON), &candidate); err != nil {
				// A row that cannot be decoded is a proposal that never
				// appears; it must not be skipped silently, or the
				// persistence loss the spec promises to surface is hidden.
				result.Unavailable = fmt.Sprintf("preference reconciliation failed: %v", err)
				continue
			}
			if len(candidate.Preferences) == 0 {
				continue
			}
			pref := candidate.Preferences[0]
			reflectionID := strconv.FormatInt(row.MessageID, 10)
			_, found, perr := s.preferences.ProposalFor(ctx, s.projectID, sessionID, reflectionID, 0)
			if perr != nil {
				result.Unavailable = fmt.Sprintf("preference reconciliation failed: %v", perr)
				continue
			}
			if found {
				continue
			}
			citations := make([]preferences.Citation, 0, len(pref.Turns))
			for _, turn := range pref.Turns {
				citations = append(citations, preferences.Citation{
					Turn:       turn,
					Accessible: s.preferenceTurnAccessible(candidate.Generation, turn),
				})
			}
			_, _, perr = s.preferences.Propose(ctx, preferences.ProposeInput{
				Text: pref.Preference,
				Source: preferences.Source{
					SourceRef: preferences.SourceRef{
						Origin:       preferences.OriginReflection,
						ProjectID:    s.projectID,
						SessionID:    sessionID,
						Generation:   candidate.Generation,
						ReflectionID: reflectionID,
					},
					Rationale: pref.Rationale,
					Citations: citations,
				},
			})
			if perr != nil {
				result.Unavailable = fmt.Sprintf("preference reconciliation failed: %v", perr)
				continue
			}
			reconciled = true
		}
	}
	if reconciled {
		fresh, err := s.preferences.List(ctx)
		if err != nil {
			result.Unavailable = fmt.Sprintf("preference reconciliation failed: %v", err)
			return result, nil
		}
		result.Entries = preferenceEntries(fresh)
	}
	return result, nil
}

// CreatePreference saves a person-authored preference as active at once,
// with no model call.
func (s *Session) CreatePreference(ctx context.Context, text string) (acpwire.PreferenceMutationResult, error) {
	if s.preferences == nil {
		return acpwire.PreferenceMutationResult{}, errNoPreferenceLedger
	}
	rec, created, err := s.preferences.CreateManual(ctx, text)
	if err != nil {
		return acpwire.PreferenceMutationResult{}, preferenceError(err)
	}
	return acpwire.PreferenceMutationResult{
		Entry:   preferenceEntry(rec),
		Created: created,
		Covered: !created && rec.State == preferences.StateActive,
	}, nil
}

// EditPreference changes a pending proposal's or an active preference's wording
// at revision.
func (s *Session) EditPreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error) {
	if s.preferences == nil {
		return acpwire.PreferenceMutationResult{}, errNoPreferenceLedger
	}
	rec, err := s.preferences.Edit(ctx, id, revision, text)
	if err != nil {
		return acpwire.PreferenceMutationResult{}, preferenceError(err)
	}
	return acpwire.PreferenceMutationResult{Entry: preferenceEntry(rec)}, nil
}

// ApprovePreference confirms a pending proposal with the reviewed wording. An
// inferred proposal whose every cited turn is gone refuses with
// CodeInvalidParams without calling the ledger's Approve.
func (s *Session) ApprovePreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error) {
	if s.preferences == nil {
		return acpwire.PreferenceMutationResult{}, errNoPreferenceLedger
	}
	available, err := s.citationsAccessible(ctx, id)
	if err != nil {
		return acpwire.PreferenceMutationResult{}, err
	}
	if !available {
		return acpwire.PreferenceMutationResult{}, &acpwire.Error{
			Code:    acpwire.CodeInvalidParams,
			Message: "preference source gone: every cited source turn is unavailable",
		}
	}
	rec, covered, err := s.preferences.Approve(ctx, preferences.ApproveInput{
		ID:              id,
		Revision:        revision,
		Text:            text,
		SourceAvailable: available,
	})
	if err != nil {
		return acpwire.PreferenceMutationResult{}, preferenceError(err)
	}
	return acpwire.PreferenceMutationResult{Entry: preferenceEntry(rec), Covered: covered}, nil
}

// DismissPreference resolves a pending proposal as dismissed.
func (s *Session) DismissPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error) {
	if s.preferences == nil {
		return acpwire.PreferenceMutationResult{}, errNoPreferenceLedger
	}
	rec, err := s.preferences.Dismiss(ctx, id, revision)
	if err != nil {
		return acpwire.PreferenceMutationResult{}, preferenceError(err)
	}
	return acpwire.PreferenceMutationResult{Entry: preferenceEntry(rec)}, nil
}

// ForgetPreference erases an active preference's wording and leaves the
// text-free tombstone.
func (s *Session) ForgetPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error) {
	if s.preferences == nil {
		return acpwire.PreferenceMutationResult{}, errNoPreferenceLedger
	}
	rec, err := s.preferences.Forget(ctx, id, revision)
	if err != nil {
		return acpwire.PreferenceMutationResult{}, preferenceError(err)
	}
	return acpwire.PreferenceMutationResult{Entry: preferenceEntry(rec)}, nil
}

// ConvertSuggestionToPreference records a separate pending proposal from an
// ML-02 suggestion's reviewed lesson. It never mutates the suggestion.
func (s *Session) ConvertSuggestionToPreference(ctx context.Context, suggestionID int64) (acpwire.PreferenceMutationResult, error) {
	if s.preferences == nil {
		return acpwire.PreferenceMutationResult{}, errNoPreferenceLedger
	}
	if s.suggestionLessons == nil {
		return acpwire.PreferenceMutationResult{}, &acpwire.Error{
			Code:    acpwire.CodeInvalidParams,
			Message: "conversion is unavailable",
		}
	}
	lesson, err := s.suggestionLessons.ReviewedLesson(ctx, s.projectID, suggestionID)
	if err != nil {
		return acpwire.PreferenceMutationResult{}, &acpwire.Error{
			Code:    acpwire.CodeInvalidParams,
			Message: fmt.Sprintf("conversion is unavailable: %v", err),
		}
	}
	rec, created, err := s.preferences.Convert(ctx, s.projectID, suggestionID, lesson)
	if err != nil {
		return acpwire.PreferenceMutationResult{}, preferenceError(err)
	}
	return acpwire.PreferenceMutationResult{
		Entry:   preferenceEntry(rec),
		Created: created,
		Covered: !created && rec.State == preferences.StateActive,
	}, nil
}
