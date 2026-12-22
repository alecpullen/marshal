package rpc

import (
	"context"

	"marshal/internal/acpwire"
)

// Recall searches the active project's live transcripts and archived
// generations for one literal phrase.
func (s *Session) Recall(ctx context.Context, query, cursor string) (acpwire.RecallResult, error) {
	params := acpwire.RecallParams{SessionID: s.id, Query: query, Cursor: cursor}
	var result acpwire.RecallResult
	if err := s.conn.Call(ctx, acpwire.MethodRecall, params, &result); err != nil {
		return acpwire.RecallResult{}, err
	}
	return result, nil
}

// RecallContext returns the matching turn and its eligible neighbours.
func (s *Session) RecallContext(ctx context.Context, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error) {
	params := acpwire.RecallContextParams{SessionID: s.id, Ref: ref, LoadMore: loadMore}
	var result acpwire.RecallContext
	if err := s.conn.Call(ctx, acpwire.MethodRecallContext, params, &result); err != nil {
		return acpwire.RecallContext{}, err
	}
	return result, nil
}

// RecallQuote re-resolves the selected refs and returns the cited quote
// appended to existingDraft.
func (s *Session) RecallQuote(ctx context.Context, refs []acpwire.RecallRef, existingDraft string) (acpwire.RecallQuoteResult, error) {
	params := acpwire.RecallQuoteParams{SessionID: s.id, Refs: refs, ExistingDraft: existingDraft}
	var result acpwire.RecallQuoteResult
	if err := s.conn.Call(ctx, acpwire.MethodRecallQuote, params, &result); err != nil {
		return acpwire.RecallQuoteResult{}, err
	}
	return result, nil
}
