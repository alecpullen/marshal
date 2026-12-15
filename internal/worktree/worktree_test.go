package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/app/config"
)

func TestEnsureWorktreeCreates(t *testing.T) {
	g := NewFakeGitOps()
	g.Refs["main"] = "1111111111111111111111111111111111111111"

	wt, err := EnsureWorktree(g, "/repo", "/run/worktrees", "pipeline/my-plan", "main", WorktreeSetup{})
	if err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	if wt.Branch != "pipeline/my-plan" {
		t.Errorf("Branch = %q", wt.Branch)
	}
	if want := filepath.Join("/run/worktrees", "pipeline-my-plan"); wt.Path != want {
		t.Errorf("Path = %q, want %q", wt.Path, want)
	}
	if wt.Base != g.Refs["main"] {
		t.Errorf("Base = %q, want the start ref SHA", wt.Base)
	}
	if len(g.Added) != 1 {
		t.Fatalf("WorktreeAdd called %d times, want 1", len(g.Added))
	}
}

func TestEnsureWorktreeReusesExistingBranch(t *testing.T) {
	g := NewFakeGitOps()
	g.Refs["main"] = "1111111111111111111111111111111111111111"
	branch := "pipeline/my-plan"
	g.Branches[branch] = true
	g.Worktrees = append(g.Worktrees, filepath.Join("/run/worktrees", "pipeline-my-plan"))
	g.Refs[branch] = "2222222222222222222222222222222222222222"

	wt, err := EnsureWorktree(g, "/repo", "/run/worktrees", branch, "main", WorktreeSetup{})
	if err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	if len(g.Added) != 0 {
		t.Errorf("WorktreeAdd called on a resume: %v", g.Added)
	}
	if wt.Base != g.Refs[branch] {
		t.Errorf("Base = %q, want %q", wt.Base, g.Refs[branch])
	}
}

func TestEnsureWorktreeBranchWithoutWorktree(t *testing.T) {
	g := NewFakeGitOps()
	g.Refs["main"] = "1111111111111111111111111111111111111111"
	g.Branches["pipeline/my-plan"] = true

	if _, err := EnsureWorktree(g, "/repo", "/run/worktrees", "pipeline/my-plan", "main", WorktreeSetup{}); err == nil {
		t.Fatal("branch exists but no worktree: want error, got nil")
	}
}

func TestFakeGitOpsRecordsMergeAbortAndDelete(t *testing.T) {
	f := NewFakeGitOps()
	if err := f.Merge("/repo", "feat/x"); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if got := f.Merges; len(got) != 1 || got[0] != "feat/x" {
		t.Fatalf("Merges = %v", got)
	}
	if err := f.MergeAbort("/repo"); err != nil {
		t.Fatalf("MergeAbort: %v", err)
	}
	if f.Aborts != 1 {
		t.Fatalf("Aborts = %d, want 1", f.Aborts)
	}
	if err := f.BranchDelete("/repo", "feat/x", true); err != nil {
		t.Fatalf("BranchDelete: %v", err)
	}
	if got := f.Deleted; len(got) != 1 || got[0] != "feat/x" {
		t.Fatalf("Deleted = %v", got)
	}
}

// MergeErr lets a test drive the conflict path without a real repository.
func TestFakeGitOpsMergeErrIsReturned(t *testing.T) {
	f := NewFakeGitOps()
	f.MergeErr = errors.New("CONFLICT (content): Merge conflict in a.go")
	if err := f.Merge("/repo", "feat/x"); err == nil {
		t.Fatal("expected the injected merge error")
	}
}

func TestFakeGitOpsRecordsCalls(t *testing.T) {
	g := NewFakeGitOps()
	g.Refs["main"] = "1111111111111111111111111111111111111111"

	if _, err := EnsureWorktree(g, "/repo", "/run/worktrees", "pipeline/my-plan", "main", WorktreeSetup{}); err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	got := g.Calls()
	want := []string{"BranchExists", "RevParse", "WorktreeAdd"}
	if len(got) != len(want) {
		t.Fatalf("Calls() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Calls()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// A non-local seed path short-circuits in SeedIntoWorktree with a warning
// before touching disk, so it proves the fresh branch seeds from setup.Config
// without needing a real checkout.
func TestEnsureWorktreeFreshCarriesSetup(t *testing.T) {
	g := NewFakeGitOps()
	g.Refs["main"] = "1111111111111111111111111111111111111111"

	setup := WorktreeSetup{Config: config.WorktreeConfig{
		Seed:       []config.WorktreeSeed{{Path: "/etc/passwd", Mode: "copy"}},
		SetupHooks: []config.WorktreeSetupHook{{Command: "npm install"}, {Command: "go generate ./..."}},
	}}
	wt, err := EnsureWorktree(g, "/repo", "/run/worktrees", "feat/x", "main", setup)
	if err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	if !wt.Fresh {
		t.Fatal("Fresh = false on the creation branch")
	}
	if len(wt.SeedWarnings) != 1 || !strings.Contains(wt.SeedWarnings[0], "not a repo-relative path") {
		t.Fatalf("SeedWarnings = %v, want exactly the non-local-path warning", wt.SeedWarnings)
	}
	if len(wt.SetupPlan.Hooks) != 2 || wt.SetupPlan.Hooks[0].Command != "npm install" || wt.SetupPlan.Hooks[1].Command != "go generate ./..." {
		t.Fatalf("SetupPlan.Hooks = %+v, want the configured hooks in order", wt.SetupPlan.Hooks)
	}
}

func TestEnsureWorktreeReuseHasNoSetup(t *testing.T) {
	g := NewFakeGitOps()
	g.Refs["main"] = "1111111111111111111111111111111111111111"
	branch := "feat/x"
	g.Branches[branch] = true
	g.Worktrees = append(g.Worktrees, filepath.Join("/run/worktrees", "feat-x"))
	g.Refs[branch] = "2222222222222222222222222222222222222222"

	wt, err := EnsureWorktree(g, "/repo", "/run/worktrees", branch, "main", WorktreeSetup{Config: config.WorktreeConfig{
		SetupHooks: []config.WorktreeSetupHook{{Command: "npm install"}},
	}})
	if err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	if wt.Fresh {
		t.Error("Fresh = true on the resume branch")
	}
	if len(wt.SeedWarnings) != 0 || len(wt.SetupPlan.Hooks) != 0 {
		t.Errorf("resume carried setup state: SeedWarnings=%v SetupPlan=%+v", wt.SeedWarnings, wt.SetupPlan)
	}
}

// TestEnsureWorktreeReattachesThroughSymlinkedRoot pins the resume branch's
// path comparison: git reports the worktree under the canonical root, while a
// caller holding a symlinked spelling of the same root must still recognise it
// as the existing worktree instead of reporting "branch exists but has no
// worktree" (or nesting a second WorktreeAdd under it).
func TestEnsureWorktreeReattachesThroughSymlinkedRoot(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	worktreesDir := filepath.Join(realRoot, "run", "worktrees")
	if err := os.MkdirAll(worktreesDir, 0o755); err != nil {
		t.Fatalf("mkdir worktrees dir: %v", err)
	}
	linkedRoot := filepath.Join(base, "linked")
	if err := os.Symlink(realRoot, linkedRoot); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	branch := "pipeline/my-plan"
	// git reports (and created) the worktree under the resolved root.
	canonicalPath := filepath.Join(worktreesDir, "pipeline-my-plan")
	if err := os.MkdirAll(canonicalPath, 0o755); err != nil {
		t.Fatalf("mkdir worktree: %v", err)
	}

	g := NewFakeGitOps()
	g.Refs["main"] = "1111111111111111111111111111111111111111"
	g.Branches[branch] = true
	g.Refs[branch] = "2222222222222222222222222222222222222222"
	g.Worktrees = append(g.Worktrees, canonicalPath)

	// The caller names the same worktrees dir through the symlinked root.
	symlinkedDir := filepath.Join(linkedRoot, "run", "worktrees")
	wt, err := EnsureWorktree(g, "/repo", symlinkedDir, branch, "main", WorktreeSetup{})
	if err != nil {
		t.Fatalf("EnsureWorktree through a symlinked root: %v", err)
	}
	if len(g.Added) != 0 {
		t.Errorf("WorktreeAdd called on a resume through a symlinked root: %v", g.Added)
	}
	if wt.Fresh {
		t.Error("Fresh = true on the resume branch")
	}
	if wt.Base != g.Refs[branch] {
		t.Errorf("Base = %q, want %q", wt.Base, g.Refs[branch])
	}
	if wt.Path != WorktreePath(symlinkedDir, branch) {
		t.Errorf("Path = %q, want the caller's spelling %q", wt.Path, WorktreePath(symlinkedDir, branch))
	}
}
