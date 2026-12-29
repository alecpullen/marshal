package acp

import (
	"context"
	"encoding/json"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
)

// registerHooks registers session/hooks on srv, served by the named session's
// service. A viewer keeps the server's existing viewer restrictions: the
// container viewer allowlist does not carry this method, so a containerized
// agent's viewer never reaches it.
func registerHooks(srv *Server, lookup func(sessionID string) (*service.Session, bool)) {
	srv.Handle(acpwire.MethodHooks, func(ctx context.Context, params json.RawMessage) (any, error) {
		var p acpwire.HooksParams
		if err := decodeParams(params, &p, acpwire.MethodHooks); err != nil {
			return nil, invalidParamsError("%v", err)
		}
		sess, err := recallSession(lookup, p.SessionID)
		if err != nil {
			return nil, err
		}
		return sess.Hooks(ctx, p.Request)
	})
}
