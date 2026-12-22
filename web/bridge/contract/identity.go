package contract

// Who did what (docs/who-did-what/design.md D3): every state-changing request
// is attributed to an actor, and a record that says who did something carries
// this. It is attribution, never access control — every surface decides what a
// caller may do on its own, and this says only who did it.

// The actor kinds a record may carry.
const (
	// ActorOwner is the daemon's own socket: the kernel's peer check says the
	// caller is the owner.
	ActorOwner = "owner"
	// ActorPerson is a browser the operator's proxy named, on a listener that
	// can trust the name.
	ActorPerson = "person"
	// ActorUnidentified is the web listener where it does not trust a name,
	// or a request whose identity header is missing.
	ActorUnidentified = "unidentified"
	// ActorClient is an MCP client, whose ID the token identifies.
	ActorClient = "client"
	// ActorAgent is a built-in session acting through its own tools.
	ActorAgent = "agent"
	// ActorFactory is the factory itself acting with no caller behind the
	// operation, as its own stop of an item does (factory pause and close D4).
	ActorFactory = "factory"
)

// Actor is who a request is attributed to. Name is the person's name as the
// proxy wrote it, an MCP client's ID, or a session's; it is empty for the
// owner and for an unidentified caller.
//
// It is optional wherever it appears, because a record written before actors
// existed carries none: a reader must treat absence as "nobody said", never as
// "the owner did it".
type Actor struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

// CallerIdentity is what GET /api/identity answers: who this daemon attributes
// the asking request to, and whether the proxy's identity header is trusted on
// the listener it came through (who-did-what D1, D2).
//
// It is caller-scoped by construction — the name in it is the caller's own —
// which is why it may report one where the shared daemon document reports
// none. The Studio's Access section reads it to say who you are signed in as.
type CallerIdentity struct {
	Actor Actor `json:"actor"`
	// Configured reports whether the operator named an identity header at all.
	Configured bool `json:"configured"`
	// Trusted reports whether this listener believes the header it names.
	Trusted bool `json:"trusted"`
	// Reason says why not, when a header is configured and not trusted.
	Reason string `json:"reason,omitempty"`
	// Header names the request header the operator named as the identity
	// header, when one is configured (who-did-what D1, D9). It is a setting's
	// name, never a secret and never a person: the Studio's Access section
	// reads it to suggest Tailscale's setup where this listener cannot trust
	// a Tailscale header.
	Header string `json:"header,omitempty"`
}
