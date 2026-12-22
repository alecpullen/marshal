package rpc

import (
	"context"

	"marshal/internal/acpwire"
)

// Suggestions lists the session project's suggestions: pending first, then
// resolved history. Each call sends its method with this session's ID, as the
// browser calls do.
func (s *Session) Suggestions(ctx context.Context) (acpwire.SuggestionsResult, error) {
	params := acpwire.ControlParams{SessionID: s.id}
	var result acpwire.SuggestionsResult
	if err := s.conn.Call(ctx, acpwire.MethodSuggestionList, params, &result); err != nil {
		return acpwire.SuggestionsResult{}, err
	}
	return result, nil
}

// EditSuggestion changes a pending suggestion's lesson and kind at revision.
func (s *Session) EditSuggestion(ctx context.Context, id, revision int64, lesson, kind string) (acpwire.SuggestionResult, error) {
	params := acpwire.SuggestionEditParams{SessionID: s.id, ID: id, Revision: revision, Lesson: lesson, Kind: kind}
	var result acpwire.SuggestionResult
	if err := s.conn.Call(ctx, acpwire.MethodSuggestionEdit, params, &result); err != nil {
		return acpwire.SuggestionResult{}, err
	}
	return result, nil
}

// ApproveSuggestion applies a pending suggestion to project memory at revision.
func (s *Session) ApproveSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error) {
	params := acpwire.SuggestionDecisionParams{SessionID: s.id, ID: id, Revision: revision}
	var result acpwire.SuggestionResult
	if err := s.conn.Call(ctx, acpwire.MethodSuggestionApprove, params, &result); err != nil {
		return acpwire.SuggestionResult{}, err
	}
	return result, nil
}

// DismissSuggestion resolves a pending suggestion as dismissed.
func (s *Session) DismissSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error) {
	params := acpwire.SuggestionDecisionParams{SessionID: s.id, ID: id, Revision: revision}
	var result acpwire.SuggestionResult
	if err := s.conn.Call(ctx, acpwire.MethodSuggestionDismiss, params, &result); err != nil {
		return acpwire.SuggestionResult{}, err
	}
	return result, nil
}

// UndoSuggestion undoes an approved suggestion when its memory is unchanged.
func (s *Session) UndoSuggestion(ctx context.Context, id int64) (acpwire.SuggestionResult, error) {
	params := acpwire.SuggestionUndoParams{SessionID: s.id, ID: id}
	var result acpwire.SuggestionResult
	if err := s.conn.Call(ctx, acpwire.MethodSuggestionUndo, params, &result); err != nil {
		return acpwire.SuggestionResult{}, err
	}
	return result, nil
}
