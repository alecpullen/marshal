package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestFactoryPromptTooLargeIsRefusedNotUncertain pins design D4: a prompt the
// bridge refused to send because its frame was over the limit leaves the
// effect refused (nothing was sent) rather than uncertain.
func TestFactoryPromptTooLargeIsRefusedNotUncertain(t *testing.T) {
	prev := maxFrameBytes
	maxFrameBytes = 1 << 16
	defer func() { maxFrameBytes = prev }()

	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	// A prompt larger than the bridge's frame limit: the plan alone carries
	// it past the limit.
	fx.dw.item.Approvals[0].Plan = strings.Repeat("x", 2<<16)
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, "done"),
		nil)
	worker := fx.dw.workers[0]
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &worker, ExpectedBase: base}
	_, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err == nil {
		t.Fatal("an oversized prompt was accepted")
	}
	if !errors.Is(err, ErrFactoryRefused) {
		t.Fatalf("err = %v, want ErrFactoryRefused", err)
	}
	if errors.Is(err, ErrFactoryUncertain) {
		t.Fatalf("an oversized prompt was left uncertain: %v", err)
	}
}
