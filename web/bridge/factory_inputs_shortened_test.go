// web/bridge/factory_inputs_shortened_test.go — an approved input the pack has
// to cut says it was shortened, by how much, and where the whole input is
// (design D5).
package bridge

import (
	"context"
	"strings"
	"testing"
)

// TestShortenedInputSaysSo is the third half of D5: the input pack a reviewer's
// report is synthesized from used to end mid-sentence at its cap. It now says it
// was shortened, by how much, and where the whole input is in the checkout.
func TestShortenedInputSaysSo(t *testing.T) {
	i := loopItem()
	plan := strings.Repeat("x", factorySynthPlanMaxRunes+500)
	i.Approvals[0].Plan = plan

	w := &factoryWorkers{}
	req := w.factorySynthRequest(context.Background(), i, FactoryEffect{
		ID: "op-1", Kind: "review", ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head",
	}, FactoryWorker{Role: "reviewer"}, factoryTurnOutput{})

	if len([]rune(req.Plan)) <= factorySynthPlanMaxRunes {
		t.Fatalf("the plan was not shortened at all: %d runes", len([]rune(req.Plan)))
	}
	if !strings.HasPrefix(req.Plan, plan[:64]) {
		t.Fatal("the shortened input does not start with the approved plan")
	}
	tail := req.Plan[len(req.Plan)-240:]
	for _, want := range []string{
		"shortened",
		"8192",
		"8692",
		"docs/marshal-factory/item/plan.md",
	} {
		if !strings.Contains(tail, want) {
			t.Fatalf("the shortened input does not say %q; it ends with:\n%s", want, tail)
		}
	}
	// It ends with the notice, so nothing is cut after it.
	if !strings.HasSuffix(strings.TrimSpace(req.Plan), "]") {
		t.Fatalf("the shortened input does not end with its notice:\n%s", tail)
	}
}

// TestInputWithinItsBoundIsUnchanged proves nothing is added to an input the
// pack fits: the notice appears only where a cut actually happened.
func TestInputWithinItsBoundIsUnchanged(t *testing.T) {
	i := loopItem()
	w := &factoryWorkers{}
	req := w.factorySynthRequest(context.Background(), i, FactoryEffect{
		ID: "op-1", Kind: "review", ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head",
	}, FactoryWorker{Role: "reviewer"}, factoryTurnOutput{})
	if req.Plan != i.Approvals[0].Plan {
		t.Fatalf("an input within its bound was changed:\ngot  %q\nwant %q", req.Plan, i.Approvals[0].Plan)
	}
}
