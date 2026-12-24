package snapshot

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// This file caches the measured size of each versioned (v2) workspace store so
// a whole-root usage pass re-measures only the stores that changed since they
// were measured.
//
// Why it exists, with the figure that forced it. usageWith walks every file of
// every workspace store underneath the snapshots root, and admission runs that
// pass on the pre-write capture path, which is bounded at five seconds
// (snapshotCaptureDeadline). On a machine holding a hundred-odd workspace
// stores (one per worktree a session ever captured into) that walk measured
// 14.6 s for 389k files / 5.7 GB, so every pre-write capture timed out during
// the measurement itself and no capture could ever be admitted. A capture
// changes exactly one workspace's store, so a pass that reuses an unchanged
// store's own earlier measurement pays for one store instead of all of them.
//
// What is reused is a MEASUREMENT, not an estimate: an entry is reused only
// for the same store directory, with the same manifest, generations and
// staging directory identities as when the measurement was taken, and only
// while it is younger than workspaceUsageTTL. Every mutation of a versioned
// store shows up in those identities:
//
//   - a capture replaces the manifest in the store directory before any object
//     is written (ReserveStaging) and again on publication (recordPublication,
//     ClearCapture, SealGeneration), so both the directory and the manifest
//     change;
//   - reconcile, reclaim and seal replace the manifest or remove generation
//     entries, which changes the manifest or the generations directory;
//   - capture scratch is created and removed under the staging directory.
//
// So a store that changed fails the fingerprint and is measured afresh. The
// TTL bounds staleness regardless, and forgetWorkspaceUsage clears the cache
// for the recovery commands that change stores outside the ordinary path.
//
// This is the versioned-store counterpart of measureLegacyStore, which has
// reused legacy measurements under the same reasoning for longer. The memory
// cache is per process; the file in usage_shared.go shares the same
// measurements with other processes.

// workspaceUsageTTL bounds how long one workspace store's measured usage is
// reused without being measured again. The fingerprint already detects every
// change the store makes, so the TTL only bounds how long an entry survives a
// change the fingerprint cannot see.
const workspaceUsageTTL = time.Hour

// workspaceUsageFingerprint is the set of file identities a versioned
// workspace store's size can change through. A nil identity means the entry
// was absent when the measurement was taken.
type workspaceUsageFingerprint struct {
	root        os.FileInfo
	manifest    os.FileInfo
	generations os.FileInfo
	staging     os.FileInfo
}

// same reports whether two fingerprints describe the same store in the same
// state.
func (f workspaceUsageFingerprint) same(g workspaceUsageFingerprint) bool {
	return sameFileInfo(f.root, g.root) && sameFileInfo(f.manifest, g.manifest) &&
		sameFileInfo(f.generations, g.generations) && sameFileInfo(f.staging, g.staging)
}

// sameFileInfo compares two optional file identities. A nil identity only
// matches another nil identity, so an entry that appeared or vanished is a
// change.
func sameFileInfo(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime()) || a.Mode() != b.Mode() {
		return false
	}
	return os.SameFile(a, b)
}

// workspaceUsageEntry is one cached workspace store measurement.
type workspaceUsageEntry struct {
	unit        int64
	fingerprint workspaceUsageFingerprint
	usage       Usage
	gens        *WorkspaceGenerations
	measuredAt  time.Time
}

// workspaceUsageCache is process-wide on purpose: a session builds its own
// snapshot service, and every one of those would otherwise pay the whole-store
// measurement once. Entries are keyed by the store's absolute path and carry
// their own fingerprint, so sharing them between sessions and managers cannot
// hand a caller a figure for a store it did not measure or that has changed.
var workspaceUsageCache struct {
	mu      sync.Mutex
	entries map[string]workspaceUsageEntry
}

// workspaceUsageMeasures counts how many workspace stores were actually
// walked rather than served from the cache. It exists so a test can prove
// reuse instead of inferring it from timings.
var workspaceUsageMeasures struct {
	mu sync.Mutex
	n  int
}

func countWorkspaceUsageMeasure() {
	workspaceUsageMeasures.mu.Lock()
	workspaceUsageMeasures.n++
	workspaceUsageMeasures.mu.Unlock()
}

func workspaceUsageMeasureCount() int {
	workspaceUsageMeasures.mu.Lock()
	defer workspaceUsageMeasures.mu.Unlock()
	return workspaceUsageMeasures.n
}

// workspaceFingerprintFor collects the change identities of the store at dir.
// A false second result means a path could not be examined, in which case the
// caller measures without caching rather than guessing that nothing changed.
func workspaceFingerprintFor(dir string) (workspaceUsageFingerprint, bool) {
	var fp workspaceUsageFingerprint
	stat := func(p string) (os.FileInfo, bool) {
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, true
		}
		if err != nil {
			return nil, false
		}
		return info, true
	}
	var ok bool
	if fp.root, ok = stat(dir); !ok {
		return workspaceUsageFingerprint{}, false
	}
	if fp.manifest, ok = stat(filepath.Join(dir, manifestFileName)); !ok {
		return workspaceUsageFingerprint{}, false
	}
	if fp.generations, ok = stat(filepath.Join(dir, generationsDirName)); !ok {
		return workspaceUsageFingerprint{}, false
	}
	if fp.staging, ok = stat(filepath.Join(dir, stagingDirName)); !ok {
		return workspaceUsageFingerprint{}, false
	}
	return fp, true
}

// copyWorkspaceGenerations returns a copy of a cached per-generation
// measurement, so a caller that sorts, annotates or retains the result cannot
// change what the next caller is served.
func copyWorkspaceGenerations(g *WorkspaceGenerations) *WorkspaceGenerations {
	if g == nil {
		return nil
	}
	c := *g
	c.Order = append([]string(nil), g.Order...)
	c.Unlisted = make([]*GenerationUsage, len(g.Unlisted))
	for i, gu := range g.Unlisted {
		if gu == nil {
			continue
		}
		cp := *gu
		c.Unlisted[i] = &cp
	}
	c.ByID = make(map[string]*GenerationUsage, len(g.ByID))
	for id, gu := range g.ByID {
		if gu == nil {
			c.ByID[id] = nil
			continue
		}
		cp := *gu
		c.ByID[id] = &cp
	}
	return &c
}

// lookupWorkspaceUsage returns the cached measurement of the store at path when
// one exists, was taken at the same allocation unit, is younger than
// workspaceUsageTTL, and the store still carries the fingerprint it was
// measured under.
func lookupWorkspaceUsage(path string, fp workspaceUsageFingerprint, unit int64, now time.Time) (Usage, *WorkspaceGenerations, bool) {
	workspaceUsageCache.mu.Lock()
	defer workspaceUsageCache.mu.Unlock()
	e, ok := workspaceUsageCache.entries[path]
	if !ok || e.unit != unit || now.Before(e.measuredAt) || now.Sub(e.measuredAt) >= workspaceUsageTTL {
		return Usage{}, nil, false
	}
	if !e.fingerprint.same(fp) {
		return Usage{}, nil, false
	}
	return e.usage, copyWorkspaceGenerations(e.gens), true
}

// storeWorkspaceUsage records one measured workspace store under the
// fingerprint it was measured with.
func storeWorkspaceUsage(path string, fp workspaceUsageFingerprint, unit int64, usage *Usage, gens *WorkspaceGenerations, now time.Time) {
	if usage == nil {
		return
	}
	workspaceUsageCache.mu.Lock()
	defer workspaceUsageCache.mu.Unlock()
	if workspaceUsageCache.entries == nil {
		workspaceUsageCache.entries = make(map[string]workspaceUsageEntry)
	}
	// Drop expired entries so a process that meets many short-lived stores
	// does not retain them forever.
	for k, e := range workspaceUsageCache.entries {
		if now.Sub(e.measuredAt) >= workspaceUsageTTL {
			delete(workspaceUsageCache.entries, k)
		}
	}
	workspaceUsageCache.entries[path] = workspaceUsageEntry{
		unit:        unit,
		fingerprint: fp,
		usage:       *usage,
		gens:        copyWorkspaceGenerations(gens),
		measuredAt:  now,
	}
}

// storeWorkspaceUsageAt records a measurement that was taken at measuredAt —
// the entry another process wrote to the shared file — without extending its
// life: the entry keeps the time it was actually measured.
func storeWorkspaceUsageAt(path string, fp workspaceUsageFingerprint, unit int64, usage *Usage, gens *WorkspaceGenerations, measuredAt time.Time) {
	if usage == nil {
		return
	}
	workspaceUsageCache.mu.Lock()
	defer workspaceUsageCache.mu.Unlock()
	if workspaceUsageCache.entries == nil {
		workspaceUsageCache.entries = make(map[string]workspaceUsageEntry)
	}
	workspaceUsageCache.entries[path] = workspaceUsageEntry{
		unit:        unit,
		fingerprint: fp,
		usage:       *usage,
		gens:        copyWorkspaceGenerations(gens),
		measuredAt:  measuredAt,
	}
}

// sharedUsagePass is the state one reusing usage pass carries while it walks
// the store: the measurements it loaded from the shared file, and whether it
// measured a store other than the active one (the only case in which the file
// is written back).
type sharedUsagePass struct {
	entries       map[string]sharedUsageEntry
	measuredOther bool
}

// forgetWorkspaceUsage drops every cached versioned-store measurement, so the
// next usage pass measures each workspace store again.
func forgetWorkspaceUsage() {
	workspaceUsageCache.mu.Lock()
	workspaceUsageCache.entries = nil
	workspaceUsageCache.mu.Unlock()
}

// forgetWorkspaceUsage is the manager-side spelling used alongside
// forgetLegacyUsage by the recovery commands. It also removes the shared
// measurement file; a missing file is not an error.
func (m *Manager) forgetWorkspaceUsage() {
	forgetWorkspaceUsage()
	if m == nil || m.dataDir == "" {
		return
	}
	if err := os.Remove(m.sharedUsagePath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be removed", "error", err)
		}
	}
}

// measureWorkspaceUsageForPass measures one versioned workspace store for a
// whole-root usage pass. When reuse is set and the store provably has not
// changed since it was measured, that store's earlier measurement is returned
// instead of walking it again (see the file comment).
//
// The earlier measurement is looked for in memory first, and then — when the
// pass carries one — in the shared file another process may have written. A
// match from the file is copied into memory with its original MeasuredAt, so
// passing between processes never extends its life.
//
// The returned Usage is the store directory's own measured aggregate — the
// same figure the whole-store walk used to contribute for it — and the returned
// WorkspaceGenerations is its per-generation breakdown.
func (m *Manager) measureWorkspaceUsageForPass(ctx context.Context, workspace, path string, info os.FileInfo, unit int64, reuse bool, shared *sharedUsagePass) (*Usage, *WorkspaceGenerations, error) {
	fp, fpOK := workspaceFingerprintFor(path)
	now := m.now()
	if reuse && fpOK {
		if usage, gens, hit := lookupWorkspaceUsage(path, fp, unit, now); hit {
			return &usage, gens, nil
		}
		if shared != nil {
			if e, ok := shared.entries[path]; ok && e.matches(fp, unit, now) {
				usage := e.Usage
				storeWorkspaceUsageAt(path, fp, unit, &usage, e.Gens, e.MeasuredAt)
				return &usage, copyWorkspaceGenerations(e.Gens), nil
			}
		}
	}
	countWorkspaceUsageMeasure()
	if reuse && shared != nil {
		// Walking a store other than the active one is what the shared file is
		// for: this pass has something new to write back.
		shared.measuredOther = true
	}

	inv, u, err := m.inventoryTree(ctx, path, info, StoreKindWorkspace, workspace, unit)
	if err != nil {
		return nil, nil, err
	}
	gens, err := m.measureWorkspaceGenerations(ctx, workspace, inv)
	if err != nil {
		return nil, nil, err
	}
	if fpOK {
		// Fingerprint again AFTER the walk: the entry records the state the
		// measurement describes, so a store that changed while it was walked
		// is left uncached rather than stored under a stale identity.
		if after, ok := workspaceFingerprintFor(path); ok && after.same(fp) {
			storeWorkspaceUsage(path, fp, unit, u, gens, m.now())
		}
	}
	return u, gens, nil
}

// sharedUsageEntriesForPass merges what a pass loaded from the shared file with
// what this process knows, dropping expired entries and stores that are gone.
func (m *Manager) sharedUsageEntriesForPass(shared *sharedUsagePass) map[string]sharedUsageEntry {
	now := m.now()
	out := make(map[string]sharedUsageEntry, len(shared.entries))
	expired := func(at time.Time) bool {
		return now.Before(at) || now.Sub(at) >= workspaceUsageTTL
	}
	for path, e := range shared.entries {
		if expired(e.MeasuredAt) {
			continue
		}
		out[path] = e
	}
	workspaceUsageCache.mu.Lock()
	for path, e := range workspaceUsageCache.entries {
		if expired(e.measuredAt) {
			continue
		}
		out[path] = sharedUsageEntryFor(e.fingerprint, e.unit, e.usage, e.gens, e.measuredAt)
	}
	workspaceUsageCache.mu.Unlock()
	for path := range out {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			delete(out, path)
		}
	}
	return out
}

// measureV2Store measures the versioned store root entry by entry: the root's
// own directory metadata, every entry beneath it, and one usage measurement per
// workspace store. Under o.reuseWorkspaceUsage a workspace store whose
// fingerprint shows it has not changed is reused from its earlier measurement;
// every other store is measured fresh.
//
// It replaces a single recursive inventory of the whole versioned tree, which
// could not reuse anything: its numbers are the same, summed the same way.
func (m *Manager) measureV2Store(ctx context.Context, root string, rootInfo os.FileInfo, unit int64, o usageOptions, out *StoreUsage) (*Usage, error) {
	u := &Usage{Path: root, Kind: StoreKindWorkspace, Workspace: v2DirName}
	dirAllocated, err := m.allocatedBytes(root, rootInfo, unit)
	if err != nil {
		return nil, err
	}
	// Matches measureTreeWith, which produced this total before: a directory's
	// logical length is its own allocated metadata.
	u.Allocated, u.Logical, u.DirBytes, u.Dirs = dirAllocated, dirAllocated, dirAllocated, 1

	entries, err := readDirNoFollow(root)
	if err != nil {
		return nil, m.storeError(ReasonUnreadableFile, root, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		path := filepath.Join(root, name)
		info, err := lsEntryInfo(root, entry)
		if err != nil {
			return nil, m.storeError(ReasonUnreadableFile, path, err)
		}
		var sub *Usage
		if validWorkspaceID(name) && info.IsDir() {
			var gens *WorkspaceGenerations
			// The active workspace is the store the caller is about to change,
			// so it is always measured fresh; only stores that are not being
			// written are eligible for reuse.
			reuse := o.reuseWorkspaceUsage && name != o.activeWorkspace
			sub, gens, err = m.measureWorkspaceUsageForPass(ctx, name, path, info, unit, reuse, o.shared)
			if err != nil {
				return nil, err
			}
			if out.Generations == nil {
				out.Generations = make(map[string]*WorkspaceGenerations)
			}
			out.Generations[name] = gens
		} else if info.IsDir() {
			sub, err = m.measureTree(path, info, StoreKindWorkspace, v2DirName, unit)
		} else {
			sub, err = m.measure(path, info, StoreKindWorkspace, v2DirName, unit)
		}
		if err != nil {
			return nil, err
		}
		if u.Allocated, err = addInt64(u.Allocated, sub.Allocated); err != nil {
			return nil, err
		}
		if u.Logical, err = addInt64(u.Logical, sub.Logical); err != nil {
			return nil, err
		}
		if u.DirBytes, err = addInt64(u.DirBytes, sub.DirBytes); err != nil {
			return nil, err
		}
		u.Dirs += sub.Dirs
		u.Files += sub.Files
	}
	return u, nil
}
