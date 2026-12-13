package bridge

// Which effect kinds a restart drain admits through the short bridge-run path,
// and which it is entitled to hold (R6).
//
// The set in factoryBridgeEffects is explicit, and the catalogue underneath it
// grows: `update` — a moved target merged into the published head and pushed —
// arrived in factoryEffects.Execute after this plan was authored, and nothing
// then said which side of the drain's decision it was on. The consequence is
// quiet: an item whose next step is an `update` stays prepared for the whole
// drain, so the stall R6 removes is still there for that one kind.
//
// So the classification is tested in both directions. Every kind Execute
// dispatches must be named either bridge-run or held, so a new kind is a
// decision rather than an omission, and every kind named bridge-run is proved
// admitted while a worker turn holds the drain.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"testing"
	"time"
)

// heldEffectKinds are the kinds Execute dispatches that a drain holds: a spawn
// starts an agent, a turn is exactly the work a full drain waits for, and a
// park, a resume or a pull-request state flip changes an agent's or a forge
// record's state rather than making progress.
var heldEffectKinds = map[string]string{
	"spawn":     "starts an agent, which a full drain must not do",
	"implement": "a worker turn: exactly the work a full drain waits for",
	"review":    "a worker turn: exactly the work a full drain waits for",
	"park":      "changes a worker's state rather than making progress",
	"resume":    "changes a worker's state rather than making progress",
	"set_ready": "changes a forge record's state rather than making progress",
	"set_draft": "changes a forge record's state rather than making progress",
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

// dispatchedEffectKinds reads factory_effects.go and returns the kinds
// factoryEffects.Execute switches on.
func dispatchedEffectKinds(t *testing.T) []string {
	t.Helper()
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
					lit, ok := expr.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					kinds = append(kinds, strings.Trim(lit.Value, `"`))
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
