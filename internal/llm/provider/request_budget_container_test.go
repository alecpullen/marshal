//go:build linux || darwin || freebsd || openbsd || dragonfly || netbsd || solaris

package provider

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProviderSlotFlockInContainer is the opt-in check that the request-budget
// gate's flock leases work across a workspace container: the container mounts
// the lease root read-only, sees the slot the host holds, and locks it once the
// host releases it. The normal suite cannot start a container runtime, so this
// test is skipped unless MARSHAL_CONTAINER_SLOT_TEST=1 is set on a machine with
// podman or docker; MARSHAL_CONTAINER_SLOT_IMAGE overrides the image (default:
// docker.io/library/ubuntu:24.04, which carries util-linux's flock).
func TestProviderSlotFlockInContainer(t *testing.T) {
	if os.Getenv("MARSHAL_CONTAINER_SLOT_TEST") != "1" {
		t.Skip("opt-in: set MARSHAL_CONTAINER_SLOT_TEST=1 with podman or docker available")
	}
	runtime := ""
	for _, candidate := range []string{"podman", "docker"} {
		if path, err := exec.LookPath(candidate); err == nil {
			runtime = path
			break
		}
	}
	if runtime == "" {
		t.Skip("opt-in: no podman or docker on PATH")
	}
	image := os.Getenv("MARSHAL_CONTAINER_SLOT_IMAGE")
	if image == "" {
		image = "docker.io/library/ubuntu:24.04"
	}
	dir := t.TempDir()
	if err := ensureSlotFiles(dir, 1); err != nil {
		t.Fatal(err)
	}
	// The host holds the profile's only slot.
	gate := &slotGate{dir: dir, slots: 1}
	lease, err := gate.acquire(context.Background())
	if err != nil {
		t.Fatalf("host acquire: %v", err)
	}
	if out := containerFlockProbe(t, runtime, image, dir, 0); !strings.Contains(out, "busy") {
		lease.release()
		t.Fatalf("the container acquired a slot the host holds: %q", out)
	}
	lease.release()
	if out := containerFlockProbe(t, runtime, image, dir, 0); !strings.Contains(out, "locked") {
		t.Fatalf("the container could not lock the slot the host released: %q", out)
	}
}

// ensureSlotFiles creates one lock file per slot without replacing an existing
// file, matching the daemon's lease preparation.
func ensureSlotFiles(dir string, slots int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for n := 0; n < slots; n++ {
		file, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("slot-%d.lock", n)), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	return nil
}

// containerFlockProbe runs one container that tries the slot's flock on a
// read-only mount at the path the workspace worker receives.
func containerFlockProbe(t *testing.T, runtime, image, dir string, slot int) string {
	t.Helper()
	script := fmt.Sprintf(`flock -n %s -c 'echo locked' || echo busy`,
		containerSlotsPath()+fmt.Sprintf("/slot-%d.lock", slot))
	cmd := exec.Command(runtime, "run", "--rm",
		"--mount", "type=bind,source="+dir+",target="+containerSlotsPath()+",readonly",
		image, "sh", "-c", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("container probe: %v: %s", err, out)
	}
	return string(out)
}

// containerSlotsPath is the read-only lease root inside a workspace container.
// It is the same path web/bridge mounts the root at; it is restated here
// because the provider package cannot import the bridge.
func containerSlotsPath() string { return "/run/marshal/provider-slots" }
