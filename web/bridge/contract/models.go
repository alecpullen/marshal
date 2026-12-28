package contract

// The models and routing document is what the control agent's `config/get`
// answers, which GET /api/models passes through unchanged
// (internal/acp/config.go, web/bridge/models.go). Providers and presets are
// user-global only: nothing here is ever saved to a project config.

// ProviderView is one provider as clients see it. A provider's key is never
// part of it: HasKey and KeySource are all a client learns, and
// PUT /api/models/providers/{name}/key is the only way a key goes in.
type ProviderView struct {
	Type        string `json:"type"`
	BaseURL     string `json:"baseUrl"`
	APIKeyEnv   string `json:"apiKeyEnv,omitempty"`
	ToolCalling bool   `json:"toolCalling"`
	Template    string `json:"template,omitempty"`
	Auth        string `json:"auth,omitempty"`
	KeepAlive   string `json:"keepAlive,omitempty"`
	// ThinkingBudget, ReasoningSummary, ReasoningField, StructuredOutput and
	// TemperatureLocked are the provider's own knobs, passed through.
	ThinkingBudget    int    `json:"thinkingBudget,omitempty"`
	ReasoningSummary  bool   `json:"reasoningSummary,omitempty"`
	ReasoningField    string `json:"reasoningField,omitempty"`
	StructuredOutput  bool   `json:"structuredOutput,omitempty"`
	TemperatureLocked bool   `json:"temperatureLocked,omitempty"`
	// HasKey says a key can be read for this provider now; KeySource says
	// where from: config, env or none.
	HasKey    bool   `json:"hasKey"`
	KeySource string `json:"keySource"`
	// HeaderNames are the static request headers configured for this
	// provider. Only the names travel: header values are write-only.
	HeaderNames []string `json:"headerNames,omitempty"`
}

// ProviderWrite is one provider as PUT /api/models/providers takes it: the
// same record without the read-only credential facts, plus the static request
// headers. An omitted headers map keeps the stored one.
type ProviderWrite struct {
	Type              string            `json:"type"`
	BaseURL           string            `json:"baseUrl"`
	APIKeyEnv         string            `json:"apiKeyEnv,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	ToolCalling       bool              `json:"toolCalling"`
	Template          string            `json:"template,omitempty"`
	Auth              string            `json:"auth,omitempty"`
	KeepAlive         string            `json:"keepAlive,omitempty"`
	ThinkingBudget    int               `json:"thinkingBudget,omitempty"`
	ReasoningSummary  bool              `json:"reasoningSummary,omitempty"`
	ReasoningField    string            `json:"reasoningField,omitempty"`
	StructuredOutput  bool              `json:"structuredOutput,omitempty"`
	TemperatureLocked bool              `json:"temperatureLocked,omitempty"`
}

// ProviderCreate is POST /api/models/providers' body: one provider created in
// one request, credentials and static headers included. A duplicate name is a
// 409 conflict and leaves the existing provider untouched.
type ProviderCreate struct {
	Name              string            `json:"name"`
	Type              string            `json:"type,omitempty"`
	BaseURL           string            `json:"baseUrl,omitempty"`
	APIKey            string            `json:"apiKey,omitempty"`
	APIKeyEnv         string            `json:"apiKeyEnv,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	ToolCalling       bool              `json:"toolCalling,omitempty"`
	Template          string            `json:"template,omitempty"`
	Auth              string            `json:"auth,omitempty"`
	KeepAlive         string            `json:"keepAlive,omitempty"`
	ThinkingBudget    int               `json:"thinkingBudget,omitempty"`
	ReasoningSummary  bool              `json:"reasoningSummary,omitempty"`
	ReasoningField    string            `json:"reasoningField,omitempty"`
	StructuredOutput  bool              `json:"structuredOutput,omitempty"`
	TemperatureLocked bool              `json:"temperatureLocked,omitempty"`
}

// ProviderCreated is POST /api/models/providers' answer: the provider's name
// and its sanitized view. Neither the key nor header values are included.
type ProviderCreated struct {
	Name     string       `json:"name"`
	Provider ProviderView `json:"provider"`
}

// ProvidersUpdate is PUT /api/models/providers' body. A null provider is
// removed.
type ProvidersUpdate struct {
	Providers map[string]*ProviderWrite `json:"providers"`
}

// ModelOverride is one sparse per-model tuning, keyed by the model's
// "<provider>/<model>" reference. Every field is optional: an absent one
// means "use the provider probe, the model catalogue or the locality
// default". A zero-value entry deletes the key.
type ModelOverride struct {
	ContextWindow    int      `json:"contextWindow,omitempty"`
	MaxOutputTokens  int      `json:"maxOutputTokens,omitempty"`
	ToolCalling      string   `json:"toolCalling,omitempty"`
	Vision           string   `json:"vision,omitempty"`
	Thinking         string   `json:"thinking,omitempty"`
	ReasoningHistory string   `json:"reasoningHistory,omitempty"`
	Temperature      *float64 `json:"temperature,omitempty"`
	VerificationGate *bool    `json:"verificationGate,omitempty"`
}

// ModelOverridesUpdate is PUT /api/models/overrides' body. A null or
// zero-value entry removes the override.
type ModelOverridesUpdate struct {
	Overrides map[string]*ModelOverride `json:"overrides"`
}

// ModelSlots is the flat slot view: what each slot runs, as a canonical
// "<provider>/<model>" reference or empty. Fast, Reviewer and Marshal fall back
// to Default when empty; Thread falls back to Marshal, then Default.
type ModelSlots struct {
	Default  string `json:"default,omitempty"`
	Fast     string `json:"fast,omitempty"`
	Reviewer string `json:"reviewer,omitempty"`
	// Marshal is what a thread with Marshal runs. A daemon older than the field
	// sends none.
	Marshal string `json:"marshal,omitempty"`
	// Thread is the model threads a person opens start on; "" follows the
	// marshal slot, then the default.
	Thread    string `json:"thread,omitempty"`
	Embedding string `json:"embedding,omitempty"`
}

// DiscoveredModel is one model a provider reported, with the thinking levels
// Marshal would offer it. ThinkingLevels is absent when nothing is known about
// the model's controls.
type DiscoveredModel struct {
	ID              string   `json:"id"`
	Name            string   `json:"name,omitempty"`
	Build           string   `json:"build,omitempty"`
	ContextWindow   int      `json:"contextWindow,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	ThinkingLevels  []string `json:"thinkingLevels,omitempty"`
}

// RoutingUpdate is PUT /api/models/routing' body: the parts of the routing
// document a client changes. An omitted part is left as it was.
type RoutingUpdate struct {
	// The direct-model slots. A null leaves the slot as it was; an empty
	// string clears an optional one.
	Default   *string `json:"default,omitempty"`
	Fast      *string `json:"fast,omitempty"`
	Reviewer  *string `json:"reviewer,omitempty"`
	Embedding *string `json:"embedding,omitempty"`
}

// ProviderKey is PUT /api/models/providers/{name}/key's body. It goes one way:
// no route answers a key back.
type ProviderKey struct {
	Key string `json:"key"`
}

// ProviderSignIn is where a subscription's sign-in stands: the answer of
// GET, POST and DELETE /api/models/providers/{name}/sign-in.
type ProviderSignIn struct {
	// State is "out", "waiting", "in" or "failed". "failed" is only the last
	// attempt's; it is "in" when an older sign-in still stands.
	State string `json:"state"`
	// URL, Code and ExpiresAt are set while State is "waiting".
	URL       string `json:"url,omitempty"`
	Code      string `json:"code,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Reason is why the last attempt failed: "expired", "refused",
	// "unavailable", "storage" or "network". Message is its sentence.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// Kept is "keychain" or "file": where the sign-in is, or would go.
	Kept string `json:"kept,omitempty"`
	// Plan is the subscription's plan, when known.
	Plan string `json:"plan,omitempty"`
}

// ProviderTemplate is one entry of the provider catalog a client offers when
// someone adds a provider: GET /api/models/templates' answer, one per entry.
// The fields and their JSON are the agent's own (acpwire.ProviderTemplate), so
// a template the TUI would fill a form from fills the Studio's the same way.
// Auth is "" for an API key or "oauth" for a browser sign-in; Local marks a
// server on this machine, which is listed first.
type ProviderTemplate struct {
	ID                string   `json:"id"`
	Label             string   `json:"label"`
	Type              string   `json:"type"`
	BaseURL           string   `json:"baseUrl,omitempty"`
	Local             bool     `json:"local,omitempty"`
	ToolCalling       bool     `json:"toolCalling,omitempty"`
	StructuredOutput  bool     `json:"structuredOutput,omitempty"`
	TemperatureLocked bool     `json:"temperatureLocked,omitempty"`
	Auth              string   `json:"auth,omitempty"`
	KeyEnv            string   `json:"keyEnv,omitempty"`
	KeyHint           string   `json:"keyHint,omitempty"`
	Models            []string `json:"models,omitempty"`
}

// ProviderTemplates is the catalog as a list: what GET /api/models/templates
// encodes. A named slice type rather than a wrapper object, because the
// agent's own method answers a bare JSON array.
type ProviderTemplates []ProviderTemplate

// ProbeRequest is POST /api/models/probe's body.
type ProbeRequest struct {
	Name string `json:"name"`
}

// ProbeModel is one model a probe found.
type ProbeModel struct {
	ID            string `json:"id"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

// ProbeResult is POST /api/models/probe's answer. A probe that failed is a
// result with Error set, not a refusal.
type ProbeResult struct {
	Models []ProbeModel `json:"models"`
	Error  string       `json:"error,omitempty"`
}

// How a ModelMatch resembles the model it was asked for, best first.
const (
	ModelMatchBuild   = "build"   // the same release, by the provider's own word
	ModelMatchName    = "name"    // the same name, and no release to compare
	ModelMatchOther   = "other"   // the same model in another release
	ModelMatchVariant = "variant" // a fast, free or changed version of it
	ModelMatchNear    = "near"    // a similar name
)

// ModelMatch is one model of another provider that may be the same.
type ModelMatch struct {
	Model string `json:"model"` // "<provider>/<model>"
	Name  string `json:"name,omitempty"`
	Build string `json:"build,omitempty"`
	Match string `json:"match"`
	// Differs are the parts of the name the two do not share: "fast", "1017".
	Differs []string `json:"differs,omitempty"`
}

// ModelMatches is GET /api/models/similar?model=<provider>/<model>.
type ModelMatches struct {
	Model   string       `json:"model"`
	Matches []ModelMatch `json:"matches"`
}

// ModelsConfig is GET /api/models' answer: the user-global config's providers,
// models, roles and caps.
type ModelsConfig struct {
	Providers map[string]ProviderView `json:"providers"`
	// Models is the flat slot view: default, fast, reviewer and embedding.
	Models ModelSlots `json:"models"`
	// Overrides is the sparse per-model tuning, keyed by "<provider>/<model>".
	Overrides map[string]ModelOverride `json:"overrides"`
	// Discovered is every configured provider's cached model list, keyed by
	// provider name. An entry outlives its discovery TTL: a picker shows a
	// stale list rather than none.
	Discovered   map[string][]DiscoveredModel `json:"discovered"`
	CustomAgents []string                     `json:"customAgents"`
	Budgets      Budgets                      `json:"budgets"`
}

// BudgetsUpdate is PUT /api/budgets' body: the caps, written to the user's
// global config, which answers the report it stored.
type BudgetsUpdate struct {
	Budgets Budgets `json:"budgets"`
}
