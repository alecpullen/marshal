package native

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/skilldraft"
)

// writeSkillTestFile writes content into root/rel, creating the parent
// directories.
func writeSkillTestFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create dir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	return path
}

func TestSkillLearnerSearchMatchesAndSkipsIgnored(t *testing.T) {
	root := t.TempDir()
	writeSkillTestFile(t, root, "internal/build.go", "package build\nfunc Build() { // needle\n}\n")
	writeSkillTestFile(t, root, ".gitignore", "ignored.txt\n")
	writeSkillTestFile(t, root, "ignored.txt", "needle in an ignored file\n")
	writeSkillTestFile(t, root, "other.go", "package other\n")

	learner, err := NewSkillLearner(Options{WorkspaceRoot: root})
	if err != nil {
		t.Fatalf("NewSkillLearner: %v", err)
	}
	matches, err := learner.Search("needle", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches = %+v, want one match in internal/build.go", matches)
	}
	if matches[0].Path != "internal/build.go" || matches[0].Line != 2 {
		t.Errorf("match = %+v, want internal/build.go:2", matches[0])
	}
	if !strings.Contains(matches[0].Text, "needle") {
		t.Errorf("match text = %q, want the matching line", matches[0].Text)
	}
}

func TestSkillLearnerReadReturnsOnlyTheRequestedRange(t *testing.T) {
	root := t.TempDir()
	writeSkillTestFile(t, root, "notes.txt", "one\ntwo\nthree\nfour\n")

	learner, err := NewSkillLearner(Options{WorkspaceRoot: root})
	if err != nil {
		t.Fatalf("NewSkillLearner: %v", err)
	}
	excerpt, err := learner.ReadFile("notes.txt", 2, 3)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if excerpt.StartLine != 2 || excerpt.EndLine != 3 {
		t.Fatalf("range = %d-%d, want 2-3", excerpt.StartLine, excerpt.EndLine)
	}
	if excerpt.Text != "two\nthree\n" {
		t.Fatalf("Text = %q, want only lines 2-3", excerpt.Text)
	}
}

func TestSkillLearnerRefusesAPathOutsideTheWorkspace(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeSkillTestFile(t, outside, "secret.txt", "not in the workspace\n")

	learner, err := NewSkillLearner(Options{WorkspaceRoot: root})
	if err != nil {
		t.Fatalf("NewSkillLearner: %v", err)
	}
	if _, err := learner.ReadFile(filepath.Join(outside, "secret.txt"), 0, 0); err == nil {
		t.Fatal("ReadFile outside the workspace root succeeded, want refusal")
	}
}

func TestSkillLearnerGatherStopsAtTheCaps(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < skilldraft.MaxFiles+2; i++ {
		writeSkillTestFile(t, root, filepath.Join("docs", "file"+string(rune('a'+i))+".md"), "the learned needle line\n")
	}
	learner, err := NewSkillLearner(Options{WorkspaceRoot: root})
	if err != nil {
		t.Fatalf("NewSkillLearner: %v", err)
	}
	res := skilldraft.Gather(learner, []string{"needle", "second", "third", "fourth"})
	if len(res.Files) != skilldraft.MaxFiles {
		t.Fatalf("len(Files) = %d, want %d (the file cap)", len(res.Files), skilldraft.MaxFiles)
	}
	if res.Searches > skilldraft.MaxSearches {
		t.Fatalf("Searches = %d, want at most %d", res.Searches, skilldraft.MaxSearches)
	}

	// No match anywhere: Gather still stops at the search cap.
	empty := t.TempDir()
	writeSkillTestFile(t, empty, "quiet.txt", "nothing here\n")
	quiet, err := NewSkillLearner(Options{WorkspaceRoot: empty})
	if err != nil {
		t.Fatalf("NewSkillLearner: %v", err)
	}
	res = skilldraft.Gather(quiet, []string{"missing1", "missing2", "missing3", "missing4"})
	if res.Searches != skilldraft.MaxSearches {
		t.Fatalf("Searches = %d, want %d (the search cap)", res.Searches, skilldraft.MaxSearches)
	}
}
