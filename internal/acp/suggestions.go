package acp

import (
	"context"
	"encoding/json"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
)

// SuggestionManagerConfig wires one connection's suggestion handlers.
type SuggestionManagerConfig struct {
	// Lookup resolves a session's service.
	Lookup func(sessionID string) (*service.Session, bool)
}

// SuggestionManager dispatches the session/suggestion_* methods onto the
// session's service, as BrowserManager does for the browser methods.
type SuggestionManager struct {
	lookup func(sessionID string) (*service.Session, bool)
}

// NewSuggestionManager builds one connection's suggestion handlers.
func NewSuggestionManager(cfg SuggestionManagerConfig) *SuggestionManager {
	if cfg.Lookup == nil {
		panic("acp: SuggestionManagerConfig.Lookup is required")
	}
	return &SuggestionManager{lookup: cfg.Lookup}
}

// session resolves a session's service, or reports why it cannot.
func (m *SuggestionManager) session(sessionID, method string) (*service.Session, error) {
	sess, ok := m.lookup(sessionID)
	if !ok || sess == nil {
		return nil, invalidParamsError("acp: %s: unknown session: %s", method, sessionID)
	}
	return sess, nil
}

// List handles session/suggestion_list: the session project's pending
// suggestions and resolved history.
func (m *SuggestionManager) List(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.ControlParams
	if err := decodeParams(params, &p, acpwire.MethodSuggestionList); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodSuggestionList)
	if err != nil {
		return nil, err
	}
	return sess.Suggestions(ctx)
}

// Edit handles session/suggestion_edit: it changes a pending suggestion's
// lesson and kind at revision.
func (m *SuggestionManager) Edit(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.SuggestionEditParams
	if err := decodeParams(params, &p, acpwire.MethodSuggestionEdit); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodSuggestionEdit)
	if err != nil {
		return nil, err
	}
	return sess.EditSuggestion(ctx, p.ID, p.Revision, p.Lesson, p.Kind)
}

// Approve handles session/suggestion_approve: it applies a pending
// suggestion to project memory at revision.
func (m *SuggestionManager) Approve(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.SuggestionDecisionParams
	if err := decodeParams(params, &p, acpwire.MethodSuggestionApprove); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodSuggestionApprove)
	if err != nil {
		return nil, err
	}
	return sess.ApproveSuggestion(ctx, p.ID, p.Revision)
}

// Dismiss handles session/suggestion_dismiss: it resolves a pending
// suggestion as dismissed.
func (m *SuggestionManager) Dismiss(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.SuggestionDecisionParams
	if err := decodeParams(params, &p, acpwire.MethodSuggestionDismiss); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodSuggestionDismiss)
	if err != nil {
		return nil, err
	}
	return sess.DismissSuggestion(ctx, p.ID, p.Revision)
}

// Undo handles session/suggestion_undo: it undoes an approved suggestion
// when its linked project memory is unchanged.
func (m *SuggestionManager) Undo(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.SuggestionUndoParams
	if err := decodeParams(params, &p, acpwire.MethodSuggestionUndo); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodSuggestionUndo)
	if err != nil {
		return nil, err
	}
	return sess.UndoSuggestion(ctx, p.ID)
}

// Evidence handles session/suggestion_evidence: it resolves one recorded
// citation in the session's project ledger. Both citation selectors are
// required and negative selectors are refused before reaching the session.
func (m *SuggestionManager) Evidence(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.SuggestionEvidenceParams
	if err := decodeParams(params, &p, acpwire.MethodSuggestionEvidence); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.SourceIndex == nil || p.CitationIndex == nil {
		return nil, invalidParamsError("acp: %s: sourceIndex and citationIndex are required", acpwire.MethodSuggestionEvidence)
	}
	if *p.SourceIndex < 0 || *p.CitationIndex < 0 {
		return nil, invalidParamsError("acp: %s: sourceIndex and citationIndex must be non-negative", acpwire.MethodSuggestionEvidence)
	}
	sess, err := m.session(p.SessionID, acpwire.MethodSuggestionEvidence)
	if err != nil {
		return nil, err
	}
	return sess.SuggestionEvidence(ctx, p.ID, *p.SourceIndex, *p.CitationIndex)
}

// registerSuggestions registers the six new-only methods through
// settingsFailureOf, as registerBrowsers registers its new-only ones: no
// marshalOr branch and no entry in others.
func registerSuggestions(srv *Server, m *SuggestionManager) {
	srv.Handle(acpwire.MethodSuggestionList, settingsFailureOf(m.List))
	srv.Handle(acpwire.MethodSuggestionEdit, settingsFailureOf(m.Edit))
	srv.Handle(acpwire.MethodSuggestionApprove, settingsFailureOf(m.Approve))
	srv.Handle(acpwire.MethodSuggestionDismiss, settingsFailureOf(m.Dismiss))
	srv.Handle(acpwire.MethodSuggestionUndo, settingsFailureOf(m.Undo))
	srv.Handle(acpwire.MethodSuggestionEvidence, settingsFailureOf(m.Evidence))
}
