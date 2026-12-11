package routing

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var (
	ErrProfileNotFound = errors.New("routing: profile not found")
	// ErrNoModelConfigured is returned instead of ErrProfileNotFound when
	// the config names no model at all — the genuine first-run state,
	// before /connect has been used. Config.Default() sets Profile.Default
	// to "local_balanced" but ships no profiles, so without this the very
	// first thing a new user saw was a complaint about a profile name they
	// had never heard of. Callers can match on it to offer onboarding.
	ErrNoModelConfigured     = errors.New("no model configured — run /connect to add one")
	ErrPresetNotFound        = errors.New("routing: preset not found")
	ErrRemoteProviderBlocked = errors.New("routing: remote provider blocked")
	// ErrUnknownProvider is returned when an explicit provider/model pair
	// names a provider that has no configured preset.
	ErrUnknownProvider = errors.New("routing: unknown provider")

	errRoleNotConfigured   = errors.New("routing: role not configured")
	errCustomAgentNotFound = errors.New("routing: custom agent not found")

	// ErrEmbeddingNotConfigured is returned by ResolveEmbedding when the active
	// profile has no embedding role. Callers use it to gracefully disable
	// embedding-dependent features rather than fail.
	ErrEmbeddingNotConfigured = errors.New("routing: embedding role not configured")
)

type StaticRouter struct {
	config Config
	// Vision is set by the composition root (internal/app). The zero value
	// means attempt: no probe, no recorded rejection.
	Vision VisionFacts
}

func NewStaticRouter(config Config) *StaticRouter {
	return &StaticRouter{config: config}
}

// finalizeVision answers "may this route be sent images" for a built route.
func (r *StaticRouter) finalizeVision(route Route) Route {
	var probe *bool
	if r.Vision.Probe != nil {
		probe = r.Vision.Probe(route.Preset)
	}
	rejected := r.Vision.Rejected != nil && r.Vision.Rejected(route.Preset)
	route.Vision, route.VisionForced = resolveVision(route.Preset, probe, rejected)
	return route
}

// resolveVision answers one question: may this route be sent images. It is
// not a claim about what the model understands.
//
// First match wins: an explicit preset, a learned rejection, a probe, a
// text-only name heuristic, else attempt. Attempt is the default because a
// loud rejection is recoverable (the runner retries without images) while a
// wrong "off" blocks the feature at first use.
func resolveVision(preset ModelPreset, probeVision *bool, rejected bool) (vision, forced bool) {
	switch preset.Vision {
	case VisionOn:
		return true, true
	case VisionOff:
		return false, false
	}
	if rejected {
		return false, false
	}
	if probeVision != nil {
		return *probeVision, false
	}
	if textOnlyModelName(preset.Model) {
		return false, false
	}
	return true, false
}

// textOnlyModelName names families with no vision input at all. It is a
// heuristic, so it only ever answers "no": an unrecognised model is attempted.
func textOnlyModelName(model string) bool {
	m := strings.ToLower(model)
	for _, s := range []string{"whisper", "text-embedding", "embed-", "bge-", "e5-", "rerank"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

func (r *StaticRouter) Resolve(class string) (Route, error) {
	return r.ResolveRole(roleForTaskClass(class))
}

// ResolveRole resolves a route for an explicit agent role.
//
// In direct-model mode (any of [models] default/fast/reviewer is set) the
// role's slot decides the model: fast roles take FastModel, reviewer roles
// take ReviewerModel, everything else takes DefaultModel, and the first two
// fall back to DefaultModel when their own slot is empty. Otherwise the
// legacy profile inheritance chain applies: the role's own binding → the fast
// rung (for roles in FastRoles) → the implementer preset.
func (r *StaticRouter) ResolveRole(role AgentRole) (Route, error) {
	if r.config.directChatModel() {
		return r.resolveDirectRole(role)
	}
	return r.resolveProfileRole(role)
}

// resolveDirectRole resolves role from the flat chat slots.
func (r *StaticRouter) resolveDirectRole(role AgentRole) (Route, error) {
	if role == RoleEmbedding {
		// Embedding has its own slot and no chat fallback.
		return r.ResolveEmbedding()
	}
	// A per-run pin (swarm castlist, pipeline dispatch) names this role
	// directly and outranks the slot: it is the only way to give two roles
	// that share a slot different models for one run.
	ref, pinned := r.config.RunRoleOverrides[role]
	if !pinned {
		switch RoleSlot(role) {
		case SlotFast:
			ref = r.config.FastModel
			if ref == "" {
				ref = r.config.DefaultModel
			}
		case SlotReviewer:
			ref = r.config.ReviewerModel
			if ref == "" {
				ref = r.config.DefaultModel
			}
		default:
			ref = r.config.DefaultModel
		}
	}
	if ref == "" {
		return Route{}, ErrNoModelConfigured
	}
	route, err := r.resolveModelRef(ref, role)
	if err != nil {
		return Route{}, err
	}
	return route, nil
}

// resolveModelRef builds the Route for one canonical "<provider>/<model>"
// reference: it synthesizes/loads the model's preset (applying any sparse
// override), enforces the remote-provider privacy gate, applies the role's
// built-in default temperature when nothing else set one, attaches the role's
// context budget, and resolves vision.
func (r *StaticRouter) resolveModelRef(ref string, role AgentRole) (Route, error) {
	preset, err := r.buildModelPreset(ref)
	if err != nil {
		return Route{}, err
	}
	if !preset.LocalOnly && !r.config.RemoteAllowed {
		return Route{}, fmt.Errorf("%w: model %s", ErrRemoteProviderBlocked, ref)
	}
	// The session's initial thinking effort outranks the per-model override.
	// It is applied here, before applyCustomAgent, so a custom agent that sets
	// its own thinking still wins; every entry point that resolves one model
	// reference (a slot, an explicit pair, a custom agent) therefore agrees.
	if r.config.SessionThinking != "" {
		preset.Thinking = r.config.SessionThinking
	}
	if preset.Temperature == nil {
		preset.Temperature = RoleDefaultTemperature(role)
	}
	return r.finalizeVision(Route{
		Role:          role,
		Profile:       r.config.DefaultProfile,
		Preset:        preset,
		ContextBudget: r.config.ContextBudgets[role],
	}), nil
}

// ResolveRoleIfBound resolves a role route only when that role's own slot is
// explicitly configured — a fast or reviewer role whose slot is empty and
// would only inherit DefaultModel does NOT count. Callers use this for "pin
// only when explicitly bound" semantics (e.g. /review): ok=false means fall
// back to the caller's active model.
func (r *StaticRouter) ResolveRoleIfBound(role AgentRole) (Route, bool) {
	if r.config.directChatModel() {
		if _, pinned := r.config.RunRoleOverrides[role]; pinned {
			// A per-run pin names this role explicitly for this run, so it is
			// bound whatever its slot says.
			route, err := r.ResolveRole(role)
			if err != nil {
				return Route{}, false
			}
			return route, true
		}
		bound := (FastRoles[role] && r.config.FastModel != "") ||
			(ReviewerRoles[role] && r.config.ReviewerModel != "") ||
			(role == RoleImplementer && r.config.DefaultModel != "")
		if !bound {
			return Route{}, false
		}
		route, err := r.ResolveRole(role)
		if err != nil {
			return Route{}, false
		}
		return route, true
	}
	profile, ok := r.config.Profiles[r.config.DefaultProfile]
	if !ok {
		return Route{}, false
	}
	if _, from, ok := profile.EffectiveBinding(role); !ok || from != role {
		return Route{}, false
	}
	route, err := r.ResolveRole(role)
	if err != nil {
		return Route{}, false
	}
	return route, true
}

// ResolveEmbedding resolves the embedding provider+model. It prefers the
// structural [indexing] embedding_model slot, then the structural
// embedding_preset, falling back to the active profile's legacy embedding
// role binding for configs built without the load-time migration. Unlike
// ResolveRole it has NO implementer fallback — a chat model cannot produce
// vectors. Returns ErrEmbeddingNotConfigured when no source is set (or no
// profile exists), and ErrRemoteProviderBlocked when the resolved model is
// remote under remote_providers_allowed = false.
func (r *StaticRouter) ResolveEmbedding() (Route, error) {
	if r.config.EmbeddingModel != "" {
		return r.resolveModelRef(r.config.EmbeddingModel, RoleEmbedding)
	}
	if r.config.EmbeddingPreset != "" {
		// Structural [indexing] embedding_preset — resolve directly. A
		// missing preset name surfaces ErrPresetNotFound (not the friendly
		// "not configured"), so a typo is visible.
		return r.resolvePresetBinding(r.config.EmbeddingPreset, RoleEmbedding, r.config.DefaultProfile)
	}
	// Legacy fallback: per-profile embedding role binding.
	route, err := r.resolveProfileRole(RoleEmbedding)
	if err != nil {
		if isNoConfiguredRoute(err) {
			return Route{}, ErrEmbeddingNotConfigured
		}
		return Route{}, err
	}
	return route, nil
}

func roleForTaskClass(class string) AgentRole {
	switch class {
	case "question":
		return RoleRepoScout
	case "knowledge":
		return RoleKnowledge
	case "edit", "command":
		return RoleImplementer
	default:
		return RoleImplementer
	}
}

func (r *StaticRouter) resolveProfileRole(role AgentRole) (Route, error) {
	profile, ok := r.config.Profiles[r.config.DefaultProfile]
	if !ok {
		// Nothing to route through at all: no profile was ever defined and
		// no preset exists for RoutingConfig to synthesize one from. That
		// is first-run, not a misconfigured profile name.
		if len(r.config.Profiles) == 0 && len(r.config.Presets) == 0 {
			return Route{}, ErrNoModelConfigured
		}
		return Route{}, fmt.Errorf("%w: %s", ErrProfileNotFound, r.config.DefaultProfile)
	}
	binding, from, ok := profile.EffectiveBinding(role)
	if !ok {
		// The whole chain failed. Name the final fallback rung so the error
		// points at what also wasn't found, matching the pre-fast-chain
		// behavior where the implementer fallback error won.
		errRole := role
		if role != RoleImplementer && role != RoleEmbedding {
			errRole = RoleImplementer
		}
		return Route{}, fmt.Errorf("%w: %s role %s", errRoleNotConfigured, profile.Name, errRole)
	}
	if binding.CustomAgent != "" {
		return r.resolveAgentBinding(binding.CustomAgent, from, profile.Name)
	}
	// The route reports the rung that supplied the binding: a fallback to
	// the implementer preset surfaces as RoleImplementer (the pre-existing
	// contract), and a fast-rung resolution surfaces as RoleFast.
	route, err := r.resolvePresetBinding(binding.Preset, from, profile.Name)
	if err != nil {
		return Route{}, err
	}
	// Defaults follow the REQUESTED role, not the fallback rung that supplied
	// the binding: a planner falling back to the implementer preset still gets
	// planner (nil) temperature, not 0.2.
	if route.Preset.Temperature == nil {
		route.Preset.Temperature = RoleDefaultTemperature(role)
	}
	return route, nil
}

// IsCanonicalPresetName reports whether name is exactly "<provider>/<model>".
func IsCanonicalPresetName(name string) bool {
	provider, model, ok := strings.Cut(name, "/")
	return ok && provider != "" && model != "" && !strings.Contains(provider, "/")
}

// ParseModelRef splits a canonical "<provider>/<model>" reference on the
// first slash only, so model IDs that themselves contain a slash
// (moonshotai/kimi-k2-instruct) or a colon (qwen3:8b) survive intact.
//
// ok is false when either half is empty or the provider half contains
// whitespace: "ollama/" and "bad provider/model" are typos, not references.
func ParseModelRef(ref string) (provider, model string, ok bool) {
	provider, model, found := strings.Cut(ref, "/")
	if !found || provider == "" || model == "" {
		return "", "", false
	}
	if strings.ContainsAny(provider, " \t\r\n") {
		return "", "", false
	}
	return provider, model, true
}

// defaultPreset synthesizes a ModelPreset for providerName/modelID from the
// provider base URL and Marshal's default limits. It is used when no explicit
// [models.presets.<provider>/<model>] override exists.
func defaultPreset(providerName, modelID, baseURL string) ModelPreset {
	local := IsLocalProvider(baseURL)
	ctx, out := DefaultModelLimits(local)
	return ModelPreset{
		Name:            providerName + "/" + modelID,
		Provider:        providerName,
		Model:           modelID,
		ContextWindow:   ctx,
		MaxOutputTokens: out,
		LocalOnly:       local,
	}
}

// presetProviderBaseURL returns the configured base URL for a provider name,
// or "" when the provider is unknown.
func (r *StaticRouter) presetProviderBaseURL(providerName string) string {
	return r.config.ProviderBaseURLs[providerName]
}

// buildModelPreset resolves one canonical "<provider>/<model>" reference into
// a ModelPreset without requiring it to be pre-registered.
//
// The result starts as the synthesized default — locality from the provider's
// BaseURL, limits from DefaultModelLimits — and is then refined by either a
// sparse [models.overrides] entry or, when there is none, a legacy
// [models.presets] entry. An override entry is authoritative: a field it
// leaves unset means "automatic", so resolution falls back to the synthesized
// default rather than to whatever the legacy preset happens to carry. That is
// what makes resetting one field in the override editor (or deleting the
// whole entry) take effect while a preset for the same model still exists;
// overlaying the override onto the preset instead would keep the preset's
// value alive through a reset. Migration derives every override from its
// preset, so a migrated config loses nothing — a *hand-written* pair that
// disagrees is reported by Diagnose rather than silently honoured.
//
// LocalOnly is derived from the provider's BaseURL whenever that provider is
// configured, never trusted from the file: a stale local_only = true must not
// widen the remote privacy gate. A provider with no configured entry has no
// base URL to derive from, so there the preset's own flag stands — such a
// route cannot be constructed anyway (there is no provider to send it to), and
// refusing it here would turn a deleted provider entry into a routing failure
// for a config that used to work.
func (r *StaticRouter) buildModelPreset(ref string) (ModelPreset, error) {
	provider, model, ok := ParseModelRef(ref)
	if !ok {
		// A legacy non-canonical preset name ("fast", "coder") is still a
		// valid reference as long as the preset table carries it; only an
		// unknown name is an error.
		if preset, exists := r.config.Presets[ref]; exists {
			if local, known := r.derivedLocalOnly(preset.Provider); known {
				preset.LocalOnly = local
			}
			preset.Name = ref
			return preset, nil
		}
		return ModelPreset{}, fmt.Errorf("%w: invalid model reference %q", ErrUnknownProvider, ref)
	}
	baseURL, known := r.config.ProviderBaseURLs[provider]
	if !known {
		// No configured provider: a stored preset is the only thing that can
		// describe this model, so honour it (its own locality flag included —
		// see the note above).
		if preset, ok := r.config.Presets[ref]; ok {
			preset.Name = ref
			return preset, nil
		}
		return ModelPreset{}, fmt.Errorf("%w: %q", ErrUnknownProvider, ref)
	}
	preset := defaultPreset(provider, model, baseURL)
	if override, hasOverride := r.config.Overrides[ref]; hasOverride {
		return override.Apply(preset), nil
	}
	if stored, ok := r.config.Presets[ref]; ok {
		// Legacy preset: its explicit limits and tuning are the baseline, but
		// locality stays derived from the provider URL and the identity stays
		// canonical.
		stored.Name = ref
		stored.Provider = provider
		stored.Model = model
		stored.LocalOnly = preset.LocalOnly
		preset = stored
	}
	return preset, nil
}

// derivedLocalOnly answers "is this provider on the local machine" from the
// configured base URL, and whether it could be answered at all: a provider with
// no configured entry has no base URL to derive from.
func (r *StaticRouter) derivedLocalOnly(provider string) (local, known bool) {
	baseURL, ok := r.config.ProviderBaseURLs[provider]
	if !ok {
		return false, false
	}
	return IsLocalProvider(baseURL), true
}

func (r *StaticRouter) resolvePresetBinding(presetName string, role AgentRole, profileName string) (Route, error) {
	preset, ok := r.config.Presets[presetName]
	if !ok {
		provider, model, ok := strings.Cut(presetName, "/")
		if !ok {
			return Route{}, fmt.Errorf("%w: %s", ErrPresetNotFound, presetName)
		}
		// Synthesize a default preset only when the provider is actually
		// configured. A typo in a profile binding (e.g. "ollma/gpt-4o")
		// should error, not silently route to a non-existent provider.
		if _, known := r.config.ProviderBaseURLs[provider]; !known {
			return Route{}, fmt.Errorf("%w: %s", ErrPresetNotFound, presetName)
		}
		preset = defaultPreset(provider, model, r.presetProviderBaseURL(provider))
	}
	preset.Name = presetName
	if !preset.LocalOnly && !r.config.RemoteAllowed {
		return Route{}, fmt.Errorf("%w: preset %s", ErrRemoteProviderBlocked, presetName)
	}
	return r.finalizeVision(Route{
		Role:          role,
		Profile:       profileName,
		Preset:        preset,
		ContextBudget: r.config.ContextBudgets[role],
	}), nil
}

// ResolveExplicitModel resolves an explicit "provider/model" pair (e.g.
// "openai/gpt-4o-mini"). No pre-registration is required: the pair resolves
// through buildModelPreset, so a sparse override or a synthesized default
// applies exactly as it would for a configured slot. An unknown provider is
// still an error. The role's built-in default temperature applies when
// neither the override nor a legacy preset set one.
func (r *StaticRouter) ResolveExplicitModel(pair string, asRole AgentRole) (Route, error) {
	if _, _, ok := ParseModelRef(pair); !ok {
		return Route{}, fmt.Errorf("%w: invalid provider/model pair %q", ErrUnknownProvider, pair)
	}
	return r.resolveModelRef(pair, asRole)
}

// ResolveCustomAgent resolves a named custom agent. The agent's own Model
// (preferred) or legacy Preset decides the model; when neither is set it
// falls back through the role it was invoked as. The agent's overrides are
// attached as Route.CustomAgent so runner construction can apply them.
func (r *StaticRouter) ResolveCustomAgent(name string, asRole AgentRole) (Route, error) {
	agent, ok := r.config.CustomAgents[name]
	if !ok {
		return Route{}, fmt.Errorf("%w: custom agent %s", errCustomAgentNotFound, name)
	}
	agent.Name = name
	ref := agent.Model
	if ref == "" {
		ref = agent.Preset
	}
	if ref != "" {
		route, err := r.resolveModelRef(ref, asRole)
		if err != nil {
			return Route{}, err
		}
		return r.applyCustomAgent(route, agent), nil
	}
	// No model reference: fall back through the role's resolution, but attach
	// the agent.
	route, err := r.ResolveRole(asRole)
	if err != nil {
		return Route{}, err
	}
	return r.applyCustomAgent(route, agent), nil
}

// applyCustomAgent attaches the agent to the route and overlays its own
// context budget, temperature, and thinking effort. Thinking wins over a
// session-level effort because the agent is the more specific choice.
func (r *StaticRouter) applyCustomAgent(route Route, agent CustomAgent) Route {
	route.CustomAgent = &agent
	if agent.Context.MaxRepoContextTokens > 0 {
		route.ContextBudget = agent.Context
	}
	if agent.Temperature != nil {
		route.Preset.Temperature = agent.Temperature
	}
	if agent.Thinking != "" {
		route.Preset.Thinking = agent.Thinking
	}
	return route
}

func (r *StaticRouter) resolveAgentBinding(name string, role AgentRole, profileName string) (Route, error) {
	agent, ok := r.config.CustomAgents[name]
	if !ok {
		return Route{}, fmt.Errorf("%w: custom agent %s", errCustomAgentNotFound, name)
	}
	agent.Name = name
	ref := agent.Model
	if ref == "" {
		ref = agent.Preset
	}
	if ref == "" {
		// Fall back through ResolveRole (implementer→legacy), attach agent.
		route, err := r.ResolveRole(role)
		if err != nil {
			return Route{}, err
		}
		route.Profile = profileName
		return r.applyCustomAgent(route, agent), nil
	}
	route, err := r.resolveModelRef(ref, role)
	if err != nil {
		return Route{}, err
	}
	route.Profile = profileName
	// The role's default temperature only applies when neither the model nor
	// the agent chose one.
	return r.applyCustomAgent(route, agent), nil
}

func isNoConfiguredRoute(err error) bool {
	// ErrNoModelConfigured belongs here too: it is the first-run form of
	// ErrProfileNotFound, so ResolveEmbedding must keep degrading to
	// ErrEmbeddingNotConfigured rather than surfacing a chat-model error to
	// callers that only wanted to disable embedding features.
	return errors.Is(err, ErrProfileNotFound) ||
		errors.Is(err, ErrNoModelConfigured) ||
		errors.Is(err, errRoleNotConfigured)
}

// IsLocalProvider reports whether the provider URL targets the local
// machine. Used to bypass the remote_providers_allowed gate for
// localhost-only deployments (F-SEC-09) and by the TUI for local badges.
func IsLocalProvider(provider string) bool {
	u, err := url.Parse(provider)
	if err != nil {
		return false
	}
	host := u.Hostname()
	switch host {
	case "", "localhost", "127.0.0.1", "0.0.0.0", "::1":
		return true
	}
	return strings.HasPrefix(host, "::1%")
}

// CastEntry holds the result of resolving a single role via Cast.
type CastEntry struct {
	Role  AgentRole
	Route Route
	Err   error
}

// Cast resolves every role in the given list using the same resolution and
// fallback chain as ResolveRole. Unlike ResolveRole, Cast never short-circuits
// on errors — it resolves every requested role and returns all results. It is
// used only for pre-flight display (e.g. the startup banner).
func (r *StaticRouter) Cast(roles []AgentRole) []CastEntry {
	entries := make([]CastEntry, 0, len(roles))
	for _, role := range roles {
		route, err := r.ResolveRole(role)
		entries = append(entries, CastEntry{Role: role, Route: route, Err: err})
	}
	return entries
}

// WithRoleOverride returns a copy of the config with one role's binding in
// the default profile overridden to the given preset. The original config
// is not mutated.
func (c Config) WithRoleOverride(role AgentRole, preset string) Config {
	out := c
	out.Profiles = make(map[string]AgentProfile, len(c.Profiles))
	for name, profile := range c.Profiles {
		p := profile
		if name == c.DefaultProfile {
			p.Roles = make(map[AgentRole]RoleBinding, len(profile.Roles))
			for r, rb := range profile.Roles {
				p.Roles[r] = rb
			}
			p.Roles[role] = RoleBinding{Preset: preset}
		}
		out.Profiles[name] = p
	}
	return out
}

// WithRunRoleOverride returns a copy of the config in which role resolves to
// ref for one run — a swarm castlist confirmation or a pipeline dispatch.
//
// In direct-model mode the flat slots decide every role and the profile
// bindings are inert, so the override has to reach the resolver some other
// way: it is recorded in RunRoleOverrides, which resolveDirectRole reads
// before the slots. Landing it on the role's slot (RoleSlot) instead would
// collapse roles that share a slot — overriding the planner and the
// implementer both write the default slot, and whichever the caller's map
// iteration visited last would win, so the implementer could run on the
// planner's model. Pinning the role keeps per-role selection deterministic
// and leaves every other role on its slot.
//
// In profile mode the slot fields and the pin are both left alone: setting a
// slot would flip the router into direct-model mode and bypass the very
// profile chain the override binds into.
func (c Config) WithRunRoleOverride(role AgentRole, ref string) Config {
	out := c.WithRoleOverride(role, ref)
	if !out.directChatModel() {
		return out
	}
	pins := make(map[AgentRole]string, len(c.RunRoleOverrides)+1)
	for r, v := range c.RunRoleOverrides {
		pins[r] = v
	}
	pins[role] = ref
	out.RunRoleOverrides = pins
	return out
}

// TurnRoles lists the roles a session's own turns can resolve, one per task
// class (see roleForTaskClass): the roles a turn's class maps to, and so the
// ones a session started for some other role has to take that role's binding
// on.
func TurnRoles() []AgentRole {
	var out []AgentRole
	seen := map[AgentRole]bool{}
	for _, class := range []string{"question", "knowledge", "edit", "command", ""} {
		if r := roleForTaskClass(class); !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// WithSessionRole returns a copy of the config in which every role a session's
// own turns can resolve (TurnRoles) is bound to what role resolves to in the
// default profile, through the profile's inheritance chain. A role the profile
// does not bind at all changes nothing. The original config is not mutated.
//
// It rebinds profile roles only, so it has no effect on a direct-model config:
// resolveDirectRole never reads the profile, and a session started for a role
// therefore still resolves its turn roles through the flat slots. Giving role
// naming a direct-mode equivalent (point the turn roles at the named role's
// slot) is a routing decision left to M2, which moves session routing onto
// {model, thinking} — recording it here so the gap is not mistaken for a
// working feature. It is currently unreachable in the Factory, whose approved
// routes carry a profile or per-role overrides and so select profile mode.
func (c Config) WithSessionRole(role AgentRole) Config {
	profile, ok := c.Profiles[c.DefaultProfile]
	if !ok {
		return c
	}
	binding, _, ok := profile.EffectiveBinding(role)
	if !ok {
		return c
	}
	out := c
	out.Profiles = make(map[string]AgentProfile, len(c.Profiles))
	for name, p := range c.Profiles {
		if name == c.DefaultProfile {
			roles := make(map[AgentRole]RoleBinding, len(p.Roles))
			for r, rb := range p.Roles {
				roles[r] = rb
			}
			for _, r := range TurnRoles() {
				roles[r] = binding
			}
			p.Roles = roles
		}
		out.Profiles[name] = p
	}
	return out
}

var (
	// SwarmCastRoles lists the agent roles used by the swarm orchestrator.
	// Used by Cast for pre-flight display.
	SwarmCastRoles = []AgentRole{RolePlanner, RoleRepoScout, RoleImplementer, RoleTester, RoleReviewer}

	// SDDCastRoles lists the worker roles used by the SDD pipeline. The
	// orchestrator is intentionally excluded — it is dispatched by the
	// controller (Go state machine), not shown as a worker in the pre-flight
	// cast list.
	SDDCastRoles = []AgentRole{
		RoleSDDImplementer,
		RoleSDDReviewer,
		RoleSDDBranchReviewer,
	}
)
