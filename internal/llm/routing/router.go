package routing

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var (
	// ErrNoModelConfigured is returned when the config names no model at all
	// — the genuine first-run state, before /connect has been used. Callers
	// can match on it to offer onboarding.
	ErrNoModelConfigured     = errors.New("no model configured — run /connect to add one")
	ErrRemoteProviderBlocked = errors.New("routing: remote provider blocked")
	// ErrUnknownProvider is returned when a model reference names a provider
	// that is not configured.
	ErrUnknownProvider = errors.New("routing: unknown provider")

	errCustomAgentNotFound = errors.New("routing: custom agent not found")

	// ErrEmbeddingNotConfigured is returned by ResolveEmbedding when no
	// embedding model is configured. Callers use it to gracefully disable
	// embedding-dependent features rather than fail.
	ErrEmbeddingNotConfigured = errors.New("routing: embedding model not configured")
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
// First match wins: an explicit spec, a learned rejection, a probe, a
// text-only name heuristic, else attempt. Attempt is the default because a
// loud rejection is recoverable (the runner retries without images) while a
// wrong "off" blocks the feature at first use.
func resolveVision(spec ModelSpec, probeVision *bool, rejected bool) (vision, forced bool) {
	switch spec.Vision {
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
	if textOnlyModelName(spec.Model) {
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
// The role's slot decides the model: fast roles take [models] fast, reviewer
// roles take [models] reviewer, the coordinator role takes [models] marshal,
// a thread takes [models] thread, everything else takes [models] default. A
// thread falls back to the marshal slot, and every other dedicated slot falls
// back to the default one, when its own is empty. A per-run pin (a swarm
// castlist confirmation or a pipeline dispatch) outranks the slot.
func (r *StaticRouter) ResolveRole(role AgentRole) (Route, error) {
	if role == RoleEmbedding {
		// Embedding has its own slot and no chat fallback.
		return r.ResolveEmbedding()
	}
	// A per-run pin names this role directly and outranks the slot: it is the
	// only way to give two roles that share a slot different models for one
	// run.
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
		case SlotMarshal:
			ref = r.config.MarshalModel
			if ref == "" {
				ref = r.config.DefaultModel
			}
		case SlotThread:
			ref = r.config.ThreadModel
			if ref == "" {
				ref = r.config.MarshalModel
			}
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
	return r.resolveModelRef(ref, role)
}

// resolveModelRef builds the Route for one canonical "<provider>/<model>"
// reference: it synthesizes the model's spec (applying any sparse override),
// enforces the remote-provider privacy gate, applies the role's built-in
// default temperature when nothing else set one, attaches the role's context
// budget, and resolves vision.
func (r *StaticRouter) resolveModelRef(ref string, role AgentRole) (Route, error) {
	spec, err := r.buildModelSpec(ref)
	if err != nil {
		return Route{}, err
	}
	if !spec.LocalOnly && !r.config.RemoteAllowed {
		return Route{}, fmt.Errorf("%w: model %s", ErrRemoteProviderBlocked, ref)
	}
	// The session's initial thinking effort outranks the per-model override.
	// It is applied here, before applyCustomAgent, so a custom agent that sets
	// its own thinking still wins; every entry point that resolves one model
	// reference (a slot, an explicit pair, a custom agent) therefore agrees.
	if r.config.SessionThinking != "" {
		spec.Thinking = r.config.SessionThinking
	}
	if spec.Temperature == nil {
		spec.Temperature = RoleDefaultTemperature(role)
	}
	return r.finalizeVision(Route{
		Role:          role,
		Preset:        spec,
		ContextBudget: r.config.ContextBudgets[role],
	}), nil
}

// ResolveRoleIfBound resolves a role route only when that role's own slot is
// explicitly configured — a fast or reviewer role whose slot is empty and
// would only inherit the default model does NOT count. Callers use this for
// "pin only when explicitly bound" semantics (e.g. /review): ok=false means
// fall back to the caller's active model.
func (r *StaticRouter) ResolveRoleIfBound(role AgentRole) (Route, bool) {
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
		(role == RoleCoordinator && r.config.MarshalModel != "") ||
		(role == RoleThread && (r.config.ThreadModel != "" || r.config.MarshalModel != "")) ||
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

// ResolveEmbedding resolves the embedding provider+model from the structural
// [indexing] embedding_model slot. Unlike ResolveRole it has NO chat fallback
// — a chat model cannot produce vectors. Returns ErrEmbeddingNotConfigured
// when the slot is empty, and ErrRemoteProviderBlocked when the resolved model
// is remote under remote_providers_allowed = false.
func (r *StaticRouter) ResolveEmbedding() (Route, error) {
	if r.config.EmbeddingModel == "" {
		return Route{}, ErrEmbeddingNotConfigured
	}
	return r.resolveModelRef(r.config.EmbeddingModel, RoleEmbedding)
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

// IsCanonicalPresetName reports whether name is exactly "<provider>/<model>".
// The load-time TOML migration uses it to decide whether a legacy
// [models.presets] key needs rekeying to its canonical form.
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

// defaultSpec synthesizes a ModelSpec for providerName/modelID from the
// provider base URL and Marshal's default limits. It is what a model
// reference resolves to when no [models.overrides] entry refines it.
func defaultSpec(providerName, modelID, baseURL string) ModelSpec {
	local := IsLocalProvider(baseURL)
	ctx, out := DefaultModelLimits(local)
	return ModelSpec{
		Provider:        providerName,
		Model:           modelID,
		ContextWindow:   ctx,
		MaxOutputTokens: out,
		LocalOnly:       local,
	}
}

// buildModelSpec resolves one canonical "<provider>/<model>" reference into a
// ModelSpec without requiring it to be pre-registered.
//
// The result starts as the synthesized default — locality from the provider's
// BaseURL, limits from DefaultModelLimits — and is refined by a sparse
// [models.overrides] entry when there is one. An override entry is
// authoritative: a field it leaves unset means "automatic", so resolution
// falls back to the synthesized default. That is what makes resetting one
// field in the override editor (or deleting the whole entry) take effect.
//
// LocalOnly is derived from the provider's BaseURL, never trusted from the
// file: a stale local_only = true must not widen the remote privacy gate.
func (r *StaticRouter) buildModelSpec(ref string) (ModelSpec, error) {
	provider, model, ok := ParseModelRef(ref)
	if !ok {
		return ModelSpec{}, fmt.Errorf("%w: invalid model reference %q", ErrUnknownProvider, ref)
	}
	baseURL, known := r.config.ProviderBaseURLs[provider]
	if !known {
		return ModelSpec{}, fmt.Errorf("%w: %q", ErrUnknownProvider, ref)
	}
	spec := defaultSpec(provider, model, baseURL)
	if override, hasOverride := r.config.Overrides[ref]; hasOverride {
		return override.Apply(spec), nil
	}
	return spec, nil
}

// ResolveExplicitModel resolves an explicit "provider/model" pair (e.g.
// "openai/gpt-4o-mini"). No pre-registration is required: the pair resolves
// through buildModelSpec, so a sparse override or a synthesized default
// applies exactly as it would for a configured slot. An unknown provider is
// still an error. The role's built-in default temperature applies when the
// override set none.
func (r *StaticRouter) ResolveExplicitModel(pair string, asRole AgentRole) (Route, error) {
	if _, _, ok := ParseModelRef(pair); !ok {
		return Route{}, fmt.Errorf("%w: invalid provider/model pair %q", ErrUnknownProvider, pair)
	}
	return r.resolveModelRef(pair, asRole)
}

// ResolveCustomAgent resolves a named custom agent. The agent's Model decides
// the model; when it is empty the agent falls back through the role it was
// invoked as. The agent's overrides are attached as Route.CustomAgent so
// runner construction can apply them.
func (r *StaticRouter) ResolveCustomAgent(name string, asRole AgentRole) (Route, error) {
	agent, ok := r.config.CustomAgents[name]
	if !ok {
		return Route{}, fmt.Errorf("%w: custom agent %s", errCustomAgentNotFound, name)
	}
	agent.Name = name
	if agent.Model != "" {
		route, err := r.resolveModelRef(agent.Model, asRole)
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

// Cast resolves every role in the given list using the same resolution as
// ResolveRole. Unlike ResolveRole, Cast never short-circuits on errors — it
// resolves every requested role and returns all results. It is used only for
// pre-flight display (e.g. the startup banner).
func (r *StaticRouter) Cast(roles []AgentRole) []CastEntry {
	entries := make([]CastEntry, 0, len(roles))
	for _, role := range roles {
		route, err := r.ResolveRole(role)
		entries = append(entries, CastEntry{Role: role, Route: route, Err: err})
	}
	return entries
}

// WithRunRoleOverride returns a copy of the config in which role resolves to
// ref for one run — a swarm castlist confirmation or a pipeline dispatch.
//
// The override is recorded in RunRoleOverrides, which ResolveRole reads before
// the slots. Landing it on the role's slot (RoleSlot) instead would collapse
// roles that share a slot — overriding the planner and the implementer both
// write the default slot, and whichever the caller's map iteration visited
// last would win, so the implementer could run on the planner's model. Pinning
// the role keeps per-role selection deterministic and leaves every other role
// on its slot.
func (c Config) WithRunRoleOverride(role AgentRole, ref string) Config {
	pins := make(map[AgentRole]string, len(c.RunRoleOverrides)+1)
	for r, v := range c.RunRoleOverrides {
		pins[r] = v
	}
	pins[role] = ref
	out := c
	out.RunRoleOverrides = pins
	return out
}

// TurnRoles lists the roles a session's own turns can resolve, one per task
// class (see roleForTaskClass): the roles a turn's class maps to, and so the
// ones a session started for some other role has to take that role's route on.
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
