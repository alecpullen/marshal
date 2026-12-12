package gitinfo

import (
	"os"
	"path/filepath"
	"testing"
)

// TestReadResolvesRelativeGitdirAgainstRepo pins that a linked worktree whose
// ".git" file records a path relative to the .git file itself is resolved
// against that directory, not against the process's working directory.
func TestReadResolvesRelativeGitdirAgainstRepo(t *testing.T) {
	root := t.TempDir()
	wt := filepath.Join(root, "wt")

	// A gitdir elsewhere in the tree, referenced relatively from wt/.git.
	gitdir := filepath.Join(root, "real-git", "worktrees", "wt")
	if err := os.MkdirAll(gitdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitdir, "HEAD"), []byte("ref: refs/heads/feature-x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: ../real-git/worktrees/wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Run from an unrelated working directory: a relative gitdir resolved
	// against the CWD would land nowhere and report InRepo=false.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.Chdir(other); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	Invalidate(wt)
	info := Read(wt)
	if !info.InRepo {
		t.Fatalf("InRepo=false for a relative gitdir; info=%+v", info)
	}
	if info.Branch != "feature-x" {
		t.Fatalf("Branch = %q, want feature-x", info.Branch)
	}
	if info.Worktree != "wt" {
		t.Fatalf("Worktree = %q, want wt", info.Worktree)
	}
}
