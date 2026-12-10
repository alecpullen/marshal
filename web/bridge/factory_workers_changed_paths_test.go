package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// reviewPathsFixture is a reviewer's checkout with three commits and the item
// state a review of its head runs under: the previous round's review saw the
// second commit, and the repair is the third.
type reviewPathsFixture struct {
	fleet     *Fleet
	item      FactoryItem
	effect    FactoryEffect
	worker    FactoryWorker
	transport *captureTransport
	base      string
	previous  string
	head      string
}

// newReviewPathsFixture builds the repository and the world a review turn
// needs. The commit subjects name what each one is so a failure reads plainly:
// the seed, the implementation the previous review saw, and the repair that
// touched two files.
func newReviewPathsFixture(t *testing.T) *reviewPathsFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	mustGit(t, repo, "init", "--initial-branch=main")
	mustGit(t, repo, "config", "user.email", "test@example.com")
	mustGit(t, repo, "config", "user.name", "Test")
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(message string) string {
		mustGit(t, repo, "add", "-A")
		mustGit(t, repo, "commit", "-m", message)
		return gitText(t, repo, "rev-parse", "HEAD")
	}
	write("README.md", "seed\n")
	base := commit("seed")
	write("app.go", "package app\n")
	previous := commit("implement")
	write("app.go", "package app\n\nfunc Run() {}\n")
	write("web.go", "package web\n")
	head := commit("repair")

	worker := FactoryWorker{AgentID: "agent-reviewer", SessionID: "s-reviewer", Role: "reviewer", SpawnEffectID: "spawn-reviewer", ApprovalRevision: 1}
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	agent := Agent{ID: worker.AgentID, Project: repo, SessionID: worker.SessionID, FactoryItemID: "i1", FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}
	if err := ws.PutAgent(agent); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	if fleet.git == nil {
		t.Skip("git runner unavailable")
	}
	tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": json.RawMessage(`{"items":[]}`)}}
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.track(worker.SessionID, AgentPath(repo))
	fleet.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: repo, sessionID: worker.SessionID, child: c, reg: r}
	fleet.sessionAgent[worker.SessionID] = worker.AgentID

	return &reviewPathsFixture{
		fleet: fleet, worker: worker, transport: tr,
		base: base, previous: previous, head: head,
		item: FactoryItem{
			ID:        "i1",
			BaseSHA:   base,
			Approvals: []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec"}},
			Rounds: []FactoryRound{{
				Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: previous,
				Review: &FactoryReport{OperationID: "review-0", Outcome: "complete", Summary: "reviewed", InputsAccessible: true, BaseSHA: base, HeadSHA: previous, Findings: []ReviewFinding{{Severity: "should-fix", Title: "tidy up"}}},
			}},
			Workers: []FactoryWorker{worker},
		},
		effect: FactoryEffect{ID: "review-1", Kind: "review", WorkerRole: "reviewer", Round: 2, ApprovalRevision: 1, Worker: &worker, ExpectedBase: base, ExpectedHead: head},
	}
}

// execute runs the review turn the fixture describes, with the reviewer's
// report naming the head it read.
func (f *reviewPathsFixture) execute(t *testing.T) FactoryOutcome {
	t.Helper()
	report := "```json\n{\"operationId\":\"review-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\"," +
		"\"baseSha\":\"" + f.effect.ExpectedBase + "\",\"headSha\":\"" + f.effect.ExpectedHead + "\"," +
		"\"inputsAccessible\":true,\"findings\":[]}\n```"
	f.transport.stackResult = delegatedTurnStack(t, "turn:1", nil, "")
	f.transport.results = map[string]json.RawMessage{
		"session/prompt":   json.RawMessage(`{"stopReason":"end_turn"}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
	}
	f.transport.onRequest = func(method string) error {
		if method == "session/prompt" {
			f.transport.stackResult = delegatedTurnStack(t, "turn:2", nil, report)
		}
		return nil
	}
	out, err := newFactoryWorkers(f.fleet).Execute(context.Background(), f.item, f.effect)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Confirmed || out.Report == nil {
		t.Fatalf("the review did not complete: %+v", out)
	}
	return out
}

// TestReviewCarriesThePathsItsRepairChanged pins the list a completed review
// hands back: the paths between the head the previous review saw and the head
// this one read, read from the reviewer's own checkout.
func TestReviewCarriesThePathsItsRepairChanged(t *testing.T) {
	f := newReviewPathsFixture(t)
	out := f.execute(t)
	want := []string{"app.go", "web.go"}
	if !reflect.DeepEqual(out.ChangedPaths, want) {
		t.Fatalf("changed paths = %v, want %v", out.ChangedPaths, want)
	}
}

// TestFirstReviewCarriesNoChangedPaths pins that an item with no previous
// complete review hands back no list at all: there is no repair to measure.
func TestFirstReviewCarriesNoChangedPaths(t *testing.T) {
	f := newReviewPathsFixture(t)
	f.item.Rounds = nil
	f.effect.Round = 1
	if out := f.execute(t); len(out.ChangedPaths) != 0 {
		t.Fatalf("a first review carried %v", out.ChangedPaths)
	}
}

// TestReviewWithAMissingPreviousHeadCarriesNoChangedPaths pins the fail-open
// path: a previous head the checkout no longer has — a restack rewrote it, or
// the journal names one this clone never fetched — attaches nothing and says so
// once. A missing list means "no cap", so the reviewer's severities stand.
func TestReviewWithAMissingPreviousHeadCarriesNoChangedPaths(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	f := newReviewPathsFixture(t)
	f.item.Rounds[0].HeadSHA = strings.Repeat("0", 40)
	if out := f.execute(t); len(out.ChangedPaths) != 0 {
		t.Fatalf("a missing previous head carried %v", out.ChangedPaths)
	}
	if !strings.Contains(logs.String(), "factory review changed paths") {
		t.Fatalf("a diff that could not be computed was not logged: %s", logs.String())
	}
}
