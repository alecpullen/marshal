package contract

// Credential is one forge credential as GET /api/credentials answers it
// (web/bridge/repos_http.go). It never carries a value: Set says whether the
// secret it points at can be read now, and nothing on the wire can write or
// read that secret.
type Credential struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // none, pat, ssh or vault
	// EnvVar is where a pat credential's token is read from.
	EnvVar string `json:"envVar,omitempty"`
	// KeyPath is the private key an ssh credential names.
	KeyPath string `json:"keyPath,omitempty"`
	// Ref is the vault path a vault credential names.
	Ref  string `json:"ref,omitempty"`
	User string `json:"user,omitempty"`
	// Set reports whether the secret exists; the credential is refused at use
	// when it does not.
	Set bool `json:"set"`
}

// CredentialInput is POST /api/credentials' body: the same record without the
// read-only Set.
type CredentialInput struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	EnvVar  string `json:"envVar,omitempty"`
	KeyPath string `json:"keyPath,omitempty"`
	Ref     string `json:"ref,omitempty"`
	User    string `json:"user,omitempty"`
}

// ForgeProbe is what a probe of a repository's forge instance recorded, in the
// instance's own terms: the product it reports itself as (gitea or forgejo), its
// version, and which of the factory's operations its API offers (design F7).
// Notice says what a person should change when the declaration and the instance
// disagree. It is written by the bridge and read-only on the wire: a repository
// registers a forge, never a probe result.
type ForgeProbe struct {
	Product string `json:"product,omitempty"`
	Version string `json:"version,omitempty"`
	// Operations names the factory operations the instance's API offers, in
	// the factory's own words, so a refusal can repeat them.
	Operations []string `json:"operations,omitempty"`
	// Source says how the answer was reached: "description" when the instance's
	// published API description decided it, "endpoints" when it serves none and
	// the read-only endpoints answered instead.
	Source string `json:"source,omitempty"`
	// Notice is what a person should change, such as declaring the kind the
	// instance actually reports. Empty when the declaration agrees.
	Notice string `json:"notice,omitempty"`
	// ProbedAt is when the answer was read.
	ProbedAt string `json:"probedAt,omitempty"`
}

// Repo is one registered repository: GET /api/repos' row and POST /api/repos'
// body (web/bridge/workspace.go).
type Repo struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	Branch  string `json:"branch,omitempty"`
	CredRef string `json:"credRef,omitempty"`
	OwnerID string `json:"ownerId"`
	// Forge names the hosting provider's API family: github, gitea or
	// forgejo. Gitea and Forgejo share one implementation of the API they
	// have in common and each is its own kind, because the instances
	// diverge (design F6).
	Forge string `json:"forge,omitempty"`
	// APIBase overrides the API root for a self-hosted instance.
	APIBase string `json:"apiBase,omitempty"`
	// Watch turns the issue poller on, and WatchLabel is the label that
	// triggers a spawn.
	Watch      bool   `json:"watch,omitempty"`
	WatchLabel string `json:"watchLabel,omitempty"`
	// LastPolled and LastPollErr are what the poller last did.
	LastPolled  string `json:"lastPolled,omitempty"`
	LastPollErr string `json:"lastPollErr,omitempty"`
	// Probe is what the last probe of the instance recorded: the product it
	// reports, its version and which operations its API offers (design F7).
	// It is read-only on the wire.
	Probe *ForgeProbe `json:"probe,omitempty"`
}
