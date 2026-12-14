package bridge

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// TestAnAgentIDsStreamCarriesItsSessionsEvents: the session stream is keyed by
// the session an id resolves to, not by the string a client sent.
//
// An agent's id and its ACP session id name one session, and the events are
// appended under the latter. A stream that accepted the agent id for the log
// lookup and then keyed by the id as sent left a subscriber on an empty key:
// the thread, the roster and the asks all answered, and the stream stayed
// silent. The live Studio suite found it — `sessionEvents(agentId)` never
// delivered its first event.
func TestAnAgentIDsStreamCarriesItsSessionsEvents(t *testing.T) {
	f, _, fake := agentFleet(t)
	ctx := ctlContext(t)
	id, err := f.Spawn(ctx, filepath.Join(t.TempDir(), "a"), SpawnOptions{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := f.RuntimeForSession(id)
	if err != nil {
		t.Fatal(err)
	}
	sessionID := f.sessionIDFor(rt)
	if sessionID == id {
		t.Fatalf("the fixture needs an agent whose session id differs from its id: both are %q", id)
	}

	srv := NewServer(f)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	reqCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		hs.URL+"/api/events?sessionId="+url.QueryEscape(id), nil)
	if err != nil {
		t.Fatalf("build the stream request: %v", err)
	}
	resp, err := hs.Client().Do(req)
	if err != nil {
		t.Fatalf("GET the session stream: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/events?sessionId=<agent id> = %d, want 200", resp.StatusCode)
	}
	// The subscriber is on the resolved session's key, which is the fix.
	eventually(t, "the stream's subscriber under the session's own key", func() bool {
		return rt.log.Subscribers(sessionID) == 1
	})

	rd := bufio.NewReader(resp.Body)
	fake(id).notify("session/update", map[string]any{
		"sessionId": sessionID,
		"update":    map[string]any{"kind": "status", "text": "keyed-by-session"},
	})
	ev := readSSEEvent(t, rd)
	if !strings.Contains(ev.data, "keyed-by-session") {
		t.Fatalf("the first event = %q, want the update the session emitted", ev.data)
	}
}
