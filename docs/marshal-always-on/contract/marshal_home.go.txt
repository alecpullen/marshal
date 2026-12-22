package contract

// CoordinatorAgentState is whether Marshal's conversation has a running agent.
type CoordinatorAgentState string

// The agent states.
const (
	CoordinatorAgentStarting CoordinatorAgentState = "starting"
	CoordinatorAgentRunning  CoordinatorAgentState = "running"
	CoordinatorAgentFailed   CoordinatorAgentState = "failed"
)

// MarshalHome is GET /api/marshal/home's answer: this host's one Marshal
// conversation, and whether an agent is behind it.
type MarshalHome struct {
	Task  CoordinatorTask       `json:"task"`
	Agent CoordinatorAgentState `json:"agent"`
	// Detail is why the agent is not running, in words. Empty when it is.
	Detail string `json:"detail,omitempty"`
}
