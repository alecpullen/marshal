package snapshot

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitBlobID is the object name Git gives a blob with this content.
func gitBlobID(content string) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00%s", len(content), content)
	return hex.EncodeToString(h.Sum(nil))
}

// looseObjectPath is where a generation keeps the loose object named hash.
func looseObjectPath(genDir, hash string) string {
	return filepath.Join(genDir, "objects", hash[:2], hash[2:])
}

// donorEnv is a manager with two workspaces, each with its own generation: a
// donor that has already captured the repository's files, and a worktree whose
// own store is empty.
type donorEnv struct {
	m                   *Manager
	donorRoot, wtRoot   string
	donorCat, wtCat     *Catalog
	donorGen, wtGen     string
	donorGenID, wtGenID string
}

func newDonorEnv(t *testing.T) *donorEnv {
	t.Helper()
	requireGit(t)
	dataDir := t.TempDir()
	m, err := NewManager(dataDir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	ctx := context.Background()
	if err := m.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if _, err := m.Acquire(ctx); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	t.Cleanup(func() { _ = m.Release() })

	e := &donorEnv{m: m, donorRoot: t.TempDir(), wtRoot: t.TempDir()}
	if e.donorCat, err = m.CatalogForRoot(e.donorRoot); err != nil {
		t.Fatalf("CatalogForRoot donor: %v", err)
	}
	if e.wtCat, err = m.CatalogForRoot(e.wtRoot); err != nil {
		t.Fatalf("CatalogForRoot worktree: %v", err)
	}
	e.donorGenID, e.donorGen = newTestGeneration(t, ctx, e.donorCat)
	e.wtGenID, e.wtGen = newTestGeneration(t, ctx, e.wtCat)
	return e
}

func (e *donorEnv) capture(t *testing.T, cat *Catalog, req CaptureRequest) *captureResult {
	t.Helper()
	plan, err := e.m.planCapture(context.Background(), cat, req)
	if err != nil {
		t.Fatalf("planCapture: %v", err)
	}
	req.Allowance = plan.Allowance
	result, err := e.m.captureToGeneration(context.Background(), cat, activeID(t, cat), plan, req)
	if err != nil {
		t.Fatalf("captureToGeneration: %v", err)
	}
	return result
}

// A blob the worktree's store lacks but the donor's holds is hard-linked rather
// than written again: the same inode, verified by Git, and readable from the
// worktree's own snapshot. A blob only the worktree has is written normally.
func TestCaptureLinksSharedBlobsFromTheDonorStore(t *testing.T) {
	e := newDonorEnv(t)
	shared := []string{"alpha\n", "beta\n", "gamma\n"}
	for i, c := range shared {
		writeWorkspaceFile(t, e.donorRoot, fmt.Sprintf("f%d.txt", i), c)
		writeWorkspaceFile(t, e.wtRoot, fmt.Sprintf("f%d.txt", i), c)
	}
	writeWorkspaceFile(t, e.wtRoot, "only-here.txt", "branch work\n")

	e.capture(t, e.donorCat, captureRequest(e.donorRoot))

	req := captureRequest(e.wtRoot)
	req.DonorRoots = []string{e.donorRoot}
	result := e.capture(t, e.wtCat, req)

	if result.Hash == "" {
		t.Fatal("the worktree capture published no snapshot")
	}
	if result.Linked != len(shared) {
		t.Fatalf("linked %d blobs, want the %d the donor holds", result.Linked, len(shared))
	}
	for _, c := range shared {
		id := gitBlobID(c)
		donorInfo, err := os.Stat(looseObjectPath(e.donorGen, id))
		if err != nil {
			t.Fatalf("donor object %s: %v", id, err)
		}
		wtInfo, err := os.Stat(looseObjectPath(e.wtGen, id))
		if err != nil {
			t.Fatalf("worktree object %s was not published: %v", id, err)
		}
		if !os.SameFile(donorInfo, wtInfo) {
			t.Fatalf("object %s was copied, want a hard link to the donor's", id)
		}
	}
	own := looseObjectPath(e.wtGen, gitBlobID("branch work\n"))
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("the worktree-only blob was not written: %v", err)
	}

	// The worktree's snapshot is complete on its own: Git can read every blob
	// from the worktree's store, linked or not.
	out, err := e.m.gitOutput(context.Background(), e.wtGen, "ls-tree", "-r", result.Hash)
	if err != nil {
		t.Fatalf("ls-tree: %v", err)
	}
	if got := strings.Count(string(out), "blob"); got != len(shared)+1 {
		t.Fatalf("snapshot lists %d blobs, want %d:\n%s", got, len(shared)+1, out)
	}
	for _, c := range append(shared, "branch work\n") {
		blob, err := e.m.gitOutput(context.Background(), e.wtGen, "cat-file", "blob", gitBlobID(c))
		if err != nil || string(blob) != c {
			t.Fatalf("cat-file %q = %q, %v", c, blob, err)
		}
	}
	if out, err := exec.Command("git", "--git-dir", e.wtGen, "fsck", "--no-dangling").CombinedOutput(); err != nil {
		t.Fatalf("git fsck of the worktree store: %v\n%s", err, out)
	}
}

// A donor object whose bytes are not the blob it is named for is never linked:
// the capture writes its own copy and the donor is left as it was.
func TestCaptureIgnoresADonorObjectThatDoesNotMatch(t *testing.T) {
	e := newDonorEnv(t)
	writeWorkspaceFile(t, e.donorRoot, "a.txt", "alpha\n")
	writeWorkspaceFile(t, e.wtRoot, "a.txt", "alpha\n")
	e.capture(t, e.donorCat, captureRequest(e.donorRoot))

	donorObj := looseObjectPath(e.donorGen, gitBlobID("alpha\n"))
	if err := os.Chmod(donorObj, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(donorObj, []byte("not a zlib stream"), 0o644); err != nil {
		t.Fatal(err)
	}

	req := captureRequest(e.wtRoot)
	req.DonorRoots = []string{e.donorRoot}
	result := e.capture(t, e.wtCat, req)
	if result.Linked != 0 {
		t.Fatalf("linked %d blobs from a corrupt donor object", result.Linked)
	}
	blob, err := e.m.gitOutput(context.Background(), e.wtGen, "cat-file", "blob", gitBlobID("alpha\n"))
	if err != nil || string(blob) != "alpha\n" {
		t.Fatalf("the worktree's own copy is unreadable: %q, %v", blob, err)
	}
	if got, _ := os.ReadFile(donorObj); string(got) != "not a zlib stream" {
		t.Fatal("capturing changed the donor's object")
	}
}

// A workspace never donates to itself, and a donor with no store is a miss.
func TestCaptureWithoutAUsableDonorWritesEverything(t *testing.T) {
	e := newDonorEnv(t)
	writeWorkspaceFile(t, e.wtRoot, "a.txt", "alpha\n")

	req := captureRequest(e.wtRoot)
	req.DonorRoots = []string{e.wtRoot, filepath.Join(t.TempDir(), "missing")}
	if result := e.capture(t, e.wtCat, req); result.Linked != 0 || result.Hash == "" {
		t.Fatalf("result = %+v, want a published snapshot with nothing linked", result)
	}
}

// Reclaiming the donor's generation leaves the worktree's snapshot readable: a
// link is a second name for the data, not a reference into the donor's store.
func TestLinkedObjectsSurviveTheDonorBeingRemoved(t *testing.T) {
	e := newDonorEnv(t)
	writeWorkspaceFile(t, e.donorRoot, "a.txt", "alpha\n")
	writeWorkspaceFile(t, e.wtRoot, "a.txt", "alpha\n")
	e.capture(t, e.donorCat, captureRequest(e.donorRoot))
	req := captureRequest(e.wtRoot)
	req.DonorRoots = []string{e.donorRoot}
	result := e.capture(t, e.wtCat, req)
	if result.Linked != 1 {
		t.Fatalf("linked %d, want 1", result.Linked)
	}

	if err := os.RemoveAll(e.donorGen); err != nil {
		t.Fatal(err)
	}
	blob, err := e.m.gitOutput(context.Background(), e.wtGen, "cat-file", "blob", gitBlobID("alpha\n"))
	if err != nil || string(blob) != "alpha\n" {
		t.Fatalf("cat-file after the donor went away = %q, %v", blob, err)
	}
}

// A linked worktree of a repository names the main checkout as its donor; a
// main checkout, and a directory that is not a worktree, name none.
func TestDonorRootsForLinkedWorktree(t *testing.T) {
	requireGit(t)
	main := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(main); err == nil {
		main = resolved
	}
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(main, "init", "-q")
	writeWorkspaceFile(t, main, "a.txt", "alpha\n")
	run(main, "add", ".")
	run(main, "commit", "-q", "-m", "init")
	wt := filepath.Join(main, ".marshal", "worktrees", "feature")
	run(main, "worktree", "add", "-q", "-b", "feature", wt)

	if got := donorRootsFor(wt); len(got) != 1 || got[0] != main {
		t.Fatalf("donorRootsFor(worktree) = %v, want [%s]", got, main)
	}
	if got := donorRootsFor(main); len(got) != 0 {
		t.Fatalf("donorRootsFor(main checkout) = %v, want none", got)
	}
	if got := donorRootsFor(t.TempDir()); len(got) != 0 {
		t.Fatalf("donorRootsFor(plain directory) = %v, want none", got)
	}
	if got := donorRootsFor(""); len(got) != 0 {
		t.Fatalf("donorRootsFor(empty) = %v, want none", got)
	}
}

// Through the service, a linked worktree's first capture reuses the main
// checkout's objects without anyone naming a donor: the worktree's store holds
// the same inodes as the main checkout's, and the snapshot restores correctly.
func TestServiceTrackSharesObjectsWithTheMainCheckout(t *testing.T) {
	requireServiceGit(t)
	main := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(main); err == nil {
		main = resolved
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(main, "init", "-q")
	for i := 0; i < 20; i++ {
		writeWorkspaceFile(t, main, fmt.Sprintf("src/f%02d.go", i), fmt.Sprintf("package src // file %d\n", i))
	}
	git(main, "add", ".")
	git(main, "commit", "-q", "-m", "init")
	wt := filepath.Join(main, ".marshal", "worktrees", "feature")
	git(main, "worktree", "add", "-q", "-b", "feature", wt)
	writeWorkspaceFile(t, wt, "src/new.go", "package src // only on the branch\n")

	dataDir := t.TempDir()
	mainSvc := New(dataDir, main, 2_000_000, []string{".marshal"}, testLogger())
	if _, err := mainSvc.Track(context.Background()); err != nil {
		t.Fatalf("main Track: %v", err)
	}
	wtSvc := New(dataDir, wt, 2_000_000, []string{".marshal"}, testLogger())
	hash, err := wtSvc.Track(context.Background())
	if err != nil {
		t.Fatalf("worktree Track: %v", err)
	}

	objects := func(svc *Service, content string) string {
		id := gitBlobID(content)
		matches, _ := filepath.Glob(filepath.Join(svc.StoreDir(), "generations", "*", "objects", id[:2], id[2:]))
		if len(matches) != 1 {
			t.Fatalf("store %s holds %d copies of %s, want 1", svc.StoreDir(), len(matches), id)
		}
		return matches[0]
	}
	shared := "package src // file 3\n"
	mainInfo, err := os.Stat(objects(mainSvc, shared))
	if err != nil {
		t.Fatal(err)
	}
	wtInfo, err := os.Stat(objects(wtSvc, shared))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(mainInfo, wtInfo) {
		t.Fatal("the worktree store holds its own copy of a file the main checkout already captured")
	}
	if _, err := os.Stat(objects(wtSvc, "package src // only on the branch\n")); err != nil {
		t.Fatalf("the branch-only file was not captured: %v", err)
	}

	// The snapshot is whole: change the worktree, restore, and the files return.
	if err := os.WriteFile(filepath.Join(wt, "src", "f03.go"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := wtSvc.Restore(context.Background(), hash); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(wt, "src", "f03.go")); string(got) != shared {
		t.Fatalf("restored f03.go = %q, want %q", got, shared)
	}
}
