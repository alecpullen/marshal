package agentsetup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func skillTestOptions(t *testing.T) Options {
	t.Helper()
	home := t.TempDir()
	return Options{
		Agent:     ClaudeCode,
		Home:      home,
		ClaudeDir: filepath.Join(home, ".claude"),
	}
}

func skillTestFiles() map[string][]byte {
	return map[string][]byte{
		"SKILL.md": []byte("# skill v1\n"),
		"plan.md":  []byte("# plan v1\n"),
	}
}

func TestSkillInstallsAndUpdates(t *testing.T) {
	o := skillTestOptions(t)
	dir := skillDir(o)
	files := skillTestFiles()

	steps, notes, err := planSkill(o, dir, files)
	if err != nil {
		t.Fatalf("planSkill: %v", err)
	}
	if len(steps) != 1 || len(notes) != 0 {
		t.Fatalf("plan answered %d steps and %d notes, want 1 step", len(steps), len(notes))
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply: %v", err)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(got) != string(want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, skillStateName)); err != nil {
		t.Errorf("state file missing: %v", err)
	}

	steps, notes, err = planSkill(o, dir, files)
	if err != nil {
		t.Fatalf("second planSkill: %v", err)
	}
	if len(steps) != 0 || len(notes) != 0 {
		t.Fatalf("second plan answered %d steps and %d notes, want none", len(steps), len(notes))
	}

	updated := skillTestFiles()
	updated["SKILL.md"] = []byte("# skill v2\n")
	steps, notes, err = planSkill(o, dir, updated)
	if err != nil {
		t.Fatalf("update planSkill: %v", err)
	}
	if len(steps) != 1 || len(notes) != 0 {
		t.Fatalf("update plan answered %d steps and %d notes, want 1 step", len(steps), len(notes))
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply update: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if string(got) != "# skill v2\n" {
		t.Errorf("SKILL.md = %q, want the updated text", got)
	}
	steps, _, err = planSkill(o, dir, updated)
	if err != nil {
		t.Fatalf("plan after update: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("plan after update answered %d steps, want none", len(steps))
	}
}

func TestEditedSkillIsKept(t *testing.T) {
	o := skillTestOptions(t)
	dir := skillDir(o)
	files := skillTestFiles()
	steps, _, err := planSkill(o, dir, files)
	if err != nil {
		t.Fatalf("planSkill: %v", err)
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply: %v", err)
	}
	editedPath := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(editedPath, []byte("# my edits\n"), 0o644); err != nil {
		t.Fatalf("edit skill: %v", err)
	}

	steps, notes, err := planSkill(o, dir, files)
	if err != nil {
		t.Fatalf("planSkill after edit: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("plan answered %d steps, want 0 when a file was edited", len(steps))
	}
	if len(notes) == 0 {
		t.Fatal("plan answered no note, want one naming the edited file and --force")
	}
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "SKILL.md") || !strings.Contains(joined, "--force") {
		t.Errorf("note %q does not name the file and --force", joined)
	}
	got, err := os.ReadFile(editedPath)
	if err != nil {
		t.Fatalf("read edited file: %v", err)
	}
	if string(got) != "# my edits\n" {
		t.Errorf("edited file = %q, want it left as it was", got)
	}
}

func TestForceReplacesEditedSkill(t *testing.T) {
	o := skillTestOptions(t)
	dir := skillDir(o)
	files := skillTestFiles()
	steps, _, err := planSkill(o, dir, files)
	if err != nil {
		t.Fatalf("planSkill: %v", err)
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply: %v", err)
	}
	editedPath := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(editedPath, []byte("# my edits\n"), 0o644); err != nil {
		t.Fatalf("edit skill: %v", err)
	}

	o.Force = true
	steps, notes, err := planSkill(o, dir, files)
	if err != nil {
		t.Fatalf("planSkill with force: %v", err)
	}
	if len(notes) != 0 {
		t.Errorf("plan with force answered notes %v, want none", notes)
	}
	if len(steps) != 1 {
		t.Fatalf("plan with force answered %d steps, want 1", len(steps))
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply force: %v", err)
	}
	got, err := os.ReadFile(editedPath)
	if err != nil {
		t.Fatalf("read replaced file: %v", err)
	}
	if string(got) != "# skill v1\n" {
		t.Errorf("SKILL.md = %q, want the packaged text", got)
	}
}

func TestExtraFilesAreKept(t *testing.T) {
	o := skillTestOptions(t)
	dir := skillDir(o)
	files := skillTestFiles()
	steps, _, err := planSkill(o, dir, files)
	if err != nil {
		t.Fatalf("planSkill: %v", err)
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply: %v", err)
	}
	extraPath := filepath.Join(dir, "extra.md")
	if err := os.WriteFile(extraPath, []byte("mine\n"), 0o644); err != nil {
		t.Fatalf("write extra: %v", err)
	}

	updated := skillTestFiles()
	updated["SKILL.md"] = []byte("# skill v2\n")
	steps, _, err = planSkill(o, dir, updated)
	if err != nil {
		t.Fatalf("planSkill update: %v", err)
	}
	if len(steps) != 1 {
		t.Fatalf("plan answered %d steps, want 1", len(steps))
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply update: %v", err)
	}
	got, err := os.ReadFile(extraPath)
	if err != nil {
		t.Fatalf("extra file was removed: %v", err)
	}
	if string(got) != "mine\n" {
		t.Errorf("extra file = %q, want it kept", got)
	}
}
