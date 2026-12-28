package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are the always-on Marshal conversation's daemon half: the
// primary task has one agent behind it, started by the daemon in the task's own
// working directory, resumed after a restart, and reported with its state.
//
// The children are fake ACP agents injected through the fleet's newProjectChild
// seam: no real marshal process, provider or container runtime runs.

// coordinatorAgentFixture is one daemon with two registered projects, a short
// state directory holding the coordinator store, and fake project children over
// the fleet's newProjectChild seam.
type coordinatorAgentFixture struct {
	t   *testing.T
	f   *Fleet
	ws  *Workspace
	srv *Server

	rootA, rootB       string
	projectA, projectB string
	now                time.Time

	mu       sync.Mutex
	children map[string]*fakeProjectChild
	failures map[string]error
}

func newCoordinatorAgentFixture(t *testing.T, opts ...any) *coordinatorAgentFixture {
	t.Helper()
	fx := &coordinatorAgentFixture{
		t:        t,
		now:      time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC),
		children: map[string]*fakeProjectChild{},
		failures: map[string]error{},
	}
	fx.f = testFleet(t)
	fx.f.clock = func() time.Time { return fx.now }
	fx.f.lingerDur = 50 * time.Millisecond
	fx.ws = fx.f.ws
	fx.rootA = t.TempDir()
	fx.rootB = t.TempDir()
	for _, root := range []string{fx.rootA, fx.rootB} {
		if err := fx.ws.AddProject(root); err != nil {
			t.Fatalf("register project %s: %v", root, err)
		}
	}
	var ok bool
	if fx.projectA, ok = fx.ws.ProjectID(fx.rootA); !ok {
		t.Fatal("project A has no id")
	}
	if fx.projectB, ok = fx.ws.ProjectID(fx.rootB); !ok {
		t.Fatal("project B has no id")
	}
	fx.f.newProjectChild = func(root, socket string) (*Child, error) {
		fx.mu.Lock()
		if err := fx.failures[filepath.Clean(root)]; err != nil {
			fx.mu.Unlock()
			return nil, err
		}
		fake := newFakeProjectChild(socket)
		fx.children[filepath.Clean(root)] = fake
		fx.mu.Unlock()
		return &Child{Transport: fake, Dir: root}, nil
	}
	fx.srv = NewServer(fx.f, opts...)
	fx.srv.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	return fx
}

// primary ensures the host's one primary task and returns it.
func (fx *coordinatorAgentFixture) primary() contract.CoordinatorTask {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatalf("coordinator unavailable: %v", err)
	}
	task, _, err := svc.store.EnsurePrimary()
	if err != nil {
		fx.t.Fatalf("EnsurePrimary: %v", err)
	}
	return task
}

// workDir returns the working directory of the task's coordinator child.
func (fx *coordinatorAgentFixture) workDir(taskID string) string {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatalf("coordinator unavailable: %v", err)
	}
	dir, err := svc.store.WorkDir(taskID)
	if err != nil {
		fx.t.Fatalf("WorkDir(%s): %v", taskID, err)
	}
	return dir
}

// child returns the fake child built for root, failing when there is none.
func (fx *coordinatorAgentFixture) child(root string) *fakeProjectChild {
	fx.t.Helper()
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fake := fx.children[filepath.Clean(root)]
	if fake == nil {
		fx.t.Fatalf("no fake child was built for %s", root)
	}
	return fake
}

// failRoot makes the next child start for root fail.
func (fx *coordinatorAgentFixture) failRoot(root string, err error) {
	fx.mu.Lock()
	fx.failures[filepath.Clean(root)] = err
	fx.mu.Unlock()
}

// TestCoordinatorAgentOpensOneSession pins that the daemon starts the primary
// conversation's child in the task's own working directory, opens one session
// with the task's scoped projects as additional directories, and stores the id.
func TestCoordinatorAgentOpensOneSession(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	task := fx.primary()
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	workDir := fx.workDir(task.ID)
	child := fx.child(workDir)

	news := child.calls("session/new")
	if len(news) != 1 {
		t.Fatalf("session/new sent %d times, want 1", len(news))
	}
	params := paramsOf(t, news[0])
	if got, _ := params["cwd"].(string); filepath.Clean(got) != filepath.Clean(workDir) {
		t.Errorf("session/new cwd = %v, want %s", params["cwd"], workDir)
	}
	gotDirs, _ := params["additionalDirectories"].([]any)
	dirs := make([]string, 0, len(gotDirs))
	for _, dir := range gotDirs {
		s, _ := dir.(string)
		dirs = append(dirs, s)
	}
	wantDirs := []string{fx.rootA, fx.rootB}
	sort.Strings(dirs)
	sort.Strings(wantDirs)
	if strings.Join(dirs, "\x00") != strings.Join(wantDirs, "\x00") {
		t.Errorf("additionalDirectories = %v, want %v", dirs, wantDirs)
	}

	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	stored, err := svc.store.Get(task.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.SessionID != "s-1" {
		t.Fatalf("stored session = %q, want s-1", stored.SessionID)
	}
	if state, detail := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentRunning || detail != "" {
		t.Fatalf("agent state = %q %q, want running with no detail", state, detail)
	}

	// A later pass that finds the agent running opens no second session.
	fx.srv.coordinatorSuperviseOnce(context.Background())
	if got := len(child.calls("session/new")); got != 1 {
		t.Fatalf("a later pass sent session/new %d times, want 1", got)
	}
}

// TestCoordinatorAgentResumesAfterRestart pins that a restarted daemon resumes
// the session the task stored rather than opening a new one.
func TestCoordinatorAgentResumesAfterRestart(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	task := fx.primary()
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	workDir := fx.workDir(task.ID)
	child := fx.child(workDir)

	// A restart builds a new server over the same durable state and fleet:
	// the worker is held until this test drives one pass.
	barrier := make(chan struct{})
	restarted := NewServer(fx.f, StartupBarrier(barrier))
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	restarted.coordinatorSuperviseOnce(context.Background())
	close(barrier)

	resumes := child.calls("session/resume")
	if len(resumes) != 1 {
		t.Fatalf("session/resume sent %d times after a restart, want 1", len(resumes))
	}
	params := paramsOf(t, resumes[0])
	if got, _ := params["sessionId"].(string); got != "s-1" {
		t.Fatalf("session/resume sessionId = %v, want s-1", params["sessionId"])
	}
	if got := len(child.calls("session/new")); got != 1 {
		t.Fatalf("a restart opened a second session: session/new sent %d times, want 1", got)
	}
	if state, _ := restarted.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentRunning {
		t.Fatalf("agent state after resume = %q, want running", state)
	}
}

// TestCoordinatorAgentReplacesUnknownSession pins that a resume the agent
// answers as an unknown session opens a replacement and stores its id.
func TestCoordinatorAgentReplacesUnknownSession(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	task := fx.primary()
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	workDir := fx.workDir(task.ID)
	child := fx.child(workDir)

	child.mu.Lock()
	child.refusals = map[string]*childError{
		"session/resume": {Code: rpcServerError, Message: "unknown session: s-1"},
	}
	child.mu.Unlock()

	// A restart has forgotten the agent state: the new server's worker sees
	// the task's stored session and resumes it, and the agent no longer
	// knows that session.
	barrier := make(chan struct{})
	restarted := NewServer(fx.f, StartupBarrier(barrier))
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	if err := restarted.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure with an unknown session: %v", err)
	}
	if got := len(child.calls("session/new")); got != 2 {
		t.Fatalf("session/new sent %d times, want the replacement's second open", got)
	}
	if got := len(child.calls("session/resume")); got != 1 {
		t.Fatalf("session/resume sent %d times, want the failed attempt", got)
	}
	svc, err := restarted.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	stored, err := svc.store.Get(task.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.SessionID != "s-2" {
		t.Fatalf("stored session = %q, want the replacement s-2", stored.SessionID)
	}
	if state, detail := restarted.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentRunning || detail != "" {
		t.Fatalf("agent state = %q %q, want running with no detail", state, detail)
	}
}

// TestCoordinatorChildIsNotAProject pins that the coordinator child runs with
// --coordinator, is never reported as a project, and that a project child is
// still reported.
func TestCoordinatorChildIsNotAProject(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	task := fx.primary()
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	workDir := fx.workDir(task.ID)
	if children := fx.f.projectChildren(); len(children) != 0 {
		t.Fatalf("projectChildren() = %+v, want the coordinator child left out", children)
	}
	pc := fx.f.projectChild(workDir)
	if pc == nil || !pc.coordinator {
		t.Fatalf("project child for the task's work directory = %+v, want a coordinator child", pc)
	}

	// The child the fleet builds for a coordinator task carries --coordinator;
	// a project child carries none.
	fx.f.newProjectChild = nil
	coordinatorChild, err := fx.f.projectChildForRoot(workDir, "/state/v/c.sock")
	if err != nil {
		t.Fatalf("projectChildForRoot(coordinator): %v", err)
	}
	if !strings.Contains(strings.Join(coordinatorChild.Args, " "), "--coordinator") {
		t.Errorf("coordinator child args = %v, want --coordinator", coordinatorChild.Args)
	}
	projectChildChild, err := fx.f.projectChildForRoot(fx.rootA, "/state/v/a.sock")
	if err != nil {
		t.Fatalf("projectChildForRoot(project): %v", err)
	}
	if strings.Contains(strings.Join(projectChildChild.Args, " "), "--coordinator") {
		t.Errorf("project child args = %v, want no --coordinator", projectChildChild.Args)
	}

	// A project child is still reported; only the coordinator child is not.
	fx.f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{Transport: newFakeProjectChild(socket), Dir: root}, nil
	}
	if _, err := fx.f.projectChildFor(context.Background(), fx.rootA); err != nil {
		t.Fatalf("projectChildFor(project): %v", err)
	}
	children := fx.f.projectChildren()
	if len(children) != 1 || filepath.Clean(children[0].Root) != filepath.Clean(fx.rootA) {
		t.Fatalf("projectChildren() = %+v, want only the project child", children)
	}
}

// TestCoordinatorChildDoesNotLinger pins that the coordinator child is never
// armed for the idle linger a project child is.
func TestCoordinatorChildDoesNotLinger(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	kit := captureTimers(fx.f)
	task := fx.primary()
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	workDir := fx.workDir(task.ID)
	kit.mu.Lock()
	armed := len(kit.armed)
	kit.mu.Unlock()
	if armed != 0 {
		t.Fatalf("the coordinator child armed %d linger timers, want none", armed)
	}
	pc := fx.f.projectChild(workDir)
	pc.mu.Lock()
	linger := pc.linger
	pc.mu.Unlock()
	if linger != nil {
		t.Fatal("the coordinator child has an armed linger timer")
	}

	// A project child with no tracked session still arms one: the coordinator
	// child is the exception, not the linger being off.
	if _, err := fx.f.projectChildFor(context.Background(), fx.rootA); err != nil {
		t.Fatalf("projectChildFor(project): %v", err)
	}
	kit.mu.Lock()
	armed = len(kit.armed)
	kit.mu.Unlock()
	if armed != 1 {
		t.Fatalf("the project child armed %d linger timers, want 1", armed)
	}
}

// TestMarshalHomeReportsFailure pins that GET /api/marshal/home ensures the
// primary task and reports a failed agent with why it failed.
func TestMarshalHomeReportsFailure(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	task := fx.primary()
	workDir := fx.workDir(task.ID)
	fail := errors.New("the coordinator child could not start")
	fx.failRoot(workDir, fail)

	fx.srv.coordinatorSuperviseOnce(context.Background())
	if state, detail := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentFailed || !strings.Contains(detail, fail.Error()) {
		t.Fatalf("agent state = %q %q, want failed with %q", state, detail, fail.Error())
	}

	rec := doReq(t, fx.srv, http.MethodGet, "/api/marshal/home", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/marshal/home = %d %s", rec.Code, rec.Body)
	}
	var home contract.MarshalHome
	decodeBody(t, rec, &home)
	if home.Task.ID != task.ID || !home.Task.Primary {
		t.Fatalf("home task = %q (primary %v), want %q primary", home.Task.ID, home.Task.Primary, task.ID)
	}
	if home.Agent != contract.CoordinatorAgentFailed {
		t.Fatalf("home agent = %q, want failed", home.Agent)
	}
	if !strings.Contains(home.Detail, fail.Error()) {
		t.Fatalf("home detail = %q, want it to say why", home.Detail)
	}
}

// TestCoordinatorAgentResumesAfterDeath pins that an agent whose child died
// and whose restart never came back stops reporting running: home reports not
// running, a pass records the failure, and after the backoff a pass builds a
// fresh child and resumes the stored session.
func TestCoordinatorAgentResumesAfterDeath(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	task := fx.primary()
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	workDir := fx.workDir(task.ID)
	old := fx.child(workDir)
	// The current generation dies and its replacement cannot start, so the
	// child's supervision gives up: ready is still true from the handshake
	// that succeeded, but the process is gone.
	old.mu.Lock()
	old.openFailFrom = 2
	old.mu.Unlock()
	old.die()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	pc := fx.f.projectChild(workDir)
	waitFor(t, 5*time.Second, "the coordinator child's supervision to give up", func() bool {
		pc.mu.Lock()
		child := pc.child
		pc.mu.Unlock()
		return child != nil && child.ended()
	})
	if state, detail := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentFailed || detail != coordinatorAgentNotRunningDetail {
		t.Fatalf("home state with a dead child = %q %q, want failed %q", state, detail, coordinatorAgentNotRunningDetail)
	}

	// The first pass records the loss and waits out the backoff, so it does
	// not try to start the child immediately; after twenty seconds it does.
	fx.srv.coordinatorSuperviseOnce(context.Background())
	if state, detail := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentFailed || detail != coordinatorAgentNotRunningDetail {
		t.Fatalf("state during backoff = %q %q, want failed %q", state, detail, coordinatorAgentNotRunningDetail)
	}
	fx.now = fx.now.Add(21 * time.Second)
	fx.srv.coordinatorSuperviseOnce(context.Background())
	_ = svc
	if state, detail := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentRunning || detail != "" {
		t.Fatalf("agent state after retry = %q %q, want running", state, detail)
	}
	fresh := fx.child(workDir)
	if fresh == old {
		t.Fatal("a fresh child was not built after the old one died")
	}
	if resumes := fresh.calls("session/resume"); len(resumes) != 1 {
		t.Fatalf("session/resume sent %d times on the fresh child, want 1", len(resumes))
	}
	if news := fresh.calls("session/new"); len(news) != 0 {
		t.Fatalf("session/new sent %d times on the fresh child, want 0", len(news))
	}
}

// TestCoordinatorAgentBoundsAdditionalDirectories pins that the session is
// opened with at most eight additional directories however many projects the
// task's scope holds: session/new refuses more, so a nine-project host would
// otherwise never open a session.
func TestCoordinatorAgentBoundsAdditionalDirectories(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	for i := 0; i < 9; i++ {
		if err := fx.ws.AddProject(t.TempDir()); err != nil {
			t.Fatalf("register extra project %d: %v", i, err)
		}
	}
	task := fx.primary()
	if got := len(fx.srv.coordinatorScopedProjects(task)); got < 9 {
		t.Fatalf("scoped projects = %d, want at least 9 so the cap is exercised", got)
	}
	dirs := fx.srv.coordinatorAgentAdditionalDirectories(task)
	if len(dirs) != coordinatorMaxAdditionalDirectories {
		t.Fatalf("additional directories = %d, want %d", len(dirs), coordinatorMaxAdditionalDirectories)
	}
	if !sort.StringsAreSorted(dirs) {
		t.Fatalf("additional directories = %v, want a stable sorted order", dirs)
	}
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure with many projects: %v", err)
	}
	child := fx.child(fx.workDir(task.ID))
	news := child.calls("session/new")
	if len(news) != 1 {
		t.Fatalf("session/new sent %d times, want 1", len(news))
	}
	params := paramsOf(t, news[0])
	got, _ := params["additionalDirectories"].([]any)
	if len(got) != coordinatorMaxAdditionalDirectories {
		t.Fatalf("session/new additionalDirectories = %d, want %d", len(got), coordinatorMaxAdditionalDirectories)
	}
	if state, detail := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentRunning || detail != "" {
		t.Fatalf("agent state = %q %q, want running", state, detail)
	}
}

// TestWatcherDetailReadDoesNotRaceItsWrite runs the home header's and the
// pass's read of the watch's detail against the writer the watch's budget-held
// send runs. The read once sat after the unlock the recorded state needed, and
// -race flagged the pair; a pass that reports "Watching, but over budget" and
// a home read arriving together must not be that pair again (MA-3).
func TestWatcherDetailReadDoesNotRaceItsWrite(t *testing.T) {
	fx := newWatcherFixture(t)
	fx.watchConversation()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatal(err)
	}
	tasks, err := svc.store.List()
	if err != nil {
		fx.t.Fatal(err)
	}
	var task contract.CoordinatorTask
	for _, candidate := range tasks {
		if candidate.Primary {
			task = candidate
		}
	}
	svc.coordinatorAgentRunning(task.ID)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for n := 0; n < 64; n++ {
			fx.srv.coordinatorWatcherDetail("Watching, but over budget")
		}
	}()
	go func() {
		defer wg.Done()
		for n := 0; n < 64; n++ {
			if state, _ := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentRunning {
				t.Errorf("agent state mid-flight = %q, want the running agent still reported", state)
			}
		}
	}()
	wg.Wait()
	if state, detail := fx.srv.coordinatorAgentState(task.ID); state != contract.CoordinatorAgentRunning || detail != "Watching, but over budget" {
		t.Fatalf("agent state after the exchanges = %q %q, want running with the watch's sentence", state, detail)
	}
}

// watchFixture prepares the coordinator fixture with the host's primary
// conversation started, and returns its task, session and child.
func (fx *coordinatorAgentFixture) watchFixture(t *testing.T) (contract.CoordinatorTask, string, *fakeProjectChild, *projectChild) {
	t.Helper()
	task := fx.primary()
	if err := fx.srv.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	current, err := svc.store.Get(task.ID)
	if err != nil {
		t.Fatalf("read the task: %v", err)
	}
	if current.SessionID == "" {
		t.Fatal("the primary task has no session after the agent opened")
	}
	workDir := fx.workDir(task.ID)
	pc := fx.f.projectChild(workDir)
	if pc == nil {
		t.Fatal("no project child was built for the primary task")
	}
	return current, current.SessionID, fx.child(workDir), pc
}

// readThreadList reads GET /api/threads, failing the test when it does not
// answer 200.
func (fx *coordinatorAgentFixture) readThreadList(t *testing.T) contract.ThreadList {
	t.Helper()
	rec := doReq(t, fx.srv, http.MethodGet, "/api/threads", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/threads = %d %s", rec.Code, rec.Body.String())
	}
	var list contract.ThreadList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode thread list: %v (%s)", err, rec.Body.String())
	}
	return list
}

// TestThreadListCarriesWhatFactoryWatchWaitsFor proves GET /api/threads names
// the request parked on Factory watch's session, and drops it once answered.
func TestThreadListCarriesWhatFactoryWatchWaitsFor(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	_, sessionID, child, pc := fx.watchFixture(t)
	acceptAsks(pc.reg, sessionID)

	child.request("ask-watch", "session/request_permission", map[string]any{
		"sessionId":  sessionID,
		"toolCallId": "call-watch",
		"toolName":   "mcp.marshal-studio.factory_act",
		"reason":     "Retry *Example* with 2 more rounds",
	})
	var list contract.ThreadList
	waitFor(t, 5*time.Second, "the thread list to carry the parked request", func() bool {
		list = fx.readThreadList(t)
		return list.Watch != nil
	})
	if list.Watch.SessionID != sessionID {
		t.Fatalf("watch session = %q, want %q", list.Watch.SessionID, sessionID)
	}
	if list.Watch.Pending.Kind != contract.PendingApproval || list.Watch.Pending.ID != "call-watch" {
		t.Fatalf("watch pending = %+v, want the parked approval call-watch", list.Watch.Pending)
	}

	rec := doReq(t, fx.srv, http.MethodPost, "/api/permissions/call-watch?sessionId="+sessionID,
		contract.Decision{Approved: true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST the answer = %d %s", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, "the thread list to drop the answered request", func() bool {
		return fx.readThreadList(t).Watch == nil
	})
}

// TestThreadListWithoutFactoryWatchHasNoWatch proves a daemon with no running
// primary child answers no watch, and starts no child to find out.
func TestThreadListWithoutFactoryWatchHasNoWatch(t *testing.T) {
	// The home worker starts the primary task's child on its own first pass,
	// whenever that comes. Without it, a child built here was built by the read.
	fx := newCoordinatorAgentFixture(t, noCoordinatorWorker{})
	task := fx.primary()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	if _, err := svc.store.SetTaskSession(task.ID, "session-watch-unstarted"); err != nil {
		t.Fatalf("set the task session: %v", err)
	}

	list := fx.readThreadList(t)
	if list.Watch != nil {
		t.Fatalf("a watch was reported with no running child: %+v", list.Watch)
	}
	fx.mu.Lock()
	built := len(fx.children)
	fx.mu.Unlock()
	if built != 0 {
		t.Fatalf("reading the thread list started %d project child(ren)", built)
	}
}

// threadsDeltas counts the "threads" deltas on the fleet stream.
func threadsDeltas(f *Fleet) int {
	n := 0
	for _, e := range f.fleetLog.Tail(fleetStreamKey) {
		var d struct {
			Kind contract.DeltaKind `json:"kind"`
		}
		if json.Unmarshal(e.Data, &d) == nil && d.Kind == contract.DeltaThreads {
			n++
		}
	}
	return n
}

// TestFactoryWatchWaitIsAnnounced proves parking and clearing the request each
// announce one threads delta, and a started turn announces none.
func TestFactoryWatchWaitIsAnnounced(t *testing.T) {
	fx := newCoordinatorAgentFixture(t)
	_, sessionID, child, pc := fx.watchFixture(t)
	acceptAsks(pc.reg, sessionID)

	before := threadsDeltas(fx.f)
	child.request("ask-watch", "session/request_permission", map[string]any{
		"sessionId":  sessionID,
		"toolCallId": "call-watch",
	})
	waitFor(t, 5*time.Second, "the parked request", func() bool {
		return fx.readThreadList(t).Watch != nil
	})
	if got := threadsDeltas(fx.f); got != before+1 {
		t.Fatalf("threads deltas after parking = %d, want %d", got-before, 1)
	}

	afterPark := threadsDeltas(fx.f)
	rec := doReq(t, fx.srv, http.MethodPost, "/api/permissions/call-watch?sessionId="+sessionID,
		contract.Decision{Approved: true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST the answer = %d %s", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, "the cleared request", func() bool {
		return fx.readThreadList(t).Watch == nil
	})
	waitFor(t, 5*time.Second, "the clear announcement", func() bool {
		return threadsDeltas(fx.f) == afterPark+1
	})

	// A turn that starts and is still running announces no threads delta.
	release := make(chan struct{})
	child.mu.Lock()
	child.hold = func(method string, _ json.RawMessage) <-chan struct{} {
		if method == "session/prompt" {
			return release
		}
		return nil
	}
	child.mu.Unlock()
	afterClear := threadsDeltas(fx.f)
	prompted := make(chan error, 1)
	go func() { prompted <- pc.reg.Prompt(context.Background(), sessionID, "hello") }()
	waitFor(t, 5*time.Second, "the turn to start", func() bool {
		return len(child.calls("session/prompt")) > 0
	})
	if got := threadsDeltas(fx.f); got != afterClear {
		t.Fatalf("a started turn emitted %d threads delta(s), want none", got-afterClear)
	}
	close(release)
	select {
	case <-prompted:
	case <-time.After(5 * time.Second):
		t.Fatal("the prompt did not finish after its hold was released")
	}
}
