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

// TestShortenedReplacementInputNamesNoSeededCopy: the seed writes the plan and
// the spec once, from the first approval (factory_git.go), so a later revision's
// plan has no copy in the checkout. Its notice still says it was shortened and
// how much it showed, but it names the revision the rest is in — pointing at
// docs/marshal-factory/<item>/plan.md would send a reader to the older plan the
// seed actually wrote.
func TestShortenedReplacementInputNamesNoSeededCopy(t *testing.T) {
	i := loopItem()
	plan := strings.Repeat("y", factorySynthPlanMaxRunes+500)
	i.Approvals[0].Revision = 2
	i.Approvals[0].Plan = plan

	w := &factoryWorkers{}
	req := w.factorySynthRequest(context.Background(), i, FactoryEffect{
		ID: "op-1", Kind: "review", ApprovalRevision: 2, ExpectedBase: "base", ExpectedHead: "head",
	}, FactoryWorker{Role: "reviewer"}, factoryTurnOutput{})

	tail := req.Plan[len(req.Plan)-260:]
	if !strings.Contains(tail, "shortened") || !strings.Contains(tail, "8192") {
		t.Fatalf("a cut replacement input does not say it was shortened:\n%s", tail)
	}
	if strings.Contains(req.Plan, "docs/marshal-factory/item/plan.md") {
		t.Fatalf("a revision the seed never wrote claims a copy in the checkout:\n%s", tail)
	}
	if !strings.Contains(tail, "revision 2") {
		t.Fatalf("the notice does not name where the rest is:\n%s", tail)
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
