package rpc

import (
	"context"

	"marshal/internal/acpwire"
)

// Learn runs one explicit /learn on the session over the wire.
func (s *Session) Learn(ctx context.Context, params acpwire.LearnParams) (acpwire.LearnResult, error) {
	params.SessionID = s.id
	var result acpwire.LearnResult
	if err := s.conn.Call(ctx, acpwire.MethodLearn, params, &result); err != nil {
		return acpwire.LearnResult{}, err
	}
	return result, nil
}

// LearnManual creates one pending draft with no model call.
func (s *Session) LearnManual(ctx context.Context, params acpwire.LearnManualParams) (acpwire.SkillDraft, error) {
	params.SessionID = s.id
	var result acpwire.SkillDraft
	if err := s.conn.Call(ctx, acpwire.MethodLearnManual, params, &result); err != nil {
		return acpwire.SkillDraft{}, err
	}
	return result, nil
}

// LearnDrafts lists the session's drafts with their citations recomputed.
func (s *Session) LearnDrafts(ctx context.Context) ([]acpwire.SkillDraft, error) {
	params := acpwire.ControlParams{SessionID: s.id}
	var result acpwire.SkillDraftList
	if err := s.conn.Call(ctx, acpwire.MethodLearnDrafts, params, &result); err != nil {
		return nil, err
	}
	return result.Drafts, nil
}

// EditLearnDraft replaces a pending draft's content or type.
func (s *Session) EditLearnDraft(ctx context.Context, params acpwire.SkillDraftEditParams) (acpwire.SkillDraft, error) {
	params.SessionID = s.id
	var result acpwire.SkillDraft
	if err := s.conn.Call(ctx, acpwire.MethodLearnDraftEdit, params, &result); err != nil {
		return acpwire.SkillDraft{}, err
	}
	return result, nil
}

// ApplyLearnDraft writes a pending draft's reviewed content into the trusted
// project's skill store.
func (s *Session) ApplyLearnDraft(ctx context.Context, params acpwire.SkillDraftApplyParams) (acpwire.SkillDraft, error) {
	params.SessionID = s.id
	var result acpwire.SkillDraft
	if err := s.conn.Call(ctx, acpwire.MethodLearnDraftApply, params, &result); err != nil {
		return acpwire.SkillDraft{}, err
	}
	return result, nil
}

// DismissLearnDraft marks a pending draft dismissed.
func (s *Session) DismissLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error) {
	params.SessionID = s.id
	var result acpwire.SkillDraft
	if err := s.conn.Call(ctx, acpwire.MethodLearnDraftDismiss, params, &result); err != nil {
		return acpwire.SkillDraft{}, err
	}
	return result, nil
}

// RevertLearnDraft removes an applied new-skill file or restores the bytes a
// refinement replaced.
func (s *Session) RevertLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error) {
	params.SessionID = s.id
	var result acpwire.SkillDraft
	if err := s.conn.Call(ctx, acpwire.MethodLearnDraftRevert, params, &result); err != nil {
		return acpwire.SkillDraft{}, err
	}
	return result, nil
}

// SetSkillType writes a Marshal-managed copy's optional type.
func (s *Session) SetSkillType(ctx context.Context, params acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error) {
	params.SessionID = s.id
	var result acpwire.SkillTypeResult
	if err := s.conn.Call(ctx, acpwire.MethodSkillsSetType, params, &result); err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	return result, nil
}

// UndoSkillType restores the type the last change replaced.
func (s *Session) UndoSkillType(ctx context.Context, params acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error) {
	params.SessionID = s.id
	var result acpwire.SkillTypeResult
	if err := s.conn.Call(ctx, acpwire.MethodSkillsUndoType, params, &result); err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	return result, nil
}
