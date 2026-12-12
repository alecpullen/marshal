package bridge

import (
	"path/filepath"
	"testing"
)

// TestPipeSettingKeepsThePipeTransport pins R1 decision 9's fallback: with
// [daemon] agent_transport = "pipe", a host agent and a project child keep the
// stdio pipes of before, so the setting really can put a daemon back on the
// transport it had.
func TestPipeSettingKeepsThePipeTransport(t *testing.T) {
	dir := t.TempDir()
	f := testFleet(t)
	f.stateDir = dir
	f.marshalBin = "marshal"
	f.SetAgentTransport("pipe")

	f.mu.Lock()
	child, err := f.projectChildForRoot("/projects/a", "/state/v/a.sock")
	f.mu.Unlock()
	if err != nil {
		t.Fatalf("projectChildForRoot: %v", err)
	}
	if child.Socket != nil {
		t.Fatalf("project child socket = %+v, want nil on the pipe setting", child.Socket)
	}

	host, err := f.newRuntime(Agent{ID: "agent-1"})
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	if host.Socket != nil {
		t.Fatalf("host agent socket = %+v, want nil on the pipe setting", host.Socket)
	}
}

// TestSocketIsTheDefaultTransport pins the other half: with nothing set, both
// kinds of child are socket-served, so the release's default is the durable one.
func TestSocketIsTheDefaultTransport(t *testing.T) {
	dir := t.TempDir()
	// A plain fleet: testFleet replaces the two builders with seams, which is
	// exactly what this test is checking is not in the way.
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "marshal", nil, dir, Limits{}, "test")
	t.Cleanup(f.Close)

	child, err := f.projectChildForRoot("/projects/a", "/state/v/a.sock")
	if err != nil {
		t.Fatalf("projectChildForRoot: %v", err)
	}
	if child.Socket == nil {
		t.Fatal("project child has no socket options, want socket-served by default")
	}
	if child.Socket.Key != "/projects/a" {
		t.Fatalf("project child key = %q, want its root", child.Socket.Key)
	}
	if child.Socket.StateDir != dir {
		t.Fatalf("project child state dir = %q, want %q", child.Socket.StateDir, dir)
	}

	host, err := f.newRuntime(Agent{ID: "agent-1"})
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	if host.Socket == nil {
		t.Fatal("host agent has no socket options, want socket-served by default")
	}
	if host.Socket.Key != "agent-1" {
		t.Fatalf("host agent key = %q, want its ID", host.Socket.Key)
	}
}
