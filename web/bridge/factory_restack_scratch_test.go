package bridge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestRestackRemovesGotmpScratch pins ML-04: a commit the restack replays
// once tracked .gotmp/x.log, and untracked ignored scratch under .gotmp would
// be overwritten by the replay. Restack removes untracked ignored files under
// .gotmp only; other untracked files are left untouched.
func TestRestackRemovesGotmpScratch(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	// The dependent's branch carries a commit that once tracked .gotmp/x.log
	// and a follow-up that removed it: the current checkout has no .gotmp.
	if err := os.MkdirAll(filepath.Join(f.depWork, ".gotmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.depWork, ".gotmp", "x.log"), []byte("scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.depWork, "add", "-f", ".gotmp/x.log")
	gitText(t, f.depWork, "commit", "-m", "a commit that once tracked scratch")
	gitText(t, f.depWork, "rm", "-f", ".gotmp/x.log")
	gitText(t, f.depWork, "commit", "-m", "scratch removed")
	gitText(t, f.depWork, "push", "origin", f.dep.Branch)

	// A check leaves untracked ignored scratch under .gotmp, and another
	// ignored file outside it: only .gotmp scratch blocks the replay.
	info := filepath.Join(f.depWork, ".git", "info")
	if err := os.MkdirAll(info, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info, "exclude"), []byte(".gotmp/\nkeep.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.depWork, ".gotmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.depWork, ".gotmp", "x.log"), []byte("untracked scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.depWork, "keep.tmp"), []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	newBase := f.onNeedBranch(func() {
		setLine(t, f.work, "line 12 need", "line 12 need moved")
	})
	head, tree, conflicts, err := g.Restack(ctx, f.dep, worker, f.needAt, newBase)
	if err != nil {
		t.Fatalf("Restack over .gotmp scratch: %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %v", conflicts)
	}
	if head == "" || tree == "" {
		t.Fatalf("Restack returned head=%q tree=%q", head, tree)
	}
	if _, err := os.Stat(filepath.Join(f.depWork, ".gotmp", "x.log")); !os.IsNotExist(err) {
		t.Fatalf("untracked ignored .gotmp scratch was not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.depWork, "keep.tmp")); err != nil {
		t.Fatalf("an ignored file outside .gotmp was touched: %v", err)
	}
	for _, n := range []string{"keep.tmp"} {
		if _, err := os.Stat(filepath.Join(f.depWork, n)); err != nil {
			t.Fatalf("another untracked file %s was touched: %v", n, err)
		}
	}
}

// TestMergeTargetRemovesGotmpScratch: the target merge cleans untracked ignored
// .gotmp scratch before merging, leaving other untracked files untouched.
func TestMergeTargetRemovesGotmpScratch(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	head := gitText(t, f.depWork, "rev-parse", "HEAD")

	info := filepath.Join(f.depWork, ".git", "info")
	if err := os.MkdirAll(info, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info, "exclude"), []byte(".gotmp/\nkeep.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.depWork, ".gotmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.depWork, ".gotmp", "x.log"), []byte("untracked scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.depWork, "keep.tmp"), []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The target branch tracks .gotmp/x.log, which the merge would write over
	// the untracked ignored scratch.
	target := f.onNeedBranch(func() {
		if err := os.MkdirAll(filepath.Join(f.work, ".gotmp"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.work, ".gotmp", "x.log"), []byte("target\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	newHead, tree, conflicts, err := g.MergeTarget(ctx, f.dep, worker, head, target)
	if err != nil {
		t.Fatalf("MergeTarget over .gotmp scratch: %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %v", conflicts)
	}
	if newHead == "" || tree == "" || newHead == head {
		t.Fatalf("MergeTarget returned head=%q tree=%q (old=%q)", newHead, tree, head)
	}
	if _, err := os.Stat(filepath.Join(f.depWork, "keep.tmp")); err != nil {
		t.Fatalf("an ignored file outside .gotmp was touched: %v", err)
	}
}
