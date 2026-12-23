package acp

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/agent"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/trust"
)

// writeACPRoleConfig writes the minimal user config a runtime needs to build a
// runner: one local provider and a default model.
func writeACPRoleConfig(t *testing.T, home string) {
	t.Helper()
	path := config.UserConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	body := `[providers.mock]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"
api_key = "mock-key"
tool_calling = true

[models]
default = "mock/mock-model"

[models.overrides."mock/mock-model"]
tool_calling = "native"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// TestListenWithViewersAppliesTheThreadRole pins the socket-served child path:
// the run configuration a listener with a viewer socket builds composes each
// runtime with the role flags it was given, so --thread reaches the runtime the
// bridge's default transport starts.
func TestListenWithViewersAppliesTheThreadRole(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	home := t.TempDir()
	writeACPRoleConfig(t, home)
	work := t.TempDir()
	store := trust.NewStore(t.TempDir())
	hosts := app.NewHosts()
	t.Cleanup(func() { _ = hosts.Close(context.Background()) })

	cfg := listenWithViewersConfig(context.Background(), log, home, store, hosts, nil, ListenOptions{Thread: true})
	rt, err := cfg.startRuntime(context.Background(), app.WithHomeDir(home), app.WithWorkingDir(work))
	if err != nil {
		t.Fatalf("startRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	if rt.Runner.Role != agent.RoleThread {
		t.Fatalf("runner role = %q, want %q", rt.Runner.Role, agent.RoleThread)
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); ok {
		t.Fatal("thread runtime offers shell.run")
	}
	if _, ok := rt.ToolRegistry.Lookup("file.write"); ok {
		t.Fatal("thread runtime offers file.write")
	}
}

// TestListenWithViewersAppliesTheCoordinatorRole is the same pin for the
// pre-existing coordinator flag, which the same closure had dropped.
func TestListenWithViewersAppliesTheCoordinatorRole(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	home := t.TempDir()
	writeACPRoleConfig(t, home)
	work := t.TempDir()
	store := trust.NewStore(t.TempDir())
	hosts := app.NewHosts()
	t.Cleanup(func() { _ = hosts.Close(context.Background()) })

	cfg := listenWithViewersConfig(context.Background(), log, home, store, hosts, nil, ListenOptions{Coordinator: true})
	rt, err := cfg.startRuntime(context.Background(), app.WithHomeDir(home), app.WithWorkingDir(work))
	if err != nil {
		t.Fatalf("startRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	if rt.Runner.Role != app.CoordinatorRole {
		t.Fatalf("runner role = %q, want %q", rt.Runner.Role, app.CoordinatorRole)
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); ok {
		t.Fatal("coordinator runtime offers shell.run")
	}
}
