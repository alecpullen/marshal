package bridge

import (
	"encoding/json"
	"net/http"
	"testing"

	"marshal/web/bridge/contract"
)

// stackFleetWithSession is a fleet with one open project session and the fake
// child that answers session/stack for it.
func stackFleetWithSession(t *testing.T, rev uint64) (string, *fakeProjectChild, *Server) {
	t.Helper()
	f, fakeFor := projectFleetWith(t, nil)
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
	fake := fakeFor(root)
	setStackRev(fake, sessionID, rev)
	return sessionID, fake, NewServer(f)
}

func setStackRev(fake *fakeProjectChild, sessionID string, rev uint64) {
	raw, _ := json.Marshal(contract.StackSnapshot{
		SessionID: sessionID, Rev: rev, Roots: []string{"turn:1"},
		Nodes: []contract.WireNode{{ID: "turn:1", Kind: "turn"}},
	})
	fake.mu.Lock()
	fake.results["session/stack"] = json.RawMessage(raw)
	fake.mu.Unlock()
}

func TestStackAnswersNotModified(t *testing.T) {
	sid, fake, srv := stackFleetWithSession(t, 1)
	path := "/api/sessions/" + sid + "/stack"

	first := doReq(t, srv, http.MethodGet, path, nil, nil)
	if first.Code != http.StatusOK {
		t.Fatalf("first stack read = %d %s", first.Code, first.Body)
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("the first stack read carried no ETag")
	}

	second := doReq(t, srv, http.MethodGet, path, nil, map[string]string{"If-None-Match": etag})
	if second.Code != http.StatusNotModified {
		t.Fatalf("a revalidated stack read = %d %s, want 304", second.Code, second.Body)
	}
	if second.Body.Len() != 0 {
		t.Fatalf("a 304 carried a body: %s", second.Body)
	}

	setStackRev(fake, sid, 2)
	third := doReq(t, srv, http.MethodGet, path, nil, map[string]string{"If-None-Match": etag})
	if third.Code != http.StatusOK {
		t.Fatalf("a changed stack = %d %s, want 200", third.Code, third.Body)
	}
	if got := third.Header().Get("ETag"); got == "" || got == etag {
		t.Fatalf("a changed stack's ETag = %q, want a new one", got)
	}
}

func TestStackWithoutAValidator(t *testing.T) {
	sid, _, srv := stackFleetWithSession(t, 1)

	rec := doReq(t, srv, http.MethodGet, "/api/sessions/"+sid+"/stack", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stack read = %d %s", rec.Code, rec.Body)
	}
	var got contract.StackSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("stack body: %v (%s)", err, rec.Body)
	}
	if got.Rev != 1 || len(got.Nodes) != 1 {
		t.Fatalf("stack = %+v, want the whole tree", got)
	}
}
