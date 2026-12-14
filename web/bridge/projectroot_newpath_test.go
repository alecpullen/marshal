package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlinkedBase returns a directory and a symlink to it, plus the real path of
// the directory, so a test can put a trusted base behind a symlink without
// depending on the host's own layout (macOS /tmp is /private/tmp, TMPDIR is
// usually under the symlinked /var, and a home directory may be a symlink
// too). The link is made in a second temporary directory so it is not itself
// inside the base.
func symlinkedBase(t *testing.T) (link, real string) {
	t.Helper()
	real = t.TempDir()
	link = filepath.Join(t.TempDir(), "base")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("cannot create a symlink on this filesystem: %v", err)
	}
	return link, real
}

// A project root that does not exist yet — the folder a blank project or a
// clone is about to create — is accepted when the trusted base it sits under is
// reached through a symlink. Resolution walks up to the nearest existing
// ancestor rather than comparing an unresolved path against a resolved base.
func TestValidateProjectRootAcceptsANewPathUnderASymlinkedBase(t *testing.T) {
	link, _ := symlinkedBase(t)
	t.Setenv("TMPDIR", link)

	root := filepath.Join(link, "not-made-yet")
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("fixture root %q should not exist yet: %v", root, err)
	}
	if err := ValidateProjectRoot(root); err != nil {
		t.Fatalf("ValidateProjectRoot(%q) = %v, want it trusted under the symlinked base %q", root, err, link)
	}

	// A path several components deep, none of which exists yet, resolves the
	// same way.
	deep := filepath.Join(link, "a", "b", "c")
	if err := ValidateProjectRoot(deep); err != nil {
		t.Fatalf("ValidateProjectRoot(%q) = %v, want it trusted under the symlinked base %q", deep, err, link)
	}
}

// A new path that climbs out of the base with ".." is still refused: the
// remainder is cleaned before it is rejoined, so the traversal is the
// traversal it lexically is and the allowlist decides there.
func TestValidateProjectRootRefusesANewPathThatEscapesWithDotDot(t *testing.T) {
	link, _ := symlinkedBase(t)
	t.Setenv("TMPDIR", link)

	root := filepath.Join(link, "missing", "..", "..", "elsewhere")
	err := ValidateProjectRoot(root)
	if err == nil {
		t.Fatalf("ValidateProjectRoot(%q) = nil, want it refused as outside the base", root)
	}
	if !strings.Contains(err.Error(), "trusted-roots allow-list") {
		t.Errorf("refusal = %q, want it to name the trusted-roots allow-list", err)
	}
}

// A new path reached through a symlink that points outside every trusted base
// is refused: the nearest existing ancestor resolves to the outside directory,
// and the components below it do not bring it back in.
func TestValidateProjectRootRefusesANewPathUnderASymlinkToOutside(t *testing.T) {
	link, _ := symlinkedBase(t)
	// The outside directory is made before TMPDIR is pointed at the base:
	// t.TempDir() honours TMPDIR, so making it afterwards would put it inside
	// the very base it is supposed to be outside of.
	outside := t.TempDir()
	t.Setenv("TMPDIR", link)

	if err := os.Symlink(outside, filepath.Join(link, "escape")); err != nil {
		t.Fatalf("create the escaping symlink: %v", err)
	}

	root := filepath.Join(link, "escape", "not-made-yet")
	if err := ValidateProjectRoot(root); err == nil {
		t.Fatalf("ValidateProjectRoot(%q) = nil, want it refused: %q resolves outside every base", root, outside)
	}
}

// The base itself and an existing path under it keep working through a
// symlink: the fix adds a resolution for paths that do not exist, and leaves
// the existing case as it was.
func TestValidateProjectRootAcceptsAnExistingPathUnderASymlinkedBase(t *testing.T) {
	link, real := symlinkedBase(t)
	t.Setenv("TMPDIR", link)

	existing := filepath.Join(real, "already-there")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateProjectRoot(filepath.Join(link, "already-there")); err != nil {
		t.Fatalf("ValidateProjectRoot over the symlink = %v, want it trusted", err)
	}
	if err := ValidateProjectRoot(link); err != nil {
		t.Fatalf("ValidateProjectRoot(the base itself) = %v, want it trusted", err)
	}
}
