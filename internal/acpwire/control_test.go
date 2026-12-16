package acpwire_test

import (
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/web/bridge/contract"
)

// TestControlLevelsMatchAcrossTheBoundary is the one test that holds the two
// declarations of the daemon–agent control protocol level together (fast
// restart, R3).
//
// They live in different packages for a structural reason, not a considered one:
// everything under web/ is standard-library only and may not import
// internal/acpwire, so the daemon's copy cannot be the agent's copy. A release
// that raises one and forgets the other would record a pair as compatible with
// agents it cannot drive — the failure mode the level exists to prevent — so the
// equality is asserted here, outside web/, where both may be imported.
func TestControlLevelsMatchAcrossTheBoundary(t *testing.T) {
	if got, want := contract.ControlProtocolLevel, acpwire.ControlProtocolLevel; got != want {
		t.Fatalf("contract.ControlProtocolLevel = %d, acpwire.ControlProtocolLevel = %d: the daemon and the agent must report the same level", got, want)
	}
	// A bridge that drives agents older than the level it speaks is a supported
	// release shape; one that claims to drive agents newer than it speaks is not
	// a thing a level can mean.
	if contract.LowestAgentControlLevel > contract.ControlProtocolLevel {
		t.Fatalf("LowestAgentControlLevel %d is above ControlProtocolLevel %d",
			contract.LowestAgentControlLevel, contract.ControlProtocolLevel)
	}
}

// TestControlVersionLinesAreParsable pins the shape staging reads back: the
// agent's line names its level, and the daemon's names its level and the oldest
// agent level it accepts. A build that names no line is read as having no level,
// which is what makes a pair staged before the levels existed take the full
// drain instead of a hand-over.
func TestControlVersionLinesAreParsable(t *testing.T) {
	agent := strings.Fields(acpwire.ControlVersionLine())
	if got, want := agent[0], "acp-control"; got != want {
		t.Fatalf("agent line starts with %q, want %q", got, want)
	}
	if len(agent) != 2 {
		t.Fatalf("agent line = %q, want just the level: an agent declares only what it speaks", acpwire.ControlVersionLine())
	}
	if got, want := agent[1], "1"; got != want {
		t.Fatalf("agent level word = %q, want %q", got, want)
	}

	daemon := strings.Fields(contract.ControlVersionLine())
	if len(daemon) != 4 || daemon[2] != "(accepts" {
		t.Fatalf("daemon line = %q, want `acp-control <level> (accepts <lowest>)`", contract.ControlVersionLine())
	}
	if got, want := daemon[1], "1"; got != want {
		t.Fatalf("daemon level word = %q, want %q", got, want)
	}
	if got, want := daemon[3], "1)"; got != want {
		t.Fatalf("daemon accepted level = %q, want %q", got, want)
	}
}
