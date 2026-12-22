package bridge

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

// The operator's proxy authenticates the browser (one-daemon D13). When the
// operator also tells us which header carries the signed-in person, the daemon
// can attribute what that person does to them (docs/who-did-what/design.md D1).
//
// A header anyone can set is worth nothing, so it is believed only where only
// the proxy can send it (D2): on a unix web socket, which the kernel's peer
// check and the socket's mode admit, or on a loopback listener whose proxy also
// sends the operator's secret. Elsewhere the daemon starts, ignores the header,
// and the Studio's Access section says why.

// ActorKind is what sort of caller a state-changing request came from (D3).
//
// Actor is the contract's type: an actor rides the wire on a journal entry's
// provenance, so the daemon and its clients must agree on one shape.
type ActorKind = string

// Actor is contract.Actor; see that declaration. The kinds below are its
// values, named here because this package decides them.
type Actor = contract.Actor

// CallerIdentity is contract.CallerIdentity; see that declaration.
type CallerIdentity = contract.CallerIdentity

const (
	// ActorOwner is the daemon's own socket: the kernel says the caller is
	// the owner.
	ActorOwner ActorKind = contract.ActorOwner
	// ActorPerson is a browser the proxy named, on a listener that can trust
	// the name.
	ActorPerson ActorKind = contract.ActorPerson
	// ActorUnidentified is the web listener where it does not trust a name,
	// or a request whose identity header is missing. Nothing is refused: that
	// is the proxy's job (D2).
	ActorUnidentified ActorKind = contract.ActorUnidentified
	// ActorClient is an MCP client, whose ID the token identifies.
	ActorClient ActorKind = contract.ActorClient
	// ActorAgent is a built-in session acting through its own tools.
	ActorAgent ActorKind = contract.ActorAgent
	// ActorFactory is the factory itself acting with no caller behind the
	// operation, as its own stop of an item does.
	ActorFactory ActorKind = contract.ActorFactory
)

// proxySecretHeader is the header the proxy adds [daemon] web_proxy_secret in.
// It is the daemon's own name, not a setting: an operator configures their
// proxy to send it, and the value it sends is the secret that makes a loopback
// listener's identity header trustworthy (D2).
const proxySecretHeader = "X-Marshal-Proxy-Secret"

// WebIdentity is how the web listener was told to name the person behind the
// proxy: the headers the operator named, the secret that makes them
// trustworthy on a loopback address, and which listener this is.
type WebIdentity struct {
	// Network is the web listener's network: "unix", "tcp", or "" when the
	// daemon serves no web listener.
	Network string
	// Header names the request header carrying the signed-in person.
	Header string
	// NameHeader optionally names a second header carrying their display name
	// or email.
	NameHeader string
	// Secret is the value the proxy adds in proxySecretHeader. It is a
	// credential: it is never reported, and never written into an argument.
	Secret string
}

// WithActor returns ctx carrying a: the attribution every record written on
// this request's behalf reads.
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns the actor ctx carries, and whether it carries one.
func ActorFrom(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(Actor)
	return a, ok
}

type actorKey struct{}

// SetWebIdentity installs how this listener names the person behind the proxy.
// Call it once before serving.
func (s *Server) SetWebIdentity(w WebIdentity) {
	s.webIdentity = w
}

// Configured reports whether the operator named an identity header.
func (w WebIdentity) Configured() bool {
	return strings.TrimSpace(w.Header) != ""
}

// Trusted reports whether the identity header is believed on this listener, and
// why not when it is not (D2). It is the listener's answer, not one request's:
// a loopback listener with a secret trusts the header on the requests that
// carry the secret, and a request without it is unidentified rather than
// refused.
func (w WebIdentity) Trusted() (bool, string) {
	if !w.Configured() {
		return false, "no identity header is configured ([daemon] web_identity_header)"
	}
	switch w.Network {
	case "unix":
		// Only processes the socket's mode and web_group admit can reach it,
		// so what arrives there is the proxy's.
		return true, ""
	case "tcp":
		if strings.TrimSpace(w.Secret) == "" {
			return false, "the web listener is a loopback address and no proxy secret is set ([daemon] web_proxy_secret)"
		}
		return true, ""
	}
	return false, "this daemon serves no web listener"
}

// trustedFor reports whether r is one the identity header may be believed on:
// the listener trusts it at all, and on a loopback listener the request also
// carries the secret the proxy was configured to add.
func (w WebIdentity) trustedFor(r *http.Request) bool {
	if ok, _ := w.Trusted(); !ok {
		return false
	}
	if w.Network == "unix" {
		return true
	}
	secret := strings.TrimSpace(w.Secret)
	if secret == "" {
		return false
	}
	got := r.Header.Get(proxySecretHeader)
	if len(got) != len(secret) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(secret)) == 1
}

// actor reads who r is attributed to (D3): the person the proxy named, where
// this listener can trust it, and unidentified otherwise. A missing identity
// header is unidentified too, and is never a refusal (D2).
func (w WebIdentity) actor(r *http.Request) Actor {
	if !w.trustedFor(r) {
		return Actor{Kind: ActorUnidentified}
	}
	name := strings.TrimSpace(r.Header.Get(w.Header))
	if name == "" {
		return Actor{Kind: ActorUnidentified}
	}
	return Actor{Kind: ActorPerson, Name: name}
}

// withWebActor reads the identity once, puts the actor on the request's
// context, and strips the headers it read so nothing downstream reads them a
// second time (D1).
//
// /mcp is not the web listener's surface to attribute: its caller holds its own
// token, and its principal is the client that token names. So it keeps the
// actor it was given and never reads these headers.
func (s *Server) withWebActor(r *http.Request) *http.Request {
	if r.URL.Path == "/mcp" {
		return r
	}
	actor := s.webIdentity.actor(r)
	s.webIdentity.stripHeaders(r)
	return r.WithContext(WithActor(r.Context(), actor))
}

// stripHeaders removes the headers this listener read, so a later handler
// cannot read them a second time and get a different answer.
func (w WebIdentity) stripHeaders(r *http.Request) {
	for _, name := range []string{w.Header, w.NameHeader} {
		if strings.TrimSpace(name) != "" {
			r.Header.Del(name)
		}
	}
	r.Header.Del(proxySecretHeader)
}

// IdentityState is what the daemon reports about the proxy's identity: whether
// one is configured, whether this listener trusts it, and why not. It reports
// no names (D2).
type IdentityState = DaemonIdentity

// identityState is the trust state this daemon reports on its own document.
func (s *Server) identityState() *IdentityState {
	trusted, reason := s.webIdentity.Trusted()
	return &IdentityState{
		Configured: s.webIdentity.Configured(),
		Trusted:    trusted,
		Reason:     reason,
	}
}

// identity answers who this daemon attributes the asking request to, with the
// listener's trust state (who-did-what D1, D2).
//
// It is caller-scoped: the name it reports is the caller's own, which is what
// lets the Studio say who you are signed in as while the shared daemon document
// names nobody.
func (s *Server) identity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFrom(r.Context())
	trusted, reason := s.webIdentity.Trusted()
	writeJSON(w, http.StatusOK, CallerIdentity{
		Actor:      actor,
		Configured: s.webIdentity.Configured(),
		Trusted:    trusted,
		Reason:     reason,
		Header:     strings.TrimSpace(s.webIdentity.Header),
	})
}

// requestActor is the actor a request was attributed to, in the shape a record
// carries it, or nil when the request carries none (who-did-what D3). A nil
// actor writes exactly the record an older bridge wrote.
func requestActor(ctx context.Context) *Actor {
	actor, ok := ActorFrom(ctx)
	if !ok || strings.TrimSpace(actor.Kind) == "" {
		return nil
	}
	return &actor
}

// studioPrincipal is the principal a Studio request's mutation is journalled
// under: the actor the request was attributed to, and nothing else (D3).
//
// It carries no client, session or action, so factoryPrincipal.authorized is
// false and every rule a Studio command has always been held to is unchanged:
// the journal's replay identity is the command alone, and the paths only an
// authenticated caller may take still refuse it.
func studioPrincipal(ctx context.Context) *factoryPrincipal {
	actor, ok := ActorFrom(ctx)
	if !ok || strings.TrimSpace(actor.Kind) == "" {
		return nil
	}
	return &factoryPrincipal{Actor: actor}
}
