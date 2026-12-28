package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"marshal/internal/trust"
)

func writeConfigFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func loadTrusted(t *testing.T, home, work string) (Config, Layers) {
	t.Helper()
	layers, err := LoadLayers(LoadOptions{
		HomeDir:       home,
		WorkingDir:    work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	return layers.Merged, layers
}

func findHookLayer(layers []HookLayer, source string) *HookLayer {
	for i := range layers {
		if layers[i].Source == source {
			return &layers[i]
		}
	}
	return nil
}

func TestHookLegacyProjection(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := ProjectConfigPath(work)
	writeConfigFile(t, path, `
[[hooks.entries]]
id = "fmt"
name = "Format"
event = "pre_tool_use"
matcher = "file.edit"
command = "echo formatted"

[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo legacy"
timeout_ms = 2500

[[hooks.entries]]
id = "post"
event = "post_tool_use"
command = "echo post"
`)

	cfg, layers := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 1 {
		t.Fatalf("flattened entries = %+v, want only the anonymous legacy row", cfg.Hooks.Entries)
	}
	got := cfg.Hooks.Entries[0]
	if got.Event != "pre_tool_use" || got.Matcher != "shell.run" || got.Command != "echo legacy" || got.TimeoutMS != 2500 {
		t.Fatalf("flattened entry = %+v", got)
	}
	project := findHookLayer(cfg.Hooks.Layers, "project")
	if project == nil || len(project.Entries) != 3 {
		t.Fatalf("project layer = %+v, want all three rows retained", project)
	}

	// Saving the project must keep the identified row in the file's layer and
	// still keep it out of the flattened runner projection on reload.
	if err := SaveProjectConfig(path, cfg, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "fmt") || !strings.Contains(string(raw), "echo formatted") {
		t.Fatalf("saved project config lost the identified row:\n%s", raw)
	}
	reloaded, _ := loadTrusted(t, home, work)
	if len(reloaded.Hooks.Entries) != 1 || reloaded.Hooks.Entries[0].Command != "echo legacy" {
		t.Fatalf("reloaded flattened entries = %+v, want only the anonymous legacy row", reloaded.Hooks.Entries)
	}
	reloadedLayer := findHookLayer(reloaded.Hooks.Layers, "project")
	if reloadedLayer == nil || len(reloadedLayer.Entries) != 3 {
		t.Fatalf("reloaded project layer = %+v, want three rows", reloadedLayer)
	}
}

func TestHookLayers(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeConfigFile(t, UserConfigPath(home), `
[hooks]
fail_closed = false
`)
	writeConfigFile(t, ProjectConfigPath(work), `
[hooks]
fail_closed = true
`)

	cfg, layers := loadTrusted(t, home, work)
	if !cfg.Hooks.FailClosed {
		t.Fatal("merged FailClosed = false, want project's true")
	}
	if len(cfg.Hooks.Layers) != 2 {
		t.Fatalf("layers = %+v, want global and project", cfg.Hooks.Layers)
	}
	global := findHookLayer(cfg.Hooks.Layers, "global")
	project := findHookLayer(cfg.Hooks.Layers, "project")
	if global == nil || global.FailClosed == nil || *global.FailClosed {
		t.Fatalf("global layer must keep explicit false: %+v", global)
	}
	if project == nil || project.FailClosed == nil || !*project.FailClosed {
		t.Fatalf("project layer must keep true: %+v", project)
	}
	// The user snapshot carries only the user layer.
	user := findHookLayer(layers.User.Hooks.Layers, "global")
	if user == nil || user.FailClosed == nil || *user.FailClosed {
		t.Fatalf("user snapshot global layer = %+v", user)
	}
	if len(layers.User.Hooks.Layers) != 1 {
		t.Fatalf("user snapshot layers = %+v, want only global", layers.User.Hooks.Layers)
	}
}

func TestHookSaveRoundTrip(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	userPath := UserConfigPath(home)
	projectPath := ProjectConfigPath(work)
	writeConfigFile(t, userPath, `
[providers.ollama]
base_url = "http://localhost:11434/v1"

[providers.ollama.headers]
X-Test = "keep"

[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo global"
timeout_ms = 1500
`)
	writeConfigFile(t, projectPath, `
[[hooks.entries]]
event = "turn_end"
command = "echo project"
`)

	cfg, layers := loadTrusted(t, home, work)
	if err := SaveProjectConfig(projectPath, cfg, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	if err := SaveUserConfigSection(userPath, cfg); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}

	// Providers and their unrelated headers survive the user save.
	reloaded, _ := loadTrusted(t, home, work)
	if p, ok := reloaded.Providers["ollama"]; !ok || p.BaseURL != "http://localhost:11434/v1" || p.Headers["X-Test"] != "keep" {
		t.Fatalf("provider lost across save: %+v", reloaded.Providers["ollama"])
	}

	userLayer := findHookLayer(reloaded.Hooks.Layers, "global")
	projectLayer := findHookLayer(reloaded.Hooks.Layers, "project")
	if userLayer == nil || len(userLayer.Entries) != 1 || userLayer.Entries[0].Command != "echo global" {
		t.Fatalf("global layer = %+v", userLayer)
	}
	if projectLayer == nil || len(projectLayer.Entries) != 1 || projectLayer.Entries[0].Command != "echo project" {
		t.Fatalf("project layer = %+v, want only its own anonymous row", projectLayer)
	}
	// No cross-scope copying on disk: the project file must not carry the
	// user's anonymous row, and vice versa.
	rawProject, _ := os.ReadFile(projectPath)
	if strings.Contains(string(rawProject), "echo global") {
		t.Fatalf("project file copied the user's hook row:\n%s", rawProject)
	}
	rawUser, _ := os.ReadFile(userPath)
	if strings.Contains(string(rawUser), "echo project") {
		t.Fatalf("user file copied the project's hook row:\n%s", rawUser)
	}
}

func TestHookInvalidSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	original := `[providers.ollama]
base_url = "http://localhost:11434/v1"

[[hooks.entries]]
event = "pre_tool_use"
command = "echo keep"
`
	writeConfigFile(t, path, original)

	base := func(entries ...HookDefinition) HookLayer {
		return HookLayer{Source: "global", Entries: entries}
	}
	validEntry := func() HookDefinition {
		return HookDefinition{ID: "check", Event: "pre_tool_use", Command: "echo hi"}
	}

	cases := []struct {
		name  string
		layer HookLayer
	}{
		{
			name: "bad path pattern",
			layer: base(HookDefinition{
				ID: "fmt", Event: "pre_tool_use", Command: "echo hi", Paths: []string{"../outside/*.go"},
			}),
		},
		{
			name: "bad matcher pattern",
			layer: base(HookDefinition{
				ID: "fmt", Event: "pre_tool_use", Command: "echo hi", Matcher: "[",
			}),
		},
		{
			name: "block on post event",
			layer: base(HookDefinition{
				ID: "fmt", Event: "post_tool_use", Command: "echo hi", OnError: "block",
			}),
		},
		{
			name: "invalid data access",
			layer: base(HookDefinition{
				ID: "fmt", Event: "pre_tool_use", Command: "echo hi", DataAccess: "everything",
			}),
		},
		{
			name: "invalid on error enum",
			layer: base(HookDefinition{
				ID: "fmt", Event: "pre_tool_use", Command: "echo hi", OnError: "explode",
			}),
		},
		{
			name:  "duplicate ids",
			layer: base(func() HookDefinition { e := validEntry(); return e }(), func() HookDefinition { e := validEntry(); return e }()),
		},
		{
			name:  "limit zero",
			layer: HookLayer{Source: "global", MaxContinuations: hookIntPtr(0)},
		},
		{
			name:  "limit six",
			layer: HookLayer{Source: "global", MaxContinuations: hookIntPtr(6)},
		},
		{
			name:  "new row without id",
			layer: base(HookDefinition{Name: "New", Event: "pre_tool_use", Command: "echo hi"}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := SaveHooks(path, tc.layer)
			if err == nil {
				t.Fatalf("SaveHooks succeeded, want validation error")
			}
			got, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(got) != original {
				t.Fatalf("invalid save changed the file:\n%s", got)
			}
		})
	}
}

func TestHookSavePreservesAnonymousAndIdRequirement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := SaveHooks(path, HookLayer{
		Source: "project",
		Entries: []HookDefinition{
			{ID: "fmt", Event: "pre_tool_use", Command: "echo fmt"},
		},
	}); err != nil {
		t.Fatalf("SaveHooks: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if file.Hooks == nil || len(file.Hooks.Entries) != 1 {
		t.Fatalf("saved hooks = %+v", file.Hooks)
	}
	layer, ok := captureHookLayer(file, "project", path)
	if !ok || len(layer.Entries) != 1 {
		t.Fatalf("captured layer = %+v", layer)
	}
	if !reflect.DeepEqual(layer.Entries[0].Paths, []string(nil)) {
		t.Fatalf("unexpected paths: %+v", layer.Entries[0].Paths)
	}
	if reasons := ValidateHooks(layer); len(reasons) != 0 {
		t.Fatalf("ValidateHooks(round-tripped layer) = %v", reasons)
	}
}

func TestHookLegacyNoTimeoutSurvivesSave(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := ProjectConfigPath(work)
	writeConfigFile(t, path, `
[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo legacy"
`)
	cfg, layers := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 1 {
		t.Fatalf("initial flattened entries = %+v", cfg.Hooks.Entries)
	}
	// The ACP client seam serializes cfg as JSON, which drops Layers.
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var wire Config
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Hooks.Layers != nil {
		t.Fatalf("wire config kept layers: %+v", wire.Hooks.Layers)
	}
	if err := SaveProjectConfig(path, wire, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "timeout_ms = 0") {
		t.Fatalf("save wrote timeout_ms = 0 for an absent timeout:\n%s", raw)
	}
	reloaded, _ := loadTrusted(t, home, work)
	if len(reloaded.Hooks.Entries) != 1 || reloaded.Hooks.Entries[0].Command != "echo legacy" {
		t.Fatalf("reloaded flattened entries = %+v, want the legacy row", reloaded.Hooks.Entries)
	}
}

func TestHookLegacyZeroTimeoutStillLoads(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := ProjectConfigPath(work)
	// Older Marshal versions wrote timeout_ms = 0 for a default timeout.
	writeConfigFile(t, path, `
[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo old"
timeout_ms = 0
`)
	cfg, layers := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 1 || cfg.Hooks.Entries[0].Command != "echo old" {
		t.Fatalf("flattened entries = %+v, want the legacy row with timeout 0", cfg.Hooks.Entries)
	}
	project := findHookLayer(cfg.Hooks.Layers, "project")
	if project == nil || len(project.Entries) != 1 || project.Entries[0].Invalid != "" {
		t.Fatalf("project layer = %+v, want a valid legacy row", project)
	}
	if err := SaveProjectConfig(path, cfg, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	reloaded, _ := loadTrusted(t, home, work)
	if len(reloaded.Hooks.Entries) != 1 {
		t.Fatalf("reloaded flattened entries = %+v", reloaded.Hooks.Entries)
	}
}

func TestHookSaveOverWirePreservesIdentifiedRows(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := ProjectConfigPath(work)
	writeConfigFile(t, path, `
[[hooks.entries]]
id = "fmt"
event = "pre_tool_use"
command = "echo fmt"

[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo legacy"
`)
	cfg, layers := loadTrusted(t, home, work)
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var wire Config
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if err := SaveProjectConfig(path, wire, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	reloaded, _ := loadTrusted(t, home, work)
	project := findHookLayer(reloaded.Hooks.Layers, "project")
	if project == nil || len(project.Entries) != 2 {
		t.Fatalf("project layer after wire save = %+v, want both rows", project)
	}
	if len(reloaded.Hooks.Entries) != 1 || reloaded.Hooks.Entries[0].Command != "echo legacy" {
		t.Fatalf("flattened entries = %+v", reloaded.Hooks.Entries)
	}
}

func TestHookSaveReconcilesLegacyEdits(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	userPath := UserConfigPath(home)
	projectPath := ProjectConfigPath(work)
	writeConfigFile(t, userPath, `
[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo global"
`)
	cfg, layers := loadTrusted(t, home, work)

	// In-process edit of the flattened projection: the stale captured layer
	// in cfg must not win over the edit.
	cfg.Hooks.Entries = []HookConfig{{Event: "pre_tool_use", Matcher: "shell.run", Command: "echo edited"}}
	if err := SaveProjectConfig(projectPath, cfg, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	reloaded, _ := loadTrusted(t, home, work)
	if len(reloaded.Hooks.Entries) != 1 || reloaded.Hooks.Entries[0].Command != "echo edited" {
		t.Fatalf("flattened entries = %+v, want the edited project row", reloaded.Hooks.Entries)
	}
	rawProject, _ := os.ReadFile(projectPath)
	if strings.Contains(string(rawProject), "echo global") {
		t.Fatalf("project file copied the user's hook row:\n%s", rawProject)
	}

	// Adding a row when the user config already has hooks writes the added
	// row into the project without copying the user's row.
	cfg2, layers2 := loadTrusted(t, home, work)
	cfg2.Hooks.Entries = append(append([]HookConfig{}, cfg2.Hooks.Entries...),
		HookConfig{Event: "turn_end", Command: "echo added"})
	if err := SaveProjectConfig(projectPath, cfg2, layers2); err != nil {
		t.Fatalf("SaveProjectConfig add: %v", err)
	}
	reloaded, _ = loadTrusted(t, home, work)
	rawProject, _ = os.ReadFile(projectPath)
	if !strings.Contains(string(rawProject), "echo added") {
		t.Fatalf("project file missing the added hook:\n%s", rawProject)
	}
	if strings.Contains(string(rawProject), "echo global") {
		t.Fatalf("project file copied the user's hook row:\n%s", rawProject)
	}
	if len(reloaded.Hooks.Entries) != 2 {
		t.Fatalf("flattened entries = %+v, want project rows", reloaded.Hooks.Entries)
	}
}

func TestHookSaveAddKeepsGlobalAndDeleteShadows(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	userPath := UserConfigPath(home)
	projectPath := ProjectConfigPath(work)
	writeConfigFile(t, userPath, `
[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo global"
`)
	cfg, layers := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 1 || cfg.Hooks.Entries[0].Command != "echo global" {
		t.Fatalf("initial entries = %+v", cfg.Hooks.Entries)
	}

	// Adding a project hook must not shadow the user's global hook.
	cfg.Hooks.Entries = append(append([]HookConfig{}, cfg.Hooks.Entries...),
		HookConfig{Event: "turn_end", Command: "echo added"})
	if err := SaveProjectConfig(projectPath, cfg, layers); err != nil {
		t.Fatalf("SaveProjectConfig add: %v", err)
	}
	reloaded, layers2 := loadTrusted(t, home, work)
	if len(reloaded.Hooks.Entries) != 2 ||
		reloaded.Hooks.Entries[0].Command != "echo global" ||
		reloaded.Hooks.Entries[1].Command != "echo added" {
		t.Fatalf("after add flattened entries = %+v, want global then added", reloaded.Hooks.Entries)
	}

	// Deleting the user's hook from the effective list must persist.
	reloaded.Hooks.Entries = reloaded.Hooks.Entries[1:]
	if err := SaveProjectConfig(projectPath, reloaded, layers2); err != nil {
		t.Fatalf("SaveProjectConfig delete: %v", err)
	}
	afterDelete, _ := loadTrusted(t, home, work)
	if len(afterDelete.Hooks.Entries) != 1 || afterDelete.Hooks.Entries[0].Command != "echo added" {
		t.Fatalf("after delete flattened entries = %+v, want only added", afterDelete.Hooks.Entries)
	}

	// Deleting the only effective row must shadow the user's hook with an
	// explicit empty project list instead of being silently dropped.
	writeConfigFile(t, projectPath, "")
	cfg3, layers4 := loadTrusted(t, home, work)
	if len(cfg3.Hooks.Entries) != 1 || cfg3.Hooks.Entries[0].Command != "echo global" {
		t.Fatalf("reset entries = %+v", cfg3.Hooks.Entries)
	}
	cfg3.Hooks.Entries = nil
	if err := SaveProjectConfig(projectPath, cfg3, layers4); err != nil {
		t.Fatalf("SaveProjectConfig delete all: %v", err)
	}
	reloaded3, _ := loadTrusted(t, home, work)
	if len(reloaded3.Hooks.Entries) != 0 {
		t.Fatalf("after deleting all flattened entries = %+v, want none", reloaded3.Hooks.Entries)
	}
}

func TestHookSavePreservesInvalidLegacyRow(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := ProjectConfigPath(work)
	writeConfigFile(t, path, `
[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo odd"
extra = 1
`)
	cfg, layers := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 0 {
		t.Fatalf("invalid legacy row projected: %+v", cfg.Hooks.Entries)
	}
	if err := SaveProjectConfig(path, cfg, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "echo odd") {
		t.Fatalf("unrelated save deleted the invalid legacy row:\n%s", raw)
	}
	reloaded, _ := loadTrusted(t, home, work)
	project := findHookLayer(reloaded.Hooks.Layers, "project")
	if project == nil || len(project.Entries) != 1 || project.Entries[0].Command != "echo odd" {
		t.Fatalf("project layer after save = %+v, want the row retained", project)
	}
	if project.Entries[0].Invalid == "" {
		t.Fatalf("invalid legacy row became valid after save: %+v", project.Entries[0])
	}
	if len(reloaded.Hooks.Entries) != 0 {
		t.Fatalf("invalid legacy row projected after reload: %+v", reloaded.Hooks.Entries)
	}
	rawAfter, _ := os.ReadFile(path)
	if !strings.Contains(string(rawAfter), "extra") {
		t.Fatalf("unknown setting dropped from invalid legacy row:\n%s", rawAfter)
	}
}

func TestHookSaveReordersLegacyHooks(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := ProjectConfigPath(work)
	writeConfigFile(t, path, `
[[hooks.entries]]
event = "pre_tool_use"
command = "echo a"

[[hooks.entries]]
event = "pre_tool_use"
command = "echo b"
`)
	cfg, layers := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 2 || cfg.Hooks.Entries[0].Command != "echo a" {
		t.Fatalf("initial entries = %+v", cfg.Hooks.Entries)
	}
	cfg.Hooks.Entries[0], cfg.Hooks.Entries[1] = cfg.Hooks.Entries[1], cfg.Hooks.Entries[0]
	if err := SaveProjectConfig(path, cfg, layers); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	reloaded, _ := loadTrusted(t, home, work)
	if len(reloaded.Hooks.Entries) != 2 ||
		reloaded.Hooks.Entries[0].Command != "echo b" ||
		reloaded.Hooks.Entries[1].Command != "echo a" {
		t.Fatalf("after reorder flattened entries = %+v, want b then a", reloaded.Hooks.Entries)
	}
}

func TestHookSaveUserValuePreservesInvalidLegacyRow(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := UserConfigPath(home)
	writeConfigFile(t, path, `
[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo odd"
extra = 1
`)
	if err := SaveUserConfigValue(path, "skills.autoload", []string{"foo"}); err != nil {
		t.Fatalf("SaveUserConfigValue: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "extra") {
		t.Fatalf("unknown setting dropped from invalid legacy row:\n%s", raw)
	}
	cfg, layers := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 0 {
		t.Fatalf("invalid legacy row projected after user save: %+v", cfg.Hooks.Entries)
	}
	user := findHookLayer(layers.User.Hooks.Layers, "global")
	if user == nil || len(user.Entries) != 1 || user.Entries[0].Invalid == "" {
		t.Fatalf("global layer after SaveUserConfigValue = %+v, want row retained invalid", user)
	}
}

func TestHookHoistPreservesInvalidLegacyRow(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	userPath := UserConfigPath(home)
	projectPath := ProjectConfigPath(work)
	writeConfigFile(t, userPath, `
[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo user"
extra = 1
`)
	writeConfigFile(t, projectPath, `
[providers.ollama]
base_url = "http://localhost:11434"

[[hooks.entries]]
event = "pre_tool_use"
matcher = "shell.run"
command = "echo odd"
extra = 1
`)
	cfg, _ := loadTrusted(t, home, work)
	if len(cfg.Hooks.Entries) != 0 {
		t.Fatalf("invalid legacy rows projected: %+v", cfg.Hooks.Entries)
	}
	for _, p := range []string{userPath, projectPath} {
		raw, _ := os.ReadFile(p)
		if !strings.Contains(string(raw), "extra") {
			t.Fatalf("hoist dropped unknown setting from %s:\n%s", p, raw)
		}
	}
	reloaded, _ := loadTrusted(t, home, work)
	if len(reloaded.Hooks.Entries) != 0 {
		t.Fatalf("invalid legacy row projected after hoist and reload: %+v", reloaded.Hooks.Entries)
	}
	project := findHookLayer(reloaded.Hooks.Layers, "project")
	if project == nil || len(project.Entries) != 1 || project.Entries[0].Invalid == "" {
		t.Fatalf("project layer after hoist = %+v, want row retained invalid", project)
	}
}
