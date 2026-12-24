package bridge

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type threadSourceFixture struct {
	t           *testing.T
	fleet       *Fleet
	origin      string
	work        string
	projectRoot string
	projectID   string
	repoID      string
	ts          *threadSources
	failClone   atomic.Bool
	secondSHA   string
}

func newThreadSourceFixture(t *testing.T) *threadSourceFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	origin := newBareRepoFixture(t)
	work := t.TempDir()
	projectRoot := t.TempDir()
	mustGit(t, "", "clone", origin, work)
	mustGit(t, work, "config", "user.email", "test@example.com")
	mustGit(t, work, "config", "user.name", "Test")
	mustGit(t, "", "clone", origin, projectRoot)

	fleet := testFleet(t)
	if fleet.git == nil {
		t.Skip("git not installed")
	}
	fx := &threadSourceFixture{
		t:           t,
		fleet:       fleet,
		origin:      origin,
		work:        work,
		projectRoot: projectRoot,
		repoID:      "repo-1",
	}
	real := fleet.git
	fleet.git = &gitRunner{
		bin:        real.bin,
		askpassBin: real.askpassBin,
		exec: func(dir string, env []string, args ...string) ([]byte, error) {
			if fx.failClone.Load() && len(args) > 0 && strings.Contains(args[len(args)-1], ".tmp") {
				return []byte("simulated clone failure"), errors.New("simulated clone failure")
			}
			cmd := exec.Command(real.bin, args...)
			cmd.Dir = dir
			cmd.Env = env
			return cmd.CombinedOutput()
		},
	}
	if err := fleet.ws.AddProject(projectRoot); err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	id, ok := fleet.ws.ProjectID(projectRoot)
	if !ok {
		t.Fatal("project has no id")
	}
	fx.projectID = id
	if err := fleet.ws.PutRepo(Repo{ID: fx.repoID, URL: origin, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatalf("PutRepo: %v", err)
	}
	if err := fleet.ws.PutProjectSettings(projectRoot, ProjectSettings{
		Intake: ProjectIntake{RepoID: fx.repoID},
	}); err != nil {
		t.Fatalf("PutProjectSettings: %v", err)
	}
	fx.ts = newThreadSources(fleet)
	fx.secondSHA = fx.pushCommit(t, "next.txt", "second\n")
	return fx
}

func (fx *threadSourceFixture) pushCommit(t *testing.T, name, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(fx.work, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, fx.work, "add", name)
	mustGit(t, fx.work, "commit", "-m", "add "+name)
	mustGit(t, fx.work, "push", "origin", "main")
	return gitOut(t, fx.work, "rev-parse", "HEAD")
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestThreadSourceReadsTheBranchTheFactoryBuildsFrom(t *testing.T) {
	fx := newThreadSourceFixture(t)
	ctx := context.Background()
	root := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)
	if root == fx.projectRoot {
		t.Fatal("rootFor returned the project's folder, want a clean copy")
	}
	data, err := os.ReadFile(filepath.Join(root, "next.txt"))
	if err != nil {
		t.Fatalf("the copy lacks the newer commit's file: %v", err)
	}
	if string(data) != "second\n" {
		t.Fatalf("next.txt = %q, want second", data)
	}
	if _, err := os.Stat(filepath.Join(fx.projectRoot, "next.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("test premise broken: the project's folder is not behind (%v)", err)
	}
	if filepath.Base(root) != filepath.Base(fx.projectRoot) {
		t.Fatalf("copy folder = %q, want the project's folder name %q", filepath.Base(root), filepath.Base(fx.projectRoot))
	}
	if !strings.Contains(root, fx.secondSHA) {
		t.Fatalf("copy path = %q, want it under commit %s", root, fx.secondSHA)
	}
}

func TestThreadSourceBranchIsNotShadowedByATag(t *testing.T) {
	fx := newThreadSourceFixture(t)
	first := gitOut(t, fx.work, "rev-parse", "HEAD~1")
	mustGit(t, fx.work, "tag", "main", first)
	mustGit(t, fx.work, "push", "origin", "refs/tags/main")
	root := fx.ts.rootFor(context.Background(), fx.projectID, fx.projectRoot)
	if !strings.Contains(root, fx.secondSHA) {
		t.Fatalf("copy path = %q, want the branch head %s, not the tag's commit %s", root, fx.secondSHA, first)
	}
}

func TestThreadSourceIsReusedForTheSameCommit(t *testing.T) {
	fx := newThreadSourceFixture(t)
	ctx := context.Background()
	first := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)
	second := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)
	if first != second {
		t.Fatalf("second rootFor = %q, want the first copy %q", second, first)
	}
	entries, err := os.ReadDir(filepath.Join(fx.ts.dir, fx.projectID))
	if err != nil {
		t.Fatalf("read project sources: %v", err)
	}
	copies := 0
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			copies++
		}
	}
	if copies != 1 {
		t.Fatalf("commit folders = %d, want 1 reused copy", copies)
	}
}

func TestThreadSourceKeepsTheProjectsFolderName(t *testing.T) {
	fx := newThreadSourceFixture(t)
	root := fx.ts.rootFor(context.Background(), fx.projectID, fx.projectRoot)
	if got, want := filepath.Base(root), filepath.Base(fx.projectRoot); got != want {
		t.Fatalf("copy's last path part = %q, want %q", got, want)
	}
}

func TestThreadSourceWithoutARepositoryIsTheProjectsFolder(t *testing.T) {
	fx := newThreadSourceFixture(t)
	root := t.TempDir()
	if err := fx.fleet.ws.AddProject(root); err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	id, ok := fx.fleet.ws.ProjectID(root)
	if !ok {
		t.Fatal("project has no id")
	}
	if got := fx.ts.rootFor(context.Background(), id, root); got != root {
		t.Fatalf("rootFor without a repository = %q, want the project's folder %q", got, root)
	}
}

func TestThreadSourceWhenTheFetchFailsUsesTheNewestCopy(t *testing.T) {
	fx := newThreadSourceFixture(t)
	ctx := context.Background()
	root := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)
	fx.pushCommit(t, "third.txt", "third\n")
	if err := os.RemoveAll(fx.origin); err != nil {
		t.Fatal(err)
	}
	if got := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot); got != root {
		t.Fatalf("rootFor with a failed fetch = %q, want the newest copy %q", got, root)
	}
}

func TestThreadSourceWhenTheFirstFetchFailsUsesTheProjectsFolder(t *testing.T) {
	fx := newThreadSourceFixture(t)
	if err := os.RemoveAll(fx.origin); err != nil {
		t.Fatal(err)
	}
	if got := fx.ts.rootFor(context.Background(), fx.projectID, fx.projectRoot); got != fx.projectRoot {
		t.Fatalf("rootFor with a failed first fetch = %q, want the project's folder %q", got, fx.projectRoot)
	}
}

func TestThreadSourceLeavesNoHalfCopy(t *testing.T) {
	fx := newThreadSourceFixture(t)
	ctx := context.Background()
	fx.failClone.Store(true)
	if got := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot); got != fx.projectRoot {
		t.Fatalf("rootFor with a failed clone = %q, want the project's folder", got)
	}
	entries, err := os.ReadDir(filepath.Join(fx.ts.dir, fx.projectID))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read project sources: %v", err)
	}
	for _, entry := range entries {
		t.Fatalf("a failed clone left %q behind", entry.Name())
	}
	fx.failClone.Store(false)
	root := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)
	if root == fx.projectRoot {
		t.Fatal("a later clone still failed")
	}
	if _, err := os.Stat(filepath.Join(root, "next.txt")); err != nil {
		t.Fatalf("the later copy is incomplete: %v", err)
	}
}

func TestThreadSourcePruneKeepsNewestAndNamed(t *testing.T) {
	fx := newThreadSourceFixture(t)
	ctx := context.Background()
	c1 := fx.secondSHA
	root1 := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)
	c2 := fx.pushCommit(t, "c2.txt", "c2\n")
	root2 := fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)
	c3 := fx.pushCommit(t, "c3.txt", "c3\n")
	fx.ts.rootFor(ctx, fx.projectID, fx.projectRoot)

	old := time.Now().Add(-48 * time.Hour)
	for _, sha := range []string{c1, c2} {
		dir := filepath.Join(fx.ts.dir, fx.projectID, sha)
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatalf("age %s: %v", sha, err)
		}
	}
	// c3 stays newest (and recent); c2 is named in keep; c1 is neither.
	fx.ts.prune(map[string]bool{root2: true})

	if _, err := os.Stat(filepath.Join(fx.ts.dir, fx.projectID, c1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prune kept the old unnamed copy %s (%v)", c1, err)
	}
	if _, err := os.Stat(root1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prune kept %s (%v)", root1, err)
	}
	if _, err := os.Stat(filepath.Join(fx.ts.dir, fx.projectID, c2)); err != nil {
		t.Fatalf("prune removed the named copy %s: %v", c2, err)
	}
	if _, err := os.Stat(filepath.Join(fx.ts.dir, fx.projectID, c3)); err != nil {
		t.Fatalf("prune removed the newest copy %s: %v", c3, err)
	}
}

func TestThreadSourceNeverChangesTheProjectsFolder(t *testing.T) {
	fx := newThreadSourceFixture(t)
	dirty := filepath.Join(fx.projectRoot, "dirty.txt")
	if err := os.WriteFile(dirty, []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	headBefore := gitOut(t, fx.projectRoot, "rev-parse", "HEAD")
	statusBefore := gitOut(t, fx.projectRoot, "status", "--porcelain")
	_ = fx.ts.rootFor(context.Background(), fx.projectID, fx.projectRoot)
	if headAfter := gitOut(t, fx.projectRoot, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("project HEAD changed from %s to %s", headBefore, headAfter)
	}
	if statusAfter := gitOut(t, fx.projectRoot, "status", "--porcelain"); statusAfter != statusBefore {
		t.Fatalf("project status changed from %q to %q", statusBefore, statusAfter)
	}
	data, err := os.ReadFile(dirty)
	if err != nil || string(data) != "uncommitted\n" {
		t.Fatalf("uncommitted file changed: %q, %v", data, err)
	}
}
