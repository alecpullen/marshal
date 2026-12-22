package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/skills"
)

// writeTypedSkill writes a flat skill file with the given type ("" leaves the
// type out, as a skill without one).
func writeTypedSkill(t *testing.T, dir, file, name, typ string) string {
	t.Helper()
	body := "+++\nname = \"" + name + "\"\ndescription = \"a skill\"\n"
	if typ != "" {
		body += "type = \"" + typ + "\"\n"
	}
	body += "+++\n\n# " + name + "\n\nBody.\n"
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write skill %s: %v", path, err)
	}
	return path
}

func TestSetAndUndoSkillTypeOnAProjectCopy(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	_, project := skillStores(t, home, work)
	path := writeTypedSkill(t, project, "proj.md", "proj", skills.TypeWorkflow)

	sess, state := newSkillSession(t, home, work, Deps{})
	state.SetTrusted(true)
	if _, err := sess.Skills(context.Background()); err != nil {
		t.Fatalf("Skills: %v", err)
	}

	res, err := sess.SetSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "project", Source: "proj.md", Type: skills.TypeChecklist,
	})
	if err != nil {
		t.Fatalf("SetSkillType: %v", err)
	}
	if res.Type != skills.TypeChecklist || res.TypeLabel != "Checklist" || !res.CanUndo {
		t.Fatalf("SetSkillType result = %+v, want checklist with undo", res)
	}
	if got := parseSkill(t, path).Type; got != skills.TypeChecklist {
		t.Fatalf("file type = %q, want checklist", got)
	}

	res, err = sess.UndoSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "project", Source: "proj.md",
	})
	if err != nil {
		t.Fatalf("UndoSkillType: %v", err)
	}
	if res.Type != skills.TypeWorkflow || res.TypeLabel != "Workflow" {
		t.Fatalf("UndoSkillType result = %+v, want workflow", res)
	}
	if got := parseSkill(t, path).Type; got != skills.TypeWorkflow {
		t.Fatalf("file type after undo = %q, want workflow", got)
	}
}

func TestSetAndUndoSkillTypeOnAGlobalCopy(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	global, _ := skillStores(t, home, work)
	path := writeTypedSkill(t, global, "glob.md", "glob", "")

	sess, _ := newSkillSession(t, home, work, Deps{})
	if _, err := sess.Skills(context.Background()); err != nil {
		t.Fatalf("Skills: %v", err)
	}

	if _, err := sess.SetSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "global", Source: "glob.md", Type: skills.TypeTemplate,
	}); err != nil {
		t.Fatalf("SetSkillType global: %v", err)
	}
	if got := parseSkill(t, path).Type; got != skills.TypeTemplate {
		t.Fatalf("global file type = %q, want template", got)
	}

	res, err := sess.UndoSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "global", Source: "glob.md",
	})
	if err != nil {
		t.Fatalf("UndoSkillType global: %v", err)
	}
	if res.Type != "" || res.TypeLabel != "Uncategorized" {
		t.Fatalf("UndoSkillType result = %+v, want uncategorized", res)
	}
	if got := parseSkill(t, path).Type; got != "" {
		t.Fatalf("global file type after undo = %q, want empty", got)
	}
}

func TestSetSkillTypeRefusesReadOnlyCopies(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	skillStores(t, home, work)
	shared := sharedSkillStore(t, home)
	sharedPath := writeTypedSkill(t, shared, "shared.md", "shared", skills.TypeWorkflow)
	before, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatalf("read shared: %v", err)
	}

	sess, _ := newSkillSession(t, home, work, Deps{})
	if _, err := sess.Skills(context.Background()); err != nil {
		t.Fatalf("Skills: %v", err)
	}

	if _, err := sess.SetSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "shared", Source: "shared.md", Type: skills.TypeChecklist,
	}); err == nil {
		t.Fatal("SetSkillType on a shared copy succeeded, want refusal")
	}
	if _, err := sess.SetSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "builtin", Source: "brainstorming", Type: skills.TypeChecklist,
	}); err == nil {
		t.Fatal("SetSkillType on a built-in copy succeeded, want refusal")
	}
	after, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatalf("reread shared: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("shared copy was modified by a refused type edit")
	}
}

func TestSetSkillTypeRefusesAnUntrustedProject(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	_, project := skillStores(t, home, work)
	path := writeTypedSkill(t, project, "proj.md", "proj", skills.TypeWorkflow)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read project: %v", err)
	}

	sess, state := newSkillSession(t, home, work, Deps{})
	state.SetTrusted(false)
	if _, err := sess.Skills(context.Background()); err != nil {
		t.Fatalf("Skills: %v", err)
	}

	if _, err := sess.SetSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "project", Source: "proj.md", Type: skills.TypeChecklist,
	}); err == nil {
		t.Fatal("SetSkillType on an untrusted project succeeded, want refusal")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reread project: %v", err)
	}
	if string(after) != string(before) {
		t.Fatal("an untrusted project's skill file was written")
	}
}

func TestUndoSkillTypeRefusesAfterASecondTypeChange(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	global, _ := skillStores(t, home, work)
	path := writeTypedSkill(t, global, "glob.md", "glob", skills.TypeWorkflow)

	sess, _ := newSkillSession(t, home, work, Deps{})
	if _, err := sess.Skills(context.Background()); err != nil {
		t.Fatalf("Skills: %v", err)
	}
	if _, err := sess.SetSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "global", Source: "glob.md", Type: skills.TypeChecklist,
	}); err != nil {
		t.Fatalf("SetSkillType: %v", err)
	}

	// Someone changes the type directly on disk; the undo record no longer
	// matches and undo must refuse without touching the file.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	changed, err := skills.SetType(string(raw), skills.TypeTemplate)
	if err != nil {
		t.Fatalf("SetType on disk: %v", err)
	}
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if _, err := sess.UndoSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "global", Source: "glob.md",
	}); err == nil {
		t.Fatal("UndoSkillType after a second type change succeeded, want refusal")
	}
	if got := parseSkill(t, path).Type; got != skills.TypeTemplate {
		t.Fatalf("file type after refused undo = %q, want template", got)
	}
}

func TestUndoSkillTypePreservesABodyEdit(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	global, _ := skillStores(t, home, work)
	path := writeTypedSkill(t, global, "glob.md", "glob", skills.TypeWorkflow)

	sess, _ := newSkillSession(t, home, work, Deps{})
	if _, err := sess.Skills(context.Background()); err != nil {
		t.Fatalf("Skills: %v", err)
	}
	if _, err := sess.SetSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "global", Source: "glob.md", Type: skills.TypeChecklist,
	}); err != nil {
		t.Fatalf("SetSkillType: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := os.WriteFile(path, append(raw, []byte("\nAdded by the person.\n")...), 0o644); err != nil {
		t.Fatalf("edit body: %v", err)
	}

	if _, err := sess.UndoSkillType(context.Background(), acpwire.SkillTypeParams{
		Scope: "global", Source: "glob.md",
	}); err != nil {
		t.Fatalf("UndoSkillType: %v", err)
	}
	sk := parseSkill(t, path)
	if sk.Type != skills.TypeWorkflow {
		t.Fatalf("file type after undo = %q, want workflow", sk.Type)
	}
	if !strings.Contains(sk.Body, "Added by the person.") {
		t.Fatalf("body edit was lost on undo: %q", sk.Body)
	}
}
