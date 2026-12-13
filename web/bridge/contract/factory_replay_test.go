package contract

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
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

// TestFactoryRoundReplaysWithoutAcceptance pins acceptance as additive. A
// round is journalled, so a round written before a person could accept its
// known findings has to marshal to exactly the bytes it always did: the field
// is a pointer, omitted when there is none, and written after every field the
// round always had.
func TestFactoryRoundReplaysWithoutAcceptance(t *testing.T) {
	legacy := `{"number":1,"approvalRevision":1,"implementEffectId":"e-1","baseSha":"base","headSha":"head","treeSha":"tree","ci":null,"implementation":null,"review":null,"startedAt":"2026-11-17T09:10:00Z","finishedAt":"2026-11-17T10:05:00Z"}`
	var round FactoryRound
	if err := json.Unmarshal([]byte(legacy), &round); err != nil {
		t.Fatalf("decode %s: %v", legacy, err)
	}
	if round.Acceptance != nil {
		t.Fatalf("a round without the field decoded %+v", round.Acceptance)
	}
	encoded, err := json.Marshal(round)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != legacy {
		t.Fatalf("replay changed the bytes: got %s, want %s", encoded, legacy)
	}
	// A round carrying an acceptance writes it last, so a reader of an older
	// journal never meets it.
	round.Acceptance = &FactoryAcceptance{
		DecisionID: "decision-2",
		HeadSHA:    "head",
		Reason:     "read it, it can ship",
		Findings:   []ReviewFinding{{Severity: "nit", Title: "naming"}},
		AcceptedAt: time.Date(2026, 11, 17, 10, 20, 0, 0, time.UTC),
	}
	encoded, err = json.Marshal(round)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"number":1,"approvalRevision":1,"implementEffectId":"e-1","baseSha":"base","headSha":"head","treeSha":"tree","ci":null,"implementation":null,"review":null,"startedAt":"2026-11-17T09:10:00Z","finishedAt":"2026-11-17T10:05:00Z","acceptance":{"decisionId":"decision-2","headSha":"head","reason":"read it, it can ship","findings":[{"severity":"nit","title":"naming"}],"acceptedAt":"2026-11-17T10:20:00Z"}}`
	if string(encoded) != want {
		t.Fatalf("a round with an acceptance wrote %s, want %s", encoded, want)
	}
	// An acceptance that records no attribution writes no provenance key, so a
	// Studio acceptance keeps its own bytes.
	var decoded FactoryAcceptance
	if err := json.Unmarshal([]byte(`{"decisionId":"d","headSha":"h","reason":"r","findings":[],"acceptedAt":"2026-11-17T10:20:00Z"}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Provenance != nil {
		t.Fatalf("an acceptance without provenance decoded %+v", decoded.Provenance)
	}
}

// TestFactoryItemReplaysWithoutDelivery pins delivery as additive on the item
// and on the command. Both are journalled, so a record written before the
// delivery choice existed has to marshal to exactly the bytes it always did:
// the field is a pointer, omitted when there is none, and a record carrying one
// round-trips.
func TestFactoryItemReplaysWithoutDelivery(t *testing.T) {
	legacyItem, err := json.Marshal(FactoryItem{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacyItem), `"delivery"`) {
		t.Fatalf("an item that made no choice wrote a delivery key: %s", legacyItem)
	}
	var item FactoryItem
	if err := json.Unmarshal(legacyItem, &item); err != nil {
		t.Fatal(err)
	}
	if item.Delivery != nil {
		t.Fatalf("an item without the field decoded %+v", item.Delivery)
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, legacyItem) {
		t.Fatalf("replay changed the bytes:\n got %s\nwant %s", encoded, legacyItem)
	}
	item.Delivery = &FactoryDeliveryRecord{Choice: "new_pr", Brief: "keep going", At: time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC), Branch: "marshal/factory/x-r2"}
	encoded, err = json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	want := `"delivery":{"choice":"new_pr","brief":"keep going","at":"2026-05-10T12:00:00Z","branch":"marshal/factory/x-r2"}`
	if !strings.Contains(string(encoded), want) {
		t.Fatalf("an item with a delivery record wrote %s, want it to carry %s", encoded, want)
	}
	var back FactoryItem
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Delivery, item.Delivery) {
		t.Fatalf("the delivery record round-tripped as %+v, want %+v", back.Delivery, item.Delivery)
	}

	legacyCmd, err := json.Marshal(FactoryCommand{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacyCmd), `"delivery"`) {
		t.Fatalf("a command of another kind wrote a delivery key: %s", legacyCmd)
	}
	encoded, err = json.Marshal(FactoryCommand{Kind: "delivery_choice", Delivery: &FactoryDeliveryChoice{Choice: "finish", Brief: "done"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"delivery":{"choice":"finish","brief":"done"}`) {
		t.Fatalf("a delivery choice command wrote %s", encoded)
	}
	encoded, err = json.Marshal(FactoryCommand{Kind: "delivery_choice", Delivery: &FactoryDeliveryChoice{Choice: "finish"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"delivery":{"choice":"finish"}`) {
		t.Fatalf("a delivery choice without a brief wrote %s, want no brief key", encoded)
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

// TestFollowUpReviewerRoutingIsAdditive pins followUpReviewerRouting on
// FactoryConfig and FactoryCommand so legacy records without it marshal
// byte-for-byte identically and records with it round-trip cleanly.
func TestFollowUpReviewerRoutingIsAdditive(t *testing.T) {
	legacyConfig := `{"repoId":"r1","projectRoot":"/p","hostId":"local","targetBranch":"main","workspace":"","native":true,"implementerRouting":{"model":"test/impl"},"reviewerRouting":{"model":"test/rev"},"reviewerInstructions":"","implementerAuto":false,"expectedChecks":[],"noRequiredCiAcknowledged":true,"maxRounds":5,"ciPollSeconds":15,"ciWaitSeconds":1800}`
	var cfg FactoryConfig
	if err := json.Unmarshal([]byte(legacyConfig), &cfg); err != nil {
		t.Fatalf("decode legacy config: %v", err)
	}
	if len(cfg.FollowUpReviewerRouting) != 0 {
		t.Fatalf("legacy config decoded followUpReviewerRouting = %s", cfg.FollowUpReviewerRouting)
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != legacyConfig {
		t.Fatalf("legacy config replay changed bytes:\n got %s\nwant %s", encoded, legacyConfig)
	}
	cfg.FollowUpReviewerRouting = json.RawMessage(`{"model":"test/flash"}`)
	encoded, err = json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip FactoryConfig
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if string(roundTrip.FollowUpReviewerRouting) != `{"model":"test/flash"}` {
		t.Fatalf("followUpReviewerRouting round-trip = %s, want {\"model\":\"test/flash\"}", roundTrip.FollowUpReviewerRouting)
	}

	legacyCmd := `{"requestId":"req-1","kind":"retry","decisionId":"d-1","answer":"","reason":"more rounds","expectedVersion":1,"additionalRounds":1,"replacement":null,"implementerRouting":null,"reviewerRouting":null,"confirmPreviousWorkerStopped":false}`
	var cmd FactoryCommand
	if err := json.Unmarshal([]byte(legacyCmd), &cmd); err != nil {
		t.Fatalf("decode legacy command: %v", err)
	}
	encoded, err = json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != legacyCmd {
		t.Fatalf("legacy command replay changed bytes:\n got %s\nwant %s", encoded, legacyCmd)
	}
	cmd.FollowUpReviewerRouting = json.RawMessage(`{"model":"test/flash"}`)
	encoded, err = json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	var cmdRoundTrip FactoryCommand
	if err := json.Unmarshal(encoded, &cmdRoundTrip); err != nil {
		t.Fatal(err)
	}
	if string(cmdRoundTrip.FollowUpReviewerRouting) != `{"model":"test/flash"}` {
		t.Fatalf("command followUpReviewerRouting round-trip = %s", cmdRoundTrip.FollowUpReviewerRouting)
	}
}
