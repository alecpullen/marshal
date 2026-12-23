package contract

import "encoding/json"

// SpawnRequest is a POST /api/agents body.
type SpawnRequest struct {
	Project string `json:"project"`
	// RequestID is the caller's own idempotency key for a first send
	// (agent-first Studio, task 3). A caller that names one is promising that
	// every retry of the same content carries the same value, so a lost
	// answer or a second press resolves to the agent the request already
	// started instead of starting another. It is scoped to the project, and
	// reusing it for different content is refused. Empty is today's
	// behaviour: every request spawns.
	RequestID string `json:"requestId,omitempty"`
	Name      string `json:"name,omitempty"`
	Mode      string `json:"mode,omitempty"`
	// Auto accompanies Mode as a starting default. It is a pointer so an
	// absent value stays distinguishable from an explicit false.
	Auto *bool `json:"auto,omitempty"`
	// Verify asks for the build-and-test grant beside the starting tuple: an
	// Ask session may then run build and test commands that write nothing in
	// the workspace, and still cannot edit. Nil leaves the grant off, which is
	// what every caller got before the field existed.
	Verify *bool  `json:"verify,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	// Plan starts a planning thread: the agent plans Prompt and changes
	// nothing until the person says so. It needs a prompt.
	Plan bool `json:"plan,omitempty"`
	// Isolated is the default isolation; nil leaves the caller's default.
	Isolated *bool           `json:"isolated,omitempty"`
	Branch   string          `json:"branch,omitempty"`
	BaseRef  string          `json:"baseRef,omitempty"`
	Routing  json.RawMessage `json:"routing,omitempty"`
	// Workspace is the workspace reference the agent runs in.
	Workspace string `json:"workspace,omitempty"`
	// Agent names the external agent this start runs on; "" takes the
	// project's default, and MarshalAgent is Marshal's own whatever that
	// default is.
	Agent string `json:"agent,omitempty"`
	// AgentOptions is the first choice of the external agent's options
	// (option id to value); read only when the start runs on an external
	// agent.
	AgentOptions map[string]string `json:"agentOptions,omitempty"`
}

// MarshalAgent names Marshal's own agent in an agent field: the value that
// overrides a project's default rather than taking it.
const MarshalAgent = "marshal"

// The codes a refused spawn carries beside its error, so a client branches on
// one rather than parsing a sentence (contract/spawn.go).
const (
	// SpawnAgentUnsupported is a daemon whose marshal cannot run an external
	// agent yet.
	SpawnAgentUnsupported = "agent_unsupported"
	// SpawnAgentUnknown is an agent that is not configured, or one with a
	// problem that would refuse its turn anyway.
	SpawnAgentUnknown = "agent_unknown"
	// SpawnAgentNotAllowed is a project that has not permitted external
	// agents.
	SpawnAgentNotAllowed = "agent_not_allowed"
	// SpawnAgentWorkspace is an agent that would have to run in a container,
	// which an external agent cannot.
	SpawnAgentWorkspace = "agent_workspace"
)

// SpawnResult is a POST /api/agents answer.
type SpawnResult struct {
	AgentID string `json:"agentId"`
	// Warning is a non-fatal spawn problem reported after an agent id was
	// minted.
	Warning string `json:"warning,omitempty"`
}
