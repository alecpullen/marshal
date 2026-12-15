package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestAgentTransportLiterals pins the two spellings [daemon] agent_transport
// accepts (fast restart, R1 decision 9).
//
// It exists for the coupling, not for the spelling's own sake. The bridge
// compares the setting against the literal "pipe" (web/bridge/socketchild.go's
// agentTransportPipe) and the unit writes it as --agent-transport <value>
// (internal/daemon); neither may import this package — everything under web/ is
// standard-library only — so nothing type-checks the pair. Renaming one literal
// without the others would silently retire the fallback: a user who sets
// agent_transport = "pipe" would keep the socket transport. This test and the
// bridge's TestPipeSettingKeepsThePipeTransport pin both ends to the same string.
func TestAgentTransportLiterals(t *testing.T) {
	if AgentTransportPipe != "pipe" {
		t.Errorf("AgentTransportPipe = %q, want the literal \"pipe\" the bridge and the unit spell", AgentTransportPipe)
	}
	if AgentTransportSocket != "socket" {
		t.Errorf("AgentTransportSocket = %q, want \"socket\"", AgentTransportSocket)
	}
}

// TestAgentTransportIsReadFromTheUserConfig pins that the setting travels from a
// user config file into the value the daemon is installed and started with,
// which is the half a bridge-side test cannot see.
func TestAgentTransportIsReadFromTheUserConfig(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, filepath.Join(home, ".config", "marshal", "config.toml"),
		"[daemon]\nagent_transport = \"pipe\"\n")

	cfg, err := Load(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Daemon.AgentTransport != AgentTransportPipe {
		t.Fatalf("Daemon.AgentTransport = %q, want %q", cfg.Daemon.AgentTransport, AgentTransportPipe)
	}
}

// TestAnUnknownAgentTransportIsRefused pins that a typo is an error rather than a
// silent fallback: the setting names a transport, and a misspelling must not
// decide which one runs.
func TestAnUnknownAgentTransportIsRefused(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, filepath.Join(home, ".config", "marshal", "config.toml"),
		"[daemon]\nagent_transport = \"pipes\"\n")

	_, err := Load(LoadOptions{HomeDir: home, WorkingDir: work})
	if err == nil {
		t.Fatal("a misspelled agent_transport was accepted, want a refusal")
	}
	if !strings.Contains(err.Error(), "agent_transport") {
		t.Fatalf("the refusal does not name the setting: %v", err)
	}
}
