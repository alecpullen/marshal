package acpwire

import "encoding/json"

// MarshalProtocolVersion is the marshal-only protocol both ends declare in
// initialize (P3 R2).
const MarshalProtocolVersion = 1

// The protocol's own methods (P3 R2).
const (
	MethodProgress      = "$/progress"
	MethodCancelRequest = "$/cancel_request"
)

// MarshalCapability declares the marshal-only protocol in initialize.
type MarshalCapability struct {
	ProtocolVersion int `json:"protocolVersion"`
	// SecretPrompt is the client's declaration that its front-end can raise a
	// masked secret prompt (the sudo password dialog). It describes the
	// TRANSPORT, not the session: a TUI attached over a unix socket can render
	// the dialog, while a web client has no secret channel at all. A client
	// that does not declare it is refused privileged auth rather than left
	// blocking on a prompt nothing can answer. Omitted by an agent's own
	// capabilities, which describe the other direction.
	SecretPrompt bool `json:"secretPrompt,omitempty"`
}

// ClientCapabilities is the part of initialize's clientCapabilities the
// marshal client sends.
type ClientCapabilities struct {
	Marshal *MarshalCapability `json:"marshal,omitempty"`
	// Daemon declares that this connection is the local daemon's own
	// (webbridge), the surface that relays a host's plan usage to the Studio
	// (subscription usage plan 2). It is a capability of its own rather than a
	// marshal declaration: the bridge is a plain ACP client for everything
	// else, and declaring marshal here would move its prompts, closes, watches
	// and error sentences. Like every capability it is a declaration of
	// intent, not an authentication: the boundary that keeps a provider's plan
	// private is the viewer and container gate, which no stdio client passes.
	Daemon bool `json:"daemon,omitempty"`
}

// InitializeParams is initialize's params as the marshal client sends them.
type InitializeParams struct {
	ProtocolVersion    int                 `json:"protocolVersion"`
	ClientCapabilities *ClientCapabilities `json:"clientCapabilities,omitempty"`
}

// AgentInfo names the agent in initialize's result. Version is empty for a
// build from source.
type AgentInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

// AgentCapabilities is the part of initialize's agentCapabilities the
// marshal client reads.
type AgentCapabilities struct {
	Marshal *MarshalCapability `json:"marshal,omitempty"`
}

// InitializeResult is the part of initialize's result the marshal client
// reads.
type InitializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentInfo         AgentInfo         `json:"agentInfo"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
}

// ProgressParams is $/progress's params: one progress value for the request
// whose id it names.
type ProgressParams struct {
	ID    json.RawMessage `json:"id"`
	Value json.RawMessage `json:"value"`
}

// CancelRequestParams is $/cancel_request's params.
type CancelRequestParams struct {
	ID json.RawMessage `json:"id"`
}
