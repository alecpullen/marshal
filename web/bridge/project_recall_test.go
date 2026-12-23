package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// projectRecallFleet registers the given project roots on a test fleet whose
// project children are fake agents answering project/recall and
// project/recall_context.
func projectRecallFleet(t *testing.T, roots ...string) (*Fleet, map[string]*fakeAgent) {
	t.Helper()
	f := testFleet(t)
	agents := map[string]*fakeAgent{}
	for _, root := range roots {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", root, err)
		}
		if err := f.ws.AddProject(root); err != nil {
			t.Fatalf("AddProject(%s): %v", root, err)
		}
	}
	recallRef := map[string]any{
		"sessionId": "closed", "turnSeq": 1, "role": "user",
		"createdAt": "2026-12-21T10:00:00Z", "live": true,
	}
	f.newProjectChild = func(root, _ string) (*Child, error) {
		agent := newFakeAgent()
		agent.results["project/recall"] = map[string]any{
			"hits": []any{map[string]any{
				"ref":     recallRef,
				"snippet": map[string]any{"match": "my phrase"},
				"score":   1,
			}},
			"nextCursor": "up-1",
			"total":      1,
		}
		agent.results["project/recall_context"] = map[string]any{
			"ref": recallRef,
			"turns": []any{map[string]any{
				"ref":     recallRef,
				"content": "my phrase",
				"matched": true,
			}},
		}
		agents[root] = agent
		return &Child{Transport: agent}, nil
	}
	return f, agents
}

func recallCallCount(agent *fakeAgent) int {
	return len(agent.calls("project/recall")) + len(agent.calls("project/recall_context"))
}

func TestProjectRecallHTTPBoundReads(t *testing.T) {
	rootA := filepath.Join(t.TempDir(), "a")
	rootB := filepath.Join(t.TempDir(), "b")
	f, agents := projectRecallFleet(t, rootA, rootB)
	s := NewServer(f)

	// First page: the phrase is trimmed, the child sees it and no cursor.
	rec := doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootA, "query": "  my phrase  ",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
	}
	var first contract.RecallResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode search: %v (%s)", err, rec.Body.String())
	}
	if len(first.Hits) != 1 || first.NextCursor == "" {
		t.Fatalf("search result = %+v, want one hit and a next cursor", first)
	}
	scope := first.Hits[0].Ref.Scope
	if scope == "" {
		t.Fatal("scoped ref has no scope")
	}
	if first.NextCursor == "up-1" {
		t.Fatal("next cursor leaked the raw upstream cursor")
	}
	if got := agents[rootA].calls("project/recall"); len(got) != 1 || !strings.Contains(got[0], `"query":"my phrase"`) || strings.Contains(got[0], `"cursor"`) {
		t.Fatalf("first search params = %v", got)
	}
	if got := agents[rootA].calls("project/recall_context"); len(got) != 0 {
		t.Fatalf("search called recall_context: %v", got)
	}

	// Second page: the scoped cursor unwraps to the upstream cursor.
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootA, "query": "my phrase", "cursor": first.NextCursor,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("next page: %d %s", rec.Code, rec.Body.String())
	}
	if got := agents[rootA].calls("project/recall"); len(got) != 2 || !strings.Contains(got[1], `"cursor":"up-1"`) {
		t.Fatalf("next page params = %v", got)
	}

	// Wrong query, wrong project and another host's cursor never reach a child.
	beforeA := recallCallCount(agents[rootA])
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootA, "query": "another phrase", "cursor": first.NextCursor,
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong-query page: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootB, "query": "my phrase", "cursor": first.NextCursor,
	}, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Fatalf("wrong-project page: %d %s", rec.Code, rec.Body.String())
	}
	// A second daemon: same project root, different host identity.
	f2, _ := projectRecallFleet(t, rootA)
	s2 := NewServer(f2)
	rec = doReq(t, s2, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootA, "query": "my phrase",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second host search: %d %s", rec.Code, rec.Body.String())
	}
	var host2 contract.RecallResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &host2); err != nil {
		t.Fatalf("decode second host search: %v", err)
	}
	if host2.Hits[0].Ref.Scope == scope {
		t.Fatal("two hosts produced the same scope")
	}
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootA, "query": "my phrase", "cursor": host2.NextCursor,
	}, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Fatalf("wrong-host page: %d %s", rec.Code, rec.Body.String())
	}
	// Malformed cursors are refused too.
	for _, bad := range []string{"not-base64!", "e30", ""} {
		if bad == "" {
			continue
		}
		rec = doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
			"project": rootA, "query": "my phrase", "cursor": bad,
		}, nil)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusForbidden {
			t.Fatalf("malformed cursor %q: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	if after := recallCallCount(agents[rootA]); after != beforeA {
		t.Fatalf("rejected pages reached the child: %d -> %d calls", beforeA, after)
	}
	if agent, ok := agents[rootB]; ok && len(agent.calls("project/recall")) != 0 {
		t.Fatal("a page for rootA reached rootB's child")
	}

	// Foreign refs are rejected before dispatch.
	beforeA = recallCallCount(agents[rootA])
	foreignRef := first.Hits[0].Ref
	foreignRef.Scope = ""
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall/context", map[string]any{
		"project": rootA, "ref": foreignRef,
	}, nil)
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "my phrase") {
		t.Fatalf("unscoped ref: %d %s", rec.Code, rec.Body.String())
	}
	foreignRef.Scope = scope + "other"
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall/context", map[string]any{
		"project": rootA, "ref": foreignRef,
	}, nil)
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "my phrase") {
		t.Fatalf("foreign-scope ref: %d %s", rec.Code, rec.Body.String())
	}
	if after := recallCallCount(agents[rootA]); after != beforeA {
		t.Fatalf("foreign refs reached the child: %d -> %d calls", beforeA, after)
	}

	// A valid ref opens its context, scoped, with the ref unscoped on the wire.
	scopedRef := first.Hits[0].Ref
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall/context", map[string]any{
		"project": rootA, "ref": scopedRef,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("context: %d %s", rec.Code, rec.Body.String())
	}
	var ctxResp contract.RecallContextResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ctxResp); err != nil {
		t.Fatalf("decode context: %v", err)
	}
	if ctxResp.Ref.Scope != scope || len(ctxResp.Turns) != 1 || ctxResp.Turns[0].Ref.Scope != scope {
		t.Fatalf("context scoping = %+v", ctxResp)
	}
	if got := agents[rootA].calls("project/recall_context"); len(got) != 1 || strings.Contains(got[0], `"scope"`) || !strings.Contains(got[0], `"sessionId":"closed"`) {
		t.Fatalf("context params = %v", got)
	}

	// Expansion carries the edge and direction, and keeps the same checks.
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall/context", map[string]any{
		"project": rootA, "ref": scopedRef, "edge": ctxResp.Ref, "loadMore": "after",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("context expand: %d %s", rec.Code, rec.Body.String())
	}
	if got := agents[rootA].calls("project/recall_context"); len(got) != 2 || !strings.Contains(got[1], `"loadMore":"after"`) || !strings.Contains(got[1], `"edge"`) {
		t.Fatalf("expand params = %v", got)
	}
	// Invalid directions and an edge on a centered inspection are refused.
	beforeA = recallCallCount(agents[rootA])
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"edge centered", map[string]any{"project": rootA, "ref": scopedRef, "edge": ctxResp.Ref}},
		{"loadMore no edge", map[string]any{"project": rootA, "ref": scopedRef, "loadMore": "after"}},
		{"bad direction", map[string]any{"project": rootA, "ref": scopedRef, "edge": ctxResp.Ref, "loadMore": "sideways"}},
	} {
		rec = doReq(t, s, http.MethodPost, "/api/projects/recall/context", tc.body, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", tc.name, rec.Code, rec.Body.String())
		}
	}
	if after := recallCallCount(agents[rootA]); after != beforeA {
		t.Fatalf("invalid context requests reached the child: %d -> %d", beforeA, after)
	}

	// A missing source is Source unavailable and carries no transcript text.
	agents[rootA].refusals = map[string]*childError{
		"project/recall_context": {
			Code:    -32000,
			Message: "source unavailable",
			Data:    json.RawMessage(`{"code":"recall_source_unavailable","message":"source unavailable"}`),
		},
	}
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall/context", map[string]any{
		"project": rootA, "ref": scopedRef,
	}, nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "source_unavailable") || strings.Contains(rec.Body.String(), "my phrase") {
		t.Fatalf("unavailable source: %d %s", rec.Code, rec.Body.String())
	}

	// An unsupported child answers unavailable capability.
	f3, agents3 := projectRecallFleet(t, rootA)
	if _, err := f3.projectChildFor(context.Background(), rootA); err != nil {
		t.Fatalf("projectChildFor: %v", err)
	}
	agents3[rootA].handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "project/recall" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	s3 := NewServer(f3)
	rec = doReq(t, s3, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootA, "query": "my phrase",
	}, nil)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "unavailable") {
		t.Fatalf("unsupported child: %d %s", rec.Code, rec.Body.String())
	}

	// A failed upstream read that does not name a missing source is retryable.
	agents[rootA].refusals = map[string]*childError{
		"project/recall": {Code: -32000, Message: "history read failed"},
	}
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": rootA, "query": "my phrase",
	}, nil)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "retryable") {
		t.Fatalf("failed upstream read: %d %s", rec.Code, rec.Body.String())
	}

	// Unregistered projects are refused with no child at all.
	rec = doReq(t, s, http.MethodPost, "/api/projects/recall", map[string]any{
		"project": filepath.Join(t.TempDir(), "nope"), "query": "my phrase",
	}, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Fatalf("unregistered project: %d %s", rec.Code, rec.Body.String())
	}

	// No session lifecycle method was ever invoked on the child.
	for _, method := range []string{"session/new", "session/load", "session/resume", "session/delete"} {
		for _, agent := range agents {
			if got := agent.calls(method); len(got) != 0 {
				t.Errorf("child saw %s: %v", method, got)
			}
		}
	}
}
