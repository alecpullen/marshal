package extagent

// Known is an agent Marshal knows how to find.
type Known struct {
	ID         string // the entry's name when it is added
	Title      string
	Command    string
	Args       []string
	Program    string // the user's own program it runs, when it runs one
	ProgramEnv string
	AskMode    string
	ActMode    string
	Keys       []string // the variables a key may go in
	OwnSignIn  bool     // signs in with the user's own program only: no secrets
	SignIn     string   // the program a user runs to sign in
	Docs       string   // where it is installed from
	// RegistryIDs are the ACP registry's ids this agent is, when it is one.
	// Installing one of them takes this entry's modes: the registry publishes
	// what to run, not how an agent asks before it acts. An agent with none is
	// installed with no modes, and its user chooses them after a test.
	RegistryIDs []string
	// Limits is how the agent is held to Marshal's tools: "claude" for claude-agent-acp.
	// Empty means it cannot be, and it may not run a thread.
	Limits string
	// LimitsFrom is the oldest adapter version the limits were proved on.
	LimitsFrom string
	// Usage is how the agent's own program reports plan usage: "claude" for
	// Claude Code. Empty means it does not.
	Usage string
	// Personal says the maker's terms forbid sharing one sign-in between
	// people, so a new entry is limited to its owner.
	Personal bool
}

// Catalog is every known agent, in the order it is offered.
//
// A row belongs here only when its column of docs/external-agents/live-check.md
// passes rows 3 and 5: it asks before it acts, and it can be cancelled. The
// live check was not run when this table was written — no external agent was
// installed on the machine it was written on — so all four rows are offered as
// the plan lists them. Running the check is what settles whether a row stays.
//
// The slice is fresh on each call, so a caller cannot change the table.
func Catalog() []Known {
	return []Known{
		{
			ID:         "claude",
			Title:      "Claude Agent",
			Command:    "claude-agent-acp",
			Program:    "claude",
			ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
			AskMode:    "default",
			ActMode:    "default",
			OwnSignIn:  true,
			SignIn:     "claude",
			Docs:       "https://github.com/anthropics/claude-code",
			Limits:     "claude",
			LimitsFrom: "0.119.2",
			Usage:      "claude",
		},
		{
			ID:         "antigravity",
			Title:      "Antigravity",
			Command:    "agy",
			Args:       []string{"acp"},
			AskMode:    "default",
			ActMode:    "default",
			OwnSignIn:  true,
			SignIn:     "agy acp --login",
			Docs:       "https://antigravity.google/docs/cli",
			Limits:     "antigravity",
			LimitsFrom: "1.6.4",
			Usage:      "antigravity",
			Personal:   true,
		},
		{
			ID:          "codex",
			Title:       "Codex",
			Command:     "codex-acp",
			SignIn:      "codex",
			Docs:        "https://github.com/openai/codex",
			RegistryIDs: []string{"codex-acp"},
		},
		{
			ID:          "gemini",
			Title:       "Gemini CLI",
			Command:     "gemini",
			Args:        []string{"--acp"},
			AskMode:     "plan",
			ActMode:     "default",
			Keys:        []string{"GEMINI_API_KEY"},
			SignIn:      "gemini",
			Docs:        "https://github.com/google-gemini/gemini-cli",
			RegistryIDs: []string{"gemini"},
		},
		{
			ID:          "opencode",
			Title:       "OpenCode",
			Command:     "opencode",
			Args:        []string{"acp"},
			AskMode:     "plan",
			ActMode:     "build",
			SignIn:      "opencode auth login",
			Docs:        "https://github.com/sst/opencode",
			RegistryIDs: []string{"opencode"},
		},
	}
}

// Detected is a known agent as this machine has it.
type Detected struct {
	Known
	CommandPath string // "" when it is not installed
	ProgramPath string // "" when it needs none, or it is not installed
}

// Detect looks every known agent up with look (exec.LookPath). An agent is
// installed when its command was found, and its program too when it needs one:
// an agent that needs a program has it only when ProgramPath is set, which is
// how a program that is missing is reported while the command it belongs to
// still names where it was found.
func Detect(look func(string) (string, error)) []Detected {
	known := Catalog()
	detected := make([]Detected, 0, len(known))
	for _, k := range known {
		d := Detected{Known: k}
		if path, err := look(k.Command); err == nil {
			d.CommandPath = path
		}
		if k.Program != "" {
			if path, err := look(k.Program); err == nil {
				d.ProgramPath = path
			}
		}
		detected = append(detected, d)
	}
	return detected
}
