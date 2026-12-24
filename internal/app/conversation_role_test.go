package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/llm/routing"
	"marshal/internal/trust"
)

// writeRoleConfig writes a minimal user config with a local provider and a
// default model, enough for a runtime to build a runner.
func writeRoleConfig(t *testing.T, home string) {
	t.Helper()
	writeRoleConfigExtra(t, home, "")
}

// writeRoleConfigExtra writes writeRoleConfig plus an extra TOML section.
func writeRoleConfigExtra(t *testing.T, home, extra string) {
	t.Helper()
	path := config.UserConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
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
` + extra
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func startRoleRuntime(t *testing.T, opts ...Option) *Runtime {
	t.Helper()
	return startRoleRuntimeExtra(t, "", opts...)
}

func startRoleRuntimeExtra(t *testing.T, extra string, opts ...Option) *Runtime {
	t.Helper()
	dir := t.TempDir()
	home := t.TempDir()
	writeRoleConfigExtra(t, home, extra)
	base := []Option{
		WithWorkingDir(dir),
		WithHomeDir(home),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
	}
	rt, err := StartRuntime(context.Background(), append(base, opts...)...)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	return rt
}

func changedConfig(t *testing.T, rt *Runtime) config.Config {
	t.Helper()
	cfg := rt.Config
	cfg.Agent.MaxToolIterations++
	return cfg
}

func TestCoordinatorKeepsItsToolsAfterAReload(t *testing.T) {
	rt := startRoleRuntime(t, WithCoordinatorRole())
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); ok {
		t.Fatal("startup: coordinator registry offers shell.run")
	}
	if _, ok := rt.ToolRegistry.Lookup("file.write"); ok {
		t.Fatal("startup: coordinator registry offers file.write")
	}
	promptBefore := rt.Runner.SystemPromptAddendum
	if rt.Runner.Role != CoordinatorRole {
		t.Fatalf("startup: runner role = %q, want %q", rt.Runner.Role, CoordinatorRole)
	}

	if err := rt.ConfigReloader(changedConfig(t, rt)); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); ok {
		t.Fatal("after reload: runtime registry offers shell.run")
	}
	if _, ok := rt.ToolRegistry.Lookup("file.write"); ok {
		t.Fatal("after reload: runtime registry offers file.write")
	}
	if _, ok := rt.Runner.Registry.Lookup("shell.run"); ok {
		t.Fatal("after reload: live runner registry offers shell.run")
	}
	if _, ok := rt.Runner.Registry.Lookup("file.write"); ok {
		t.Fatal("after reload: live runner registry offers file.write")
	}
	if rt.Runner.Role != CoordinatorRole {
		t.Fatalf("after reload: runner role = %q, want %q", rt.Runner.Role, CoordinatorRole)
	}
	if rt.Runner.SystemPromptAddendum != promptBefore {
		t.Fatal("after reload: runner prompt changed")
	}
}

func TestCoordinatorKeepsItsToolsInANewSession(t *testing.T) {
	rt := startRoleRuntime(t, WithCoordinatorRole())
	if _, err := rt.NewSession(""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); ok {
		t.Fatal("after new session: runtime registry offers shell.run")
	}
	if _, ok := rt.ToolRegistry.Lookup("file.write"); ok {
		t.Fatal("after new session: runtime registry offers file.write")
	}
	if rt.Runner == nil {
		t.Fatal("after new session: runner is nil")
	}
	if _, ok := rt.Runner.Registry.Lookup("shell.run"); ok {
		t.Fatal("after new session: runner registry offers shell.run")
	}
	if rt.Runner.Role != CoordinatorRole {
		t.Fatalf("after new session: runner role = %q, want %q", rt.Runner.Role, CoordinatorRole)
	}
}

func TestThreadKeepsItsSlotAfterReloadAndNewSession(t *testing.T) {
	rt := startRoleRuntime(t, WithThreadRole())
	if got := rt.State.TurnRole(); got != routing.RoleThread {
		t.Fatalf("startup turn role = %q, want thread", got)
	}
	if err := rt.ConfigReloader(changedConfig(t, rt)); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := rt.State.TurnRole(); got != routing.RoleThread {
		t.Fatalf("after reload turn role = %q, want thread", got)
	}
	if _, err := rt.NewSession(""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if got := rt.State.TurnRole(); got != routing.RoleThread {
		t.Fatalf("after new session turn role = %q, want thread", got)
	}
}

func TestProjectSessionIsNotLimited(t *testing.T) {
	rt := startRoleRuntime(t)
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); !ok {
		t.Fatal("startup: project session lacks shell.run")
	}
	if err := rt.ConfigReloader(changedConfig(t, rt)); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); !ok {
		t.Fatal("after reload: project session lacks shell.run")
	}
}
