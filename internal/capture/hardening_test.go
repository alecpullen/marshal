package capture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestShootUsesPrivateTempDir pins that screencapture writes into a fresh 0700
// directory rather than a pre-created file that is removed first: the old
// CreateTemp+Remove pair left a window in which another local process could
// plant a symlink at the path and redirect the write.
func TestShootUsesPrivateTempDir(t *testing.T) {
	want := onePixelPNG(t)
	r := &fakeRunner{shots: map[string][]byte{"screencapture": want}}
	b := &darwinBackend{run: r.run}

	if _, err := b.Capture(context.Background(), TargetScreen); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if r.shotPath == "" {
		t.Fatal("screencapture was not asked to write a file")
	}

	dir := filepath.Dir(r.shotPath)
	if filepath.Base(r.shotPath) != "capture.png" {
		t.Fatalf("shot path = %q, want it named capture.png inside a private dir", r.shotPath)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s outlived the capture (stat err = %v)", dir, err)
	}

	// Capture again and inspect the directory's mode while it exists: the
	// runner writes into it, so the mode can be read from inside the shot.
	var mode os.FileMode = 0
	r2 := &fakeRunner{shots: map[string][]byte{"screencapture": want}}
	b2 := &darwinBackend{run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		// Read the directory's mode before the backend removes it.
		defer func() { _ = ctx }()
		out, err := r2.run(ctx, name, args...)
		if info, statErr := os.Stat(filepath.Dir(r2.shotPath)); statErr == nil {
			mode = info.Mode().Perm()
		}
		return out, err
	}}
	if _, err := b2.Capture(context.Background(), TargetScreen); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if mode != 0o700 {
		t.Fatalf("temp dir mode = %o, want 0700", mode)
	}
}
