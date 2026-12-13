package snapshot

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"log/slog"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

// serviceTrackedPaths lists the paths in a published snapshot, using Git itself
// against the generation that retains the hash. It is the new-path equivalent
// of the old `svc.runGitOut("ls-tree", …)`: the assertion is about what Git
// reads out of the STORE, not about Marshal's own bookkeeping.
func serviceTrackedPaths(t *testing.T, svc *Service, hash string) []string {
	t.Helper()
	m, err := NewManager(svc.DataDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	cat, err := m.Catalog(svc.Workspace())
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	dir := generationHolding(t, m, cat, hash)
	out, err := m.gitOutput(context.Background(), dir, "ls-tree", "-r", "--name-only", "-z", hash)
	if err != nil {
		t.Fatalf("ls-tree: %v", err)
	}
	return splitNULPaths(string(out))
}

// splitNULPaths splits a NUL-delimited path list, dropping the trailing empty
// element. NUL delimiters are used because a path may legitimately contain a
// newline, which a newline-delimited listing would split in two.
func splitNULPaths(s string) []string {
	s = strings.TrimSuffix(s, "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

// generationHolding finds the generation directory whose refs name hash.
func generationHolding(t *testing.T, m *Manager, cat *Catalog, hash string) string {
	t.Helper()
	man, err := cat.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if man == nil {
		t.Fatal("workspace has no manifest")
	}
	for i := range man.Generations {
		id := man.Generations[i].ID
		exists, err := cat.RefExists(context.Background(), id, hash)
		if err != nil {
			continue
		}
		if !exists {
			continue
		}
		dir, err := cat.GenerationDir(id)
		if err != nil {
			t.Fatalf("GenerationDir: %v", err)
		}
		return dir
	}
	t.Fatalf("no generation retains snapshot %s", hash)
	return ""
}

func requireServiceGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
}

// A capture through the Service publishes a real snapshot and returns its hash.
func TestService_TrackReturnsHash(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}
	if !validObjectHash(hash) {
		t.Fatalf("Track returned %q, which is not an object id", hash)
	}
}

// A service reports its next capture as cold until one has published, so the
// agent can give a workspace's first capture a longer bound. A failed capture
// leaves it cold; a disabled service is never cold, because it never captures.
func TestService_ColdCaptureUntilFirstPublish(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	svc := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())
	if !svc.ColdCapture() {
		t.Fatal("a service that has captured nothing is not cold")
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.Track(cancelled); err == nil {
		t.Fatal("a capture under a cancelled context succeeded")
	}
	if !svc.ColdCapture() {
		t.Fatal("a failed capture warmed the service")
	}

	if _, err := svc.Track(context.Background()); err != nil {
		t.Fatalf("Track: %v", err)
	}
	if svc.ColdCapture() {
		t.Fatal("a service that has published a snapshot is still cold")
	}

	disabled := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())
	disabled.enabled = false
	if disabled.ColdCapture() {
		t.Fatal("a disabled service reports a cold capture")
	}
}

// Diff compares the snapshot against the live work tree and reports the change.
func TestService_DiffShowsChange(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("world"), 0644); err != nil {
		t.Fatal(err)
	}

	diff, err := svc.Diff(context.Background(), hash)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(diff, "-hello") || !strings.Contains(diff, "+world") {
		t.Fatalf("diff missing expected content: %s", diff)
	}
}

// Restore puts the snapshot's content back and leaves extra files alone.
func TestService_RestoreReverts(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("world"), 0644); err != nil {
		t.Fatal(err)
	}
	// A file the snapshot never saw. Restoring must not delete it: the snapshot
	// records the paths it captured, not the absence of every other path.
	extra := filepath.Join(dir, "extra.txt")
	if err := os.WriteFile(extra, []byte("keep me"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := svc.Restore(context.Background(), hash); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("expected 'hello', got %q", string(data))
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatalf("Restore removed a file the snapshot never contained: %v", err)
	}
}

// MaxFileBytes still excludes a statically oversized file, and the exclusion is
// asserted through Git reading the published snapshot.
func TestService_ExcludesLargeFile(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "large.bin"), make([]byte, 100), 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(t.TempDir(), dir, 50, []string{}, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	files := serviceTrackedPaths(t, svc, hash)
	joined := strings.Join(files, "\n")
	if strings.Contains(joined, "large.bin") {
		t.Fatalf("large.bin should not be in snapshot, got: %v", files)
	}
	if !strings.Contains(joined, "small.txt") {
		t.Fatalf("small.txt should be in snapshot, got: %v", files)
	}
}

// A snapshot must never change the project's own Git state.
func TestService_DoesNotTouchProjectGit(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	// init project repo
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", dir, "config", "user.email", "test@example.com").Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", dir, "config", "user.name", "Test").Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", dir, "add", "-A").Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", dir, "commit", "-m", "init").Run(); err != nil {
		t.Fatal(err)
	}

	statusBefore, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if err != nil {
		t.Fatal(err)
	}

	svc := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())
	if _, err := svc.Track(context.Background()); err != nil {
		t.Fatalf("Track: %v", err)
	}

	statusAfter, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(statusBefore) != string(statusAfter) {
		t.Fatalf("project git status changed after snapshot: before=%q after=%q", statusBefore, statusAfter)
	}
}

// Gitignored files never enter a snapshot, however large or small.
func TestService_ExcludesGitignoredFiles(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".marshal\n/marshal\n*.log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".marshal"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".marshal", "marshal.db"), make([]byte, 100), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "marshal"), make([]byte, 100), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.log"), make([]byte, 100), 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(t.TempDir(), dir, 50, []string{}, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	files := serviceTrackedPaths(t, svc, hash)
	joined := strings.Join(files, "\n")
	for _, ignored := range []string{".marshal/marshal.db", "marshal", "app.log"} {
		if strings.Contains(joined, ignored) {
			t.Fatalf("%s should not be in snapshot, got: %v", ignored, files)
		}
	}
	if !strings.Contains(joined, "tracked.txt") {
		t.Fatalf("tracked.txt should be in snapshot, got: %v", files)
	}
}

// Prune reclaims the generation whose snapshots have all expired, and the hash
// then stops being retained.
func TestService_Prune(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// Wait so the snapshot commit is older than the prune cutoff.
	time.Sleep(1100 * time.Millisecond)

	if err := svc.Prune(context.Background(), 0); err != nil {
		t.Fatalf("Prune: %v", err)
	}

	// The expired generation is gone whole, and the hash is no longer
	// retained: looking it up must now fail rather than produce a diff.
	if _, err := svc.Diff(context.Background(), hash); err == nil {
		t.Fatal("Diff succeeded for a hash whose generation was reclaimed")
	}
	// No generation directory survives, which is what makes the bytes actually
	// free: a retained directory would keep the objects on disk.
	entries, err := os.ReadDir(filepath.Join(svc.StoreDir(), generationsDirName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read generations dir: %v", err)
	}
	for _, e := range entries {
		t.Fatalf("prune left generation directory %s behind", e.Name())
	}
}

// A disabled service captures nothing AND creates nothing: an empty store left
// behind by a disabled session is storage the user never asked for.
func TestService_DisabledCreatesNothing(t *testing.T) {
	requireServiceGit(t)

	dataDir := t.TempDir()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(dataDir, dir, 2_000_000, []string{}, testLogger())
	svc.enabled = false

	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("disabled Track: %v", err)
	}
	if hash != "" {
		t.Fatalf("disabled Track returned a hash %q", hash)
	}
	if _, err := os.Lstat(filepath.Join(dataDir, snapshotsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a disabled service created the snapshot store: %v", err)
	}
}

// A service reports the identity of the store captures actually use: a real
// path and an owned symlink to it must agree, a path that no longer exists keeps
// its absolute spelling, and the getters must never create the store they name.
func TestServiceCanonicalAndSymlinkIdentityAgree(t *testing.T) {
	requireServiceGit(t)

	parent := t.TempDir()
	real := filepath.Join(parent, "workspace")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(real, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatalf("write workspace file: %v", err)
	}
	link := filepath.Join(parent, "workspace-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink workspace: %v", err)
	}

	dataDir := t.TempDir()
	realSvc := New(dataDir, real, 2_000_000, nil, testLogger())
	linkSvc := New(dataDir, link, 2_000_000, nil, testLogger())

	// The getters report an identity; they do not create the store it names.
	if _, err := os.Lstat(filepath.Join(dataDir, snapshotsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the identity getters created the snapshot store: %v", err)
	}

	m, err := NewManager(dataDir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	cat, err := m.CatalogForRoot(real)
	if err != nil {
		t.Fatalf("CatalogForRoot(real): %v", err)
	}
	linkCat, err := m.CatalogForRoot(link)
	if err != nil {
		t.Fatalf("CatalogForRoot(link): %v", err)
	}
	if got := linkCat.Root(); got != cat.Root() {
		t.Fatalf("CatalogForRoot disagrees between a real path and its symlink: %q vs %q", got, cat.Root())
	}

	for name, svc := range map[string]*Service{"real path": realSvc, "symlink": linkSvc} {
		if got := svc.Workspace(); got != cat.Workspace() {
			t.Fatalf("%s Workspace() = %q, want the manager's catalog workspace %q", name, got, cat.Workspace())
		}
		if got := svc.StoreDir(); got != cat.Root() {
			t.Fatalf("%s StoreDir() = %q, want the manager's catalog root %q", name, got, cat.Root())
		}
	}

	// A path that does not exist keeps its absolute/clean spelling: there is
	// nothing to resolve, and the getters still succeed without creating a store.
	absentDataDir := t.TempDir()
	absent := filepath.Join(parent, "gone")
	absentSvc := New(absentDataDir, absent, 2_000_000, nil, testLogger())
	absentID := WorkspaceHashFor(absent)
	if got := absentSvc.Workspace(); got != absentID {
		t.Fatalf("absent Workspace() = %q, want the absolute/clean hash %q", got, absentID)
	}
	if got, want := absentSvc.StoreDir(), filepath.Join(absentDataDir, snapshotsDirName, v2DirName, absentID); got != want {
		t.Fatalf("absent StoreDir() = %q, want %q", got, want)
	}
	if _, err := os.Lstat(filepath.Join(absentDataDir, snapshotsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the identity getters created a snapshot store for an absent path: %v", err)
	}

	// Captures through either alias must land in that one active store.
	ctx := context.Background()
	first, err := realSvc.Track(ctx)
	if err != nil {
		t.Fatalf("Track via the real path: %v", err)
	}
	if !validObjectHash(first) {
		t.Fatalf("Track via the real path returned %q, which is not an object id", first)
	}
	if err := os.WriteFile(filepath.Join(real, "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatalf("rewrite workspace file: %v", err)
	}
	second, err := linkSvc.Track(ctx)
	if err != nil {
		t.Fatalf("Track via the symlink: %v", err)
	}
	if !validObjectHash(second) {
		t.Fatalf("Track via the symlink returned %q, which is not an object id", second)
	}
	if first == second {
		t.Fatalf("both captures published %q; rewriting the file should have produced a new snapshot", first)
	}
	generationHolding(t, m, cat, first)
	generationHolding(t, m, cat, second)

	// The alias must not have created a second workspace store.
	entries, err := os.ReadDir(filepath.Join(dataDir, snapshotsDirName, v2DirName))
	if err != nil {
		t.Fatalf("read v2 store root: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != cat.Workspace() {
		t.Fatalf("v2 store holds %v, want only the canonical workspace %q", names, cat.Workspace())
	}
}

// Diff and Restore must reject a hash that is not an object id rather than
// handing the text to Git as a revision expression.
func TestService_RejectsNonHashIdentifiers(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	svc := New(t.TempDir(), dir, 2_000_000, []string{}, testLogger())

	for _, bad := range []string{"", "HEAD", "HEAD~1", "--help", "refs/snapshots/x"} {
		if _, err := svc.Diff(context.Background(), bad); err == nil {
			t.Errorf("Diff(%q) succeeded; hash text must never become a revision expression", bad)
		}
		if err := svc.Restore(context.Background(), bad); err == nil {
			t.Errorf("Restore(%q) succeeded; hash text must never become a revision expression", bad)
		}
	}
}

// storeFingerprint returns a stable fingerprint of every file under the managed
// snapshots root. The diff must leave it byte-identical: a native Git write
// (an index update, a ref, a loose object) inside the store is exactly what the
// design forbids, and a mtime-only change would hide it.
func storeFingerprint(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		if d.IsDir() {
			fmt.Fprintf(&b, "d %s\n", rel)
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		sum := "<symlink:" + rel + ">"
		if info.Mode().IsRegular() {
			data, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			h := sha1.Sum(data)
			sum = hex.EncodeToString(h[:])
		}
		fmt.Fprintf(&b, "f %s %d %s\n", rel, info.Size(), sum)
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("fingerprint %s: %v", root, err)
	}
	return b.String()
}

// The diff must be strictly READ-ONLY with respect to the managed store. The
// manager encodes the comparison index itself into a temporary file OUTSIDE the
// store, so no native Git writer touches the generation, and the encoded index
// must not be rewritten by the diff invocation either (GIT_OPTIONAL_LOCKS=0).
func TestService_DiffWritesNothingInTheStore(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}

	before := storeFingerprint(t, filepath.Join(svc.DataDir(), snapshotsDirName))
	diff, err := svc.Diff(context.Background(), hash)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(diff, "+world") {
		t.Fatalf("diff missing the change:\n%s", diff)
	}
	after := storeFingerprint(t, filepath.Join(svc.DataDir(), snapshotsDirName))
	if before != after {
		t.Fatal("Diff wrote something inside the managed snapshots store")
	}
}

// The encoded index is correct WITHOUT Git writing it: it is a version-2 index
// the manager builds from the snapshot's own tree entries, and Git reads it
// without rewriting it. This pins the format against the encoder and the
// reservation that must not drift from it.
func TestEncodeReadOnlyIndexMatchesGitAndIsStable(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.txt"), []byte("nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	m, err := NewManager(svc.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := m.CatalogForRoot(svc.WorkTree())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Release() }()

	loc, err := m.LookupSnapshotOn(context.Background(), cat, hash)
	if err != nil {
		t.Fatalf("LookupSnapshotOn: %v", err)
	}
	scratch, err := m.encodeReadOnlyIndex(context.Background(), loc)
	if err != nil {
		t.Fatalf("encodeReadOnlyIndex: %v", err)
	}
	defer scratch.remove()

	encoded, err := os.ReadFile(scratch.indexPath)
	if err != nil {
		t.Fatal(err)
	}
	// The reservation must be at least the encoded size and no more than one
	// allocation unit above it.
	if int64(len(encoded)) > scratch.bytes || scratch.bytes-int64(len(encoded)) >= DefaultAllocationUnitBytes {
		t.Fatalf("reservation %d does not bound the %d-byte index", scratch.bytes, len(encoded))
	}
	// Git must accept the manager-written index.
	out, errOut, _, err := m.gitRunEnv(context.Background(), loc.GitDir, svc.WorkTree(), nil, scratch.env(), defaultMaxCommandOutput,
		"ls-files")
	if err != nil {
		t.Fatalf("git ls-files: %v%s", err, gitOutputSuffix(errOut))
	}
	listed := string(out)
	for _, want := range []string{"a.txt", "sub/b.txt"} {
		if !strings.Contains(listed, want) {
			t.Errorf("git did not read %q out of the manager-written index:\n%s", want, listed)
		}
	}

	// The DIFF itself must leave its index byte-identical. It runs on a freshly
	// encoded index, because the `ls-files` probe above may legitimately refresh
	// stat data (a Git read path, not the diff under test).
	fresh, err := m.encodeReadOnlyIndex(context.Background(), loc)
	if err != nil {
		t.Fatalf("encodeReadOnlyIndex (fresh): %v", err)
	}
	defer fresh.remove()
	before, err := os.ReadFile(fresh.indexPath)
	if err != nil {
		t.Fatal(err)
	}
	_, diffErrOut, _, err := m.gitRunEnv(context.Background(), loc.GitDir, svc.WorkTree(), nil, fresh.env(), defaultMaxCommandOutput,
		"diff-index", "--patch", "--no-ext-diff", "--no-textconv", loc.Hash)
	if err != nil {
		t.Fatalf("git diff-index: %v%s", err, gitOutputSuffix(diffErrOut))
	}
	after, err := os.ReadFile(fresh.indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("the read-only diff rewrote the manager-encoded index")
	}
}

// Restore is scoped to the snapshot's own paths and never follows a destination
// symlink out of the workspace.
func TestService_RestoreLeavesExtraFilesAndRefusesSymlinkDestination(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	// A file the snapshot never saw is left alone.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(dir, "extra.txt")
	if err := os.WriteFile(extra, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Restore(context.Background(), hash); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(data) != "hello" {
		t.Fatalf("restored %q, want hello", data)
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatalf("Restore removed a file the snapshot never contained: %v", err)
	}

	// A symlink planted AT a snapshot path must be refused, not written
	// through: following it could write outside the workspace.
	outside := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(outside, []byte("untouched"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "a.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	err = svc.Restore(context.Background(), hash)
	if !errors.Is(err, ErrSymlinkEscape) {
		t.Fatalf("Restore over a symlink = %v, want ErrSymlinkEscape", err)
	}
	if data, _ := os.ReadFile(outside); string(data) != "untouched" {
		t.Fatalf("restore wrote through a symlink: victim is %q", data)
	}
}

// TestRestoreSnapshotPreValidatesBeforeMutatingWorktree pins that a restore
// validates the whole tree before writing anything. The symlink sits at the last
// path the tree restores, so a loop that validated as it went would already have
// rewritten a.txt before discovering it.
func TestRestoreSnapshotPreValidatesBeforeMutatingWorktree(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a-snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b-snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	// Diverge both files, then replace the second with a symlink out of the
	// workspace.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a-live"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(outside, []byte("untouched"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "b.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	err = svc.Restore(context.Background(), hash)
	if !errors.Is(err, ErrSymlinkEscape) {
		t.Fatalf("Restore = %v, want ErrSymlinkEscape", err)
	}
	// The refusal came before any write: a.txt still holds its live bytes.
	if data, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(data) != "a-live" {
		t.Fatalf("a.txt = %q, want the pre-restore bytes; the restore mutated the worktree before validating", data)
	}
	if data, _ := os.ReadFile(outside); string(data) != "untouched" {
		t.Fatalf("restore wrote through a symlink: victim is %q", data)
	}
}

// failingBlobGit returns a git wrapper that fails the failAt'th `cat-file blob`
// call once an armed marker file exists, plus the path to create to arm it. A
// test captures first and arms afterwards, so only the restore hits the fault.
//
// This is what makes a restore die partway through ONE file — after the
// destination has already been opened with O_TRUNC — rather than only between
// files, which is the case an undo recorded after a successful write cannot
// repair.
func failingBlobGit(t *testing.T, failAt int) (script, armed string) {
	t.Helper()
	requireUnixShell(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	work := t.TempDir()
	armed = filepath.Join(work, "armed")
	count := filepath.Join(work, "count")
	script = filepath.Join(work, "git")
	body := "#!/bin/sh\n" +
		"if [ -f " + shellQuote(armed) + " ]; then\n" +
		"  iscat=0\n" +
		"  isblob=0\n" +
		"  for a in \"$@\"; do\n" +
		"    if [ \"$a\" = \"cat-file\" ]; then iscat=1; fi\n" +
		"    if [ \"$a\" = \"blob\" ]; then isblob=1; fi\n" +
		"  done\n" +
		"  if [ \"$iscat\" = 1 ] && [ \"$isblob\" = 1 ]; then\n" +
		"    n=0\n" +
		"    if [ -f " + shellQuote(count) + " ]; then n=$(cat " + shellQuote(count) + "); fi\n" +
		"    n=$((n + 1))\n" +
		"    printf '%s' \"$n\" > " + shellQuote(count) + "\n" +
		"    if [ \"$n\" -ge " + fmt.Sprintf("%d", failAt) + " ]; then\n" +
		"      printf 'injected cat-file failure\\n' >&2\n" +
		"      exit 1\n" +
		"    fi\n" +
		"  fi\n" +
		"fi\n" +
		"exec " + realGit + " \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write failing git: %v", err)
	}
	return script, armed
}

// TestRestoreUndoRestoresTheFileBeingWritten pins the rollback of the file the
// restore was writing when it failed. restoreTreeEntry opens the destination with
// O_TRUNC and then streams the blob into it, so a failure there leaves that very
// file truncated — and recording its previous bytes only after a successful write
// threw away exactly the record the undo needed, reporting a clean failure over a
// damaged workspace.
func TestRestoreUndoRestoresTheFileBeingWritten(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	writeWorkspaceFile(t, dir, "a.txt", "a-snapshot")
	writeWorkspaceFile(t, dir, "b.txt", "b-snapshot")

	// Entries restore in path order, so a.txt succeeds and b.txt fails after its
	// destination has already been truncated by the open.
	script, armed := failingBlobGit(t, 2)

	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger(), WithServiceGitBinary(script))
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	// Diverge both files, then arm the fault so the restore dies mid-write.
	writeWorkspaceFile(t, dir, "a.txt", "a-live")
	writeWorkspaceFile(t, dir, "b.txt", "b-live")
	if err := os.WriteFile(armed, nil, 0o644); err != nil {
		t.Fatalf("arm: %v", err)
	}

	err = svc.Restore(context.Background(), hash)
	if err == nil {
		t.Fatal("Restore succeeded despite an injected cat-file failure")
	}
	if strings.Contains(err.Error(), "could not be undone") {
		t.Fatalf("Restore reported an incomplete rollback for a recoverable tree: %v", err)
	}

	// Every destination, including the one being written when the blob read
	// failed, holds its pre-restore bytes again.
	for path, want := range map[string]string{"a.txt": "a-live", "b.txt": "b-live"} {
		data, rerr := os.ReadFile(filepath.Join(dir, path))
		if rerr != nil {
			t.Fatalf("read %s after the failed restore: %v", path, rerr)
		}
		if string(data) != want {
			t.Fatalf("%s = %q after the failed restore, want %q: the undo did not cover the file being written", path, data, want)
		}
	}
}

// TestRestoreUndoRemovesAFileTheRestoreCreated pins the other half of the same
// rollback: a destination that did not exist before the restore is put back by
// REMOVING what the restore created. The record carried no saved bytes for such
// a path, so the old undo took the "nothing to put back" branch and left the
// half-written file behind.
func TestRestoreUndoRemovesAFileTheRestoreCreated(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	writeWorkspaceFile(t, dir, "a.txt", "a-snapshot")
	writeWorkspaceFile(t, dir, "b.txt", "b-snapshot")

	// Fails the second blob read: a.txt is restored, then b.txt is created and
	// opened with O_TRUNC before the read for it fails.
	script, armed := failingBlobGit(t, 2)

	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger(), WithServiceGitBinary(script))
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	// b.txt is absent at restore time, so the restore CREATES it; a.txt diverges.
	writeWorkspaceFile(t, dir, "a.txt", "a-live")
	if err := os.Remove(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatalf("remove b.txt: %v", err)
	}
	if err := os.WriteFile(armed, nil, 0o644); err != nil {
		t.Fatalf("arm: %v", err)
	}

	if err := svc.Restore(context.Background(), hash); err == nil {
		t.Fatal("Restore succeeded despite an injected cat-file failure")
	}

	if _, err := os.Lstat(filepath.Join(dir, "b.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("b.txt should be gone again after the rollback: Lstat = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatalf("read a.txt: %v", err)
	}
	if string(data) != "a-live" {
		t.Fatalf("a.txt = %q, want the pre-restore bytes", data)
	}
}

// TestRestoreUndoRemovesDirectoriesTheRestoreCreated pins the other half of
// taking a created file back: the restore makes the file's missing parents with
// MkdirAll, so removing only the file left the workspace holding directories it
// did not have before. Git does not track empty directories, so this is
// cosmetic — but a rollback should leave the tree as it found it.
func TestRestoreUndoRemovesDirectoriesTheRestoreCreated(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	writeWorkspaceFile(t, dir, "a.txt", "a-snapshot")
	writeWorkspaceFile(t, dir, "sub/dir/b.txt", "b-snapshot")

	// Fails the second blob read: a.txt is restored, then sub/dir/b.txt is
	// created — making sub and sub/dir on the way — before its read fails.
	script, armed := failingBlobGit(t, 2)

	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger(), WithServiceGitBinary(script))
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	writeWorkspaceFile(t, dir, "a.txt", "a-live")
	// The whole subtree is absent at restore time, so the restore creates it.
	if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
		t.Fatalf("remove sub: %v", err)
	}
	if err := os.WriteFile(armed, nil, 0o644); err != nil {
		t.Fatalf("arm: %v", err)
	}

	if err := svc.Restore(context.Background(), hash); err == nil {
		t.Fatal("Restore succeeded despite an injected cat-file failure")
	}

	if _, err := os.Lstat(filepath.Join(dir, "sub")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("sub/ should be gone again after the rollback: Lstat = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatalf("read a.txt: %v", err)
	}
	if string(data) != "a-live" {
		t.Fatalf("a.txt = %q, want the pre-restore bytes", data)
	}
}

// TestValidateRestoreEntriesBatchesLargeObjectListings pins the object pre-check
// against the command-output bound. One `cat-file --batch-check` reply for the
// whole tree used to be refused once it exceeded the manager's output bound, which
// took restore away from any large monorepo rather than merely costing a call.
func TestValidateRestoreEntriesBatchesLargeObjectListings(t *testing.T) {
	requireServiceGit(t)

	ctx := context.Background()
	m, cat, workspace, genDir := testCaptureEnv(t)
	for i := 0; i < 12; i++ {
		writeWorkspaceFile(t, workspace, fmt.Sprintf("f%02d.txt", i), strings.Repeat("x", i+1))
	}
	result, _ := runCapture(t, m, cat, workspace, captureRequest(workspace))

	entries, err := m.snapshotTreeEntries(ctx, genDir, result.Hash)
	if err != nil {
		t.Fatalf("snapshotTreeEntries: %v", err)
	}
	if len(entries) != 12 {
		t.Fatalf("entry count = %d, want 12", len(entries))
	}

	// A manager with a small reply bound: a single listing for the whole tree
	// provably exceeds it, which is the shape that used to be refused.
	const bound = 256
	tight := newTestManager(t, WithMaxCommandOutput(bound))

	var joined []byte
	for _, e := range entries {
		joined = append(joined, e.hash...)
		joined = append(joined, '\n')
	}
	if _, truncated, err := tight.gitOutputStdin(ctx, genDir, joined, "cat-file", "--batch-check"); err != nil {
		t.Fatalf("baseline cat-file --batch-check: %v", err)
	} else if !truncated {
		t.Fatalf("one reply for %d objects does not exceed the %d-byte bound, so this test would not exercise batching", len(entries), bound)
	}

	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer root.Close()
	loc := &SnapshotLocation{Hash: result.Hash, GitDir: genDir}

	if err := tight.validateRestoreEntries(ctx, loc, root, entries); err != nil {
		t.Fatalf("validateRestoreEntries refused a tree larger than one reply: %v", err)
	}

	// Batching must not weaken the check: an object the repository does not have
	// is still reported wherever it sits in the tree — here between two real
	// entries, so it lands in a later batch than the first.
	missing := make([]indexEntry, 0, len(entries)+1)
	missing = append(missing, entries[:len(entries)/2]...)
	missing = append(missing, indexEntry{
		mode: 0o100644,
		hash: strings.Repeat("ab", 20),
		path: "not-in-the-repository.txt",
	})
	missing = append(missing, entries[len(entries)/2:]...)
	if err := tight.validateRestoreEntries(ctx, loc, root, missing); err == nil {
		t.Fatal("validateRestoreEntries accepted a tree naming an absent object")
	} else if !strings.Contains(err.Error(), "no longer has") {
		t.Fatalf("validateRestoreEntries = %v, want the missing-object error", err)
	}
}

// TestRestoreSnapshotRecreatesSymlinkInANewDirectory pins the link branch of
// restoreTreeEntry. A tree that adds sub/link has no sub/ in the workspace yet,
// and os.Root's Symlink fails with ENOENT rather than creating the parents. The
// regular-file branch below it has always made them with MkdirAll; the link
// branch did not, so restoring such a snapshot failed outright.
func TestRestoreSnapshotRecreatesSymlinkInANewDirectory(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	writeWorkspaceFile(t, dir, "a.txt", "a-snapshot")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.Symlink("../a.txt", filepath.Join(dir, "sub", "link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	svc := New(t.TempDir(), dir, 2_000_000, nil, testLogger())
	hash, err := svc.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}

	// The whole directory is gone at restore time, so the restore has to create
	// sub/ before it can create the link inside it.
	if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
		t.Fatalf("remove sub: %v", err)
	}
	if err := svc.Restore(context.Background(), hash); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	target, err := os.Readlink(filepath.Join(dir, "sub", "link"))
	if err != nil {
		t.Fatalf("the restore did not recreate the symlink in a new directory: %v", err)
	}
	if target != "../a.txt" {
		t.Fatalf("link target = %q, want %q", target, "../a.txt")
	}
}

// Rooted must keep working: it is what the runtime actually wires up, and it
// resolves a service per active root.
func TestRootedTrackDiffRestoreThroughNewPath(t *testing.T) {
	requireServiceGit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	r := NewRooted(t.TempDir(), dir, func() string { return dir }, 2_000_000, nil, testLogger())
	if !r.Enabled() {
		t.Fatal("Rooted reports disabled with git available")
	}
	hash, err := r.Track(context.Background())
	if err != nil {
		t.Fatalf("Track: %v", err)
	}
	if err := os.WriteFile(path, []byte("world"), 0644); err != nil {
		t.Fatal(err)
	}
	diff, err := r.Diff(context.Background(), hash)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(diff, "+world") {
		t.Fatalf("diff missing the change:\n%s", diff)
	}
	if err := r.Restore(context.Background(), hash); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("restored content = %q, want %q", data, "hello")
	}
}

// ---------------------------------------------------------------------------
// Maintenance across known workspace identities
// ---------------------------------------------------------------------------

// assertGenerationsReclaimed reports an error unless root's generation
// directory is empty and its manifest survived: reclamation removes whole
// generations, and forgetting the manifest would leave storage with no record
// of where it came from.
func assertGenerationsReclaimed(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, generationsDirName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read generations in %s: %v", root, err)
	}
	for _, e := range entries {
		t.Fatalf("maintenance left generation %s in %s", e.Name(), root)
	}
	if _, err := os.Stat(filepath.Join(root, manifestFileName)); err != nil {
		t.Fatalf("maintenance removed the manifest of %s: %v", root, err)
	}
}

// Maintenance covers every validated catalog of ONE workspace — the canonical
// store and a validated historical one — and nothing else: unrelated sibling
// stores and pre-v2 bare repositories are left byte-identical, protected
// generations survive, and a workspace with no store is never bootstrapped just
// to be maintained.
func TestServiceMaintenanceKnownWorkspaceIdentities(t *testing.T) {
	ctx := context.Background()

	t.Run("canonical only", func(t *testing.T) {
		f := newHistoricalIdentityFixture(t, ctx)
		time.Sleep(1100 * time.Millisecond)
		if err := f.svc.Prune(ctx, 0); err != nil {
			t.Fatalf("Prune: %v", err)
		}
		assertGenerationsReclaimed(t, filepath.Join(f.dataDir, snapshotsDirName, v2DirName, f.canonicalID))
	})

	t.Run("historical only", func(t *testing.T) {
		f := newAliasWorkspace(t)
		var rawDir string
		f.withLock(t, ctx, func(m *Manager) {
			_, rawDir = historicalV2Catalog(t, ctx, m, f.rawID, f.canonicalRoot)
			writeSnapshotAt(t, ctx, rawDir, "historical\n")
		})

		if err := f.svc.Prune(ctx, 0); err != nil {
			t.Fatalf("Prune: %v", err)
		}
		assertGenerationsReclaimed(t, filepath.Join(f.dataDir, snapshotsDirName, v2DirName, f.rawID))
		// The canonical catalog never existed and must not be created by a
		// maintenance pass.
		if _, err := os.Lstat(filepath.Join(f.dataDir, snapshotsDirName, v2DirName, f.canonicalID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("maintenance bootstrapped the canonical store for a historical-only workspace: %v", err)
		}
	})

	t.Run("both with a protected generation", func(t *testing.T) {
		f := newHistoricalIdentityFixture(t, ctx)
		var rawDir string
		f.withLock(t, ctx, func(m *Manager) {
			rawCat, dir := historicalV2Catalog(t, ctx, m, f.rawID, f.canonicalRoot)
			rawDir = dir
			writeSnapshotAt(t, ctx, dir, "historical\n")
			man, err := rawCat.Load()
			if err != nil || man == nil {
				t.Fatalf("load historical manifest: %v (man=%v)", err, man)
			}
			for i := range man.Generations {
				man.Generations[i].Protected = true
			}
			if err := rawCat.Save(man); err != nil {
				t.Fatalf("protect historical generation: %v", err)
			}
		})

		// A legacy bare repository under the same historical identity: read-only,
		// never reclaimed.
		legacyDir := filepath.Join(f.dataDir, snapshotsDirName, f.rawID)
		if err := os.MkdirAll(legacyDir, 0o755); err != nil {
			t.Fatalf("mkdir legacy: %v", err)
		}
		gitEnv(t, ctx, legacyDir, "init", "--bare")
		writeSnapshotAt(t, ctx, legacyDir, "legacy\n")
		legacyBefore := storeFingerprint(t, legacyDir)

		time.Sleep(1100 * time.Millisecond)
		if err := f.svc.Prune(ctx, 0); err != nil {
			t.Fatalf("Prune: %v", err)
		}

		assertGenerationsReclaimed(t, filepath.Join(f.dataDir, snapshotsDirName, v2DirName, f.canonicalID))
		// The protected historical generation survives even though it expired.
		if _, err := os.Stat(rawDir); err != nil {
			t.Fatalf("maintenance reclaimed a protected generation: %v", err)
		}
		if got := storeFingerprint(t, legacyDir); got != legacyBefore {
			t.Fatal("maintenance mutated a legacy bare repository")
		}
	})

	t.Run("unexpired entries survive", func(t *testing.T) {
		f := newHistoricalIdentityFixture(t, ctx)
		if err := f.svc.Prune(ctx, 7); err != nil {
			t.Fatalf("Prune: %v", err)
		}
		genDir := filepath.Join(f.dataDir, snapshotsDirName, v2DirName, f.canonicalID, generationsDirName)
		entries, err := os.ReadDir(genDir)
		if err != nil {
			t.Fatalf("read generations: %v", err)
		}
		if len(entries) == 0 {
			t.Fatal("maintenance reclaimed an unexpired generation")
		}
	})

	t.Run("neither", func(t *testing.T) {
		f := newAliasWorkspace(t)
		if err := f.svc.Prune(ctx, 0); err != nil {
			t.Fatalf("Prune: %v", err)
		}
		if err := f.svc.Status(ctx); err != nil {
			t.Fatalf("Status: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(f.dataDir, snapshotsDirName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("maintenance bootstrapped a store for a workspace that never captured: %v", err)
		}
	})

	t.Run("invalid historical manifest", func(t *testing.T) {
		f := newHistoricalIdentityFixture(t, ctx)
		var manifestPath string
		f.withLock(t, ctx, func(m *Manager) {
			rawCat, _ := historicalV2Catalog(t, ctx, m, f.rawID, f.canonicalRoot)
			manifestPath = rawCat.ManifestPath()
		})
		if err := os.WriteFile(manifestPath, []byte("{not json"), 0o644); err != nil {
			t.Fatalf("corrupt historical manifest: %v", err)
		}
		// A catalog that cannot be reasoned about must be reported, never
		// silently reported healthy.
		if err := f.svc.Prune(ctx, 7); ReasonOf(err) != ReasonUnreadableFile {
			t.Fatalf("Prune over an invalid historical manifest = %v, want %q", err, ReasonUnreadableFile)
		}
		if err := f.svc.Status(ctx); ReasonOf(err) != ReasonUnreadableFile {
			t.Fatalf("Status over an invalid historical manifest = %v, want %q", err, ReasonUnreadableFile)
		}
	})

	t.Run("storeless beside an over-budget unrelated store", func(t *testing.T) {
		f := newAliasWorkspace(t)
		unrelated := WorkspaceHashFor(filepath.Join(t.TempDir(), "unrelated-workspace"))
		unrelatedRoot := filepath.Join(f.dataDir, snapshotsDirName, v2DirName, unrelated)
		if err := os.MkdirAll(unrelatedRoot, 0o755); err != nil {
			t.Fatalf("mkdir unrelated store: %v", err)
		}
		if err := os.WriteFile(filepath.Join(unrelatedRoot, "blob.bin"), make([]byte, 1<<20), 0o644); err != nil {
			t.Fatalf("write unrelated allocation: %v", err)
		}
		before := storeFingerprint(t, unrelatedRoot)

		if err := f.svc.Prune(ctx, 0); err != nil {
			t.Fatalf("Prune: %v", err)
		}
		if err := f.svc.Status(ctx); err != nil {
			t.Fatalf("Status: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(f.dataDir, snapshotsDirName, v2DirName, f.canonicalID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("maintenance bootstrapped a store beside an unrelated one: %v", err)
		}
		if got := storeFingerprint(t, unrelatedRoot); got != before {
			t.Fatal("maintenance touched an unrelated workspace's store")
		}
	})
}

// Maintenance is mutually exclusive with a capture through EITHER spelling: a
// second owner's hold on the store makes a sweep fail fast with the lock reason
// rather than racing it, and the sweep succeeds once the lock is released.
func TestServiceMaintenanceSerializesAcrossAliases(t *testing.T) {
	ctx := context.Background()
	f := newHistoricalIdentityFixture(t, ctx)

	// A second service, bound to the RESOLVED spelling, reaches the same store.
	other := New(f.dataDir, f.real, 2_000_000, nil, testLogger())
	if other.Workspace() != f.canonicalID {
		t.Fatalf("the alias and the real path reported different identities: %q vs %q", other.Workspace(), f.canonicalID)
	}

	m, err := NewManager(f.dataDir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if err := m.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if _, err := m.Acquire(ctx); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	released := false
	defer func() {
		if !released {
			_ = m.Release()
		}
	}()

	// Each call gets its OWN bounded context, so one call's expiry can never be
	// mistaken for the next call's answer.
	heldPrune, cancelPrune := context.WithTimeout(ctx, lockPollInterval*4)
	pruneErr := f.svc.Prune(heldPrune, 7)
	cancelPrune()
	if ReasonOf(pruneErr) != ReasonLockTimeout {
		t.Fatalf("Prune while another owner held the store = %v, want a lock timeout", pruneErr)
	}

	heldStatus, cancelStatus := context.WithTimeout(ctx, lockPollInterval*4)
	statusErr := other.Status(heldStatus)
	cancelStatus()
	if ReasonOf(statusErr) != ReasonLockTimeout {
		t.Fatalf("Status through the other alias while the store was held = %v, want a lock timeout", statusErr)
	}

	if err := m.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	released = true
	if err := f.svc.Prune(ctx, 7); err != nil {
		t.Fatalf("Prune after release: %v", err)
	}
	if err := other.Status(ctx); err != nil {
		t.Fatalf("Status after release: %v", err)
	}
}

// failingDrain fails once and then succeeds, so a test can observe a retained
// lock and still let cleanup release it.
type failingDrain struct {
	mu   sync.Mutex
	err  error
	fail bool
}

func (d *failingDrain) run() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.fail {
		return nil
	}
	d.fail = false
	return d.err
}

// serviceWithFailingDrain builds a Service whose store lock has a drain that
// fails exactly once. The failure is attached to this service's own manager
// instance, not to a package global, so concurrent tests cannot see it.
func serviceWithFailingDrain(t *testing.T) (*Service, *Manager, *failingDrain) {
	t.Helper()
	drain := &failingDrain{err: errors.New("writer still alive"), fail: true}
	svc := New(t.TempDir(), t.TempDir(), 2_000_000, nil, testLogger())
	m, _, err := svc.store()
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	m.hooks.AfterAcquire = func() error {
		// The hook runs in the acquiring goroutine, after the lock has been
		// recorded on this manager, so the lock is the one this operation holds.
		lock := m.lock
		if lock == nil {
			return errors.New("AfterAcquire ran without a held lock")
		}
		lock.OnRelease(drain.run)
		return nil
	}
	t.Cleanup(func() {
		// Let the drain succeed on the retry: a test-owned lock must never stay
		// held past the test that created it.
		if err := m.Release(); err != nil {
			t.Errorf("cleanup Release: %v", err)
		}
	})
	return svc, m, drain
}

// An otherwise successful operation must not report success when its store lock
// could not be safely released: this process still owns the store, and the next
// owner is locked out.
func TestServiceWithStoreReturnsReleaseFailure(t *testing.T) {
	svc, m, drain := serviceWithFailingDrain(t)

	ran := false
	err := svc.withStore(context.Background(), func(*Manager, *Catalog) error {
		ran = true
		return nil
	})
	if !ran {
		t.Fatal("withStore never ran the operation")
	}
	if !errors.Is(err, drain.err) {
		t.Fatalf("withStore = %v, want it to report the failed drain %v", err, drain.err)
	}

	// The store stays owned, so a second owner is still refused.
	requireStoreStillOwned(t, m.Root(), "after a release whose drain failed")

	// Once the drain succeeds, the retry releases and the store moves on.
	if err := m.Release(); err != nil {
		t.Fatalf("Release after the drain succeeded: %v", err)
	}
	if err := svc.withStore(context.Background(), func(*Manager, *Catalog) error {
		return nil
	}); err != nil {
		t.Fatalf("withStore = %v, want nil once the operation and the release both succeed", err)
	}
}

// When both the operation and the release fail, both causes must reach the
// caller: the operation's typed reason and the retained lock.
func TestServiceWithStoreJoinsOperationAndReleaseErrors(t *testing.T) {
	svc, m, drain := serviceWithFailingDrain(t)

	opErr := storeErrorf(ReasonUnreadableFile, m.Root(), "operation failed")
	err := svc.withStore(context.Background(), func(*Manager, *Catalog) error {
		return opErr
	})
	if err == nil {
		t.Fatal("withStore reported success although the operation and the release both failed")
	}
	if !errors.Is(err, drain.err) {
		t.Fatalf("withStore = %v, want the failed drain %v to be part of the error", err, drain.err)
	}
	if got := ReasonOf(err); got != ReasonUnreadableFile {
		t.Fatalf("ReasonOf joined error = %q, want the operation's %q to survive the join", got, ReasonUnreadableFile)
	}
	if !errors.Is(err, opErr) {
		t.Fatalf("withStore = %v, want the operation's own cause to remain reachable", err)
	}
	requireStoreStillOwned(t, m.Root(), "after joined operation and release errors")
}
