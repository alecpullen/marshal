package bridge

// thread_sources.go keeps the clean copies of projects that threads read. A
// copy is one commit's files, is never changed after it is made, and is shared
// by every thread that reads that commit:
// <state>/threads/sources/<project id>/<commit>/<folder name>.

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const threadSourcesSubpath = "threads/sources"

// threadSources keeps the clean copies of projects that threads read. A copy
// is one commit's files, is never changed after it is made, and is shared by
// every thread that reads that commit:
// <state>/threads/sources/<project id>/<commit>/<folder name>.
type threadSources struct {
	fleet *Fleet
	dir   string
	now   func() time.Time
	mu    sync.Mutex
}

// newThreadSources builds the source store beside the thread store and clears
// any half-made copy an earlier process left behind.
func newThreadSources(fleet *Fleet) *threadSources {
	now := time.Now
	dir := ""
	if fleet != nil {
		if fleet.clock != nil {
			now = fleet.clock
		}
		if fleet.stateDir != "" {
			dir = filepath.Join(fleet.stateDir, filepath.FromSlash(threadSourcesSubpath))
		}
	}
	ts := &threadSources{fleet: fleet, dir: dir, now: now}
	ts.removeTempDirs()
	return ts
}

// removeTempDirs removes leftover temporary copy folders under the sources
// directory, never following links.
func (ts *threadSources) removeTempDirs() {
	if ts == nil || ts.dir == "" {
		return
	}
	_ = filepath.WalkDir(ts.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() && p != ts.dir && strings.HasPrefix(d.Name(), ".") && strings.HasSuffix(d.Name(), ".tmp") {
			_ = os.RemoveAll(p)
			return filepath.SkipDir
		}
		return nil
	})
}

// rootFor is the folder a thread should read for one project: a clean copy of
// the branch the factory builds from, or root itself when the project has no
// registered repository or no copy could be made. It never returns an error:
// a thread must start without the network. A failure is logged with its cause.
func (ts *threadSources) rootFor(ctx context.Context, projectID, root string) string {
	if ts == nil || ts.fleet == nil || ts.fleet.ws == nil || ts.fleet.git == nil || ts.dir == "" {
		return root
	}
	repoID := ts.fleet.projectRepoID(root)
	if repoID == "" {
		return root
	}
	repo, ok := ts.fleet.ws.Repo(repoID)
	if !ok || repo.URL == "" {
		return root
	}
	if projectID == "" {
		projectID = repoID
	}
	folder := filepath.Base(filepath.Clean(root))
	if folder == "" || folder == "." || folder == string(filepath.Separator) {
		return root
	}

	// The branch the factory builds from: the project's factory default
	// target, else the repository's branch, else the mirror's head.
	branch := ""
	if ps := ts.fleet.ws.ProjectSettingsFor(root); ps.FactoryDefaults != nil {
		branch = strings.TrimSpace(ps.FactoryDefaults.TargetBranch)
	}
	if branch == "" {
		branch = strings.TrimSpace(repo.Branch)
	}

	// Refresh the mirror before taking mu: fetching is slow and must not block
	// a copy another thread is reading.
	fetchCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var (
		mirror   string
		fetchErr error
	)
	if ts.fleet.creds == nil {
		fetchErr = errors.New("credential store unavailable")
	} else {
		cred, credErr := ts.fleet.creds.Resolve(fetchCtx, DefaultOwnerID, repo.CredRef)
		if credErr != nil {
			fetchErr = credErr
		} else {
			mirror, fetchErr = ts.fleet.git.EnsureMirrorCapped(fetchCtx, ts.fleet.stateDir, repo.URL, cred, ts.fleet.limits.MaxCloneMB<<20)
		}
	}
	if fetchErr != nil {
		slog.Default().Warn("webbridge: thread source mirror could not be refreshed", "project", root, "err", fetchErr)
		if existing := ts.newestCopy(projectID, folder); existing != "" {
			return existing
		}
		return root
	}
	if branch == "" {
		head, err := ts.fleet.git.mirrorHead(mirror)
		if err != nil {
			slog.Default().Warn("webbridge: thread source mirror head could not be read", "project", root, "err", err)
			if existing := ts.newestCopy(projectID, folder); existing != "" {
				return existing
			}
			return root
		}
		branch = strings.TrimSpace(head)
	}
	// A branch is resolved through refs/heads/, so a tag of the same name
	// cannot stand in for the branch the factory builds from.
	rev := branch
	if !plannerCommitPattern.MatchString(branch) {
		rev = "refs/heads/" + branch
	}
	commitOut, err := ts.fleet.git.runCtx(fetchCtx, mirror, Credential{Kind: "none"}, "rev-parse", "--verify", rev+"^{commit}")
	if err != nil {
		slog.Default().Warn("webbridge: thread source branch could not be resolved", "project", root, "branch", branch, "output", string(commitOut), "err", err)
		if existing := ts.newestCopy(projectID, folder); existing != "" {
			return existing
		}
		return root
	}
	commit := strings.TrimSpace(string(commitOut))
	if !isCommitID(commit) {
		slog.Default().Warn("webbridge: thread source branch resolved to an unexpected value", "project", root, "branch", branch, "commit", commit)
		if existing := ts.newestCopy(projectID, folder); existing != "" {
			return existing
		}
		return root
	}

	ts.mu.Lock()
	defer ts.mu.Unlock()
	commitDir := filepath.Join(ts.dir, projectID, commit)
	finalDir := filepath.Join(commitDir, folder)
	if info, err := os.Stat(finalDir); err == nil && info.IsDir() {
		return finalDir
	}
	if err := os.MkdirAll(filepath.Join(ts.dir, projectID), 0o700); err != nil {
		slog.Default().Warn("webbridge: thread source folder could not be created", "project", root, "err", err)
		return root
	}
	// The temp folder already ends in .tmp, so a process that dies during a
	// clone leaves a folder the sweep and prune rules recognise as temporary.
	tmpDir, err := os.MkdirTemp(filepath.Join(ts.dir, projectID), "."+commit+".*.tmp")
	if err != nil {
		slog.Default().Warn("webbridge: thread source temp folder could not be created", "project", root, "err", err)
		return root
	}
	clonePath := filepath.Join(tmpDir, folder)
	if _, err := ts.fleet.git.cloneTree(clonePath, mirror, repo.URL, commit, false); err != nil {
		_ = os.RemoveAll(tmpDir)
		slog.Default().Warn("webbridge: thread source copy could not be made", "project", root, "commit", commit, "err", err)
		if existing := ts.newestCopyLocked(projectID, folder); existing != "" {
			return existing
		}
		return root
	}
	if err := os.Rename(tmpDir, commitDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		if info, serr := os.Stat(finalDir); serr == nil && info.IsDir() {
			return finalDir
		}
		slog.Default().Warn("webbridge: thread source copy could not be put in place", "project", root, "commit", commit, "err", err)
		if existing := ts.newestCopyLocked(projectID, folder); existing != "" {
			return existing
		}
		return root
	}
	return finalDir
}

// isCommitID reports whether s looks like a full object id: hex only and long
// enough that it cannot escape its folder.
func isCommitID(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// newestCopy answers the newest existing copy for one project, or empty.
func (ts *threadSources) newestCopy(projectID, folder string) string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.newestCopyLocked(projectID, folder)
}

// newestCopyLocked is newestCopy with mu held.
func (ts *threadSources) newestCopyLocked(projectID, folder string) string {
	projectDir := filepath.Join(ts.dir, projectID)
	entries, err := os.ReadDir(projectDir)
	if err != nil {
		return ""
	}
	newest := ""
	var newestMod time.Time
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(projectDir, entry.Name(), folder)
		info, err := os.Lstat(candidate)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if newest == "" || info.ModTime().After(newestMod) {
			newest = candidate
			newestMod = info.ModTime()
		}
	}
	return newest
}

// prune removes copies that no path in keep names, that are not their
// project's newest, and that were made more than a day ago.
func (ts *threadSources) prune(keep map[string]bool) {
	if ts == nil || ts.dir == "" {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	cleanDir := filepath.Clean(ts.dir)
	projects, err := os.ReadDir(cleanDir)
	if err != nil {
		return
	}
	cutoff := ts.now().Add(-24 * time.Hour)
	for _, project := range projects {
		if project.Type()&os.ModeSymlink != 0 || !project.IsDir() {
			continue
		}
		projectDir := filepath.Join(cleanDir, project.Name())
		if !withinSourceDir(cleanDir, projectDir) {
			continue
		}
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		type copyDir struct {
			path string
			mod  time.Time
		}
		var copies []copyDir
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
				continue
			}
			if strings.HasPrefix(entry.Name(), ".") && strings.HasSuffix(entry.Name(), ".tmp") {
				continue
			}
			path := filepath.Join(projectDir, entry.Name())
			info, err := os.Lstat(path)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			copies = append(copies, copyDir{path: path, mod: info.ModTime()})
		}
		if len(copies) == 0 {
			continue
		}
		newest := copies[0]
		for _, c := range copies[1:] {
			if c.mod.After(newest.mod) || (c.mod.Equal(newest.mod) && c.path > newest.path) {
				newest = c
			}
		}
		for _, c := range copies {
			if c.path == newest.path {
				continue
			}
			if !c.mod.Before(cutoff) {
				continue
			}
			if sourceKept(c.path, keep) {
				continue
			}
			if !withinSourceDir(cleanDir, c.path) {
				continue
			}
			if err := os.RemoveAll(c.path); err != nil {
				slog.Default().Warn("webbridge: a thread source copy could not be pruned", "path", c.path, "err", err)
			}
		}
	}
}

// withinSourceDir reports whether path is strictly inside dir.
func withinSourceDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

// sourceKept reports whether any path in keep names dir or something under it.
func sourceKept(dir string, keep map[string]bool) bool {
	clean := filepath.Clean(dir)
	for p := range keep {
		if p == "" {
			continue
		}
		cp := filepath.Clean(p)
		if cp == clean || strings.HasPrefix(cp, clean+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
