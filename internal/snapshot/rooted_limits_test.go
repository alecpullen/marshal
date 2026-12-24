package snapshot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// writeLimitWorkspace creates a workspace with one eligible file, so a capture
// of it has something to write.
func writeLimitWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	return dir
}

// TestRootedCaptureUsesConfiguredGlobalLimit proves a capture through Rooted
// enforces the global ceiling configured on the Rooted, not the manager's
// built-in default: a limit too small for the workspace's first capture refuses
// it with ErrBudgetExhausted.
func TestRootedCaptureUsesConfiguredGlobalLimit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dataDir := t.TempDir()
	project := writeLimitWorkspace(t)

	r := NewRooted(dataDir, project, func() string { return project }, 1<<20, nil, testLogger(),
		WithRootedLimits(Limits{GlobalMaxBytes: 1 << 20}))

	if _, err := r.Track(context.Background()); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("Track under a 1 MiB global limit = %v, want ErrBudgetExhausted", err)
	}
}

// TestRootedCaptureReadsGlobalLimitFresh proves the global-limit reader is
// consulted on every capture, not cached at construction: the same Rooted
// fails while the reader answers "too small" and succeeds once it answers
// "large enough".
func TestRootedCaptureReadsGlobalLimitFresh(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dataDir := t.TempDir()
	project := writeLimitWorkspace(t)

	global := int64(1 << 20)
	r := NewRooted(dataDir, project, func() string { return project }, 1<<20, nil, testLogger(),
		WithRootedGlobalLimits(func() (Limits, error) {
			return Limits{GlobalMaxBytes: global}, nil
		}))

	if _, err := r.Track(context.Background()); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("first Track = %v, want ErrBudgetExhausted", err)
	}
	global = 1 << 30
	hash, err := r.Track(context.Background())
	if err != nil {
		t.Fatalf("second Track after raising the global limit: %v", err)
	}
	if hash == "" {
		t.Fatal("second Track published no snapshot")
	}
}

// TestBoundRootedCaptureKeepsLimits proves a Bound view inherits the
// receiver's configured limits, so a subagent child bound to a fixed workspace
// is bounded by the same ceiling as its parent.
func TestBoundRootedCaptureKeepsLimits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dataDir := t.TempDir()
	project := writeLimitWorkspace(t)
	worktree := writeLimitWorkspace(t)

	r := NewRooted(dataDir, project, func() string { return project }, 1<<20, nil, testLogger(),
		WithRootedLimits(Limits{GlobalMaxBytes: 1 << 20}))
	bound := r.Bound(worktree)

	if _, err := bound.Track(context.Background()); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("Bound.Track under a 1 MiB global limit = %v, want ErrBudgetExhausted", err)
	}
}
