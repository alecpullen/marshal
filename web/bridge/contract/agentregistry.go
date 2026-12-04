package contract

// The ACP registry as a browser sees it (plan 3, design D1, D2, D7 and D8):
// what can be installed on this machine, one install as it runs, and the two
// writes a person makes — install one confirmed entry, or go back to the
// version it replaced.
//
// The declarations are the child's (internal/acp/agent_registry.go), moved
// here so both clients are generated from one source; the bridge aliases
// nothing and forwards each body and answer verbatim. Nothing is fetched until
// a request says so: GET answers the cache, and only the fetch route asks for
// a newer one.

// RegistryState is a listed agent's availability, and what Marshal already has
// of it: agentregistry.Availability's values — installable, no_build,
// no_checksum, by_hand, signs_in_itself — plus installed and update.
type RegistryState string

// RegistryAgent is one entry of the registry as this machine has it.
type RegistryAgent struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Description string        `json:"description,omitempty"`
	Authors     []string      `json:"authors,omitempty"`
	Repository  string        `json:"repository,omitempty"`
	License     string        `json:"license,omitempty"`
	LicenseURL  string        `json:"licenseUrl,omitempty"`
	Platforms   []string      `json:"platforms,omitempty"` // the builds it has
	State       RegistryState `json:"state"`
	Archive     string        `json:"archive,omitempty"`
	SHA256      string        `json:"sha256,omitempty"`
	Command     string        `json:"command,omitempty"`   // by_hand: what to run
	Installed   string        `json:"installed,omitempty"` // the version in use
	Previous    string        `json:"previous,omitempty"`  // the one to go back to
	Agent       string        `json:"agent,omitempty"`     // the configured entry's name
}

// AgentRegistry is GET /api/external-agents/registry's answer. Agents is empty
// and FetchedAt zero until a person has fetched it.
type AgentRegistry struct {
	Source    string          `json:"source"`
	FetchedAt int64           `json:"fetchedAt,omitempty"` // Unix milliseconds
	Platform  string          `json:"platform"`
	Agents    []RegistryAgent `json:"agents"`
	Skipped   int             `json:"skipped,omitempty"`
	Install   *AgentInstall   `json:"install,omitempty"` // the running one, or the last
}

// AgentInstallRequest is POST /api/external-agents/registry/install's body:
// the one thing a person confirmed.
type AgentInstallRequest struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
}

// AgentInstall is one install as a client follows it: the running one, or the
// last one this process ran.
type AgentInstall struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	State    string `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total,omitempty"`
	Agent    string `json:"agent,omitempty"` // the entry it made or changed
	Error    string `json:"error,omitempty"`
}

// AgentRollback is POST /api/external-agents/registry/rollback's body.
type AgentRollback struct {
	Agent string `json:"agent"`
}
