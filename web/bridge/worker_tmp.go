package bridge

// worker_tmp.go owns the temp space a factory worker's host process builds in
// (factory-worker-tmp). A worker that inherits the daemon's environment writes
// its Go builds to the shared system temp dir, and a build killed mid-run — a
// worker stopped, a turn cancelled or stalled, a daemon restart — leaves its
// go-build directory behind for good: nothing reclaims it, and /tmp fills up
// until a verification step fails with no space left on device.
//
// So each factory worker gets a temp root of its own under the state
// directory, outside the checkout so a restack never sees it (R1), removed when
// its runtime ends for good (R2). Orphaned roots and stale, unreferenced
// go-build directories are reclaimed at daemon start and hourly (R3), and a
// worker turn that failed because a filesystem was full runs that sweep and is
// re-dispatched within the stall budget (R4).

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// workerTmpSweepInterval is how often the daemon reclaims worker temp space
// beyond the sweep it runs at start-up.
const workerTmpSweepInterval = time.Hour

// workerTmpGoBuildMaxAge is how old an unreferenced go-build directory under
// the system temp dir must be before the sweep reclaims it: a directory a build
// is about to use is fresh, while one a killed build left is never referenced
// by any process.
const workerTmpGoBuildMaxAge = 6 * time.Hour

// workerTmpRootFor names the folder that holds the temp roots of the workers of
// the daemon whose state is in stateDir: <base>/marshal-<uid>-<8 hex of stateDir>.
// It is short, so a unix socket opened under a worker's temp root fits the
// system's limit, and it differs between daemons, so neither sweeps the other's.
func workerTmpRootFor(base string, uid int, stateDir string) string {
	abs, err := filepath.Abs(stateDir)
	if err != nil {
		abs = stateDir
	}
	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	return filepath.Join(base, fmt.Sprintf("marshal-%d-%x", uid, sum[:4]))
}

// openWorkerTmpRoot makes root, or takes the one that is there, and answers it
// only when it is a real directory, owned by uid, that nobody else may enter.
func openWorkerTmpRoot(root string, uid int) error {
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("bridge: worker temp root %s is not a directory", root)
	}
	owner, ok := workerTmpRootOwner(fi)
	if !ok {
		return fmt.Errorf("bridge: cannot read the owner of worker temp root %s", root)
	}
	if owner != uid {
		return fmt.Errorf("bridge: worker temp root %s is owned by %d, not %d", root, owner, uid)
	}
	// Anything but 0700 is wrong: group or other bits let somebody else in,
	// and a missing owner bit leaves the owner unable to build under it.
	if perm := fi.Mode().Perm(); perm != 0o700 {
		if err := os.Chmod(root, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// UseShortWorkerTmp puts the workers' temp roots under base, "/var/tmp" in the
// daemon. When the folder cannot be made private the roots stay under the state
// directory, and the reason is logged once. Call it before the fleet starts.
func (f *Fleet) UseShortWorkerTmp(base string) {
	if base == "" || f.stateDir == "" {
		return
	}
	uid := os.Getuid()
	root := workerTmpRootFor(base, uid, f.stateDir)
	if err := openWorkerTmpRoot(root, uid); err != nil {
		slog.Default().Warn("webbridge: short worker temp root unavailable, using the state directory",
			"root", root, "err", err)
		return
	}
	f.workerTmpRoot = root
}

// workerTmpDir is the temp root a factory worker's host process builds in.
func (f *Fleet) workerTmpDir(agentID string) string {
	if f.workerTmpRoot != "" {
		return filepath.Join(f.workerTmpRoot, agentID)
	}
	return filepath.Join(f.stateDir, "tmp", agentID)
}

// workerTmpEnv returns os.Environ() with TMPDIR and GOTMPDIR pointing at dir,
// and says in workerAgentEnvVar that the worker's agent is to be given GOTMPDIR.
// The keys are appended, so they win over an inherited value: os/exec keeps
// the last value of a duplicated key.
func workerTmpEnv(dir string) []string {
	env := os.Environ()
	return append(env,
		"TMPDIR="+dir,
		"GOTMPDIR="+dir,
		workerAgentEnvVar+"=GOTMPDIR",
	)
}

// workerTmpRoots lists the folders that hold workers' temp roots: the short one
// when it is set, and always <stateDir>/tmp, so clean-up covers what the
// version before left behind (S4).
func (f *Fleet) workerTmpRoots() []string {
	if f.stateDir == "" {
		return nil
	}
	old := filepath.Join(f.stateDir, "tmp")
	if f.workerTmpRoot != "" && f.workerTmpRoot != old {
		return []string{f.workerTmpRoot, old}
	}
	return []string{old}
}

// removeWorkerTmp removes the agent's temp root in every place it can be; a
// missing root is not an error.
func (f *Fleet) removeWorkerTmp(agentID string) {
	if agentID == "" {
		return
	}
	for _, root := range f.workerTmpRoots() {
		if err := os.RemoveAll(filepath.Join(root, agentID)); err != nil {
			slog.Default().Warn("webbridge: remove worker temp dir failed", "agent", agentID, "root", root, "err", err)
		}
	}
}

// workerTmpSweep reclaims worker temp space: a root under any of the folders
// that hold workers' roots — the short one and <stateDir>/tmp — whose worker is
// not live, and a go-build directory directly under the system temp dir that is
// old and referenced by no process. referenced nil means the go-build part
// cannot be checked on this platform and is skipped.
type workerTmpSweep struct {
	roots      []string
	sysTmp     string
	maxAge     time.Duration // 6h for go-build dirs
	now        func() time.Time
	live       func(agentID string) bool
	referenced func(path string) bool
}

// run removes what it finds and reports how many entries and bytes it freed.
func (s workerTmpSweep) run() (removed int, bytes int64) {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	for _, root := range s.roots {
		if entries, err := os.ReadDir(root); err == nil {
			for _, entry := range entries {
				if !entry.IsDir() {
					continue
				}
				path := filepath.Join(root, entry.Name())
				if s.live != nil && s.live(entry.Name()) {
					// A live worker builds in its root: only the go-build
					// directories nothing references are reclaimed there.
					n, b := s.sweepGoBuild(path, now())
					removed += n
					bytes += b
					continue
				}
				size := sizeOnDisk(path)
				if err := os.RemoveAll(path); err != nil {
					continue
				}
				removed++
				bytes += size
			}
		}
	}
	if s.sysTmp != "" {
		n, b := s.sweepGoBuild(s.sysTmp, now())
		removed += n
		bytes += b
	}
	return removed, bytes
}

// sweepGoBuild removes the go-build directories directly under dir that are
// older than maxAge and referenced by no process. Without a referenced
// predicate the platform cannot check whether a directory is in use, so nothing
// is removed.
func (s workerTmpSweep) sweepGoBuild(dir string, now time.Time) (removed int, bytes int64) {
	if s.referenced == nil {
		return 0, 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	cutoff := now.Add(-s.maxAge)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "go-build") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if s.referenced(path) {
			continue
		}
		size := sizeOnDisk(path)
		if err := os.RemoveAll(path); err != nil {
			continue
		}
		removed++
		bytes += size
	}
	return removed, bytes
}

// sizeOnDisk sums the regular files under path. An unreadable directory
// reports what could be read, so a sweep still reclaims what it can.
func sizeOnDisk(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// workerTmpAgentLive reports whether the fleet may still be using an agent's
// temp root: the worker's runtime is in the fleet, or its agent record is a
// factory worker's that is not parked. A re-executed daemon sweeps before it
// reattaches, and a worker that kept its turn is reattached to its live
// process, so sweeping its root out from under it would leave the worker's
// builds with no temp dir at all (R2).
func (f *Fleet) workerTmpAgentLive(agentID string) bool {
	a, ok := f.ws.Agent(agentID)
	if !ok {
		return false
	}
	f.mu.Lock()
	_, running := f.runtimes[agentID]
	f.mu.Unlock()
	if running {
		return true
	}
	return a.FactoryItemID != "" && !a.FactoryParked
}

// SweepWorkerTmp reclaims worker temp space now: an orphaned root under any of
// the folders that hold workers' roots — the short one and <stateDir>/tmp —
// and a stale, unreferenced go-build directory under the system temp dir (R3).
func (f *Fleet) SweepWorkerTmp() (removed int, bytes int64) {
	return f.SweepWorkerTmpFor("")
}

// SweepWorkerTmpFor is SweepWorkerTmp plus the go-build directories under
// agentID's own root, for a worker whose turn failed because a filesystem was
// full (R4): the worker is idle and the next attempt keeps the root the retry
// builds in, so what the failed attempt left is reclaimed rather than the root.
// An empty agentID reclaims no worker's own root.
func (f *Fleet) SweepWorkerTmpFor(agentID string) (removed int, bytes int64) {
	sweep := workerTmpSweep{
		roots:      f.workerTmpRoots(),
		sysTmp:     os.TempDir(),
		maxAge:     workerTmpGoBuildMaxAge,
		now:        time.Now,
		live:       f.workerTmpAgentLive,
		referenced: procReferencedPaths(),
	}
	removed, bytes = sweep.run()
	if agentID != "" && sweep.referenced != nil {
		// A worker still running in the old place after an update builds
		// there, so its own root is reclaimed wherever it is (S4).
		now := time.Now()
		for _, root := range f.workerTmpRoots() {
			n, b := sweep.sweepGoBuild(filepath.Join(root, agentID), now)
			removed += n
			bytes += b
		}
	}
	return removed, bytes
}

// startWorkerTmpSweep reclaims worker temp space once now and every
// workerTmpSweepInterval until ctx is done. The first call wins: start-up
// recovery runs once per daemon.
func (f *Fleet) startWorkerTmpSweep(ctx context.Context) {
	f.workerTmpSweepOnce.Do(func() {
		go func() {
			f.logWorkerTmpSweep()
			f.stopWorkerLeftovers()
			ticker := time.NewTicker(workerTmpSweepInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-f.done:
					return
				case <-ticker.C:
					f.logWorkerTmpSweep()
					f.stopWorkerLeftovers()
				}
			}
		}()
	})
}

// logWorkerTmpSweep runs one sweep and logs what it removed.
func (f *Fleet) logWorkerTmpSweep() {
	removed, bytes := f.SweepWorkerTmp()
	if removed > 0 {
		slog.Default().Info("webbridge: swept worker temp space", "removed", removed, "bytes", bytes)
	}
}
