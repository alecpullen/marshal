package bridge

// Which effect kinds a restart drain admits through the short bridge-run path,
// and which it is entitled to hold (R6).
//
// The set in factoryBridgeEffects is explicit, and the catalogue underneath it
// grows: `update` — a moved target merged into the published head and pushed —
// and then `retire` — a finished item's checkout reclaimed — both arrived in
// factoryEffects.Execute after this plan was authored, and nothing then said
// which side of the drain's decision they were on. The consequence is quiet: an
// item whose next step is an `update` stays prepared for the whole drain, so the
// stall R6 removes is still there for that one kind.
//
// So the classification is tested in both directions. Every kind Execute
// dispatches must be named either bridge-run or held, so a new kind is a
// decision rather than an omission, and every kind named bridge-run is proved
// admitted while a worker turn holds the drain.
//
// A kind may reach the switch through a constant rather than a literal —
// `retire` is `case factoryRetireKind` — so the parse resolves those too. It
// reads only literals, which is how `retire` sat in neither map while this test
// passed: the omission it exists to stop, hidden by the form the case was
// written in.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

// heldEffectKinds are the kinds Execute dispatches that a drain holds: a spawn
// starts an agent, a turn is exactly the work a full drain waits for, and a
// park, a resume, a pull-request state flip or a retirement changes an agent's,
// a forge record's or a checkout's state rather than making progress.
var heldEffectKinds = map[string]string{
	"spawn":           "starts an agent, which a full drain must not do",
	"implement":       "a worker turn: exactly the work a full drain waits for",
	"describe":        "a worker turn: exactly the work a full drain waits for",
	"review":          "a worker turn: exactly the work a full drain waits for",
	"park":            "changes a worker's state rather than making progress",
	"resume":          "changes a worker's state rather than making progress",
	"set_ready":       "changes a forge record's state rather than making progress",
	"set_draft":       "changes a forge record's state rather than making progress",
	"close_pr":        "closes a forge pull request: a state flip nobody waits on",
	"retire":          "reclaims a finished item's checkout: housekeeping nobody waits on",
	"verify_criteria": "runs approved checks against the candidate in a worker's session: bounded host work a full drain waits for, never a state flip",
}

// effectKindSelector reports whether expr is `e.Kind`, the switch Execute
// dispatches on.
func effectKindSelector(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil || sel.Sel.Name != "Kind" {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == "e"
}

// effectKindConstants reads the bridge package's non-test sources for the string
// constants a case may name. `retire` is dispatched as `case factoryRetireKind`,
// and a parser that read only literals skipped it without a word — so it sat in
// neither map while this test passed.
func effectKindConstants(t *testing.T) map[string]string {
	t.Helper()
	pkgs, err := parser.ParseDir(token.NewFileSet(), ".", func(info os.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parse the bridge package: %v", err)
	}
	consts := make(map[string]string)
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				decl, ok := n.(*ast.GenDecl)
				if !ok || decl.Tok != token.CONST {
					return true
				}
				for _, spec := range decl.Specs {
					value, ok := spec.(*ast.ValueSpec)
					if !ok || len(value.Values) != 1 {
						continue
					}
					lit, ok := value.Values[0].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					for _, name := range value.Names {
						consts[name.Name] = strings.Trim(lit.Value, `"`)
					}
				}
				return true
			})
		}
	}
	if len(consts) == 0 {
		t.Fatal("no string constants in the bridge package: nothing a case names could be resolved")
	}
	return consts
}

// effectKindName is the kind one case expression names: a string literal as
// written, or the string constant it names. A form neither covers is a failure,
// not a skip, so a new kind cannot enter the switch unseen.
func effectKindName(consts map[string]string, expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		return strings.Trim(e.Value, `"`), true
	case *ast.Ident:
		kind, ok := consts[e.Name]
		return kind, ok
	}
	return "", false
}

// dispatchedEffectKinds reads factory_effects.go and returns the kinds
// factoryEffects.Execute switches on.
func dispatchedEffectKinds(t *testing.T) []string {
	t.Helper()
	consts := effectKindConstants(t)
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "factory_effects.go", nil, 0)
	if err != nil {
		t.Fatalf("parse factory_effects.go: %v", err)
	}
	var kinds []string
	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Execute" || fn.Recv == nil || fn.Body == nil {
			return true
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok || !effectKindSelector(sw.Tag) {
				return true
			}
			for _, stmt := range sw.Body.List {
				clause, ok := stmt.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, expr := range clause.List {
					kind, ok := effectKindName(consts, expr)
					if !ok {
						t.Fatalf("factoryEffects.Execute switches on %s, which is neither a string literal "+
							"nor a string constant this test can resolve: write the kind as one of them, "+
							"so the drain's classification can see it", types.ExprString(expr))
					}
					kinds = append(kinds, kind)
				}
			}
			return true
		})
		return false
	})
	if len(kinds) == 0 {
		t.Fatal("factoryEffects.Execute declares no effect kinds; the parse found nothing to classify")
	}
	return kinds
}

// TestBridgeEffectKinds: every kind the effects adapter dispatches is decided —
// admitted while something longer holds the drain, or held — and the two
// declarations agree with the map the adapter reads.
func TestBridgeEffectKinds(t *testing.T) {
	dispatched := dispatchedEffectKinds(t)
	seen := make(map[string]bool, len(dispatched))
	for _, kind := range dispatched {
		seen[kind] = true
		bridgeRun, held := factoryBridgeEffects[kind], heldEffectKinds[kind] != ""
		switch {
		case bridgeRun && held:
			t.Errorf("%s is both bridge-run and held: a kind is one or the other", kind)
		case !bridgeRun && !held:
			t.Errorf("factoryEffects.Execute dispatches %q, which the drain classifies nowhere: "+
				"name it in factoryBridgeEffects if a drain should admit it while something longer holds, "+
				"or in heldEffectKinds if a drain may wait for it — an omission stalls the item for the whole drain", kind)
		}
	}
	for kind := range factoryBridgeEffects {
		if !seen[kind] {
			t.Errorf("factoryBridgeEffects admits %q, which Execute never dispatches", kind)
		}
	}
	for kind := range heldEffectKinds {
		if !seen[kind] {
			t.Errorf("heldEffectKinds names %q, which Execute never dispatches", kind)
		}
	}
}

// TestEveryBridgeEffectKindRunsWhileAWorkerTurnHoldsTheDrain: the set is not a
// sample. Every kind in it is admitted while a worker turn holds the drain, and
// each holds its own reservation until its outcome is journalled — `update`
// beside `restack`, because a moved target is the same seconds-long git work.
func TestEveryBridgeEffectKindRunsWhileAWorkerTurnHoldsTheDrain(t *testing.T) {
	kinds := make([]string, 0, len(factoryBridgeEffects))
	for kind := range factoryBridgeEffects {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)

	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) {
			x := newDrainEffectsFixture(t)
			spawnHeldByATurn(t, x)
			waitingDrain(t, x)

			admitted, release, item := dispatchParked(t, x, FactoryEffect{
				ID: "op-" + kind, Kind: kind, Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
			})
			if !admitted {
				t.Fatalf("a %s did not run while a worker turn held the drain: %+v", kind, x.c.Status())
			}
			if got := x.lastEffect(t, item.ID); got.Status != "dispatched" {
				t.Fatalf("the %s is %q, want dispatched", kind, got.Status)
			}
			release()
			waitFor(t, 5*time.Second, "the "+kind+" to release its reservation", func() bool {
				return len(x.blockers()) == 1
			})
		})
	}
}
