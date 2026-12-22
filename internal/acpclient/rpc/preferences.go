package rpc

import (
	"context"

	"marshal/internal/acpwire"
)

// The session's preference calls (ML-03). Each sends its method with this
// session's ID and returns the result, as the suggestion calls do.

// Preferences lists the host ledger's records.
func (s *Session) Preferences(ctx context.Context) (acpwire.PreferencesResult, error) {
	params := acpwire.ControlParams{SessionID: s.id}
	var result acpwire.PreferencesResult
	if err := s.conn.Call(ctx, acpwire.MethodPreferencesList, params, &result); err != nil {
		return acpwire.PreferencesResult{}, err
	}
	return result, nil
}

// CreatePreference saves a person-authored preference, active at once.
func (s *Session) CreatePreference(ctx context.Context, text string) (acpwire.PreferenceMutationResult, error) {
	params := acpwire.PreferencesCreateParams{SessionID: s.id, Text: text}
	var result acpwire.PreferenceMutationResult
	if err := s.conn.Call(ctx, acpwire.MethodPreferencesCreate, params, &result); err != nil {
		return acpwire.PreferenceMutationResult{}, err
	}
	return result, nil
}

// EditPreference changes a pending proposal's or an active preference's wording.
func (s *Session) EditPreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error) {
	params := acpwire.PreferencesEditParams{SessionID: s.id, ID: id, Revision: revision, Text: text}
	var result acpwire.PreferenceMutationResult
	if err := s.conn.Call(ctx, acpwire.MethodPreferencesEdit, params, &result); err != nil {
		return acpwire.PreferenceMutationResult{}, err
	}
	return result, nil
}

// ApprovePreference confirms a pending proposal with the reviewed wording.
func (s *Session) ApprovePreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error) {
	params := acpwire.PreferencesApproveParams{SessionID: s.id, ID: id, Revision: revision, Text: text}
	var result acpwire.PreferenceMutationResult
	if err := s.conn.Call(ctx, acpwire.MethodPreferencesApprove, params, &result); err != nil {
		return acpwire.PreferenceMutationResult{}, err
	}
	return result, nil
}

// DismissPreference refuses a pending proposal at revision.
func (s *Session) DismissPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error) {
	params := acpwire.PreferencesDecisionParams{SessionID: s.id, ID: id, Revision: revision}
	var result acpwire.PreferenceMutationResult
	if err := s.conn.Call(ctx, acpwire.MethodPreferencesDismiss, params, &result); err != nil {
		return acpwire.PreferenceMutationResult{}, err
	}
	return result, nil
}

// ForgetPreference erases an active preference's text and leaves a tombstone.
func (s *Session) ForgetPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error) {
	params := acpwire.PreferencesDecisionParams{SessionID: s.id, ID: id, Revision: revision}
	var result acpwire.PreferenceMutationResult
	if err := s.conn.Call(ctx, acpwire.MethodPreferencesForget, params, &result); err != nil {
		return acpwire.PreferenceMutationResult{}, err
	}
	return result, nil
}

// ConvertSuggestionToPreference creates a separate pending proposal from an
// ML-02 suggestion's reviewed lesson.
func (s *Session) ConvertSuggestionToPreference(ctx context.Context, suggestionID int64) (acpwire.PreferenceMutationResult, error) {
	params := acpwire.PreferencesConvertParams{SessionID: s.id, SuggestionID: suggestionID}
	var result acpwire.PreferenceMutationResult
	if err := s.conn.Call(ctx, acpwire.MethodPreferencesConvert, params, &result); err != nil {
		return acpwire.PreferenceMutationResult{}, err
	}
	return result, nil
}
