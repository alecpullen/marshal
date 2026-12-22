package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// publishBranchFixture seeds and publishes the item's branch from the
// checkout, so the delivery branch stands on the published head and the
// checkout is clean on it.
func publishBranchFixture(t *testing.T) (*factoryGit, FactoryItem, FactoryWorker, string, string, string) {
	t.Helper()
	g, item, worker, work, bare := factoryGitFixture(t)
	head, _, err := g.Seed(context.Background(), item, worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.Publish(context.Background(), item, worker, ""); err != nil {
		t.Fatal(err)
	}
	return g, item, worker, work, bare, head
}

// deliveryClone clones the delivery branch into its own checkout, so commits
// pushed from it stand on the branch without the factory's checkout holding
// them.
func deliveryClone(t *testing.T, bare string, item FactoryItem) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	gitText(t, "", "clone", "--branch", item.Branch, bare, other)
	gitText(t, other, "config", "user.email", "test@example.com")
	gitText(t, other, "config", "user.name", "Test")
	return other
}

func commitTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, dir, "add", name)
	gitText(t, dir, "commit", "-m", "add "+name)
	return gitText(t, dir, "rev-parse", "HEAD")
}

// TestPublishRefusesAncestorHead holds a publish that would rewind the
// delivery branch: the checkout's head is an ancestor of the remote head, so
// the push is refused with errFactoryPublishRewind and the remote is left
// where it was.
func TestPublishRefusesAncestorHead(t *testing.T) {
	ctx := context.Background()
	g, item, worker, _, bare, _ := publishBranchFixture(t)
	other := deliveryClone(t, bare, item)
	commitTestFile(t, other, "a.txt", "a\n")
	adopted := commitTestFile(t, other, "b.txt", "b\n")
	gitText(t, other, "push", "origin", "HEAD:refs/heads/"+item.Branch)
	// The checkout still stands on the published head, an ancestor of the
	// remote head: publishing it would discard the adopted commits.
	_, _, err := g.Publish(ctx, item, worker, "")
	if !errors.Is(err, errFactoryPublishRewind) {
		t.Fatalf("a publish that would rewind the delivery branch = %v, want errFactoryPublishRewind", err)
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch); got != adopted {
		t.Fatalf("the refused publish moved the delivery branch to %s, want %s", got, adopted)
	}
}

// TestPublishDivergedStillLeased holds the existing leased push: a checkout
// whose head diverges from the remote head replaces it under the lease.
func TestPublishDivergedStillLeased(t *testing.T) {
	ctx := context.Background()
	g, item, worker, work, bare, _ := publishBranchFixture(t)
	other := deliveryClone(t, bare, item)
	commitTestFile(t, other, "a.txt", "a\n")
	adopted := commitTestFile(t, other, "b.txt", "b\n")
	gitText(t, other, "push", "origin", "HEAD:refs/heads/"+item.Branch)
	head := commitTestFile(t, work, "own.txt", "own\n")
	if _, _, err := g.PublishLease(ctx, item, worker, adopted); err != nil {
		t.Fatalf("a diverged head is still published leased: %v", err)
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch); got != head {
		t.Fatalf("the delivery branch = %s, want the leased push's head %s", got, head)
	}
}

// TestPublishDescendantFastForwards holds the existing fast-forward: a head
// built on the published head is published without a lease.
func TestPublishDescendantFastForwards(t *testing.T) {
	ctx := context.Background()
	g, item, worker, work, bare, published := publishBranchFixture(t)
	commitTestFile(t, work, "a.txt", "a\n")
	head := commitTestFile(t, work, "b.txt", "b\n")
	if _, _, err := g.Publish(ctx, item, worker, published); err != nil {
		t.Fatalf("a head built on the published one was refused: %v", err)
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch); got != head {
		t.Fatalf("the delivery branch = %s, want the published head %s", got, head)
	}
}
