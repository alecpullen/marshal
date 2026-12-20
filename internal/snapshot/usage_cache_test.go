package snapshot

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A usage pass reuses the measured size of every unchanged workspace store and
// walks only the store the caller is about to change, so a capture's admission
// pays for one workspace store rather than every store on the machine. A store
// that changed through the store's own bookkeeping is measured again, and a
// plain usage pass still measures everything fresh.
func TestUsageForActiveReusesUnchangedWorkspaceStores(t *testing.T) {
	requireGit(t)
	m, cat, root, _ := testCaptureEnv(t)
	ctx := context.Background()
	writeWorkspaceFile(t, root, "source.go", "package sample\n")
	runCapture(t, m, cat, root, captureRequest(root))

	// A second workspace store on the same machine, which this capture is not
	// writing into.
	otherRoot := t.TempDir()
	writeWorkspaceFile(t, otherRoot, "other.go", "package other\n")
	other, err := m.CatalogForRoot(otherRoot)
	if err != nil {
		t.Fatalf("CatalogForRoot: %v", err)
	}
	newTestGeneration(t, ctx, other)

	// A plain usage pass is fresh: it measures both stores. It also leaves
	// both measured for the admission pass below.
	plain, err := m.UsageContext(ctx)
	if err != nil {
		t.Fatalf("UsageContext: %v", err)
	}
	if len(plain.Generations) != 2 {
		t.Fatalf("Generations = %d, want 2", len(plain.Generations))
	}

	// The admission pass for cat's workspace measures that store and reuses
	// the other one: exactly one walk.
	before := workspaceUsageMeasureCount()
	usage, err := m.UsageContextForActive(ctx, cat.Workspace())
	if err != nil {
		t.Fatalf("UsageContextForActive: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 1 {
		t.Fatalf("measured %d workspace stores, want 1 (only the active one)", got)
	}
	if usage.GlobalAllocated != plain.GlobalAllocated {
		t.Fatalf("reused usage. GlobalAllocated = %d, want %d", usage.GlobalAllocated, plain.GlobalAllocated)
	}

	// A second pass with nothing changed reuses the other store again.
	before = workspaceUsageMeasureCount()
	if _, err := m.UsageContextForActive(ctx, cat.Workspace()); err != nil {
		t.Fatalf("UsageContextForActive: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 1 {
		t.Fatalf("second pass measured %d workspace stores, want 1", got)
	}

	// Changing the OTHER store through the store's own bookkeeping (a new
	// generation replaces the manifest and adds a generation directory) makes
	// it measured again on the next pass.
	before = workspaceUsageMeasureCount()
	newTestGeneration(t, ctx, other)
	grown, err := m.UsageContextForActive(ctx, cat.Workspace())
	if err != nil {
		t.Fatalf("UsageContextForActive: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 2 {
		t.Fatalf("changed store pass measured %d workspace stores, want 2", got)
	}
	if grown.GlobalAllocated <= usage.GlobalAllocated {
		t.Fatalf("changed store not re-measured: GlobalAllocated = %d, want growth past %d",
			grown.GlobalAllocated, usage.GlobalAllocated)
	}

	// A plain usage pass never reuses: it walks every workspace store.
	before = workspaceUsageMeasureCount()
	if _, err := m.UsageContext(ctx); err != nil {
		t.Fatalf("UsageContext: %v", err)
	}
	if got := workspaceUsageMeasureCount() - before; got != 2 {
		t.Fatalf("plain usage pass measured %d workspace stores, want 2", got)
	}
}

// A cached workspace measurement is reused only while the store still carries
// the identities it was measured under and is younger than workspaceUsageTTL.
func TestWorkspaceUsageCacheInvalidatesOnChangeAndTTL(t *testing.T) {
	dir := t.TempDir()
	usage := &Usage{Path: dir, Kind: StoreKindWorkspace, Allocated: 4096, Logical: 4096, DirBytes: 4096, Dirs: 1}
	gens := &WorkspaceGenerations{Workspace: "abcdefabcdef", Path: dir, Allocated: 4096,
		ByID: map[string]*GenerationUsage{}, Order: []string{}}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	fp, ok := workspaceFingerprintFor(dir)
	if !ok {
		t.Fatal("fingerprint unavailable")
	}
	storeWorkspaceUsage(dir, fp, 4096, usage, gens, now)
	t.Cleanup(forgetWorkspaceUsage)

	if got, _, hit := lookupWorkspaceUsage(dir, fp, 4096, now); !hit || got.Allocated != usage.Allocated {
		t.Fatalf("lookup after store = (%d, %v), want the stored measurement", got.Allocated, hit)
	}
	if _, _, hit := lookupWorkspaceUsage(dir, fp, 8192, now); hit {
		t.Fatal("measurement reused at a different allocation unit")
	}
	if _, _, hit := lookupWorkspaceUsage(dir, fp, 4096, now.Add(workspaceUsageTTL)); hit {
		t.Fatal("measurement reused at the TTL")
	}

	// Changing the store's manifest changes its fingerprint.
	if err := os.WriteFile(filepath.Join(dir, manifestFileName), []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	changed, ok := workspaceFingerprintFor(dir)
	if !ok {
		t.Fatal("fingerprint unavailable after change")
	}
	if _, _, hit := lookupWorkspaceUsage(dir, changed, 4096, now); hit {
		t.Fatal("measurement reused after a change the fingerprint saw")
	}

	// Clearing the cache drops the entry outright.
	storeWorkspaceUsage(dir, changed, 4096, usage, gens, now)
	forgetWorkspaceUsage()
	if _, _, hit := lookupWorkspaceUsage(dir, changed, 4096, now); hit {
		t.Fatal("measurement reused after forgetWorkspaceUsage")
	}
}
