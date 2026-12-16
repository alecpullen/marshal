package bridge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// publishSeedBranch pushes the item's branch with one commit past the base, as
// a seed publish does, and returns its head.
func publishSeedBranch(t *testing.T, bare, branch string) string {
	t.Helper()
	scratch := filepath.Join(t.TempDir(), "scratch")
	gitText(t, "", "clone", bare, scratch)
	gitText(t, scratch, "config", "user.email", "test@example.com")
	gitText(t, scratch, "config", "user.name", "Test")
	gitText(t, scratch, "switch", "-c", branch)
	if err := os.WriteFile(filepath.Join(scratch, "seed.md"), []byte("seeded\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, scratch, "add", "seed.md")
	gitText(t, scratch, "commit", "-m", "Seed factory plan and spec for item-1")
	gitText(t, scratch, "push", "origin", branch)
	return gitText(t, scratch, "rev-parse", "HEAD")
}

func respawnFixture(t *testing.T) (*factorySubagentWorkerFixture, FactoryItem, string) {
	t.Helper()
	bare := newBareRepoFixture(t)
	fx := newFactorySubagentWorkerFixture(t)
	// The fixture clones its own bare repository; replace it with this one.
	if err := fx.f.ws.PutRepo(Repo{ID: "repo-1", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fx.base = gitText(t, bare, "rev-parse", "main")
	fx.reportSettings(t, true, FactorySubagentSettings{})
	item := FactoryItem{
		ID: "item-1", RepoID: "repo-1", BaseSHA: fx.base, Branch: "marshal/factory/item-1",
		Approvals: []FactoryApproval{fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{})},
	}
	head := publishSeedBranch(t, bare, item.Branch)
	return fx, item, head
}

func spawnedCheckout(t *testing.T, fx *factorySubagentWorkerFixture, item FactoryItem, role string) (FactoryWorker, string) {
	t.Helper()
	w, err := fx.f.SpawnFactoryWorker(context.Background(), item, role, "spawn-"+role)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := fx.f.ws.Agent(w.AgentID)
	if !ok {
		t.Fatal("spawned agent not recorded")
	}
	return w, a.Project
}

func checkoutBranch(dir string) string {
	c := exec.Command("git", "symbolic-ref", "--quiet", "--short", "HEAD")
	c.Dir = dir
	out, err := c.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestFactoryRespawnedImplementerStartsOnItsBranch(t *testing.T) {
	ctx := context.Background()
	t.Run("later round starts on the branch at the round head", func(t *testing.T) {
		fx, item, head := respawnFixture(t)
		item.PRs = []FactoryPR{{Number: 7, HeadRef: item.Branch, HeadSHA: head}}
		item.Rounds = []FactoryRound{{Number: 1, BaseSHA: item.BaseSHA, HeadSHA: head}}
		w, dir := spawnedCheckout(t, fx, item, "implementer")
		if got := checkoutBranch(dir); got != item.Branch {
			t.Fatalf("implementer checkout is on %q, want %q (detached HEAD)", got, item.Branch)
		}
		if got := gitText(t, dir, "rev-parse", "HEAD"); got != head {
			t.Fatalf("implementer starts at %s, want the round head %s", got, head)
		}
		// The worker commits, and the publish step finds its branch and lands it.
		if err := os.WriteFile(filepath.Join(dir, "work.txt"), []byte("work\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitText(t, dir, "add", "work.txt")
		gitText(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "round 2")
		want := gitText(t, dir, "rev-parse", "HEAD")
		got, _, err := newFactoryGit(fx.f).Publish(ctx, item, w, head)
		if err != nil {
			t.Fatalf("publish: %v", err)
		}
		if got != want {
			t.Fatalf("published %s, want %s", got, want)
		}
	})
	t.Run("a round that has not published starts at the pull request head", func(t *testing.T) {
		fx, item, head := respawnFixture(t)
		// The worker was lost mid-round: the round records no head yet, and the
		// item has no round count to tell the base from the seeded branch.
		item.PRs = []FactoryPR{{Number: 7, HeadRef: item.Branch, HeadSHA: head}}
		item.Rounds = []FactoryRound{{Number: 1, BaseSHA: item.BaseSHA}}
		_, dir := spawnedCheckout(t, fx, item, "implementer")
		if got := checkoutBranch(dir); got != item.Branch {
			t.Fatalf("implementer checkout is on %q, want %q", got, item.Branch)
		}
		if got := gitText(t, dir, "rev-parse", "HEAD"); got != head {
			t.Fatalf("implementer starts at %s, want the seeded head %s, not the base %s", got, head, item.BaseSHA)
		}
		if !strings.Contains(gitText(t, dir, "log", "-1", "--format=%s"), "Seed factory plan") {
			t.Fatal("the worker's checkout does not carry the seed commit")
		}
	})
	t.Run("first run stays on the base for the seed", func(t *testing.T) {
		fx, item, _ := respawnFixture(t)
		_, dir := spawnedCheckout(t, fx, item, "implementer")
		if got := checkoutBranch(dir); got != "" {
			t.Fatalf("first-run implementer is on branch %q, want a detached base for Seed", got)
		}
		if got := gitText(t, dir, "rev-parse", "HEAD"); got != item.BaseSHA {
			t.Fatalf("first-run implementer starts at %s, want the base %s", got, item.BaseSHA)
		}
	})
	t.Run("a reviewer stays detached at the candidate head", func(t *testing.T) {
		fx, item, head := respawnFixture(t)
		item.PRs = []FactoryPR{{Number: 7, HeadRef: item.Branch, HeadSHA: head}}
		item.Rounds = []FactoryRound{{Number: 1, BaseSHA: item.BaseSHA, HeadSHA: head}}
		_, dir := spawnedCheckout(t, fx, item, "reviewer")
		if got := checkoutBranch(dir); got != "" {
			t.Fatalf("reviewer checkout is on branch %q, want detached", got)
		}
		if got := gitText(t, dir, "rev-parse", "HEAD"); got != head {
			t.Fatalf("reviewer starts at %s, want %s", got, head)
		}
	})
}

// A checkout a respawn left detached before the spawn learned to attach the
// branch is adopted by publish when its HEAD is built on the published head.
func TestFactoryPublishAttachesADetachedImplementerCheckout(t *testing.T) {
	ctx := context.Background()
	g, item, worker, work, bare := factoryGitFixture(t)
	// Publish the branch as a seed does, then leave the checkout detached on it.
	gitText(t, work, "switch", "-c", item.Branch)
	if err := os.WriteFile(filepath.Join(work, "seed.md"), []byte("seeded\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "seed.md")
	gitText(t, work, "commit", "-m", "seed")
	seeded := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "push", "origin", item.Branch)
	gitText(t, work, "switch", "--detach", seeded)
	gitText(t, work, "branch", "-D", item.Branch)
	if err := os.WriteFile(filepath.Join(work, "work.txt"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "work.txt")
	gitText(t, work, "commit", "-m", "round 2")
	want := gitText(t, work, "rev-parse", "HEAD")
	item.PRs = []FactoryPR{{Number: 7, HeadRef: item.Branch, HeadSHA: seeded}}
	item.Rounds = []FactoryRound{{Number: 1, BaseSHA: item.BaseSHA, HeadSHA: seeded}}

	got, _, err := g.Publish(ctx, item, worker, seeded)
	if err != nil {
		t.Fatalf("publish from a detached checkout: %v", err)
	}
	if got != want {
		t.Fatalf("published %s, want %s", got, want)
	}
	if b := checkoutBranch(work); b != item.Branch {
		t.Fatalf("checkout is on %q after publish, want %q", b, item.Branch)
	}
	if remote := gitText(t, bare, "rev-parse", item.Branch); remote != want {
		t.Fatalf("remote branch at %s, want %s", remote, want)
	}

	t.Run("a checkout that does not carry the published head is refused", func(t *testing.T) {
		g, item, worker, work, _ := factoryGitFixture(t)
		item.PRs = []FactoryPR{{Number: 7, HeadRef: item.Branch, HeadSHA: "0123456789abcdef0123456789abcdef01234567"}}
		item.Rounds = []FactoryRound{{Number: 1, HeadSHA: "0123456789abcdef0123456789abcdef01234567"}}
		gitText(t, work, "switch", "--detach", "HEAD")
		if _, _, err := g.Publish(ctx, item, worker, ""); err == nil {
			t.Fatal("publish adopted a detached checkout that does not descend from the published head")
		}
		if b := checkoutBranch(work); b != "" {
			t.Fatalf("checkout was attached to %q", b)
		}
	})
}
