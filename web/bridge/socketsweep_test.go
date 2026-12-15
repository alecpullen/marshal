package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// TestSweepAgentRecordsRemovesOnlyDeadAgents pins spec R1's start-up sweep: a
// record whose process is gone is removed with its socket, and a record whose
// process is alive is kept, because that agent is one the new daemon reattaches
// to when it opens that key.
func TestSweepAgentRecordsRemovesOnlyDeadAgents(t *testing.T) {
	dir := t.TempDir()
	socketDir := filepath.Join(dir, agentSocketDir)
	if err := os.MkdirAll(socketDir, 0o700); err != nil {
		t.Fatalf("create the socket dir: %v", err)
	}

	// A record whose process cannot exist: an id past any kernel's pid_max.
	dead := agentRecord{
		Key: "dead-agent", PID: 1 << 30, Token: "dead-token",
		Socket:  filepath.Join(socketDir, "dead.sock"),
		Marshal: "marshal", Version: "test",
	}
	if err := writeAgentRecord(agentRecordPath(dir, dead.Key), dead); err != nil {
		t.Fatalf("write the dead agent's record: %v", err)
	}
	// A file standing in for the socket the record names: the sweep removes the
	// path without caring what is on it.
	if err := os.WriteFile(dead.Socket, nil, 0o600); err != nil {
		t.Fatalf("create the dead agent's socket path: %v", err)
	}

	// A record whose process is alive: this test's own.
	live := agentRecord{
		Key: "live-agent", PID: os.Getpid(), Token: "live-token",
		Socket:  filepath.Join(socketDir, "live.sock"),
		Marshal: "marshal", Version: "test",
	}
	if err := writeAgentRecord(agentRecordPath(dir, live.Key), live); err != nil {
		t.Fatalf("write the live agent's record: %v", err)
	}
	if err := os.WriteFile(live.Socket, nil, 0o600); err != nil {
		t.Fatalf("create the live agent's socket path: %v", err)
	}

	sweepAgentRecords(dir)

	if _, err := os.Stat(agentRecordPath(dir, dead.Key)); !os.IsNotExist(err) {
		t.Fatalf("the dead agent's record outlived the sweep (stat: %v)", err)
	}
	if _, err := os.Stat(dead.Socket); !os.IsNotExist(err) {
		t.Fatalf("the dead agent's socket outlived the sweep (stat: %v)", err)
	}
	if _, err := os.Stat(agentRecordPath(dir, live.Key)); err != nil {
		t.Fatalf("the sweep removed a live agent's record: %v", err)
	}
	if _, err := os.Stat(live.Socket); err != nil {
		t.Fatalf("the sweep removed a live agent's socket: %v", err)
	}
}

// TestAStopDoesNotSignalAnUnrelatedProcess pins the guard Signal and Kill make
// before they signal: the record must name a live process that is still the
// agent's own group leader. A pid that a live process has since reused fails one
// of those, so a stop never signals a stranger's group.
func TestAStopDoesNotSignalAnUnrelatedProcess(t *testing.T) {
	// An unrelated live process: a child of this test, which is in this test's
	// process group rather than a group leader of its own — not the shape a
	// record may signal.
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skipf("no sleep binary to stand in for a reused pid: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	rec := agentRecord{PID: cmd.Process.Pid}
	if signalTarget(rec) {
		t.Fatalf("process %d is a signal target, want a reused pid to be refused", rec.PID)
	}

	dir := t.TempDir()
	tr := &socketTransport{stateDir: dir, key: "reused-pid"}
	tr.record = &agentRecord{Key: "reused-pid", PID: cmd.Process.Pid, Socket: filepath.Join(dir, "unused.sock")}
	if err := tr.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("Signal: %v", err)
	}
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("the stop signalled an unrelated process: %v", err)
	}
}
