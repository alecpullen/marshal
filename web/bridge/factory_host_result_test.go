package bridge

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// resultFixture is the home, its mirror, and a peer host's checkout of one
// item's branch. The host's checkout was cut from the host's mirror, which in
// this plan is the home's mirror fed by bundles (design H3, decision 4), and
// made the worker's commits on the item's branch.
type resultFixture struct {
	*bundleFixture
	hostWork string
	head     string
	tree     string
	item     FactoryItem
	worker   FactoryWorker
}

func newResultFixture(t *testing.T) *resultFixture {
	t.Helper()
	f := newBundleFixture(t)
	hostWork := filepath.Join(t.TempDir(), "hostcheckout")
	gitText(t, "", "clone", f.home, hostWork)
	gitText(t, hostWork, "config", "user.email", "test@example.com")
	gitText(t, hostWork, "config", "user.name", "Test")
	branch := "marshal/factory/item-1"
	gitText(t, hostWork, "checkout", "-B", branch, f.base)
	if err := os.WriteFile(filepath.Join(hostWork, "work.txt"), []byte("the worker's work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, hostWork, "add", "work.txt")
	gitText(t, hostWork, "commit", "-m", "the worker's work")
	head := gitText(t, hostWork, "rev-parse", "HEAD")
	tree := gitText(t, hostWork, "rev-parse", "HEAD^{tree}")
	item := FactoryItem{ID: "item-1", RepoID: "repo", Branch: branch, BaseSHA: f.base}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s-1", Role: "implementer", SpawnEffectID: "spawn-1", Host: "peer-a"}
	return &resultFixture{bundleFixture: f, hostWork: hostWork, head: head, tree: tree, item: item, worker: worker}
}

// resultBundle makes the bundle the host would send for a result.
func (f *resultFixture) resultBundle(t *testing.T, base, head string) factoryBundleResult {
	t.Helper()
	res, err := factoryHostResultBundle(context.Background(), f.git, f.hostWork, base, head, factoryBundleLimitDefault, t.TempDir())
	if err != nil {
		t.Fatalf("the host's result bundle: %v", err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// forgeBranch answers the forge's head of the item's branch, and whether the
// branch exists at all.
func (f *resultFixture) forgeBranch(t *testing.T) (string, bool) {
	t.Helper()
	out, err := gitTextErr(t, f.forge, "rev-parse", "--verify", "refs/heads/"+f.item.Branch)
	return out, err == nil
}

// TestResultBundleIsVerifiedAndPushedFromTheHome is design H3 decision 2: the
// host sends the commits from the base the home named up to its head, the home
// verifies the bundle, fetches it into its own mirror and pushes from there —
// with the forge credential and the remote checks that stay on the home.
func TestResultBundleIsVerifiedAndPushedFromTheHome(t *testing.T) {
	ctx := context.Background()
	f := newResultFixture(t)
	res := f.resultBundle(t, f.base, f.head)

	// The bundle carries the worker's head and the commits since the base the
	// home named, and names that base as its prerequisite.
	copied, path := f.copyBundle(res)
	contains, requires := bundleRefs(t, f.home, path)
	if len(contains) != 1 || contains[0] != f.head {
		t.Fatalf("result bundle carries %v, want only %s", contains, f.head)
	}
	if len(requires) != 1 || requires[0] != f.base {
		t.Fatalf("result bundle requires %v, want the base %s only", requires, f.base)
	}

	g := newFactoryGit(f.fleet)
	hosted := factoryHostResult{HeadSHA: f.head, TreeSHA: f.tree, Bundle: &copied}
	head, tree, err := g.pushHostResult(ctx, f.item, f.worker, hosted, f.base, "", false)
	if err != nil {
		t.Fatalf("push the host's result from the home: %v", err)
	}
	if head != f.head || tree != f.tree {
		t.Fatalf("pushed %q/%q, want %q/%q", head, tree, f.head, f.tree)
	}
	if got, ok := f.forgeBranch(t); !ok || got != f.head {
		t.Fatalf("the forge's branch is %q (exists=%v), want %s", got, ok, f.head)
	}
	// The home's own mirror holds the result, so another host's bundle can
	// carry it without the home going back to the forge.
	if got := gitText(t, f.home, "rev-parse", "refs/heads/"+f.item.Branch); got != f.head {
		t.Fatalf("the home's mirror is at %s, want %s", got, f.head)
	}
	if _, err := gitTextErr(t, f.home, "cat-file", "-e", f.head+"^{commit}"); err != nil {
		t.Fatalf("the home's mirror does not hold the result head %s", f.head)
	}
}

// TestResultNotDescendingFromTheBaseIsRefused is design H3 decisions 2 and 5: a
// head the home cannot prove descends from the base it named is refused, the
// outcome says why, and nothing is pushed.
func TestResultNotDescendingFromTheBaseIsRefused(t *testing.T) {
	ctx := context.Background()
	f := newResultFixture(t)

	// An unrelated line of history the home also holds: an orphan branch, so
	// nothing in it descends from the base the home names.
	gitText(t, f.work, "checkout", "--orphan", "side")
	if err := os.WriteFile(filepath.Join(f.work, "side.txt"), []byte("side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.work, "add", "side.txt")
	gitText(t, f.work, "commit", "-m", "an unrelated root")
	side := gitText(t, f.work, "rev-parse", "HEAD")
	gitText(t, f.work, "push", "origin", "side")
	gitText(t, f.work, "checkout", "main")
	f.syncHome()
	// The host's checkout reaches the side commit through its mirror, which in
	// this plan is fed from the home's.
	gitText(t, f.hostWork, "fetch", f.home, "refs/heads/side:refs/heads/side")

	gitText(t, f.hostWork, "checkout", "-B", f.item.Branch, side)
	if err := os.WriteFile(filepath.Join(f.hostWork, "work2.txt"), []byte("work on the side line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.hostWork, "add", "work2.txt")
	gitText(t, f.hostWork, "commit", "-m", "work on the side line")
	head := gitText(t, f.hostWork, "rev-parse", "HEAD")
	tree := gitText(t, f.hostWork, "rev-parse", "HEAD^{tree}")

	res := f.resultBundle(t, f.base, head)
	g := newFactoryGit(f.fleet)
	hosted := factoryHostResult{HeadSHA: head, TreeSHA: tree, Bundle: &res}
	_, _, err := g.pushHostResult(ctx, f.item, f.worker, hosted, f.base, "", false)
	if err == nil || !strings.Contains(err.Error(), "does not descend from the base") {
		t.Fatalf("a result off the named base was not refused: %v", err)
	}
	if got, ok := f.forgeBranch(t); ok {
		t.Fatalf("the refused result reached the forge at %s", got)
	}
	if _, err := gitTextErr(t, f.home, "rev-parse", "--verify", "refs/heads/"+f.item.Branch); err == nil {
		t.Fatalf("the refused result moved the home's mirror")
	}
}

// TestResultWithAForeignHeadIsRefused is design H3 decision 5: a bundle that
// names a head the item did not produce — or does not match its checksum — is
// refused, the outcome says why, and nothing is pushed.
func TestResultWithAForeignHeadIsRefused(t *testing.T) {
	ctx := context.Background()
	t.Run("a bundle carrying another head", func(t *testing.T) {
		f := newResultFixture(t)
		// The host makes a second commit and bundles that one, while the result
		// claims the first: the bundle's head is foreign to the item's result.
		if err := os.WriteFile(filepath.Join(f.hostWork, "other.txt"), []byte("another head\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitText(t, f.hostWork, "add", "other.txt")
		gitText(t, f.hostWork, "commit", "-m", "another head")
		foreign := gitText(t, f.hostWork, "rev-parse", "HEAD")
		res := f.resultBundle(t, f.base, foreign)

		g := newFactoryGit(f.fleet)
		hosted := factoryHostResult{HeadSHA: f.head, TreeSHA: f.tree, Bundle: &res}
		_, _, err := g.pushHostResult(ctx, f.item, f.worker, hosted, f.base, "", false)
		if err == nil || !strings.Contains(err.Error(), "does not carry the produced head") {
			t.Fatalf("a bundle with a foreign head was not refused: %v", err)
		}
		if got, ok := f.forgeBranch(t); ok {
			t.Fatalf("the refused result reached the forge at %s", got)
		}
		if _, err := gitTextErr(t, f.home, "rev-parse", "--verify", "refs/heads/"+f.item.Branch); err == nil {
			t.Fatalf("the refused result moved the home's mirror")
		}
	})
	t.Run("a bundle whose checksum does not match", func(t *testing.T) {
		f := newResultFixture(t)
		res := f.resultBundle(t, f.base, f.head)
		res.SHA256 = strings.Repeat("0", 64)
		g := newFactoryGit(f.fleet)
		hosted := factoryHostResult{HeadSHA: f.head, TreeSHA: f.tree, Bundle: &res}
		_, _, err := g.pushHostResult(ctx, f.item, f.worker, hosted, f.base, "", false)
		if err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatalf("a tampered bundle was not refused: %v", err)
		}
		if got, ok := f.forgeBranch(t); ok {
			t.Fatalf("the tampered result reached the forge at %s", got)
		}
	})
}

// trackingReadCloser records whether its stream was closed.
type trackingReadCloser struct {
	io.ReadCloser
	closed bool
}

func (c *trackingReadCloser) Close() error {
	c.closed = true
	return c.ReadCloser.Close()
}

// TestResultBundleBodyIsClosedAtTheHome pins that the home is the receiving
// side of a host's result bundle and closes its stream, whether the bundle is
// accepted or refused.
func TestResultBundleBodyIsClosedAtTheHome(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		tamper bool
	}{
		{name: "an accepted bundle"},
		{name: "a refused bundle", tamper: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResultFixture(t)
			res := f.resultBundle(t, f.base, f.head)
			body := &trackingReadCloser{ReadCloser: res.Body}
			res.Body = body
			if tc.tamper {
				res.SHA256 = strings.Repeat("0", 64)
			}
			g := newFactoryGit(f.fleet)
			hosted := factoryHostResult{HeadSHA: f.head, TreeSHA: f.tree, Bundle: &res}
			_, _, err := g.pushHostResult(ctx, f.item, f.worker, hosted, f.base, "", false)
			if tc.tamper && err == nil {
				t.Fatal("a tampered bundle was accepted")
			}
			if !tc.tamper && err != nil {
				t.Fatalf("push the host's result: %v", err)
			}
			if !body.closed {
				t.Fatal("the home did not close the result bundle's body")
			}
		})
	}
}
