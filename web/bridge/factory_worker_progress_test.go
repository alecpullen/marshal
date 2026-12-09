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

func TestFactoryWorkerProgressIsUnknownWithoutACheckout(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	api := &factoryAPI{fleet: f}
	cases := map[string]FactoryItem{
		"no implementer": {ID: "i", BaseSHA: "abc"},
		"unknown agent":  {ID: "i", BaseSHA: "abc", Workers: []FactoryWorker{{AgentID: "gone", Role: "implementer"}}},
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
