package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/agent/swarm"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/imagepayload"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/routing"
	"marshal/internal/sddauthor"
	"marshal/internal/skills"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func visionTestStore(t *testing.T) *imagepayload.Store {
	t.Helper()
	store, err := imagepayload.Open(filepath.Join(t.TempDir(), "images"), config.Default().Images.PayloadConfig())
	if err != nil {
		t.Fatalf("open image store: %v", err)
	}
	return store
}

func visionTestWiring(t *testing.T) *visionWiring {
	t.Helper()
	return &visionWiring{
		images:     visionTestStore(t),
		overrides:  modelcache.NewRegistry(modelcache.CapabilityOverrides{Rejections: map[string]modelcache.Rejection{}}),
		save:       func(modelcache.CapabilityOverrides) error { return nil },
		configHash: func(string) string { return "hash" },
	}
}

// assertCarriesImages is what a request needs for a child's image.view result
// to reach the wire: a source that resolves the ref, and the shared override
// registry a rejection is recorded in.
func assertCarriesImages(t *testing.T, who string, r *agent.Runner, want *visionWiring) {
	t.Helper()
	if r.ImageSource == nil {
		t.Fatalf("%s: ImageSource is nil: an image its image.view stores cannot be encoded, and the request fails with ErrVisionUnsupported", who)
	}
	if r.ImageSource != want.images {
		t.Fatalf("%s: ImageSource is not the conversation's store", who)
	}
	if r.VisionOverrides != want.overrides {
		t.Fatalf("%s: VisionOverrides is not the shared registry", who)
	}
	if r.SaveVisionOverrides == nil {
		t.Fatalf("%s: SaveVisionOverrides is nil: a rejection it learns is not persisted", who)
	}
	if r.ProviderConfigHash == nil {
		t.Fatalf("%s: ProviderConfigHash is nil: its rejection write cannot match the router's read", who)
	}
}

func visionTestConfig() config.Config {
	cfg := config.Default()
	cfg.Privacy.RemoteProvidersAllowed = true
	cfg.Providers = map[string]config.ProviderConfig{
		"local": {Type: "ollama", BaseURL: "http://local/v1"},
	}
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"m": {Name: "m", Provider: "local", Model: "m"},
	}
	return cfg
}

func TestSubagentChildCarriesImageSource(t *testing.T) {
	cfg := visionTestConfig()
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	resolver := newRoutedProviderResolver(cfg, "")
	resolver.vision = visionTestWiring(t)

	factory, _ := buildSubagentFactory(cfg, state, nil, registry.New(), nil, "m", nil, resolver, nil, 0, pricing.ModelPricing{})
	child, _, err := factory(agent.SubagentRequest{})
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	assertCarriesImages(t, "agent.run child", child, resolver.vision)
}

// A construction-only caller passes no resolver; the child is built without
// vision wiring and its ImageSource stays a nil interface, not a nil *Store
// wrapped in a non-nil one (which would panic at the first image).
func TestSubagentChildWithoutResolverHasNilImageSource(t *testing.T) {
	cfg := visionTestConfig()
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	factory, _ := buildSubagentFactory(cfg, state, nil, registry.New(), nil, "m", nil, nil, nil, 0, pricing.ModelPricing{})
	child, _, err := factory(agent.SubagentRequest{})
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	if child.ImageSource != nil {
		t.Fatalf("ImageSource = %#v, want a nil interface", child.ImageSource)
	}
}

func TestVisionWiringWithoutStoreLeavesImageSourceNil(t *testing.T) {
	w := visionTestWiring(t)
	w.images = nil
	r := &agent.Runner{}
	w.apply(r)
	if r.ImageSource != nil {
		t.Fatalf("ImageSource = %#v, want a nil interface when the runtime has no store", r.ImageSource)
	}
	if r.VisionOverrides != w.overrides {
		t.Fatal("VisionOverrides should still be wired without a store")
	}
}

func TestRoleRunnerCarriesImageSource(t *testing.T) {
	cfg := config.Default()
	cfg.Privacy.RemoteProvidersAllowed = true
	cfg.Profile.Default = "p"
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test", ToolCalling: true},
	}
	cfg.AgentProfiles = map[string]routing.AgentProfile{
		"p": {Name: "p", Roles: map[routing.AgentRole]routing.RoleBinding{
			routing.RoleSDDImplementer: {Preset: "ollama/gpt-4o-mini"},
		}},
	}
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"ollama/gpt-4o-mini": {Provider: "ollama", Model: "gpt-4o-mini", LocalOnly: true, ToolCalling: "native"},
	}
	resolver := newRoutedProviderResolver(cfg, "")
	resolver.vision = visionTestWiring(t)
	reg := registry.New()
	_ = reg.Register(registry.Tool{Name: "file.read", Risk: registry.RiskReadOnly})

	// The pipeline builds its spec from a per-run copy of the resolver, so the
	// wiring has to survive the copy as well as the direct swarm path.
	for name, res := range map[string]*routedProviderResolver{
		"swarm role":    resolver,
		"pipeline role": resolver.withRoleOverrides(map[routing.AgentRole]string{routing.RoleSDDImplementer: "ollama/gpt-4o-mini"}),
		"session copy":  resolver.withSessionID("sess"),
	} {
		spec := roleRunnerSpec{
			cfg:         cfg,
			resolver:    res,
			reg:         reg,
			readOnlyReg: registry.ReadOnlyView(reg),
			pol:         policy.NewEngine(&cfg, nil),
			state:       session.New(cfg, t.TempDir(), time.Now(), session.Persistence{}),
		}
		runner, err := spec.newRunner(agent.RoleSDDImplementer, swarm.ScopeFull)
		if err != nil {
			t.Fatalf("%s: newRunner: %v", name, err)
		}
		assertCarriesImages(t, name, runner, resolver.vision)
	}
}

// The production composition root is the only place the wiring is built, so
// this is the check that it is set before any child can be constructed.
func TestBuildAgentRunnerWiresVisionIntoChildren(t *testing.T) {
	ctx := context.Background()
	cfg := nativeToolAgentConfig("test-provider")
	store := visionTestStore(t)
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	runner, _, _, _, _, _, _, _, subagentFactory, _, _, _, err := buildAgentRunnerWithLock(ctx, cfg, state, nil, 0, nil, t.TempDir(), store, nil, nil, nil, nil, nil, "", &swarm.WriteLock{}, nil, nil, nil)
	if err != nil {
		t.Fatalf("buildAgentRunnerWithLock: %v", err)
	}
	if subagentFactory == nil {
		t.Fatal("subagent factory is nil")
	}
	child, _, err := subagentFactory(subagentRequestForSharing(state))
	if err != nil {
		t.Fatalf("subagent factory: %v", err)
	}
	// The tool that produces the image and the source that resolves it must
	// both be present, or the child can produce an image it cannot send.
	if _, ok := child.Registry.Lookup("image.view"); !ok {
		t.Fatal("child registry should expose image.view when the runtime has a store")
	}
	if child.ImageSource == nil {
		t.Fatal("production child has a nil ImageSource")
	}
	if child.ImageSource != runner.ImageSource {
		t.Fatal("child and root runner resolve images from different stores")
	}
	if child.VisionOverrides == nil || child.VisionOverrides != runner.VisionOverrides {
		t.Fatal("child does not share the root runner's vision override registry")
	}
	if child.SaveVisionOverrides == nil || child.ProviderConfigHash == nil {
		t.Fatal("child cannot persist or hash a rejection it learns")
	}
}

// The plan author is built by its own factory and wraps its runner behind a
// ModelRunner interface, so it is reached through the factory rather than a
// shared helper: assert on the runner it actually drives.
func TestPlanAuthorRunnerCarriesImageSource(t *testing.T) {
	cfg := config.Default()
	cfg.Privacy.RemoteProvidersAllowed = true
	cfg.Profile.Default = "p"
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test", ToolCalling: true},
	}
	cfg.AgentProfiles = map[string]routing.AgentProfile{
		"p": {Name: "p", Roles: map[routing.AgentRole]routing.RoleBinding{
			routing.RoleSDDPlanAuthor: {Preset: "ollama/gpt-4o-mini"},
		}},
	}
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"ollama/gpt-4o-mini": {Provider: "ollama", Model: "gpt-4o-mini", LocalOnly: true, ToolCalling: "native"},
	}
	idx := skills.NewIndex()
	idx.Set("marshal-sdd-plan-authoring", skills.Skill{Name: "marshal-sdd-plan-authoring", Description: "d", Body: "b"})
	resolver := newRoutedProviderResolver(cfg, "")
	resolver.vision = visionTestWiring(t)
	dir := t.TempDir()
	state := session.New(cfg, dir, time.Now(), session.Persistence{})

	factory := buildPlanAuthorFactory(cfg, state, registry.New(), policy.NewEngine(&cfg, nil), resolver, nil, 0, idx, nil, nil, resolver.vision.images)
	author, err := factory(sddauthor.Request{RepoRoot: dir, PlanPath: filepath.Join(dir, "docs", "plans", "p.md")})
	if err != nil {
		t.Fatalf("plan author factory: %v", err)
	}
	r, ok := author.Model.(*agent.Runner)
	if !ok {
		t.Fatalf("plan author drives a %T, want *agent.Runner", author.Model)
	}
	assertCarriesImages(t, "plan author", r, resolver.vision)
}
