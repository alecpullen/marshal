package bridge

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// adoptedAheadFixture publishes the item's branch from the checkout and then
// moves the delivery branch two commits ahead of the checkout from another
// clone, as a push outside the factory does. It records that head as the
// adopted head of the item's delivery pull request and returns the checkout's
// own head, the adopted head and the checkout.
func adoptedAheadFixture(t *testing.T) (*factoryGit, FactoryItem, FactoryWorker, string, string, string, string) {
	t.Helper()
	ctx := context.Background()
	g, item, worker, work, bare := factoryGitFixture(t)
	head, _, err := g.Seed(ctx, item, worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.Publish(ctx, item, worker, ""); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other")
	gitText(t, "", "clone", "--branch", item.Branch, bare, other)
	gitText(t, other, "config", "user.email", "test@example.com")
	gitText(t, other, "config", "user.name", "Test")
	commitTestFile(t, other, "a.txt", "a\n")
	adopted := commitTestFile(t, other, "b.txt", "b\n")
	gitText(t, other, "push", "origin", "HEAD:refs/heads/"+item.Branch)
	item.PRs = []FactoryPR{{Number: 1, HeadRef: item.Branch, BaseRef: "main", HeadSHA: adopted, BaseSHA: item.BaseSHA, State: "open", Draft: true}}
	return g, item, worker, work, bare, head, adopted
}

// TestResumeSyncsAdoptedHead holds the checkout to the adopted head before
// the implementer's turn: the fast-forward moves it, and the publication that
// follows pushes nothing because the checkout already stands on the branch.
func TestResumeSyncsAdoptedHead(t *testing.T) {
	ctx := context.Background()
	g, item, worker, work, _, published, adopted := adoptedAheadFixture(t)
	moved, err := g.syncAdoptedHead(ctx, item, worker)
	if err != nil {
		t.Fatalf("fast-forwarding the checkout: %v", err)
	}
	if !moved {
		t.Fatal("a checkout behind the adopted head was not synced")
	}
	if got := gitText(t, work, "rev-parse", "HEAD"); got != adopted {
		t.Fatalf("the checkout stands on %s, want the adopted head %s", got, adopted)
	}
	var mu sync.Mutex
	var pushes [][]string
	runner := g.fleet.git
	real := runner.exec
	runner.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		mu.Lock()
		for _, a := range args {
			if a == "push" {
				pushes = append(pushes, args)
				break
			}
		}
		mu.Unlock()
		if real != nil {
			return real(dir, env, args...)
		}
		cmd := exec.Command(runner.bin, args...)
		cmd.Dir = dir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			return out, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return out, nil
	}
	head, _, err := g.Publish(ctx, item, worker, adopted)
	if err != nil {
		t.Fatalf("publishing the synced checkout: %v", err)
	}
	if head != adopted {
		t.Fatalf("published head = %s, want the adopted head %s", head, adopted)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pushes) != 0 {
		t.Fatalf("a synced checkout was pushed anyway: %v", pushes)
	}
	_ = published
}

// TestResumeDirtyCheckoutGetsPromptInstead holds an uncommitted checkout to
// the prompt: it is left where it stands, and the section names both heads so
// the implementer catches it up itself.
func TestResumeDirtyCheckoutGetsPromptInstead(t *testing.T) {
	ctx := context.Background()
	g, item, worker, work, _, published, adopted := adoptedAheadFixture(t)
	if err := os.WriteFile(filepath.Join(work, "dirty.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	moved, err := g.syncAdoptedHead(ctx, item, worker)
	if err != nil {
		t.Fatalf("syncing a dirty checkout: %v", err)
	}
	if moved {
		t.Fatal("a dirty checkout was moved")
	}
	if got := gitText(t, work, "rev-parse", "HEAD"); got != published {
		t.Fatalf("the dirty checkout moved to %s, want %s", got, published)
	}
	remote, head, ok, err := g.adoptedHeadBehind(ctx, item, worker)
	if err != nil {
		t.Fatalf("reading the checkout: %v", err)
	}
	if !ok || remote != adopted || head != published {
		t.Fatalf("the heads = %q/%q ok=%v, want the adopted %q and the checkout %q", remote, head, ok, adopted, published)
	}
	got := factoryCheckoutBehindSection(remote, head, item.Branch)
	want := fmt.Sprintf("The delivery branch is at %s, ahead of your checkout at %s. Run `git fetch origin && git merge --ff-only origin/%s`, or merge it if you have commits of your own, then finish.\n", adopted, published, item.Branch)
	if got != want {
		t.Fatalf("section = %q, want %q", got, want)
	}
}
