package acp

import (
	"testing"

	"marshal/internal/app"
)

// TestAppendCoordinatorOptions pins the one append every ACP runner uses: a
// coordinator run adds exactly the coordination role option after the options it
// was given, and an ordinary run adds nothing.
func TestAppendCoordinatorOptions(t *testing.T) {
	base := []app.Option{nil, nil}
	plain := appendCoordinatorOptions(base, false)
	if len(plain) != len(base) {
		t.Fatalf("appendCoordinatorOptions(false) added %d options, want none", len(plain)-len(base))
	}
	coordinator := appendCoordinatorOptions(base, true)
	if len(coordinator) != len(base)+1 {
		t.Fatalf("appendCoordinatorOptions(true) = %d options, want %d", len(coordinator), len(base)+1)
	}
	if coordinator[len(base)] == nil {
		t.Fatal("appendCoordinatorOptions(true) appended no coordinator option")
	}
}
