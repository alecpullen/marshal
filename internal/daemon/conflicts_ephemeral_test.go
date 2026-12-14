package daemon

// This file pins the collision check's handling of an ephemeral port. ":0" asks
// the kernel for any free port, so two instances that both name it are not
// colliding — the check must not refuse a start that would have worked.

import (
	"testing"
)

// TestCheckCollisionsIgnoresEphemeralZeroPort: two instances configured with an
// ephemeral listener port do not collide, because neither holds a fixed port.
func TestCheckCollisionsIgnoresEphemeralZeroPort(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}

	// The default instance already publishes on :0.
	defaultSpec := collisionSpec(home, DefaultInstance)
	defaultSpec.WebListen = "127.0.0.1:0"
	defaultSpec.PreviewListen = "127.0.0.1:0"
	writeUnit(t, "linux", home, DefaultInstance, defaultSpec)

	m, err := newManagerInstance("linux", home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance: %v", err)
	}
	// A named instance asking for the same ephemeral ports is fine.
	owned := collisionSpec(home, inst)
	owned.WebListen = "127.0.0.1:0"
	owned.PreviewListen = "127.0.0.1:0"
	if err := m.CheckCollisions(owned); err != nil {
		t.Fatalf("two ephemeral listeners were reported as a collision: %v", err)
	}

	// A fixed port is still a collision: only ":0" is exempt.
	owned.PreviewListen = "127.0.0.1:7800"
	fixedDefault := defaultSpec
	fixedDefault.PreviewListen = "127.0.0.1:7800"
	writeUnit(t, "linux", home, DefaultInstance, fixedDefault)
	if err := m.CheckCollisions(owned); err == nil {
		t.Fatal("a fixed preview port shared with the default instance was accepted")
	}
}
