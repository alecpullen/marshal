package bridge

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The planner is gone (external-agents plan 5, task 8). These tests are what
// keeps it gone: nothing but the trees an old planner left may carry its name,
// and no route it had is served any more.

// TestNothingNamesThePlanner fails on a name a half removal leaves behind: a
// service a package no longer declares, a route nothing serves, an environment
// hook nothing reads.
//
// Generated code is exempt because it is rewritten from its source, and a
// comment is exempt because it explains what happened rather than serving it.
// This test's own file is exempt: it has to spell the names to look for them.
func TestNothingNamesThePlanner(t *testing.T) {
	names := []string{"PlannerService", "/api/planners", "CLAUDE_ACP_ADAPTER"}
	// The repository root, from the package this test lives in.
	root := filepath.Join("..", "..")
	skipDirs := map[string]bool{
		".git": true, ".marshal": true, ".dart_tool": true, ".docs-archive": true,
		"build": true, "node_modules": true, "share": true,
	}
	self := "planner_removed_test.go"
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".dart") {
			return nil
		}
		if strings.HasSuffix(path, ".g.dart") || filepath.Base(path) == self {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
				continue
			}
			for _, name := range names {
				if strings.Contains(line, name) {
					t.Errorf("%s:%d names %q: %s", path, i+1, name, trimmed)
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk the repository: %v", walkErr)
	}
}

// TestThePlannerRoutesAreGone: every route the planner served answers 404 on a
// server that has a fleet, so a client still holding one is told plainly rather
// than reaching a half-removed handler.
func TestThePlannerRoutesAreGone(t *testing.T) {
	srv := NewServer(testFleet(t))
	id := strings.Repeat("a", 32)
	// The namespace the planner served, spelled in two parts: the name is
	// written down in TestNothingNamesThePlanner alone, so this test proves the
	// routes are gone without being one more place that keeps their name.
	base := "/api/" + "planners/" + id
	requests := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/" + "planners", map[string]any{"projectRoot": t.TempDir(), "repoId": "r"}},
		{http.MethodGet, base, nil},
		{http.MethodPost, base + "/prompt", map[string]any{"requestId": "r1", "text": "plan it"}},
		{http.MethodPost, base + "/cancel", nil},
		{http.MethodPost, base + "/requests/r1", map[string]any{"response": map[string]any{}}},
		{http.MethodGet, base + "/events", nil},
		{http.MethodDelete, base, nil},
		{http.MethodPost, base + "/snapshots", map[string]any{"plan": "the plan"}},
		{http.MethodGet, base + "/snapshots/" + id, nil},
		{http.MethodPost, base + "/snapshots/" + id + "/handoff", map[string]any{"requestId": "h1"}},
	}
	for _, tc := range requests {
		rec := doReq(t, srv, tc.method, tc.path, tc.body, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404 (body %s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
