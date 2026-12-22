package rpc

import (
	"context"
	"reflect"
	"testing"

	"marshal/internal/acpwire"
)

// TestRecallCallsItsMethod pins the three recall calls: each sends its ACP
// method with the session's ID and its params, and returns the decoded result.
func TestRecallCallsItsMethod(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s-recall", acpwire.SessionStatus{WorkingDir: "B"})
	ctx := context.Background()

	// session/recall
	wantRef := acpwire.RecallRef{
		SessionID:     "s-recall",
		GenerationID:  "g1",
		GenerationSeq: 2,
		TurnSeq:       3,
		Role:          "user",
		CreatedAt:     "2026-12-21T10:00:00Z",
	}
	wantRecall := acpwire.RecallResult{
		Hits: []acpwire.RecallHit{{
			Ref:     wantRef,
			Snippet: acpwire.RecallSnippet{Before: "a ", Match: "phrase", After: " b"},
			Score:   1,
		}},
		NextCursor:  "cur-1",
		Unavailable: []string{"live"},
		Total:       3,
	}
	out := startCall(func() (acpwire.RecallResult, error) {
		return session.Recall(ctx, "daemon reconnect", "cur-0")
	})
	req := nextMethod(t, a, acpwire.MethodRecall)
	var recallParams acpwire.RecallParams
	decodeParams(t, req, &recallParams)
	if recallParams.SessionID != "s-recall" || recallParams.Query != "daemon reconnect" || recallParams.Cursor != "cur-0" {
		t.Fatalf("recall params = %+v", recallParams)
	}
	a.answer(t, req, wantRecall)
	res := awaitValue(t, out)
	if res.err != nil {
		t.Fatalf("Recall: %v", res.err)
	}
	if !reflect.DeepEqual(res.value, wantRecall) {
		t.Fatalf("Recall = %+v, want %+v", res.value, wantRecall)
	}

	// session/recall_context
	wantContext := acpwire.RecallContext{
		Ref: wantRef,
		Turns: []acpwire.RecallTurn{
			{Ref: wantRef, Content: "phrase here", Matched: true},
		},
		MoreBefore: true,
		MoreAfter:  true,
	}
	outCtx := startCall(func() (acpwire.RecallContext, error) {
		return session.RecallContext(ctx, wantRef, "before")
	})
	req = nextMethod(t, a, acpwire.MethodRecallContext)
	var contextParams acpwire.RecallContextParams
	decodeParams(t, req, &contextParams)
	if contextParams.SessionID != "s-recall" || contextParams.LoadMore != "before" || !reflect.DeepEqual(contextParams.Ref, wantRef) {
		t.Fatalf("recall_context params = %+v", contextParams)
	}
	a.answer(t, req, wantContext)
	ctxRes := awaitValue(t, outCtx)
	if ctxRes.err != nil {
		t.Fatalf("RecallContext: %v", ctxRes.err)
	}
	if !reflect.DeepEqual(ctxRes.value, wantContext) {
		t.Fatalf("RecallContext = %+v, want %+v", ctxRes.value, wantContext)
	}

	// session/recall_quote
	refs := []acpwire.RecallRef{wantRef}
	wantQuote := acpwire.RecallQuoteResult{Text: "draft\n\n[quote]", Truncated: true, Omitted: 1}
	outQuote := startCall(func() (acpwire.RecallQuoteResult, error) {
		return session.RecallQuote(ctx, refs, "draft")
	})
	req = nextMethod(t, a, acpwire.MethodRecallQuote)
	var quoteParams acpwire.RecallQuoteParams
	decodeParams(t, req, &quoteParams)
	if quoteParams.SessionID != "s-recall" || quoteParams.ExistingDraft != "draft" || !reflect.DeepEqual(quoteParams.Refs, refs) {
		t.Fatalf("recall_quote params = %+v", quoteParams)
	}
	a.answer(t, req, wantQuote)
	quoteRes := awaitValue(t, outQuote)
	if quoteRes.err != nil {
		t.Fatalf("RecallQuote: %v", quoteRes.err)
	}
	if !reflect.DeepEqual(quoteRes.value, wantQuote) {
		t.Fatalf("RecallQuote = %+v, want %+v", quoteRes.value, wantQuote)
	}
}
