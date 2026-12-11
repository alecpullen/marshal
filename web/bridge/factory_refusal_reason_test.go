package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// refusal is the 409 body a Studio client reads.
type refusal struct {
	Code           string `json:"code"`
	Error          string `json:"error"`
	Reason         string `json:"reason"`
	CurrentVersion uint64 `json:"currentVersion"`
	Stale          bool   `json:"stale"`
}

// postAbsent sends cmd the way the Studio does: a field it did not set is
// absent, not null (null routing is invalid input, not "unchanged").
func (f *factoryCompletionHTTP) postAbsent(t *testing.T, id string, cmd FactoryCommand) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"implementerRouting", "reviewerRouting", "replacement"} {
		if string(fields[key]) == "null" {
			delete(fields, key)
		}
	}
	raw, _ = json.Marshal(fields)
	req := testJSONRequest(http.MethodPost, "/api/factory/items/"+id+"/commands", string(raw))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func (f *factoryCompletionHTTP) refuse(t *testing.T, id string, cmd FactoryCommand) refusal {
	t.Helper()
	rec := f.postAbsent(t, id, cmd)
	if rec.Code != http.StatusConflict {
		t.Fatalf("%s: status %d, body %s", cmd.Kind, rec.Code, rec.Body.String())
	}
	var body refusal
	decodeBody(t, rec, &body)
	if body.Code != "conflict" {
		t.Fatalf("%s: code %q", cmd.Kind, body.Code)
	}
	if strings.TrimSpace(body.Reason) == "" || body.Reason == factoryConflictReasonFallback {
		t.Fatalf("%s: the refusal carries no reason of its own: %s", cmd.Kind, rec.Body.String())
	}
	return body
}

// A refused command says why. The live case was a Retry refused with a bare
// {"code":"conflict","error":"factory conflict","currentVersion":88} at the
// version the item was already at: nothing had changed, and nothing said what
// the person should do.
func TestFactoryHTTPRefusalsGiveTheirReason(t *testing.T) {
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	f := newFactoryCompletionHTTP(t, forge, forge)
	item := f.item(t, f.root, 12)

	cases := []struct {
		name string
		cmd  FactoryCommand
		want string
	}{
		{"a stale version", FactoryCommand{RequestID: "r-stale", Kind: "complete", ExpectedVersion: item.Version + 5}, "moved on"},
		{"answer with nothing asked", FactoryCommand{RequestID: "r-answer", Kind: "answer", ExpectedVersion: item.Version, DecisionID: "d", Answer: "x"}, "already answered"},
		{"retry with nothing to retry", FactoryCommand{RequestID: "r-retry", Kind: "retry", ExpectedVersion: item.Version, DecisionID: "d", Reason: "x", AdditionalRounds: 1}, "already answered"},
		{"accept with nothing to accept", FactoryCommand{RequestID: "r-accept", Kind: "accept", ExpectedVersion: item.Version, DecisionID: "d", Reason: "x"}, "no longer stopped"},
		{"reopen what is not complete", FactoryCommand{RequestID: "r-reopen", Kind: "reopen", ExpectedVersion: item.Version}, "not complete"},
		{"an unknown kind", FactoryCommand{RequestID: "r-unknown", Kind: "teleport", ExpectedVersion: item.Version}, "not a command"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := f.refuse(t, item.ID, tc.cmd)
			if !strings.Contains(got.Reason, tc.want) {
				t.Fatalf("reason %q does not say %q", got.Reason, tc.want)
			}
			if got.CurrentVersion != item.Version {
				t.Fatalf("currentVersion %d, want %d", got.CurrentVersion, item.Version)
			}
			if got.Stale != (tc.name == "a stale version") {
				t.Fatalf("stale=%v for %s: only a version behind is stale", got.Stale, tc.name)
			}
		})
	}

	// Complete twice: the second is the item already being complete, at the
	// version the first left it.
	done := f.command(t, item.ID, FactoryCommand{RequestID: "c-1", Kind: "complete", ExpectedVersion: item.Version})
	again := f.refuse(t, item.ID, FactoryCommand{RequestID: "c-2", Kind: "complete", ExpectedVersion: done.Version})
	if !strings.Contains(again.Reason, "already complete") || again.CurrentVersion != done.Version {
		t.Fatalf("second complete: %+v", again)
	}

	// A merge on an item that closed in the meantime names the version it moved
	// to, so the Studio can read the item again and say what happened.
	closed := f.item(t, f.root, 13)
	now := time.Now().UTC()
	moved, err := f.store.Update(closed.ID, "close-"+closed.ID, closed.Version, json.RawMessage(`{"kind":"close"}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	merge := f.refuse(t, closed.ID, FactoryCommand{
		RequestID: "m-1", Kind: "merge_and_complete", ExpectedVersion: closed.Version,
		Completion: &FactoryCompletionCommand{PRs: []FactoryCompletionPR{{RepoID: "repo", Number: 13, NodeID: "node-13", HeadSHA: "head-13", BaseRef: "main"}}, Strategy: "squash", CompleteAfter: true},
	})
	if merge.CurrentVersion != moved.Version || !strings.Contains(merge.Reason, "version") {
		t.Fatalf("merge on a moved item: %+v (item is at %d)", merge, moved.Version)
	}
}

// Retry and accept refuse an item that is not at a quiet boundary, and each of
// those refusals names what is not quiet.
func TestFactoryRetryPrecheckRefusalsGiveTheirReason(t *testing.T) {
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	f := newFactoryCompletionHTTP(t, forge, forge)
	retry := func(item FactoryItem, id string) FactoryCommand {
		return FactoryCommand{RequestID: id, Kind: "retry", ExpectedVersion: item.Version, DecisionID: "d", Reason: "x", AdditionalRounds: 1}
	}

	recovering := f.item(t, f.root, 12)
	recovering, err := f.store.Update(recovering.ID, "recovering", recovering.Version, json.RawMessage(`{"k":"recovering"}`), func(dst *FactoryItem) error {
		dst.State = "recovering"
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if got := f.refuse(t, recovering.ID, retry(recovering, "retry-recovering")); !strings.Contains(got.Reason, "recovering") {
		t.Fatalf("a retry while recovering said %q", got.Reason)
	}

	for _, status := range []string{"dispatched", "uncertain"} {
		busy := f.item(t, f.root, 12)
		busy, err := f.store.Update(busy.ID, "busy-"+status, busy.Version, json.RawMessage(`{"k":"`+status+`"}`), func(dst *FactoryItem) error {
			dst.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: status}}
			return nil
		}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		got := f.refuse(t, busy.ID, retry(busy, "retry-"+status))
		if !strings.Contains(got.Reason, "implement") || !strings.Contains(got.Reason, status) {
			t.Fatalf("a retry over a %s effect said %q", status, got.Reason)
		}
		// An acceptance is held to the same boundary.
		acc := f.refuse(t, busy.ID, FactoryCommand{RequestID: "accept-" + status, Kind: "accept", ExpectedVersion: busy.Version, DecisionID: "d", Reason: "x"})
		if !strings.Contains(acc.Reason, status) {
			t.Fatalf("an accept over a %s effect said %q", status, acc.Reason)
		}
	}
}

// TestFactoryCommandPathHasNoBareConflicts keeps the refusals above from
// regressing as new ones are added: in the functions a person's command passes
// through, a refusal is the sentinel wrapped with a reason, never the sentinel
// returned by itself (which reaches the Studio as "factory conflict").
func TestFactoryCommandPathHasNoBareConflicts(t *testing.T) {
	check := map[string][]string{
		"factory_controller.go": {"command", "factoryApplyCommandFrom", "factoryApplyCompletion"},
		"factory_store.go":      {"UpdateWithView", "replayRequest", "ReplaceDraft"},
	}
	for file, funcs := range check {
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{}
		for _, name := range funcs {
			want[name] = true
		}
		seen := map[string]bool{}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !want[fn.Name.Name] {
				continue
			}
			seen[fn.Name.Name] = true
			ast.Inspect(fn, func(n ast.Node) bool {
				ret, ok := n.(*ast.ReturnStmt)
				if !ok {
					return true
				}
				for _, r := range ret.Results {
					if id, ok := r.(*ast.Ident); ok && id.Name == "ErrFactoryConflict" {
						t.Errorf("%s: %s returns ErrFactoryConflict without a reason at %s", file, fn.Name.Name, fset.Position(id.Pos()))
					}
				}
				return true
			})
		}
		for name := range want {
			if !seen[name] {
				t.Errorf("%s: no function %s to check; update the list", file, name)
			}
		}
	}
}

// An approval of an item that is no longer a draft says so. It is applied
// straight to the journal's rule: the HTTP route checks the project's trust
// before it ever reaches it.
func TestFactoryApplyRefusalsGiveTheirReason(t *testing.T) {
	now := time.Now().UTC()
	item := FactoryItem{ID: "i", State: "checking"}
	for name, cmd := range map[string]FactoryCommand{
		"approve":   {Kind: "approve"},
		"stop":      {Kind: "stop"},
		"answer":    {Kind: "answer", DecisionID: "d", Answer: "x"},
		"retry":     {Kind: "retry", DecisionID: "d", Reason: "x"},
		"reconcile": {Kind: "recover"},
	} {
		got := item
		if name == "stop" {
			got.State = "closed"
		}
		err := factoryApplyCommand(&got, cmd, now)
		if err == nil || !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("%s: err=%v, want a conflict", name, err)
		}
		if reason := factoryConflictReason(err); reason == factoryConflictReasonFallback {
			t.Fatalf("%s: the conflict carries no reason: %v", name, err)
		}
	}
}

// An MCP factory tool carries the same reason, so an agent told "conflict" is
// also told what to do about it.
func TestMCPFactoryFailureCarriesTheConflictReason(t *testing.T) {
	got := factoryFailureOf(fmt.Errorf("%w: the decision was already answered; the item is checking and asks nothing now", ErrFactoryConflict))
	if got.Code != factoryCodeConflict || !strings.Contains(got.Message, "already answered") {
		t.Fatalf("failure = %+v", got)
	}
	if bare := factoryFailureOf(ErrFactoryConflict); bare.Message != "conflict with the item's current state or version" {
		t.Fatalf("a refusal with no reason changed its words: %+v", bare)
	}
	stale := factoryToolRuleFailure(&factoryStaleError{current: 4, expected: 2})
	if stale.Code != factoryCodeConflict || !strings.Contains(stale.Message, "version 4") {
		t.Fatalf("a stale version through a rule tool = %+v", stale)
	}
}
