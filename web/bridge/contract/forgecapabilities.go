package contract

// ForgeCapability is one operation in a repository's factory capability
// report: whether the forge performs it for this repository, why not when it
// does not, and whether the factory needs it at all.
//
// The words come from the forge's own report (web/bridge/factory_forge.go),
// so a refusal shown here says what the instance said rather than a generic
// "unsupported".
type ForgeCapability struct {
	Operation string `json:"operation"`
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
	// Required is whether the factory lifecycle cannot run without this
	// operation. The rest are optional: a forge without one is used for what
	// it has, and the operation that needs it is refused when reached.
	Required bool `json:"required"`
}

// ForgeCapabilities is GET /api/repos/{id}/factory-capabilities' answer: what
// one registered repository's forge can do for the factory (Factory F1).
//
// A forge that could not be asked — no token credential, an instance that did
// not answer — is not an HTTP failure: the route answers 200 with Error set
// and no operations, so the Studio can show the reason beside the repository
// instead of an error page. Product and Version are the probed instance's own,
// empty until a forge probe reports them (design F7).
type ForgeCapabilities struct {
	Forge      string            `json:"forge"`
	Product    string            `json:"product,omitempty"`
	Version    string            `json:"version,omitempty"`
	Operations []ForgeCapability `json:"operations"`
	Error      string            `json:"error,omitempty"`
}

// CommitStatusContexts is GET /api/repos/{id}/status-contexts' answer: the
// commit status contexts seen on the branch's recent commits, for a person to
// pick expected checks from (design F2).
//
// An empty Contexts means the commits carry no statuses — a real answer, not a
// failure. A forge or credential that could not be read answers with Error
// set, so the Studio can say why the list is unavailable.
type CommitStatusContexts struct {
	Branch   string   `json:"branch,omitempty"`
	Contexts []string `json:"contexts"`
	Error    string   `json:"error,omitempty"`
}
