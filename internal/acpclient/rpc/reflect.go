package rpc

import (
	"context"

	"marshal/internal/acpwire"
)

// Reflect runs one explicit reflection on the session and returns the advisory
// entry's text.
func (s *Session) Reflect(ctx context.Context) (acpwire.ReflectResult, error) {
	params := acpwire.ControlParams{SessionID: s.id}
	var result acpwire.ReflectResult
	if err := s.conn.Call(ctx, acpwire.MethodReflect, params, &result); err != nil {
		return acpwire.ReflectResult{}, err
	}
	return result, nil
}
