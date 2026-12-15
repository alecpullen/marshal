package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// The tests in this file hold the full statuses read to starting no git process
// (fast statuses spec D3): the checkout's HEAD is read from git's own files, and
// the unpushed count is kept per checkout until one of the two heads it was
// taken between moves.

// newHeadRepo builds one git repository with a single commit on main and
// answers its path.
func newHeadRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	benchGit(t, dir, "init", "-q", "-b", "main")
	benchGit(t, dir, "commit", "-q", "--allow-empty", "-m", "one")
	return dir
}

// TestFactoryCheckoutHeadReadsABranchRef proves the plain case: HEAD names a
// symbolic ref, and the branch it names holds the sha.
func TestFactoryCheckoutHeadReadsABranchRef(t *testing.T) {
	repo := newHeadRepo(t)

	got, err := factoryCheckoutHead(repo)
	if err != nil {
		t.Fatalf("read HEAD: %v", err)
	}
	if want := gitIn(t, repo, "rev-parse", "HEAD"); got != want {
		t.Fatalf("head = %q, want %q", got, want)
	}
}

// TestFactoryCheckoutHeadReadsAPackedRef proves a branch that git has packed is
// read too: after pack-refs the loose ref file is gone and the sha lives in
// packed-refs, which is what a long-lived mirror's checkouts look like.
func TestFactoryCheckoutHeadReadsAPackedRef(t *testing.T) {
	repo := newHeadRepo(t)
	want := gitIn(t, repo, "rev-parse", "HEAD")
	benchGit(t, repo, "pack-refs", "--all", "--prune")

	if _, err := os.Stat(filepath.Join(repo, ".git", "refs", "heads", "main")); !os.IsNotExist(err) {
		t.Fatalf("the loose ref survived pack-refs, so this is not the packed case: %v", err)
	}
	got, err := factoryCheckoutHead(repo)
	if err != nil {
		t.Fatalf("read a packed ref: %v", err)
	}
	if got != want {
		t.Fatalf("head = %q, want the packed ref's %q", got, want)
	}
}

// TestFactoryCheckoutHeadReadsADetachedHead proves a detached HEAD is read: the
// HEAD file holds the sha itself and no ref is followed.
func TestFactoryCheckoutHeadReadsADetachedHead(t *testing.T) {
	repo := newHeadRepo(t)
	benchGit(t, repo, "checkout", "-q", "--detach")

	headFile, err := os.ReadFile(filepath.Join(repo, ".git", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(strings.TrimSpace(string(headFile)), "ref: ") {
		t.Fatalf("the HEAD file still names a ref: %q", headFile)
	}
	got, err := factoryCheckoutHead(repo)
	if err != nil {
		t.Fatalf("read a detached HEAD: %v", err)
	}
	if want := gitIn(t, repo, "rev-parse", "HEAD"); got != want {
		t.Fatalf("head = %q, want %q", got, want)
	}
}

// TestFactoryCheckoutHeadFollowsAWorktreeGitFile proves a worktree is read: its
// .git is a file naming a per-worktree git directory, and the refs it holds
// live in the common directory that git directory points back at.
func TestFactoryCheckoutHeadFollowsAWorktreeGitFile(t *testing.T) {
	repo := newHeadRepo(t)
	tree := filepath.Join(t.TempDir(), "worker")
	benchGit(t, repo, "worktree", "add", "-q", tree, "-b", "worker-head")

	info, err := os.Stat(filepath.Join(tree, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if info.IsDir() {
		t.Fatalf("the worktree's .git is a directory, so this is not the gitfile case")
	}
	got, err := factoryCheckoutHead(tree)
	if err != nil {
		t.Fatalf("read a worktree's HEAD: %v", err)
	}
	if want := gitIn(t, tree, "rev-parse", "HEAD"); got != want {
		t.Fatalf("head = %q, want the worktree's %q", got, want)
	}
}

// TestFactoryCheckoutHeadRefusesWhatItCannotRead proves the reader reports a
// checkout it cannot follow rather than answering an empty head, which is what
// sends factoryWorkerFacts to the git process fallback.
func TestFactoryCheckoutHeadRefusesWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	if _, err := factoryCheckoutHead(dir); err == nil {
		t.Fatal("a directory with no .git was read as a checkout")
	}
	// A .git file naming nothing is the other shape that cannot be read.
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: /nowhere/at/all\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := factoryCheckoutHead(broken); err == nil {
		t.Fatal("a .git file naming a missing directory was read as a checkout")
	}
}

// TestFactoryWorkerFactsCountsGitWorkPerHeadChange proves the unpushed count is
// recomputed only when the checkout's HEAD or the pull request's head changes
// (fast statuses spec D3).
//
// The git runner is counted through its exec seam: reading HEAD from git's files
// costs no process, so the only process a steady read may start is the
// `rev-list --count` behind a count that has to be taken.
func TestFactoryWorkerFactsCountsGitWorkPerHeadChange(t *testing.T) {
	f, _, tree, _, item := parkedGitFactoryWorker(t)
	item.PRs = []FactoryPR{{Number: 7, State: "open", HeadSHA: "0000000000000000000000000000000000000000", BaseSHA: "base"}}

	var calls atomic.Int32
	f.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		calls.Add(1)
		return []byte("2\n"), nil
	}
	ctx := context.Background()

	_, first, unpushed, known := f.factoryWorkerFacts(ctx, item)
	if got := calls.Load(); got != 1 {
		t.Fatalf("the first read started %d git processes, want the one count: HEAD must come from git's files", got)
	}
	if !known || unpushed != 2 {
		t.Fatalf("unpushed = %d known %v, want the counted 2", unpushed, known)
	}

	// The same two heads: nothing is recounted.
	if _, again, _, _ := f.factoryWorkerFacts(ctx, item); again != first {
		t.Fatalf("head moved from %q to %q on an unchanged checkout", first, again)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("an unchanged read started %d git processes, want 0 more than the one count", got)
	}

	// The checkout moves and the count is taken again.
	gitIn(t, tree, "commit", "-q", "--allow-empty", "-m", "two")
	if _, moved, _, _ := f.factoryWorkerFacts(ctx, item); moved == first {
		t.Fatalf("head = %q after a commit, want the checkout's new HEAD", moved)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("a moved checkout started %d git processes, want the one recount", got)
	}

	// The pull request's head moves and the count is taken again.
	item.PRs[0].HeadSHA = "1111111111111111111111111111111111111111"
	f.factoryWorkerFacts(ctx, item)
	if got := calls.Load(); got != 3 {
		t.Fatalf("a moved pull request head started %d git processes, want the one recount", got)
	}
}

// TestFactoryWorkerFactsFallsBackToAProcess proves the git process is still used
// when the checkout's files cannot be read: the files are the fast path, never
// the only path.
func TestFactoryWorkerFactsFallsBackToAProcess(t *testing.T) {
	f, id, tree, _, item := parkedGitFactoryWorker(t)
	item.PRs = []FactoryPR{{Number: 7, State: "open", HeadSHA: "abc", BaseSHA: "base"}}
	// A .git file naming a directory that is not there: git's files cannot be
	// read, so the process is the only way to the head.
	if err := os.RemoveAll(filepath.Join(tree, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: /nowhere/at/all\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	f.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		calls.Add(1)
		real := args[4:]
		if dir != tree {
			t.Fatalf("git ran in %q, want the worker's checkout %q", dir, tree)
		}
		switch real[0] {
		case "rev-parse":
			return []byte("deadbeefcafe\n"), nil
		case "rev-list":
			return []byte("3\n"), nil
		}
		t.Fatalf("unexpected git call %v", real)
		return nil, nil
	}

	worker, head, unpushed, known := f.factoryWorkerFacts(context.Background(), item)
	if worker == nil || worker.AgentID != id {
		t.Fatalf("worker = %+v, want %s", worker, id)
	}
	if head != "deadbeefcafe" {
		t.Fatalf("head = %q, want the process fallback's answer", head)
	}
	if !known || unpushed != 3 {
		t.Fatalf("unpushed = %d known %v, want the counted 3", unpushed, known)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("the fallback started %d git processes, want rev-parse and rev-list", got)
	}
}

// TestFactoryStatusesStartsNoGitProcessWhenNothingChanged proves a full read
// that follows an unchanged journal starts no git process at all: the heads
// come from git's files and the counts are already known (spec D3).
func TestFactoryStatusesStartsNoGitProcessWhenNothingChanged(t *testing.T) {
	api, _ := benchFactoryJournal(t, 250)
	ctx := context.Background()

	// The first read is the one that pays: every checkout's count is taken here
	// and kept.
	if got := api.Statuses(ctx); len(got.Statuses) == 0 {
		t.Fatal("the first read answered no statuses")
	}

	var calls atomic.Int32
	api.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		calls.Add(1)
		return nil, os.ErrDeadlineExceeded
	}
	got := api.Statuses(ctx)
	if n := calls.Load(); n != 0 {
		t.Fatalf("an unchanged read started %d git processes, want none", n)
	}
	// The heads are still served, because they are read from git's files.
	heads := 0
	for _, st := range got.Statuses {
		if st.CheckoutHead != "" && st.UnpushedKnown {
			heads++
		}
	}
	if heads < 100 {
		t.Fatalf("%d items still report a known head, want the checkouts' heads", heads)
	}
}

// TestFactoryCheckoutHeadReadsAShaFromANewerRepository proves the reader accepts
// the object format git may write: a sha-256 repository's head is 64 hex
// characters, not 40.
func TestFactoryCheckoutHeadReadsAShaFromANewerRepository(t *testing.T) {
	dir := t.TempDir()
	benchGit(t, dir, "init", "-q", "-b", "main", "--object-format=sha256")
	benchGit(t, dir, "commit", "-q", "--allow-empty", "-m", "one")

	got, err := factoryCheckoutHead(dir)
	if err != nil {
		t.Fatalf("read a sha-256 checkout's HEAD: %v", err)
	}
	want := gitIn(t, dir, "rev-parse", "HEAD")
	if got != want {
		t.Fatalf("head = %q, want %q", got, want)
	}
	if len(got) != len(want) {
		t.Fatalf("head = %q, want the %s-character sha %q", got, strconv.Itoa(len(want)), want)
	}
}
