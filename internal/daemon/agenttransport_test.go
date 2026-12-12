package daemon

import (
	"strings"
	"testing"
	"time"
)

// unitSpecForAgentTransport is a unit that writes nothing optional, so a test
// reads only the flag it is about.
func unitSpecForAgentTransport() UnitSpec {
	return UnitSpec{
		Webbridge: "/bin/webbridge",
		Marshal:   "/bin/marshal",
		Paths: Paths{
			Socket:   "/d/marshal.sock",
			StateDir: "/d/state",
			Registry: "/d/fleet.json",
		},
		IdleSessionTimeout: time.Minute,
	}
}

// TestArgsWriteTheAgentTransportFallback pins the unit's half of
// [daemon] agent_transport: the pipe fallback states itself as
// --agent-transport pipe, and the daemon's own default — the socket transport
// — writes nothing, so a unit that predates the setting renders byte-for-byte
// what it always did.
func TestArgsWriteTheAgentTransportFallback(t *testing.T) {
	spec := unitSpecForAgentTransport()
	if joined := strings.Join(spec.Args(), " "); strings.Contains(joined, "--agent-transport") {
		t.Errorf("a unit with the default transport carries --agent-transport: %q", joined)
	}

	spec.AgentTransport = "pipe"
	argv := spec.Args()
	at := argvIndexOf(t, argv, "--agent-transport")
	if at < 0 {
		t.Fatalf("args = %q, want --agent-transport", argv)
	}
	if at+1 >= len(argv) || argv[at+1] != "pipe" {
		t.Fatalf("args = %q, want --agent-transport followed by pipe", argv)
	}
	// The helper flags still have the last word.
	if oauth := argvIndexOf(t, argv, "--oauth-refresh"); oauth < at {
		t.Errorf("args = %q, want the transport before --oauth-refresh", argv)
	}
}

// TestSpecFromArgsReadsTheAgentTransport pins the other direction: an installed
// unit's --agent-transport is parsed into the spec, which owns the flag, so a
// re-render writes it once rather than carrying a second copy.
func TestSpecFromArgsReadsTheAgentTransport(t *testing.T) {
	spec, err := specFromArgs(DefaultInstance, []string{
		"/bin/webbridge",
		"--socket", "/d/marshal.sock",
		"--state-dir", "/d/state",
		"--workspace", "/d/fleet.json",
		"--agent-transport", "pipe",
		"--oauth-refresh",
	}, "/home/test")
	if err != nil {
		t.Fatalf("specFromArgs: %v", err)
	}
	if spec.AgentTransport != "pipe" {
		t.Fatalf("AgentTransport = %q, want pipe", spec.AgentTransport)
	}
	joined := strings.Join(spec.Args(), " ")
	if got := strings.Count(joined, "--agent-transport"); got != 1 {
		t.Errorf("the re-rendered unit carries --agent-transport %d times, want once: %q", got, joined)
	}
}
