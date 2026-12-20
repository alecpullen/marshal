package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/llm/schema"
	"marshal/internal/skills"
)

// skillWireState builds a persisted session state over a temporary working
// directory, trusted, with one completed turn for /learn to read.
func skillWireState(t *testing.T) (*session.State, *db.DB, string) {
	t.Helper()
	work := t.TempDir()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.CreateSession(browserSession, projectID, "learn", time.Unix(100, 0)); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	state := session.New(config.Default(), work, time.Unix(100, 0),
		session.Persistence{DB: database, SessionID: browserSession})
	state.SetTrusted(true)
	state.SetActiveRoute(session.RouteInfo{Provider: "test", Model: "reflection-model"})
	state.AddMessage(session.RoleUser, "fix internal/build.go", session.ContentTypePlain)
	state.AddMessageFinal(session.RoleAssistant, "done", session.ContentTypeMarkdown)
	return state, database, work
}

// skillWireReply builds a valid drafting reply citing the turn.
func skillWireReply(t *testing.T, state *session.State, name string) string {
	t.Helper()
	msgs := state.Messages()
	if len(msgs) < 2 {
		t.Fatal("state has no completed turn")
	}
	ref := msgs[0].ID
	raw, err := json.Marshal(map[string]any{"drafts": []map[string]any{{
		"kind":        "new",
		"type":        "troubleshooting",
		"purpose":     "Fix a build",
		"rationale":   "the turn showed the failure",
		"turns":       []string{strconv.FormatInt(ref, 10)},
		"name":        name,
		"description": "Fix a build",
		"markdown":    "+++\nname = \"" + name + "\"\ndescription = \"Fix a build\"\n+++\n\nBody.\n",
	}}})
	if err != nil {
		t.Fatalf("marshal reply: %v", err)
	}
	return string(raw)
}

func TestLearnDraftWireMethodsReachTheSession(t *testing.T) {
	ctx := context.Background()
	state, _, work := skillWireState(t)
	draftReply := skillWireReply(t, state, "fix-build")
	draftCall := func(context.Context, schema.ChatRequest) (schema.ChatMessage, error) {
		return schema.ChatMessage{Role: schema.RoleAssistant, Content: draftReply}, nil
	}
	conn, _ := startBrowserAgent(t, true, service.Deps{State: state, LearnDraft: draftCall}, nil)

	var learn acpwire.LearnResult
	if err := conn.Call(ctx, acpwire.MethodLearn, acpwire.LearnParams{SessionID: browserSession}, &learn); err != nil {
		t.Fatalf("session/learn: %v", err)
	}
	if len(learn.Drafts) != 1 || learn.Drafts[0].Kind != "new" {
		t.Fatalf("session/learn result = %+v, want one new draft", learn)
	}

	var manual acpwire.SkillDraft
	if err := conn.Call(ctx, acpwire.MethodLearnManual, acpwire.LearnManualParams{
		SessionID: browserSession, Template: skills.TypeWorkflow,
	}, &manual); err != nil {
		t.Fatalf("session/learn_manual: %v", err)
	}
	if manual.ID == 0 || manual.Status != "pending" || manual.Kind != "new" {
		t.Fatalf("session/learn_manual result = %+v", manual)
	}

	var list acpwire.SkillDraftList
	if err := conn.Call(ctx, acpwire.MethodLearnDrafts, acpwire.ControlParams{SessionID: browserSession}, &list); err != nil {
		t.Fatalf("session/learn_drafts: %v", err)
	}
	if len(list.Drafts) != 2 {
		t.Fatalf("session/learn_drafts returned %d drafts, want 2", len(list.Drafts))
	}

	var edited acpwire.SkillDraft
	if err := conn.Call(ctx, acpwire.MethodLearnDraftEdit, acpwire.SkillDraftEditParams{
		SessionID: browserSession, ID: manual.ID, Revision: manual.Revision,
		Type: skills.TypeChecklist,
	}, &edited); err != nil {
		t.Fatalf("session/learn_draft_edit: %v", err)
	}
	if edited.Type != skills.TypeChecklist || edited.TypeLabel != "Checklist" {
		t.Fatalf("session/learn_draft_edit result = %+v", edited)
	}

	var applied acpwire.SkillDraft
	if err := conn.Call(ctx, acpwire.MethodLearnDraftApply, acpwire.SkillDraftApplyParams{
		SessionID: browserSession, ID: learn.Drafts[0].ID, Revision: learn.Drafts[0].Revision,
		Content: learn.Drafts[0].Content, TargetPath: learn.Drafts[0].TargetPath,
	}, &applied); err != nil {
		t.Fatalf("session/learn_draft_apply: %v", err)
	}
	if applied.Status != "applied" || !applied.CanRevert {
		t.Fatalf("session/learn_draft_apply result = %+v", applied)
	}

	var reverted acpwire.SkillDraft
	if err := conn.Call(ctx, acpwire.MethodLearnDraftRevert, acpwire.SkillDraftResolveParams{
		SessionID: browserSession, ID: applied.ID,
	}, &reverted); err != nil {
		t.Fatalf("session/learn_draft_revert: %v", err)
	}
	if reverted.Status != "reverted" {
		t.Fatalf("session/learn_draft_revert result = %+v", reverted)
	}

	var dismissed acpwire.SkillDraft
	if err := conn.Call(ctx, acpwire.MethodLearnDraftDismiss, acpwire.SkillDraftResolveParams{
		SessionID: browserSession, ID: edited.ID,
	}, &dismissed); err != nil {
		t.Fatalf("session/learn_draft_dismiss: %v", err)
	}
	if dismissed.Status != "dismissed" {
		t.Fatalf("session/learn_draft_dismiss result = %+v", dismissed)
	}

	// A managed project copy's type can be set and undone over the wire.
	dir := filepath.Join(work, ".marshal", "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := "+++\nname = \"proj\"\ndescription = \"a skill\"\ntype = \"workflow\"\n+++\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(dir, "proj.md"), []byte(body), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	if err := conn.Call(ctx, acpwire.MethodSkillsList, acpwire.ControlParams{SessionID: browserSession}, &acpwire.SkillsResult{}); err != nil {
		t.Fatalf("session/skills_list: %v", err)
	}
	var typed acpwire.SkillTypeResult
	if err := conn.Call(ctx, acpwire.MethodSkillsSetType, acpwire.SkillTypeParams{
		SessionID: browserSession, Scope: "project", Source: "proj.md", Type: skills.TypeChecklist,
	}, &typed); err != nil {
		t.Fatalf("session/skills_set_type: %v", err)
	}
	if typed.Type != skills.TypeChecklist || typed.TypeLabel != "Checklist" || !typed.CanUndo {
		t.Fatalf("session/skills_set_type result = %+v", typed)
	}
	var undone acpwire.SkillTypeResult
	if err := conn.Call(ctx, acpwire.MethodSkillsUndoType, acpwire.SkillTypeParams{
		SessionID: browserSession, Scope: "project", Source: "proj.md",
	}, &undone); err != nil {
		t.Fatalf("session/skills_undo_type: %v", err)
	}
	if undone.Type != skills.TypeWorkflow || undone.TypeLabel != "Workflow" {
		t.Fatalf("session/skills_undo_type result = %+v", undone)
	}
}
