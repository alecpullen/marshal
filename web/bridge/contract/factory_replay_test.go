package contract

import (
	"encoding/json"
	"testing"
)

// TestReviewFindingReplaysWithoutReportedSeverity pins reportedSeverity as an
// additive field. The factory journal is replayed by re-marshalling each
// record and comparing it with the bytes it read, so a finding written before
// the bridge could record a cap has to write exactly the keys it always did:
// the field is omitted, never written empty.
func TestReviewFindingReplaysWithoutReportedSeverity(t *testing.T) {
	for _, legacy := range []string{
		`{"severity":"blocking","title":"broken API"}`,
		`{"severity":"nit","path":"app/main.go","line":42,"title":"naming","body":"rename it","stepNode":"step-1"}`,
	} {
		var finding ReviewFinding
		if err := json.Unmarshal([]byte(legacy), &finding); err != nil {
			t.Fatalf("decode %s: %v", legacy, err)
		}
		if finding.ReportedSeverity != "" {
			t.Fatalf("%s decoded a reported severity %q", legacy, finding.ReportedSeverity)
		}
		encoded, err := json.Marshal(finding)
		if err != nil {
			t.Fatalf("encode %s: %v", legacy, err)
		}
		if string(encoded) != legacy {
			t.Fatalf("replay changed the bytes: got %s, want %s", encoded, legacy)
		}
	}
}

// TestFactoryOutcomeReplaysWithoutChangedPaths pins changedPaths as additive.
// The effect's outcome is journalled, so an outcome written before a review
// could report its repair's paths has to marshal to exactly the bytes it
// always did: the list is omitted when there is none.
func TestFactoryOutcomeReplaysWithoutChangedPaths(t *testing.T) {
	legacy := `{"effectId":"e-1","stopReason":"end_turn","error":"","headSha":"head","treeSha":"tree","baseSha":"base","worker":null,"pr":null,"report":null,"confirmed":true}`
	var outcome FactoryOutcome
	if err := json.Unmarshal([]byte(legacy), &outcome); err != nil {
		t.Fatalf("decode %s: %v", legacy, err)
	}
	if len(outcome.ChangedPaths) != 0 {
		t.Fatalf("an outcome without the field decoded %v", outcome.ChangedPaths)
	}
	encoded, err := json.Marshal(outcome)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != legacy {
		t.Fatalf("replay changed the bytes: got %s, want %s", encoded, legacy)
	}
	// A completed review writes the list, after every field the outcome always
	// had, so a reader of an older journal never meets it and a newer one reads
	// it from one place.
	outcome.ChangedPaths = []string{"app.go", "web.go"}
	encoded, err = json.Marshal(outcome)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"effectId":"e-1","stopReason":"end_turn","error":"","headSha":"head","treeSha":"tree","baseSha":"base","worker":null,"pr":null,"report":null,"confirmed":true,"changedPaths":["app.go","web.go"]}`
	if string(encoded) != want {
		t.Fatalf("a review with changed paths wrote %s, want %s", encoded, want)
	}
}

// TestReviewFindingKeepsBothSeverities holds a capped finding to the shape the
// bridge writes: the severity it recorded first, the reviewer's own appended
// last and omitted when they agree.
func TestReviewFindingKeepsBothSeverities(t *testing.T) {
	raw := `{"severity":"nit","title":"naming","reportedSeverity":"should-fix"}`
	var finding ReviewFinding
	if err := json.Unmarshal([]byte(raw), &finding); err != nil {
		t.Fatal(err)
	}
	if finding.Severity != "nit" || finding.ReportedSeverity != "should-fix" {
		t.Fatalf("finding = %+v, want the recorded and the reported severity", finding)
	}
	encoded, err := json.Marshal(finding)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != raw {
		t.Fatalf("a capped finding wrote %s, want %s", encoded, raw)
	}
}
