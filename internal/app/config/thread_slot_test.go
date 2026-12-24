package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestThreadSlotRoundTripsThroughTheConfig pins that [models] thread is a flat
// user-global chat slot: it is written by a models save, read back on load,
// omitted when unset, cleared by an empty save, preserved by a section save,
// and carried when a provider is renamed.
func TestThreadSlotRoundTripsThroughTheConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigModels(path, ModelsConfig{
		Default: "ollama/big",
		Marshal: "anthropic/marshal",
		Thread:  "anthropic/thread",
	}, "ollama/embed"); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Models == nil || file.Models.Thread == nil || *file.Models.Thread != "anthropic/thread" {
		t.Fatalf("models.thread = %v, want anthropic/thread", file.Models)
	}
	if file.Models.Marshal == nil || *file.Models.Marshal != "anthropic/marshal" {
		t.Fatalf("models.marshal = %v, want anthropic/marshal", file.Models)
	}
	if file.Models.Default == nil || *file.Models.Default != "ollama/big" {
		t.Fatalf("models.default = %v, want ollama/big", file.Models)
	}

	// An unset thread slot writes nothing for it, so a config written before
	// the slot existed loads exactly as it did.
	unset := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigModels(unset, ModelsConfig{Default: "ollama/big"}, ""); err != nil {
		t.Fatalf("SaveUserConfigModels without a thread slot: %v", err)
	}
	unsetFile, err := loadFile(unset)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if unsetFile.Models == nil || unsetFile.Models.Thread != nil {
		t.Fatalf("an empty thread slot was written: %+v", unsetFile.Models)
	}

	// Saving an empty string clears a thread slot that was set.
	if err := SaveUserConfigModels(path, ModelsConfig{
		Default: "ollama/big",
		Marshal: "anthropic/marshal",
	}, "ollama/embed"); err != nil {
		t.Fatalf("SaveUserConfigModels clearing the thread slot: %v", err)
	}
	cleared, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile after clear: %v", err)
	}
	if cleared.Models == nil || cleared.Models.Thread != nil {
		t.Fatalf("the thread slot was not cleared: %+v", cleared.Models)
	}
	if cleared.Models.Marshal == nil || *cleared.Models.Marshal != "anthropic/marshal" {
		t.Fatalf("clearing the thread slot changed the marshal slot: %+v", cleared.Models)
	}

	// A rename carries the thread slot's provider half with the others.
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"old": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models = ModelsConfig{Default: "old/big", Marshal: "old/marshal", Thread: "old/thread"}
	if err := RenameProvider(&cfg, "old", "new", nil); err != nil {
		t.Fatalf("RenameProvider: %v", err)
	}
	if cfg.Models.Thread != "new/thread" {
		t.Fatalf("models.thread = %q, want new/thread", cfg.Models.Thread)
	}

	// A section save preserves a slot a models save authored.
	section := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigModels(section, ModelsConfig{
		Default: "ollama/big",
		Marshal: "anthropic/marshal",
		Thread:  "anthropic/thread",
	}, "ollama/embed"); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	sectionCfg := Default()
	sectionCfg.Providers = map[string]ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	sectionCfg.Models.Default = "ollama/big"
	sectionCfg.Models.Marshal = "anthropic/marshal"
	sectionCfg.Models.Thread = "anthropic/thread"
	if err := SaveUserConfigSection(section, sectionCfg); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	sectionFile, err := loadFile(section)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if sectionFile.Models == nil || sectionFile.Models.Thread == nil || *sectionFile.Models.Thread != "anthropic/thread" {
		t.Fatalf("a section save erased the thread slot: %+v", sectionFile.Models)
	}
}

// TestAProjectCannotSetTheThreadSlot pins that [models] thread is user-global
// only, exactly as the other slots are: a repository's value is ignored, stays
// on disk where its author put it, and a project save never emits [models].
func TestAProjectCannotSetTheThreadSlot(t *testing.T) {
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
thread = "ollama/thread-pinned"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	if l.Merged.Models.Default != "" || l.Merged.Models.Marshal != "" || l.Merged.Models.Thread != "" {
		t.Fatalf("project slots were applied: default=%q marshal=%q thread=%q",
			l.Merged.Models.Default, l.Merged.Models.Marshal, l.Merged.Models.Thread)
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
	if projectFile.Models == nil || projectFile.Models.Thread == nil || *projectFile.Models.Thread != "ollama/thread-pinned" {
		t.Fatalf("the project's thread slot should stay on disk: %+v", projectFile.Models)
	}

	// A project save never carries [models], the thread slot included.
	projectPath := filepath.Join(t.TempDir(), ".marshal", "config.toml")
	cfg := Default()
	cfg.Models = ModelsConfig{Default: "ollama/big", Marshal: "ollama/marshal", Thread: "ollama/thread"}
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
