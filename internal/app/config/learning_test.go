package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/trust"
)

func TestPreferenceInferenceDefaultsTrue(t *testing.T) {
	if !Default().Learning.PreferenceInference {
		t.Fatal("Default().Learning.PreferenceInference = false, want true")
	}
}

func TestLearningConfigRoundTrip(t *testing.T) {
	home := t.TempDir()
	cfg := Default()
	cfg.Learning.PreferenceInference = false
	if err := SaveUserConfigSection(UserConfigPath(home), cfg, Default()); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	loaded, err := Load(LoadOptions{HomeDir: home, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Learning.PreferenceInference {
		t.Fatal("loaded Learning.PreferenceInference = true, want false")
	}
}

func TestLearningIsStrippedFromAProjectConfig(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(work, ".marshal", "config.toml"), `
[learning]
preference_inference = false
`)
	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !l.ProjectLearningIgnored {
		t.Fatal("ProjectLearningIgnored = false")
	}
	if !l.Merged.Learning.PreferenceInference {
		t.Fatal("project [learning] changed the merged value")
	}
	found := false
	for _, d := range Diagnose(l.Merged, l) {
		if d.Path == "learning" {
			found = true
			if !strings.Contains(d.Message, "[learning]") || !strings.Contains(d.Message, "user config") {
				t.Fatalf("diagnostic = %q", d.Message)
			}
		}
	}
	if !found {
		t.Fatal("no diagnostic for the ignored project [learning] section")
	}
}

func TestLearningSaveOmitsTheDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveUserConfigSection(path, Default(), Default()); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[learning]") {
		t.Fatalf("default config saved a [learning] table:\n%s", data)
	}
}

func TestProjectSaveNeverWritesLearning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".marshal", "config.toml")
	cfg := Default()
	cfg.Learning.PreferenceInference = false
	if err := SaveProjectConfig(path, cfg, Layers{}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[learning]") {
		t.Fatalf("project save wrote [learning]:\n%s", data)
	}
}

func TestProjectSaveClearsAnIgnoredLearningTable(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	projectPath := filepath.Join(work, ".marshal", "config.toml")
	writeFile(t, projectPath, "[learning]\npreference_inference = false\n")
	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveProjectConfig(projectPath, l.Merged, l); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	data, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[learning]") {
		t.Fatalf("project save kept the ignored [learning] table:\n%s", data)
	}
}
