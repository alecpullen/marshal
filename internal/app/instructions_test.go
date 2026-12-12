package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/agent/swarm"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/routing"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func TestLoadRepoInstructionsPicksFirstPresent(t *testing.T) {
	dir := t.TempDir()
	if _, ok := loadRepoInstructions(dir); ok {
		t.Fatal("expected no instructions in empty dir")
	}
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("# later\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# agents wins\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, ok := loadRepoInstructions(dir)
	if !ok {
		t.Fatal("expected instructions after writing AGENTS.md")
	}
	if got != "# agents wins" {
		t.Fatalf("loadRepoInstructions = %q, want %q", got, "# agents wins")
	}
}

func TestLoadRepoInstructionsFallsBackThroughCandidates(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".cursorrules"), []byte("# cursor\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, ok := loadRepoInstructions(dir)
	if !ok {
		t.Fatal("expected instructions from .cursorrules when only it exists")
	}
	if got != "# cursor" {
		t.Fatalf("loadRepoInstructions = %q, want %q", got, "# cursor")
	}
}

func TestLoadRepoInstructionsSkipsBlankFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("   \n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("# fallback\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, ok := loadRepoInstructions(dir)
	if !ok {
		t.Fatal("expected fallback to CLAUDE.md when AGENTS.md is blank")
	}
	if got != "# fallback" {
		t.Fatalf("loadRepoInstructions = %q, want %q", got, "# fallback")
	}
}

func TestComposeAddendum(t *testing.T) {
	cases := []struct {
		name string
		repo string
		cust string
		want string
	}{
		{name: "both empty", repo: "", cust: "", want: ""},
		{name: "repo only", repo: "repo rules", cust: "", want: "repo rules"},
		{name: "custom only", repo: "", cust: "be strict", want: "be strict"},
		{
			name: "both present",
			repo: "repo rules",
			cust: "be strict",
			want: "## Repository Instructions\n\nrepo rules\n\n## Agent Instructions\n\nbe strict",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := composeAddendum(tc.repo, tc.cust)
			if got != tc.want {
				t.Fatalf("composeAddendum(%q, %q) = %q, want %q", tc.repo, tc.cust, got, tc.want)
			}
		})
	}
}

func TestRoleRunnerLoadsRepoInstructionsFromWorkingDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# repo rules\nuse go test"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Privacy.RemoteProvidersAllowed = true
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test", ToolCalling: true},
	}
	cfg.Models.Default = "ollama/fast"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/fast": {ToolCalling: "native"},
	}
	resolver := newRoutedProviderResolver(cfg, "")
	reg := registry.New()
	_ = reg.Register(registry.Tool{Name: "file.read", Risk: registry.RiskReadOnly})
	pol := policy.NewEngine(&cfg, nil)
	spec := roleRunnerSpec{
		cfg:         cfg,
		resolver:    resolver,
		reg:         reg,
		readOnlyReg: registry.ReadOnlyView(reg),
		pol:         pol,
		state:       session.New(cfg, dir, time.Now(), session.Persistence{}),
	}
	runner, err := spec.newRunner(agent.RoleImplementer, swarm.ScopeReadOnly)
	if err != nil {
		t.Fatalf("newRunner: %v", err)
	}
	if !strings.Contains(runner.SystemPromptAddendum, "# repo rules") {
		t.Fatalf("SystemPromptAddendum = %q, want it to contain repo instructions", runner.SystemPromptAddendum)
	}
	if !strings.Contains(runner.SystemPromptAddendum, "use go test") {
		t.Fatalf("SystemPromptAddendum = %q, want it to contain the file body", runner.SystemPromptAddendum)
	}
}

func TestMainRunnerLoadsRepoInstructionsFromWorkingDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# repo rules\nuse go test"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := nativeToolAgentConfig("test-provider")
	state := session.New(cfg, dir, time.Now(), session.Persistence{})
	runner, _, _, _, _, _, _, _, _, _, _, _, err := buildAgentRunner(context.Background(), cfg, state, nil, 0, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("buildAgentRunner: %v", err)
	}
	if !strings.Contains(runner.SystemPromptAddendum, "# repo rules") {
		t.Fatalf("SystemPromptAddendum = %q, want repo instructions", runner.SystemPromptAddendum)
	}
	if !strings.Contains(runner.SystemPromptAddendum, "use go test") {
		t.Fatalf("SystemPromptAddendum = %q, want file body", runner.SystemPromptAddendum)
	}
}

// Custom agents are reached by name through agent.run, not bound to a role,
// so their addendum composes with the repository instructions at the subagent
// factory — the call site that still carries one.
func TestSubagentFactoryComposesRepoInstructionsWithCustomAgent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# repo rules"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Privacy.RemoteProvidersAllowed = true
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test", ToolCalling: true},
	}
	cfg.Models.Default = "ollama/gpt-4o-mini"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/gpt-4o-mini": {ToolCalling: "native"},
	}
	cfg.CustomAgents = map[string]routing.CustomAgent{
		"strict": {Name: "strict", Model: "ollama/gpt-4o-mini", SystemPrompt: "be strict"},
	}
	reg := registry.New()
	_ = reg.Register(registry.Tool{Name: "file.read", Risk: registry.RiskReadOnly})
	pol := policy.NewEngine(&cfg, nil)
	router := routing.NewStaticRouter(cfg.RoutingConfig())
	parentState := session.New(cfg, dir, time.Now(), session.Persistence{})
	factory, _ := buildSubagentFactory(cfg, parentState, nil, reg, pol, "fallback", router, nil, nil, 1, pricing.ModelPricing{})
	child, _, err := factory(agent.SubagentRequest{Agent: "strict"})
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	if !strings.Contains(child.SystemPromptAddendum, "# repo rules") {
		t.Fatalf("SystemPromptAddendum = %q, want repo instructions present", child.SystemPromptAddendum)
	}
	if !strings.Contains(child.SystemPromptAddendum, "be strict") {
		t.Fatalf("SystemPromptAddendum = %q, want custom agent addendum present", child.SystemPromptAddendum)
	}
	if !strings.Contains(child.SystemPromptAddendum, "## Repository Instructions") {
		t.Fatalf("SystemPromptAddendum = %q, want section header", child.SystemPromptAddendum)
	}
	if !strings.Contains(child.SystemPromptAddendum, "## Agent Instructions") {
		t.Fatalf("SystemPromptAddendum = %q, want agent instructions header", child.SystemPromptAddendum)
	}
}
