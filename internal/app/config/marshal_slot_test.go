package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMarshalSlotRoundTrips pins that [models] marshal is a flat user-global
// chat slot: it is written by a models save, read back on load, omitted when
// unset, and carried when a provider is renamed.
func TestMarshalSlotRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigModels(path, ModelsConfig{
		Default: "ollama/big",
		Marshal: "anthropic/marshal",
	}, "ollama/embed"); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Models == nil || file.Models.Marshal == nil || *file.Models.Marshal != "anthropic/marshal" {
		t.Fatalf("models.marshal = %v, want anthropic/marshal", file.Models)
	}
	if file.Models.Default == nil || *file.Models.Default != "ollama/big" {
		t.Fatalf("models.default = %v, want ollama/big", file.Models.Default)
	}

	// An unset marshal slot writes nothing for it, so a config written before
	// the slot existed loads exactly as it did.
	unset := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigModels(unset, ModelsConfig{Default: "ollama/big"}, ""); err != nil {
		t.Fatalf("SaveUserConfigModels without a marshal slot: %v", err)
	}
	unsetFile, err := loadFile(unset)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if unsetFile.Models == nil || unsetFile.Models.Marshal != nil {
		t.Fatalf("an empty marshal slot was written: %+v", unsetFile.Models)
	}

	// A rename carries the marshal slot's provider half with the others.
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"old": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models = ModelsConfig{Default: "old/big", Marshal: "old/marshal"}
	if err := RenameProvider(&cfg, "old", "new", nil); err != nil {
		t.Fatalf("RenameProvider: %v", err)
	}
	if cfg.Models.Marshal != "new/marshal" {
		t.Fatalf("models.marshal = %q, want new/marshal", cfg.Models.Marshal)
	}

	// A section save preserves a slot a models save authored.
	section := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigModels(section, ModelsConfig{
		Default: "ollama/big",
		Marshal: "anthropic/marshal",
	}, "ollama/embed"); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	sectionCfg := Default()
	sectionCfg.Providers = map[string]ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	sectionCfg.Models.Default = "ollama/big"
	sectionCfg.Models.Marshal = "anthropic/marshal"
	if err := SaveUserConfigSection(section, sectionCfg); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	sectionFile, err := loadFile(section)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if sectionFile.Models == nil || sectionFile.Models.Marshal == nil || *sectionFile.Models.Marshal != "anthropic/marshal" {
		t.Fatalf("a section save erased the marshal slot: %+v", sectionFile.Models)
	}
}

// TestMarshalSlotIsUserOnly pins that [models] marshal is user-global only,
// exactly as the other slots are: a repository's value is ignored, stays on
// disk where its author put it, and a project save never emits [models].
func TestMarshalSlotIsUserOnly(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"
`)
	writeFile(t, ProjectConfigPath(work), `
[models]
default = "ollama/pinned-by-repo"
marshal = "ollama/marshal-pinned"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	if l.Merged.Models.Default != "" || l.Merged.Models.Marshal != "" {
		t.Fatalf("project slots were applied: default=%q marshal=%q",
			l.Merged.Models.Default, l.Merged.Models.Marshal)
	}
	if !l.ProjectModelsIgnored {
		t.Fatal("ProjectModelsIgnored should report the ignored slot values")
	}
	found := false
	for _, d := range Diagnose(l.Merged, l) {
		if d.Path == "models" && d.Severity == SeverityWarning {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a warning diagnostic at models, got %v", Diagnose(l.Merged, l))
	}

	// The ignored value stays on disk: a merely-ignored key is not deleted.
	projectFile, err := loadFile(ProjectConfigPath(work))
	if err != nil {
		t.Fatalf("loadFile project: %v", err)
	}
	if projectFile.Models == nil || projectFile.Models.Marshal == nil || *projectFile.Models.Marshal != "ollama/marshal-pinned" {
		t.Fatalf("the project's marshal slot should stay on disk: %+v", projectFile.Models)
	}

	// A project save never carries [models], the marshal slot included.
	projectPath := filepath.Join(t.TempDir(), ".marshal", "config.toml")
	cfg := Default()
	cfg.Models = ModelsConfig{Default: "ollama/big", Marshal: "ollama/marshal"}
	if err := SaveProjectConfig(projectPath, cfg, Layers{}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	data, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read project config: %v", err)
	}
	if strings.Contains(string(data), "[models") {
		t.Fatalf("a project save must not emit [models]:\n%s", data)
	}
}
