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

// projectFrictionFleet registers the given project roots on a test fleet whose
// project children are fake agents answering project/friction and
// project/friction_example with one scoped example, plus unsafe extra fields a
// hostile or buggy upstream might send.
func projectFrictionFleet(t *testing.T, roots ...string) (*Fleet, map[string]*fakeAgent) {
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
	f.newProjectChild = func(root, _ string) (*Child, error) {
		agent := newFakeAgent()
		ref := map[string]any{
			"sessionId": "closed", "revision": "abc123",
			"signal": contract.FrictionSignalParseFailure, "index": 0,
		}
		agent.results["project/friction"] = map[string]any{
			"reviewedAt": "2026-12-23T10:00:00Z",
			"sampled":    2,
			"buckets": []any{map[string]any{
				"signal":      contract.FrictionSignalParseFailure,
				"covered":     2,
				"affected":    2,
				"occurrences": 5,
				"examples":    []any{ref},
				"path":        "/home/secret/report.json",
			}},
			"path": "/home/secret/reports",
		}
		agent.results["project/friction_example"] = map[string]any{
			"available":   true,
			"sessionId":   "closed",
			"reportedAt":  "2026-12-23T09:00:00Z",
			"signal":      contract.FrictionSignalParseFailure,
			"count":       3,
			"detail":      "tool-call parse failure",
			"path":        "/home/secret/report.json",
			"parseSample": "RAW MODEL SAMPLE",
			"args":        "--secret",
		}
		agents[root] = agent
		return &Child{Transport: agent}, nil
	}
	return f, agents
}

func frictionCallCount(agent *fakeAgent) int {
	return len(agent.calls("project/friction")) + len(agent.calls("project/friction_example"))
}

func TestProjectFrictionHTTPChecksScopeAndRedactsResponse(t *testing.T) {
	rootA := filepath.Join(t.TempDir(), "a")
	rootB := filepath.Join(t.TempDir(), "b")
	f, agents := projectFrictionFleet(t, rootA, rootB)
	s := NewServer(f)

	// Review succeeds, scopes every example ref, and drops unsafe upstream
	// fields.
	rec := doReq(t, s, http.MethodPost, "/api/projects/friction", map[string]any{
		"project": rootA,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("review: %d %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "/home/secret") || strings.Contains(body, "report.json") {
		t.Fatalf("review leaked unsafe upstream fields: %s", body)
	}
	var review contract.FrictionReview
	if err := json.Unmarshal(rec.Body.Bytes(), &review); err != nil {
		t.Fatalf("decode review: %v (%s)", err, rec.Body.String())
	}
	if review.Sampled != 2 || len(review.Buckets) != 1 || len(review.Buckets[0].Examples) != 1 {
		t.Fatalf("review = %+v", review)
	}
	ref := review.Buckets[0].Examples[0]
	if ref.Scope == "" {
		t.Fatal("example ref has no scope")
	}
	if got := agents[rootA].calls("project/friction"); len(got) != 1 {
		t.Fatalf("review calls = %v", got)
	}
	if got := agents[rootA].calls("project/friction_example"); len(got) != 0 {
		t.Fatalf("review called example: %v", got)
	}

	// A second host has a different scope, and its scope is refused here.
	f2, _ := projectFrictionFleet(t, rootA)
	s2 := NewServer(f2)
	rec = doReq(t, s2, http.MethodPost, "/api/projects/friction", map[string]any{
		"project": rootA,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second host review: %d %s", rec.Code, rec.Body.String())
	}
	var host2 contract.FrictionReview
	if err := json.Unmarshal(rec.Body.Bytes(), &host2); err != nil {
		t.Fatalf("decode second host review: %v", err)
	}
	if host2.Buckets[0].Examples[0].Scope == ref.Scope {
		t.Fatal("two hosts produced the same scope")
	}

	beforeA := frictionCallCount(agents[rootA])
	for _, foreign := range []contract.FrictionRef{
		func() contract.FrictionRef { r := ref; r.Scope = ""; return r }(),
		func() contract.FrictionRef { r := ref; r.Scope = host2.Buckets[0].Examples[0].Scope; return r }(),
		func() contract.FrictionRef { r := ref; r.Scope = ref.Scope + "other"; return r }(),
	} {
		rec = doReq(t, s, http.MethodPost, "/api/projects/friction/example", map[string]any{
			"project": rootA, "ref": foreign,
		}, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access_denied") {
			t.Fatalf("foreign scope ref: %d %s", rec.Code, rec.Body.String())
		}
	}
	// A ref from this host but another project is refused too.
	rec = doReq(t, s, http.MethodPost, "/api/projects/friction/example", map[string]any{
		"project": rootB, "ref": ref,
	}, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Fatalf("wrong-project ref: %d %s", rec.Code, rec.Body.String())
	}
	// Malformed refs are rejected before dispatch.
	for _, bad := range []map[string]any{
		{"sessionId": "closed", "revision": "abc123", "signal": contract.FrictionSignalParseFailure, "scope": ref.Scope},
		{"sessionId": "", "revision": "abc123", "signal": contract.FrictionSignalParseFailure, "index": 0, "scope": ref.Scope},
		{"sessionId": "closed", "revision": "", "signal": contract.FrictionSignalParseFailure, "index": 0, "scope": ref.Scope},
		{"sessionId": "closed", "revision": "abc123", "signal": "unknown_signal", "index": 0, "scope": ref.Scope},
		{"sessionId": "closed", "revision": "abc123", "signal": contract.FrictionSignalParseFailure, "index": -1, "scope": ref.Scope},
	} {
		rec = doReq(t, s, http.MethodPost, "/api/projects/friction/example", map[string]any{
			"project": rootA, "ref": bad,
		}, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("malformed ref %+v: %d %s, want 400", bad, rec.Code, rec.Body.String())
		}
	}
	// A missing project is a bad request, and an unregistered one is denied
	// with no child at all.
	rec = doReq(t, s, http.MethodPost, "/api/projects/friction", map[string]any{}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing project: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/projects/friction", map[string]any{
		"project": filepath.Join(t.TempDir(), "nope"),
	}, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Fatalf("unregistered project: %d %s", rec.Code, rec.Body.String())
	}
	if after := frictionCallCount(agents[rootA]); after != beforeA {
		t.Fatalf("rejected requests reached the child: %d -> %d calls", beforeA, after)
	}

	// A valid ref opens the example, unscoped on the wire, with only the
	// allowlisted fields crossing back.
	rec = doReq(t, s, http.MethodPost, "/api/projects/friction/example", map[string]any{
		"project": rootA, "ref": ref,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("example: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"/home/secret", "report.json", "RAW MODEL SAMPLE", "parseSample", "--secret", `"args"`} {
		if strings.Contains(body, forbidden) {
			t.Errorf("example leaked %q: %s", forbidden, body)
		}
	}
	var excerpt contract.FrictionExcerpt
	if err := json.Unmarshal(rec.Body.Bytes(), &excerpt); err != nil {
		t.Fatalf("decode excerpt: %v (%s)", err, body)
	}
	if !excerpt.Available || excerpt.SessionID != "closed" || excerpt.Count != 3 || excerpt.Detail != "tool-call parse failure" {
		t.Fatalf("excerpt = %+v", excerpt)
	}
	if got := agents[rootA].calls("project/friction_example"); len(got) != 1 || strings.Contains(got[0], `"scope"`) || !strings.Contains(got[0], `"ref":{`) || !strings.Contains(got[0], `"sessionId":"closed"`) || !strings.Contains(got[0], `"revision":"abc123"`) || !strings.Contains(got[0], `"index":0`) {
		t.Fatalf("example params = %v", got)
	}

	// A confirmed unavailable answer carries no other fields even if the
	// upstream sent some.
	agents[rootA].results["project/friction_example"] = map[string]any{
		"available": false, "sessionId": "closed", "detail": "leaked", "tool": "shell.run", "count": 9,
	}
	rec = doReq(t, s, http.MethodPost, "/api/projects/friction/example", map[string]any{
		"project": rootA, "ref": ref,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unavailable example: %d %s", rec.Code, rec.Body.String())
	}
	body = rec.Body.String()
	if !strings.Contains(body, `"available":false`) || strings.Contains(body, "leaked") || strings.Contains(body, "shell.run") || strings.Contains(body, `"count"`) {
		t.Fatalf("unavailable example carried extra fields: %s", body)
	}

	// An unknown method is distinct: 501 unavailable.
	f3, agents3 := projectFrictionFleet(t, rootA)
	if _, err := f3.projectChildFor(context.Background(), rootA); err != nil {
		t.Fatalf("projectChildFor: %v", err)
	}
	agents3[rootA].handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "project/friction" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	s3 := NewServer(f3)
	rec = doReq(t, s3, http.MethodPost, "/api/projects/friction", map[string]any{
		"project": rootA,
	}, nil)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "unavailable") {
		t.Fatalf("unsupported child: %d %s", rec.Code, rec.Body.String())
	}

	// A transient upstream failure is retryable and echoes no path or text.
	agents[rootA].results["project/friction"] = map[string]any{
		"reviewedAt": "2026-12-23T10:00:00Z", "sampled": 1, "buckets": []any{},
	}
	agents[rootA].refusals = map[string]*childError{
		"project/friction": {Code: -32000, Message: "history read failed at /home/secret/marshal.db"},
	}
	rec = doReq(t, s, http.MethodPost, "/api/projects/friction", map[string]any{
		"project": rootA,
	}, nil)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "retryable") {
		t.Fatalf("failed upstream read: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "/home/secret") {
		t.Errorf("transient error leaked a path: %s", rec.Body.String())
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
