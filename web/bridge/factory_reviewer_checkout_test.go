package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// reviewerCheckoutFixture is a reviewer with a real checkout of its own: a
// clone of a bare origin, one commit, and the fleet agent whose Project is it.
func reviewerCheckoutFixture(t *testing.T) (*factoryWorkers, FactoryWorker, string) {
	t.Helper()
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	// A repository that ignores its build output, as this one does.
	if err := os.WriteFile(filepath.Join(work, ".gitignore"), []byte("build/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", ".gitignore")
	gitText(t, work, "commit", "-m", "ignore the build output")
	head := gitText(t, work, "rev-parse", "HEAD")

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	worker := FactoryWorker{AgentID: "rev-1", SessionID: "s-rev", Role: "reviewer", SpawnEffectID: "spawn-1"}
	a := Agent{ID: worker.AgentID, SessionID: worker.SessionID, Project: work, SourceKind: "git",
		SourceRef: "repo", FactoryItemID: "item-1", FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(f.Close)
	return newFactoryWorkers(f), worker, head
}

// TestFactoryReviewCleanCheckoutRecordsNothing: a review whose checkout is as it
// was says nothing about it (design D4).
func TestFactoryReviewCleanCheckoutRecordsNothing(t *testing.T) {
	w, worker, head := reviewerCheckoutFixture(t)
	paths, err := w.resetReviewerCheckout(context.Background(), worker, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 0 {
		t.Fatalf("a clean checkout reported %v", paths)
	}
}

// TestFactoryReviewDirtyCheckoutIsNamedAndReset: a check that wrote a tracked
// file and left an untracked one behind names both paths, and the checkout goes
// back to the head the review read before the reviewer is parked (design D4).
func TestFactoryReviewDirtyCheckoutIsNamedAndReset(t *testing.T) {
	w, worker, head := reviewerCheckoutFixture(t)
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatal("no agent")
	}
	checkout := a.Project
	if err := os.WriteFile(filepath.Join(checkout, "README.md"), []byte("rewritten by a check\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "notes.txt"), []byte("left behind\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths, err := w.resetReviewerCheckout(context.Background(), worker, head)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, " ") != "README.md notes.txt" {
		t.Fatalf("paths = %v, want both the tracked and the untracked file", paths)
	}
	if got := gitText(t, checkout, "status", "--porcelain"); got != "" {
		t.Fatalf("the checkout is still changed after the reset: %q", got)
	}
	if got := gitText(t, checkout, "rev-parse", "HEAD"); got != head {
		t.Fatalf("the checkout is at %s, want the reviewed head %s", got, head)
	}
	if body, err := os.ReadFile(filepath.Join(checkout, "README.md")); err != nil || strings.Contains(string(body), "rewritten by a check") {
		t.Fatalf("the tracked file was not restored: %q, %v", body, err)
	}
	// The summary says its checks ran on a modified checkout, and the line names
	// what changed.
	summary := factoryReviewerDirtySummary("looks fine", paths)
	if !strings.Contains(summary, "looks fine") || !strings.Contains(summary, "checks ran on a modified checkout") {
		t.Fatalf("the summary line = %q", summary)
	}
	if !strings.Contains(summary, "README.md") || !strings.Contains(summary, "notes.txt") {
		t.Fatalf("the summary line does not name both paths: %q", summary)
	}
}

// TestFactoryReviewIgnoredBuildDirectoryIsNotReported: a check that leaves
// ignored output behind has changed nothing git reports, so nothing is recorded
// and the output is left where it is (design D4).
func TestFactoryReviewIgnoredBuildDirectoryIsNotReported(t *testing.T) {
	w, worker, head := reviewerCheckoutFixture(t)
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatal("no agent")
	}
	checkout := a.Project
	if err := os.MkdirAll(filepath.Join(checkout, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "build", "out.bin"), []byte("built\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths, err := w.resetReviewerCheckout(context.Background(), worker, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 0 {
		t.Fatalf("an ignored build directory was reported as %v", paths)
	}
	if _, err := os.Stat(filepath.Join(checkout, "build", "out.bin")); err != nil {
		t.Fatalf("the ignored build output was removed: %v", err)
	}
}

// TestFactoryReviewDirtyCheckoutIsJournalled: the history names the event and
// the paths, so a person reading the item can see what the review's checks
// touched.
func TestFactoryReviewDirtyCheckoutIsJournalled(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1"}}
	i.Effects = []FactoryEffect{{ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1}}
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	out := FactoryOutcome{
		EffectID: "review-1", Confirmed: true, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1",
		Report:            &FactoryReport{OperationID: "review-1", Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Summary: "looks fine"},
		ReviewerDirtyPaths: []string{"README.md", "notes.txt"},
	}
	next, err := CompleteFactoryEffect(i, "review-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	var found *FactoryEvent
	for n, e := range next.History {
		if e.Kind == "reviewer_checkout_dirty" {
			found = &next.History[n]
		}
	}
	if found == nil {
		t.Fatalf("no reviewer_checkout_dirty event: %+v", next.History)
	}
	if !strings.Contains(found.Message, "README.md") || !strings.Contains(found.Message, "notes.txt") {
		t.Fatalf("the event does not name both paths: %q", found.Message)
	}
	if next.Rounds[0].Review == nil || next.Rounds[0].Review.Summary != "looks fine" {
		t.Fatalf("the review was not recorded: %+v", next.Rounds[0].Review)
	}
}

// TestFactoryReviewCleanCheckoutJournalsNoDirtyEvent: nothing is recorded for a
// checkout the review left as it found it.
func TestFactoryReviewCleanCheckoutJournalsNoDirtyEvent(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1"}}
	i.Effects = []FactoryEffect{{ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1}}
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	out := FactoryOutcome{
		EffectID: "review-1", Confirmed: true, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1",
		Report: &FactoryReport{OperationID: "review-1", Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Summary: "looks fine"},
	}
	next, err := CompleteFactoryEffect(i, "review-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if factoryHistoryCount(next, "reviewer_checkout_dirty") != 0 {
		t.Fatalf("a clean review recorded a dirty checkout: %+v", next.History)
	}
	_ = json.Marshal
}
