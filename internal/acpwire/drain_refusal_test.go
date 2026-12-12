package acpwire

import (
	"encoding/json"
	"testing"
)

// TestDrainRefusalWireText pins the refusal a draining process answers a
// submission with. The bridge (web/, which may not import this package) tells a
// refusal by its code, and recognises refusals a journal recorded before the code
// was read by this exact sentence (web/bridge factoryDrainRefusedWire, which
// renders it behind "jsonrpc error -32000: server error: "). A change to either
// breaks that recognition, so the bridge's copy moves with this one.
func TestDrainRefusalWireText(t *testing.T) {
	err := DrainRefusalError("drain-1")
	if err.Code != CodeDraining || CodeDraining != "daemon_draining" {
		t.Fatalf("code = %q, want daemon_draining", err.Code)
	}
	const want = "the process is draining: new work is refused until the drain is withdrawn"
	if err.Message != want {
		t.Fatalf("message = %q, want %q", err.Message, want)
	}
	var data DrainRefusal
	if jerr := json.Unmarshal(err.Data, &data); jerr != nil || data.DrainID != "drain-1" || !data.Retryable {
		t.Fatalf("data = %s (%v), want the drain and retryable", err.Data, jerr)
	}
}
