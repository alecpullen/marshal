package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func TestSavedTranscriptOfAThread(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	if _, err := fx.store().Update(rec.ID, func(r *threadRecord) bool {
		r.SessionID = "thread-sess"
		r.Closed = true
		return true
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	dir := fx.workDir(rec.ID)
	var reads [][2]string
	fx.f.readTranscript = func(_ context.Context, d, sessionID string) ([]byte, error) {
		reads = append(reads, [2]string{d, sessionID})
		return stackJSON(t, sessionID), nil
	}

	got, err := fx.f.SavedTranscript(context.Background(), "thread-sess", fx.srv.threadSessionDir)
	if err != nil {
		t.Fatalf("SavedTranscript: %v", err)
	}
	if got.State != savedStored || got.SessionID != "thread-sess" || got.Stack == nil || got.Stack.SessionID != "thread-sess" {
		t.Fatalf("transcript = %+v", got)
	}
	if len(reads) != 1 || reads[0] != [2]string{dir, "thread-sess"} {
		t.Fatalf("reads = %v, want the thread's work directory", reads)
	}
	if pc := fx.f.projectChild(dir); pc != nil {
		t.Fatalf("the saved read started the thread's child: %+v", pc)
	}
}

func TestSavedTranscriptOfAProjectSession(t *testing.T) {
	root := t.TempDir()
	f, _, _ := controlFleet(t, func(cwd string) (any, *rpcError) {
		if cwd != root {
			return listing(), nil
		}
		return listing(map[string]any{"sessionId": "stored-1", "title": "old"}), nil
	})
	if err := f.ws.AddProject(root); err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	// The Studio has already listed the project, so the saved read answers
	// from the listing cache and must not start the control agent.
	if _, err := f.listRoot(context.Background(), root); err != nil {
		t.Fatalf("listRoot: %v", err)
	}
	f.newControl = func() (*Child, error) {
		t.Error("a saved transcript read started the control agent")
		return nil, errors.New("must not start")
	}
	f.newRuntime = func(a Agent) (*Child, error) {
		t.Errorf("a saved transcript read started a runtime for %s", a.ID)
		return nil, errors.New("must not start")
	}
	var reads [][2]string
	f.readTranscript = func(_ context.Context, d, sessionID string) ([]byte, error) {
		reads = append(reads, [2]string{d, sessionID})
		return stackJSON(t, sessionID), nil
	}

	got, err := f.SavedTranscript(context.Background(), "stored-1", nil)
	if err != nil {
		t.Fatalf("SavedTranscript: %v", err)
	}
	if got.State != savedStored || got.Stack == nil || got.Stack.SessionID != "stored-1" {
		t.Fatalf("transcript = %+v", got)
	}
	if len(reads) != 1 || reads[0] != [2]string{root, "stored-1"} {
		t.Fatalf("reads = %v, want the project's root", reads)
	}
}

func TestSavedTranscriptOfAnIdleAgent(t *testing.T) {
	tf := newTranscriptFleet(t)
	dir := t.TempDir()
	if err := tf.ws.PutAgent(Agent{ID: "ag-1", Project: dir, SessionID: "sess-ag-1", SourceKind: "local"}); err != nil {
		t.Fatal(err)
	}
	tf.answer = stackJSON(t, "sess-ag-1")

	for _, id := range []string{"ag-1", "sess-ag-1"} {
		got, err := tf.SavedTranscript(context.Background(), id, nil)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if got.State != savedStored || got.Stack == nil || got.Stack.SessionID != "sess-ag-1" {
			t.Fatalf("%s: transcript = %+v", id, got)
		}
	}
	for _, read := range tf.reads {
		if read != [2]string{dir, "sess-ag-1"} {
			t.Fatalf("read %v, want the agent's project and session", read)
		}
	}
	tf.assertNothingStarted(t)
}

func TestSavedTranscriptOfAnOpenSession(t *testing.T) {
	f, _ := projectFleetWith(t, nil)
	ctx := ctlContext(t)
	root := t.TempDir()
	pc, err := f.projectChildFor(ctx, root)
	if err != nil {
		t.Fatalf("projectChildFor: %v", err)
	}
	sessionID, err := pc.reg.New(ctx, AgentPath(root), "")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}
	f.readTranscript = func(_ context.Context, _, _ string) ([]byte, error) {
		t.Error("an open session's stored transcript was read")
		return nil, errors.New("must not read")
	}

	got, err := f.SavedTranscript(ctx, sessionID, nil)
	if err != nil {
		t.Fatalf("SavedTranscript: %v", err)
	}
	if got.State != savedLive || got.Stack != nil {
		t.Fatalf("transcript = %+v, want live and no stack", got)
	}
}

func TestSavedTranscriptOfAContainerAgent(t *testing.T) {
	tf := newTranscriptFleet(t)
	dir := t.TempDir()
	if err := tf.ws.PutAgent(Agent{ID: "ag-c", Project: dir, SessionID: "sess-c", SourceKind: "local",
		Workspace: &AgentWorkspace{Name: "w"}}); err != nil {
		t.Fatal(err)
	}
	tf.answer = stackJSON(t, "sess-c")

	got, err := tf.SavedTranscript(context.Background(), "ag-c", nil)
	if err != nil {
		t.Fatalf("SavedTranscript: %v", err)
	}
	if got.State != savedUnavailable || !strings.Contains(got.Reason, "container") || got.Stack != nil {
		t.Fatalf("transcript = %+v, want unavailable for a container", got)
	}
	if len(tf.reads) != 0 {
		t.Fatalf("a container agent's transcript was read %v", tf.reads)
	}
	tf.assertNothingStarted(t)
}

func TestSavedTranscriptThatCannotBeRead(t *testing.T) {
	tf := newTranscriptFleet(t)
	dir := t.TempDir()
	if err := tf.ws.PutAgent(Agent{ID: "ag-1", Project: dir, SessionID: "sess-ag-1", SourceKind: "local"}); err != nil {
		t.Fatal(err)
	}
	tf.err = errors.New("session sess-ag-1: not found\nmore detail")

	got, err := tf.SavedTranscript(context.Background(), "ag-1", nil)
	if err != nil {
		t.Fatalf("an unreadable history is a state, not an error: %v", err)
	}
	if got.State != savedUnavailable || got.Reason != "session sess-ag-1: not found" {
		t.Fatalf("transcript = %+v, want the reader's first line as the reason", got)
	}
	tf.assertNothingStarted(t)
}

func TestSavedTranscriptOfNothing(t *testing.T) {
	tf := newTranscriptFleet(t)
	tf.Fleet.ctl = &controlRuntime{sessionID: "ctl-sess"}
	s := &Server{mux: http.NewServeMux(), fleet: tf.Fleet}
	s.mux.HandleFunc("GET /api/sessions/{id}/saved", s.sessionSaved)

	tf.newControl = func() (*Child, error) {
		t.Error("a saved transcript read started the control agent")
		return nil, errors.New("must not start")
	}
	for _, id := range []string{"nobody", "ctl-sess"} {
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions/"+id+"/saved", nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s, want 404", id, w.Code, w.Body)
		}
	}
	tf.assertNothingStarted(t)
}

// The route answers a state as 200, and an id nothing names as 404.
func TestSavedTranscriptRouteAnswersStates(t *testing.T) {
	tf := newTranscriptFleet(t)
	dir := t.TempDir()
	if err := tf.ws.PutAgent(Agent{ID: "ag-1", Project: dir, SessionID: "sess-ag-1", SourceKind: "local"}); err != nil {
		t.Fatal(err)
	}
	tf.answer = stackJSON(t, "sess-ag-1")
	s := &Server{mux: http.NewServeMux(), fleet: tf.Fleet}
	s.mux.HandleFunc("GET /api/sessions/{id}/saved", s.sessionSaved)

	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions/ag-1/saved", nil))
	var got contract.SavedTranscript
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.State != savedStored {
		t.Fatalf("a saved transcript: %d %s", w.Code, w.Body)
	}
	tf.assertNothingStarted(t)
}
