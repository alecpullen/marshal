package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"marshal/web/bridge/contract"
)

// transcriptFleet is a fleet whose every way of starting an agent fails the
// test: a transcript read that reaches one has started, resumed, loaded or
// attached a runtime. Reads of a stored transcript go to the recorded fake.
type transcriptFleet struct {
	*Fleet
	mu     sync.Mutex
	reads  [][2]string
	answer []byte
	err    error
}

func newTranscriptFleet(t *testing.T) *transcriptFleet {
	t.Helper()
	tf := &transcriptFleet{Fleet: testFleet(t)}
	tf.newRuntime = func(a Agent) (*Child, error) {
		t.Errorf("a transcript read started a runtime for %s", a.ID)
		return nil, errors.New("must not start")
	}
	tf.newProjectChild = func(root, socket string) (*Child, error) {
		t.Errorf("a transcript read started a project child for %s", root)
		return nil, errors.New("must not start")
	}
	tf.readTranscript = func(_ context.Context, dir, sessionID string) ([]byte, error) {
		tf.mu.Lock()
		defer tf.mu.Unlock()
		tf.reads = append(tf.reads, [2]string{dir, sessionID})
		return tf.answer, tf.err
	}
	return tf
}

// assertNothingStarted is the guarantee of PR #237 kept: no runtime exists for
// the worker, no project child exists, and no session was loaded anywhere.
func (tf *transcriptFleet) assertNothingStarted(t *testing.T) {
	t.Helper()
	tf.Fleet.mu.Lock()
	runtimes := len(tf.Fleet.runtimes)
	tf.Fleet.mu.Unlock()
	tf.projMu.Lock()
	children := len(tf.projects)
	tf.projMu.Unlock()
	if runtimes != 0 || children != 0 {
		t.Fatalf("a transcript read left %d runtimes and %d project children", runtimes, children)
	}
}

func parkedWorker(dir string) Agent {
	return Agent{
		ID: "impl-1", Project: dir, SessionID: "sess-impl-1", SourceKind: "local",
		FactoryItemID: "item-1", FactoryRole: "implementer", FactorySpawnEffectID: "effect-1",
		FactoryParked: true,
	}
}

func stackJSON(t *testing.T, sessionID string) []byte {
	t.Helper()
	raw, err := json.Marshal(contract.StackSnapshot{
		SessionID: sessionID, Rev: 1, Roots: []string{"turn:1"},
		Nodes: []contract.WireNode{{ID: "turn:1", Kind: "turn"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestParkedWorkerTranscriptIsReadWithoutARuntime(t *testing.T) {
	tf := newTranscriptFleet(t)
	dir := t.TempDir()
	if err := tf.ws.PutAgent(parkedWorker(dir)); err != nil {
		t.Fatal(err)
	}
	tf.answer = stackJSON(t, "sess-impl-1")

	// The session read of a parked worker is still refused: it must not start
	// the worker behind its work item.
	if _, err := tf.RuntimeForSession("impl-1"); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("the session read of a parked worker = %v, want the factory refusal", err)
	}

	for _, id := range []string{"impl-1", "sess-impl-1"} {
		got, err := tf.FactoryWorkerTranscript(t.Context(), id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if got.State != transcriptParked || got.AgentID != "impl-1" || got.Stack == nil || got.Stack.SessionID != "sess-impl-1" || got.ReadAt == "" {
			t.Fatalf("%s: transcript = %+v", id, got)
		}
		if len(got.Stack.Roots) != 1 || len(got.Stack.Nodes) != 1 {
			t.Fatalf("%s: stack = %+v", id, got.Stack)
		}
	}
	for _, read := range tf.reads {
		if read != [2]string{dir, "sess-impl-1"} {
			t.Fatalf("read %v, want the worker's project and saved session", read)
		}
	}
	tf.assertNothingStarted(t)
	// The saved session is as it was.
	if a, _ := tf.ws.Agent("impl-1"); !a.FactoryParked {
		t.Fatal("the read unparked the worker")
	}
}

func TestLiveWorkerKeepsTheSessionPath(t *testing.T) {
	tf := newTranscriptFleet(t)
	a := parkedWorker(t.TempDir())
	a.FactoryParked = false
	if err := tf.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	tf.Fleet.mu.Lock()
	tf.Fleet.runtimes[a.ID] = &agentRuntime{id: a.ID, root: a.Project}
	tf.Fleet.mu.Unlock()
	tf.answer = stackJSON(t, a.SessionID)

	got, err := tf.FactoryWorkerTranscript(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != transcriptLive || got.Stack != nil {
		t.Fatalf("a live worker = %+v, want live and no stored transcript", got)
	}
	if len(tf.reads) != 0 {
		t.Fatalf("a live worker's transcript was read from storage %v", tf.reads)
	}
}

func TestWorkerWithNoReadableHistoryIsUnavailableNotAnError(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		agent  func(Agent) Agent
		answer []byte
		err    error
	}{
		"no saved session": {agent: func(a Agent) Agent { a.SessionID = ""; return a }},
		"in a container": {agent: func(a Agent) Agent {
			a.Workspace = &AgentWorkspace{Name: "w"}
			return a
		}},
		"no project":          {agent: func(a Agent) Agent { a.Project = ""; return a }},
		"the read failed":     {agent: func(a Agent) Agent { return a }, err: errors.New("session sess-impl-1: not found")},
		"an unreadable reply": {agent: func(a Agent) Agent { return a }, answer: []byte("not json")},
		"another session":     {agent: func(a Agent) Agent { return a }, answer: stackJSON(t, "someone-else")},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tf := newTranscriptFleet(t)
			if err := tf.ws.PutAgent(c.agent(parkedWorker(dir))); err != nil {
				t.Fatal(err)
			}
			tf.answer, tf.err = c.answer, c.err

			got, err := tf.FactoryWorkerTranscript(t.Context(), "impl-1")
			if err != nil {
				t.Fatalf("an unreadable history is a state, not an error: %v", err)
			}
			if got.State != transcriptUnavailable || got.Reason == "" || got.Stack != nil {
				t.Fatalf("transcript = %+v", got)
			}
			tf.assertNothingStarted(t)
		})
	}
}

func TestTranscriptRouteAnswersEachStateAs200AndANonWorkerAs404(t *testing.T) {
	tf := newTranscriptFleet(t)
	dir := t.TempDir()
	if err := tf.ws.PutAgent(parkedWorker(dir)); err != nil {
		t.Fatal(err)
	}
	if err := tf.ws.PutAgent(Agent{ID: "plain", Project: dir, SessionID: "sess-plain"}); err != nil {
		t.Fatal(err)
	}
	tf.answer = stackJSON(t, "sess-impl-1")
	s := &Server{mux: http.NewServeMux(), fleet: tf.Fleet}
	s.factoryWorkerTranscriptRoute()

	get := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/factory/workers/"+id+"/transcript", nil))
		return w
	}
	ok := get("impl-1")
	var res contract.FactoryWorkerTranscript
	if ok.Code != http.StatusOK || json.Unmarshal(ok.Body.Bytes(), &res) != nil || res.State != transcriptParked {
		t.Fatalf("a parked worker: %d %s", ok.Code, ok.Body)
	}

	tf.err = errors.New("the database is gone")
	gone := get("impl-1")
	if gone.Code != http.StatusOK || json.Unmarshal(gone.Body.Bytes(), &res) != nil || res.State != transcriptUnavailable {
		t.Fatalf("a worker with no readable history must answer 200 unavailable, got %d %s", gone.Code, gone.Body)
	}

	// An agent that is not the factory's has its own session read; this route
	// does not serve it, and does not read its database.
	before := len(tf.reads)
	if w := get("plain"); w.Code != http.StatusNotFound {
		t.Fatalf("a non-worker: %d %s", w.Code, w.Body)
	}
	if w := get("nobody"); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown id: %d %s", w.Code, w.Body)
	}
	if len(tf.reads) != before {
		t.Fatal("a non-worker's database was read")
	}
	tf.assertNothingStarted(t)
}
