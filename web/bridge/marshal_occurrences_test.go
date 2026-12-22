package bridge

import (
	"testing"

	"marshal/web/bridge/contract"
)

// These tests are MA-2 task 5: a decision Marshal raises reaches a phone the way
// an approval does, once per destination, and a question about an ask the ledger
// is already carrying is not sent twice (docs/marshal-always-on D25).

// marshalAsks keeps the Marshal asks of one read.
func marshalAsks(read occurrenceRead) []occurrenceAsk {
	var out []occurrenceAsk
	for _, ask := range read.Asks {
		if ask.Ref.Kind == occurrenceKindMarshal {
			out = append(out, ask)
		}
	}
	return out
}

// marshalTestDecision is one question with two options, resting on the given
// items.
func marshalTestDecision(question string, basis ...string) contract.MarshalDecision {
	entries := make([]contract.MarshalDecisionBasis, 0, len(basis))
	for _, id := range basis {
		entries = append(entries, contract.MarshalDecisionBasis{ItemID: id, State: "needs_input"})
	}
	return contract.MarshalDecision{
		Question: question, Why: "because the checks could not be read",
		Recommended: "retry",
		Options: []contract.MarshalDecisionOption{
			{ID: "retry", Label: "Retry it now", Reply: "retry it"},
			{ID: "hold", Label: "Hold off", Reply: "leave it"},
		},
		Basis: entries,
	}
}

// TestOccurrenceForDecision pins that an open decision is one occurrence of kind
// marshal, keyed by the decision's own id, with its question as the text and
// /marshal as its link — and that a settled decision leaves the read, so the
// ledger suppresses an undelivered one by its own rule.
func TestOccurrenceForDecision(t *testing.T) {
	rig, _ := startFactoryOccurrenceRig(t, "https://home.example/")
	watch, err := rig.s.marshalWatchAvailable()
	if err != nil {
		t.Fatalf("watch store: %v", err)
	}
	decision, err := watch.PutDecision(marshalTestDecision("Retry the restack?"))
	if err != nil {
		t.Fatalf("raise the decision: %v", err)
	}

	read := rig.s.occurrences.localRead(rig.f.now())
	if !read.Covers(occurrenceKindMarshal) {
		t.Fatal("a daemon holding a watch does not cover Marshal's own questions")
	}
	asks := marshalAsks(read)
	if len(asks) != 1 {
		t.Fatalf("marshal asks = %d, want one: %+v", len(asks), read.Asks)
	}
	ask := asks[0]
	if ask.Ref.ID != decision.ID {
		t.Errorf("ask id = %q, want the decision's own id %q", ask.Ref.ID, decision.ID)
	}
	if ask.Ref.InstanceID == "" {
		t.Error("the ask names no owner instance")
	}
	if ask.Ask != "Retry the restack?" {
		t.Errorf("ask text = %q, want the question itself", ask.Ask)
	}
	if ask.Destination != "/marshal" {
		t.Errorf("destination = %q, want /marshal", ask.Destination)
	}
	if ask.Host != occurrenceLocalHost {
		t.Errorf("host = %q, want the local host", ask.Host)
	}

	// Answering it settles the card, and a settled card is no longer in the read
	// — which is what makes the ledger suppress a delivery it had not made yet.
	if _, _, err := watch.SettleDecision(decision.ID, contract.MarshalDecisionAnswered, "retry", ""); err != nil {
		t.Fatalf("settle the decision: %v", err)
	}
	if asks := marshalAsks(rig.s.occurrences.localRead(rig.f.now())); len(asks) != 0 {
		t.Fatalf("a settled decision is still an ask: %+v", asks)
	}

	// A second question is a second occurrence, with its own id.
	other, err := watch.PutDecision(marshalTestDecision("Retry the second restack?"))
	if err != nil {
		t.Fatalf("raise the second decision: %v", err)
	}
	asks = marshalAsks(rig.s.occurrences.localRead(rig.f.now()))
	if len(asks) != 1 || asks[0].Ref.ID != other.ID {
		t.Fatalf("marshal asks = %+v, want only the new question %s", asks, other.ID)
	}
}

// TestDecisionAboutKnownAskNotSentTwice pins D25's second half: a question whose
// every item already carries a factory ask in the same read is the ask the ledger
// is already telling the person about, so it is not sent a second time.
func TestDecisionAboutKnownAskNotSentTwice(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	watch, err := rig.s.marshalWatchAvailable()
	if err != nil {
		t.Fatalf("watch store: %v", err)
	}
	stopped := factoryStoppedItem(t, store, "restack-1", "Restack the CLI", "ci_unavailable", rig.f.now())
	if _, err := watch.PutDecision(marshalTestDecision("Retry the restack?", stopped.ID)); err != nil {
		t.Fatalf("raise the decision: %v", err)
	}

	read := rig.s.occurrences.localRead(rig.f.now())
	if len(factoryAsks(read)) != 1 {
		t.Fatalf("the factory ask the question is about is missing: %+v", read.Asks)
	}
	if asks := marshalAsks(read); len(asks) != 0 {
		t.Fatalf("a question about an ask the ledger already carries was sent too: %+v", asks)
	}

	// One item the ledger is not already carrying is enough for the question to
	// be its own news: the second item has no factory ask at all.
	second := factoryReq()
	second.RequestID, second.Title = "restack-2", "Restack the other CLI"
	quiet, err := store.Create(second, rig.f.now())
	if err != nil {
		t.Fatalf("create the quiet item: %v", err)
	}
	both, err := watch.PutDecision(marshalTestDecision("Retry both restacks?", stopped.ID, quiet.ID))
	if err != nil {
		t.Fatalf("raise the second decision: %v", err)
	}
	asks := marshalAsks(rig.s.occurrences.localRead(rig.f.now()))
	if len(asks) != 1 || asks[0].Ref.ID != both.ID {
		t.Fatalf("marshal asks = %+v, want the question that names one unknown ask", asks)
	}
}
