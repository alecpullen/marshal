package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/tools/mcp"
	"marshal/internal/tools/registry"
)

// TestStudioAttachForAThreadSkipsConfiguredServers pins the late-attach guard:
// a thread's registry is its planning view, so a Studio attach after a
// transient enrollment failure may add the Studio's own tools and nothing from
// a user-configured MCP server.
func TestStudioAttachForAThreadSkipsConfiguredServers(t *testing.T) {
	mcp.AllowInsecureHTTP(true)
	t.Cleanup(func() { mcp.AllowInsecureHTTP(false) })

	f := newStudioAttachFixture(t, studioFixtureConnected)
	f.serve(0)
	other := httptest.NewServer(http.HandlerFunc(f.handleMCP))
	t.Cleanup(other.Close)

	cfg := config.Default()
	cfg.MCP.Servers = map[string]config.MCPServerConfig{
		"other": {URL: other.URL, Type: "http", Trust: "unrestricted"},
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := mcp.NewManager(&cfg, mcp.WithManagerLogger(logger))
	if failures := mgr.Start(context.Background()); len(failures) > 0 {
		t.Fatalf("start configured server: %v", failures)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	projectRoot := t.TempDir()
	cred := newMarshalStudioCredential(f.home, projectRoot, "session-thread-attach", false)
	cred.enroll()
	opts, ok := cred.mcpOptions(studioAttachTestState(t))
	if !ok {
		t.Fatalf("enrollment was not connected; state = %q", cred.status().State)
	}

	rt := &Runtime{conversation: conversationThread}
	reg := registry.New()
	if err := rt.attachStudio(context.Background(), mgr, reg, *opts); err != nil {
		t.Fatalf("attachStudio: %v", err)
	}
	if _, ok := reg.Lookup("mcp." + mcp.MarshalStudioServerName + "." + studioAttachTool); !ok {
		t.Fatal("the Studio tool was not registered for a thread")
	}
	if _, ok := reg.Lookup("mcp.other." + studioAttachTool); ok {
		t.Fatal("a configured server's tool was registered into a thread's registry")
	}
}
