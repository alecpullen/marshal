package extagent

import (
	"errors"
	"path/filepath"
	"testing"

	"marshal/internal/app/config"
)

// knownByID finds a catalog entry, failing the test when it is absent.
func knownByID(t *testing.T, id string) Known {
	t.Helper()
	for _, k := range Catalog() {
		if k.ID == id {
			return k
		}
	}
	t.Fatalf("the catalog has no %q", id)
	return Known{}
}

// An entry is only offered when it is an agent the user could configure: its
// name is accepted and its command, program and program_env are well formed.
func TestTheCatalogNamesAreValid(t *testing.T) {
	for _, k := range Catalog() {
		cfg := config.Default()
		entry := config.ExternalAgentConfig{
			Label:      k.Title,
			Command:    k.Command,
			Args:       k.Args,
			Program:    k.Program,
			ProgramEnv: k.ProgramEnv,
			AskMode:    k.AskMode,
			ActMode:    k.ActMode,
		}
		if config.ExternalAgentOwnFolder(entry) {
			entry.Dir = filepath.Join(t.TempDir(), config.ExternalAgentMainAccount)
		}
		cfg.ExternalAgents = map[string]config.ExternalAgentConfig{k.ID: entry}
		if _, err := cfg.ExternalAgent(k.ID); err != nil {
			t.Errorf("catalog entry %q: %v", k.ID, err)
		}
	}
}

// Claude's adapter runs the user's own claude, found on PATH, and is handed
// its path in CLAUDE_CODE_EXECUTABLE.
func TestClaudeRunsTheUsersOwnProgram(t *testing.T) {
	claude := knownByID(t, "claude")
	if claude.Program != "claude" {
		t.Fatalf("claude Program = %q, want claude", claude.Program)
	}
	if claude.ProgramEnv != "CLAUDE_CODE_EXECUTABLE" {
		t.Fatalf("claude ProgramEnv = %q, want CLAUDE_CODE_EXECUTABLE", claude.ProgramEnv)
	}
}

// Claude signs in with the user's own program, so Marshal holds no key for it.
func TestClaudeTakesNoKey(t *testing.T) {
	claude := knownByID(t, "claude")
	if len(claude.Keys) != 0 {
		t.Fatalf("claude Keys = %v, want none", claude.Keys)
	}
	if !claude.OwnSignIn {
		t.Fatal("claude OwnSignIn = false")
	}
}

// The command is on this machine and the program it runs is not: the agent is
// not installed, and the entry says which of the two is missing.
func TestDetectReportsAMissingProgram(t *testing.T) {
	look := func(name string) (string, error) {
		if name == "claude-agent-acp" {
			return "/opt/bin/claude-agent-acp", nil
		}
		return "", errors.New("executable file not found in $PATH")
	}
	var claude Detected
	for _, d := range Detect(look) {
		if d.ID == "claude" {
			claude = d
		}
	}
	if claude.CommandPath != "/opt/bin/claude-agent-acp" {
		t.Fatalf("claude CommandPath = %q", claude.CommandPath)
	}
	if claude.ProgramPath != "" {
		t.Fatalf("claude ProgramPath = %q, want empty", claude.ProgramPath)
	}
}

// Everything on PATH: every entry is installed, and the one that needs a
// program has its path too.
func TestDetectFindsACommand(t *testing.T) {
	look := func(name string) (string, error) {
		return "/usr/local/bin/" + name, nil
	}
	detected := Detect(look)
	if len(detected) != len(Catalog()) {
		t.Fatalf("Detect returned %d entries, want %d", len(detected), len(Catalog()))
	}
	for _, d := range detected {
		if d.CommandPath != "/usr/local/bin/"+d.Command {
			t.Fatalf("%s CommandPath = %q", d.ID, d.CommandPath)
		}
		if d.Program == "" {
			if d.ProgramPath != "" {
				t.Fatalf("%s ProgramPath = %q, want empty", d.ID, d.ProgramPath)
			}
			continue
		}
		if d.ProgramPath != "/usr/local/bin/"+d.Program {
			t.Fatalf("%s ProgramPath = %q", d.ID, d.ProgramPath)
		}
	}
}
