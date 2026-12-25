package extagent_test

import (
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
)

func seenModel() []acpwire.AgentOption {
	return []acpwire.AgentOption{
		{
			ID: "model", Category: "model", Name: "Model", Current: "opus",
			Values: []acpwire.AgentOptionValue{
				{Value: "opus", Name: "Opus"},
				{Value: "sonnet", Name: "Sonnet"},
			},
		},
	}
}

// TestSeenOptionsRoundTrip: options are remembered without current values, a
// changed command or args hides them, and removing the entry forgets them.
func TestSeenOptionsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-options.json")
	store := extagent.NewSeenOptions(path)

	if err := store.Set("claude", "claude", []string{"--acp"}, seenModel()); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got := store.Get("claude", "claude", []string{"--acp"})
	if len(got) != 1 || got[0].ID != "model" || got[0].Name != "Model" {
		t.Fatalf("Get = %+v, want the model", got)
	}
	if got[0].Current != "" {
		t.Errorf("a remembered option kept its current value %q", got[0].Current)
	}
	if len(got[0].Values) != 2 || got[0].Values[0].Description != "" {
		t.Errorf("remembered values = %+v", got[0].Values)
	}

	if got := store.Get("claude", "other-command", []string{"--acp"}); len(got) != 0 {
		t.Errorf("a changed command still answered %+v", got)
	}
	if got := store.Get("claude", "claude", []string{"--acp", "--extra"}); len(got) != 0 {
		t.Errorf("changed args still answered %+v", got)
	}
	if got := store.Get("claude", "claude", []string{"--acp"}); len(got) == 0 {
		t.Errorf("the entry is gone after a mismatched read")
	}

	if err := store.Remove("claude"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got := store.Get("claude", "claude", []string{"--acp"}); len(got) != 0 {
		t.Errorf("a removed entry still answered %+v", got)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("the file mode = %o, want 600", perm)
	}
}

// TestAccountTakesTheAgentsOptionsAtFirst: an account with no remembered
// options of its own is answered the agent's own, and once it has offered its
// own, those win.
func TestAccountTakesTheAgentsOptionsAtFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-options.json")
	store := extagent.NewSeenOptions(path)

	if err := store.Set("claude", "claude", []string{"--acp"}, seenModel()); err != nil {
		t.Fatalf("Set(claude): %v", err)
	}
	got := store.Get("claude@sam", "claude", []string{"--acp"})
	if len(got) != 1 || got[0].ID != "model" {
		t.Fatalf("Get(claude@sam) = %+v, want the agent's own options", got)
	}

	own := []acpwire.AgentOption{{
		ID: "effort", Category: "thought_level", Name: "Effort",
		Values: []acpwire.AgentOptionValue{{Value: "high", Name: "High"}},
	}}
	if err := store.Set("claude@sam", "claude", []string{"--acp"}, own); err != nil {
		t.Fatalf("Set(claude@sam): %v", err)
	}
	got = store.Get("claude@sam", "claude", []string{"--acp"})
	if len(got) != 1 || got[0].ID != "effort" {
		t.Fatalf("Get(claude@sam) after its own = %+v, want the account's options", got)
	}
	if got := store.Get("claude", "claude", []string{"--acp"}); len(got) != 1 || got[0].ID != "model" {
		t.Fatalf("the agent's own options changed: %+v", got)
	}
}

// TestADamagedSeenFileAnswersNoneAndIsReplaced: a file that cannot be parsed
// is an empty store, and the next write replaces it.
func TestADamagedSeenFileAnswersNoneAndIsReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-options.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store := extagent.NewSeenOptions(path)
	if got := store.Get("claude", "claude", nil); len(got) != 0 {
		t.Fatalf("a damaged file answered %+v, want none", got)
	}
	if err := store.Set("claude", "claude", nil, seenModel()); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if got := store.Get("claude", "claude", nil); len(got) != 1 {
		t.Fatalf("the store was not replaced by the next write: %+v", got)
	}
}

// TestAProbeReportsTheAgentsOptions: a test of an agent reports the options it
// offered, without current values.
func TestAProbeReportsTheAgentsOptions(t *testing.T) {
	agent := &extagenttest.Agent{
		Options: []extagenttest.Option{
			{
				ID: "model", Category: "model", Name: "Model", Current: "opus",
				Values: []extagenttest.OptionValue{
					{Value: "opus", Name: "Opus", Description: "Most capable"},
					{Value: "sonnet", Name: "Sonnet"},
				},
			},
		},
	}
	result, _ := probeWith(t, "scripted", probeConfig(), nil, agent)
	if len(result.Options) != 1 || result.Options[0].ID != "model" {
		t.Fatalf("probe options = %+v, want the model", result.Options)
	}
	if result.Options[0].Current != "" {
		t.Errorf("the probe reported a current value %q", result.Options[0].Current)
	}
	if len(result.Options[0].Values) != 2 || result.Options[0].Values[0].Description != "Most capable" {
		t.Errorf("probe values = %+v", result.Options[0].Values)
	}
}
