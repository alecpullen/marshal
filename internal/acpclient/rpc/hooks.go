package rpc

import (
	"context"

	"marshal/internal/acpwire"
)

// Hooks sends session/hooks bound to this session. Structured failures travel
// in the reply's ErrorCode; a Go error is a transport or service failure.
func (s *Session) Hooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	params := acpwire.HooksParams{SessionID: s.id, Request: req}
	var result acpwire.HooksReply
	if err := s.conn.Call(ctx, acpwire.MethodHooks, params, &result); err != nil {
		return acpwire.HooksReply{}, err
	}
	return result, nil
}
