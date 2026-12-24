package extagent

import (
	"encoding/json"
	"testing"
)

// TestANullUsagePartIsNotReported: an adapter that writes "usage": null has no
// counts to report, and must read as unknown rather than as a known zero, so
// the turn is counted with a gap.
func TestANullUsagePartIsNotReported(t *testing.T) {
	cases := []struct {
		name string
		raw  json.RawMessage
	}{
		{"null", json.RawMessage(`null`)},
		{"empty object", json.RawMessage(`{}`)},
		{"all fields null", json.RawMessage(`{"inputTokens":null,"outputTokens":null}`)},
		{"not an object", json.RawMessage(`"none"`)},
		{"malformed", json.RawMessage(`{`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := decodePromptUsage(tc.raw, nil)
			if u.hasUsage {
				t.Fatalf("usage %s was read as reported", tc.raw)
			}
			c := u.counts()
			if c.known {
				t.Fatalf("usage %s counted as a known zero", tc.raw)
			}
		})
	}
}

// TestAUsageObjectWithCountsIsReported: a usage object carrying a count is
// reported, including a reported zero.
func TestAUsageObjectWithCountsIsReported(t *testing.T) {
	u := decodePromptUsage(json.RawMessage(`{"inputTokens":0,"cachedReadTokens":50}`), nil)
	if !u.hasUsage {
		t.Fatal("a usage object with a count was not reported")
	}
	c := u.counts()
	if !c.known || c.prompt != 50 {
		t.Fatalf("counts = known %v prompt %d, want known with prompt 50", c.known, c.prompt)
	}
}
