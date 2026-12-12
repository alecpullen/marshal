package mcpauth

import (
	"context"
	"errors"
	"testing"
)

// TestMCPAuthPanelOnCloseCancelsContext: when the dock releases the panel the
// authorization flow must be cancelled. That cancellation is what releases the
// loopback listener the sign-in holds, so a closed panel cannot keep a port
// bound until the flow times out.
func TestMCPAuthPanelOnCloseCancelsContext(t *testing.T) {
	p := NewPanel("linear", NewDisplay())
	ctx, cancel := context.WithCancel(context.Background())
	p.SetCancel(cancel)

	p.OnClose()

	select {
	case <-ctx.Done():
	default:
		t.Fatal("closing the panel left the authorization context running")
	}
	if err := ctx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("context ended with %v, want context.Canceled", err)
	}
}

// TestMCPAuthPanelOnCloseWithoutCancel: a panel the flow never started must
// survive a close, since the dock notifies every panel it releases.
func TestMCPAuthPanelOnCloseWithoutCancel(t *testing.T) {
	p := NewPanel("linear", NewDisplay())
	p.OnClose() // must not panic on a nil cancel
}
