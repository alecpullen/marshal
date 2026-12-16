package contract

// The audit log of what changed (docs/who-did-what/design.md D4, D5). One
// record per state-changing request the daemon answered, on any of its three
// surfaces, append-only, kept for a set time and read newest first.
//
// A record never carries a body. A prompt, an answer, a plan or a secret stays
// where it already lives — the transcript, the factory journal, the secrets
// backend — and the record points at the session, item or project instead. That
// is why there is no field here that could hold one: a secret has nowhere to
// go, rather than somewhere to be scrubbed from.

// The surfaces a record may be attributed to.
const (
	// AuditSurfaceSocket is the daemon's own unix socket.
	AuditSurfaceSocket = "socket"
	// AuditSurfaceWeb is the web listener the operator's proxy authenticates.
	AuditSurfaceWeb = "web"
	// AuditSurfaceMCP is the /mcp endpoint, whose caller holds its own token.
	AuditSurfaceMCP = "mcp"
)

// AuditRecord is one state-changing request: when, who, from where, which route
// with the ids it named, and with what outcome.
type AuditRecord struct {
	// TS is when the request was answered, RFC 3339 with nanoseconds, UTC.
	TS string `json:"ts"`
	// Actor is who the request was attributed to (D3). It is never absent on a
	// record this bridge writes, and a reader must still tolerate its
	// zero value, because a record written before actors existed carries none.
	Actor Actor `json:"actor"`
	// Surface is where it arrived: one of AuditSurface's values.
	Surface string `json:"surface"`
	// Method and Route are the request's method and its route's template, for
	// example "POST /api/factory/items/{id}/commands" — the template, never
	// the path, so a record names no id in the route itself.
	Method string `json:"method,omitempty"`
	Route  string `json:"route,omitempty"`
	// IDs are the values the route's template named on this request, by
	// parameter name: "id" for /api/agents/{id}/merge, and so on.
	IDs map[string]string `json:"ids,omitempty"`
	// Project and Item are the ids the read filters narrow by, lifted from
	// IDs where a route names one under a recognisable parameter. They are
	// empty for a route that names neither.
	Project string `json:"project,omitempty"`
	Item    string `json:"item,omitempty"`
	// Tool is the MCP tool a record was made for, and Client the MCP client's
	// own id (D3). Both are empty on the other two surfaces.
	Tool   string `json:"tool,omitempty"`
	Client string `json:"clientId,omitempty"`
	// Kind is the factory command's kind, for a route that runs one: the
	// command's name and never its arguments. It is empty on every other
	// record — an MCP tool call names its tool in Tool instead.
	Kind string `json:"kind,omitempty"`
	// Status is the response's HTTP status. A tool call that answered with a
	// JSON-RPC error carries the status the transport answered it with, so a
	// refusal is readable here as it is on a route.
	Status int `json:"status"`
	// Reason is why a refusal was refused, cut to a sentence. It is empty for
	// a request that was answered.
	Reason string `json:"reason,omitempty"`
	// RequestID is the caller's own request id, when it sent one: a retry is
	// then readable as a retry.
	RequestID string `json:"requestId,omitempty"`
	// Summary is the record's one fragment: its verb and what it acts on, as
	// a sentence that follows the actor ("changed the factory's host
	// settings"). The daemon writes it from its own table when it records
	// (D7). It is empty on a record written before summaries existed, and
	// a reader must accept that.
	Summary string `json:"summary,omitempty"`
	// Changes are the fields a settings write changed, each with its name
	// and, only when the field is on the allowlist, its new value (D8). It
	// is empty on a record of anything but a settings write, and on a
	// record written before changes were recorded.
	Changes []AuditChange `json:"changes,omitempty"`
}

// AuditChange is one field a settings write changed (D8): the field's name and,
// only when the field is on the allowlist, its new value as one short line of
// plain text. A field not on the allowlist has no value at all.
type AuditChange struct {
	// Field is the setting's name, as the settings document names it.
	Field string `json:"field"`
	// Value is the field's new value, cut to one short line, and set only
	// when the field is on the allowlist.
	Value *string `json:"value,omitempty"`
}

// AuditPage is GET /api/audit's answer: one page of records, newest first, and
// the cursor that asks for the next one.
type AuditPage struct {
	Records []AuditRecord `json:"records"`
	// NextCursor is the cursor for the page after this one, empty when this is
	// the last. It is opaque to a client: pass it back as `cursor` and change
	// nothing else.
	NextCursor string `json:"nextCursor,omitempty"`
}
