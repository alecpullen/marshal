package worktree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

var finishWT = Worktree{Path: "/repo/.marshal/worktrees/feat-x", Branch: "feat/x", Base: "sha-base"}

// newFinishFake returns a fake with a clean project at HEAD=sha-target and
// a clean worktree — the happy path each test then perturbs.
func newFinishFake() *FakeGitOps {
	g := NewFakeGitOps()
	g.Heads["/repo"] = "sha-target"
	g.Worktrees = append(g.Worktrees, finishWT.Path)
	g.WorktreeBranches[finishWT.Path] = finishWT.Branch
	return g
}

func TestFinishSquashConflictResetsMerge(t *testing.T) {
	g := newFinishFake()
	g.SquashMergeErr = fmt.Errorf("CONFLICT (content): Merge conflict in a.txt")

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{Squash: true})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if res.Merged || res.Reason != ReasonConflicts {
		t.Fatalf("res = %+v, want refused with %s", res, ReasonConflicts)
	}
	if len(res.Conflicted) != 1 || res.Conflicted[0] != "a.txt" {
		t.Fatalf("Conflicted = %v, want [a.txt]", res.Conflicted)
	}
	// A squash conflict must undo with reset --merge, never merge --abort
	// (--squash writes no MERGE_HEAD, so --abort fails and leaves the
	// conflicted index and SQUASH_MSG behind).
	if g.ResetMerges != 1 {
		t.Fatalf("ResetMerges = %d, want 1", g.ResetMerges)
	}
	if g.Aborts != 0 {
		t.Fatalf("Aborts = %d, want 0 on the squash path", g.Aborts)
	}
}

func TestFinishRefusesDirtyWorktreeWithoutMessage(t *testing.T) {
	g := newFinishFake()
	g.DirtyDirs[finishWT.Path] = true

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if res.Merged || res.Reason != ReasonDirtyWorktree {
		t.Fatalf("res = %+v, want refused with %s", res, ReasonDirtyWorktree)
	}
	if len(g.Merges)+len(g.SquashMerges) != 0 {
		t.Fatalf("merge attempted despite the guard: %v %v", g.Merges, g.SquashMerges)
	}
	if len(g.Commits) != 0 {
		t.Fatalf("commits = %v, want none", g.Commits)
	}
}

func TestFinishCommitsDirtyWorktreeWhenGivenAMessage(t *testing.T) {
	g := newFinishFake()
	g.DirtyDirs[finishWT.Path] = true
	g.NextHead = []string{"sha-wtcommit"}

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{CommitMessage: "wip"})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if len(g.Commits) != 1 || g.Commits[0] != "wip" {
		t.Fatalf("Commits = %v, want one worktree commit", g.Commits)
	}
	if !res.Merged {
		t.Fatalf("res = %+v, want merged", res)
	}
}

func TestFinishRefusesDirtyProject(t *testing.T) {
	g := newFinishFake()
	g.DirtyDirs["/repo"] = true

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if res.Merged || res.Reason != ReasonDirtyProject {
		t.Fatalf("res = %+v, want refused with %s", res, ReasonDirtyProject)
	}
	if len(g.Merges)+len(g.SquashMerges) != 0 {
		t.Fatalf("merge attempted despite the guard: %v %v", g.Merges, g.SquashMerges)
	}
}

func TestFinishRefusesMovedTarget(t *testing.T) {
	g := newFinishFake()
	g.Heads["/repo"] = "sha-moved"

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if res.Merged || res.Reason != ReasonTargetMoved {
		t.Fatalf("res = %+v, want refused with %s", res, ReasonTargetMoved)
	}
}

func TestFinishSquashSuccess(t *testing.T) {
	g := newFinishFake()
	g.NextHead = []string{"sha-squash"}

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{Squash: true, CommitMessage: "squash msg", DeleteBranch: true})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if !res.Merged || !res.SquashCommit {
		t.Fatalf("res = %+v, want a merged squash", res)
	}
	if len(g.SquashMerges) != 1 || g.SquashMerges[0] != finishWT.Branch {
		t.Fatalf("SquashMerges = %v", g.SquashMerges)
	}
	if len(g.Merges) != 0 {
		t.Fatalf("Merge called on the squash path: %v", g.Merges)
	}
	// One commit: the squash commit on the project. The worktree was clean.
	if len(g.Commits) != 1 || g.Commits[0] != "squash msg" {
		t.Fatalf("Commits = %v, want the squash message", g.Commits)
	}
	if res.Commit != "sha-squash" {
		t.Fatalf("Commit = %q, want the new HEAD", res.Commit)
	}
	if got := g.Removed; len(got) != 1 || got[0] != finishWT.Path {
		t.Fatalf("Removed = %v, want the worktree removed", got)
	}
	if len(g.Deleted) != 1 || g.Deleted[0] != finishWT.Branch || !g.DeletedForce[0] {
		t.Fatalf("Deleted = %v force=%v, want forced branch delete", g.Deleted, g.DeletedForce)
	}
}

func TestFinishSquashDefaultMessage(t *testing.T) {
	g := newFinishFake()

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{Squash: true})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if len(g.Commits) != 1 || g.Commits[0] != "squash: "+finishWT.Branch {
		t.Fatalf("Commits = %v, want the default squash message", g.Commits)
	}
	if !res.Merged || !res.SquashCommit {
		t.Fatalf("res = %+v, want a merged squash", res)
	}
}

func TestFinishNoFFSuccess(t *testing.T) {
	g := newFinishFake()
	// A real merge moves HEAD; the fake only does so via MergeFunc (or the
	// NextHead queue on a CommitAll, which the no-ff path never calls).
	g.MergeFunc = func(dir, branch string) error {
		g.Heads[dir] = "sha-merge"
		return nil
	}

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{DeleteBranch: true})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if !res.Merged || res.SquashCommit {
		t.Fatalf("res = %+v, want a merged no-ff finish", res)
	}
	if len(g.Merges) != 1 || g.Merges[0] != finishWT.Branch {
		t.Fatalf("Merges = %v", g.Merges)
	}
	if len(g.SquashMerges) != 0 {
		t.Fatalf("SquashMerge called on the no-ff path: %v", g.SquashMerges)
	}
	if len(g.Commits) != 0 {
		t.Fatalf("Commits = %v, want none on the no-ff path", g.Commits)
	}
	if res.Commit != "sha-merge" {
		t.Fatalf("Commit = %q, want the merge HEAD", res.Commit)
	}
	if len(g.Deleted) != 1 || g.DeletedForce[0] {
		t.Fatalf("Deleted = %v force=%v, want a plain -d delete", g.Deleted, g.DeletedForce)
	}
}

func TestFinishMergeConflictAbortsAndReportsFiles(t *testing.T) {
	g := newFinishFake()
	g.MergeErr = errors.New("CONFLICT (content): Merge conflict in a.go\nCONFLICT (content): Merge conflict in b.go\n")

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if res.Merged || res.Reason != ReasonConflicts {
		t.Fatalf("res = %+v, want refused with %s", res, ReasonConflicts)
	}
	if g.Aborts != 1 {
		t.Fatalf("Aborts = %d, want the merge aborted", g.Aborts)
	}
	want := []string{"a.go", "b.go"}
	if len(res.Conflicted) != len(want) {
		t.Fatalf("Conflicted = %v, want %v", res.Conflicted, want)
	}
	for i := range want {
		if res.Conflicted[i] != want[i] {
			t.Errorf("Conflicted[%d] = %q, want %q", i, res.Conflicted[i], want[i])
		}
	}
	// A refused merge cleans nothing up.
	if len(g.Removed) != 0 || len(g.Deleted) != 0 {
		t.Fatalf("cleanup ran on a refusal: Removed=%v Deleted=%v", g.Removed, g.Deleted)
	}
}

func TestFinishSquashConflictAborts(t *testing.T) {
	g := newFinishFake()
	g.SquashMergeErr = errors.New("CONFLICT (content): Merge conflict in a.go")

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{Squash: true})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if res.Merged || res.Reason != ReasonConflicts || len(res.Conflicted) != 1 {
		t.Fatalf("res = %+v, want conflicts with one file", res)
	}
	// A squash conflict undoes with reset --merge: merge --abort has no
	// MERGE_HEAD to act on (--squash never writes one) and would leave
	// the conflicted index and SQUASH_MSG behind.
	if g.ResetMerges != 1 {
		t.Fatalf("ResetMerges = %d, want the squash attempt reset", g.ResetMerges)
	}
	if g.Aborts != 0 {
		t.Fatalf("Aborts = %d, want none on the squash path", g.Aborts)
	}
}

func TestFinishDeleteBranchFalseRespected(t *testing.T) {
	g := newFinishFake()

	if _, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{}); err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if len(g.Deleted) != 0 {
		t.Fatalf("Deleted = %v, want the branch kept", g.Deleted)
	}
	if len(g.Removed) != 1 {
		t.Fatalf("Removed = %v, want the worktree removed", g.Removed)
	}
}

func TestFinishCommitErrorPropagates(t *testing.T) {
	g := newFinishFake()
	g.DirtyDirs[finishWT.Path] = true
	g.CommitErr = errors.New("no identity")

	if _, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{CommitMessage: "wip"}); err == nil {
		t.Fatal("CommitAll failure: want an error, got nil")
	}
	if len(g.Merges)+len(g.SquashMerges) != 0 {
		t.Fatalf("merge attempted after a failed commit: %v %v", g.Merges, g.SquashMerges)
	}
}

// TestFinishBranchSquashCommitFailureCleansIndexAndSquashMsg pins the squash
// path's second failure mode: the merge stages cleanly and the commit fails.
// The operator's checkout must not be left holding staged squash changes and a
// leftover .git/SQUASH_MSG — either one makes the next commit in that checkout
// silently absorb a merge the operator never asked for.
func TestFinishBranchSquashCommitFailureCleansIndexAndSquashMsg(t *testing.T) {
	repo := t.TempDir()
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	squashMsg := filepath.Join(gitDir, "SQUASH_MSG")
	if err := os.WriteFile(squashMsg, []byte("Squashed commit of the following:\n"), 0o644); err != nil {
		t.Fatalf("write SQUASH_MSG: %v", err)
	}

	g := newFinishFake()
	g.Heads[repo] = "sha-target"
	g.CommitErr = errors.New("fatal: unable to write new index file")

	if _, err := FinishBranch(g, repo, "sha-target", finishWT, FinishOptions{Squash: true, CommitMessage: "squash it"}); err == nil {
		t.Fatal("squash commit failure: want an error, got nil")
	}
	// The staged squash is undone exactly as a failed merge is (reset --merge),
	// not left in the index.
	if g.ResetMerges != 1 {
		t.Fatalf("ResetMerges = %d, want 1 after a failed squash commit", g.ResetMerges)
	}
	if g.Aborts != 0 {
		t.Fatalf("Aborts = %d, want 0 (--abort cannot undo a --squash)", g.Aborts)
	}
	if _, err := os.Stat(squashMsg); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("SQUASH_MSG still present after a failed squash commit: %v", err)
	}
	// Nothing is claimed as merged, and the branch/worktree survive so the
	// operator can retry.
	if len(g.Removed) != 0 || len(g.Deleted) != 0 {
		t.Fatalf("cleanup ran after a failed squash commit: removed=%v deleted=%v", g.Removed, g.Deleted)
	}
}

func TestOwnedByAgentDir(t *testing.T) {
	repo := t.TempDir()
	inside := filepath.Join(repo, ".marshal", "worktrees", "feat-x")
	if !OwnedByAgentDir(repo, inside) {
		t.Errorf("OwnedByAgentDir(%s) = false, want true", inside)
	}
	if OwnedByAgentDir(repo, filepath.Join(repo, "somewhere-else")) {
		t.Error("a sibling of the agent dir must not be owned")
	}
	if OwnedByAgentDir(repo, repo) {
		t.Error("the project root itself must not be owned")
	}
	if OwnedByAgentDir(repo, "/elsewhere/wt") {
		t.Error("an unrelated absolute path must not be owned")
	}
}

func TestOwnedByAgentDirRejectsSymlinkEscape(t *testing.T) {
	repo := t.TempDir()
	agentDir := filepath.Join(repo, ".marshal", "worktrees")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	escape := t.TempDir()
	// The path must exist: CanonicalPath's EvalSymlinks only resolves
	// symlinked parents for paths that are really there, and the fallback
	// for missing paths is purely lexical.
	wt := filepath.Join(escape, "wt")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(agentDir, "link")
	if err := os.Symlink(escape, link); err != nil {
		t.Fatal(err)
	}
	if OwnedByAgentDir(repo, filepath.Join(link, "wt")) {
		t.Error("a symlink escaping the agent dir must not be owned")
	}
}

// The project guard reads tracked changes, not "anything in git status": a
// project whose only noise is untracked files merges.
func TestFinishIgnoresUntrackedOnlyProject(t *testing.T) {
	g := newFinishFake()
	g.DirtyDirs["/repo"] = true     // git status is non-empty...
	g.Tracked["/repo"] = []string{} // ...but only with untracked files

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{Squash: true})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if !res.Merged {
		t.Fatalf("res = %+v, want merged", res)
	}
	if len(g.IndexCommits) != 1 {
		t.Fatalf("IndexCommits = %v, want the squash committed from the index only", g.IndexCommits)
	}
}

func TestFinishRefusalNamesTrackedChanges(t *testing.T) {
	g := newFinishFake()
	g.Tracked["/repo"] = []string{"a.go", "b.go"}

	res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{})
	if err != nil {
		t.Fatalf("FinishBranch: %v", err)
	}
	if res.Reason != ReasonDirtyProject || len(res.Blocking) != 2 {
		t.Fatalf("res = %+v, want project_dirty naming a.go and b.go", res)
	}
}

func TestFinishClassifiesUntrackedOverwriteAsBlocking(t *testing.T) {
	msg := "worktree git: merge --squash feat/x: exit status 1: error: The following untracked working tree files would be overwritten by merge:\n\tdocs/new.md\n\tnew.txt\nPlease move or remove them before you merge.\nAborting"
	for _, squash := range []bool{true, false} {
		g := newFinishFake()
		if squash {
			g.SquashMergeErr = errors.New(msg)
		} else {
			g.MergeErr = errors.New(msg)
		}
		res, err := FinishBranch(g, "/repo", "sha-target", finishWT, FinishOptions{Squash: squash})
		if err != nil {
			t.Fatalf("FinishBranch: %v", err)
		}
		if res.Reason != ReasonDirtyProject || len(res.Blocking) != 2 || res.Blocking[0] != "docs/new.md" || len(res.Conflicted) != 0 {
			t.Fatalf("squash=%v res = %+v, want project_dirty blocked by docs/new.md and new.txt", squash, res)
		}
	}
}
