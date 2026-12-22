package contract

import (
	"encoding/json"
	"testing"
)

// TestRecallContractRoundTrip pins that the contract types decode the JSON
// keys the agent's acpwire types produce. The literals match
// internal/acpwire/recall_test.go's.
func TestRecallContractRoundTrip(t *testing.T) {
	var live RecallRef
	if err := json.Unmarshal([]byte(`{"sessionId":"sess-1","turnSeq":2,"messageId":42,"role":"user","createdAt":"2026-12-21T10:00:00Z","live":true}`), &live); err != nil {
		t.Fatalf("decode live ref: %v", err)
	}
	if live.SessionID != "sess-1" || live.MessageID != 42 || live.Role != "user" || !live.Live || live.GenerationID != "" {
		t.Errorf("live ref = %+v", live)
	}

	var archived RecallRef
	if err := json.Unmarshal([]byte(`{"sessionId":"sess-1","generationId":"gen-1","generationSeq":3,"turnSeq":4,"role":"assistant","createdAt":"2026-12-21T10:00:00Z"}`), &archived); err != nil {
		t.Fatalf("decode archived ref: %v", err)
	}
	if archived.GenerationID != "gen-1" || archived.GenerationSeq != 3 || archived.TurnSeq != 4 || archived.Live {
		t.Errorf("archived ref = %+v", archived)
	}

	var res RecallResponse
	raw := `{"hits":[{"ref":{"sessionId":"sess-1","generationId":"gen-1","turnSeq":4,"role":"user","createdAt":"2026-12-21T10:00:00Z"},"snippet":{"before":"a ","match":"phrase","after":" b","omittedBefore":true},"score":2}],"nextCursor":"cur-1","unavailable":["live"],"total":7}`
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Snippet.Match != "phrase" || !res.Hits[0].Snippet.OmittedBefore || res.NextCursor != "cur-1" || len(res.Unavailable) != 1 || res.Total != 7 {
		t.Errorf("response = %+v", res)
	}

	var ctxRes RecallContextResponse
	if err := json.Unmarshal([]byte(`{"ref":{"sessionId":"s","generationId":"g","turnSeq":2,"role":"user","createdAt":"2026-12-21T10:00:00Z"},"turns":[{"ref":{"sessionId":"s","generationId":"g","turnSeq":2,"role":"user","createdAt":"2026-12-21T10:00:00Z"},"content":"phrase here","matched":true}],"moreBefore":true,"moreAfter":true}`), &ctxRes); err != nil {
		t.Fatalf("decode context: %v", err)
	}
	if len(ctxRes.Turns) != 1 || !ctxRes.Turns[0].Matched || !ctxRes.MoreBefore || !ctxRes.MoreAfter {
		t.Errorf("context = %+v", ctxRes)
	}

	var quoteRes RecallQuoteResponse
	if err := json.Unmarshal([]byte(`{"text":"draft\n\n[quote]","truncated":true,"omitted":2}`), &quoteRes); err != nil {
		t.Fatalf("decode quote: %v", err)
	}
	if quoteRes.Text != "draft\n\n[quote]" || !quoteRes.Truncated || quoteRes.Omitted != 2 {
		t.Errorf("quote = %+v", quoteRes)
	}
}
