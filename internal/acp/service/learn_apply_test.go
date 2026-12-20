package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/db"
	"marshal/internal/skilldraft"
	"marshal/internal/skills"
)

// applyTestSession builds a persisted session over a temporary working
// directory, trusted by default.
func applyTestSession(t *testing.T, id string) (*Session, *db.DB, string) {
	t.Helper()
	state, dbConn := newReflectState(t, id)
	state.SetTrusted(true)
	_, sess := New(Deps{State: state})
	return sess, dbConn, state.WorkingDir
}

// newLearnRecord builds a new-skill draft record for name under dir's
// project skill store.
func newLearnRecord(dir, name string) learnDraftRecord {
	md := learnSkillMarkdown(name)
	return learnDraftRecord{
		Kind:         "new",
		Type:         skills.TypeTroubleshooting,
		Purpose:      "Fix a broken build",
		Rationale:    "the turn showed the failure",
		Original:     md,
		Content:      md,
		Name:         name,
		Description:  "Fix a broken build",
		Format:       "markdown",
		TargetScope:  skills.SourceProject,
		TargetSource: name + ".md",
		TargetPath:   filepath.Join(dir, ".marshal", "skills", name+".md"),
	}
}

func saveLearnRecord(t *testing.T, dbConn *db.DB, sessionID, status string, rec learnDraftRecord) db.SkillDraftRow {
	t.Helper()
	body, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal record: %v", err)
	}
	row, err := dbConn.SaveSkillDraft(sessionID, status, string(body))
	if err != nil {
		t.Fatalf("SaveSkillDraft: %v", err)
	}
	return row
}

func relistLearnRecord(t *testing.T, dbConn *db.DB, sessionID string, id int64) (db.SkillDraftRow, learnDraftRecord) {
	t.Helper()
	rows, err := dbConn.ListSkillDrafts(sessionID)
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	for _, row := range rows {
		if row.ID != id {
			continue
		}
		var rec learnDraftRecord
		if err := json.Unmarshal([]byte(row.Body), &rec); err != nil {
			t.Fatalf("unmarshal stored record: %v", err)
		}
		return row, rec
	}
	t.Fatalf("draft %d not found in listing", id)
	return db.SkillDraftRow{}, learnDraftRecord{}
}

func TestApplyLearnDraftCreatesOneFileAndTheResolverSelectsIt(t *testing.T) {
	sess, dbConn, work := applyTestSession(t, "s1")
	dir := filepath.Join(work, ".marshal", "skills")
	rec := newLearnRecord(work, "fix-build")
	row := saveLearnRecord(t, dbConn, "s1", "pending", rec)

	got, err := sess.ApplyLearnDraft(context.Background(), acpwire.SkillDraftApplyParams{
		SessionID:  "s1",
		ID:         row.ID,
		Revision:   row.Revision,
		Content:    rec.Content,
		TargetPath: rec.TargetPath,
	})
	if err != nil {
		t.Fatalf("ApplyLearnDraft: %v", err)
	}
	if got.Status != "applied" || !got.CanRevert {
		t.Fatalf("applied draft = %+v, want applied with revert available", got)
	}
	path := filepath.Join(dir, "fix-build.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read applied skill: %v", err)
	}
	if string(raw) != rec.Content {
		t.Fatalf("written skill = %q, want the reviewed markdown", string(raw))
	}
	resolved, err := skills.Resolve(sess.stores(), nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	res, ok := resolved.ByName["fix-build"]
	if !ok {
		t.Fatalf("resolver found no fix-build after apply")
	}
	if res.Winner.Source != skills.SourceProject || res.Winner.SourceName != "fix-build.md" {
		t.Fatalf("winner = %s:%s, want the applied project copy", res.Winner.Source, res.Winner.SourceName)
	}
}

func TestApplyLearnDraftRefusesAndWritesNothing(t *testing.T) {
	type refusalCase struct {
		name  string
		setup func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams)
		check func(t *testing.T, work string, row db.SkillDraftRow)
	}
	cases := []refusalCase{
		{
			name: "untrusted project",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				sess.state.SetTrusted(false)
			},
		},
		{
			name: "stale revision",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				params.Revision = params.Revision + 1
			},
		},
		{
			name: "mismatched content",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				params.Content = rec.Content + "\nMore.\n"
			},
		},
		{
			name: "path escape",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				dir := filepath.Join(work, ".marshal", "skills")
				body := "+++\nname = \"fix-build\"\ndescription = \"Fix a broken build\"\n+++\n\nBody.\n"
				outside := filepath.Join(work, "outside.md")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(outside, []byte(body), 0o644); err != nil {
					t.Fatalf("write outside file: %v", err)
				}
				*rec = learnDraftRecord{
					Kind: "refinement", Type: skills.TypeTroubleshooting,
					Purpose: "Edit fix-build", Rationale: "the turn showed it",
					Original: body, Content: body, Name: "fix-build", Description: "Fix a broken build",
					Format: "markdown", TargetRef: "fix-build",
					TargetScope: skills.SourceProject, TargetSource: "fix-build.md",
					TargetPath: outside, TargetBody: body,
				}
				updated, err := dbConn.UpdateSkillDraft(rowIDOf(t, dbConn, "s1"), 1, "pending", mustJSON(t, *rec))
				if err != nil {
					t.Fatalf("rewrite record: %v", err)
				}
				params.Revision = updated.Revision
				params.Content = rec.Content
				params.TargetPath = rec.TargetPath
			},
		},
		{
			name: "built-in target",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				dir := filepath.Join(work, ".marshal", "skills")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				body := "+++\nname = \"fix-build\"\ndescription = \"a skill\"\ntype = \"workflow\"\n+++\n\nBody.\n"
				path := filepath.Join(dir, "fix-build.md")
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatalf("write target: %v", err)
				}
				*rec = learnDraftRecord{
					Kind: "refinement", Type: skills.TypeWorkflow,
					Purpose: "Edit fix-build", Rationale: "the turn showed it",
					Original: body, Content: body, Name: "fix-build", Description: "a skill",
					Format: "markdown", TargetRef: "fix-build",
					TargetScope: skills.SourceBuiltin, TargetSource: "fix-build.md",
					TargetPath: path, TargetBody: body,
				}
				updated, err := dbConn.UpdateSkillDraft(rowIDOf(t, dbConn, "s1"), 1, "pending", mustJSON(t, *rec))
				if err != nil {
					t.Fatalf("rewrite record: %v", err)
				}
				params.Revision = updated.Revision
				params.Content = rec.Content
				params.TargetPath = rec.TargetPath
			},
			check: func(t *testing.T, work string, row db.SkillDraftRow) {
				raw, err := os.ReadFile(filepath.Join(work, ".marshal", "skills", "fix-build.md"))
				if err != nil {
					t.Fatalf("target file was removed by a refused apply: %v", err)
				}
				if string(raw) != "+++\nname = \"fix-build\"\ndescription = \"a skill\"\ntype = \"workflow\"\n+++\n\nBody.\n" {
					t.Fatalf("target file changed by a refused apply: %q", string(raw))
				}
			},
		},
		{
			name: "changed target",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				dir := filepath.Join(work, ".marshal", "skills")
				oldBody := "+++\nname = \"fix-build\"\ndescription = \"Fix a broken build\"\n+++\n\nOld body.\n"
				newBody := "+++\nname = \"fix-build\"\ndescription = \"Fix a broken build\"\n+++\n\nNew body.\n"
				path := filepath.Join(dir, "fix-build.md")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(path, []byte(newBody), 0o644); err != nil {
					t.Fatalf("write changed target: %v", err)
				}
				*rec = learnDraftRecord{
					Kind: "refinement", Type: skills.TypeTroubleshooting,
					Purpose: "Edit fix-build", Rationale: "the turn showed it",
					Original: oldBody, Content: oldBody, Name: "fix-build", Description: "Fix a broken build",
					Format: "markdown", TargetRef: "fix-build",
					TargetScope: skills.SourceProject, TargetSource: "fix-build.md",
					TargetPath: path, TargetBody: oldBody,
				}
				updated, err := dbConn.UpdateSkillDraft(rowIDOf(t, dbConn, "s1"), 1, "pending", mustJSON(t, *rec))
				if err != nil {
					t.Fatalf("rewrite record: %v", err)
				}
				params.Revision = updated.Revision
				params.Content = rec.Content
				params.TargetPath = rec.TargetPath
			},
			check: func(t *testing.T, work string, row db.SkillDraftRow) {
				raw, err := os.ReadFile(filepath.Join(work, ".marshal", "skills", "fix-build.md"))
				if err != nil {
					t.Fatalf("changed target was removed by a refused apply: %v", err)
				}
				if !strings.Contains(string(raw), "New body.") {
					t.Fatalf("changed target was overwritten by a refused apply: %q", string(raw))
				}
			},
		},
		{
			name: "stale snapshot without acknowledgement",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				path := filepath.Join(work, "internal", "build.go")
				text := "package build\n"
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatalf("write cited file: %v", err)
				}
				rec.Files = []skilldraft.FileCitation{{
					Path: "internal/build.go", StartLine: 1, EndLine: 1,
					Text: text, Hash: sha256Hex(text),
				}}
				updated, err := dbConn.UpdateSkillDraft(rowIDOf(t, dbConn, "s1"), 1, "pending", mustJSON(t, *rec))
				if err != nil {
					t.Fatalf("rewrite record: %v", err)
				}
				params.Revision = updated.Revision
				if err := os.WriteFile(path, []byte("package build changed\n"), 0o644); err != nil {
					t.Fatalf("change cited file: %v", err)
				}
			},
			check: func(t *testing.T, work string, row db.SkillDraftRow) {
				if _, err := os.Stat(filepath.Join(work, ".marshal", "skills", "fix-build.md")); !os.IsNotExist(err) {
					t.Fatalf("skill was written despite a stale snapshot: %v", err)
				}
			},
		},
		{
			name: "every cited turn deleted",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				ref := strconv.FormatInt(addReflectTurn(t, sess.state, "q", "a"), 10)
				rec.Turns = []skilldraft.TurnCitation{{Ref: ref, User: "q", Answer: "a"}}
				updated, err := dbConn.UpdateSkillDraft(rowIDOf(t, dbConn, "s1"), 1, "pending", mustJSON(t, *rec))
				if err != nil {
					t.Fatalf("rewrite record: %v", err)
				}
				params.Revision = updated.Revision
				sess.state.ClearMessages()
			},
		},
		{
			name: "ambiguous target",
			setup: func(t *testing.T, sess *Session, dbConn *db.DB, work string, rec *learnDraftRecord, params *acpwire.SkillDraftApplyParams) {
				dir := filepath.Join(work, ".marshal", "skills")
				bundleDir := filepath.Join(dir, "fix-build")
				if err := os.MkdirAll(bundleDir, 0o755); err != nil {
					t.Fatalf("mkdir bundle: %v", err)
				}
				if err := os.WriteFile(filepath.Join(bundleDir, skills.BundleFileName), []byte(rec.Content), 0o644); err != nil {
					t.Fatalf("write bundle: %v", err)
				}
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sess, dbConn, work := applyTestSession(t, "s1")
			dir := filepath.Join(work, ".marshal", "skills")
			rec := newLearnRecord(work, "fix-build")
			row := saveLearnRecord(t, dbConn, "s1", "pending", rec)
			params := acpwire.SkillDraftApplyParams{
				SessionID:  "s1",
				ID:         row.ID,
				Revision:   row.Revision,
				Content:    rec.Content,
				TargetPath: rec.TargetPath,
			}
			c.setup(t, sess, dbConn, work, &rec, &params)

			if _, err := sess.ApplyLearnDraft(context.Background(), params); err == nil {
				t.Fatalf("%s: ApplyLearnDraft succeeded, want refusal", c.name)
			}
			// The draft is unchanged: still pending.
			stored, _ := relistLearnRecord(t, dbConn, "s1", row.ID)
			if stored.Status != "pending" {
				t.Fatalf("%s: draft is no longer pending after refusal: %+v", c.name, stored)
			}
			// Nothing new was written in the project store.
			if c.check != nil {
				c.check(t, work, row)
			} else if _, err := os.Stat(filepath.Join(dir, "fix-build.md")); !os.IsNotExist(err) {
				t.Fatalf("%s: a skill file was written by a refused apply: %v", c.name, err)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

func rowIDOf(t *testing.T, dbConn *db.DB, sessionID string) int64 {
	t.Helper()
	rows, err := dbConn.ListSkillDrafts(sessionID)
	if err != nil || len(rows) == 0 {
		t.Fatalf("ListSkillDrafts: %v rows=%d", err, len(rows))
	}
	return rows[len(rows)-1].ID
}

func TestEditLearnDraftPreservesTheOriginalProposal(t *testing.T) {
	sess, dbConn, work := applyTestSession(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, sess.state, "q", "a"), 10)
	rec := newLearnRecord(work, "fix-build")
	rec.Turns = []skilldraft.TurnCitation{{Ref: ref, User: "q", Answer: "a"}}
	rec.Files = []skilldraft.FileCitation{{Path: "internal/build.go", StartLine: 1, EndLine: 2, Text: "x\n", Hash: sha256Hex("x\n")}}
	row := saveLearnRecord(t, dbConn, "s1", "pending", rec)

	newContent := strings.Replace(rec.Content, "Body.", "Edited body.", 1)
	got, err := sess.EditLearnDraft(context.Background(), acpwire.SkillDraftEditParams{
		SessionID: "s1",
		ID:        row.ID,
		Revision:  row.Revision,
		Content:   newContent,
		Type:      skills.TypeChecklist,
	})
	if err != nil {
		t.Fatalf("EditLearnDraft: %v", err)
	}
	if got.Content != newContent {
		t.Errorf("Content = %q, want the edited markdown", got.Content)
	}
	if got.Type != skills.TypeChecklist || got.TypeLabel != "Checklist" {
		t.Errorf("Type = %q label %q, want checklist", got.Type, got.TypeLabel)
	}
	if got.Original != rec.Original {
		t.Errorf("Original changed: %q, want the original proposal %q", got.Original, rec.Original)
	}
	if got.Rationale != rec.Rationale || got.Purpose != rec.Purpose {
		t.Errorf("rationale or purpose changed: %+v", got)
	}
	if len(got.Turns) != 1 || got.Turns[0].Ref != ref {
		t.Errorf("turns = %+v, want the cited turn preserved", got.Turns)
	}
	if len(got.Files) != 1 || got.Files[0].Path != "internal/build.go" {
		t.Errorf("files = %+v, want the cited file preserved", got.Files)
	}
	if got.Revision != row.Revision+1 {
		t.Errorf("revision = %d, want %d", got.Revision, row.Revision+1)
	}

	// A stale revision is refused.
	if _, err := sess.EditLearnDraft(context.Background(), acpwire.SkillDraftEditParams{
		SessionID: "s1",
		ID:        row.ID,
		Revision:  row.Revision,
		Content:   newContent + "x",
	}); !errors.Is(err, db.ErrStaleRevision) {
		t.Fatalf("EditLearnDraft with a stale revision = %v, want ErrStaleRevision", err)
	}
}

func TestDismissLearnDraftLeavesAResolvedDraftUnchanged(t *testing.T) {
	sess, dbConn, work := applyTestSession(t, "s1")
	rec := newLearnRecord(work, "fix-build")
	row := saveLearnRecord(t, dbConn, "s1", "pending", rec)

	got, err := sess.DismissLearnDraft(context.Background(), acpwire.SkillDraftResolveParams{SessionID: "s1", ID: row.ID})
	if err != nil {
		t.Fatalf("DismissLearnDraft: %v", err)
	}
	if got.Status != "dismissed" {
		t.Fatalf("Status = %q, want dismissed", got.Status)
	}

	// Dismissing a resolved draft leaves it unchanged.
	again, err := sess.DismissLearnDraft(context.Background(), acpwire.SkillDraftResolveParams{SessionID: "s1", ID: row.ID})
	if err != nil {
		t.Fatalf("second DismissLearnDraft: %v", err)
	}
	if again.Status != "dismissed" || again.Revision != got.Revision {
		t.Fatalf("resolved draft changed: %+v, want dismissed at revision %d", again, got.Revision)
	}
}

func TestRevertLearnDraftRemovesTheAppliedFileAndRefusesAfterEdit(t *testing.T) {
	sess, dbConn, work := applyTestSession(t, "s1")
	dir := filepath.Join(work, ".marshal", "skills")
	rec := newLearnRecord(work, "fix-build")
	row := saveLearnRecord(t, dbConn, "s1", "pending", rec)

	if _, err := sess.ApplyLearnDraft(context.Background(), acpwire.SkillDraftApplyParams{
		SessionID: "s1", ID: row.ID, Revision: row.Revision,
		Content: rec.Content, TargetPath: rec.TargetPath,
	}); err != nil {
		t.Fatalf("ApplyLearnDraft: %v", err)
	}
	path := filepath.Join(dir, "fix-build.md")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("applied file missing: %v", err)
	}

	got, err := sess.RevertLearnDraft(context.Background(), acpwire.SkillDraftResolveParams{SessionID: "s1", ID: row.ID})
	if err != nil {
		t.Fatalf("RevertLearnDraft: %v", err)
	}
	if got.Status != "reverted" {
		t.Fatalf("Status = %q, want reverted", got.Status)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("applied file survived revert: %v", err)
	}

	// A fresh draft applied and then edited refuses to revert: the later
	// edit is preserved.
	second := newLearnRecord(work, "second-skill")
	secondRow := saveLearnRecord(t, dbConn, "s1", "pending", second)
	if _, err := sess.ApplyLearnDraft(context.Background(), acpwire.SkillDraftApplyParams{
		SessionID: "s1", ID: secondRow.ID, Revision: secondRow.Revision,
		Content: second.Content, TargetPath: second.TargetPath,
	}); err != nil {
		t.Fatalf("ApplyLearnDraft second: %v", err)
	}
	secondPath := filepath.Join(dir, "second-skill.md")
	if err := os.WriteFile(secondPath, []byte(second.Content+"\nA later edit.\n"), 0o644); err != nil {
		t.Fatalf("edit applied file: %v", err)
	}
	if _, err := sess.RevertLearnDraft(context.Background(), acpwire.SkillDraftResolveParams{SessionID: "s1", ID: secondRow.ID}); err == nil {
		t.Fatal("RevertLearnDraft after a later edit succeeded, want refusal")
	}
	raw, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatalf("reread applied file: %v", err)
	}
	if !strings.Contains(string(raw), "A later edit.") {
		t.Fatalf("later edit was lost by a refused revert: %q", string(raw))
	}
}
