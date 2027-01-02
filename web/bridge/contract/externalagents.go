package contract

// The external agents a project's own starts may run on
// (docs/external-agents/design.md): the entries Marshal holds, the ones it
// detected on this machine, the projects permitted to use one, and the writes
// that change them.
//
// The declarations are the child's (internal/acp/external_agents.go), moved
// here so both clients are generated from one source; the bridge aliases
// nothing and forwards each body verbatim. No route answers a secret's value
// back: an entry reports the names a value may go in, never the value.

// ExternalAgent is one agent Marshal holds, as config/external_agents reports
// it. A null in a write removes the entry.
type ExternalAgent struct {
	// Label is the name the person gave it; Title is what it is, which the
	// catalog knows and a hand-written entry does not.
	Label   string   `json:"label,omitempty"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	// EnvPass are the variables the agent inherits from Marshal's own
	// environment. EnvNames are the variables the entry declares, sorted.
	EnvPass  []string `json:"envPass,omitempty"`
	EnvNames []string `json:"envNames,omitempty"`
	// Secrets are the variables whose values are in the key store, names only.
	Secrets []string `json:"secrets,omitempty"`
	// Keys are the variables the catalog offers for this command.
	Keys []string `json:"keys,omitempty"`
	// OwnSignIn is set for an agent that signs in with the user's own
	// program, so Marshal holds no secret for it.
	OwnSignIn  bool   `json:"ownSignIn,omitempty"`
	Program    string `json:"program,omitempty"`
	ProgramEnv string `json:"programEnv,omitempty"`
	AskMode    string `json:"askMode,omitempty"`
	ActMode    string `json:"actMode,omitempty"`
	Title      string `json:"title"`
	// SignIn is the program a user runs to sign in.
	SignIn string `json:"signIn,omitempty"`
	// Problem is why a turn would be refused now, in the agent's terms.
	Problem string `json:"problem,omitempty"`
	// Options is what the entry last offered (O6): its model and effort
	// choices, without current values.
	Options []AgentOption `json:"options,omitempty"`
	// Version is an installed agent's version; Changed says its program is
	// no longer the one Marshal put there.
	Version string `json:"version,omitempty"`
	Changed bool   `json:"changed,omitempty"`
	// Plans says this agent can run a thread, and PlansProblem is why not.
	Plans        bool   `json:"plans"`
	PlansProblem string `json:"plansProblem,omitempty"`
	// AccountOf is the agent this entry is another account of. Such an entry is
	// listed as "<agent>@<account>" and is not edited as an agent.
	AccountOf string `json:"accountOf,omitempty"`
	// Person is the login of the person whose sign-in it is, when known.
	Person string `json:"person,omitempty"`
	// OwnerOnly says only Person may send messages on this sign-in.
	OwnerOnly bool `json:"ownerOnly,omitempty"`
	// Personal says only its owner should use it, by its maker's terms.
	Personal bool `json:"personal,omitempty"`
}

// AgentOption is one choice an external agent offers for a session: its model,
// or its effort. The names and descriptions are the agent's own words.
type AgentOption struct {
	ID string `json:"id"`
	// Category is "model" or "thought_level"; no other category is reported.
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

// AgentOptions is GET /api/sessions/{id}/agent-options' answer. Options is
// never null; it is empty when the session's agent has not said what it offers.
type AgentOptions struct {
	Options []AgentOption `json:"options"`
}

// AgentOptionRequest is POST /api/sessions/{id}/agent-options' body. It answers
// AgentOptions, with the choice made.
type AgentOptionRequest struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// DetectedAgent is a known agent as this machine has it: what it would be
// added as, and whether its programs are found.
type DetectedAgent struct {
	// ID is the name the entry takes when it is added.
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	Program    string   `json:"program,omitempty"`
	ProgramEnv string   `json:"programEnv,omitempty"`
	AskMode    string   `json:"askMode,omitempty"`
	ActMode    string   `json:"actMode,omitempty"`
	SignIn     string   `json:"signIn,omitempty"`
	Keys       []string `json:"keys,omitempty"`
	OwnSignIn  bool     `json:"ownSignIn,omitempty"`
	Docs       string   `json:"docs,omitempty"`
	// Personal says only its owner should use it, by its maker's terms.
	Personal bool `json:"personal,omitempty"`
	// Installed says the programs it needs are on this machine. Missing names
	// the ones that are not.
	Installed bool     `json:"installed"`
	Missing   []string `json:"missing,omitempty"`
}

// ExternalAgents is GET /api/external-agents' answer.
type ExternalAgents struct {
	Agents   map[string]ExternalAgent `json:"agents"`
	Detected []DetectedAgent          `json:"detected"`
	// Projects are the roots permitted to run an external agent.
	Projects []string `json:"projects"`
	// KeyStore is where a secret's value is kept: keychain, or file.
	KeyStore string `json:"keyStore"`
	// Allowed is the root this answer was asked about, when the request
	// named one.
	Allowed bool `json:"allowed,omitempty"`
}

// ExternalAgentWrite is one agent as PUT takes it.
type ExternalAgentWrite struct {
	Label      string   `json:"label"`
	Command    string   `json:"command"`
	Args       []string `json:"args"`
	EnvPass    []string `json:"envPass"`
	Program    string   `json:"program"`
	ProgramEnv string   `json:"programEnv"`
	AskMode    string   `json:"askMode"`
	ActMode    string   `json:"actMode"`
}

// ExternalAgentsUpdate is PUT /api/external-agents' body. A null is removed.
type ExternalAgentsUpdate struct {
	Agents map[string]*ExternalAgentWrite `json:"agents"`
}

// AgentProbeRequest is POST /api/external-agents/probe's body: one of the two.
// A name tests the entry Marshal holds; a config tests a candidate that is not
// stored yet.
type AgentProbeRequest struct {
	Name   string              `json:"name,omitempty"`
	Config *ExternalAgentWrite `json:"config,omitempty"`
}

// AgentMode is one mode a tested agent offers.
type AgentMode struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// AgentProbe is POST /api/external-agents/probe's answer. A failed test is an
// answer with Error set, not a failed request: the agent's own words are what
// the person needs to read.
type AgentProbe struct {
	Name        string      `json:"name,omitempty"`
	Version     string      `json:"version,omitempty"`
	ProgramPath string      `json:"programPath,omitempty"`
	LoadSession bool        `json:"loadSession"`
	Modes       []AgentMode `json:"modes"`
	NeedsSignIn bool        `json:"needsSignIn"`
	// MissingEnv are the envPass names not set where the test ran.
	MissingEnv []string `json:"missingEnv,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// ExternalAgentSecret is PUT /api/external-agents/{name}/secrets/{variable}'s
// body. It goes one way: no route answers a value back. An empty value is a
// delete, which is what the DELETE route sends.
type ExternalAgentSecret struct {
	Value string `json:"value"`
}

// ExternalAgentAccountUpdate is PUT
// /api/external-agents/{name}/accounts/{account}'s body.
type ExternalAgentAccountUpdate struct {
	Label     string `json:"label,omitempty"`
	Person    string `json:"person,omitempty"`
	OwnerOnly *bool  `json:"ownerOnly,omitempty"`
}

// ExternalAgentOwnerUpdate is PUT /api/external-agents/{name}/owner's body:
// whose the agent's own sign-in is. An omitted field is left as it was.
type ExternalAgentOwnerUpdate struct {
	Person    *string `json:"person,omitempty"`
	OwnerOnly *bool   `json:"ownerOnly,omitempty"`
}

// ExternalAgentsAllow is PUT /api/external-agents/projects' body.
type ExternalAgentsAllow struct {
	Root    string `json:"root"`
	Allowed bool   `json:"allowed"`
}
