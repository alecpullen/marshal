package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/agent"
	"marshal/internal/trust"
)

// Ceilings for the fixed prefix of a default native-tools request, set by
// the context-diet Tier 1 work (docs/context-diet/design.md). Lower them as
// later tiers cut more; never raise them without a design note saying why.
//
// Design note — raised for the images feature (docs/vision/design.md).
// image.view adds one model-facing tool with six arguments, and the schemas
// sat at 14.7 KB of the 15 KB ceiling before it: no trimming of the new
// tool's arguments or descriptions brings a six-argument schema under the
// 300 bytes that were left. The tool is the agent's only way to see a
// picture, which is the point of the feature, so the ceiling moves rather
// than the surface. The system-prompt ceiling is unchanged.
//
// Design note — raised for owned subagent workspaces
// (docs/subagent-workspaces/feature-spec.md, plan P3 Task 3).
// agent.integrate and agent.discard let the parent integrate or discard a
// child's owned candidate, and their arguments are the whole reason the
// feature is safe: task_key and expected_head are required and neither
// accepts a free path, branch or owner. Both tools expose that contract and
// their refusal copy, so they cannot be trimmed under the 1.2 KB the surface
// grew by. They are registered only when the conversation has a durable
// workspace service, so a session without one never pays for them. The
// system-prompt ceiling is unchanged.
// Design note — raised for the factory authoring skill
// (docs/factory-manager/plans/2026-12-12-factory-manager-5-author-plan.md).
// The system-prompt ceiling moves; the tool-schema ceiling does not. Every
// built-in skill costs its roster line in the fixed prefix, and the roster is
// the only way a skill is found by name — the index has no hidden or unlisted
// state, so a skill that can be loaded at all is listed. factory-authoring's
// description is the one place that says when to load it, so the line cannot
// be dropped to save the bytes. The prompt had 60 bytes left under the old
// ceiling, which no description that says anything fits inside, so the ceiling
// moves rather than the roster. The description is kept to a length that costs
// the roster 218 bytes: about using-skills', and shorter than the plans
// skills', because this line is paid on every turn of every session that has
// no factory work in it. Lower this ceiling again by the same reasoning as
// soon as a later tier pays for the line.
const (
	maxSystemPromptBytes = 9200
	maxToolSchemaBytes   = 19500
)

// budgetFixtureWorkingDir is the fixed working-directory input used when
// measuring the system prompt budget. The measurement is about prompt
// content, not about how long an incidental temporary path happens to be
// (t.TempDir() varies per run and per machine), so the directory is pinned
// to a stable absolute string instead of the runtime's real one.
const budgetFixtureWorkingDir = "/marshal-budget-fixture"

func TestDefaultPromptBudget(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".marshal", "config.toml"), []byte(`[profile]
default = "p"
[providers.mock]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"
api_key = "k"
[models.presets."mock/m"]
local_only = true
[agent_profiles.p]
implementer = "mock/m"
planner = "mock/m"
repo_scout = "mock/m"
tester = "mock/m"
reviewer = "mock/m"
[lsp]
enabled = false
`), 0644); err != nil {
		t.Fatal(err)
	}
	rt, err := StartRuntime(context.Background(), WithWorkingDir(tmp), WithHomeDir(t.TempDir()), WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}))
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	defer rt.Close(context.Background())
	r := rt.Runner

	sys := agent.BuildSystemPromptWithSystem(agent.SystemPromptOptions{
		Role:         agent.RoleGeneral,
		Tools:        r.Registry.List(),
		Deferred:     r.Registry.ListDeferred(),
		SkillIndex:   r.SkillIndex,
		ActiveSkills: rt.State.ActiveSkills(),
		NativeTools:  true,
		Access:       rt.State.InteractionState(),
		Addendum:     r.SystemPromptAddendum,
		// The fixture measures the prompt's fixed prefix, so the
		// working-directory input is pinned rather than taken from the
		// runtime: the budget excludes incidental temporary-path length,
		// not the working-directory content. The real runtime above still
		// supplies every other input and all existing checks.
		WorkingDir: budgetFixtureWorkingDir,
		Roster:     agent.RenderAgentRoster(rt.State.Config),
		Narration:  r.NarrationPrompt,
	}).Content

	var schemaBytes, modelTools int
	for _, tl := range r.Registry.List() {
		if tl.Deferred || tl.Internal {
			continue
		}
		modelTools++
		b, err := json.Marshal(struct {
			Name        string
			Description string
			Parameters  json.RawMessage
		}{tl.Name, tl.Description, tl.Schema})
		if err != nil {
			t.Fatalf("marshal %s: %v", tl.Name, err)
		}
		schemaBytes += len(b)
		if tl.Name == "memory.write" || (strings.HasPrefix(tl.Name, "config.") && tl.Name != "config.read") {
			t.Errorf("removed tool %s is registered", tl.Name)
		}
	}
	t.Logf("system prompt %d bytes (ceiling %d), tool schemas %d bytes (ceiling %d) across %d model-facing tools", len(sys), maxSystemPromptBytes, schemaBytes, maxToolSchemaBytes, modelTools)

	if len(sys) > maxSystemPromptBytes {
		t.Errorf("system prompt is %d bytes, over the %d ceiling", len(sys), maxSystemPromptBytes)
	}
	if schemaBytes > maxToolSchemaBytes {
		t.Errorf("tool schemas are %d bytes, over the %d ceiling", schemaBytes, maxToolSchemaBytes)
	}
	for _, banned := range []string{".docs-archive", "dispatch a reviewer subagent", "config.agent.set", "Skill suggestions for this request", "file.write_patch format", "scratchpad.write", "recall_history", "diagnostics.check", "symbols.find"} {
		if strings.Contains(sys, banned) {
			t.Errorf("system prompt contains removed text %q", banned)
		}
	}
}

// TestBudgetFixtureWorkingDirIsStable pins the budget fixture's
// working-directory input: the prompt must contain that exact string, and
// pointing the builder at a different directory must change the result.
// Together these show the fixture still measures a real path rather than
// stripping or normalizing the working-directory content out of the prompt.
func TestBudgetFixtureWorkingDirIsStable(t *testing.T) {
	sys := agent.BuildSystemPromptWithSystem(agent.SystemPromptOptions{
		Role:       agent.RoleGeneral,
		WorkingDir: budgetFixtureWorkingDir,
	}).Content

	if !strings.Contains(sys, budgetFixtureWorkingDir) {
		t.Fatalf("system prompt does not contain the fixture working directory %q", budgetFixtureWorkingDir)
	}

	other := t.TempDir()
	otherSys := agent.BuildSystemPromptWithSystem(agent.SystemPromptOptions{
		Role:       agent.RoleGeneral,
		WorkingDir: other,
	}).Content

	if otherSys == sys {
		t.Fatalf("system prompt unchanged when the working directory changed from %q to %q", budgetFixtureWorkingDir, other)
	}
	if strings.Contains(otherSys, budgetFixtureWorkingDir) {
		t.Fatalf("prompt built with %q still contains the fixture working directory %q", other, budgetFixtureWorkingDir)
	}
	if !strings.Contains(otherSys, other) {
		t.Fatalf("prompt built with %q does not contain it", other)
	}
}
