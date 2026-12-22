package acpwire

import (
	"encoding/json"
	"testing"
)

func TestRecallRefJSON(t *testing.T) {
	live := RecallRef{
		SessionID: "sess-1",
		TurnSeq:   2,
		MessageID: 42,
		Role:      "user",
		CreatedAt: "2026-12-21T10:00:00Z",
		Live:      true,
	}
	got, err := json.Marshal(live)
	if err != nil {
		t.Fatalf("marshal live ref: %v", err)
	}
	want := `{"sessionId":"sess-1","turnSeq":2,"messageId":42,"role":"user","createdAt":"2026-12-21T10:00:00Z","live":true}`
	if string(got) != want {
		t.Errorf("live ref JSON =\n%s\nwant\n%s", got, want)
	}

	archived := RecallRef{
		SessionID:     "sess-1",
		GenerationID:  "gen-1",
		GenerationSeq: 3,
		TurnSeq:       4,
		Role:          "assistant",
		CreatedAt:     "2026-12-21T10:00:00Z",
	}
	got, err = json.Marshal(archived)
	if err != nil {
		t.Fatalf("marshal archived ref: %v", err)
	}
	want = `{"sessionId":"sess-1","generationId":"gen-1","generationSeq":3,"turnSeq":4,"role":"assistant","createdAt":"2026-12-21T10:00:00Z"}`
	if string(got) != want {
		t.Errorf("archived ref JSON =\n%s\nwant\n%s", got, want)
	}
}

func TestRecallResultJSON(t *testing.T) {
	res := RecallResult{
		Hits: []RecallHit{{
			Ref: RecallRef{
				SessionID:    "sess-1",
				GenerationID: "gen-1",
				TurnSeq:      4,
				Role:         "user",
				CreatedAt:    "2026-12-21T10:00:00Z",
			},
			Snippet: RecallSnippet{Before: "a ", Match: "phrase", After: " b"},
			Score:   2,
		}},
		NextCursor:  "cur-1",
		Unavailable: []string{"live"},
		Total:       7,
	}
	got, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	want := `{"hits":[{"ref":{"sessionId":"sess-1","generationId":"gen-1","turnSeq":4,"role":"user","createdAt":"2026-12-21T10:00:00Z"},"snippet":{"before":"a ","match":"phrase","after":" b"},"score":2}],"nextCursor":"cur-1","unavailable":["live"],"total":7}`
	if string(got) != want {
		t.Errorf("result JSON =\n%s\nwant\n%s", got, want)
	}

	empty, err := json.Marshal(RecallResult{})
	if err != nil {
		t.Fatalf("marshal empty result: %v", err)
	}
	if string(empty) != `{"total":0}` {
		t.Errorf("empty result JSON = %s, want {\"total\":0}", empty)
	}
}

func TestRecallQuoteResultJSON(t *testing.T) {
	res := RecallQuoteResult{Text: "draft\n\n[quote]", Truncated: true, Omitted: 2}
	got, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal quote result: %v", err)
	}
	want := `{"text":"draft\n\n[quote]","truncated":true,"omitted":2}`
	if string(got) != want {
		t.Errorf("quote result JSON =\n%s\nwant\n%s", got, want)
	}
}
