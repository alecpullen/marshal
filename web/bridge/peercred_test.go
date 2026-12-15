//go:build linux || darwin

package bridge

import (
	"net"
	"os"
	"testing"
	"time"
)

// TestPeerPIDNamesTheDialedProcess pins R1's reattach check on the systems that
// can answer it: the kernel's record of who is on the other end of a unix
// socket names the process that dialled, so a daemon can tell its own recorded
// agent from a stranger that bound the same path.
//
// Both ends are this process here, so the answer is its own PID.
func TestPeerPIDNamesTheDialedProcess(t *testing.T) {
	requirePeerCreds(t)
	path := socketPath(t)

	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	served, err := acceptWithin(t, ln, 5*time.Second)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	defer served.Close()

	// The dialling end is named from the accepting side, which is the
	// direction a reattaching daemon asks in.
	pid, err := peerPID(served)
	if err != nil {
		t.Fatalf("peerPID: %v", err)
	}
	if pid != os.Getpid() {
		t.Fatalf("peer pid = %d, want this process %d", pid, os.Getpid())
	}

	// And the same answer from the other side, which the agent's own socket
	// check uses.
	back, err := peerPID(client)
	if err != nil {
		t.Fatalf("peerPID from the client end: %v", err)
	}
	if back != os.Getpid() {
		t.Fatalf("peer pid from the client end = %d, want this process %d", back, os.Getpid())
	}
}

// TestPeerPIDAgreesWithPeerUID pins that both answers come from one kernel
// record: a connection that vouches for a user also names a process, so a
// reattaching daemon never accepts one half of the check and refuses the other.
func TestPeerPIDAgreesWithPeerUID(t *testing.T) {
	requirePeerCreds(t)
	path := socketPath(t)

	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	served, err := acceptWithin(t, ln, 5*time.Second)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	defer served.Close()

	uid, err := peerUID(served)
	if err != nil {
		t.Fatalf("peerUID: %v", err)
	}
	pid, err := peerPID(served)
	if err != nil {
		t.Fatalf("peerPID: %v", err)
	}
	if uid != os.Getuid() || pid != os.Getpid() {
		t.Fatalf("peer = uid %d pid %d, want uid %d pid %d", uid, pid, os.Getuid(), os.Getpid())
	}
}
