package sddplans

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDraftPathLongGoalDoesNotLoop(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".marshal/plans"), 0o755); err != nil {
		t.Fatal(err)
	}

	// A goal far longer than a file name can hold. The old loop probed with
	// os.Stat, treated ENAMETOOLONG as "free", appended -2, and spun forever.
	goal := strings.Repeat("a very long goal sentence ", 400)
	path, err := DraftPath(root, ".marshal/plans", goal, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("DraftPath: %v", err)
	}
	name := filepath.Base(path)
	if len(name) > 255 {
		t.Fatalf("draft file name is %d bytes, past the usual filesystem limit", len(name))
	}
	if !strings.HasSuffix(name, ".md") {
		t.Fatalf("draft path %q does not end in .md", name)
	}
	slug := strings.TrimSuffix(strings.TrimPrefix(name, "2026-12-12-"), ".md")
	if len(slug) > maxSlugRunes {
		t.Fatalf("slug is %d runes, want at most %d", len(slug), maxSlugRunes)
	}
	if strings.HasSuffix(slug, "-") {
		t.Fatalf("slug %q ends with a dangling hyphen", slug)
	}
}

func TestScaffoldRejectsEscapingPlansDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	// Point the plans directory at a symlink resolving outside the repo.
	if err := os.Symlink(outside, filepath.Join(root, "plans")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, _, err := Scaffold(root, "plans"); err == nil {
		t.Fatal("Scaffold wrote through a plans dir that escapes the repository")
	}
	if entries, err := os.ReadDir(outside); err == nil && len(entries) != 0 {
		t.Fatalf("Scaffold left %d entries outside the repository", len(entries))
	}
}

func TestScaffoldRejectsParentTraversalPlansDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	rel, err := filepath.Rel(root, outside)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rel, "..") {
		t.Skipf("temp dirs are not siblings: %q", rel)
	}
	if _, _, err := Scaffold(root, rel); err == nil {
		t.Fatal("Scaffold accepted a plans dir outside the repository")
	}
}

func TestDiscoverSkipsSymlinkedPlan(t *testing.T) {
	root := t.TempDir()
	plans := filepath.Join(root, ".marshal/plans")
	writePlan(t, plans, "real.md", twoTaskPlan)

	outside := t.TempDir()
	writePlan(t, outside, "outside.md", twoTaskPlan)
	if err := os.Symlink(filepath.Join(outside, "outside.md"), filepath.Join(plans, "linked.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	got := Discover(root, ".marshal/plans")
	var names []string
	for _, c := range got {
		names = append(names, filepath.Base(c.Path))
	}
	if len(got) != 1 || filepath.Base(got[0].Path) != "real.md" {
		t.Fatalf("Discover = %v, want only real.md", names)
	}
}
