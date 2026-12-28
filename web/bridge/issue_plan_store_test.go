package bridge

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func TestIssuePlanStoreSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	store, err := openIssuePlanStore(dir)
	if err != nil {
		t.Fatalf("openIssuePlanStore: %v", err)
	}
	by := &contract.Actor{Kind: contract.ActorOwner}
	if err := store.Update("proj-1", 7, func(rec *issuePlanRecord) error {
		rec.Ref = FactoryIssueRef{RepoID: "repo-1", Number: 7, Title: "Plan me", URL: "https://example.test/issues/7"}
		rec.RequestedBy = by
		rec.RequestedAt = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
		rec.Attempt = 2
		rec.ThreadID = "thread-1"
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := store.Update("proj-2", 3, func(rec *issuePlanRecord) error {
		rec.SkipKind = contract.IssueSkipVague
		rec.SkipWords = "too vague"
		return nil
	}); err != nil {
		t.Fatalf("Update other project: %v", err)
	}

	reopened, err := openIssuePlanStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got := reopened.Project("proj-1")
	if len(got) != 1 || got[0].Ref.Number != 7 || got[0].Ref.Title != "Plan me" ||
		got[0].Attempt != 2 || got[0].ThreadID != "thread-1" ||
		got[0].RequestedBy == nil || got[0].RequestedBy.Kind != contract.ActorOwner {
		t.Fatalf("reopened proj-1 = %+v", got)
	}
	other := reopened.Project("proj-2")
	if len(other) != 1 || other[0].SkipKind != contract.IssueSkipVague || other[0].SkipWords != "too vague" {
		t.Fatalf("reopened proj-2 = %+v", other)
	}
}

func TestIssuePlanStoreRefusesADamagedFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, issuePlanStoreName), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openIssuePlanStore(dir); err == nil {
		t.Fatal("openIssuePlanStore accepted a damaged file")
	}
}

func TestIssuePlanStoreUpdateErrorWritesNothing(t *testing.T) {
	dir := t.TempDir()
	store, err := openIssuePlanStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update("proj-1", 7, func(rec *issuePlanRecord) error {
		rec.SkipKind = contract.IssueSkipFixed
		return errThreadInput
	}); err == nil {
		t.Fatal("Update error was ignored")
	}
	if got := store.Project("proj-1"); len(got) != 0 {
		t.Fatalf("records written after a refused change: %+v", got)
	}
}
