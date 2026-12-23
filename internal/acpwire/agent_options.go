package acpwire

// The two ACP methods that read and choose an external agent's options.
const (
	MethodAgentOptions   = "session/agent_options"
	MethodSetAgentOption = "session/set_agent_option"
)

// AgentOption is one choice an external agent offers for a session: its model,
// or its effort. The names and descriptions are the agent's own words. Its
// fields and JSON names are contract.AgentOption's.
type AgentOption struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Name     string `json:"name"`
	// Current is the value in use, or the person's choice when it has not been
	// applied yet; "" when neither is known.
	Current string             `json:"current,omitempty"`
	Values  []AgentOptionValue `json:"values"`
}

// AgentOptionValue is one value of an option.
type AgentOptionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// AgentOptions is session/agent_options' and session/set_agent_option's
// answer. Options is never null; it is empty when the session's agent has not
// said what it offers.
type AgentOptions struct {
	Options []AgentOption `json:"options"`
}

// OptionRefusal is the session's refusal to set an agent option: the session
// does not run on an external agent, or the agent does not offer that option
// or value. Message is the server-authored sentence naming what was refused,
// safe to show to the person as it stands.
type OptionRefusal struct{ Message string }

func (r *OptionRefusal) Error() string { return r.Message }
