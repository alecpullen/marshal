package snapshot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A legacy store's size is reused across usage passes within legacyUsageTTL,
// and re-measured once it expires, when the store directory itself changes,
// or after the cache is cleared by a recovery command.
func TestLegacyStoreUsageIsReusedWithinItsTTL(t *testing.T) {
	now := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	m, _, ctx := testCatalog(t, WithClock(func() time.Time { return now }))
	legacy := filepath.Join(m.Root(), "abcdefabcdef")
	deep := filepath.Join(legacy, "objects", "pack")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(deep, "a.pack"), make([]byte, 64<<10), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	legacyBytes := func() int64 {
		t.Helper()
		u, err := m.UsageContext(ctx)
		if err != nil {
			t.Fatalf("UsageContext: %v", err)
		}
		return u.LegacyAllocated
	}
	grow := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(deep, name), make([]byte, 256<<10), 0o644); err != nil {
			t.Fatalf("grow legacy: %v", err)
		}
	}

	first := legacyBytes()
	grow("b.pack") // deep growth: the store directory's own mtime is unchanged
	if got := legacyBytes(); got != first {
		t.Fatalf("legacy usage re-measured within the TTL: %d then %d", first, got)
	}
	now = now.Add(legacyUsageTTL)
	expired := legacyBytes()
	if expired <= first {
		t.Fatalf("legacy usage after the TTL = %d, want growth past %d", expired, first)
	}

	grow("c.pack")
	m.forgetLegacyUsage()
	if got := legacyBytes(); got <= expired {
		t.Fatalf("legacy usage after forgetLegacyUsage = %d, want growth past %d", got, expired)
	}

	// A change to the store directory itself invalidates immediately.
	before := legacyBytes()
	if err := os.WriteFile(filepath.Join(legacy, "HEAD"), make([]byte, 256<<10), 0o644); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}
	if got := legacyBytes(); got <= before {
		t.Fatalf("legacy usage after a top-level change = %d, want growth past %d", got, before)
	}
}

// A store of many generations under one workspace is a store a concurrent
// capture can write into while the inventory walk runs: the walk over hundreds
// of generations is long enough that one generation's directory changes after it
// was recorded. The accounting pass re-measures that directory fresh, so the
// measurement succeeds rather than failing every capture in the run.
func TestMeasureSharedStoreManyGenerations(t *testing.T) {
	requireGit(t)
	m, cat, ctx := testCatalog(t)
	const generations = 24
	var firstDir string
	for i := 0; i < generations; i++ {
		rec, err := cat.CreateGeneration(ctx, "")
		if err != nil {
			t.Fatalf("create generation %d: %v", i, err)
		}
		dir, err := cat.GenerationDir(rec.ID)
		if err != nil {
			t.Fatal(err)
		}
		writeSnapshotInto(t, ctx, dir)
		if i == 0 {
			firstDir = dir
		}
	}
	original := m.allocatedSize
	m.allocatedSize = func(path string, info os.FileInfo) (int64, error) {
		out, err := original(path, info)
		if err != nil {
			return out, err
		}
		// A concurrent capture writes into a generation after the walk
		// recorded its directory, exactly as one does on a store of many
		// generations while the walk runs.
		if path == filepath.Join(firstDir, "HEAD") {
			if werr := os.WriteFile(filepath.Join(firstDir, "new-file"), make([]byte, 4096), 0o644); werr != nil {
				t.Fatal(werr)
			}
		}
		return out, nil
	}
	usage, err := m.UsageContext(context.Background())
	if err != nil {
		t.Fatalf("a shared store of %d generations under one workspace did not measure: %v", generations, err)
	}
	gens := usage.Generations[cat.Workspace()]
	if gens == nil {
		t.Fatal("no generations measured")
	}
	if gens.Corrupt {
		t.Fatal("a healthy workspace was reported as corrupt")
	}
	if len(gens.Order) != generations {
		t.Fatalf("generation order = %d entries, want %d", len(gens.Order), generations)
	}
	if len(gens.ByID) != generations {
		t.Fatalf("measured %d generations, want %d", len(gens.ByID), generations)
	}
	if gu := gens.ByID[filepath.Base(firstDir)]; gu == nil || !gu.Listed || gu.Allocated <= 0 {
		t.Fatalf("the changed generation measured %+v, want it listed and measured", gu)
	}
}

// The refusal a store that cannot be measured answers carries the underlying
// UsageContext error into its message, so the caller logs the real cause rather
// than "could not be measured".
func TestReclaimForAdmissionReportsUsageCause(t *testing.T) {
	requireGit(t)
	m, cat, ctx := testCatalog(t)
	rec := activeGeneration(t, ctx, cat)
	publishSnapshot(t, ctx, cat, rec.ID)

	cause := errors.New("simulated stat failure")
	original := m.allocatedSize
	m.allocatedSize = func(path string, info os.FileInfo) (int64, error) {
		return 0, cause
	}
	_, err := m.ReclaimForAdmission(context.Background(), cat, 1, "")
	if err == nil {
		t.Fatal("a store that could not be measured was reclaimed")
	}
	if !strings.Contains(err.Error(), "could not be measured") {
		t.Fatalf("err = %v, want the store measurement refusal", err)
	}
	if !strings.Contains(err.Error(), cause.Error()) {
		t.Fatalf("err = %v, want the underlying UsageContext error carried beside the refusal", err)
	}

	// The same store measures and reclaims nothing once accounting works: the
	// refusal only happened because the measurement failed.
	m.allocatedSize = original
	reclaimed, err := m.ReclaimForAdmission(context.Background(), cat, 1, "")
	if err != nil {
		t.Fatalf("a measurable store was refused: %v", err)
	}
	if len(reclaimed) != 0 {
		t.Fatalf("reclaimed %v on a store within its limits, want nothing", reclaimed)
	}
}
