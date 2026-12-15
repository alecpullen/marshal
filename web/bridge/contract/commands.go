package contract

// A session's slash commands: GET /api/sessions/{id}/commands lists them and
// POST /api/sessions/{id}/commands/{name} runs one. The bridge relays the
// agent's own session/command_list and session/command answers, so these
// declarations are that wire, field for field — internal/acpwire/commands.go
// is the authority. The bridge leaves out the commands only a terminal can
// run, so every entry here is one a client can offer.

// CommandInfo is one entry GET /api/sessions/{id}/commands lists. Kind is
// "headless" (runs through session/command), "prompt" (PromptBody is sent as a
// turn's text) or "tui_only"; the bridge does not list the last, so a client
// sees it only from an agent that answered before the filter existed.
type CommandInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Args        string `json:"args,omitempty"`
	Group       string `json:"group,omitempty"`
	Kind        string `json:"kind"`
	Hidden      bool   `json:"hidden,omitempty"`
	TUIOnly     bool   `json:"tuiOnly,omitempty"`
	HasHandler  bool   `json:"hasHandler,omitempty"`
	PromptBody  string `json:"promptBody,omitempty"`
}

// CommandList is GET /api/sessions/{id}/commands' answer: the session's
// commands in the agent's order. Commands is never null.
type CommandList struct {
	Commands []CommandInfo `json:"commands"`
}

// CommandRun is a POST /api/sessions/{id}/commands/{name} body: the words that
// follow the command's name, split as the terminal splits them.
type CommandRun struct {
	Args []string `json:"args,omitempty"`
}

// CommandResult is a command's output: plain Text for the transcript, or a Doc
// the client renders as a panel. AgentGoal, when set, is a user turn the
// client submits after rendering Text.
type CommandResult struct {
	Text      string   `json:"text,omitempty"`
	Doc       *WireDoc `json:"doc,omitempty"`
	AgentGoal string   `json:"agentGoal,omitempty"`
}

// WireDoc is a command's structured panel.
type WireDoc struct {
	Title     string    `json:"title,omitempty"`
	FullFrame bool      `json:"fullFrame,omitempty"`
	Footer    string    `json:"footer,omitempty"`
	Rows      []WireRow `json:"rows,omitempty"`
}

// WireRow is one entry in a WireDoc. Exactly one shape applies: a section
// header (Header set), an action (ActionID set: Enter runs it through
// session/command_action, and ActionLabel is the right cell), a drill-in
// (Children set), or a read-only title and detail.
type WireRow struct {
	Header      string    `json:"header,omitempty"`
	Text        string    `json:"text,omitempty"`
	Detail      string    `json:"detail,omitempty"`
	Desc        string    `json:"desc,omitempty"`
	ActionLabel string    `json:"actionLabel,omitempty"`
	ActionID    string    `json:"actionId,omitempty"`
	Children    []WireRow `json:"children,omitempty"`
}
