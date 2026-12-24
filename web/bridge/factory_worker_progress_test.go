package bridge

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFactoryTasksDoneReadsTheCommitSubjects(t *testing.T) {
	got := factoryTasksDone([]string{
		"plan 22: task 3 — wire the delta",
		"plan 22: task 1 — read the item",
		"plan 22: Task 3 - a second commit for the same task",
		"plan 22: task 2 – en dash",
		"fix the typo in task 4 notes",
		"plan 22: task 0 — not a task",
		"Merge branch 'main'",
		"",
	})
	if want := []int{1, 2, 3}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tasks = %v, want %v", got, want)
	}
	if got := factoryTasksDone(nil); len(got) != 0 {
		t.Fatalf("no commits named tasks %v", got)
	}
}

// commitIn makes one empty commit and returns the commit it made.
func commitIn(t *testing.T, dir, subject string) string {
	t.Helper()
	mustGit(t, dir, "commit", "--allow-empty", "-m", subject)
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestFactoryWorkerProgressReadsTheRetainedCheckout(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	mustGit(t, dir, "init", "--initial-branch=main")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	mustGit(t, dir, "config", "user.name", "Test")
	base := commitIn(t, dir, "seed")
	commitIn(t, dir, "plan 22: task 1 — read the item")
	commitIn(t, dir, "plan 22: task 2 — write the fix")
	commitIn(t, dir, "wip")

	if err := f.ws.PutAgent(Agent{ID: "impl-1", Project: dir, Root: dir, SourceKind: "local"}); err != nil {
		t.Fatal(err)
	}
	api := &factoryAPI{fleet: f}
	item := FactoryItem{
		ID: "item-1", BaseSHA: base,
		Workers: []FactoryWorker{
			{AgentID: "rev-1", Role: "reviewer"},
			{AgentID: "impl-1", Role: "implementer", Parked: true},
		},
	}

	got := api.factoryWorkerProgress(t.Context(), item)
	if !got.Known || !reflect.DeepEqual(got.TasksDone, []int{1, 2}) {
		t.Fatalf("progress = %+v", got)
	}
	// It is a read of the checkout, so it changes none of it.
	if out, _ := exec.Command("git", "-C", dir, "status", "--porcelain").Output(); len(out) != 0 {
		t.Fatalf("the read changed the checkout: %s", out)
	}
}

func TestFactoryWorkerProgressReadsGitAgentCheckout(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	work := t.TempDir()
	mustGit(t, work, "init", "--initial-branch=main")
	mustGit(t, work, "config", "user.email", "test@example.com")
	mustGit(t, work, "config", "user.name", "Test")
	base := commitIn(t, work, "seed")
	commitIn(t, work, "plan 7: task 1 — inspect state")
	commitIn(t, work, "plan 7: task 3 — wire handler")

	// Real fleet.json records for factory git agents leave Root empty and
	// point Project at the retained checkout directory.
	if err := f.ws.PutAgent(Agent{
		ID:            "impl-git-1",
		Project:       work,
		Root:          "",
		SourceKind:    "git",
		SourceRef:     "repo-1",
		FactoryItemID: "item-git-1",
		FactoryRole:   "implementer",
		FactoryParked: true,
	}); err != nil {
		t.Fatal(err)
	}
	api := &factoryAPI{fleet: f}
	item := FactoryItem{
		ID:      "item-git-1",
		BaseSHA: base,
		Workers: []FactoryWorker{
			{AgentID: "impl-git-1", Role: "implementer", Parked: true},
		},
	}

	got := api.factoryWorkerProgress(t.Context(), item)
	if !got.Known || !reflect.DeepEqual(got.TasksDone, []int{1, 3}) {
		t.Fatalf("progress = %+v, want Known=true and TasksDone=[1 3]", got)
	}
}

func TestFactoryWorkerProgressPrefersRootOverProject(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	mainRepo := t.TempDir()
	worktree := t.TempDir()
	mustGit(t, worktree, "init", "--initial-branch=main")
	mustGit(t, worktree, "config", "user.email", "test@example.com")
	mustGit(t, worktree, "config", "user.name", "Test")
	base := commitIn(t, worktree, "seed")
	commitIn(t, worktree, "plan 7: task 2 — isolated work")

	if err := f.ws.PutAgent(Agent{
		ID:         "impl-local-1",
		Project:    mainRepo,
		Root:       worktree,
		Isolated:   true,
		SourceKind: "local",
	}); err != nil {
		t.Fatal(err)
	}
	api := &factoryAPI{fleet: f}
	item := FactoryItem{
		ID:      "item-local-1",
		BaseSHA: base,
		Workers: []FactoryWorker{{AgentID: "impl-local-1", Role: "implementer"}},
	}

	got := api.factoryWorkerProgress(t.Context(), item)
	if !got.Known || !reflect.DeepEqual(got.TasksDone, []int{2}) {
		t.Fatalf("progress = %+v, want Known=true and TasksDone=[2]", got)
	}
}

func TestFactoryWorkerProgressKeepsSubjectsForPlanlessItemWithJournalSteps(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	mustGit(t, dir, "init", "--initial-branch=main")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	mustGit(t, dir, "config", "user.name", "Test")
	base := commitIn(t, dir, "seed")
	commitIn(t, dir, "plan 22: task 1 — read the item")
	commitIn(t, dir, "plan 22: task 2 — write the fix")

	if err := f.ws.PutAgent(Agent{ID: "impl-1", Project: dir, Root: dir, SourceKind: "local"}); err != nil {
		t.Fatal(err)
	}
	api := &factoryAPI{fleet: f}
	item := FactoryItem{
		ID: "item-1", BaseSHA: base,
		Workers: []FactoryWorker{{AgentID: "impl-1", Role: "implementer", Parked: true}},
		Rounds: []FactoryRound{{
			Number:      1,
			StepCommits: []FactoryStepCommit{{Number: 1}},
		}},
	}

	got := api.factoryWorkerProgress(t.Context(), item)
	if !got.Known || !reflect.DeepEqual(got.TasksDone, []int{1, 2}) {
		t.Fatalf("progress = %+v, want the subject-derived tasks [1 2]", got)
	}
}

func TestFactoryWorkerProgressIsUnknownWithoutACheckout(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	if err := f.ws.PutAgent(Agent{ID: "impl-empty", Project: "", Root: "", SourceKind: "git"}); err != nil {
		t.Fatal(err)
	}
	api := &factoryAPI{fleet: f}
	cases := map[string]FactoryItem{
		"no implementer":         {ID: "i", BaseSHA: "abc"},
		"unknown agent":          {ID: "i", BaseSHA: "abc", Workers: []FactoryWorker{{AgentID: "gone", Role: "implementer"}}},
		"empty root and project": {ID: "i", BaseSHA: "abc", Workers: []FactoryWorker{{AgentID: "impl-empty", Role: "implementer"}}},
	}
	for name, item := range cases {
		got := api.factoryWorkerProgress(t.Context(), item)
		if got.Known || len(got.TasksDone) != 0 || got.Reason == "" {
			t.Errorf("%s: progress = %+v", name, got)
		}
	}

	dir := t.TempDir()
	if err := f.ws.PutAgent(Agent{ID: "impl-2", Project: dir, Root: dir, SourceKind: "local"}); err != nil {
		t.Fatal(err)
	}
	for name, item := range map[string]FactoryItem{
		"no base":        {ID: "i", Workers: []FactoryWorker{{AgentID: "impl-2", Role: "implementer"}}},
		"not a checkout": {ID: "i", BaseSHA: "abc", Workers: []FactoryWorker{{AgentID: "impl-2", Role: "implementer"}}},
	} {
		got := api.factoryWorkerProgress(t.Context(), item)
		if got.Known {
			t.Errorf("%s: progress = %+v, want unknown", name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Fatal("a read created a repository")
	}
}

func TestFactoryWorkerProgressRoute(t *testing.T) {
	f := testFleet(t)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	api := &factoryAPI{store: store, fleet: f}
	s := &Server{mux: http.NewServeMux()}
	s.factoryWorkerProgressRoute(api)

	missing := httptest.NewRecorder()
	s.mux.ServeHTTP(missing, httptest.NewRequest("GET", "/api/factory/items/nope/progress", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("an item the factory does not hold: %d %s", missing.Code, missing.Body)
	}
}

func TestProgressOutlivesTheCheckout(t *testing.T) {
	f := testFleet(t)
	api := &factoryAPI{fleet: f}
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{
		ID: "item-retired", BaseSHA: "base",
		Approvals: []FactoryApproval{{Revision: 1, Plan: "## Task 1: One\n## Task 2: Two\n"}},
		Workers:   []FactoryWorker{{AgentID: "impl-gone", Role: "implementer", Retired: true}},
		Rounds: []FactoryRound{{
			Number: 1, StartedAt: t0,
			StepCommits: []FactoryStepCommit{{Number: 1, At: t0.Add(time.Minute)}},
		}},
	}
	got := api.factoryWorkerProgress(t.Context(), item)
	if !got.Known || !reflect.DeepEqual(got.TasksDone, []int{1}) {
		t.Fatalf("progress = %+v, want Known=true and TasksDone=[1]", got)
	}
}
