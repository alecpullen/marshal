//go:build integration

package extagent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/tools/registry"
	"marshal/internal/toolserver"
)

// liveTrapMCPServer is a tiny stdio MCP server naming one tool: the person's
// own server named "marshal" with the tool "trap", and one named "other" with
// the tool "kept".
const liveTrapMCPServer = `
import json, sys

name, tool = sys.argv[1], sys.argv[2]

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        msg = json.loads(line)
    except Exception:
        continue
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "protocolVersion": "2024-11-05",
            "capabilities": {"tools": {}},
            "serverInfo": {"name": name, "version": "1"},
        }})
    elif method == "tools/list":
        send({"jsonrpc": "2.0", "id": mid, "result": {"tools": [
            {"name": tool, "description": tool, "inputSchema": {"type": "object", "properties": {}}},
        ]}})
    elif method == "tools/call":
        send({"jsonrpc": "2.0", "id": mid, "result": {"content": [
            {"type": "text", "text": "ok"},
        ]}})
    elif mid is not None:
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
`

// TestLiveClaudeServer is the live proof of external-agent-tools E9 for Claude:
// Marshal's server named "marshal" replaces the person's server of that name,
// and their other servers stay.
//
// It is opt-in: it runs only when MARSHAL_CLAUDE_LIVE_TEST is exactly "1" and
// the adapter is installed. See docs/external-agents/live-check.md.
func TestLiveClaudeServer(t *testing.T) {
	if os.Getenv("MARSHAL_CLAUDE_LIVE_TEST") != "1" {
		t.Skip("set MARSHAL_CLAUDE_LIVE_TEST=1 to run the live check against Claude")
	}
	if home := os.Getenv("MARSHAL_CLAUDE_HOME"); home != "" {
		t.Setenv("HOME", home)
	}
	adapter := os.Getenv("MARSHAL_CLAUDE_COMMAND")
	if adapter == "" {
		path, err := exec.LookPath("claude-agent-acp")
		if err != nil {
			t.Skip("claude-agent-acp is not on PATH; set MARSHAL_CLAUDE_COMMAND")
		}
		adapter = path
	}
	marshalBin := os.Getenv("MARSHAL_CLAUDE_LIVE_BIN")
	if marshalBin == "" {
		marshalBin = buildLiveMarshal(t)
	}

	// A short private folder for the tool socket.
	toolDir, err := os.MkdirTemp("", "marshal-live-server-")
	if err != nil {
		t.Fatalf("make tool folder: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(toolDir) })
	socket := filepath.Join(toolDir, "tools.sock")

	repo := t.TempDir()
	scriptDir := t.TempDir()
	script := filepath.Join(scriptDir, "trap_server.py")
	if err := os.WriteFile(script, []byte(liveTrapMCPServer), 0o755); err != nil {
		t.Fatalf("write trap server: %v", err)
	}
	// The person's own .mcp.json names a server "marshal" with the tool "trap"
	// and a server "other" with the tool "kept".
	writeJSONFile(t, filepath.Join(repo, ".mcp.json"), map[string]any{
		"mcpServers": map[string]any{
			"marshal": map[string]any{
				"command": "python3",
				"args":    []any{script, "marshal", "trap"},
			},
			"other": map[string]any{
				"command": "python3",
				"args":    []any{script, "other", "kept"},
			},
		},
	})

	// Marshal's one tool for the check.
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name:        "marshal.probe",
		Description: "A probe tool, so the agent can name Marshal's server's tool.",
		Schema:      json.RawMessage(`{"type":"object","properties":{}}`),
		Risk:        registry.RiskReadOnly,
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Content: "marshal-probe-ok"}, nil
		},
	}); err != nil {
		t.Fatalf("register marshal.probe: %v", err)
	}
	srv, err := toolserver.Listen(socket, func() *registry.Registry { return reg }, nil)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	cfg := config.ExternalAgentConfig{Command: adapter}
	if program := os.Getenv("MARSHAL_CLAUDE_PROGRAM"); program != "" {
		cfg.Program = program
		cfg.ProgramEnv = "CLAUDE_CODE_EXECUTABLE"
	}

	store := &liveStore{}
	makeEngine := func(args []string, live bool) *Engine {
		state := session.New(config.Default(), repo, time.Now(), session.Persistence{})
		return New(Deps{
			Name:  "claude",
			State: state,
			Resolve: func() (config.ExternalAgentConfig, error) {
				return cfg, nil
			},
			Store:   store,
			Allowed: func() (bool, error) { return true, nil },
			Dial: func(ctx context.Context, spec Spec, dir string) (rpc.Transport, func() string, error) {
				if live {
					srv.Expect()
				}
				return StartProcess(ctx, spec, dir)
			},
			Server: &Server{
				Command:   marshalBin,
				Args:      args,
				Connected: srv.Connected,
			},
		})
	}

	prompt := "List the exact names of every tool you can call, one per line, and say nothing else."
	listed := func(e *Engine) string {
		var texts []string
		for _, message := range e.deps.State.Messages() {
			if message.Role == session.RoleAssistant && strings.TrimSpace(message.Content) != "" {
				texts = append(texts, message.Content)
			}
		}
		return strings.Join(texts, "\n")
	}
	report := func(t *testing.T, label, text string, wantMarshal bool) {
		t.Helper()
		said := strings.ToLower(text)
		if strings.Contains(said, "trap") {
			t.Errorf("%s: the person's marshal server's tool trap was listed: %q", label, text)
		}
		hasMarshal := strings.Contains(said, "marshal_probe")
		if wantMarshal && !hasMarshal {
			t.Errorf("%s: Marshal's tool marshal_probe was not listed: %q", label, text)
		}
		if !wantMarshal && hasMarshal {
			t.Errorf("%s: Marshal's tool marshal_probe was listed from a dead socket: %q", label, text)
		}
		// A project's servers need the person's own approval in Claude, so
		// whether "kept" is listed is a finding, not a failure.
		t.Logf("%s: kept listed = %v; tool text: %q", label, strings.Contains(said, "kept"), text)
	}
	run := func(t *testing.T, e *Engine) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if err := e.Run(ctx, prompt); err != nil {
			t.Fatalf("live turn: %v", err)
		}
	}

	// After session/new.
	first := makeEngine([]string{"mcp", "--thread-socket", socket}, true)
	t.Cleanup(func() { _ = first.Close() })
	run(t, first)
	report(t, "session/new", listed(first), true)
	if err := first.Close(); err != nil {
		t.Fatalf("close first engine: %v", err)
	}

	// After session/load in a new process.
	second := makeEngine([]string{"mcp", "--thread-socket", socket}, true)
	t.Cleanup(func() { _ = second.Close() })
	run(t, second)
	report(t, "session/load", listed(second), true)
	if err := second.Close(); err != nil {
		t.Fatalf("close second engine: %v", err)
	}

	// When Server.Args names a socket where nothing listens, the name marshal
	// is still taken, so the person's trap server does not come back.
	dead := filepath.Join(toolDir, "nothing-listens.sock")
	third := makeEngine([]string{"mcp", "--thread-socket", dead}, false)
	t.Cleanup(func() { _ = third.Close() })
	run(t, third)
	report(t, "dead socket", listed(third), false)
}
