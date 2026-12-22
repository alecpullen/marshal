package acp

import (
	"context"
	"encoding/json"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
)

// registerRecall registers session/recall, session/recall_context and
// session/recall_quote on srv, each served by the session's service.
func registerRecall(srv *Server, lookup func(sessionID string) (*service.Session, bool)) {
	srv.Handle(acpwire.MethodRecall, func(ctx context.Context, params json.RawMessage) (any, error) {
		var p acpwire.RecallParams
		if err := decodeParams(params, &p, acpwire.MethodRecall); err != nil {
			return nil, invalidParamsError("%v", err)
		}
		sess, err := recallSession(lookup, p.SessionID)
		if err != nil {
			return nil, err
		}
		return sess.Recall(ctx, p.Query, p.Cursor)
	})
	srv.Handle(acpwire.MethodRecallContext, func(ctx context.Context, params json.RawMessage) (any, error) {
		var p acpwire.RecallContextParams
		if err := decodeParams(params, &p, acpwire.MethodRecallContext); err != nil {
			return nil, invalidParamsError("%v", err)
		}
		sess, err := recallSession(lookup, p.SessionID)
		if err != nil {
			return nil, err
		}
		return sess.RecallContext(ctx, p.Ref, p.LoadMore)
	})
	srv.Handle(acpwire.MethodRecallQuote, func(ctx context.Context, params json.RawMessage) (any, error) {
		var p acpwire.RecallQuoteParams
		if err := decodeParams(params, &p, acpwire.MethodRecallQuote); err != nil {
			return nil, invalidParamsError("%v", err)
		}
		sess, err := recallSession(lookup, p.SessionID)
		if err != nil {
			return nil, err
		}
		return sess.RecallQuote(ctx, p.Refs, p.ExistingDraft)
	})
}

// recallSession resolves the session a recall call names, or reports why it
// cannot.
func recallSession(lookup func(sessionID string) (*service.Session, bool), sessionID string) (*service.Session, error) {
	var sess *service.Session
	if lookup != nil {
		sess, _ = lookup(sessionID)
	}
	if sess == nil {
		return nil, serverErrorf("unknown session: %s", sessionID)
	}
	return sess, nil
}
