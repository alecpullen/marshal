package extagent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/app/config"
)

// antigravityConfig is an Antigravity entry with a folder of its own.
func antigravityConfig(dir string) config.ExternalAgentConfig {
	return config.ExternalAgentConfig{
		Label:    "Antigravity",
		Command:  "agy",
		Args:     []string{"acp"},
		AskMode:  "default",
		ActMode:  "default",
		Dir:      dir,
		Accounts: nil,
	}
}

// readSettings reads the settings PrepareFolder keeps.
func readSettings(t *testing.T, dir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".gemini", "antigravity-cli", "settings.json"))
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatalf("settings do not decode: %v\n%s", err, data)
	}
	return settings
}

// TestPrepareFolderWritesStrictSettings: the folder exists, only the user can
// open it, and its settings are Marshal's; an unknown key is kept and a saved
// permissions.allow is removed.
func TestPrepareFolderWritesStrictSettings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "main")
	if err := PrepareFolder(antigravityConfig(dir)); err != nil {
		t.Fatalf("PrepareFolder: %v", err)
	}
	for _, d := range []string{dir, filepath.Join(dir, ".gemini"), filepath.Join(dir, ".gemini", "antigravity-cli")} {
		info, err := os.Stat(d)
		if err != nil {
			t.Fatalf("stat %s: %v", d, err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Errorf("%s mode = %o, want 700", d, perm)
		}
	}
	settings := readSettings(t, dir)
	if settings["toolPermission"] != "strict" {
		t.Errorf("toolPermission = %v, want strict", settings["toolPermission"])
	}
	if settings["allowNonWorkspaceAccess"] != false {
		t.Errorf("allowNonWorkspaceAccess = %v, want false", settings["allowNonWorkspaceAccess"])
	}
	if perms, ok := settings["permissions"].(map[string]any); !ok || len(perms) != 0 {
		t.Errorf("permissions = %v, want {}", settings["permissions"])
	}

	// A saved permissions.allow is removed, and an unknown key is kept.
	settingsPath := filepath.Join(dir, ".gemini", "antigravity-cli", "settings.json")
	saved := `{"toolPermission":"yolo","allowNonWorkspaceAccess":true,"permissions":{"allow":["mv"]},"extra":"kept"}`
	if err := os.WriteFile(settingsPath, []byte(saved), 0o600); err != nil {
		t.Fatalf("write saved settings: %v", err)
	}
	if err := PrepareFolder(antigravityConfig(dir)); err != nil {
		t.Fatalf("PrepareFolder over saved settings: %v", err)
	}
	settings = readSettings(t, dir)
	if settings["toolPermission"] != "strict" {
		t.Errorf("toolPermission = %v, want strict", settings["toolPermission"])
	}
	if perms, ok := settings["permissions"].(map[string]any); !ok || len(perms) != 0 {
		t.Errorf("permissions = %v, want {} (allow removed)", settings["permissions"])
	}
	if settings["extra"] != "kept" {
		t.Errorf("unknown key extra = %v, want kept", settings["extra"])
	}

	// A file that is not a JSON object is replaced.
	if err := os.WriteFile(settingsPath, []byte(`["not an object"]`), 0o600); err != nil {
		t.Fatalf("write bad settings: %v", err)
	}
	if err := PrepareFolder(antigravityConfig(dir)); err != nil {
		t.Fatalf("PrepareFolder over a bad file: %v", err)
	}
	settings = readSettings(t, dir)
	if settings["toolPermission"] != "strict" {
		t.Errorf("toolPermission = %v, want strict after replacing a non-object", settings["toolPermission"])
	}
}

// TestPrepareFolderRefusesALink: a symbolic link anywhere from the folder down
// to the settings is refused.
func TestPrepareFolderRefusesALink(t *testing.T) {
	t.Run("the folders", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "main")
		target := t.TempDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, ".gemini")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareFolder(antigravityConfig(dir)); !errors.Is(err, ErrFolder) {
			t.Fatalf("PrepareFolder = %v, want ErrFolder", err)
		}
	})

	t.Run("the settings", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "main")
		cliDir := filepath.Join(dir, ".gemini", "antigravity-cli")
		if err := os.MkdirAll(cliDir, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(cliDir, "settings.json")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareFolder(antigravityConfig(dir)); !errors.Is(err, ErrFolder) {
			t.Fatalf("PrepareFolder = %v, want ErrFolder", err)
		}
	})
}

// TestSignInCommandAddsTheFolder: the agent's sign-in runs with its own
// folder, and an agent with none signs in as the catalog says.
func TestSignInCommandAddsTheFolder(t *testing.T) {
	known, ok := CatalogFor("agy")
	if !ok {
		t.Fatal("the catalog has no agy")
	}
	program, args := SignInCommand(known, antigravityConfig("/accounts/main"))
	if program != "agy" {
		t.Errorf("program = %q, want agy", program)
	}
	want := []string{"acp", "--login", "--gemini-dir", "/accounts/main/.gemini"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args = %v, want %v", args, want)
		}
	}

	claude, ok := CatalogFor("claude-agent-acp")
	if !ok {
		t.Fatal("the catalog has no claude-agent-acp")
	}
	_, args = SignInCommand(claude, config.ExternalAgentConfig{Command: "claude-agent-acp", Program: "claude"})
	if len(args) != 0 {
		t.Errorf("claude sign-in args = %v, want none", args)
	}
}
