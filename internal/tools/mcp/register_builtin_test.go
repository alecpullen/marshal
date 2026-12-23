package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/tools/registry"
)

// listingCaller is a fake MCP client that advertises the given tool names and
// records nothing else.
type listingCaller struct {
	name  string
	tools []string
}

func (c *listingCaller) Call(_ context.Context, method string, _ any, result any) error {
	if method != "tools/list" {
		return nil
	}
	res, ok := result.(*ListToolsResult)
	if !ok {
		return nil
	}
	for _, name := range c.tools {
		res.Tools = append(res.Tools, MCPTool{
			Name:        name,
			Description: "a tool",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		})
	}
	return nil
}

func (c *listingCaller) ServerName() string { return c.name }
func (c *listingCaller) Close() error       { return nil }

// TestRegisterBuiltinStudioToolsSkipsConfiguredServers pins the late-attach
// guard for a restricted registry: only the built-in Studio client's tools are
// registered, and a user-configured server's tools never enter it. RegisterTools
// still registers every client.
func TestRegisterBuiltinStudioToolsSkipsConfiguredServers(t *testing.T) {
	cfg := config.Default()
	mgr := NewManager(&cfg)
	studio := &listingCaller{name: MarshalStudioServerName, tools: []string{"list_items"}}
	other := &listingCaller{name: "other", tools: []string{"run_shell"}}
	mgr.clients = []caller{studio, other}
	mgr.builtinStudio = map[caller]bool{studio: true}

	reg := registry.New()
	if err := mgr.RegisterBuiltinStudioTools(reg); err != nil {
		t.Fatalf("RegisterBuiltinStudioTools: %v", err)
	}
	if _, ok := reg.Lookup("mcp." + MarshalStudioServerName + ".list_items"); !ok {
		t.Fatal("built-in Studio tool was not registered")
	}
	if _, ok := reg.Lookup("mcp.other.run_shell"); ok {
		t.Fatal("RegisterBuiltinStudioTools registered a configured server's tool")
	}

	all := registry.New()
	if err := mgr.RegisterTools(all); err != nil {
		t.Fatalf("RegisterTools: %v", err)
	}
	if _, ok := all.Lookup("mcp.other.run_shell"); !ok {
		t.Fatal("RegisterTools did not register a configured server's tool")
	}
}

// TestRegisterBuiltinStudioToolsWithNoStudioClient registers nothing when the
// manager holds only configured servers, rather than falling back to all.
func TestRegisterBuiltinStudioToolsWithNoStudioClient(t *testing.T) {
	cfg := config.Default()
	mgr := NewManager(&cfg)
	other := &listingCaller{name: "other", tools: []string{"run_shell"}}
	mgr.clients = []caller{other}

	reg := registry.New()
	if err := mgr.RegisterBuiltinStudioTools(reg); err != nil {
		t.Fatalf("RegisterBuiltinStudioTools: %v", err)
	}
	if got := len(reg.List()); got != 0 {
		t.Fatalf("registered %d tools without a Studio client, want 0", got)
	}
}
