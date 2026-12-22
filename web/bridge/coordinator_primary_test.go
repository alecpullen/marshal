package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"marshal/web/bridge/contract"
)

// These tests are the store half of always-on Marshal stage 1: one primary
// conversation per host, its stored session, and the work directory a
// coordinator child is rooted in.

// TestEnsurePrimaryIsSingular pins that a host holds one primary task however
// often the daemon asks — sequentially or concurrently — and never promotes a
// task that was made before it.
func TestEnsurePrimaryIsSingular(t *testing.T) {
	dir := filepath.Join(t.TempDir(), coordinatorStateSubpath)
	store, err := openCoordinatorStore(dir, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	// An older task is left as it is: EnsurePrimary creates its own rather
	// than promoting a conversation made for something else.
	older, _, err := store.Create(contract.CoordinatorCreateRequest{RequestID: "r-old", Title: "old"})
	if err != nil {
		t.Fatalf("create older task: %v", err)
	}

	first, created, err := store.EnsurePrimary()
	if err != nil {
		t.Fatalf("EnsurePrimary: %v", err)
	}
	if !created {
		t.Fatal("the first EnsurePrimary reported created=false")
	}
	if !first.Primary {
		t.Fatal("the primary task is not marked primary")
	}
	if first.ID == older.ID {
		t.Fatal("EnsurePrimary promoted the older task")
	}
	if first.Title != "Marshal" {
		t.Errorf("primary title = %q, want Marshal", first.Title)
	}
	if first.SessionID != "" {
		t.Errorf("primary session = %q, want empty until the daemon opens it", first.SessionID)
	}
	if len(first.Projects) != 0 || len(first.Scope) != 0 {
		t.Errorf("primary scope = projects %v scope %v, want host-local", first.Projects, first.Scope)
	}
	if first.Status != contract.CoordinatorTaskOpen {
		t.Errorf("primary status = %q, want open", first.Status)
	}

	again, created, err := store.EnsurePrimary()
	if err != nil {
		t.Fatalf("second EnsurePrimary: %v", err)
	}
	if created || again.ID != first.ID {
		t.Fatalf("second EnsurePrimary = created %v task %q, want existing %q", created, again.ID, first.ID)
	}
	if task, err := store.Get(older.ID); err != nil || task.Primary {
		t.Errorf("the older task = primary %v, %v, want it left alone", task.Primary, err)
	}

	workDir, err := store.WorkDir(first.ID)
	if err != nil || workDir == "" {
		t.Fatalf("WorkDir(%s) = %q, %v, want a directory", first.ID, workDir, err)
	}
	if task, ok := store.ByWorkDir(workDir); !ok || task.ID != first.ID {
		t.Errorf("ByWorkDir(%q) = %q, %v, want %q", workDir, task.ID, ok, first.ID)
	}
	// Compared as cleaned absolute paths: a path that names the same directory
	// with a detour still finds the task.
	detour := filepath.Join(workDir, "..", filepath.Base(workDir))
	if task, ok := store.ByWorkDir(detour); !ok || task.ID != first.ID {
		t.Errorf("ByWorkDir(%q) = %q, %v, want %q", detour, task.ID, ok, first.ID)
	}
	if _, ok := store.ByWorkDir(filepath.Join(t.TempDir(), "elsewhere")); ok {
		t.Error("ByWorkDir matched a directory no task runs in")
	}

	// Two concurrent callers on a fresh store mint one primary between them.
	concurrentDir := filepath.Join(t.TempDir(), coordinatorStateSubpath)
	concurrent, err := openCoordinatorStore(concurrentDir, nil)
	if err != nil {
		t.Fatalf("open concurrent store: %v", err)
	}
	const callers = 4
	results := make([]contract.CoordinatorTask, callers)
	createdCounts := make([]bool, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], createdCounts[i], errs[i] = concurrent.EnsurePrimary()
		}(i)
	}
	wg.Wait()
	createdTotal := 0
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent EnsurePrimary %d: %v", i, errs[i])
		}
		if createdCounts[i] {
			createdTotal++
		}
		if results[i].ID != results[0].ID {
			t.Fatalf("concurrent callers got tasks %q and %q, want one", results[0].ID, results[i].ID)
		}
	}
	if createdTotal != 1 {
		t.Fatalf("concurrent callers reported created %d times, want once", createdTotal)
	}
	tasks, err := concurrent.List()
	if err != nil {
		t.Fatalf("list concurrent tasks: %v", err)
	}
	primaries := 0
	for _, task := range tasks {
		if task.Primary {
			primaries++
		}
	}
	if len(tasks) != 1 || primaries != 1 {
		t.Fatalf("concurrent store holds %d tasks (%d primary), want 1 and 1", len(tasks), primaries)
	}
}

// TestVersion4DocumentLoads pins that a document written by the previous build
// loads with no primary task, and that the first EnsurePrimary creates one
// beside the tasks it holds instead of promoting one.
func TestVersion4DocumentLoads(t *testing.T) {
	dir := filepath.Join(t.TempDir(), coordinatorStateSubpath)
	if err := os.MkdirAll(dir, coordinatorDirMode); err != nil {
		t.Fatal(err)
	}
	doc := `{"version":4,"tasks":[{"task":{"id":"t4","sessionId":"coord-old","title":"older","status":"open","revision":1,"projects":[],"createdAt":"2026-12-20T00:00:00Z","updatedAt":"2026-12-20T00:00:00Z"},"workDir":"` + filepath.Join(dir, coordinatorWorkSubpath, "t4") + `"}]}`
	if err := os.WriteFile(filepath.Join(dir, coordinatorTasksName), []byte(doc), coordinatorFileMode); err != nil {
		t.Fatal(err)
	}
	store, err := openCoordinatorStore(dir, nil)
	if err != nil {
		t.Fatalf("a version 4 document must load: %v", err)
	}
	older, err := store.Get("t4")
	if err != nil {
		t.Fatalf("get the version 4 task: %v", err)
	}
	if older.Primary {
		t.Fatal("a version 4 document loaded a primary task")
	}

	primary, created, err := store.EnsurePrimary()
	if err != nil {
		t.Fatalf("EnsurePrimary: %v", err)
	}
	if !created || !primary.Primary || primary.ID == older.ID {
		t.Fatalf("EnsurePrimary = created %v primary %v id %q, want a new primary beside %q", created, primary.Primary, primary.ID, older.ID)
	}
	if task, err := store.Get("t4"); err != nil || task.Primary {
		t.Fatalf("the version 4 task = primary %v, %v, want it left alone", task.Primary, err)
	}

	reopened, err := openCoordinatorStore(dir, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	again, err := reopened.Get(primary.ID)
	if err != nil || !again.Primary {
		t.Fatalf("reopened primary = %v, %v, want primary", again.Primary, err)
	}
	written, err := os.ReadFile(filepath.Join(dir, coordinatorTasksName))
	if err != nil {
		t.Fatalf("read document: %v", err)
	}
	var parsed struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(written, &parsed); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if parsed.Version != coordinatorVersion {
		t.Fatalf("document version = %d, want %d", parsed.Version, coordinatorVersion)
	}
}

// TestSetTaskSessionPersists pins that the session id the daemon stores is
// written through to disk and that a reopened store resolves it back to the
// primary task — while an empty session still answers nothing.
func TestSetTaskSessionPersists(t *testing.T) {
	dir := filepath.Join(t.TempDir(), coordinatorStateSubpath)
	store, err := openCoordinatorStore(dir, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	primary, _, err := store.EnsurePrimary()
	if err != nil {
		t.Fatalf("EnsurePrimary: %v", err)
	}
	if _, ok := store.BySession(""); ok {
		t.Fatal("a task that was never opened answered BySession(\"\")")
	}

	const sessionID = "coord-session-1"
	updated, err := store.SetTaskSession(primary.ID, sessionID)
	if err != nil {
		t.Fatalf("SetTaskSession: %v", err)
	}
	if updated.SessionID != sessionID {
		t.Fatalf("session = %q, want %q", updated.SessionID, sessionID)
	}
	if updated.Revision <= primary.Revision {
		t.Fatalf("revision = %d after setting the session, want it to advance past %d", updated.Revision, primary.Revision)
	}
	if found, ok := store.BySession(sessionID); !ok || found.ID != primary.ID {
		t.Fatalf("BySession(%q) = %q, %v, want %q", sessionID, found.ID, ok, primary.ID)
	}

	reopened, err := openCoordinatorStore(dir, nil)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	task, err := reopened.Get(primary.ID)
	if err != nil {
		t.Fatalf("get after reopen: %v", err)
	}
	if task.SessionID != sessionID {
		t.Fatalf("reopened session = %q, want %q", task.SessionID, sessionID)
	}
	if found, ok := reopened.BySession(sessionID); !ok || found.ID != primary.ID {
		t.Fatalf("reopened BySession(%q) = %q, %v, want %q", sessionID, found.ID, ok, primary.ID)
	}
	if _, ok := reopened.BySession(""); ok {
		t.Fatal("a reopened task that was never opened answered BySession(\"\")")
	}
	if _, err := reopened.SetTaskSession("no-such-task", sessionID); err == nil {
		t.Fatal("SetTaskSession stored a session for an unknown task")
	}
}
