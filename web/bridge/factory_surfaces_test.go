package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The surface tables, held to the controller and to the tools (factory-manager
// design D2).
//
// The MCP surface fell behind the Studio because nothing noticed. These tests
// are what notices: a command kind the controller accepts without a surface, a
// table naming a tool nobody defines, and a read route with no record.

// factorySwitchKinds reads the case labels of the switch over c.Kind in
// factoryApplyCommandFrom, which is the controller's own statement of every
// command a factory item takes.
//
// It reads the source with go/ast rather than a hand-kept list because a hand
// list is exactly what fell behind: the switch is the thing that grows, and the
// test has to grow with it.
func factorySwitchKinds(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "factory_controller.go", nil, 0)
	if err != nil {
		t.Fatalf("parse factory_controller.go: %v", err)
	}
	var fn *ast.FuncDecl
	for _, decl := range file.Decls {
		d, ok := decl.(*ast.FuncDecl)
		if ok && d.Name.Name == "factoryApplyCommandFrom" {
			fn = d
			break
		}
	}
	if fn == nil {
		t.Fatal("factoryApplyCommandFrom is gone; this test has to be rewritten against whatever replaced it")
	}
	// The switch this is about tags on c.Kind. Matching the tag rather than
	// taking the first switch keeps a helper's inner switch from being read as
	// the controller's own.
	var kinds []string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		tag, ok := sw.Tag.(*ast.SelectorExpr)
		if !ok || tag.Sel.Name != "Kind" {
			return true
		}
		for _, stmt := range sw.Body.List {
			clause, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, expr := range clause.List {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("unquote %s: %v", lit.Value, err)
				}
				kinds = append(kinds, value)
			}
		}
		// The controller's switch is the one read; a nested switch on the same
		// tag is not a second command set.
		return false
	})
	if len(kinds) == 0 {
		t.Fatal("the controller's switch named no command kinds")
	}
	return kinds
}

// TestEveryCommandKindHasASurface is D2's rule: a kind the controller accepts is
// served by a tool, run through factory_act, or listed as Studio-only with a
// reason.
func TestEveryCommandKindHasASurface(t *testing.T) {
	kinds := factorySwitchKinds(t)
	seen := map[string]bool{}
	for _, kind := range kinds {
		seen[kind] = true
		surface, ok := factoryCommandSurfaces[kind]
		if !ok {
			t.Errorf("%q is a command the controller accepts and the surface table does not name: add its tool or its reason", kind)
			continue
		}
		if (surface.Tool == "") == (surface.StudioOnly == "") {
			t.Errorf("%q: exactly one of Tool and StudioOnly must be set, got %+v", kind, surface)
		}
	}
	// The other direction: a table entry for a kind the controller no longer
	// takes is a stale record of a surface nobody can reach.
	for kind := range factoryCommandSurfaces {
		if !seen[kind] {
			t.Errorf("%q is in the surface table and the controller no longer accepts it", kind)
		}
	}
}

// TestSurfaceToolsExist holds the table to the tools: a surface naming a tool
// nobody defines is a promise the list cannot keep.
func TestSurfaceToolsExist(t *testing.T) {
	defined := map[string]bool{}
	for _, definition := range factoryMCPToolDefinitions() {
		name, _ := definition["name"].(string)
		defined[name] = true
	}
	for kind, surface := range factoryCommandSurfaces {
		if surface.Tool != "" && !defined[surface.Tool] {
			t.Errorf("%q maps to %q, which factoryMCPToolDefinitions does not define", kind, surface.Tool)
		}
	}
	for route, surface := range factoryReadSurfaces {
		if surface.Tool != "" && !defined[surface.Tool] {
			t.Errorf("%s maps to %q, which factoryMCPToolDefinitions does not define", route, surface.Tool)
		}
	}
}

// factoryRegisteredReads collects the factory GET routes this package registers,
// read from the registration calls themselves.
//
// A hand-kept list would be the same kind of record that fell behind, so the
// patterns are taken from s.mux.HandleFunc's own arguments: a read route added
// tomorrow is a route this test sees without anybody remembering to add it.
func factoryRegisteredReads(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var patterns []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HandleFunc" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if strings.HasPrefix(pattern, "GET /api/factory/") {
				patterns = append(patterns, pattern)
			}
			return true
		})
	}
	if len(patterns) == 0 {
		t.Fatal("no factory GET route was found; the registration scan has to be checked before it can hold anything")
	}
	return patterns
}

// TestEveryFactoryReadHasASurface is D2's rule for reads: each factory GET route
// the Studio reads is a tool or a written reason.
func TestEveryFactoryReadHasASurface(t *testing.T) {
	routes := factoryRegisteredReads(t)
	seen := map[string]bool{}
	for _, route := range routes {
		seen[route] = true
		surface, ok := factoryReadSurfaces[route]
		if !ok {
			t.Errorf("%s is a factory read the Studio makes and the surface table does not name: add its tool or its reason", route)
			continue
		}
		if (surface.Tool == "") == (surface.StudioOnly == "") {
			t.Errorf("%s: exactly one of Tool and StudioOnly must be set, got %+v", route, surface)
		}
	}
	for route := range factoryReadSurfaces {
		if !seen[route] {
			t.Errorf("%s is in the read table and this package registers no such GET route", route)
		}
	}
}

// TestRunControlsAreTheActTool holds the run controls to the one tool that runs
// them, so a kind the status offers and the tool refuses (or the reverse)
// cannot happen quietly.
func TestRunControlsAreTheActTool(t *testing.T) {
	for _, kind := range factoryRunControls {
		surface, ok := factoryCommandSurfaces[kind]
		if !ok {
			t.Errorf("%q is a run control with no surface", kind)
			continue
		}
		// A run control is reached by factory_act, or by a dedicated tool that
		// is deliberately wider than it: discard ends a whole set
		// all-or-nothing, which is the authoring tool's path (spec 1 D1).
		if surface.Tool != factoryToolAct && surface.Tool != factoryToolDiscard {
			t.Errorf("%q is a run control and its surface is %q, want %s or %s", kind, surface.Tool, factoryToolAct, factoryToolDiscard)
		}
	}
}
