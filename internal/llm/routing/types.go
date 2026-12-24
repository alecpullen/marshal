package routing

import (
	"marshal/internal/interaction"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/schema"
)

type AgentRole string

const (
	RoleRouter            AgentRole = "router"
	RoleKnowledge         AgentRole = "knowledge"
	RoleSummarizer        AgentRole = "summarizer"
	RoleRepoScout         AgentRole = "repo_scout"
	RoleTester            AgentRole = "tester"
	RolePlanner           AgentRole = "planner"
	RoleImplementer       AgentRole = "implementer"
	RoleReviewer          AgentRole = "reviewer"
	RoleSecurityReviewer  AgentRole = "security_reviewer"
	RoleSubtask           AgentRole = "subtask"
	RoleTitle             AgentRole = "title"
	RoleSDDImplementer    AgentRole = "sdd_implementer"
	RoleSDDReviewer       AgentRole = "sdd_reviewer"
	RoleSDDBranchReviewer AgentRole = "sdd_branch_reviewer"

	// RoleSDDPlanAuthor is an internal child role for the SDD plan-authoring
	// runner. It is deliberately excluded from AllRoles: it is not a
	// user-editable role and must not appear in /agents settings. It resolves
	// through the implementer slot like any other chat role.
	RoleSDDPlanAuthor AgentRole = "sdd_plan_author"

	// RoleEmbedding selects the text-embedding provider+model. It is
	// deliberately excluded from AllRoles: embedding is not a chat role, so
	// onboarding/settings that enumerate AllRoles must not list it. Resolved
	// via StaticRouter.ResolveEmbedding, not ResolveRole.
	RoleEmbedding AgentRole = "embedding"

	// RoleFast is a fallback source, not a dispatchable role: the low-stakes
	// roles in FastRoles take the fast slot before falling back to the
	// default one. Excluded from AllRoles for the same reason RoleEmbedding
	// is — nothing dispatches it directly.
	RoleFast AgentRole = "fast"

	// RoleCoordinator is a fallback source, not a dispatchable role: Marshal's
	// one conversation takes the marshal slot before falling back to the
	// default one. Excluded from AllRoles for the same reason RoleFast is —
	// it is not a user-editable role, and nothing dispatches it as a work role.
	RoleCoordinator AgentRole = "coordinator"

	// RoleThread is a Marshal thread's role: it talks with the person like the
	// general role and takes the thread slot, falling back to the marshal slot
	// and then the default one. It is in neither AllRoles nor a settings list.
	RoleThread AgentRole = "thread"
)

// FastRoles are the low-stakes roles that resolve through the fast slot
// before falling back to the default one. Setting [models] fast makes these
// cheaper without forcing the user to change every role.
var FastRoles = map[AgentRole]bool{
	RoleRouter:     true,
	RoleTitle:      true,
	RoleSummarizer: true,
	RoleRepoScout:  true,
}

// ReviewerRoles are the internal roles that resolve through [models] reviewer
// before falling back to the default slot. Reviewing is the one place a
// stronger (and usually pricier) model earns its keep, so it gets its own flat
// slot.
var ReviewerRoles = map[AgentRole]bool{
	RoleReviewer:          true,
	RoleSecurityReviewer:  true,
	RoleSDDReviewer:       true,
	RoleSDDBranchReviewer: true,
}

// Slot identifies a user-facing model slot. Chat has five (default, fast,
// reviewer, marshal, thread) and embeddings have their own, kept separate
// because a chat model cannot produce vectors.
type Slot string

const (
	SlotDefault  Slot = "default"
	SlotFast     Slot = "fast"
	SlotReviewer Slot = "reviewer"
	SlotMarshal  Slot = "marshal"
	// SlotThread is the model for threads a person opens. Empty falls back to
	// the marshal slot, then the default.
	SlotThread    Slot = "thread"
	SlotEmbedding Slot = "embedding"
)

// ValidSlot reports whether s is one of SlotDefault, SlotFast, SlotReviewer,
// SlotMarshal, SlotThread. SlotEmbedding is excluded: it is not a chat slot
// and is configured under [indexing] embedding_model, never alongside the chat
// slots.
func ValidSlot(s string) bool {
	switch Slot(s) {
	case SlotDefault, SlotFast, SlotReviewer, SlotMarshal, SlotThread:
		return true
	}
	return false
}

// RoleSlot returns the dedicated slot for role: SlotFast for FastRoles,
// SlotReviewer for ReviewerRoles, SlotMarshal for RoleCoordinator, SlotThread
// for RoleThread, SlotEmbedding for RoleEmbedding, and SlotDefault for all
// other chat roles.
func RoleSlot(role AgentRole) Slot {
	if role == RoleEmbedding {
		return SlotEmbedding
	}
	if role == RoleCoordinator {
		return SlotMarshal
	}
	if role == RoleThread {
		return SlotThread
	}
	if FastRoles[role] {
		return SlotFast
	}
	if ReviewerRoles[role] {
		return SlotReviewer
	}
	return SlotDefault
}

// ModelOverride holds the optional, sparse per-model tuning recorded under
// [models.overrides."<provider>/<model>"]. Everything is optional: a field
// left at its zero value means "use the provider probe, the model catalogue
// or the locality default", exactly as an absent entry does.
//
// LocalOnly is deliberately absent: it is derived from the provider's
// BaseURL at resolution time, so a provider moved from localhost to a remote
// host cannot leave a stale privacy answer behind in the config file.
type ModelOverride struct {
	ContextWindow    int                     `toml:"context_window,omitempty" json:"contextWindow,omitempty"`
	MaxOutputTokens  int                     `toml:"max_output_tokens,omitempty" json:"maxOutputTokens,omitempty"`
	ToolCalling      string                  `toml:"tool_calling,omitempty" json:"toolCalling,omitempty"`
	Vision           string                  `toml:"vision,omitempty" json:"vision,omitempty"`
	Thinking         string                  `toml:"thinking,omitempty" json:"thinking,omitempty"`
	ThinkingOptions  *schema.ThinkingOptions `toml:"thinking_options,omitempty" json:"thinkingOptions,omitempty"`
	ReasoningHistory string                  `toml:"reasoning_history,omitempty" json:"reasoningHistory,omitempty"`
	Temperature      *float64                `toml:"temperature,omitempty" json:"temperature,omitempty"`
	VerificationGate *bool                   `toml:"verification_gate,omitempty" json:"verificationGate,omitempty"`
	// Pricing optionally overrides the built-in pricing table for this model.
	// It is a concrete pointer because pricing no longer imports routing, so
	// this package may import pricing.
	Pricing *pricing.ModelPricing `toml:"pricing,omitempty" json:"pricing,omitempty"`
}

// IsZero reports whether the override changes nothing, so a save can prune
// the entry and keep config.toml minimal.
func (o ModelOverride) IsZero() bool {
	return o.ContextWindow == 0 &&
		o.MaxOutputTokens == 0 &&
		o.ToolCalling == "" &&
		o.Vision == "" &&
		o.Thinking == "" &&
		o.ThinkingOptions == nil &&
		o.ReasoningHistory == "" &&
		o.Temperature == nil &&
		o.VerificationGate == nil &&
		o.Pricing == nil
}

// Apply overlays the override's fields onto spec. Unset fields leave the
// spec's value alone. LocalOnly is never touched (it is derived).
func (o ModelOverride) Apply(spec ModelSpec) ModelSpec {
	if o.ContextWindow > 0 {
		spec.ContextWindow = o.ContextWindow
	}
	if o.MaxOutputTokens > 0 {
		spec.MaxOutputTokens = o.MaxOutputTokens
	}
	if o.ToolCalling != "" {
		spec.ToolCalling = o.ToolCalling
	}
	if o.Vision != "" {
		spec.Vision = o.Vision
	}
	if o.Thinking != "" {
		spec.Thinking = o.Thinking
	}
	if o.ThinkingOptions != nil {
		spec.ThinkingOptions = o.ThinkingOptions
	}
	if o.ReasoningHistory != "" {
		spec.ReasoningHistory = o.ReasoningHistory
	}
	if o.Temperature != nil {
		spec.Temperature = o.Temperature
	}
	if o.VerificationGate != nil {
		spec.VerificationGate = o.VerificationGate
	}
	if o.Pricing != nil {
		spec.Pricing = o.Pricing
	}
	return spec
}

// AllRoles lists every AgentRole in declaration order. Callers that need
// to enumerate roles (onboarding, settings) iterate this instead of
// hardcoding role strings so the list cannot drift from the constants.
var AllRoles = []AgentRole{
	RoleRouter,
	RoleKnowledge,
	RoleSummarizer,
	RoleRepoScout,
	RoleTester,
	RolePlanner,
	RoleImplementer,
	RoleReviewer,
	RoleSecurityReviewer,
	RoleSubtask,
	RoleTitle,
	RoleSDDImplementer,
	RoleSDDReviewer,
	RoleSDDBranchReviewer,
}

// ModelSpec is a resolved provider/model pair plus its effective tuning: the
// synthesized defaults for the provider, refined by a sparse
// [models.overrides] entry. It is what a Route carries. Nothing is
// pre-registered, so naming a model needs no preset to exist first.
type ModelSpec struct {
	Provider        string `toml:"provider"`
	Model           string `toml:"model"`
	ContextWindow   int    `toml:"context_window"`
	MaxOutputTokens int    `toml:"max_output_tokens"`
	ToolCalling     string `toml:"tool_calling"`
	// Vision is "" (unset, same as "auto"), "auto", "on" or "off". It
	// answers "may this route be sent images", not "what does the model
	// understand".
	Vision    string `toml:"vision,omitempty"`
	LocalOnly bool   `toml:"local_only"`
	// Thinking controls reasoning effort: "" = provider default (nothing is
	// sent on the wire), "off" disables thinking where the provider allows
	// it, and any other value (low/medium/high, minimal, etc.) is passed
	// through using the model's control encoding (effort, toggle, or budget).
	// Ignored when the provider reports
	// no reasoning capability.
	Thinking string `toml:"thinking,omitempty"`
	// ThinkingOptions overrides discovered controls for this provider/model pair.
	ThinkingOptions *schema.ThinkingOptions `toml:"thinking_options,omitempty"`
	// ReasoningHistory controls cross-turn reasoning replay: "" or "turn"
	// replays reasoning only within a turn; "final_answers" also carries the
	// reasoning behind earlier turns' final answers (text only).
	ReasoningHistory string `toml:"reasoning_history,omitempty"`
	// Temperature optionally overrides the provider's default sampling
	// temperature for this model. Nil sends nothing on the wire — the
	// provider default applies.
	Temperature *float64 `toml:"temperature,omitempty"`
	// VerificationGate optionally overrides the global
	// [agent] verification_gate setting for this model. Nil means "fall
	// back to the global config". Set true for weak models that benefit
	// from the verify-before-finishing reminder; set false to silence it
	// for a strong model when the gate is enabled globally.
	VerificationGate *bool `toml:"verification_gate,omitempty"`
	// Pricing is an optional override for the built-in pricing table in the
	// pricing package. Nil means "use the built-in table by Model name (or
	// zero if the model is unpriced)".
	Pricing *pricing.ModelPricing `toml:"pricing,omitempty"`
}

// Ref is the canonical "<provider>/<model>" reference this spec resolves.
// It is derived rather than stored, so a spec built by any path reports the
// same reference the config names.
func (s ModelSpec) Ref() string {
	if s.Provider == "" && s.Model == "" {
		return ""
	}
	return s.Provider + "/" + s.Model
}

// ModelSpec.ReasoningHistory values.
const (
	ReasoningHistoryTurn         = "turn"
	ReasoningHistoryFinalAnswers = "final_answers"
)

// ModelSpec.Vision values.
const (
	VisionAuto = "auto"
	VisionOn   = "on"
	VisionOff  = "off"
)

// CustomAgent is a user-defined, named agent that layers prompt, tool
// denylist, approval mode, context budget, and iteration cap on top of the
// model it names. It is dispatched ad-hoc by name (agent.run / /agents Run
// now).
type CustomAgent struct {
	Name string `toml:"name"`
	// Model is a canonical "<provider>/<model>" reference. It needs no
	// pre-registration: it resolves against the configured provider and the
	// sparse [models.overrides] table.
	Model        string   `toml:"model,omitempty"`
	SystemPrompt string   `toml:"system_prompt,omitempty"`
	ToolDenylist []string `toml:"tool_denylist,omitempty"`
	// Mode and Auto optionally narrow the interaction tuple this agent may
	// run with. Absence inherits the parent's value; they are restrictions,
	// never an independent grant.
	Mode                   *interaction.Mode `toml:"mode,omitempty"`
	Auto                   *bool             `toml:"auto,omitempty"`
	MaxIterations          int               `toml:"max_iterations,omitempty"`
	MaxIterationsUnlimited bool              `toml:"max_iterations_unlimited,omitempty"`
	Context                ContextBudget     `toml:"context,omitempty"`
	// Temperature optionally overrides the resolved model's sampling
	// temperature for every run of this agent. Nil keeps the model's value
	// (or the role default when the model sets none).
	Temperature *float64 `toml:"temperature,omitempty"`
	// Thinking optionally overrides the resolved model's reasoning-effort
	// setting ("" keeps the model's value; see ModelSpec.Thinking).
	Thinking string `toml:"thinking,omitempty"`
}

type ContextBudget struct {
	MaxRepoContextTokens int `toml:"max_repo_context_tokens"`
}

type Route struct {
	Role          AgentRole
	Preset        ModelSpec
	ContextBudget ContextBudget
	CustomAgent   *CustomAgent // nil unless resolved for a named custom agent
	// Window is the resolved model context window for this route: the
	// spec's explicit value, else the locality default, lowered by a
	// provider-reported limit. Set per-turn by resolveRoute so the per-turn
	// threshold derivation tracks the model actually in use. 0 only when
	// resolution failed; the caller falls back to its configured budget.
	Window int
	// MaxOutput is the resolved max output tokens for this route: the
	// spec's explicit value, else the locality default, lowered by a
	// provider-reported limit. 0 only when resolution failed.
	MaxOutput int
	// Vision reports that this route may be sent images. Resolved per-turn
	// by resolveRoute: explicit spec, learned rejection, probe, name
	// heuristic, else attempt.
	Vision bool
	// VisionForced is true when the user set vision = "on", so a provider
	// rejection surfaces as itself instead of being retried without images.
	VisionForced bool
}

// VisionFacts supplies what the router cannot know about a model's image
// support: what the provider advertised, and what a provider has already
// refused. Both fields may be nil, and the zero value means "attempt".
type VisionFacts struct {
	// Probe reports what the provider's model list advertised for this
	// model; nil means it could not tell.
	Probe func(spec ModelSpec) *bool
	// Rejected reports whether this model has refused image input before.
	Rejected func(spec ModelSpec) bool
}

// Config is the router's whole view of model configuration: the flat slots,
// the sparse override table, the custom agents, and the provider base URLs the
// locality answer comes from. There is no preset and no profile — a slot is a
// "<provider>/<model>" reference and needs nothing pre-registered.
type Config struct {
	RemoteAllowed    bool
	CustomAgents     map[string]CustomAgent
	ContextBudgets   map[AgentRole]ContextBudget
	ProviderBaseURLs map[string]string // provider name -> base URL

	// DefaultModel, FastModel, ReviewerModel, MarshalModel and ThreadModel are
	// the flat chat slots ([models] default/fast/reviewer/marshal/thread).
	// Each is a canonical "<provider>/<model>" reference resolved against
	// ProviderBaseURLs and Overrides. Fast, Reviewer and Marshal fall back to
	// Default when empty; Thread falls back to Marshal, then Default.
	DefaultModel  string
	FastModel     string
	ReviewerModel string
	MarshalModel  string
	ThreadModel   string
	// EmbeddingModel is the [indexing] embedding_model slot. It is separate
	// from the chat slots because a chat model cannot produce vectors.
	EmbeddingModel string
	// SessionThinking is an optional initial thinking effort for this
	// session ([session] routing / Factory pass). It beats the per-model
	// override but loses to an interactive /effort choice.
	SessionThinking string
	// Overrides is the sparse per-model tuning table keyed by canonical
	// "<provider>/<model>". Absent entry = provider probe + catalogue +
	// locality defaults.
	Overrides map[string]ModelOverride

	// RunRoleOverrides pins individual roles to a model reference for one run
	// (a swarm castlist confirmation or a pipeline dispatch). It is set only
	// on a per-run copy of the config by WithRunRoleOverride, is never
	// persisted, and is consulted before the flat slots.
	//
	// It is a map rather than a slot mutation because several roles share a
	// slot: a run that names both a planner model and an implementer model
	// would otherwise write DefaultModel twice, and which of the two survived
	// would depend on Go's map iteration order — so the implementer could run
	// on whichever model the planner was given. Per-role pinning keeps what
	// each role was given deterministic.
	RunRoleOverrides map[AgentRole]string `json:"-" toml:"-"`
}
