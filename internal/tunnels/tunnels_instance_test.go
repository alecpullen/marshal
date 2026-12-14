package tunnels

// This file pins what makes a running forward stale. A fleet.toml edit that
// changes only the daemon instance on a destination must restart the tunnel: the
// destination is unchanged, so a reconcile that compares only ssh and marshal
// keeps a forward that now reaches the wrong daemon.

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestReconcileRestartsTunnelWhenInstanceChanges: the instance a host names is
// part of what the forward is built from, so editing it alone restarts the
// tunnel.
func TestReconcileRestartsTunnelWhenInstanceChanges(t *testing.T) {
	f := newFixture(t)
	f.writeFleetBody("[hosts.box]\nssh = \"me@box\"\ninstance = \"staging\"\n")
	f.cfg.Poll = 5 * time.Millisecond
	f.start()
	f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	before := len(f.script.startArgvs())
	if before == 0 {
		t.Fatal("the first tunnel was never started")
	}

	// Only the instance changes; the destination stays exactly the same.
	f.writeFleetBody("[hosts.box]\nssh = \"me@box\"\ninstance = \"other\"\n")

	started := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if len(f.script.startArgvs()) > before {
			started = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !started {
		t.Fatalf("the tunnel was not restarted after the instance changed: Start was called %d times, as before",
			len(f.script.startArgvs()))
	}
	// The new forward is live, so the restart finished rather than looped.
	f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
}
