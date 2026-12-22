package acp

import (
	"context"
	"encoding/json"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
)

// PreferenceManagerConfig wires one connection's preference handlers.
type PreferenceManagerConfig struct {
	// Lookup resolves a session's service.
	Lookup func(sessionID string) (*service.Session, bool)
}

// PreferenceManager dispatches the session/preferences_* methods onto the
// session's service, as BrowserManager does for the browser methods.
type PreferenceManager struct {
	lookup func(sessionID string) (*service.Session, bool)
}

// NewPreferenceManager builds one connection's preference handlers.
func NewPreferenceManager(cfg PreferenceManagerConfig) *PreferenceManager {
	if cfg.Lookup == nil {
		panic("acp: PreferenceManagerConfig.Lookup is required")
	}
	return &PreferenceManager{lookup: cfg.Lookup}
}

// session resolves a session's service, or reports why it cannot.
func (m *PreferenceManager) session(sessionID, method string) (*service.Session, error) {
	sess, ok := m.lookup(sessionID)
	if !ok || sess == nil {
		return nil, invalidParamsError("acp: %s: unknown session: %s", method, sessionID)
	}
	return sess, nil
}

// List handles session/preferences_list: the host ledger's pending proposals,
// active preferences and resolved history, reconciled first.
func (m *PreferenceManager) List(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.ControlParams
	if err := decodeParams(params, &p, acpwire.MethodPreferencesList); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodPreferencesList)
	if err != nil {
		return nil, err
	}
	return sess.Preferences(ctx)
}

// Create handles session/preferences_create: it saves a person-authored
// preference as active at once, with no model call.
func (m *PreferenceManager) Create(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.PreferencesCreateParams
	if err := decodeParams(params, &p, acpwire.MethodPreferencesCreate); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodPreferencesCreate)
	if err != nil {
		return nil, err
	}
	return sess.CreatePreference(ctx, p.Text)
}

// Edit handles session/preferences_edit: it changes a pending proposal's or an
// active preference's wording at revision.
func (m *PreferenceManager) Edit(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.PreferencesEditParams
	if err := decodeParams(params, &p, acpwire.MethodPreferencesEdit); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodPreferencesEdit)
	if err != nil {
		return nil, err
	}
	return sess.EditPreference(ctx, p.ID, p.Revision, p.Text)
}

// Approve handles session/preferences_approve: it confirms a pending proposal
// with the reviewed wording at revision.
func (m *PreferenceManager) Approve(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.PreferencesApproveParams
	if err := decodeParams(params, &p, acpwire.MethodPreferencesApprove); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodPreferencesApprove)
	if err != nil {
		return nil, err
	}
	return sess.ApprovePreference(ctx, p.ID, p.Revision, p.Text)
}

// Dismiss handles session/preferences_dismiss: it resolves a pending proposal
// as dismissed at revision.
func (m *PreferenceManager) Dismiss(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.PreferencesDecisionParams
	if err := decodeParams(params, &p, acpwire.MethodPreferencesDismiss); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodPreferencesDismiss)
	if err != nil {
		return nil, err
	}
	return sess.DismissPreference(ctx, p.ID, p.Revision)
}

// Forget handles session/preferences_forget: it erases an active preference's
// wording and leaves the text-free tombstone at revision.
func (m *PreferenceManager) Forget(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.PreferencesDecisionParams
	if err := decodeParams(params, &p, acpwire.MethodPreferencesForget); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodPreferencesForget)
	if err != nil {
		return nil, err
	}
	return sess.ForgetPreference(ctx, p.ID, p.Revision)
}

// Convert handles session/preferences_convert: it creates a separate pending
// proposal from an ML-02 suggestion's reviewed lesson.
func (m *PreferenceManager) Convert(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.PreferencesConvertParams
	if err := decodeParams(params, &p, acpwire.MethodPreferencesConvert); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodPreferencesConvert)
	if err != nil {
		return nil, err
	}
	return sess.ConvertSuggestionToPreference(ctx, p.SuggestionID)
}

// registerPreferences registers the seven new-only methods through
// settingsFailureOf, as registerBrowsers registers its new-only ones: no
// marshalOr branch and no entry in others.
func registerPreferences(srv *Server, m *PreferenceManager) {
	srv.Handle(acpwire.MethodPreferencesList, settingsFailureOf(m.List))
	srv.Handle(acpwire.MethodPreferencesCreate, settingsFailureOf(m.Create))
	srv.Handle(acpwire.MethodPreferencesEdit, settingsFailureOf(m.Edit))
	srv.Handle(acpwire.MethodPreferencesApprove, settingsFailureOf(m.Approve))
	srv.Handle(acpwire.MethodPreferencesDismiss, settingsFailureOf(m.Dismiss))
	srv.Handle(acpwire.MethodPreferencesForget, settingsFailureOf(m.Forget))
	srv.Handle(acpwire.MethodPreferencesConvert, settingsFailureOf(m.Convert))
}
