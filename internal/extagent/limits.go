package extagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"marshal/internal/acpclient/rpc"
)

// ThreadServer is the name of the one MCP server a limited agent is given.
const ThreadServer = "marshal"

// Limits is what a session is held to: no tools of the agent's own, and Marshal's over
// one MCP server. It is sent at each session/new and each session/load.
type Limits struct {
	Instructions string // appended to the agent's own system prompt
	Command      string // the stdio MCP server
	Args         []string
	// Connected waits until the agent has listed the server's tools.
	Connected func(ctx context.Context) error
}

// ErrNotLimited refuses an agent that has not been proved to accept limits.
var ErrNotLimited = errors.New("external agent: this agent cannot run a thread")

// claudeOwnTools is a second guard, should an adapter ignore the empty tools
// list: every tool of Claude's own, except the MCP server Marshal names.
var claudeOwnTools = []string{
	"Bash", "BashOutput", "KillShell", "Read", "Edit", "Write",
	"NotebookEdit", "Glob", "Grep", "Task", "Agent", "WebFetch", "WebSearch",
	"Skill", "SlashCommand", "TodoWrite", "ExitPlanMode",
}

// sessionParams adds the limits to a session/new or session/load call's params
// in the form kind's adapter takes. An unknown kind is ErrNotLimited.
func (l Limits) sessionParams(kind string, params map[string]any) error {
	switch kind {
	case "claude":
		params["mcpServers"] = []any{map[string]any{
			"name": ThreadServer, "command": l.Command, "args": l.Args, "env": []any{},
		}}
		params["_meta"] = map[string]any{"claudeCode": map[string]any{"options": map[string]any{
			"tools":           []string{},
			"disallowedTools": claudeOwnTools,
			"settingSources":  []string{},
			"strictMcpConfig": true,
			"systemPrompt": map[string]any{
				"type": "preset", "preset": "claude_code", "append": l.Instructions,
			},
		}}}
		return nil
	}
	return ErrNotLimited
}

// workerParams adds, to a session/new or session/load call's params, what keeps
// the person's own settings, plugins and MCP servers out of a factory worker's
// session, in the form kind's adapter takes. The project's own settings and the
// servers already in params stay, and so do the agent's own tools. A kind it has
// no form for leaves params as they are.
func workerParams(kind string, params map[string]any) {
	if !hasWorkerForm(kind) {
		return
	}
	params["_meta"] = map[string]any{"claudeCode": map[string]any{"options": map[string]any{
		"settingSources":  []string{"project", "local"},
		"strictMcpConfig": true,
	}}}
}

// hasWorkerForm reports whether workerParams changes a session's params for
// kind. A kind it has no form for is opened the same way whoever the turn is
// for, so a connection of its own is never reopened for the worker flag.
func hasWorkerForm(kind string) bool {
	return kind == "claude"
}

// toolName is the tool's own name in an update or a permission request, "" when the
// adapter did not say.
func toolName(kind string, meta json.RawMessage) string {
	if kind != "claude" || len(meta) == 0 {
		return ""
	}
	var read struct {
		ClaudeCode struct {
			ToolName string `json:"toolName"`
		} `json:"claudeCode"`
	}
	if err := json.Unmarshal(meta, &read); err != nil {
		return ""
	}
	return read.ClaudeCode.ToolName
}

// marshalTool reports whether name is one of the thread server's tools.
func marshalTool(name string) bool {
	prefix := "mcp__" + ThreadServer + "__"
	return strings.HasPrefix(name, prefix) && len(name) > len(prefix)
}

// marshalToolName is the name a Marshal tool is shown under: without the MCP
// server's prefix.
func marshalToolName(name string) string {
	return strings.TrimPrefix(name, "mcp__"+ThreadServer+"__")
}

// BeforeDial wraps dial so before runs just before each process starts. A
// thread's tool server arms its wait for tools/list there, before the agent
// opens its session.
func BeforeDial(dial Dial, before func()) Dial {
	return func(ctx context.Context, spec Spec, root string) (rpc.Transport, func() string, error) {
		before()
		return dial(ctx, spec, root)
	}
}

// FailingDial is a Dial that starts no process and answers err.
func FailingDial(err error) Dial {
	return func(context.Context, Spec, string) (rpc.Transport, func() string, error) {
		return nil, nil, err
	}
}

// CatalogFor answers the catalog entry a configured command names, by
// the base name as the settings view matches it.
func CatalogFor(command string) (Known, bool) {
	base := command
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	for _, known := range Catalog() {
		if known.Command == base {
			return known, true
		}
	}
	return Known{}, false
}

// limitsConnectBound is how long a limited session waits for its agent to list
// Marshal's tools before the start is refused.
const limitsConnectBound = 30 * time.Second

// VersionAtLeast reports whether version is want or newer. A missing version is
// never new enough: an agent that does not say which version it is has not
// proved anything.
func VersionAtLeast(version, want string) bool {
	if strings.TrimSpace(version) == "" {
		return false
	}
	have, okHave := parseVersion(version)
	need, okNeed := parseVersion(want)
	if !okHave || !okNeed {
		return false
	}
	for i := range have {
		if have[i] != need[i] {
			return have[i] > need[i]
		}
	}
	return true
}

// parseVersion reads the first three dot-separated numbers of a version.
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(v, ".")
	found := false
	for i := 0; i < len(parts) && i < len(out); i++ {
		field := parts[i]
		n, digits := 0, 0
		for digits < len(field) && field[digits] >= '0' && field[digits] <= '9' {
			n = n*10 + int(field[digits]-'0')
			digits++
		}
		if digits == 0 {
			return [3]int{}, false
		}
		out[i] = n
		found = true
	}
	return out, found
}
