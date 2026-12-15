package acp

import (
	"context"
	"encoding/json"
	"os"
)

// AgentTokenEnv names the variable the bridge hands a socket-served agent its
// identity token in (fast restart, R1). The token is this process's proof that
// the daemon on the other end of its control socket is the one that recorded
// it: a daemon that reattaches after a re-exec asks agent/identity and compares
// the answer with the token in its record, so a stale socket a different agent
// bound in the meantime is refused rather than driven.
//
// It is a literal read once by cmd/marshal, which removes it again before any
// runner starts, so nothing the agent spawns inherits it.
const AgentTokenEnv = "MARSHAL_AGENT_TOKEN"

// MethodAgentIdentity is the handshake a reattaching daemon uses to confirm it
// is talking to the process its record names (R1). It is served on the
// supervising connection alone: a viewer is told nothing of the token.
const MethodAgentIdentity = "agent/identity"

// AgentIdentity is agent/identity's result: the token this process was started
// with, and the process ID that answers. A daemon compares both with its record
// before it trusts the connection.
type AgentIdentity struct {
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// agentIdentity answers agent/identity. A process started without a token
// answers with an empty one, which no record ever matches: only a
// socket-served agent has one to give.
func (h *agentHost) agentIdentity(context.Context, json.RawMessage) (any, error) {
	return AgentIdentity{Token: h.token, PID: os.Getpid()}, nil
}
