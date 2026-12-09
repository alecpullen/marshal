package acp

import (
	"context"
	"encoding/json"
	"testing"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
)

// TestInitializeRecordsTheSecretPromptCapability pins the handshake half of
// shell.sudo's admission. A client declares whether its front-end can raise a
// masked secret prompt; the connection records that answer, and a viewer that
// declared it is what makes a session it attaches to capable (see the viewer
// test below), because the tool reads the capability from the session it
// serves.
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

// openRawViewerWithSecretPrompt serves one viewer through a raw connection and
// runs the handshake by hand, declaring the marshal protocol and the masked
// secret prompt. The tests below need to drive methods the typed host does not
// expose.
func (h *viewerHarness) openRawViewerWithSecretPrompt(t *testing.T) *viewerConn {
	t.Helper()
	v := h.openRawViewer(t)
	params := map[string]any{
		"protocolVersion": acpwire.MarshalProtocolVersion,
		"clientCapabilities": map[string]any{
			"marshal": map[string]any{
				"protocolVersion": acpwire.MarshalProtocolVersion,
				"secretPrompt":    true,
			},
		},
	}
	var res json.RawMessage
	if err := v.conn.Call(context.Background(), "initialize", params, &res); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return v
}

// TestTheCapabilitySurvivesUntilTheLastCapableViewerLeaves pins the counting.
// Two viewers that declared the capability are attached to one session; the
// first leaving must not drop it for the second, and the last must drop it.
// This is also what catches a release that removes more than the registration
// it took.
func TestTheCapabilitySurvivesUntilTheLastCapableViewerLeaves(t *testing.T) {
	h := newViewerHarness(t)
	first := h.openViewerWithSecretPrompt(t)
	attachViewer(t, first, "s1")
	second := h.openViewerWithSecretPrompt(t)
	attachViewer(t, second, "s1")
	if !h.state.SecretPromptCapable() {
		t.Fatal("two attached capable viewers must make the session capable")
	}
	first.close()
	if !h.state.SecretPromptCapable() {
		t.Fatal("one of two capable viewers leaving must leave the session capable")
	}
	second.close()
	if h.state.SecretPromptCapable() {
		t.Fatal("the last capable viewer leaving must take the capability away")
	}
}

// TestARehomedSessionDoesNotStrandTheCapability pins the release against a
// session id that stops naming the runtime it named when the viewer registered.
//
// session/new with replaces re-homes the SAME runtime under a NEW id and leaves
// it live. A release that re-resolved the old id would find nothing there and
// silently drop its decrement, leaving a live session that reports a secret
// prompt with no viewer attached -- so shell.sudo would raise a prompt nothing
// could answer.
func TestARehomedSessionDoesNotStrandTheCapability(t *testing.T) {
	h := newViewerHarness(t)
	v := h.openRawViewerWithSecretPrompt(t)

	name := func(id string) {
		t.Helper()
		var res json.RawMessage
		if err := v.conn.Call(context.Background(), "session/status", map[string]any{"sessionId": id}, &res); err != nil {
			t.Fatalf("session/status %q: %v", id, err)
		}
	}
	name("s1")
	if !h.state.SecretPromptCapable() {
		t.Fatal("a viewer that declared it must make the session it names capable")
	}

	// The embedding harness has no service host to build an in-process
	// replacement, so this performs the re-home that session/new with replaces
	// performs: the same runtime pointer, filed under a new id, still live.
	h.rehome(t, "s1", "s2")
	// The viewer follows the session to its new id.
	name("s2")

	v.close()
	if h.state.SecretPromptCapable() {
		t.Fatal("the last capable viewer leaving must take the capability away, even after the session moved to a new id")
	}
}

// rehome files the runtime registered under from under the id to, exactly as
// SessionManager.replace does for session/new with replaces: one runtime
// pointer, a new id, nothing closed.
func (h *viewerHarness) rehome(t *testing.T, from, to string) {
	t.Helper()
	m := h.host.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	rt, ok := m.sessions[from]
	if !ok {
		t.Fatalf("rehome: no runtime registered under %q", from)
	}
	delete(m.sessions, from)
	m.sessions[to] = rt
	m.number(rt)
}
