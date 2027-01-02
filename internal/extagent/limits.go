package extagent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
)

// ThreadServer is the name of the one MCP server a limited agent is given.
const ThreadServer = "marshal"

// serverNamePrefix is what Marshal's server is called for an agent that
// renames a client's server when a project or the person already has one.
const serverNamePrefix = "marshal-"

// serverNameOf is what Marshal's server is called for a session: "marshal-"
// and the first eight hexadecimal digits of the SHA-256 of
// "antigravity-server:" and the session id, so a new process loading the same
// session names the same server. An empty session id gives a random name, as
// before.
func serverNameOf(sessionID string) string {
	if sessionID == "" {
		return randomServerName()
	}
	sum := sha256.Sum256([]byte("antigravity-server:" + sessionID))
	return serverNamePrefix + hex.EncodeToString(sum[:4])
}

// randomServerName is a fresh name for Marshal's server: "marshal-" and eight
// random hexadecimal digits.
func randomServerName() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s%08x", serverNamePrefix, uint32(time.Now().UnixNano()))
	}
	return serverNamePrefix + hex.EncodeToString(b[:])
}

// agentKind is the form this agent's catalog entry takes for the engine: its
// limits form when it has one, else its catalog id for an agent Marshal must
// name specially ("antigravity"), else "".
func agentKind(cfg config.ExternalAgentConfig) string {
	found, ok := CatalogFor(cfg.Command)
	if !ok {
		return ""
	}
	if found.Limits != "" {
		return found.Limits
	}
	if found.ID == "antigravity" {
		return "antigravity"
	}
	return ""
}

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
func (l Limits) sessionParams(kind, serverName string, params map[string]any) error {
	switch kind {
	case "claude":
		params["mcpServers"] = []any{map[string]any{
			"name": serverName, "command": l.Command, "args": l.Args, "env": []any{},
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
	case "antigravity":
		params["mcpServers"] = []any{map[string]any{
			"name": serverName, "command": l.Command, "args": l.Args, "env": []any{},
		}}
		params["_meta"] = map[string]any{"antigravity": map[string]any{
			"systemPrompt": map[string]any{"append": antigravityPrompt(l.Instructions, serverName)},
		}}
		return nil
	}
	return ErrNotLimited
}

// antigravityPrompt is the instructions followed by the sentence telling the
// model the exact name of Marshal's server, which Antigravity may rename.
func antigravityPrompt(instructions, serverName string) string {
	return instructions + "\n\nMarshal's tools are on the MCP server named `" + serverName +
		"`. Use exactly that name as the server name in every tool call."
}

// limitedArgs are the arguments a process needs to be limited, nil for an
// agent whose limits are all session parameters. Antigravity chooses the
// agent it runs by argument, so a limited process names Marshal's own agent.
func limitedArgs(kind string) []string {
	if kind == "antigravity" {
		return []string{"--agent", "marshal-thread"}
	}
	return nil
}

// harmlessOwnTool reports whether name is one of the agent's own tools that can
// touch nothing, for an agent of kind. A thread neither stops for one nor asks
// a person about it.
func harmlessOwnTool(kind, name string) bool {
	if kind != "antigravity" {
		return false
	}
	switch name {
	case "list_resources", "read_resource", "manage_task", "update_steps":
		return true
	}
	return false
}

// antigravityServer is the ServerName of an Antigravity MCP call's rawInput, ""
// when the call names none.
func antigravityServer(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var read struct {
		ServerName string `json:"ServerName"`
	}
	if json.Unmarshal(raw, &read) != nil {
		return ""
	}
	return read.ServerName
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

// antigravityCallName reads an Antigravity update's own tool name: its "name",
// and for call_mcp_tool the ServerName and ToolName in rawInput. A call of
// this engine's server answers the canonical name "mcp__marshal__<tool>" the
// rest of the code knows; a foreign server's call answers its own name and a
// title naming its server and tool. current is the name the call already has,
// used when an update omits its own.
func antigravityCallName(update toolCallUpdate, server, current string) (name, title string) {
	tool := current
	if update.Name != nil && *update.Name != "" {
		tool = *update.Name
	}
	if tool != "call_mcp_tool" {
		return tool, ""
	}
	var raw struct {
		ServerName string `json:"ServerName"`
		ToolName   string `json:"ToolName"`
	}
	usable := len(update.RawInput) > 0 && json.Unmarshal(update.RawInput, &raw) == nil &&
		raw.ServerName != "" && raw.ToolName != ""
	if !usable {
		// An update that repeats call_mcp_tool without a usable rawInput cannot
		// re-resolve a call already named: keep the name it resolved to.
		if current != "" && current != "call_mcp_tool" {
			return current, ""
		}
		return tool, ""
	}
	if raw.ServerName == server {
		return "mcp__" + ThreadServer + "__" + raw.ToolName, ""
	}
	return tool, raw.ServerName + ": " + raw.ToolName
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
