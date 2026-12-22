package bridge

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"marshal/web/bridge/contract"
)

// treeOf reads every file under dir, so a test can say nothing in it moved.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	return out
}

// TestMarshalRoutesSayTheyAreNotAvailable holds the five routes to an honest
// refusal until plans MA-1 to MA-3 replace them: 501, in words, and nothing the
// daemon keeps is changed by asking.
func TestMarshalRoutesSayTheyAreNotAvailable(t *testing.T) {
	fx := newCoordinatorFixture(t)
	fx.create(contract.CoordinatorCreateRequest{RequestID: "before", Title: "Before"})
	dir := filepath.Join(fx.f.stateDir, coordinatorStateSubpath)
	before := treeOf(t, dir)
	if len(before) == 0 {
		t.Fatal("the coordinator keeps no state, so this test could not see a change")
	}

	for _, route := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/marshal/home", nil},
		{http.MethodGet, "/api/marshal/watch", nil},
		{http.MethodPost, "/api/marshal/decisions/d-1/answer", contract.MarshalAnswerRequest{OptionID: "merge"}},
		{http.MethodPost, "/api/marshal/watching", contract.MarshalWatchingRequest{Paused: true}},
		{http.MethodPost, "/api/marshal/commitments/c-1/drop", nil},
	} {
		rec := doReq(t, fx.srv, route.method, route.path, route.body, nil)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s = %d %s, want 501", route.method, route.path, rec.Code, rec.Body)
			continue
		}
		var answer map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || answer["error"] != marshalUnavailable {
			t.Errorf("%s %s says %s", route.method, route.path, rec.Body)
		}
	}

	after := treeOf(t, dir)
	if len(after) != len(before) {
		t.Fatalf("asking changed the state: %d files, then %d", len(before), len(after))
	}
	for path, data := range before {
		if after[path] != data {
			t.Errorf("asking changed %s", path)
		}
	}
}

// TestMarshalRoutesCheckTheirShape refuses a malformed request before it says
// anything about availability, as the real routes will.
func TestMarshalRoutesCheckTheirShape(t *testing.T) {
	fx := newCoordinatorFixture(t)
	for path, body := range map[string]any{
		"/api/marshal/decisions/d-1/answer": map[string]any{},
		"/api/marshal/watching":             map[string]any{"pause": true},
	} {
		if rec := doReq(t, fx.srv, http.MethodPost, path, body, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s with %v = %d, want 400", path, body, rec.Code)
		}
	}
}
