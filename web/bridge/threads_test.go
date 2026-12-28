package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// threadFixture is a daemon with two registered projects, a fake project child
// per root and a fake control child, whose coordinator worker the test drives
// pass by pass.
type threadFixture struct {
	t   *testing.T
	f   *Fleet
	ws  *Workspace
	srv *Server
	ctl *fakeAgent

	rootA, rootB       string
	projectA, projectB string
	// now is read by the fleet's clock from delivery goroutines and moved by the
	// test, so it is kept under nowMu and moved through advanceNow.
	nowMu sync.Mutex
	now   time.Time

	mu       sync.Mutex
	children map[string]*fakeProjectChild
	failures map[string]error
}

func newThreadFixture(t *testing.T) *threadFixture {
	t.Helper()
	fx := &threadFixture{
		t:        t,
		now:      time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC),
		children: map[string]*fakeProjectChild{},
		failures: map[string]error{},
	}
	fx.f = testFleet(t)
	fx.f.clock = fx.clockNow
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
	fx.ctl = newFakeAgent()
	fx.ctl.results["session/list"] = listing()
	fx.f.newControl = func() (*Child, error) { return &Child{Transport: fx.ctl}, nil }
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
	fx.srv = NewServer(fx.f, noCoordinatorWorker{})
	fx.srv.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	return fx
}

// clockNow is the fleet's clock: it reads the fixture's time under the same
// lock advanceNow writes it with.
func (fx *threadFixture) clockNow() time.Time {
	fx.nowMu.Lock()
	defer fx.nowMu.Unlock()
	return fx.now
}

// advanceNow moves the fixture's clock forward by d.
func (fx *threadFixture) advanceNow(d time.Duration) {
	fx.nowMu.Lock()
	fx.now = fx.now.Add(d)
	fx.nowMu.Unlock()
}

func (fx *threadFixture) child(root string) *fakeProjectChild {
	fx.t.Helper()
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fake := fx.children[filepath.Clean(root)]
	if fake == nil {
		fx.t.Fatalf("no fake child was built for %s", root)
	}
	return fake
}

func (fx *threadFixture) failRoot(root string, err error) {
	fx.mu.Lock()
	fx.failures[filepath.Clean(root)] = err
	fx.mu.Unlock()
}

func (fx *threadFixture) store() *threadStore {
	fx.t.Helper()
	svc, err := fx.srv.threadAvailable()
	if err != nil {
		fx.t.Fatalf("threads unavailable: %v", err)
	}
	return svc.store
}

func (fx *threadFixture) createThread(projectID, text, requestID string) threadRecord {
	fx.t.Helper()
	rec, created, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: projectID,
		Message:   contract.PromptRequest{RequestID: requestID, Text: text},
	}, nil)
	if err != nil || !created {
		fx.t.Fatalf("create thread = (%+v, %v, %v)", rec, created, err)
	}
	return rec
}

func (fx *threadFixture) workDir(id string) string {
	fx.t.Helper()
	return fx.store().WorkDir(id)
}

func promptText(t *testing.T, params string) string {
	t.Helper()
	body := paramsOf(t, params)
	for _, key := range []string{"prompt", "blocks"} {
		if blocks, ok := body[key].([]any); ok && len(blocks) > 0 {
			if first, ok := blocks[0].(map[string]any); ok {
				if text, _ := first["text"].(string); text != "" {
					return text
				}
			}
		}
	}
	if text, _ := body["text"].(string); text != "" {
		return text
	}
	return ""
}

// TestRestartKeepsAdditionalDirectories pins that a child restart resumes every
// tracked session with the additional directories it was opened with.
func TestRestartKeepsAdditionalDirectories(t *testing.T) {
	fake := newFakeAgent()
	child := &Child{Transport: fake}
	if err := child.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	t.Cleanup(child.Stop)
	reg := NewRegistry(child)
	ctx := ctlContext(t)
	if _, err := reg.NewWithAdditionalDirectories(ctx, AgentPath("/work"), "", []string{"/a", "/b"}); err != nil {
		t.Fatalf("NewWithAdditionalDirectories: %v", err)
	}
	child.OnRestart()
	waitFor(t, 5*time.Second, "the restart's session/resume", func() bool {
		return len(fake.calls("session/resume")) > 0
	})
	params := paramsOf(t, fake.calls("session/resume")[0])
	raw, _ := params["additionalDirectories"].([]any)
	got := make([]string, 0, len(raw))
	for _, item := range raw {
		s, _ := item.(string)
		got = append(got, s)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "/a,/b" {
		t.Fatalf("session/resume additionalDirectories = %v, want [/a /b]", got)
	}
}

// TestThreadChildIsNotAProject pins that with a thread's child running the
// session index and the project list never name its folder.
func TestThreadChildIsNotAProject(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	fx.child(workDir)
	waitFor(t, 5*time.Second, "the thread's child to open a session", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/new")) == 1
	})
	pc := fx.f.projectChild(workDir)
	if pc == nil || !pc.thread || pc.coordinator {
		t.Fatalf("project child for the thread = %+v, want a thread child", pc)
	}
	for _, child := range fx.f.projectChildren() {
		if filepath.Clean(child.Root) == filepath.Clean(workDir) {
			t.Fatalf("projectChildren() names the thread's folder: %+v", child)
		}
	}
	index := fx.f.SessionIndex(ctx, "")
	for _, group := range index.Projects {
		if filepath.Clean(group.Root) == filepath.Clean(workDir) {
			t.Fatalf("SessionIndex() names the thread's folder: %+v", group)
		}
	}
	// The child carries --thread: the planning role, not the project role.
	fx.f.newProjectChild = nil
	built, err := fx.f.projectChildForRoot(workDir, "/state/v/t.sock")
	if err != nil {
		t.Fatalf("projectChildForRoot(thread): %v", err)
	}
	if !strings.Contains(strings.Join(built.Args, " "), "--thread") {
		t.Errorf("thread child args = %v, want --thread", built.Args)
	}
	if pc, _ := fx.f.projectChildFor(t.Context(), workDir); pc != nil && pc.reg != nil && pc.reg.ClientTrust {
		t.Error("thread child has ClientTrust true; the daemon opens its session with nobody to answer trust")
	}
}

// TestThreadChildLingers pins that with its last session closed the thread's
// child is stopped by its linger, and the primary conversation's child is not.
func TestThreadChildLingers(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	primary, _, err := svc.store.EnsurePrimary()
	if err != nil {
		t.Fatalf("EnsurePrimary: %v", err)
	}
	if err := fx.srv.coordinatorAgentEnsure(ctx, primary); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	primaryDir, err := svc.store.WorkDir(primary.ID)
	if err != nil {
		t.Fatalf("WorkDir(primary): %v", err)
	}
	primaryChild := fx.child(primaryDir)

	rec := fx.createThread(fx.projectA, "hello", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the thread's session", func() bool {
		current, err := fx.store().Get(rec.ID)
		if err != nil || current.SessionID == "" {
			return false
		}
		pc := fx.f.projectChild(workDir)
		if pc == nil {
			return false
		}
		pc.mu.Lock()
		reg := pc.reg
		pc.mu.Unlock()
		return reg != nil && reg.tracked(current.SessionID)
	})
	threadChild := fx.child(workDir)
	current, _ := fx.store().Get(rec.ID)
	pc := fx.f.projectChild(workDir)
	pc.mu.Lock()
	reg := pc.reg
	pc.mu.Unlock()
	if err := reg.Close(ctx, current.SessionID); err != nil {
		t.Fatalf("close the thread session: %v", err)
	}
	// The sweep's own re-arm is what a child left with no session gets.
	fx.f.sweepIdleSessions(ctx, fx.now)
	threadChild.waitStopped(t, 2*time.Second)
	time.Sleep(150 * time.Millisecond)
	if primaryChild.wasStopped() {
		t.Fatal("the primary conversation's child was stopped with the thread's")
	}
}

// TestThreadSessionClosesAfterTenMinutes pins that a thread's session is kept
// at nine minutes and closed at eleven, whatever the project timeout is, while
// a project's own session follows the project timeout.
func TestThreadSessionClosesAfterTenMinutes(t *testing.T) {
	for _, projectTimeout := range []time.Duration{0, 30 * time.Minute} {
		t.Run(projectTimeout.String(), func(t *testing.T) {
			fx := newThreadFixture(t)
			fx.f.SetIdleSessionTimeout(projectTimeout)
			ctx := ctlContext(t)
			rec := fx.createThread(fx.projectA, "hello", "req-1")
			fx.srv.threadDeliver(ctx, rec.ID)
			workDir := fx.workDir(rec.ID)
			waitFor(t, 5*time.Second, "the thread's session", func() bool {
				current, err := fx.store().Get(rec.ID)
				if err != nil || current.SessionID == "" {
					return false
				}
				pc := fx.f.projectChild(workDir)
				if pc == nil {
					return false
				}
				pc.mu.Lock()
				reg := pc.reg
				pc.mu.Unlock()
				return reg != nil && reg.tracked(current.SessionID)
			})
			current, _ := fx.store().Get(rec.ID)
			threadChild := fx.child(workDir)
			threadChild.fakeAgent.mu.Lock()
			threadChild.results["session/status"] = map[string]any{}
			threadChild.fakeAgent.mu.Unlock()
			pc := fx.f.projectChild(workDir)
			pc.mu.Lock()
			threadReg := pc.reg
			pc.mu.Unlock()
			waitFor(t, 5*time.Second, "the thread's turn to end", func() bool {
				info, ok := threadReg.lookup(current.SessionID)
				return ok && !info.Busy
			})

			// A project's own session, on a project child following idleTimeout.
			projectPC, err := fx.f.projectChildFor(ctx, fx.rootA)
			if err != nil {
				t.Fatalf("projectChildFor(project): %v", err)
			}
			projectFake := fx.child(fx.rootA)
			projectFake.fakeAgent.mu.Lock()
			projectFake.results["session/status"] = map[string]any{}
			projectFake.fakeAgent.mu.Unlock()
			projectPC.reg.track("proj-s", AgentPath(fx.rootA))

			now := fx.now
			setIdleLastActive(t, threadReg, current.SessionID, now.Add(-9*time.Minute))
			setIdleLastActive(t, projectPC.reg, "proj-s", now.Add(-11*time.Minute))
			fx.f.sweepIdleSessions(ctx, now)
			if !threadReg.sessionTracked(current.SessionID) {
				t.Fatal("the thread's session was closed at nine minutes")
			}

			setIdleLastActive(t, threadReg, current.SessionID, now.Add(-11*time.Minute))
			closed := fx.f.sweepIdleSessions(ctx, now)
			if threadReg.sessionTracked(current.SessionID) {
				t.Fatalf("the thread's session was not closed at eleven minutes (closed %v)", closed)
			}
			if projectTimeout <= 0 {
				if !projectPC.reg.sessionTracked("proj-s") {
					t.Fatal("a zero project timeout closed the project's session")
				}
			} else if !projectPC.reg.sessionTracked("proj-s") {
				t.Fatal("a 30-minute project timeout closed the session at eleven minutes")
			}
			if projectTimeout > 0 {
				setIdleLastActive(t, projectPC.reg, "proj-s", now.Add(-31*time.Minute))
				closed = fx.f.sweepIdleSessions(ctx, now)
				if projectPC.reg.sessionTracked("proj-s") {
					t.Fatalf("the project's session was not closed past its own timeout (closed %v)", closed)
				}
			}
		})
	}
}

// TestThreadEnrollsAsItself pins that enrolling with a thread's working
// directory binds to the thread while it is open, with its first project and
// no coordinator task, and refuses another session's claim on that root.
func TestThreadEnrollsAsItself(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the thread's session", func() bool {
		current, err := fx.store().Get(rec.ID)
		return err == nil && current.SessionID != ""
	})
	current, _ := fx.store().Get(rec.ID)
	resp, err := fx.srv.enrollMarshalSession(MarshalEnrollmentRequest{
		ProjectRoot: fx.workDir(rec.ID),
		SessionID:   current.SessionID,
	})
	if err != nil {
		t.Fatalf("enrollMarshalSession: %v", err)
	}
	if resp.State != marshalStateConnected || resp.Token == "" {
		t.Fatalf("enrollment = %+v, want connected with a credential", resp)
	}
	if resp.ProjectID != fx.projectA || resp.SessionID != current.SessionID {
		t.Fatalf("enrollment = %+v, want project %s session %s", resp, fx.projectA, current.SessionID)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+resp.Token)
	principal, ok := fx.srv.authenticateMCPPrincipal(req)
	if !ok || !principal.Builtin {
		t.Fatalf("thread credential did not authenticate as built-in: %+v", principal)
	}
	if principal.Binding.ThreadID != rec.ID || principal.Binding.CoordinatorTaskID != "" {
		t.Fatalf("thread binding = %+v, want thread %s and no coordinator task", principal.Binding, rec.ID)
	}
	if _, err := fx.srv.enrollMarshalSession(MarshalEnrollmentRequest{
		ProjectRoot: fx.workDir(rec.ID),
		SessionID:   "another-session",
	}); !errors.Is(err, errMarshalEnrollmentRefused) {
		t.Fatalf("another session's enrollment = %v, want refusal", err)
	}
}

// TestThreadDeliversItsFirstMessage pins that one session/new opens with the
// project's root as an additional directory, the options are set before the
// prompt, and exactly one prompt is sent.
func TestThreadDeliversItsFirstMessage(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec, created, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Options:   map[string]string{"effort": "high", "model": "model-a"},
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}, nil)
	if err != nil || !created {
		t.Fatalf("Create = (%+v, %v, %v)", rec, created, err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	child := fx.child(workDir)
	news := child.calls("session/new")
	if len(news) != 1 {
		t.Fatalf("session/new sent %d times, want 1", len(news))
	}
	params := paramsOf(t, news[0])
	if got, _ := params["cwd"].(string); filepath.Clean(got) != filepath.Clean(workDir) {
		t.Errorf("session/new cwd = %v, want %s", params["cwd"], workDir)
	}
	raw, _ := params["additionalDirectories"].([]any)
	var dirs []string
	for _, item := range raw {
		s, _ := item.(string)
		dirs = append(dirs, s)
	}
	if len(dirs) != 1 || filepath.Clean(dirs[0]) != filepath.Clean(fx.rootA) {
		t.Fatalf("additionalDirectories = %v, want [%s]", dirs, fx.rootA)
	}
	optionCalls := child.calls("session/set_agent_option")
	if len(optionCalls) != 2 {
		t.Fatalf("session/set_agent_option sent %d times, want 2", len(optionCalls))
	}
	first := paramsOf(t, optionCalls[0])
	if first["id"] != "model" || first["value"] != "model-a" {
		t.Fatalf("first agent option = %v, want model before effort", first)
	}
	second := paramsOf(t, optionCalls[1])
	if second["id"] != "effort" || second["value"] != "high" {
		t.Fatalf("second agent option = %v", second)
	}
	prompt := paramsOf(t, child.calls("session/prompt")[0])
	if got := prompt["sessionId"]; got != "s-1" {
		t.Fatalf("prompt sessionId = %v, want s-1", got)
	}
	if got := promptText(t, child.calls("session/prompt")[0]); got != "hello" {
		t.Fatalf("prompt text = %q, want hello", got)
	}
	// The options are cleared after they were applied and the message cleared.
	waitFor(t, 5*time.Second, "the message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	current, _ := fx.store().Get(rec.ID)
	if len(current.Options) != 0 {
		t.Fatalf("options still stored after delivery: %v", current.Options)
	}
	if current.SessionID != "s-1" {
		t.Fatalf("stored session = %q, want s-1", current.SessionID)
	}
}

// TestThreadResumesAfterTheDaemonRestarts pins that a new server over the same
// state directory resumes the stored session for the next message and opens no
// other.
func TestThreadResumesAfterTheDaemonRestarts(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	// The first daemon is gone, so it delivers nothing more: here it is still in
	// this process, and the turn that ended may yet look for the next message.
	gone, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatalf("threads unavailable: %v", err)
	}
	defer gone.lockThread(rec.ID)()
	// The child is gone with the daemon that ran it.
	pc := fx.f.projectChild(workDir)
	pc.stop()
	fx.f.forgetProjectChild(pc)

	restarted := NewServer(fx.f, noCoordinatorWorker{})
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	svc, err := restarted.threadAvailable()
	if err != nil {
		t.Fatalf("threads unavailable: %v", err)
	}
	if err := svc.store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	restarted.threadPass(ctx)
	waitFor(t, 5*time.Second, "the second prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	fresh := fx.child(workDir)
	resumes := fresh.calls("session/resume")
	if len(resumes) != 1 {
		t.Fatalf("session/resume sent %d times after a restart, want 1", len(resumes))
	}
	if got := paramsOf(t, resumes[0])["sessionId"]; got != "s-1" {
		t.Fatalf("session/resume sessionId = %v, want s-1", got)
	}
	if got := len(fresh.calls("session/new")); got != 0 {
		t.Fatalf("a restart opened %d new sessions, want none", got)
	}
}

// TestThreadMessageSurvivesACrashBeforeDispatch pins that a store left with a
// waiting message and no receipt sends it once after a restart.
func TestThreadMessageSurvivesACrashBeforeDispatch(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")

	restarted := NewServer(fx.f, noCoordinatorWorker{})
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	restarted.threadPass(ctx)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the waiting message", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	waitFor(t, 5*time.Second, "the message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	restarted.threadPass(ctx)
	time.Sleep(100 * time.Millisecond)
	if got := len(fx.child(workDir).calls("session/prompt")); got != 1 {
		t.Fatalf("session/prompt sent %d times after a pass with no waiting message, want 1", got)
	}
}

// TestThreadMessageIsNotSentTwice pins that a store left with a waiting message
// and a receipt that says it was dispatched sends nothing, and clears it.
func TestThreadMessageIsNotSentTwice(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	waitFor(t, 5*time.Second, "the message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	// Put the same message back as a crash left it, with its receipt present.
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-1", Text: "first"}); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the repeated message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	if got := len(fx.child(workDir).calls("session/prompt")); got != 1 {
		t.Fatalf("session/prompt sent %d times, want 1", got)
	}
}

// TestThreadStartsAgainWhenTheSessionIsGone pins that a lost session starts a
// new one, the first prompt carries the earlier messages and the second does
// not.
func TestThreadStartsAgainWhenTheSessionIsGone(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	waitFor(t, 5*time.Second, "the first message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	child := fx.child(workDir)
	child.mu.Lock()
	child.refusals = map[string]*childError{
		"session/resume": {Code: rpcServerError, Message: "unknown session: s-1"},
	}
	child.mu.Unlock()
	pc := fx.f.projectChild(workDir)
	pc.mu.Lock()
	reg := pc.reg
	pc.mu.Unlock()
	current, _ := fx.store().Get(rec.ID)
	reg.forget(current.SessionID)

	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending second: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the second prompt", func() bool {
		return len(child.calls("session/prompt")) == 2
	})
	current, _ = fx.store().Get(rec.ID)
	if current.RestartedAt == nil {
		t.Fatal("RestartedAt was not set when the session was replaced")
	}
	if current.SessionID == "s-1" || current.SessionID == "" {
		t.Fatalf("stored session = %q, want the replacement", current.SessionID)
	}
	second := promptText(t, child.calls("session/prompt")[1])
	if !strings.Contains(second, threadRestartNotice) {
		t.Fatalf("the first prompt after a restart = %q, want the restart notice", second)
	}
	if !strings.Contains(second, "- first") {
		t.Fatalf("the first prompt after a restart = %q, want the earlier messages", second)
	}
	if !strings.HasSuffix(second, "second") {
		t.Fatalf("the first prompt after a restart = %q, want the new message", second)
	}
	waitFor(t, 5*time.Second, "the second message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-3", Text: "third"}); err != nil {
		t.Fatalf("PutPending third: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the third prompt", func() bool {
		return len(child.calls("session/prompt")) == 3
	})
	third := promptText(t, child.calls("session/prompt")[2])
	if strings.Contains(third, threadRestartNotice) {
		t.Fatalf("the second prompt after a restart = %q, want no restart notice", third)
	}
	if third != "third" {
		t.Fatalf("third prompt = %q, want third", third)
	}
}

// TestThreadKeepsAMessageItCouldNotDeliver pins that a child that fails to
// start leaves the message waiting and the thread failed with the reason; when
// it starts, the message goes.
func TestThreadKeepsAMessageItCouldNotDeliver(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	workDir := fx.workDir(rec.ID)
	failure := errors.New("the thread child could not start")
	fx.failRoot(workDir, failure)
	fx.srv.threadPass(ctx)
	current, _ := fx.store().Get(rec.ID)
	if current.Failure == "" || !strings.Contains(current.Failure, failure.Error()) {
		t.Fatalf("failure = %q, want the start's reason", current.Failure)
	}
	if msg, ok, err := fx.store().Pending(rec.ID); err != nil || !ok || msg.RequestID != "req-1" {
		t.Fatalf("pending after a failed start = (%+v, %v, %v), want it waiting", msg, ok, err)
	}
	view := fx.srv.threadView(current)
	if view.State != contract.ThreadFailed || view.Line != threadFailureWords(current.Failure) {
		t.Fatalf("view state = %q line %q, want failed with the reason", view.State, view.Line)
	}

	fx.failRoot(workDir, nil)
	fx.advanceNow(6 * time.Second)
	fx.srv.threadPass(ctx)
	waitFor(t, 5*time.Second, "the waiting message to go", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	waitFor(t, 5*time.Second, "the message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	current, _ = fx.store().Get(rec.ID)
	if current.Failure != "" {
		t.Fatalf("failure after delivery = %q, want empty", current.Failure)
	}
}

// TestThreadRefusesAReusedRequestID pins that a message reusing a request ID
// that a receipt already holds for different text is recorded as failed and
// dropped, never silently treated as delivered or added to the recent list.
func TestThreadRefusesAReusedRequestID(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	waitFor(t, 5*time.Second, "the first message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-1", Text: "different"}); err != nil {
		t.Fatalf("PutPending reused id: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the refused message to drop", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	current, _ := fx.store().Get(rec.ID)
	if current.Failure == "" {
		t.Fatal("failure was not recorded for the reused request id")
	}
	if view := fx.srv.threadView(current); view.State != contract.ThreadFailed || view.Line != threadFailureWords(current.Failure) {
		t.Fatalf("view = %q %q, want failed with the reason", view.State, view.Line)
	}
	recent, err := fx.store().Recent(rec.ID)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	for _, line := range recent {
		if strings.Contains(line, "different") {
			t.Fatalf("recent = %q, want the undelivered text left out", recent)
		}
	}
	if got := len(fx.child(workDir).calls("session/prompt")); got != 1 {
		t.Fatalf("session/prompt sent %d times, want 1", got)
	}
}

// TestThreadRetriedNoticedMessageStaysHealthy pins that a repeated send of the
// message that carried the restart notice is proven delivered by the receipt
// and clears quietly, without failing the thread.
func TestThreadRetriedNoticedMessageStaysHealthy(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	waitFor(t, 5*time.Second, "the first message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	child := fx.child(workDir)
	child.mu.Lock()
	child.refusals = map[string]*childError{
		"session/resume": {Code: rpcServerError, Message: "unknown session: s-1"},
	}
	child.mu.Unlock()
	pc := fx.f.projectChild(workDir)
	pc.mu.Lock()
	reg := pc.reg
	pc.mu.Unlock()
	current, _ := fx.store().Get(rec.ID)
	reg.forget(current.SessionID)

	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending second: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the second message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok && len(child.calls("session/prompt")) == 2
	})
	// The person's client retries the same message under the same request ID.
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending retry: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the retried message to drop", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	current, _ = fx.store().Get(rec.ID)
	if current.Failure != "" {
		t.Fatalf("failure after the retry = %q, want empty", current.Failure)
	}
	if view := fx.srv.threadView(current); view.State == contract.ThreadFailed {
		t.Fatalf("view state = %q, want not failed", view.State)
	}
	if got := len(child.calls("session/prompt")); got != 2 {
		t.Fatalf("session/prompt sent %d times, want 2", got)
	}
}

// TestThreadRetriedNoticedMessageAfterALaterMessageStaysHealthy pins that the
// notice proof does not depend on the recent list: a duplicate of the noticed
// message that arrives after a later message was delivered still resolves
// quietly.
func TestThreadRetriedNoticedMessageAfterALaterMessageStaysHealthy(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	child := fx.child(workDir)
	child.mu.Lock()
	child.refusals = map[string]*childError{
		"session/resume": {Code: rpcServerError, Message: "unknown session: s-1"},
	}
	child.mu.Unlock()
	pc := fx.f.projectChild(workDir)
	pc.mu.Lock()
	reg := pc.reg
	pc.mu.Unlock()
	current, _ := fx.store().Get(rec.ID)
	reg.forget(current.SessionID)

	// The noticed message, then a later message.
	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending noticed: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the noticed message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok && len(child.calls("session/prompt")) == 2
	})
	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-3", Text: "third"}); err != nil {
		t.Fatalf("PutPending later: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the later message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok && len(child.calls("session/prompt")) == 3
	})
	// The person's client retries the noticed message after the later one.
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending retry: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the retried message to resolve", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	current, _ = fx.store().Get(rec.ID)
	if current.Failure != "" {
		t.Fatalf("failure after the retry = %q, want empty", current.Failure)
	}
	if got := len(child.calls("session/prompt")); got != 3 {
		t.Fatalf("session/prompt sent %d times, want 3", got)
	}
}

// TestThreadNoticedMessageResentTwiceStaysHealthy pins that a stored noticed
// body is never rewritten for its request ID: two duplicate sends after a later
// message was delivered both resolve quietly, dispatch nothing, and leave the
// stored notice fields as they were.
func TestThreadNoticedMessageResentTwiceStaysHealthy(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	child := fx.child(workDir)
	child.mu.Lock()
	child.refusals = map[string]*childError{
		"session/resume": {Code: rpcServerError, Message: "unknown session: s-1"},
	}
	child.mu.Unlock()
	pc := fx.f.projectChild(workDir)
	pc.mu.Lock()
	reg := pc.reg
	pc.mu.Unlock()
	current, _ := fx.store().Get(rec.ID)
	reg.forget(current.SessionID)

	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending noticed: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the noticed message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok && len(child.calls("session/prompt")) == 2
	})
	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-3", Text: "third"}); err != nil {
		t.Fatalf("PutPending later: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the later message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok && len(child.calls("session/prompt")) == 3
	})
	stored, _ := fx.store().Get(rec.ID)
	if stored.NoticeRequestID != "req-2" || stored.NoticeText == "" || stored.NoticeSource == "" {
		t.Fatalf("stored notice fields = (%q, %q, %q), want all set for req-2",
			stored.NoticeRequestID, stored.NoticeText, stored.NoticeSource)
	}
	for i := 0; i < 2; i++ {
		if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
			t.Fatalf("PutPending retry %d: %v", i+1, err)
		}
		fx.srv.threadDeliver(ctx, rec.ID)
		waitFor(t, 5*time.Second, "the retried message to resolve", func() bool {
			_, ok, _ := fx.store().Pending(rec.ID)
			return !ok
		})
		current, _ = fx.store().Get(rec.ID)
		if current.Failure != "" {
			t.Fatalf("failure after retry %d = %q, want empty", i+1, current.Failure)
		}
		if current.NoticeRequestID != stored.NoticeRequestID ||
			current.NoticeText != stored.NoticeText ||
			current.NoticeSource != stored.NoticeSource {
			t.Fatalf("retry %d rewrote the stored notice fields", i+1)
		}
	}
	if got := len(child.calls("session/prompt")); got != 3 {
		t.Fatalf("session/prompt sent %d times, want 3", got)
	}
}

// TestThreadNoticedRequestIDReusedWithDifferentText pins that a noticed request
// ID reused with different content fails visibly, sends nothing, and never
// adds the undelivered text to the recent list.
func TestThreadNoticedRequestIDReusedWithDifferentText(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	child := fx.child(workDir)
	child.mu.Lock()
	child.refusals = map[string]*childError{
		"session/resume": {Code: rpcServerError, Message: "unknown session: s-1"},
	}
	child.mu.Unlock()
	pc := fx.f.projectChild(workDir)
	pc.mu.Lock()
	reg := pc.reg
	pc.mu.Unlock()
	current, _ := fx.store().Get(rec.ID)
	reg.forget(current.SessionID)

	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending noticed: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the noticed message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok && len(child.calls("session/prompt")) == 2
	})
	// The same request ID returns with different text.
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "different"}); err != nil {
		t.Fatalf("PutPending reused id: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the refused message to drop", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	current, _ = fx.store().Get(rec.ID)
	if current.Failure == "" {
		t.Fatal("failure was not recorded for the reused noticed request id")
	}
	if got := len(child.calls("session/prompt")); got != 2 {
		t.Fatalf("session/prompt sent %d times, want 2", got)
	}
	recent, err := fx.store().Recent(rec.ID)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	for _, line := range recent {
		if strings.Contains(line, "different") {
			t.Fatalf("recent = %q, want the undelivered text left out", recent)
		}
	}
}

// TestThreadDeliversStoredNoticeText pins that a crash after the notice fields
// were stored and before the send delivers exactly the stored text rather than
// rebuilding it from the recent list.
func TestThreadDeliversStoredNoticeText(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	// Force a restart so the next message is a noticed one, then store the
	// notice fields as a crash between the write and the send would leave them.
	restarted := fx.now.Add(time.Minute)
	if _, err := fx.store().Update(rec.ID, func(r *threadRecord) bool {
		r.RestartedAt = &restarted
		return true
	}); err != nil {
		t.Fatalf("Update restarted: %v", err)
	}
	msg := contract.PromptRequest{RequestID: "req-2", Text: "second"}
	if err := fx.store().PutPending(rec.ID, msg); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	const storedText = "This conversation was started again and its earlier turns are gone. The person's last messages were:\n- first\n\nsecond"
	source := sendFingerprint(contract.SendOperationPrompt, msg)
	if _, err := fx.store().Update(rec.ID, func(r *threadRecord) bool {
		r.NoticeRequestID = msg.RequestID
		r.NoticeText = storedText
		r.NoticeSource = source
		return true
	}); err != nil {
		t.Fatalf("Update notice fields: %v", err)
	}
	fx.advanceNow(time.Minute)
	fx.srv.threadDeliver(ctx, rec.ID)
	child := fx.child(workDir)
	waitFor(t, 5*time.Second, "the stored notice text to be sent", func() bool {
		return len(child.calls("session/prompt")) == 2
	})
	got := promptText(t, child.calls("session/prompt")[1])
	if got != storedText {
		t.Fatalf("sent text = %q, want the stored notice text", got)
	}
}

// TestThreadCancelledOpenLeavesNoFailure pins that a cancelled start is not
// recorded as a durable thread failure.
func TestThreadCancelledOpenLeavesNoFailure(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	canceled, cancel := context.WithCancel(ctlContext(t))
	cancel()
	if _, _, err := fx.srv.threadEnsure(canceled, rec); err == nil {
		t.Fatal("threadEnsure with a cancelled context succeeded, want an error")
	}
	current, err := fx.store().Get(rec.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if current.Failure != "" {
		t.Fatalf("failure after a cancelled open = %q, want empty", current.Failure)
	}
}

func TestThreadTakesItsTitleWhileAsking(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	reg, current, err := fx.srv.threadEnsure(ctx, rec)
	if err != nil {
		t.Fatalf("threadEnsure: %v", err)
	}
	parkQuestion(t, reg, current.SessionID, "q-1")
	fx.ctl.results["session/list"] = listing(map[string]any{
		"sessionId": current.SessionID,
		"title":     "Generated title",
	})
	fx.srv.threadPass(ctx)
	got, err := fx.store().Get(rec.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "Generated title" {
		t.Fatalf("title while asking = %q, want the generated title", got.Title)
	}
}

func TestThreadTitleWhileAskingNeverReplacesThePersonsTitle(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	if _, err := fx.store().Update(rec.ID, func(r *threadRecord) bool {
		r.Title = "The person's title"
		r.TitleByUser = true
		return true
	}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	reg, current, err := fx.srv.threadEnsure(ctx, rec)
	if err != nil {
		t.Fatalf("threadEnsure: %v", err)
	}
	parkQuestion(t, reg, current.SessionID, "q-1")
	fx.ctl.results["session/list"] = listing(map[string]any{
		"sessionId": current.SessionID,
		"title":     "Generated title",
	})
	fx.srv.threadPass(ctx)
	got, err := fx.store().Get(rec.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "The person's title" {
		t.Fatalf("title while asking = %q, want the person's title", got.Title)
	}
}

func TestThreadTitleIsReadOncePerRequest(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	reg, current, err := fx.srv.threadEnsure(ctx, rec)
	if err != nil {
		t.Fatalf("threadEnsure: %v", err)
	}
	parkQuestion(t, reg, current.SessionID, "q-1")
	fx.ctl.results["session/list"] = listing(map[string]any{
		"sessionId": current.SessionID,
		"title":     "Generated title",
	})
	fx.srv.threadPass(ctx)
	if got, _ := fx.store().Get(rec.ID); got.Title != "Generated title" {
		t.Fatalf("title after the first pass = %q, want the generated title", got.Title)
	}
	reads := len(fx.ctl.calls("session/list"))
	for i := 0; i < 3; i++ {
		fx.advanceNow(11 * time.Second)
		fx.srv.threadPass(ctx)
	}
	if got := len(fx.ctl.calls("session/list")); got != reads {
		t.Fatalf("session/list reads = %d after repeated passes, want %d", got, reads)
	}
}

func TestThreadWithoutATitleYetIsAskedAgain(t *testing.T) {
	fx := newThreadFixture(t)
	fx.f.listNow = fx.clockNow
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	reg, current, err := fx.srv.threadEnsure(ctx, rec)
	if err != nil {
		t.Fatalf("threadEnsure: %v", err)
	}
	parkQuestion(t, reg, current.SessionID, "q-1")
	fx.ctl.results["session/list"] = listing()
	fx.srv.threadPass(ctx)
	if got, _ := fx.store().Get(rec.ID); got.Title != "first" {
		t.Fatalf("title before a title was generated = %q, want the first line", got.Title)
	}
	fx.ctl.results["session/list"] = listing(map[string]any{
		"sessionId": current.SessionID,
		"title":     "Generated later",
	})
	fx.advanceNow(11 * time.Second)
	fx.srv.threadPass(ctx)
	got, err := fx.store().Get(rec.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "Generated later" {
		t.Fatalf("title after it was generated = %q, want Generated later", got.Title)
	}
}

// TestThreadTitleFollowsTheSession pins that the generated title replaces the
// first line, and never a title the person gave.
func TestThreadTitleFollowsTheSession(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "first line of the message", "req-1")
	fx.ctl.results["session/list"] = listing(map[string]any{
		"sessionId": "s-1",
		"title":     "Generated title",
	})
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the generated title", func() bool {
		current, err := fx.store().Get(rec.ID)
		return err == nil && current.Title == "Generated title"
	})

	if _, err := fx.store().Update(rec.ID, func(r *threadRecord) bool {
		r.Title = "The person's title"
		r.TitleByUser = true
		return true
	}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	fx.ctl.results["session/list"] = listing(map[string]any{
		"sessionId": "s-1",
		"title":     "Another generated title",
	})
	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the second turn to end", func() bool {
		current, err := fx.store().Get(rec.ID)
		return err == nil && current.ActiveAt.Equal(fx.now.UTC())
	})
	time.Sleep(100 * time.Millisecond)
	current, _ := fx.store().Get(rec.ID)
	if current.Title != "The person's title" {
		t.Fatalf("title after the session generated another = %q, want the person's title", current.Title)
	}
}

// addThreadRepo registers one project root as a git project whose intake names
// a bare origin, and clones the project folder at the origin's first commit.
func (fx *threadFixture) addThreadRepo(t *testing.T, root, repoID string) (origin, work string) {
	t.Helper()
	origin = newBareRepoFixture(t)
	work = t.TempDir()
	mustGit(t, "", "clone", origin, work)
	mustGit(t, work, "config", "user.email", "test@example.com")
	mustGit(t, work, "config", "user.name", "Test")
	mustGit(t, "", "clone", origin, root)
	if err := fx.ws.PutRepo(Repo{ID: repoID, URL: origin, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatalf("PutRepo: %v", err)
	}
	if err := fx.ws.PutProjectSettings(root, ProjectSettings{
		Intake: ProjectIntake{RepoID: repoID},
	}); err != nil {
		t.Fatalf("PutProjectSettings: %v", err)
	}
	return origin, work
}

func pushThreadCommit(t *testing.T, work, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(work, name), []byte("code\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, work, "add", name)
	mustGit(t, work, "commit", "-m", "add "+name)
	mustGit(t, work, "push", "origin", "main")
	return gitOut(t, work, "rev-parse", "HEAD")
}

func additionalDirsOf(t *testing.T, params string) []string {
	t.Helper()
	body := paramsOf(t, params)
	raw, _ := body["additionalDirectories"].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func threadChildCalls(t *testing.T, fx *threadFixture, workDir, method string) []string {
	t.Helper()
	fx.mu.Lock()
	child := fx.children[filepath.Clean(workDir)]
	fx.mu.Unlock()
	if child == nil {
		return nil
	}
	return child.calls(method)
}

func TestThreadSessionOpensOnTheCleanCopy(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	_, work := fx.addThreadRepo(t, fx.rootA, "repo-a")
	head := pushThreadCommit(t, work, "current.txt")
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the thread session", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/new")) > 0
	})
	dirs := additionalDirsOf(t, threadChildCalls(t, fx, workDir, "session/new")[0])
	if len(dirs) != 1 {
		t.Fatalf("additionalDirectories = %v, want one clean copy", dirs)
	}
	if dirs[0] == fx.rootA {
		t.Fatalf("additionalDirectories = %v, want a clean copy, not the project folder", dirs)
	}
	if !strings.Contains(dirs[0], head) {
		t.Fatalf("copy path %q, want it under commit %s", dirs[0], head)
	}
	if filepath.Base(dirs[0]) != filepath.Base(fx.rootA) {
		t.Fatalf("copy folder = %q, want %q", filepath.Base(dirs[0]), filepath.Base(fx.rootA))
	}
	if data, err := os.ReadFile(filepath.Join(dirs[0], "current.txt")); err != nil || string(data) != "code\n" {
		t.Fatalf("the copy lacks the current commit's file: %q, %v", data, err)
	}
}

func TestThreadResumeReadsTheLatestCommit(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	_, work := fx.addThreadRepo(t, fx.rootA, "repo-a")
	head1 := pushThreadCommit(t, work, "first.txt")
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first session", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/new")) > 0
	})
	firstDirs := additionalDirsOf(t, threadChildCalls(t, fx, workDir, "session/new")[0])
	if len(firstDirs) != 1 || !strings.Contains(firstDirs[0], head1) {
		t.Fatalf("first additionalDirectories = %v, want the copy of %s", firstDirs, head1)
	}
	pc := fx.f.projectChild(workDir)
	pc.stop()
	fx.f.forgetProjectChild(pc)

	head2 := pushThreadCommit(t, work, "second.txt")
	restarted := NewServer(fx.f, noCoordinatorWorker{})
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	svc, err := restarted.threadAvailable()
	if err != nil {
		t.Fatalf("threads unavailable: %v", err)
	}
	if err := svc.store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	restarted.threadPass(ctx)
	waitFor(t, 5*time.Second, "the resumed session", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/resume")) > 0
	})
	resumeDirs := additionalDirsOf(t, threadChildCalls(t, fx, workDir, "session/resume")[0])
	if len(resumeDirs) != 1 {
		t.Fatalf("resume additionalDirectories = %v, want one copy", resumeDirs)
	}
	if !strings.Contains(resumeDirs[0], head2) {
		t.Fatalf("resumed copy = %q, want the new commit %s", resumeDirs[0], head2)
	}
	if resumeDirs[0] == firstDirs[0] {
		t.Fatalf("resume reused %q, want the newer commit's copy", resumeDirs[0])
	}
	if data, err := os.ReadFile(filepath.Join(resumeDirs[0], "second.txt")); err != nil || string(data) != "code\n" {
		t.Fatalf("the resumed copy lacks the new commit's file: %q, %v", data, err)
	}
}

func TestThreadOnAnOutsideAgentKeepsTheProjectsFolder(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	_, work := fx.addThreadRepo(t, fx.rootA, "repo-a")
	pushThreadCommit(t, work, "current.txt")
	// The thread child must advertise that it can run external agents.
	orig := fx.f.newProjectChild
	fx.f.newProjectChild = func(root, socket string) (*Child, error) {
		child, err := orig(root, socket)
		if err == nil {
			fx.mu.Lock()
			fake := fx.children[filepath.Clean(root)]
			fx.mu.Unlock()
			if fake != nil {
				fake.fakeAgent.caps = map[string]any{"externalAgents": map[string]any{}}
			}
		}
		return child, err
	}
	rec, _, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "first"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the thread session", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/new")) > 0
	})
	dirs := additionalDirsOf(t, threadChildCalls(t, fx, workDir, "session/new")[0])
	if len(dirs) != 1 || dirs[0] != fx.rootA {
		t.Fatalf("additionalDirectories = %v, want the project's own folder %q", dirs, fx.rootA)
	}
}

func TestThreadStartsWhenNoCopyCanBeMade(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	origin, work := fx.addThreadRepo(t, fx.rootA, "repo-a")
	pushThreadCommit(t, work, "current.txt")
	if err := os.RemoveAll(origin); err != nil {
		t.Fatal(err)
	}
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the thread session", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/new")) > 0
	})
	dirs := additionalDirsOf(t, threadChildCalls(t, fx, workDir, "session/new")[0])
	if len(dirs) != 1 || dirs[0] != fx.rootA {
		t.Fatalf("additionalDirectories = %v, want the project's folder %q", dirs, fx.rootA)
	}
}

func TestRunningThreadKeepsItsFolders(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	_, work := fx.addThreadRepo(t, fx.rootA, "repo-a")
	head1 := pushThreadCommit(t, work, "first.txt")
	rec := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the first session", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/new")) > 0
	})
	firstDirs := additionalDirsOf(t, threadChildCalls(t, fx, workDir, "session/new")[0])
	if len(firstDirs) != 1 || !strings.Contains(firstDirs[0], head1) {
		t.Fatalf("first additionalDirectories = %v, want the copy of %s", firstDirs, head1)
	}
	head2 := pushThreadCommit(t, work, "second.txt")
	fx.advanceNow(time.Minute)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec.ID)
	waitFor(t, 5*time.Second, "the second prompt", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/prompt")) == 2
	})
	if got := len(threadChildCalls(t, fx, workDir, "session/new")); got != 1 {
		t.Fatalf("session/new calls = %d, want the live session's one open", got)
	}
	projectSources := filepath.Join(fx.f.stateDir, filepath.FromSlash(threadSourcesSubpath), fx.projectA)
	entries, err := os.ReadDir(projectSources)
	if err != nil {
		t.Fatalf("read thread sources: %v", err)
	}
	for _, entry := range entries {
		if entry.Name() == head2 {
			t.Fatalf("a second message to a live thread prepared a new copy for %s", head2)
		}
	}
}

func TestClosedThreadsCopyIsPruned(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	_, work := fx.addThreadRepo(t, fx.rootA, "repo-a")
	head1 := pushThreadCommit(t, work, "first.txt")
	rec1 := fx.createThread(fx.projectA, "first", "req-1")
	fx.srv.threadDeliver(ctx, rec1.ID)
	workDir1 := fx.workDir(rec1.ID)
	waitFor(t, 5*time.Second, "the first session", func() bool {
		return len(threadChildCalls(t, fx, workDir1, "session/new")) > 0
	})
	dirs1 := additionalDirsOf(t, threadChildCalls(t, fx, workDir1, "session/new")[0])
	if len(dirs1) != 1 {
		t.Fatalf("first additionalDirectories = %v", dirs1)
	}
	copy1 := dirs1[0]
	old := fx.now.Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Dir(copy1), old, old); err != nil {
		t.Fatalf("age the first copy: %v", err)
	}
	if _, err := fx.store().Update(rec1.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatalf("close thread: %v", err)
	}

	pushThreadCommit(t, work, "second.txt")
	rec2, _, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Message:   contract.PromptRequest{RequestID: "req-2", Text: "second thread"},
	}, nil)
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	fx.srv.threadDeliver(ctx, rec2.ID)
	workDir2 := fx.workDir(rec2.ID)
	waitFor(t, 5*time.Second, "the second session", func() bool {
		return len(threadChildCalls(t, fx, workDir2, "session/new")) > 0
	})
	if _, err := os.Stat(copy1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the closed thread's copy %s was not pruned (%v)", copy1, err)
	}
	if _, err := os.Stat(filepath.Join(fx.f.stateDir, filepath.FromSlash(threadSourcesSubpath), fx.projectA, head1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the closed thread's commit folder was not pruned (%v)", err)
	}
}

// TestThreadAgentStartsAfterTheCopyIsMade: a child with no session is stopped
// when its idle time runs out, so a copy that takes longer than that must not
// begin with the child already running.
func TestThreadAgentStartsAfterTheCopyIsMade(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	_, work := fx.addThreadRepo(t, fx.rootA, "repo-a")
	pushThreadCommit(t, work, "first.txt")
	rec := fx.createThread(fx.projectA, "first", "req-1")
	workDir := fx.workDir(rec.ID)

	// Holding the lock a copy is made under is a copy that takes long.
	sources := fx.srv.threads.sources
	sources.mu.Lock()
	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		fx.srv.threadDeliver(ctx, rec.ID)
	}()
	time.Sleep(6 * fx.f.lingerDuration())
	fx.mu.Lock()
	early := fx.children[filepath.Clean(workDir)] != nil
	fx.mu.Unlock()
	sources.mu.Unlock()
	<-delivered
	if early {
		t.Fatal("the agent was started before the copy was made")
	}
	waitFor(t, 5*time.Second, "the thread session", func() bool {
		return len(threadChildCalls(t, fx, workDir, "session/new")) > 0
	})
}

// TestAThreadWhoseItemsAreFinishedCanBeDeleted: a thread that submitted work
// is refused deletion while an item is open, and allowed once every item it
// submitted is closed or discarded (remove-project R10).
func TestAThreadWhoseItemsAreFinishedCanBeDeleted(t *testing.T) {
	f := discardHTTPFixture(t)
	item := f.created(t, f.handoff("create-open", f.root))
	thread := removalThread(t, f, "", "thread-submitted")
	svc, err := f.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(thread.ID, func(rec *threadRecord) bool {
		rec.ItemIDs = []string{item.ID}
		return true
	}); err != nil {
		t.Fatal(err)
	}

	open := doReq(t, f.srv, http.MethodDelete, "/api/threads/"+thread.ID, nil, f.headers())
	if open.Code != http.StatusConflict {
		t.Fatalf("DELETE a thread with an open item = %d, want 409 (body %s)", open.Code, open.Body.String())
	}

	hotSetClose(t, f.store, item, "closed", time.Now().UTC(), nil)
	closed := doReq(t, f.srv, http.MethodDelete, "/api/threads/"+thread.ID, nil, f.headers())
	if closed.Code != http.StatusNoContent {
		t.Fatalf("DELETE a thread whose items are closed = %d, want 204 (body %s)", closed.Code, closed.Body.String())
	}

	// A discarded item also counts as finished.
	discarded := f.created(t, f.handoff("create-discarded", f.root))
	hotSetClose(t, f.store, discarded, "discarded", time.Now().UTC(), nil)
	second := removalThread(t, f, "", "thread-discarded")
	if _, err := svc.store.Update(second.ID, func(rec *threadRecord) bool {
		rec.ItemIDs = []string{discarded.ID}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	rec := doReq(t, f.srv, http.MethodDelete, "/api/threads/"+second.ID, nil, f.headers())
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE a thread whose item is discarded = %d, want 204 (body %s)", rec.Code, rec.Body.String())
	}
}

// TestIssueThreadNeverFallsBackToAnotherModel pins that a thread planning an
// issue whose chosen model the agent refuses stays waiting with the failure
// recorded, and its message is never sent to another model, while an ordinary
// thread keeps the behaviour it always had.
func TestIssueThreadNeverFallsBackToAnotherModel(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	fx.f.newProjectChild = func(root, socket string) (*Child, error) {
		fake := newFakeProjectChild(socket)
		fake.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
			if method == "session/set_agent_option" {
				return nil, &rpcError{Code: -32602, Message: "model is not available"}, true
			}
			return nil, nil, false
		}
		fx.mu.Lock()
		fx.children[filepath.Clean(root)] = fake
		fx.mu.Unlock()
		return &Child{Transport: fake, Dir: root}, nil
	}

	issue := FactoryIssueRef{RepoID: "repo-a", Number: 7, Title: "Fix the bug"}
	issueRec, err := fx.store().CreateForIssue(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Options:   map[string]string{"model": "bad-model"},
		Message:   contract.PromptRequest{RequestID: "issue-plan-req-1", Text: "Plan issue #7"},
	}, nil, issue, "#7 Fix the bug")
	if err != nil {
		t.Fatalf("CreateForIssue: %v", err)
	}
	fx.srv.threadDeliver(ctx, issueRec.ID)
	current, err := fx.store().Get(issueRec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Failure == "" || !strings.Contains(current.Failure, "is not available") {
		t.Fatalf("issue thread failure = %q, want the refused model", current.Failure)
	}
	if len(current.Options) == 0 {
		t.Fatalf("issue thread lost the refused options")
	}
	if _, ok, _ := fx.store().Pending(issueRec.ID); !ok {
		t.Fatalf("issue thread message was consumed after a refused model")
	}
	if fake := fx.child(fx.workDir(issueRec.ID)); fake != nil && len(fake.calls("session/prompt")) > 0 {
		t.Fatalf("issue thread sent its message on another model: %v", fake.calls("session/prompt"))
	}

	// An ordinary thread behaves as before: the refused option is cleared, the
	// failure is recorded, and the message still goes out on the default model.
	ordinary, created, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Options:   map[string]string{"model": "bad-model"},
		Message:   contract.PromptRequest{RequestID: "ordinary-req-1", Text: "hello"},
	}, nil)
	if err != nil || !created {
		t.Fatalf("Create ordinary = (%+v, %v, %v)", ordinary, created, err)
	}
	fx.srv.threadDeliver(ctx, ordinary.ID)
	workDir := fx.workDir(ordinary.ID)
	waitFor(t, 5*time.Second, "the ordinary thread's prompt", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
	after, _ := fx.store().Get(ordinary.ID)
	if len(after.Options) != 0 {
		t.Fatalf("ordinary thread kept refused options: %v", after.Options)
	}
}
