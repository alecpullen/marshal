package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestEveryRecordedRouteHasAFragment is D7's rule: every pattern the bridge
// registers whose method is recorded has a fragment in auditFragments, so a
// record never falls back to "changed something".
//
// The walk reads the registration calls themselves rather than a hand-kept list,
// because a hand-kept list is exactly what falls behind. Constant
// concatenations are resolved too: several patterns are built from
// `"POST "+path` constants.

// auditStringValues resolves the package's string constants and local string
// literals, so a pattern written as a concatenation can be read.
func auditStringValues(t *testing.T) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	files, err := filepathGlobGo()
	if err != nil {
		t.Fatal(err)
	}
	exprs := map[string]ast.Expr{}
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range value.Names {
					if len(value.Values) == 0 {
						continue
					}
					expr := value.Values[0]
					if i < len(value.Values) {
						expr = value.Values[i]
					}
					exprs[ident.Name] = expr
				}
			}
		}
	}
	out := map[string]string{}
	resolving := map[string]bool{}
	var eval func(ast.Expr) (string, bool)
	eval = func(e ast.Expr) (string, bool) {
		switch x := e.(type) {
		case *ast.BasicLit:
			if x.Kind != token.STRING {
				return "", false
			}
			s, err := strconv.Unquote(x.Value)
			if err != nil {
				return "", false
			}
			return s, true
		case *ast.BinaryExpr:
			if x.Op != token.ADD {
				return "", false
			}
			left, ok := eval(x.X)
			if !ok {
				return "", false
			}
			right, ok := eval(x.Y)
			if !ok {
				return "", false
			}
			return left + right, true
		case *ast.ParenExpr:
			return eval(x.X)
		case *ast.Ident:
			if s, ok := out[x.Name]; ok {
				return s, true
			}
			expr, ok := exprs[x.Name]
			if !ok || resolving[x.Name] {
				return "", false
			}
			resolving[x.Name] = true
			s, ok := eval(expr)
			delete(resolving, x.Name)
			if ok {
				out[x.Name] = s
			}
			return s, ok
		}
		return "", false
	}
	// Evaluate repeatedly until no new name resolves: one constant may name
	// another declared later, and one pass would leave it to order.
	for changed := true; changed; {
		changed = false
		for name, expr := range exprs {
			if _, ok := out[name]; ok {
				continue
			}
			resolving[name] = true
			s, ok := eval(expr)
			delete(resolving, name)
			if ok {
				out[name] = s
				changed = true
			}
		}
	}
	return out
}

// filepathGlobGo lists the package's non-test Go files.
func filepathGlobGo() ([]string, error) {
	entries, err := os.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		files = append(files, e.Name())
	}
	return files, nil
}

// auditRegisteredPatterns returns every pattern registered on the bridge's mux,
// read from the registration calls themselves, and the file and line each was
// registered at.
type auditPattern struct {
	pattern string
	at      string
}

func auditRegisteredPatterns(t *testing.T) []auditPattern {
	t.Helper()
	consts := auditStringValues(t)
	fset := token.NewFileSet()
	files, err := filepathGlobGo()
	if err != nil {
		t.Fatal(err)
	}
	var out []auditPattern
	var eval func(ast.Expr) (string, bool)
	eval = func(e ast.Expr) (string, bool) {
		switch x := e.(type) {
		case *ast.BasicLit:
			if x.Kind != token.STRING {
				return "", false
			}
			s, err := strconv.Unquote(x.Value)
			if err != nil {
				return "", false
			}
			return s, true
		case *ast.Ident:
			s, ok := consts[x.Name]
			return s, ok
		case *ast.BinaryExpr:
			if x.Op != token.ADD {
				return "", false
			}
			left, ok := eval(x.X)
			if !ok {
				return "", false
			}
			right, ok := eval(x.Y)
			if !ok {
				return "", false
			}
			return left + right, true
		case *ast.ParenExpr:
			return eval(x.X)
		}
		return "", false
	}
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			pattern, ok := eval(call.Args[0])
			if !ok {
				t.Errorf("%s: a route's pattern is not a string literal or a constant concatenation: cannot check it has a fragment",
					fset.Position(call.Pos()))
				return true
			}
			// This package's bridge registers under /api/ and /mcp. The egress
			// control link has a mux of its own (POST /log, POST /blocked,
			// GET /policy), which no request record ever sees.
			path := pattern
			if method, rest, ok := strings.Cut(pattern, " "); ok && !strings.HasPrefix(method, "/") {
				path = rest
			}
			if path != "/mcp" && !strings.HasPrefix(path, "/api/") {
				return true
			}
			out = append(out, auditPattern{pattern: pattern, at: fset.Position(call.Pos()).String()})
			return true
		})
	}
	if len(out) == 0 {
		t.Fatal("no routes were found; the registration scan has to be checked before it can hold anything")
	}
	return out
}

// patternMethod is the method a pattern carries, or "" when it carries none:
// a pattern with no method matches every method.
func patternMethod(pattern string) (method, path string) {
	if m, rest, ok := strings.Cut(pattern, " "); ok && !strings.HasPrefix(m, "/") {
		return m, rest
	}
	return "", pattern
}

// recordedMethods is the methods a record can carry for a pattern: the one it
// names, or every recorded method when it names none.
var recordedMethods = []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

func TestEveryRecordedRouteHasAFragment(t *testing.T) {
	patterns := auditRegisteredPatterns(t)
	seen := map[string]bool{}
	// The socket's own routes are not registered on a mux; they are checked
	// by TestEverySocketRouteHasAFragment, and marked seen here so the reverse
	// check below does not call them stale.
	for _, route := range socketRoutes {
		seen[route.method+" "+route.path] = true
	}
	for _, p := range patterns {
		method, path := patternMethod(p.pattern)
		methods := recordedMethods
		if method != "" {
			if !auditRecordsMethod(method) {
				continue
			}
			methods = []string{method}
		}
		for _, m := range methods {
			route := m + " " + path
			seen[route] = true
			frag, ok := auditFragments[route]
			if !ok {
				t.Errorf("%s (%s) is a recorded route the fragments table does not name: add its fragment to auditFragments", route, p.at)
				continue
			}
			if frag.Fragment == "" && len(frag.ByKind) == 0 && len(frag.ByTool) == 0 {
				t.Errorf("%s (%s) has no fragment in auditFragments", route, p.at)
			}
		}
	}
	// The other direction: a table entry for a route this package no longer
	// registers is a stale word nobody can reach.
	for route := range auditFragments {
		if !seen[route] {
			t.Errorf("%s is in the fragments table and this package registers no such recorded route", route)
		}
	}
}

// TestEveryCommandKindHasAFragment holds the factory command route to its
// kinds: a kind the controller accepts reads the Studio's own word, so a kind
// added without one would read the route's generic "changed".
func TestEveryCommandKindHasAFragment(t *testing.T) {
	byKind := auditFragments["POST /api/factory/items/{id}/commands"].ByKind
	kinds := factorySwitchKinds(t)
	seen := map[string]bool{}
	for _, kind := range kinds {
		seen[kind] = true
		if byKind[kind] == "" {
			t.Errorf("%q is a command kind the controller accepts and the fragments table has no word for it", kind)
		}
	}
	for kind := range byKind {
		if !seen[kind] {
			t.Errorf("%q is in the fragments table and the controller no longer accepts it", kind)
		}
	}
}

// stateChangingMCPTools is every tool this bridge defines that changes state:
// the fleet, factory and coordinator tools, minus the read-only ones. A
// dry-run call changes nothing and records nothing, which is the existing
// dry-run test's concern.
func stateChangingMCPTools() []string {
	names := map[string]bool{}
	for _, definition := range mcpToolDefinitions() {
		if name, _ := definition["name"].(string); name != "" {
			names[name] = true
		}
	}
	for _, definition := range coordinatorMCPToolDefinitions() {
		if name, _ := definition["name"].(string); name != "" {
			names[name] = true
		}
	}
	for _, definition := range coordinatorHandoffToolDefinitions() {
		if name, _ := definition["name"].(string); name != "" {
			names[name] = true
		}
	}
	out := make([]string, 0, len(names))
	for name := range names {
		if mcpToolChangesState(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func TestEveryStateChangingMCPToolHasAFragment(t *testing.T) {
	frag := auditFragments["POST /mcp"]
	if len(frag.ByTool) == 0 {
		t.Fatal("POST /mcp has no tool fragments in auditFragments")
	}
	seen := map[string]bool{}
	for _, name := range stateChangingMCPTools() {
		seen[name] = true
		if frag.ByTool[name] == "" {
			t.Errorf("the MCP tool %q changes state and the fragments table has no word for it", name)
		}
	}
	for name := range frag.ByTool {
		if !seen[name] {
			t.Errorf("%q is in the fragments table and no state-changing MCP tool is defined under that name", name)
		}
	}
}

// TestARecordSummaryFollowsTheTable pins D7's decision 3: the recorder fills
// the summary from the table when it commits, so a handler cannot forget it.
func TestARecordSummaryFollowsTheTable(t *testing.T) {
	s, log := testServerWithRecords(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})

	rec := doReq(t, s, "POST", "/api/clients", map[string]any{"name": "laptop"},
		map[string]string{"X-Auth-User": "alice"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create client: status %d, body %s", rec.Code, rec.Body)
	}
	got := records(t, log)
	if len(got) != 1 {
		t.Fatalf("one change left %d records, want 1: %+v", len(got), got)
	}
	if got[0].Summary != "added an MCP client" {
		t.Fatalf("summary = %q, want the table's fragment %q", got[0].Summary, "added an MCP client")
	}
}

// TestAFactoryCommandSummaryNamesItsKind pins that the command route's summary
// is the word for the kind that ran, not the route's generic verb.
func TestAFactoryCommandSummaryNamesItsKind(t *testing.T) {
	want := auditFragmentFor("POST /api/factory/items/{id}/commands", "approve", "")
	if want != "approved" {
		t.Fatalf("the approve fragment = %q, want the Studio's own word", want)
	}
	// A kind the table has no word for falls back to the route's own fragment,
	// which the command-kind test is what fails naming it.
	if got := auditFragmentFor("POST /api/factory/items/{id}/commands", "no_such_kind", ""); got != "changed" {
		t.Fatalf("an unknown kind's fragment = %q, want the route's own %q", got, "changed")
	}
}

// TestAThreadPressSummaryNamesItsChoice pins the card press route's two words:
// a drafts press is not recorded as having started anything.
func TestAThreadPressSummaryNamesItsChoice(t *testing.T) {
	const route = "POST /api/threads/{id}/ready/{card}/press"
	if got := auditFragmentFor(route, "start", ""); got != "started a thread's plans" {
		t.Fatalf("a start press reads %q", got)
	}
	if got := auditFragmentFor(route, "drafts", ""); got != "submitted a thread's plans as drafts" {
		t.Fatalf("a drafts press reads %q", got)
	}
}

// TestEverySocketRouteHasAFragment is D7's rule for the routes the local
// socket serves before the shared mux (P4 D3, P6 B5, D9, plans 5 and 7). The
// table is the one SocketHandler dispatches from and routeFor resolves a
// record's template from, so a route added there without a fragment fails, and
// a record of it names its template rather than the concrete path.
func TestEverySocketRouteHasAFragment(t *testing.T) {
	if len(socketRoutes) == 0 {
		t.Fatal("no socket routes were found; the table has to be checked before it can hold anything")
	}
	s := NewServer(nil)
	for _, route := range socketRoutes {
		key := route.method + " " + route.path
		frag, ok := auditFragments[key]
		if !ok {
			t.Errorf("%s is a recorded socket route the fragments table does not name: add its fragment to auditFragments", key)
			continue
		}
		if !auditRecordsMethod(route.method) {
			continue
		}
		if frag.Fragment == "" && len(frag.ByKind) == 0 && len(frag.ByTool) == 0 {
			t.Errorf("%s has no fragment in auditFragments", key)
		}
		// routeFor must resolve the same template this table names, or a record
		// of one falls back to the concrete path and loses its words.
		path := strings.ReplaceAll(route.path, "{id}", "sample")
		r := httptest.NewRequest(route.method, path, nil)
		got, ids := s.routeFor(r)
		if got != key {
			t.Errorf("routeFor(%s %s) = %q, want the socket route's template %q", route.method, path, got, key)
		}
		if strings.Contains(route.path, "{id}") && ids["id"] != "sample" {
			t.Errorf("routeFor(%s %s) ids = %v, want the id it matched", route.method, path, ids)
		}
	}
}

// TestRouteForResolvesCoordinatorPeerRoutes pins that a record of the
// coordinator peer interface carries its template: the routes live on the
// service's own mux, not on the shared one, and routeFor has to ask the mux
// that dispatches them (coordinator_peer.go).
func TestRouteForResolvesCoordinatorPeerRoutes(t *testing.T) {
	s := NewServer(nil)
	s.coordinatorPeers = &coordinatorPeerService{mux: http.NewServeMux()}
	s.coordinatorPeerRoutes(s.coordinatorPeers)
	r := httptest.NewRequest(http.MethodPost, "/api/coordinator/peers/assignments/task-1/asg-1/stop", nil)
	route, ids := s.routeFor(r)
	const want = "POST /api/coordinator/peers/assignments/{task}/{assignment}/stop"
	if route != want {
		t.Fatalf("routeFor = %q, want the peer route's template %q", route, want)
	}
	if ids["task"] != "task-1" || ids["assignment"] != "asg-1" {
		t.Fatalf("ids = %v, want task-1 and asg-1", ids)
	}
}
