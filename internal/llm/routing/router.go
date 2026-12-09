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

// ResolveRole resolves a route for an explicit agent role using the
// profile's inheritance chain: the role's own binding → the fast model (for
// roles in FastRoles) → the implementer preset. The swarm orchestrator uses
// this to give each role its own model preset (asymmetric local swarm,
// docs/07).
func (r *StaticRouter) ResolveRole(role AgentRole) (Route, error) {
	return r.resolveProfileRole(role)
}

// ResolveRoleIfBound resolves a role route only when the profile binds that
// exact role — bindings inherited from the implementer preset or the fast
// rung do NOT count. Callers use this for "pin only when explicitly bound"
// semantics (e.g. /review): ok=false means fall back to the caller's
// default model.
func (r *StaticRouter) ResolveRoleIfBound(role AgentRole) (Route, bool) {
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
// structural [indexing] embedding_preset (r.config.EmbeddingPreset), falling
// back to the active profile's legacy embedding role binding for configs
// built without the load-time migration. Unlike ResolveRole it has NO
// implementer fallback — a chat model cannot produce vectors. Returns
// ErrEmbeddingNotConfigured when neither source is set (or no profile
// exists), and ErrRemoteProviderBlocked when the resolved preset is remote
// under remote_providers_allowed = false.
func (r *StaticRouter) ResolveEmbedding() (Route, error) {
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
// "openai/gpt-4o-mini") against the configured presets. The preset map key
// must be exactly the pair string; there is no fuzzy scan. It returns a Route
// carrying that preset, so pricing, local-only gating, and context budgets
// resolve exactly as if the model were bound to a role.
func (r *StaticRouter) ResolveExplicitModel(pair string, asRole AgentRole) (Route, error) {
	provider, model, ok := strings.Cut(pair, "/")
	if !ok || provider == "" || model == "" {
		return Route{}, fmt.Errorf("%w: invalid provider/model pair %q", ErrUnknownProvider, pair)
	}
	preset, ok := r.config.Presets[pair]
	if !ok {
		if _, known := r.config.ProviderBaseURLs[provider]; !known {
			return Route{}, fmt.Errorf("%w: no preset configured for %q", ErrUnknownProvider, pair)
		}
		preset = defaultPreset(provider, model, r.presetProviderBaseURL(provider))
	}
	preset.Name = pair
	if !preset.LocalOnly && !r.config.RemoteAllowed {
		return Route{}, fmt.Errorf("%w: preset %s", ErrRemoteProviderBlocked, pair)
	}
	return r.finalizeVision(Route{
		Role:          asRole,
		Profile:       r.config.DefaultProfile,
		Preset:        preset,
		ContextBudget: r.config.ContextBudgets[asRole],
	}), nil
}

// ResolveCustomAgent resolves a named custom agent. If the agent's own
// Preset is empty, it falls back through the role it was invoked as
// (ResolveRole's implementer→legacy chain). The agent's overrides are
// attached as Route.CustomAgent so runner construction can apply them.
func (r *StaticRouter) ResolveCustomAgent(name string, asRole AgentRole) (Route, error) {
	agent, ok := r.config.CustomAgents[name]
	if !ok {
		return Route{}, fmt.Errorf("%w: custom agent %s", errCustomAgentNotFound, name)
	}
	agent.Name = name
	if agent.Preset != "" {
		profileName := r.config.DefaultProfile
		route, err := r.resolvePresetBinding(agent.Preset, asRole, profileName)
		if err != nil {
			return Route{}, err
		}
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
		return route, nil
	}
	// No preset: fall back through the role's resolution, but attach the agent.
	route, err := r.ResolveRole(asRole)
	if err != nil {
		return Route{}, err
	}
	route.CustomAgent = &agent
	if agent.Temperature != nil {
		route.Preset.Temperature = agent.Temperature
	}
	if agent.Thinking != "" {
		route.Preset.Thinking = agent.Thinking
	}
	return route, nil
}

func (r *StaticRouter) resolveAgentBinding(name string, role AgentRole, profileName string) (Route, error) {
	agent, ok := r.config.CustomAgents[name]
	if !ok {
		return Route{}, fmt.Errorf("%w: custom agent %s", errCustomAgentNotFound, name)
	}
	agent.Name = name
	if agent.Preset == "" {
		// Fall back through ResolveRole (implementer→legacy), attach agent.
		route, err := r.ResolveRole(role)
		if err != nil {
			return Route{}, err
		}
		route.CustomAgent = &agent
		route.Profile = profileName
		if agent.Context.MaxRepoContextTokens > 0 {
			route.ContextBudget = agent.Context
		}
		if agent.Temperature != nil {
			route.Preset.Temperature = agent.Temperature
		}
		if agent.Thinking != "" {
			route.Preset.Thinking = agent.Thinking
		}
		return route, nil
	}
	preset, ok := r.config.Presets[agent.Preset]
	if !ok {
		return Route{}, fmt.Errorf("%w: custom agent %s preset %s", ErrPresetNotFound, name, agent.Preset)
	}
	if !preset.LocalOnly && !r.config.RemoteAllowed {
		return Route{}, fmt.Errorf("%w: custom agent %s", ErrRemoteProviderBlocked, name)
	}
	route := Route{
		Role:          role,
		Profile:       profileName,
		Preset:        preset,
		ContextBudget: r.config.ContextBudgets[role],
		CustomAgent:   &agent,
	}
	if agent.Context.MaxRepoContextTokens > 0 {
		route.ContextBudget = agent.Context
	}
	if agent.Temperature != nil {
		route.Preset.Temperature = agent.Temperature
	}
	if agent.Thinking != "" {
		route.Preset.Thinking = agent.Thinking
	}
	route = r.finalizeVision(route)
	return route, nil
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
