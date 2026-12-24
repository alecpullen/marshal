package acpwire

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
	// ResetsAt is when the account can run again, as RFC3339 text, or empty
	// when the agent did not say. It is text rather than a time.Time because it
	// crosses the wire unparsed (spec C3).
	ResetsAt string `json:"resetsAt,omitempty"`
}
