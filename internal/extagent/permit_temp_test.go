package extagent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/tools/policy"
)

// tempFixture is an Act session, without Auto, whose agent has a temporary
// directory of its own beside another worker's, and a home directory.
func tempFixture(t *testing.T) (f *permitFixture, own, other, home string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("TMPDIR is a Unix variable")
	}
	base := t.TempDir()
	own, other, home = filepath.Join(base, "own"), filepath.Join(base, "other"), filepath.Join(base, "home")
	for _, dir := range []string{own, other, home} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f = newPermitFixture(t, config.Default())
	t.Setenv("TMPDIR", own)
	f.state.SetHomeDir(home)
	return f, own, other, home
}

func (f *permitFixture) runs(command string) policy.Decision {
	return f.p.decide(context.Background(), toolCall{ID: "c", Kind: "execute", Command: command}).decision
}

func (f *permitFixture) edits(kind, path string) policy.Decision {
	return f.p.decide(context.Background(), toolCall{ID: "c", Kind: kind, Paths: []string{path}}).decision
}

func TestAnAgentWorksInItsOwnTemporaryFolderByName(t *testing.T) {
	f, own, _, _ := tempFixture(t)
	for _, command := range []string{
		`git worktree add --detach "$TMPDIR/base" HEAD`,
		`git worktree remove --force "$TMPDIR/base"`,
		`rm -rf "$TMPDIR/base"`,
		`rm -rf ${TMPDIR}/base`,
		`rm -rf "${TMPDIR:-/tmp}/base"`,
		`python3 -m venv "$TMPDIR/venv" && "$TMPDIR/venv/bin/pip" install -r requirements.txt`,
		`rm -rf ` + own + `/base`,
	} {
		if got := f.runs(command); got != policy.DecisionAllow {
			t.Errorf("%s = %q, want allow", command, got)
		}
	}
}

func TestWorkOutsideTheAgentsTemporaryFolderStillAsks(t *testing.T) {
	f, _, other, home := tempFixture(t)
	for _, command := range []string{
		`rm -rf ` + other + `/base`,
		`rm -rf "$TMPDIR/../other/base"`,
		`rm -rf "$TMPDIR"`,
		`TMPDIR=` + other + `; rm -rf "$TMPDIR/base"`,
		`export TMPDIR=` + home + `; rm -rf "$TMPDIR/base"`,
		`rm -rf "$OTHERDIR/base"`,
		`read TMPDIR < where.txt; rm -rf "$TMPDIR/base"`,
		`unset TMPDIR; rm -rf "$TMPDIR/base"`,
		`printf -v TMPDIR %s ` + home + `; rm -rf "$TMPDIR/base"`,
		`for TMPDIR in ` + home + `; do rm -rf "$TMPDIR/base"; done`,
		`TMPDIR=` + home + ` bash -c 'rm -rf "$TMPDIR/base"'`,
		`env TMPDIR=` + home + ` bash -c 'rm -rf "$TMPDIR/base"'`,
		`bash -c 'TMPDIR=` + home + `; rm -rf "$TMPDIR/base"'`,
		`rm -rf "${TMPDIR%/*}/other/base"`,
		`rm -rf "${TMPDIR/own/other}/base"`,
	} {
		if got := f.runs(command); got != policy.DecisionConfirm {
			t.Errorf("%s = %q, want confirm", command, got)
		}
	}
}

func TestAnAgentEditsFilesInItsOwnTemporaryFolder(t *testing.T) {
	f, own, other, home := tempFixture(t)
	if err := os.Symlink(home, filepath.Join(own, "link")); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"edit", "delete", "move"} {
		if got := f.edits(kind, filepath.Join(own, "notes.md")); got != policy.DecisionAllow {
			t.Errorf("%s in its own folder = %q, want allow", kind, got)
		}
		for _, path := range []string{
			filepath.Join(other, "notes.md"),
			filepath.Join(home, ".ssh", "config"),
			filepath.Join(own, "link", ".bashrc"),
			filepath.Join(own, "..", "other", "notes.md"),
		} {
			if got := f.edits(kind, path); got != policy.DecisionConfirm {
				t.Errorf("%s of %s = %q, want confirm", kind, path, got)
			}
		}
	}
}

func TestAnAgentWithoutAKnownHomeHasNoTemporaryFolderForEdits(t *testing.T) {
	f, own, _, _ := tempFixture(t)
	f.state.SetHomeDir("")
	if got := f.edits("edit", filepath.Join(own, "notes.md")); got != policy.DecisionConfirm {
		t.Errorf("edit = %q, want confirm", got)
	}
}
