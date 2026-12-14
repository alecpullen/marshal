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
