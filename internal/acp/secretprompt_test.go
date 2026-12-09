package acp

import (
	"context"
	"testing"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
)

// TestInitializeRecordsTheSecretPromptCapability pins the handshake half of
// shell.sudo's admission. A client declares whether its front-end can raise a
// masked secret prompt; the connection records that answer, and the session
// manager stamps it onto every session the connection starts, because the
// tool reads the capability from the session it serves.
//
// The last case is the security boundary: the field is meaningful only
// alongside the marshal protocol version, so a stray boolean on a plain ACP
// initialize declares nothing and the connection keeps the fail-closed default.
func TestInitializeRecordsTheSecretPromptCapability(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   bool
	}{
		{
			name: "a client that declares it is recorded capable",
			params: map[string]any{
				"protocolVersion": acpwire.MarshalProtocolVersion,
				"clientCapabilities": map[string]any{
					"marshal": map[string]any{
						"protocolVersion": acpwire.MarshalProtocolVersion,
						"secretPrompt":    true,
					},
				},
			},
			want: true,
		},
		{
			name:   "a client that says nothing is not capable",
			params: map[string]any{"protocolVersion": acpwire.MarshalProtocolVersion},
			want:   false,
		},
		{
			name: "an unrecognised protocol version declares nothing",
			params: map[string]any{
				"protocolVersion": acpwire.MarshalProtocolVersion,
				"clientCapabilities": map[string]any{
					"marshal": map[string]any{
						"protocolVersion": acpwire.MarshalProtocolVersion + 1,
						"secretPrompt":    true,
					},
				},
			},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, srv := startAgentHost(t)
			conn := rpc.NewConn(client, rpc.Handlers{})
			defer conn.Close()

			var result acpwire.InitializeResult
			if err := conn.Call(context.Background(), "initialize", tc.params, &result); err != nil {
				t.Fatalf("initialize: %v", err)
			}
			if got := srv.secretPromptCapable(); got != tc.want {
				t.Fatalf("secretPromptCapable() = %v, want %v", got, tc.want)
			}
		})
	}
}

// openViewerWithSecretPrompt serves one viewer and dials it the way the TUI
// attaches to a daemon session: the declaration rides DialOptions, which is
// what puts it in initialize for real.
func (h *viewerHarness) openViewerWithSecretPrompt(t *testing.T) *viewerConn {
	t.Helper()
	v, client := h.serve(t)
	host, err := rpc.Dial(context.Background(), client, rpc.DialOptions{
		Handlers:     rpc.Handlers{Notify: v.record},
		SecretPrompt: true,
	})
	if err != nil {
		t.Fatalf("dial the viewer: %v", err)
	}
	v.host = host
	return v
}

// TestAViewerThatDeclaredASecretPromptMakesItsSessionCapable pins the fix for
// shell.sudo over a daemon-hosted session end to end.
//
// The capability cannot be decided when the runtime starts: in a --viewers
// process one host serves both the bridge's connection (which starts the
// sessions) and every viewer, so "can this session ask for a password" belongs
// to the viewer that declared it, not to whoever created the runtime. Here the
// session is adopted exactly as the bridge adopts it, and only the declaration
// of an attached viewer moves it — one that declared nothing leaves it alone,
// and the last capable viewer leaving takes the capability away.
func TestAViewerThatDeclaredASecretPromptMakesItsSessionCapable(t *testing.T) {
	h := newViewerHarness(t)
	if h.state.SecretPromptCapable() {
		t.Fatal("an adopted session must start incapable")
	}

	// A viewer that declared nothing must not make the session capable, even
	// though it is attached and naming it.
	plain := h.openViewer(t)
	attachViewer(t, plain, "s1")
	if h.state.SecretPromptCapable() {
		t.Fatal("a viewer that declared no secret prompt must not make the session capable")
	}
	plain.close()

	// A viewer that declared it does, for as long as it is attached.
	v := h.openViewerWithSecretPrompt(t)
	attachViewer(t, v, "s1")
	if !h.state.SecretPromptCapable() {
		t.Fatal("a viewer that declared a masked secret prompt must make the session capable")
	}
	v.close()
	if h.state.SecretPromptCapable() {
		t.Fatal("the last capable viewer leaving must take the capability away")
	}
}
