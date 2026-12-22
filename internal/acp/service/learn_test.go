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
	"time"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/skilldraft"
	"marshal/internal/skills"
)

func learnSkillMarkdown(name string) string {
	return "+++\nname = \"" + name + "\"\ndescription = \"Fix a broken build\"\n+++\n\n# Fix build\n\nBody.\n"
}

func learnNewProposal(name, ref string) map[string]any {
	return map[string]any{
		"kind":        "new",
		"type":        "troubleshooting",
		"purpose":     "Fix a broken build",
		"rationale":   "the turn showed the failure",
		"turns":       []string{ref},
		"name":        name,
		"description": "Fix a broken build",
		"markdown":    learnSkillMarkdown(name),
	}
}

func learnReply(t *testing.T, proposals ...map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"drafts": proposals})
	if err != nil {
		t.Fatalf("marshal drafting reply: %v", err)
	}
	return string(raw)
}

// excerptLearner is a scripted SkillLearner: every search returns one match
// in internal/build.go and its read returns a fixed excerpt.
type excerptLearner struct{}

func (excerptLearner) Search(pattern string, limit int) ([]skilldraft.Match, error) {
	return []skilldraft.Match{{Path: "internal/build.go", Line: 2, Text: "build"}}, nil
}

func (excerptLearner) ReadFile(path string, startLine, endLine int) (skilldraft.FileExcerpt, error) {
	return skilldraft.FileExcerpt{
		Path:      path,
		StartLine: startLine,
		EndLine:   endLine,
		Text:      "package build\nfunc Build() {}\n",
	}, nil
}

// failingLearner fails every search with err.
type failingLearner struct{ err error }

func (f failingLearner) Search(string, int) ([]skilldraft.Match, error) { return nil, f.err }
func (f failingLearner) ReadFile(string, int, int) (skilldraft.FileExcerpt, error) {
	return skilldraft.FileExcerpt{}, f.err
}

func TestLearnSavesOneCitedDraftAsPending(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "the build failed", "fixed internal/build.go"), 10)
	stub := newReflectStub(learnReply(t, learnNewProposal("fix-build", ref)))
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})

	res, err := sess.Learn(context.Background(), acpwire.LearnParams{})
	if err != nil {
		t.Fatalf("Learn: %v", err)
	}
	if len(res.Drafts) != 1 {
		t.Fatalf("len(Drafts) = %d, want 1", len(res.Drafts))
	}
	draft := res.Drafts[0]
	if draft.ID == 0 || draft.Revision != 1 || draft.Status != "pending" {
		t.Fatalf("draft = %+v, want a pending draft with a revision", draft)
	}
	if draft.Kind != "new" || draft.Type != "troubleshooting" || draft.TypeLabel != "Troubleshooting" {
		t.Fatalf("draft kind/type = %+v", draft)
	}
	if len(draft.Turns) != 1 || draft.Turns[0].Ref != ref {
		t.Fatalf("draft turns = %+v, want the cited turn", draft.Turns)
	}
	if stub.calls() != 1 {
		t.Fatalf("provider calls = %d, want 1", stub.calls())
	}
	req := stub.lastRequest(t)
	if req.Model != "reflection-model" {
		t.Fatalf("model = %q, want reflection-model", req.Model)
	}
	if len(req.Tools) != 0 || req.ToolChoice != "" {
		t.Fatalf("tools = %+v tool_choice = %q, want none", req.Tools, req.ToolChoice)
	}

	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("persisted drafts = %d, want 1", len(rows))
	}
	if rows[0].Status != "pending" || rows[0].Revision != 1 {
		t.Fatalf("stored row = %+v, want pending revision 1", rows[0])
	}
}

func TestLearnRefusesWhileTurnIsBusy(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	stub := newReflectStub(`{"drafts":[]}`)
	fake := newFakeRunner()
	b := newBlocker()
	fake.setBody(b.run)
	_, sess := New(Deps{
		State:      state,
		Runner:     func() Runner { return fake },
		LearnDraft: stub.Call,
	})
	done := make(chan struct{}, 1)
	go func() {
		_, _ = sess.Prompt(context.Background(), acpwire.PromptParams{Text: "hello"})
		done <- struct{}{}
	}()
	b.waitStart(t)

	if _, err := sess.Learn(context.Background(), acpwire.LearnParams{}); !acpclient.IsCode(err, acpwire.CodeBusy) {
		t.Fatalf("Learn error = %v, want CodeBusy", err)
	}
	if got := stub.calls(); got != 0 {
		t.Fatalf("provider calls = %d, want 0", got)
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("persisted drafts = %d, want 0 while busy", len(rows))
	}
	close(b.release)
	<-done
}

func TestLearnWithoutEvidenceMakesNoCallAndIsManual(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	stub := newReflectStub(`{"drafts":[]}`)
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})
	res, err := sess.Learn(context.Background(), acpwire.LearnParams{})
	if err != nil {
		t.Fatalf("Learn: %v", err)
	}
	if !res.Manual {
		t.Fatal("Manual = false with no evidence, want true")
	}
	if len(res.Drafts) != 0 {
		t.Fatalf("Drafts = %+v, want none", res.Drafts)
	}
	if got := stub.calls(); got != 0 {
		t.Fatalf("provider calls = %d, want 0", got)
	}
}

func TestLearnWithoutDraftingCallReturnsManualAndWritesNothing(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	_, sess := New(Deps{State: state})
	res, err := sess.Learn(context.Background(), acpwire.LearnParams{})
	if err != nil {
		t.Fatalf("Learn: %v", err)
	}
	if !res.Manual {
		t.Fatal("Manual = false without a drafting call, want true")
	}
	if len(res.Drafts) != 0 {
		t.Fatalf("Drafts = %+v, want none", res.Drafts)
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("persisted drafts = %d, want 0", len(rows))
	}
}

func TestLearnRejectsAnInvalidProposalAlone(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	invalid := learnNewProposal("bad-skill", ref)
	invalid["purpose"] = ""
	stub := newReflectStub(learnReply(t, invalid, learnNewProposal("good-skill", ref)))
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})

	res, err := sess.Learn(context.Background(), acpwire.LearnParams{})
	if err != nil {
		t.Fatalf("Learn: %v", err)
	}
	if len(res.Drafts) != 1 || res.Drafts[0].TargetSource != "good-skill.md" {
		t.Fatalf("Drafts = %+v, want the valid good-skill draft persisted alone", res.Drafts)
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("persisted drafts = %d, want 1", len(rows))
	}
}

func TestStopCancelsLearnAndWritesNothing(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub("")
	stub.block = true
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})

	type outcome struct {
		res acpwire.LearnResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := sess.Learn(context.Background(), acpwire.LearnParams{})
		done <- outcome{res: res, err: err}
	}()
	stub.waitStarted(t)
	if err := sess.Stop(context.Background(), "the user stopped it"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case out := <-done:
		if out.err == nil {
			t.Fatal("Learn after Stop = nil error, want cancelled")
		}
		if len(out.res.Drafts) != 0 {
			t.Fatalf("Learn after Stop returned drafts %+v, want none", out.res.Drafts)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Learn did not return after Stop")
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("persisted drafts = %d, want 0 after stop", len(rows))
	}

	stub.setBlock(false)
	stub.setReply(learnReply(t, learnNewProposal("fix-build", ref)))
	if _, err := sess.Learn(context.Background(), acpwire.LearnParams{}); err != nil {
		t.Fatalf("a later Learn failed: %v", err)
	}
	rows, err = dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("persisted drafts = %d, want 1", len(rows))
	}
}

// TestLearnStopWinsOverLateProviderSuccess pins that a provider ignoring its
// context cannot persist a draft after Stop: the late success is discarded,
// nothing is written and the slot is released for a later run.
func TestLearnStopWinsOverLateProviderSuccess(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(learnReply(t, learnNewProposal("fix-build", ref)))
	stub.block = true
	stub.ignoreCancel = true
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})

	type outcome struct {
		res acpwire.LearnResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := sess.Learn(context.Background(), acpwire.LearnParams{})
		done <- outcome{res: res, err: err}
	}()
	stub.waitStarted(t)
	if err := sess.Stop(context.Background(), "the user stopped it"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case out := <-done:
		if out.err == nil {
			t.Fatal("Learn after Stop = nil error, want cancelled")
		}
		if len(out.res.Drafts) != 0 {
			t.Fatalf("Learn after Stop returned drafts %+v, want none", out.res.Drafts)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Learn did not return after Stop")
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("persisted drafts = %d, want 0 after a late provider success", len(rows))
	}

	stub.setBlock(false)
	if _, err := sess.Learn(context.Background(), acpwire.LearnParams{}); err != nil {
		t.Fatalf("a later Learn failed: %v", err)
	}
	rows, err = dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("persisted drafts = %d, want 1 after a later Learn", len(rows))
	}
}

func TestLearnWritesNothingOnTimeout(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(learnReply(t, learnNewProposal("fix-build", ref)))
	stub.timeout = true
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})
	if _, err := sess.Learn(context.Background(), acpwire.LearnParams{}); err == nil {
		t.Fatal("Learn on a timeout succeeded, want error")
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("persisted drafts = %d, want 0 after a timeout", len(rows))
	}
}

func TestLearnNamesARetrievalFailureAndStillDrafts(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(learnReply(t, learnNewProposal("fix-build", ref)))
	_, sess := New(Deps{
		State:        state,
		LearnDraft:   stub.Call,
		LearnLearner: func() skilldraft.SkillLearner { return failingLearner{err: errors.New("boom")} },
	})
	res, err := sess.Learn(context.Background(), acpwire.LearnParams{Topic: "build"})
	if err != nil {
		t.Fatalf("Learn: %v", err)
	}
	if !strings.Contains(res.RetrievalFailed, `search "build"`) {
		t.Fatalf("RetrievalFailed = %q, want the failed step named", res.RetrievalFailed)
	}
	if res.Searches != 1 {
		t.Fatalf("Searches = %d, want 1", res.Searches)
	}
	if len(res.Drafts) != 1 {
		t.Fatalf("len(Drafts) = %d, want drafting to proceed from the evidence", len(res.Drafts))
	}
	if got := stub.calls(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestLearnSecondRunAddsItsOwnDrafts(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(learnReply(t, learnNewProposal("fix-build", ref)))
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})

	if _, err := sess.Learn(context.Background(), acpwire.LearnParams{}); err != nil {
		t.Fatalf("first Learn: %v", err)
	}
	if _, err := sess.Learn(context.Background(), acpwire.LearnParams{}); err != nil {
		t.Fatalf("second Learn: %v", err)
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("persisted drafts = %d, want 2 (the second run keeps the first)", len(rows))
	}
	if rows[0].ID == rows[1].ID {
		t.Fatalf("both runs reused the same row %d", rows[0].ID)
	}
	for _, row := range rows {
		if row.Status != "pending" {
			t.Fatalf("row %d status = %q, want pending", row.ID, row.Status)
		}
	}
}

func TestLearnDraftRecordRoundTripsThroughListSkillDrafts(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	state.SetTrusted(true)
	state.BeginGeneration("g1", 1, "seed")
	ref := strconv.FormatInt(addReflectTurn(t, state, "fix internal/build.go", "done"), 10)
	proposal := learnNewProposal("fix-build", ref)
	proposal["files"] = []string{"internal/build.go"}
	stub := newReflectStub(learnReply(t, proposal))
	_, sess := New(Deps{
		State:        state,
		LearnDraft:   stub.Call,
		LearnLearner: func() skilldraft.SkillLearner { return excerptLearner{} },
	})

	if _, err := sess.Learn(context.Background(), acpwire.LearnParams{}); err != nil {
		t.Fatalf("Learn: %v", err)
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("persisted drafts = %d, want 1", len(rows))
	}
	var rec learnDraftRecord
	if err := json.Unmarshal([]byte(rows[0].Body), &rec); err != nil {
		t.Fatalf("stored body is not a draft record: %v", err)
	}
	if rec.Kind != "new" || rec.Type != "troubleshooting" || rec.Name != "fix-build" {
		t.Errorf("record identity = %+v", rec)
	}
	if rec.Purpose == "" || rec.Rationale == "" || rec.Original != learnSkillMarkdown("fix-build") {
		t.Errorf("record proposal = %+v, want purpose, rationale and original markdown", rec)
	}
	if rec.Content != rec.Original {
		t.Errorf("Content = %q, want it to start at Original", rec.Content)
	}
	if rec.Format != "markdown" || rec.Generation == "" {
		t.Errorf("record format/generation = %q/%q", rec.Format, rec.Generation)
	}
	if len(rec.Turns) != 1 || rec.Turns[0].Ref != ref {
		t.Errorf("rec.Turns = %+v, want the cited turn", rec.Turns)
	}
	if len(rec.Files) != 1 || rec.Files[0].Path != "internal/build.go" || rec.Files[0].Hash == "" {
		t.Errorf("rec.Files = %+v, want the captured excerpt with its hash", rec.Files)
	}
	if rec.TargetScope != skills.SourceProject || rec.TargetSource != "fix-build.md" {
		t.Errorf("record target = %q/%q, want project fix-build.md", rec.TargetScope, rec.TargetSource)
	}
}

func TestLearnManualFromATemplateMakesNoCall(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	state.SetTrusted(true)
	stub := newReflectStub(`{"drafts":[]}`)
	_, sess := New(Deps{State: state, LearnDraft: stub.Call})

	draft, err := sess.LearnManual(context.Background(), acpwire.LearnManualParams{Template: skills.TypeWorkflow})
	if err != nil {
		t.Fatalf("LearnManual: %v", err)
	}
	if draft.Kind != "new" || draft.Type != skills.TypeWorkflow || draft.TypeLabel != "Workflow" {
		t.Fatalf("manual draft = %+v", draft)
	}
	if draft.Status != "pending" || draft.ID == 0 || draft.Revision != 1 {
		t.Fatalf("manual draft lifecycle = %+v", draft)
	}
	if got := stub.calls(); got != 0 {
		t.Fatalf("provider calls = %d, want 0 for the manual path", got)
	}
	if _, err := skills.Parse(draft.Content); err != nil {
		t.Fatalf("manual draft content does not parse: %v", err)
	}
	rows, err := dbConn.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("persisted drafts = %d, want 1", len(rows))
	}
}

func TestLearnManualRefinesARefinableSkill(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	state.SetTrusted(true)
	dir := filepath.Join(state.WorkingDir, ".marshal", "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create project store: %v", err)
	}
	body := "+++\nname = \"fix-build\"\ndescription = \"Fix a broken build\"\ntype = \"workflow\"\n+++\n\n# Fix build\n\nBody.\n"
	path := filepath.Join(dir, "fix-build.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write project skill: %v", err)
	}
	state.ActivateSkill("fix-build")

	_, sess := New(Deps{State: state})
	draft, err := sess.LearnManual(context.Background(), acpwire.LearnManualParams{Target: "fix-build"})
	if err != nil {
		t.Fatalf("LearnManual refine: %v", err)
	}
	if draft.Kind != "refinement" || draft.Content != body {
		t.Fatalf("manual refinement = %+v, want the skill's current body", draft)
	}
	if draft.TargetPath != path {
		t.Fatalf("TargetPath = %q, want %q", draft.TargetPath, path)
	}
	if draft.Type != skills.TypeWorkflow {
		t.Fatalf("Type = %q, want workflow", draft.Type)
	}
}

func TestLearnManualRefusesBadInputs(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	state.SetTrusted(true)
	_, sess := New(Deps{State: state})
	if _, err := sess.LearnManual(context.Background(), acpwire.LearnManualParams{Template: "mystery"}); err == nil {
		t.Fatal("LearnManual accepted an unknown template, want refusal")
	}
	if _, err := sess.LearnManual(context.Background(), acpwire.LearnManualParams{Target: "missing"}); err == nil {
		t.Fatal("LearnManual accepted a target that is not a refinable project skill, want refusal")
	}

	state.SetTrusted(false)
	if _, err := sess.LearnManual(context.Background(), acpwire.LearnManualParams{Template: skills.TypeWorkflow}); err == nil {
		t.Fatal("LearnManual accepted an untrusted project, want refusal")
	}
}
