package bridge

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSubmitAndPatchRejectFlagLikeRef: a ref reaches git as an argument, so one
// git would read as a flag — or as a commit range — is refused at both entry
// points that forward it, not only where it is finally used.
func TestSubmitAndPatchRejectFlagLikeRef(t *testing.T) {
	for _, ref := range []string{"--output=/tmp/x", "-f", "main..other", "a b", "main@{1}", "main/", "a\tb", ""} {
		if err := validateGitRef(ref); err == nil {
			t.Errorf("validateGitRef(%q) = nil", ref)
		}
	}
	for _, ref := range []string{"main", "refs/heads/feat/x", "v1.2.3", "0123abcd"} {
		if err := validateGitRef(ref); err != nil {
			t.Errorf("validateGitRef(%q) = %v", ref, err)
		}
	}

	// Submit refuses at the API boundary, before anything is queued or spawned.
	f := testFleet(t)
	if _, err := f.Submit(ctlContext(t), SpawnRequest{Title: "t", Prompt: "p", Ref: "--upload-pack=touch /tmp/pwned"}); err == nil {
		t.Fatal("Submit accepted a flag-like ref")
	}

	// The patch export refuses too, rather than handing git a flag as its base.
	g := testGitRunner(t)
	if _, err := g.FormatPatch(t.TempDir(), "--output=/tmp/pwned"); err == nil {
		t.Fatal("FormatPatch accepted a flag-like base")
	}
}

func TestFormatPatchAppliesOntoTheBase(t *testing.T) {
	origin := newBareRepoFixture(t)
	state := t.TempDir()
	g := testGitRunner(t)

	mirror, _ := g.EnsureMirror(state, origin, Credential{Kind: "none"})
	dir, err := g.PrepareTree(state, "a1", mirror, origin, "main")
	if err != nil {
		t.Fatal(err)
	}
	// The agent works on a branch off the base, so the patch is the
	// commits since the base rather than the whole history.
	mustGit(t, dir, "checkout", "-b", "agent-work")
	if err := os.WriteFile(filepath.Join(dir, "added.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "added.txt")
	mustGit(t, dir, "-c", "user.email=t@e.com", "-c", "user.name=T", "commit", "-m", "add a file")

	patch, err := g.FormatPatch(dir, "main")
	if err != nil {
		t.Fatalf("FormatPatch: %v", err)
	}
	if len(patch) == 0 {
		t.Fatal("empty patch")
	}

	// The patch must apply cleanly onto a fresh checkout of the base.
	fresh, err := g.PrepareTree(state, "a2", mirror, origin, "main")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "apply", "--check", "-")
	cmd.Dir = fresh
	cmd.Stdin = bytes.NewReader(patch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("patch does not apply onto the base: %v\n%s", err, out)
	}
}

func TestPatchRequiresATargetBranch(t *testing.T) {
	g := testGitRunner(t)
	if _, err := g.FormatPatch(t.TempDir(), ""); err == nil {
		t.Fatal("FormatPatch accepted an empty base; the output would be meaningless")
	}
}
