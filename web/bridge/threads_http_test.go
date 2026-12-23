package bridge

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// deliverThread drives one thread's first message through the daemon's
// delivery path and waits until the turn has ended.
// acceptAsks re-opens the session's ask window after its turn ended, so a test
// can park a question or approval the way a running turn's agent would.
func acceptAsks(reg *Registry, sessionID string) {
	reg.mu.Lock()
	if info, ok := reg.sessions[sessionID]; ok {
		info.accepting = true
	}
	reg.mu.Unlock()
}

func deliverThread(t *testing.T, fx *threadFixture, rec threadRecord) (*Registry, string, string) {
	t.Helper()
	ctx := ctlContext(t)
	fx.srv.threadDeliver(ctx, rec.ID)
	workDir := fx.workDir(rec.ID)
	waitFor(t, 5*time.Second, "the thread's session", func() bool {
		current, err := fx.store().Get(rec.ID)
		return err == nil && current.SessionID != ""
	})
	current, _ := fx.store().Get(rec.ID)
	pc := fx.f.projectChild(workDir)
	if pc == nil {
		t.Fatal("no thread child was built")
	}
	pc.mu.Lock()
	reg := pc.reg
	pc.mu.Unlock()
	waitFor(t, 5*time.Second, "the thread's first prompt", func() bool {
		return len(fx.child(workDir).calls("session/prompt")) == 1
	})
	waitFor(t, 5*time.Second, "the message to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	waitFor(t, 5*time.Second, "the turn to end", func() bool {
		info, ok := reg.lookup(current.SessionID)
		return ok && !info.Busy
	})
	return reg, current.SessionID, workDir
}

func TestThreadRoutesRoundTrip(t *testing.T) {
	fx := newThreadFixture(t)
	body := contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello there"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/threads = %d %s", rec.Code, rec.Body.String())
	}
	var created contract.Thread
	decodeBody(t, rec, &created)
	if created.ID == "" || created.Title != "hello there" {
		t.Fatalf("created thread = %+v", created)
	}
	if len(created.ProjectIDs) != 1 || created.ProjectIDs[0] != fx.projectA {
		t.Fatalf("projectIds = %v, want [%s]", created.ProjectIDs, fx.projectA)
	}

	listRec := doReq(t, fx.srv, http.MethodGet, "/api/threads", nil, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/threads = %d %s", listRec.Code, listRec.Body.String())
	}
	var list contract.ThreadList
	decodeBody(t, listRec, &list)
	if len(list.Threads) != 1 || list.Threads[0].ID != created.ID {
		t.Fatalf("thread list = %+v", list.Threads)
	}

	getRec := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+created.ID, nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/threads/{id} = %d %s", getRec.Code, getRec.Body.String())
	}
	var got contract.Thread
	decodeBody(t, getRec, &got)
	if got.ID != created.ID || got.Title != created.Title {
		t.Fatalf("GET thread = %+v", got)
	}

	rename := doReq(t, fx.srv, http.MethodPatch, "/api/threads/"+created.ID, contract.ThreadRenameRequest{Title: "Renamed"}, nil)
	if rename.Code != http.StatusOK {
		t.Fatalf("PATCH /api/threads/{id} = %d %s", rename.Code, rename.Body.String())
	}
	var renamed contract.Thread
	decodeBody(t, rename, &renamed)
	if renamed.Title != "Renamed" {
		t.Fatalf("renamed title = %q, want Renamed", renamed.Title)
	}
	blank := doReq(t, fx.srv, http.MethodPatch, "/api/threads/"+created.ID, contract.ThreadRenameRequest{Title: "   "}, nil)
	if blank.Code != http.StatusBadRequest {
		t.Fatalf("blank rename = %d %s, want 400", blank.Code, blank.Body.String())
	}
}

func TestThreadCreateRepeats(t *testing.T) {
	fx := newThreadFixture(t)
	body := contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	first := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if first.Code != http.StatusCreated {
		t.Fatalf("first POST = %d %s", first.Code, first.Body.String())
	}
	var created contract.Thread
	decodeBody(t, first, &created)
	second := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if second.Code != http.StatusOK {
		t.Fatalf("repeat POST = %d %s, want 200", second.Code, second.Body.String())
	}
	var repeated contract.Thread
	decodeBody(t, second, &repeated)
	if repeated.ID != created.ID {
		t.Fatalf("repeat created %q, want %q", repeated.ID, created.ID)
	}
	other := body
	other.Message.Text = "different"
	conflict := doReq(t, fx.srv, http.MethodPost, "/api/threads", other, nil)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("same request id with other text = %d %s, want 409", conflict.Code, conflict.Body.String())
	}
	var errBody map[string]string
	decodeBody(t, conflict, &errBody)
	if errBody["error"] != "conflict" {
		t.Fatalf("conflict error = %q, want conflict", errBody["error"])
	}
}

func TestThreadStates(t *testing.T) {
	t.Run("closed", func(t *testing.T) {
		fx := newThreadFixture(t)
		rec := fx.createThread(fx.projectA, "hello", "req-1")
		resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("close = %d %s", resp.Code, resp.Body.String())
		}
		var view contract.Thread
		decodeBody(t, resp, &view)
		if view.State != contract.ThreadClosed || view.Line != "Closed" {
			t.Fatalf("closed view = %q %q, want closed/Closed", view.State, view.Line)
		}
	})

	t.Run("asking approval", func(t *testing.T) {
		fx := newThreadFixture(t)
		rec := fx.createThread(fx.projectA, "hello", "req-1")
		reg, sessionID, workDir := deliverThread(t, fx, rec)
		acceptAsks(reg, sessionID)
		askFromTheChild(t, fx.child(workDir).fakeAgent, 9001, "session/request_permission", map[string]any{
			"sessionId": sessionID, "toolCallId": "tc-1", "toolName": "shell.run",
		})
		waitFor(t, 5*time.Second, "the parked approval", func() bool {
			_, ok := reg.PendingRequest(sessionID)
			return ok
		})
		resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID, nil, nil)
		var view contract.Thread
		decodeBody(t, resp, &view)
		if view.State != contract.ThreadAsking || view.Line != "Waiting for your approval" {
			t.Fatalf("approval view = %q %q, want asking/'Waiting for your approval'", view.State, view.Line)
		}
		if p := view.Pending; p == nil || p.Kind != contract.PendingApproval || p.ID != "tc-1" || p.SessionID != sessionID {
			t.Fatalf("approval pending = %+v, want the parked approval", p)
		}
	})

	t.Run("asking question", func(t *testing.T) {
		fx := newThreadFixture(t)
		rec := fx.createThread(fx.projectA, "hello", "req-1")
		reg, sessionID, workDir := deliverThread(t, fx, rec)
		acceptAsks(reg, sessionID)
		askFromTheChild(t, fx.child(workDir).fakeAgent, 9002, "session/request_question", map[string]any{
			"sessionId":  sessionID,
			"questionId": "q-1",
			"questions":  []map[string]any{{"question": "Which branch?\nMore detail"}},
		})
		waitFor(t, 5*time.Second, "the parked question", func() bool {
			_, ok := reg.PendingRequest(sessionID)
			return ok
		})
		resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID, nil, nil)
		var view contract.Thread
		decodeBody(t, resp, &view)
		if view.State != contract.ThreadAsking || view.Line != "Which branch?" {
			t.Fatalf("question view = %q %q, want asking/'Which branch?'", view.State, view.Line)
		}
		if p := view.Pending; p == nil || p.Kind != contract.PendingQuestion || len(p.Params) == 0 {
			t.Fatalf("question pending = %+v, want the question with its payload", p)
		}
	})

	t.Run("failed", func(t *testing.T) {
		fx := newThreadFixture(t)
		rec := fx.createThread(fx.projectA, "hello", "req-1")
		failure := errors.New("the child would not start")
		fx.failRoot(fx.workDir(rec.ID), failure)
		fx.srv.threadDeliver(ctlContext(t), rec.ID)
		resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID, nil, nil)
		var view contract.Thread
		decodeBody(t, resp, &view)
		if view.State != contract.ThreadFailed || !strings.Contains(view.Line, failure.Error()) {
			t.Fatalf("failed view = %q %q, want failed with the reason", view.State, view.Line)
		}
	})

	t.Run("working", func(t *testing.T) {
		fx := newThreadFixture(t)
		rec := fx.createThread(fx.projectA, "hello", "req-1")
		resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID, nil, nil)
		var view contract.Thread
		decodeBody(t, resp, &view)
		if view.State != contract.ThreadWorking || view.Line != "Working" {
			t.Fatalf("working view = %q %q, want working/Working", view.State, view.Line)
		}
	})

	t.Run("idle", func(t *testing.T) {
		fx := newThreadFixture(t)
		rec := fx.createThread(fx.projectA, "hello", "req-1")
		deliverThread(t, fx, rec)
		resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID, nil, nil)
		var view contract.Thread
		decodeBody(t, resp, &view)
		if view.State != contract.ThreadIdle || view.Line != "Waiting for your reply" {
			t.Fatalf("idle view = %q %q, want idle/'Waiting for your reply'", view.State, view.Line)
		}
	})
}

func TestThreadListStartsNothing(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	workDir := fx.workDir(rec.ID)

	restarted := NewServer(fx.f, noCoordinatorWorker{})
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	resp := doReq(t, restarted, http.MethodGet, "/api/threads", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("GET /api/threads = %d %s", resp.Code, resp.Body.String())
	}
	if pc := fx.f.projectChild(workDir); pc != nil {
		t.Fatalf("listing started a child for the thread: %+v", pc)
	}
	fx.mu.Lock()
	started := len(fx.children)
	fx.mu.Unlock()
	if started != 0 {
		t.Fatalf("listing started %d children, want none", started)
	}
}

func TestThreadOpenRunsNoTurn(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "first", "req-1")
	deliverThread(t, fx, rec)
	workDir := fx.workDir(rec.ID)
	pc := fx.f.projectChild(workDir)
	pc.stop()
	fx.f.forgetProjectChild(pc)

	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/open", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("open = %d %s", resp.Code, resp.Body.String())
	}
	var view contract.Thread
	decodeBody(t, resp, &view)
	if view.SessionID != "s-1" {
		t.Fatalf("open view session = %q, want s-1", view.SessionID)
	}
	fresh := fx.child(workDir)
	resumes := fresh.calls("session/resume")
	if len(resumes) != 1 {
		t.Fatalf("session/resume sent %d times, want 1", len(resumes))
	}
	if got := paramsOf(t, resumes[0])["sessionId"]; got != "s-1" {
		t.Fatalf("session/resume sessionId = %v, want s-1", got)
	}
	if got := len(fresh.calls("session/prompt")); got != 0 {
		t.Fatalf("open sent %d prompts, want none", got)
	}
}

func TestThreadCloseEndsIt(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	reg, sessionID, workDir := deliverThread(t, fx, rec)
	if err := reg.reserveTurn(sessionID); err != nil {
		t.Fatalf("reserveTurn: %v", err)
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("close = %d %s", resp.Code, resp.Body.String())
	}
	var view contract.Thread
	decodeBody(t, resp, &view)
	if view.State != contract.ThreadClosed {
		t.Fatalf("closed view state = %q, want closed", view.State)
	}
	child := fx.child(workDir)
	if got := len(child.calls("session/cancel")); got != 1 {
		t.Fatalf("session/cancel sent %d times, want 1", got)
	}
	if got := len(child.calls("session/close")); got != 1 {
		t.Fatalf("session/close sent %d times, want 1", got)
	}
	// A repeat answers the closed thread.
	again := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
	if again.Code != http.StatusOK {
		t.Fatalf("repeat close = %d %s, want 200", again.Code, again.Body.String())
	}
	msg := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/messages",
		contract.PromptRequest{RequestID: "req-2", Text: "more"}, nil)
	if msg.Code != http.StatusConflict {
		t.Fatalf("message to a closed thread = %d %s, want 409", msg.Code, msg.Body.String())
	}
	var errBody map[string]string
	decodeBody(t, msg, &errBody)
	if errBody["error"] != "closed" {
		t.Fatalf("closed error = %q, want closed", errBody["error"])
	}
}

func TestThreadDeleteRemovesItsFolder(t *testing.T) {
	fx := newThreadFixture(t)
	first := fx.createThread(fx.projectA, "one", "req-1")
	second := fx.createThread(fx.projectA, "two", "req-2")
	folder := func(id string) string {
		return filepath.Join(fx.f.stateDir, threadStateSubpath, id)
	}
	resp := doReq(t, fx.srv, http.MethodDelete, "/api/threads/"+first.ID, nil, nil)
	if resp.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s, want 204", resp.Code, resp.Body.String())
	}
	if _, err := os.Stat(folder(first.ID)); !os.IsNotExist(err) {
		t.Fatalf("the deleted thread's folder is still there: %v", err)
	}
	if _, err := os.Stat(folder(second.ID)); err != nil {
		t.Fatalf("the other thread's folder went with it: %v", err)
	}
	get := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+first.ID, nil, nil)
	if get.Code != http.StatusNotFound {
		t.Fatalf("GET deleted thread = %d %s, want 404", get.Code, get.Body.String())
	}
}

func TestThreadRefusesARunner(t *testing.T) {
	fx := newThreadFixture(t)
	body := contract.ThreadCreateRequest{
		Runner:  "claude",
		Message: contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("POST with a runner = %d %s, want 400", resp.Code, resp.Body.String())
	}
	var errBody map[string]string
	decodeBody(t, resp, &errBody)
	if errBody["error"] != "unsupported_runner" {
		t.Fatalf("error = %q, want unsupported_runner", errBody["error"])
	}
}

func TestThreadRefusesAnUnknownProject(t *testing.T) {
	fx := newThreadFixture(t)
	body := contract.ThreadCreateRequest{
		ProjectID: "no-such-project",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("POST with an unknown project = %d %s, want 400", resp.Code, resp.Body.String())
	}
	var errBody map[string]string
	decodeBody(t, resp, &errBody)
	if errBody["error"] != "unknown_project" {
		t.Fatalf("error = %q, want unknown_project", errBody["error"])
	}
}
