package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// addOtherWorkspace creates a second versioned workspace store on the same
// machine, which a pass for another workspace's active store only reuses.
func addOtherWorkspace(t *testing.T, m *Manager) (string, *Catalog) {
	t.Helper()
	root := t.TempDir()
	writeWorkspaceFile(t, root, "other.go", "package other\n")
	cat, err := m.CatalogForRoot(root)
	if err != nil {
		t.Fatalf("CatalogForRoot: %v", err)
	}
	newTestGeneration(t, context.Background(), cat)
	return root, cat
}

// TestSharedUsageServesANewProcess proves the measured sizes survive a cleared
// memory cache: a second pass stands in for a new process, measures only the
// active store, and reports the same total as the pass that measured every
// store.
func TestSharedUsageServesANewProcess(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))
	addOtherWorkspace(t, m)
	t.Cleanup(forgetWorkspaceUsage)

	// The first reusing pass has an empty memory cache, so it walks both stores
	// and saves them to the shared file.
	before := workspaceUsageMeasureCount()
	first, err := m.UsageContextForActive(ctx, cat.Workspace())
	if err != nil {
		t.Fatalf("first UsageContextForActive: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 2 {
		t.Fatalf("first pass measured %d workspace stores, want 2", got)
	}

	// A new process: the memory cache is gone, the file stays.
	forgetWorkspaceUsage()

	before = workspaceUsageMeasureCount()
	second, err := m.UsageContextForActive(ctx, cat.Workspace())
	if err != nil {
		t.Fatalf("second UsageContextForActive: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 1 {
		t.Fatalf("new-process pass measured %d workspace stores, want 1 (only the active one)", got)
	}
	if second.GlobalAllocated != first.GlobalAllocated {
		t.Fatalf("new-process GlobalAllocated = %d, want %d", second.GlobalAllocated, first.GlobalAllocated)
	}
}

// TestSharedUsageMeasuresAChangedStore proves a store another process changed
// does not match its shared entry and is measured again.
func TestSharedUsageMeasuresAChangedStore(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))
	otherRoot, other := addOtherWorkspace(t, m)
	t.Cleanup(forgetWorkspaceUsage)

	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive: %v", err)
	}
	forgetWorkspaceUsage()

	// A capture into the other store changes its manifest and generations.
	writeWorkspaceFile(t, otherRoot, "second.go", "package other\n")
	if hash, _, err := m.AdmitAndCaptureWithCleanup(ctx, other, captureRequest(otherRoot)); err != nil || hash == "" {
		t.Fatalf("capture into the other workspace = (%q, %v)", hash, err)
	}
	forgetWorkspaceUsage()

	before := workspaceUsageMeasureCount()
	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive after capture: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 2 {
		t.Fatalf("pass after a capture measured %d workspace stores, want 2 (the changed store too)", got)
	}
}

// TestSharedUsageExpires proves one hour bounds the reuse of a shared entry,
// also after that entry has passed through memory: copying it into the memory
// cache keeps its original measurement time rather than restarting the clock.
func TestSharedUsageExpires(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))
	addOtherWorkspace(t, m)
	t.Cleanup(forgetWorkspaceUsage)

	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := start
	m.now = func() time.Time { return now }

	// The first pass walks both stores and records the measurement at start.
	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("first UsageContextForActive: %v", err)
	}
	forgetWorkspaceUsage()

	// Half an hour later the shared entry is still fresh and is copied into
	// memory, keeping its original measurement time.
	now = start.Add(workspaceUsageTTL / 2)
	before := workspaceUsageMeasureCount()
	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive at half TTL: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 1 {
		t.Fatalf("pass at half TTL measured %d workspace stores, want 1", got)
	}

	// At one hour the entry is expired in memory and in the file alike, even
	// though it passed through memory half an hour ago.
	now = start.Add(workspaceUsageTTL)
	before = workspaceUsageMeasureCount()
	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive at TTL: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 2 {
		t.Fatalf("pass at the TTL measured %d workspace stores, want 2 (the entry must expire)", got)
	}
}

// TestSharedUsageIgnoresADamagedFile proves a file that is invalid JSON, or
// written in another version, is not an error: the pass measures the stores
// and replaces the file.
func TestSharedUsageIgnoresADamagedFile(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))
	addOtherWorkspace(t, m)
	t.Cleanup(forgetWorkspaceUsage)

	path := m.sharedUsagePath()
	for _, damaged := range []string{
		"{not json",
		`{"version":99,"entries":{}}`,
	} {
		if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			t.Fatalf("write damaged file: %v", err)
		}
		forgetWorkspaceUsage()

		before := workspaceUsageMeasureCount()
		if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
			t.Fatalf("UsageContextForActive with damaged file %q: %v", damaged, err)
		}
		if got := workspaceUsageMeasureCount() - before; got != 2 {
			t.Fatalf("pass with damaged file %q measured %d workspace stores, want 2", damaged, got)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read replaced file: %v", err)
		}
		var file sharedUsageFile
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatalf("replaced file is not valid JSON: %v", err)
		}
		if file.Version != sharedUsageVersion {
			t.Fatalf("replaced file version = %d, want %d", file.Version, sharedUsageVersion)
		}
		if len(file.Entries) == 0 {
			t.Fatal("replaced file holds no entries")
		}
	}
}

// TestSharedUsageDropsStoresThatAreGone proves a removed store's entry is not
// carried into the next file that is written.
func TestSharedUsageDropsStoresThatAreGone(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))
	_, gone := addOtherWorkspace(t, m)
	_, changed := addOtherWorkspace(t, m)
	t.Cleanup(forgetWorkspaceUsage)

	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("first UsageContextForActive: %v", err)
	}
	gonePath := gone.Root()
	if err := os.RemoveAll(gonePath); err != nil {
		t.Fatalf("remove store: %v", err)
	}
	forgetWorkspaceUsage()

	// Change the remaining other store so this pass walks it and writes the
	// file back.
	newTestGeneration(t, ctx, changed)
	before := workspaceUsageMeasureCount()
	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 2 {
		t.Fatalf("pass measured %d workspace stores, want 2", got)
	}

	entries := m.loadSharedUsage()
	if _, ok := entries[gonePath]; ok {
		t.Fatalf("shared file still lists the removed store %s", gonePath)
	}
	if _, ok := entries[changed.Root()]; !ok {
		t.Fatalf("shared file does not list the remaining store %s", changed.Root())
	}
}

// TestSharedUsageFileIsPrivateAndOutsideTheRoot proves the shared file is mode
// 0600 and lives beside the snapshots root, so a usage pass never reports it
// as an unknown entry.
func TestSharedUsageFileIsPrivateAndOutsideTheRoot(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))
	addOtherWorkspace(t, m)
	t.Cleanup(forgetWorkspaceUsage)

	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive: %v", err)
	}
	path := m.sharedUsagePath()
	if path != filepath.Join(m.DataDir(), sharedUsageFileName) {
		t.Fatalf("shared usage path = %s, want it in the data directory", path)
	}
	if strings.HasPrefix(path, m.Root()+string(os.PathSeparator)) {
		t.Fatalf("shared usage file %s is inside the snapshots root %s", path, m.Root())
	}
	if runtime.GOOS != "windows" {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("stat shared usage file: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("shared usage file mode = %o, want 600", perm)
		}
	}
	usage, err := m.UsageContext(ctx)
	if err != nil {
		t.Fatalf("UsageContext: %v", err)
	}
	if len(usage.Unknown) != 0 {
		t.Fatalf("usage pass reported %d unknown entries, want none", len(usage.Unknown))
	}
}

// TestForgetWorkspaceUsageRemovesTheSharedFile proves a recovery that forgets
// the memory cache also drops the shared file, and that forgetting again with
// the file already gone is not an error.
func TestForgetWorkspaceUsageRemovesTheSharedFile(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))
	addOtherWorkspace(t, m)
	t.Cleanup(forgetWorkspaceUsage)

	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive: %v", err)
	}
	path := m.sharedUsagePath()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("shared usage file was not written: %v", err)
	}

	m.forgetWorkspaceUsage()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("shared usage file after forgetWorkspaceUsage: %v, want it removed", err)
	}
	// A missing file is not an error.
	m.forgetWorkspaceUsage()
}
