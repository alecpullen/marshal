package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateProjectRootIgnoresRootCwd: a service manager can start the bridge
// in "/". Trusting the working directory there would make every absolute path a
// "trusted root" and silently empty the allowlist, so the filesystem root is
// never a base.
func TestValidateProjectRootIgnoresRootCwd(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(string(filepath.Separator)); err != nil {
		t.Skipf("cannot chdir to the filesystem root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	if err := ValidateProjectRoot("/etc"); err == nil {
		t.Fatal("a bridge run from / trusted /etc as a project")
	}
	// The other bases still work: a temp directory is under TMPDIR.
	if err := ValidateProjectRoot(t.TempDir()); err != nil {
		t.Fatalf("temp project from / = %v, want it trusted", err)
	}
}

// gitCheckout returns a temporary directory that reads as the top of a git
// checkout: the project gate and the isolation check look only for a .git
// entry, so a fixture project needs no git binary and no commit.
func gitCheckout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// A project Marshal offers is the top of a git checkout: the add route refuses
// anything else, so a plain directory can no longer be registered and sit in
// the composer as a target that cannot run.
func TestProjectAddRefusalRequiresAGitCheckout(t *testing.T) {
	checkout := t.TempDir()
	if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := projectAddRefusal(checkout); err != nil {
		t.Fatalf("projectAddRefusal(checkout %q) = %v, want nil", checkout, err)
	}

	// A linked worktree carries a .git file rather than a directory, and it is
	// still a checkout.
	worktree := t.TempDir()
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: /elsewhere/.git/worktrees/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := projectAddRefusal(worktree); err != nil {
		t.Fatalf("projectAddRefusal(worktree %q) = %v, want nil", worktree, err)
	}

	plain := t.TempDir()
	err := projectAddRefusal(plain)
	if err == nil {
		t.Fatalf("projectAddRefusal(%q) = nil, want a refusal", plain)
	}
	if !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("refusal = %q, want it to name the missing git repository", err)
	}
	if !strings.Contains(err.Error(), plain) {
		t.Errorf("refusal = %q, want it to name the root %q", err, plain)
	}
}
