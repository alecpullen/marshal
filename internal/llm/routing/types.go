package routing

import (
	"sort"

	"marshal/internal/interaction"
	"marshal/internal/llm/schema"

	"github.com/pelletier/go-toml/v2"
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
	// user-editable role and must not appear in /agents settings. It
	// resolves through the existing implementer fallback when no dedicated
	// binding exists.
	RoleSDDPlanAuthor AgentRole = "sdd_plan_author"

	// RoleEmbedding selects the text-embedding provider+model. It is
	// deliberately excluded from AllRoles: embedding is not a chat role, so
	// onboarding/settings that enumerate AllRoles must not list it. Resolved
	// via StaticRouter.ResolveEmbedding, not ResolveRole.
	RoleEmbedding AgentRole = "embedding"

	// RoleFast is a fallback source, not a dispatchable role: the low-stakes
	// roles in FastRoles resolve through it before falling back to
	// RoleImplementer. Excluded from AllRoles for the same reason
	// RoleEmbedding is — nothing dispatches it directly.
	RoleFast AgentRole = "fast"
)

// FastRoles are the low-stakes roles that resolve through RoleFast before
// falling back to RoleImplementer. Setting a profile's fast model makes
// these cheaper without forcing the user to bind each one.
var FastRoles = map[AgentRole]bool{
	RoleRouter:     true,
	RoleTitle:      true,
	RoleSummarizer: true,
	RoleRepoScout:  true,
}

// ReviewerRoles are the internal roles that resolve through ReviewerModel
// before falling back to DefaultModel. Reviewing is the one place a stronger
// (and usually pricier) model earns its keep, so it gets its own flat slot.
var ReviewerRoles = map[AgentRole]bool{
	RoleReviewer:          true,
	RoleSecurityReviewer:  true,
	RoleSDDReviewer:       true,
	RoleSDDBranchReviewer: true,
}

// Slot identifies a user-facing model slot. Chat has three (default, fast,
// reviewer) and embeddings have their own, kept separate because a chat model
// cannot produce vectors.
type Slot string

const (
	SlotDefault   Slot = "default"
	SlotFast      Slot = "fast"
	SlotReviewer  Slot = "reviewer"
	SlotEmbedding Slot = "embedding"
)

// ValidSlot reports whether s is one of SlotDefault, SlotFast, SlotReviewer.
// SlotEmbedding is excluded: it is not a chat slot and is configured under
// [indexing] embedding_model, never alongside the chat slots.
func ValidSlot(s string) bool {
	switch Slot(s) {
	case SlotDefault, SlotFast, SlotReviewer:
		return true
	}
	return false
}

// RoleSlot returns the dedicated slot for role: SlotFast for FastRoles,
// SlotReviewer for ReviewerRoles, SlotEmbedding for RoleEmbedding, and
// SlotDefault for all other chat roles.
func RoleSlot(role AgentRole) Slot {
	if role == RoleEmbedding {
		return SlotEmbedding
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
	// Pricing is an optional override for the built-in pricing table; it is
	// typed any for the same import-cycle reason as ModelPreset.Pricing.
	Pricing any `toml:"pricing,omitempty" json:"pricing,omitempty"`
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

// Apply overlays the override's fields onto preset. Unset fields leave the
// preset's value alone. LocalOnly is never touched (it is derived).
func (o ModelOverride) Apply(preset ModelPreset) ModelPreset {
	if o.ContextWindow > 0 {
		preset.ContextWindow = o.ContextWindow
	}
	if o.MaxOutputTokens > 0 {
		preset.MaxOutputTokens = o.MaxOutputTokens
	}
	if o.ToolCalling != "" {
		preset.ToolCalling = o.ToolCalling
	}
	if o.Vision != "" {
		preset.Vision = o.Vision
	}
	if o.Thinking != "" {
		preset.Thinking = o.Thinking
	}
	if o.ThinkingOptions != nil {
		preset.ThinkingOptions = o.ThinkingOptions
	}
	if o.ReasoningHistory != "" {
		preset.ReasoningHistory = o.ReasoningHistory
	}
	if o.Temperature != nil {
		preset.Temperature = o.Temperature
	}
	if o.VerificationGate != nil {
		preset.VerificationGate = o.VerificationGate
	}
	if o.Pricing != nil {
		preset.Pricing = o.Pricing
	}
	return preset
}

// EffectiveBinding resolves role through the profile's inheritance chain:
// the role's own binding, then RoleFast for roles in FastRoles, then
// RoleImplementer. from reports which rung supplied the binding, which is
// what the settings screen renders as provenance. ok is false when no rung
// is bound.
//
// RoleEmbedding is exempt: it has no fallback at all, because a chat model
// cannot produce vectors.
func (p AgentProfile) EffectiveBinding(role AgentRole) (RoleBinding, AgentRole, bool) {
	bound := func(r AgentRole) (RoleBinding, bool) {
		b, ok := p.Roles[r]
		if !ok || (b.Preset == "" && b.CustomAgent == "") {
			return RoleBinding{}, false
		}
		return b, true
	}
	if b, ok := bound(role); ok {
		return b, role, true
	}
	if role == RoleEmbedding {
		return RoleBinding{}, "", false
	}
	if FastRoles[role] {
		if b, ok := bound(RoleFast); ok {
			return b, RoleFast, true
		}
	}
	if role != RoleImplementer {
		if b, ok := bound(RoleImplementer); ok {
			return b, RoleImplementer, true
		}
	}
	return RoleBinding{}, "", false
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

// ModelPreset is a configured provider/model pair plus optional overrides.
// Preset map keys are always "<provider>/<model>"; Name stores the key.
type ModelPreset struct {
	Name            string `toml:"-"`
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
	// temperature for this preset. Nil sends nothing on the wire — the
	// provider default applies.
	Temperature *float64 `toml:"temperature,omitempty"`
	// VerificationGate optionally overrides the global
	// [agent] verification_gate setting for this preset. Nil means "fall
	// back to the global config". Set true for weak models that benefit
	// from the verify-before-finishing reminder; set false to silence it
	// for a strong model when the gate is enabled globally.
	VerificationGate *bool `toml:"verification_gate,omitempty"`
	// Pricing is an optional per-preset override for the built-in pricing
	// table in the pricing package. Nil means "use the built-in table by
	// Model name (or zero if the model is unpriced)". Set to a non-nil
	// *pricing.ModelPricing to override input/output/reasoning/cache rates
	// for a specific preset, e.g. for a self-hosted deployment with custom
	// rates. Typed as `any` (rather than `*pricing.ModelPricing`) to avoid
	// an import cycle: routing is consumed by pricing, not the other way
	// around. pricing.Lookup type-asserts this back to *pricing.ModelPricing.
	Pricing any `toml:"pricing,omitempty"`
}

// ModelPreset.ReasoningHistory values.
const (
	ReasoningHistoryTurn         = "turn"
	ReasoningHistoryFinalAnswers = "final_answers"
)

// ModelPreset.Vision values.
const (
	VisionAuto = "auto"
	VisionOn   = "on"
	VisionOff  = "off"
)

// RoleBinding is a oneOf: exactly one of Preset or CustomAgent is set.
// A bare TOML string ("reasoning") decodes as Preset (see UnmarshalTOML).
type RoleBinding struct {
	Preset      string `toml:"preset,omitempty"`
	CustomAgent string `toml:"custom_agent,omitempty"`
}

// UnmarshalTOML accepts a bare string as Preset, or a table with
// preset/custom_agent. This preserves the pre-custom-agents TOML shape.
func (b *RoleBinding) UnmarshalTOML(v any) error {
	switch raw := v.(type) {
	case string:
		b.Preset = raw
		return nil
	default:
		// Use the standard struct decoder by re-marshalling/unmarshalling.
		data, err := toml.Marshal(map[string]any{"__rb": v})
		if err != nil {
			return err
		}
		var wrap struct {
			RB RoleBinding `toml:"__rb"`
		}
		if err := toml.Unmarshal(data, &wrap); err != nil {
			return err
		}
		*b = wrap.RB
		return nil
	}
}

type AgentProfile struct {
	Name  string
	Roles map[AgentRole]RoleBinding
}

// CustomAgent is a user-defined, named agent that layers prompt, tool
// denylist, approval mode, context budget, and iteration cap on top of a
// referenced ModelPreset. It can fill a role slot (via RoleBinding) or be
// dispatched ad-hoc by name (agent.run / /agents Run now).
type CustomAgent struct {
	Name string `toml:"name"`
	// Preset is the legacy named-preset reference. It is still read when
	// Model is empty so an unmigrated config keeps working, but Model is the
	// preferred form and wins whenever both are set.
	Preset string `toml:"preset,omitempty"`
	// Model is a canonical "<provider>/<model>" reference. Unlike Preset it
	// needs no pre-registration: it resolves against the configured provider
	// and the sparse [models.overrides] table.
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
	// Temperature optionally overrides the resolved preset's sampling
	// temperature for every run of this agent. Nil keeps the preset's
	// value (or the role default when the preset sets none).
	Temperature *float64 `toml:"temperature,omitempty"`
	// Thinking optionally overrides the resolved preset's reasoning-effort
	// setting ("" keeps the preset's value; see ModelPreset.Thinking).
	Thinking string `toml:"thinking,omitempty"`
}

type ContextBudget struct {
	MaxRepoContextTokens int `toml:"max_repo_context_tokens"`
}

type Route struct {
	Role          AgentRole
	Profile       string
	Preset        ModelPreset
	ContextBudget ContextBudget
	CustomAgent   *CustomAgent // nil unless resolved from a RoleBinding.CustomAgent
	// Window is the resolved model context window for this route: the
	// preset's explicit value, else the locality default, lowered by a
	// provider-reported limit. Set per-turn by resolveRoute so the per-turn
	// threshold derivation tracks the model actually in use. 0 only when
	// resolution failed; the caller falls back to its configured budget.
	Window int
	// MaxOutput is the resolved max output tokens for this route: the
	// preset's explicit value, else the locality default, lowered by a
	// provider-reported limit. 0 only when resolution failed.
	MaxOutput int
	// Vision reports that this route may be sent images. Resolved per-turn
	// by resolveRoute: explicit preset, learned rejection, probe, name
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
	// preset; nil means it could not tell.
	Probe func(preset ModelPreset) *bool
	// Rejected reports whether this preset has refused image input before.
	Rejected func(preset ModelPreset) bool
}

type Config struct {
	DefaultProfile   string
	RemoteAllowed    bool
	Presets          map[string]ModelPreset
	Profiles         map[string]AgentProfile
	CustomAgents     map[string]CustomAgent
	ContextBudgets   map[AgentRole]ContextBudget
	ProviderBaseURLs map[string]string // provider name -> base URL for default-preset synthesis
	// EmbeddingPreset names the preset used for embeddings, from
	// [indexing] embedding_preset. Preferred over the legacy per-profile
	// embedding role binding, which ResolveEmbedding still consults as a
	// fallback for configs built without the load-time migration.
	EmbeddingPreset string

	// DefaultModel, FastModel and ReviewerModel are the flat chat slots
	// ([models] default/fast/reviewer). Each is a canonical
	// "<provider>/<model>" reference resolved against ProviderBaseURLs and
	// Overrides, so no preset has to be materialized first. When all three
	// are empty the router falls back to the legacy profile path, which is
	// what keeps an unmigrated config working.
	DefaultModel  string
	FastModel     string
	ReviewerModel string
	// EmbeddingModel is the [indexing] embedding_model slot. It is separate
	// from EmbeddingPreset for the same reason: it needs no pre-registration.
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
	// the profile chain gave each role.
	RunRoleOverrides map[AgentRole]string `json:"-" toml:"-"`
}

// directChatModel reports whether any flat chat slot is configured, i.e.
// whether ResolveRole should resolve from the slots rather than from the
// legacy profile chain.
func (c Config) directChatModel() bool {
	return c.DefaultModel != "" || c.FastModel != "" || c.ReviewerModel != ""
}

// PresetRoleBinding reports one profile's binding of roles to a preset,
// as produced by the PresetRoleBindings inversion used by the agent
// roster to annotate which model suits which kind of task.
type PresetRoleBinding struct {
	Profile string
	Roles   []AgentRole
}

// PresetRoleBindings inverts cfg.Profiles into a per-preset view: for
// every preset name bound anywhere, the profiles that bind it and the
// roles each profile binds, where a role counts only when
// EffectiveBinding resolves it from that exact role (bindings inherited
// from the fast rung or the implementer rung are attributed to that rung,
// mirroring what ResolveRoleIfBound treats as "explicitly bound"). Roles
// are sorted in AllRoles declaration order; profile names are sorted.
// Iterates AllRoles only — RoleEmbedding and RoleFast are excluded there
// by design (embedding is not a chat role; fast is a fallback source), so
// neither can ever be advertised as a binding.
// The cfg is not mutated.
func PresetRoleBindings(cfg Config) map[string][]PresetRoleBinding {
	profiles := make([]string, 0, len(cfg.Profiles))
	for name := range cfg.Profiles {
		profiles = append(profiles, name)
	}
	sort.Strings(profiles)

	m := map[string]map[string][]AgentRole{} // preset -> profile -> roles
	for _, pname := range profiles {
		profile := cfg.Profiles[pname]
		for _, r := range AllRoles {
			b, from, ok := profile.EffectiveBinding(r)
			if !ok || from != r || b.Preset == "" {
				continue
			}
			if m[b.Preset] == nil {
				m[b.Preset] = map[string][]AgentRole{}
			}
			m[b.Preset][pname] = append(m[b.Preset][pname], r)
		}
	}

	out := make(map[string][]PresetRoleBinding, len(m))
	for preset, byProfile := range m {
		profNames := make([]string, 0, len(byProfile))
		for pname := range byProfile {
			profNames = append(profNames, pname)
		}
		sort.Strings(profNames)
		for _, pname := range profNames {
			out[preset] = append(out[preset], PresetRoleBinding{Profile: pname, Roles: byProfile[pname]})
		}
	}
	return out
}

// PresetRoleBindingsSorted is PresetRoleBindings plus the sorted preset
// names, so callers can render deterministically in one pass.
func PresetRoleBindingsSorted(cfg Config) (map[string][]PresetRoleBinding, []string) {
	m := PresetRoleBindings(cfg)
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return m, names
}
