package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// diskUsage is a snapshot of how much disk the state directory consumes,
// split between git mirrors (repos) and agent working trees (work).
type diskUsage struct {
	Repos      int64
	Work       int64
	Total      int64
	MeasuredAt time.Time
}

// measureDisk walks the repos and work subtrees of stateDir and sums the
// size of every file. A missing subtree contributes zero rather than
// erroring — a fresh install has neither, and the fleet UI must still be
// able to show a zero figure.
func measureDisk(stateDir string) (diskUsage, error) {
	var d diskUsage
	d.MeasuredAt = time.Now()

	repos, err := sumTree(filepath.Join(stateDir, "repos"))
	if err != nil {
		return d, err
	}
	work, err := sumTree(filepath.Join(stateDir, "work"))
	if err != nil {
		return d, err
	}
	d.Repos = repos
	d.Work = work
	d.Total = repos + work
	return d, nil
}

// sumTree returns the total size in bytes of every regular file under
// root. A root that does not exist contributes zero.
func sumTree(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, de fs.DirEntry, err error) error {
		if err != nil {
			// A missing root is not an error; anything else is.
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if de.Type().IsRegular() {
			info, ierr := de.Info()
			if ierr != nil {
				return ierr
			}
			total += info.Size()
		}
		return nil
	})
	return total, err
}

// diskUsage returns the cached disk usage for the fleet's state
// directory, measuring it on first call and after every invalidation.
func (f *Fleet) diskUsage() diskUsage {
	f.diskCacheMu.Lock()
	defer f.diskCacheMu.Unlock()
	if f.diskCacheOK {
		return f.diskCache
	}
	d, err := measureDisk(f.stateDir)
	if err != nil {
		// A measurement failure leaves the cache invalid so the next
		// call retries; return a zero snapshot rather than blocking the
		// fleet UI on an error.
		return diskUsage{MeasuredAt: time.Now()}
	}
	f.diskCache = d
	f.diskCacheOK = true
	return d
}

// invalidateDisk drops the cached disk usage so the next call to
// diskUsage re-measures. It is called after any prune or tree removal.
func (f *Fleet) invalidateDisk() {
	f.diskCacheMu.Lock()
	f.diskCacheOK = false
	f.diskCacheMu.Unlock()
}

// mirrorDirForSource resolves the mirror directory a git source maps
// to: a registered repo's URL when the ref names one, else the ref
// itself (a raw URL). Prune, for a persisted record, and Spawn, before
// the record exists, both go through here, so the two can never
// disagree about which directory protects a spawn.
func (f *Fleet) mirrorDirForSource(sourceRef string) string {
	url := sourceRef
	if r, ok := f.ws.Repo(sourceRef); ok {
		url = r.URL
	}
	return mirrorDir(f.stateDir, url)
}

// liveMirrors is the set of mirror directories some agent still depends
// on.
//
// Membership is by PERSISTED agent, not by live runtime: a paused agent
// has no runtime but its workspace and its history are still there, and
// pruning its mirror would strand it. A spawn mid-preparation has no
// record yet, so inFlight — the provisioning snapshot Prune took — is
// unioned in; its mirror would otherwise be reclaimable for the whole
// clone.
func (f *Fleet) liveMirrors(inFlight map[string]string) map[string]bool {
	live := make(map[string]bool)
	for _, a := range f.ws.Agents() {
		if a.SourceKind != "git" {
			continue
		}
		live[f.mirrorDirForSource(a.SourceRef)] = true
	}
	for _, mirror := range inFlight {
		live[mirror] = true
	}
	return live
}

// legacyPlannerTree is one tree an earlier Marshal's planner left behind: the
// workspace its record names, and the record's own path.
type legacyPlannerTree struct {
	WorkspaceID string
	Record      string
}

// legacyPlannerTrees reads the planner records a previous version of the bridge
// wrote under <state>/planners and answers the trees they name whose state is
// not "ended". unreadable reports a record this bridge could not read: such a
// record may own any tree under work/, so no tree there is safe to reclaim.
//
// Nothing here removes anything. A record's tree may hold edits nobody handed
// off, and the routes that served it (`/api/planners`) are gone, so the person
// is the only one who can say what to do with it.
func legacyPlannerTrees(stateDir string) (trees []legacyPlannerTree, unreadable bool) {
	dir := filepath.Join(stateDir, plannerDirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false
		}
		return nil, true
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		record := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(record)
		if err != nil {
			unreadable = true
			continue
		}
		var rec struct {
			WorkspaceID string `json:"workspaceId"`
			State       string `json:"state"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			unreadable = true
			continue
		}
		// An ended planner left nothing to keep, and a record naming no tree
		// protects none. Anything else is kept, whatever it claims.
		if rec.State == legacyPlannerEnded || rec.WorkspaceID == "" {
			continue
		}
		trees = append(trees, legacyPlannerTree{WorkspaceID: rec.WorkspaceID, Record: record})
	}
	sort.Slice(trees, func(i, j int) bool { return trees[i].WorkspaceID < trees[j].WorkspaceID })
	return trees, unreadable
}

// legacyPlannerEnded is the one state a planner record can be in that leaves no
// tree worth keeping.
const legacyPlannerEnded = "ended"

// pruneLegacyPlannerTrees reports the work directories an old planner's records
// keep, and whether an unreadable record means none of them may be reclaimed.
func pruneLegacyPlannerTrees(stateDir string) (keep map[string]bool, all bool) {
	trees, unreadable := legacyPlannerTrees(stateDir)
	keep = make(map[string]bool, len(trees))
	for _, tree := range trees {
		keep[tree.WorkspaceID] = true
	}
	return keep, unreadable
}

// logLegacyPlannerTrees names each tree an old planner left, once, when the
// bridge starts. It is a person's decision what to do with one: its routes are
// gone, so nothing else will mention it again.
func (f *Fleet) logLegacyPlannerTrees() {
	trees, unreadable := legacyPlannerTrees(f.stateDir)
	for _, tree := range trees {
		slog.Warn("webbridge: kept an old planner's tree; its edits were never handed off",
			"path", workspaceDirFor(f.stateDir, tree.WorkspaceID), "record", tree.Record)
	}
	if unreadable {
		slog.Warn("webbridge: an old planner record could not be read; no work tree was reclaimed",
			"dir", filepath.Join(f.stateDir, "work"))
	}
}

// Prune removes state no agent depends on and reports the bytes
// reclaimed.
//
// It removes only two things: mirrors no persisted agent resolves to,
// and work directories whose agent is gone from the workspace. It never
// stops an agent and never removes a live agent's workspace — reclaiming
// a gigabyte is not worth destroying an hour of work. A spawn still
// provisioning counts as live for both: its mirror and its tree are on
// disk before its record is, and the in-flight set covers that span.
//
// The AuditPrune record and the disk-cache invalidation happen on every
// exit path, partial failures included: a prune that reclaimed bytes
// and then hit an error is still a destructive action worth recording,
// and the cached total must not outlive the bytes that actually left.
// Callers are serialized by pruneMu, so two prunes never race each
// other through the same tree.
func (f *Fleet) Prune() (reclaimed int64, err error) {
	f.pruneMu.Lock()
	defer f.pruneMu.Unlock()

	// A prune that reclaims some bytes and then fails is still a
	// destructive action worth recording, and the cached disk total
	// must not outlive the bytes that actually left. The defer covers
	// the early error returns, which previously skipped both.
	defer func() {
		f.invalidateDisk()
		f.auditf(AuditEvent{Event: AuditPrune, Bytes: reclaimed})
	}()

	// In-flight spawns hold state no record explains yet; union them
	// into both liveness sets so this prune — which may be the spawn's
	// own, via enforceDisk — cannot reclaim what it is still building.
	// The snapshot is copied under provMu and released before any walk:
	// provMu is a leaf, so taking it while already holding pruneMu is
	// the only nesting it ever appears in. The walk is longer than the
	// snapshot is current, so each directory is checked against the
	// in-flight set again as it is deleted.
	inFlight := f.provisioningSnapshot()
	live := f.liveMirrors(inFlight)
	for dir := range f.workspaceMountedMirrors() {
		live[dir] = true
	}
	liveAgents := make(map[string]bool)
	for _, a := range f.ws.Agents() {
		liveAgents[a.ID] = true
	}
	for id := range inFlight {
		liveAgents[id] = true
	}

	// Prune unreferenced mirrors.
	reposDir := filepath.Join(f.stateDir, "repos")
	if entries, err := os.ReadDir(reposDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dir := filepath.Join(reposDir, entry.Name())
			if live[dir] || f.isProvisioningMirror(dir) {
				continue
			}
			n, err := removeTree(dir)
			if err != nil {
				return reclaimed, fmt.Errorf("prune mirror %s: %w", dir, err)
			}
			reclaimed += n
		}
	}

	// Prune orphaned work directories.
	//
	// A tree an old planner left is kept: it may hold edits nobody handed off,
	// and the Studio can no longer reach it. A record this bridge cannot read
	// keeps everything in work/ that no agent owns, because such a record may
	// name any of them.
	legacyTrees, unreadableLegacy := pruneLegacyPlannerTrees(f.stateDir)
	workDir := filepath.Join(f.stateDir, "work")
	if entries, err := os.ReadDir(workDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dir := filepath.Join(workDir, entry.Name())
			agentID := entry.Name()
			// Asked again per entry: the snapshot above is older than this
			// walk, and a spawn that registered after it has a tree on disk
			// this very listing can see. Removing that tree is how a prune
			// turned a spawn's `git clone` into exit 128 under load.
			if liveAgents[agentID] || f.isProvisioning(agentID) {
				continue
			}
			if unreadableLegacy || legacyTrees[agentID] {
				continue
			}
			n, err := removeTree(dir)
			if err != nil {
				return reclaimed, fmt.Errorf("prune work dir %s: %w", dir, err)
			}
			reclaimed += n
		}
	}

	return reclaimed, nil
}

// removeTree removes a directory tree and returns the total size in
// bytes of the regular files it contained.
func removeTree(path string) (int64, error) {
	var size int64
	err := filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return size, os.RemoveAll(path)
}
