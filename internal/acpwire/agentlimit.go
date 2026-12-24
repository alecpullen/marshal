package acpwire

import "time"

// AgentLimit says a turn failed because an external agent's account or service
// refused it for now. It travels as {"agentLimit": …} in the data of
// session/prompt's error. web/bridge decodes the same shape.
type AgentLimit struct {
	// Agent is the agent's configured name.
	Agent string `json:"agent"`
	// Model is set when only that model is limited: the value of the session's
	// model option.
	Model string `json:"model,omitempty"`
	// Exhausted is true for a used-up account, false for a short refusal.
	Exhausted bool `json:"exhausted,omitempty"`
	// ResetsAt is when the account can run again, or nil when the agent did not
	// say.
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
}
