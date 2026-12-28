package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/interaction"
	"marshal/internal/trust"
)

func hookTestChild(t *testing.T, owner *State, dir string, ceiling interaction.Ceiling) *State {
	t.Helper()
	return New(config.Default(), dir, time.Unix(100, 0), Persistence{}, WithInteractionOwner(owner, ceiling))
}

func TestHookSessionSharing(t *testing.T) {
	root := New(config.Default(), t.TempDir(), time.Unix(100, 0), Persistence{})
	root.SetTrusted(true)

	// Lazily allocated once.
	first := root.HookSession()
	if first == nil {
		t.Fatal("HookSession returned nil")
	}
	if again := root.HookSession(); again != first {
		t.Fatal("HookSession allocated a second session")
	}

	key := trust.HookKey{Root: trust.Canonicalize(root.WorkingDir), Source: "project", ID: "fmt"}
	review := trust.HookReview{Fingerprint: "fp", Approved: true}

	// Siblings share grants through the parent.
	childA := hookTestChild(t, root, root.WorkingDir, interaction.Ceiling{Act: true})
	childB := hookTestChild(t, root, root.WorkingDir, interaction.Ceiling{Act: true})
	childA.ShareHookSession(root)
	childB.ShareHookSession(root)
	if childA.HookSession() != first || childB.HookSession() != first {
		t.Fatal("children do not share the parent's hook session")
	}
	if err := childA.HookSession().Decide(map[trust.HookKey]trust.HookReview{key: review}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got, ok := childB.HookSession().Lookup(key); !ok || got.Fingerprint != "fp" {
		t.Fatalf("sibling does not see the grant: %+v, %v", got, ok)
	}
	if got, ok := root.HookSession().Lookup(key); !ok || got.Fingerprint != "fp" {
		t.Fatalf("parent does not see the grant: %+v, %v", got, ok)
	}

	// A different session (another lineage or another project) stays independent.
	otherRoot := New(config.Default(), t.TempDir(), time.Unix(100, 0), Persistence{})
	otherChild := hookTestChild(t, otherRoot, otherRoot.WorkingDir, interaction.Ceiling{Act: true})
	otherChild.ShareHookSession(root)
	if _, ok := otherChild.HookSession().Lookup(key); ok {
		t.Fatal("independent session shared another lineage's grant")
	}
	sameOwnerOtherProject := hookTestChild(t, root, t.TempDir(), interaction.Ceiling{Act: true})
	sameOwnerOtherProject.ShareHookSession(root)
	if sameOwnerOtherProject.HookSession() == root.HookSession() {
		t.Fatal("a child in another project shared the root's session decisions")
	}
	if _, ok := sameOwnerOtherProject.HookSession().Lookup(key); ok {
		t.Fatal("a child in another project saw the root's decisions")
	}

	// Disposing a child never closes the parent's grants; even a child trust
	// toggle leaves the parent's grants intact.
	childA.SetTrusted(false)
	if _, ok := root.HookSession().Lookup(key); !ok {
		t.Fatal("child disposal closed the parent's grants")
	}
	childA = nil
	_ = childA

	// Parent revocation closes shared grants and detaches the children.
	oldShared := childB.HookSession()
	root.SetTrusted(false)
	if _, ok := root.HookSession().Lookup(key); ok {
		t.Fatal("revoked parent still reports a grant")
	}
	if _, ok := oldShared.Lookup(key); ok {
		t.Fatal("revoked shared session still reports a grant")
	}
	if _, ok := childB.HookSession().Lookup(key); ok {
		t.Fatal("child still reports a grant after parent revocation")
	}
	if err := oldShared.Decide(map[trust.HookKey]trust.HookReview{key: review}); !errors.Is(err, trust.ErrHookSessionClosed) {
		t.Fatalf("closed shared session still accepts decisions: %v", err)
	}
	// The revocation detached the child pointer: it now allocates its own
	// session rather than reusing the closed one.
	fresh := root.HookSession()
	if fresh == first {
		t.Fatal("parent did not detach the closed hook session")
	}
	childB.ShareHookSession(root)
	if childB.HookSession() != fresh {
		t.Fatal("child did not re-share the parent's fresh session")
	}
}

func TestHookSessionSharedThroughOwner(t *testing.T) {
	root := New(config.Default(), t.TempDir(), time.Unix(100, 0), Persistence{})
	root.SetTrusted(true)
	key := trust.HookKey{Root: trust.Canonicalize(root.WorkingDir), Source: "project", ID: "fmt"}
	review := trust.HookReview{Fingerprint: "fp", Approved: true}

	// Sharing allocates the session on the lineage owner, not on the parent
	// child it was requested from.
	child := hookTestChild(t, root, root.WorkingDir, interaction.Ceiling{Act: true})
	child.ShareHookSession(root)
	if got := child.HookSession(); got != root.HookSession() {
		t.Fatal("shared child does not resolve the owner's session")
	}
	if err := child.HookSession().Decide(map[trust.HookKey]trust.HookReview{key: review}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got, ok := root.HookSession().Lookup(key); !ok || got.Fingerprint != "fp" {
		t.Fatalf("owner does not see the child's grant: %+v, %v", got, ok)
	}

	// A grandchild sharing with a shared child resolves the same owner
	// session rather than allocating a fresh one on the child.
	grandchild := hookTestChild(t, root, root.WorkingDir, interaction.Ceiling{Act: true})
	grandchild.ShareHookSession(child)
	if got := grandchild.HookSession(); got != root.HookSession() {
		t.Fatal("grandchild did not resolve the owner's session")
	}
	if got, ok := grandchild.HookSession().Lookup(key); !ok || got.Fingerprint != "fp" {
		t.Fatalf("grandchild does not see the shared grant: %+v, %v", got, ok)
	}

	// Revoking trust closes the owner's session even though only children
	// ever called HookSession before the revocation.
	shared := root.HookSession()
	root.SetTrusted(false)
	if _, ok := shared.Lookup(key); ok {
		t.Fatal("revoked shared session still reports a grant")
	}
	if err := shared.Decide(map[trust.HookKey]trust.HookReview{key: review}); !errors.Is(err, trust.ErrHookSessionClosed) {
		t.Fatalf("closed shared session still accepts decisions: %v", err)
	}
	fresh := root.HookSession()
	if fresh == shared {
		t.Fatal("owner did not detach the closed hook session")
	}
	if child.HookSession() != fresh || grandchild.HookSession() != fresh {
		t.Fatal("children did not resolve the owner's fresh session after revocation")
	}
	if _, ok := child.HookSession().Lookup(key); ok {
		t.Fatal("child still sees a revoked grant")
	}
}

func TestHookSessionSharingCanonicalRoot(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "project")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	root := New(config.Default(), realDir, time.Unix(100, 0), Persistence{})
	child := hookTestChild(t, root, linkDir, interaction.Ceiling{Act: true})
	child.ShareHookSession(root)
	if child.HookSession() != root.HookSession() {
		t.Fatal("symlinked project child did not share the canonical root's session")
	}
}
