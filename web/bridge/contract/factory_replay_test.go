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
