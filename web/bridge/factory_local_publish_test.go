package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLocalPublishTravelsNoBundle is design H3 decision 3: locally nothing
// travels. The local host reads its result in place and answers no bundle, the
// home still pushes from the checkout exactly as before, and a worker on
// another host that answers no bundle is refused.
func TestLocalPublishTravelsNoBundle(t *testing.T) {
	ctx := context.Background()
	g, item, worker, work, bare := factoryGitFixture(t)
	// The item's branch, with the worker's commit on it, as a first round
	// leaves it.
	gitText(t, work, "checkout", "-B", item.Branch)
	if err := os.WriteFile(filepath.Join(work, "work.txt"), []byte("the worker's work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "work.txt")
	gitText(t, work, "commit", "-m", "the worker's work")
	head := gitText(t, work, "rev-parse", "HEAD")
	tree := gitText(t, work, "rev-parse", "HEAD^{tree}")

	host := newFactoryLocalHost(g.fleet, nil, g)
	res, err := host.ProduceResult(ctx, item, worker, item.BaseSHA)
	if err != nil {
		t.Fatalf("the local host's result: %v", err)
	}
	if res.Bundle != nil {
		t.Fatalf("the local host produced a bundle: %+v", res.Bundle)
	}
	if res.HeadSHA != head || res.TreeSHA != tree {
		t.Fatalf("local result = %q/%q, want %q/%q", res.HeadSHA, res.TreeSHA, head, tree)
	}

	fx := &factoryEffects{fleet: g.fleet, git: g}
	gotHead, gotTree, err := fx.pushResult(ctx, item, worker, res, item.BaseSHA, "", false)
	if err != nil {
		t.Fatalf("the local publish: %v", err)
	}
	if gotHead != head || gotTree != tree {
		t.Fatalf("local publish = %q/%q, want %q/%q", gotHead, gotTree, head, tree)
	}
	if pushed := gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch); pushed != head {
		t.Fatalf("the forge's branch is %s, want %s", pushed, head)
	}

	// A worker on a peer host must send its result as a bundle.
	peer := worker
	peer.Host = "peer-a"
	if _, _, err := fx.pushResult(ctx, item, peer, res, item.BaseSHA, "", false); err == nil || !strings.Contains(err.Error(), "no result bundle") {
		t.Fatalf("a peer result with no bundle was not refused: %v", err)
	}
}
