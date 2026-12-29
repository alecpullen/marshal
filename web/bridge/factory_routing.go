package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryRouteSelection reports which of the two routes a retry command
// replaces. The routes are independent: one may change without the other.
//
// A route that is not named is inherited from the latest approval, byte for
// byte. A route that is named replaces the previous route wholesale, so any
// per-role override the previous routing object carried is dropped with it:
// the operator re-stated the route.
type factoryRouteSelection struct {
	implementer         json.RawMessage
	reviewer            json.RawMessage
	followUpReviewer    json.RawMessage
	hasImplementer      bool
	hasReviewer         bool
	hasFollowUpReviewer bool
	// ImplementerDefault and ReviewerDefault give the role back to the default;
	// they carry no routes, which the default resolution fills.
	implementerDefault bool
	reviewerDefault    bool
}

// directRouteSpec is the canonical routing JSON object: the model one pass
// runs on, the thinking level it starts at, and — for a factory worker's own
// route — the role whose binding the session's turns run on. It is the only
// shape the bridge writes; the preset-era {"profile": ...} object is read for
// compatibility and never produced.
type directRouteSpec struct {
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
	Role     string `json:"role,omitempty"`
}

// factoryRouteRead is what the route rules decode from a stored route: the
// direct pair, plus the preset-era profile a record written before direct
// models still names.
type factoryRouteRead struct {
	Model    string `json:"model"`
	Thinking string `json:"thinking"`
	// Deprecated: profile is the preset-era route, read only.
	Profile string `json:"profile"`
	// Deprecated: Overrides is the preset era's per-role model selection, keyed
	// by worker role, read only. A route written before direct models named a
	// profile and, beside it, the model each role ran on. Nothing writes it
	// back; factoryEffectiveRoute reads it so an older item's routes can be
	// answered in the shape the tools take now.
	Overrides map[string]string `json:"overrides"`
}

// parseBridgeModelRef splits a canonical "<provider>/<model>" reference on the
// first slash only, so model IDs that themselves contain a slash
// (moonshotai/kimi-k2-instruct) or a colon (qwen3:8b) survive intact. It is
// the bridge's own copy of routing.ParseModelRef: web/ is standard library
// only, so the rule is restated rather than imported.
//
// ok is false when either half is empty or the provider half contains
// whitespace: "ollama/" and "bad provider/model" are typos, not references.
func parseBridgeModelRef(ref string) (provider, model string, ok bool) {
	provider, model, found := strings.Cut(ref, "/")
	if !found || provider == "" || model == "" {
		return "", "", false
	}
	if strings.ContainsAny(provider, " \t\r\n\v\f") || strings.ContainsAny(model, " \t\r\n\v\f") {
		return "", "", false
	}
	return provider, model, true
}

// factoryModelRouting marshals the canonical routing object for a model and
// the thinking level it starts at. An empty thinking level states none, so
// the object carries the model alone rather than an empty string the engine
// would have to read as "no level".
func factoryModelRouting(model, thinking string) json.RawMessage {
	spec := directRouteSpec{Model: model, Thinking: strings.TrimSpace(thinking)}
	raw, err := json.Marshal(spec)
	if err != nil {
		// Two strings always marshal; keeping the route unset is the only
		// safe answer if that ever changed.
		return nil
	}
	return raw
}

// factoryProfileRouting marshals the preset-era route for a profile. It is
// read compatibility only: a project settings record or journal entry written
// before direct models names a profile, and the route rules resolve it to the
// configuration's default model.
func factoryProfileRouting(profile string) json.RawMessage {
	raw, err := json.Marshal(struct {
		Profile string `json:"profile"`
	}{Profile: profile})
	if err != nil {
		return nil
	}
	return raw
}

// factoryThinkingValid reports whether a thinking level names a single token.
// An empty level means "the model's own default" and is always valid; a value
// with whitespace in it names no level the engine offers.
func factoryThinkingValid(thinking string) bool {
	return thinking == "" || !strings.ContainsAny(thinking, " \t\r\n\v\f")
}

// factoryRouteLabel names a route for a person: "<provider>/<model>", with the
// thinking level in parentheses when the route names one. A record written
// before direct models names a preset profile instead and is labelled by it; a
// route that names nothing reads "-".
func factoryRouteLabel(route json.RawMessage) string {
	if agent, ok := factoryAgentRouteOf(route); ok {
		return agent.label()
	}
	var read factoryRouteRead
	if json.Unmarshal(route, &read) != nil {
		return "-"
	}
	switch {
	case read.Model != "" && read.Thinking != "":
		return read.Model + " (thinking: " + read.Thinking + ")"
	case read.Model != "":
		return read.Model
	case read.Profile != "":
		return read.Profile
	default:
		return "-"
	}
}

// factoryUnsetRoute returns nil for a route that is absent or JSON null, and
// the route unchanged otherwise.
//
// A route a request writes as null states no route at all. Reading it as an
// explicit value would make an older client's inherited route fail the
// explicit-routing rule, so resolution treats it exactly as an omitted field
// and the project's defaults apply. Only resolution reads it this way: a retry
// command that means "inherit" must omit the field, which
// factoryRouteSelectionOf still refuses to read from null.
func factoryUnsetRoute(route json.RawMessage) json.RawMessage {
	if bytes.Equal(bytes.TrimSpace(route), []byte("null")) {
		return nil
	}
	return route
}

// factoryWorkerRoute is the routing a worker's session is started or restored
// with: the role's approved route, in the canonical shape the wire reads, with
// the worker's role named.
//
// A session's turns resolve a role of the engine's choosing, by task class: an
// editing turn the implementer, a question turn (every turn of a read-only
// reviewer) the repo scout. A profile that binds those roles itself, as the
// implicit default profile does for every role, leaves the approved route's
// binding for the worker's own role unused, whichever other roles the route
// overrides. Naming the role asks the engine to run the session's turns on
// that role's binding, which is the one the route was approved for and
// validated against (factoryValidateRoutes).
//
// A route written before direct models names a preset profile and, beside it,
// overrides: the model each role ran on. The engine's routing param decodes
// the canonical triple alone, so a preset-era route is resolved here and its
// dead keys dropped. The worker's role runs on overrides[role] when that is a
// canonical "<provider>/<model>" reference; when it names nothing usable the
// route states no model, which leaves the session on models.default — the very
// model factoryValidateRoutes checked the route against for that case.
//
// A route that is not an object, or absent, or a role the factory does not
// own, is returned as it is: nothing was approved to name a role in.
//
// A route that names an external agent answers nil: its result is Marshal's
// own model selection, and an external agent's session runs on the agent with
// no routing of Marshal's. That is what keeps a restored worker's session/load
// free of an agent route.
func factoryWorkerRoute(route json.RawMessage, role string) json.RawMessage {
	route = factoryUnsetRoute(route)
	if len(route) == 0 || (role != "implementer" && role != "reviewer") {
		return route
	}
	if _, ok := factoryAgentRouteOf(route); ok {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(route, &fields) != nil || fields == nil {
		return route
	}
	var read factoryRouteRead
	if json.Unmarshal(route, &read) != nil {
		return route
	}
	if strings.TrimSpace(read.Model) == "" && strings.TrimSpace(read.Profile) != "" {
		return factoryPresetWorkerRoute(read, role)
	}
	named, err := json.Marshal(role)
	if err != nil {
		return route
	}
	fields["role"] = named
	out, err := json.Marshal(fields)
	if err != nil {
		return route
	}
	return out
}

// factoryPresetWorkerRoute resolves a preset-era route, which names a profile
// and the model each role ran on, to the canonical shape for one worker role.
//
// overrides[role] is the whole answer: it is the model the route rules accept
// for this worker's route, and one that is not a canonical reference is a
// typo rather than a model, so it is never sent. A role the overrides do not
// name sends the role alone, leaving the session on models.default exactly as
// the profile-era route did. The preset-era keys are dropped either way:
// nothing downstream reads them, and passing them on is what let the engine's
// silent drop of them go unnoticed.
func factoryPresetWorkerRoute(read factoryRouteRead, role string) json.RawMessage {
	ref := strings.TrimSpace(read.Overrides[role])
	if _, _, ok := parseBridgeModelRef(ref); !ok {
		return factoryWorkerRouteObject("", "", role)
	}
	return factoryWorkerRouteObject(ref, read.Thinking, role)
}

// factoryWorkerRouteObject marshals a worker's canonical route: the direct
// pair factoryModelRouting writes, with the worker's role named beside it. An
// empty model or thinking level states none, so the object carries only what
// the worker's session is to run on.
func factoryWorkerRouteObject(model, thinking, role string) json.RawMessage {
	spec := directRouteSpec{Model: model, Thinking: strings.TrimSpace(thinking), Role: role}
	raw, err := json.Marshal(spec)
	if err != nil {
		// Three strings always marshal; naming the role alone is the only
		// safe answer if that ever changed.
		return factoryRoleRouting(role)
	}
	return raw
}

// factoryRoleRouting marshals a route that names its role and no model.
func factoryRoleRouting(role string) json.RawMessage {
	raw, err := json.Marshal(directRouteSpec{Role: role})
	if err != nil {
		return nil
	}
	return raw
}

// factoryApprovedRoute is the route an approval froze for one worker role.
func factoryApprovedRoute(conf FactoryConfig, role string) json.RawMessage {
	if role == "reviewer" {
		return conf.ReviewerRouting
	}
	return conf.ImplementerRouting
}

// factoryReviewerRouteFor returns the reviewer routing for a review under
// approvalRev (before round beforeRound, or across all completed rounds of
// approvalRev when beforeRound <= 0). The first complete review of an approval
// revision uses conf.ReviewerRouting; once a completed review already exists
// under that approval revision, any subsequent review under the same approval
// revision uses conf.FollowUpReviewerRouting when non-empty, falling back to
// conf.ReviewerRouting otherwise.
func factoryReviewerRouteFor(item FactoryItem, approvalRev uint64, beforeRound int, conf FactoryConfig) json.RawMessage {
	followUp := factoryUnsetRoute(conf.FollowUpReviewerRouting)
	if len(followUp) > 0 {
		if _, hasPrior := factoryRepairEvidenceOf(item, FactoryEffect{
			ApprovalRevision: approvalRev,
			Round:            beforeRound,
		}); hasPrior {
			return followUp
		}
	}
	return conf.ReviewerRouting
}

// factoryReportRoute is the routing a worker's report is structured on (V7):
// the first of the implementer's (a selected pool's routes, then a pinned
// implementer route), the reviewer's and the follow-up reviewer's routes that
// names a Marshal model, with that worker's role named. It is nil when none
// does, which leaves the host's own slots to answer.
func factoryReportRoute(conf FactoryConfig) json.RawMessage {
	return factoryReportRouteWithPool(conf, nil)
}

// factoryReportRouteWithPool is factoryReportRoute for an approval whose
// implementer pool froze its routes: the pool stands for the implementer's
// route, so the report routes' first entry is what structures the report. It
// answers the same first entry factoryReportRoutes builds, so approval-time
// validation and the report cannot disagree. A configuration that selected a
// pool carries no pinned implementer route.
func factoryReportRouteWithPool(conf FactoryConfig, poolRoutes []FactoryProviderPoolRoute) json.RawMessage {
	routes := factoryReportRoutes(FactoryApproval{Config: conf, ImplementerPoolRoutes: poolRoutes})
	if len(routes) == 0 {
		return nil
	}
	return routes[0]
}

// factoryModelConfig is the slice of config/get the route rules read: the
// configured providers and their credentials, the flat direct-model slots, and
// the model list each provider was discovered to offer with its thinking
// levels.
type factoryModelConfig struct {
	Providers map[string]struct {
		HasKey    bool   `json:"hasKey"`
		Type      string `json:"type"`
		APIKeyEnv string `json:"apiKeyEnv"`
		BaseURL   string `json:"baseUrl"`
	} `json:"providers"`
	Models struct {
		Default  string `json:"default"`
		Fast     string `json:"fast"`
		Reviewer string `json:"reviewer"`
		Marshal  string `json:"marshal"`
	} `json:"models"`
	Discovered map[string][]struct {
		ID             string   `json:"id"`
		ThinkingLevels []string `json:"thinkingLevels"`
	} `json:"discovered"`
}

// factoryDiscoveredThinkingLevels returns the thinking levels discovery
// advertised for one provider's model, and whether the model was discovered at
// all. A model nothing is known about is unconstrained: the operator may name
// a level the cache never learned.
func (m factoryModelConfig) factoryDiscoveredThinkingLevels(provider, model string) ([]string, bool) {
	for _, d := range m.Discovered[provider] {
		if d.ID == model {
			return d.ThinkingLevels, true
		}
	}
	return nil, false
}

// factoryValidateRoutes applies the route rules to both routes of a
// configuration: an explicit {model, thinking} pair, a canonical
// "<provider>/<model>" reference, a configured provider, its credential, and a
// thinking level the provider offers when discovery advertised one.
//
// A route written before direct models names a preset profile instead of a
// model. That is read compatibility, not a second route form: it resolves to
// the configuration's default model, which is the model the profile's preset
// would have run, and it is refused when the configuration names no default.
//
// A configuration that selects an implementer pool instead of a pinned
// implementer route is validated the other way round: the pool must exist on
// the host, its routes are validated through the same rules, and selecting both
// a pool and a pinned implementer route is refused as ambiguous. Reviewers keep
// their pinned routes either way.
//
// The preflight and the route-only retry both call this, so "the same rules
// apply" is a structural property rather than a convention. Every message
// names the role whose route was at fault, because the helper checks both
// routes of a configuration.
func (a *factoryAPI) factoryValidateRoutes(ctx context.Context, c FactoryConfig) error {
	modelConfig, err := a.factoryModelConfigFor(ctx)
	if err != nil {
		return err
	}
	pool := strings.TrimSpace(c.ImplementerPool)
	var poolRoutes []FactoryProviderPoolRoute
	if pool != "" {
		if len(factoryUnsetRoute(c.ImplementerRouting)) != 0 {
			return factoryConfigRefusal("config.implementerPool", "select either implementerPool or an implementer routing, not both", nil)
		}
		resolved, err := a.factoryResolvePoolRoutes(ctx, modelConfig, c, pool, "config.implementerPool", "implementer")
		if err != nil {
			return err
		}
		poolRoutes = resolved
	}
	if reviewerPool := strings.TrimSpace(c.ReviewerPool); reviewerPool != "" {
		for _, route := range []json.RawMessage{c.ReviewerRouting, factoryUnsetRoute(c.FollowUpReviewerRouting)} {
			if _, isAgent := factoryAgentRouteOf(route); isAgent {
				return factoryConfigRefusal("config.reviewerPool", "an external agent reviews on its own; remove the reviewer pool", nil)
			}
		}
		if _, err := a.factoryResolvePoolRoutes(ctx, modelConfig, c, reviewerPool, "config.reviewerPool", "reviewer"); err != nil {
			return err
		}
	}
	if c.Escalation != nil {
		if _, isAgent := factoryAgentRouteOf(factoryUnsetRoute(c.Escalation.ImplementerFallback)); isAgent {
			// An escalation fallback is a project-wide default: an external
			// agent is chosen on the work item.
			return factoryConfigRefusal("config.escalation", "must name a model; an external agent is chosen on the work item", nil)
		}
	}
	for _, spec := range []struct {
		role     string
		field    string
		route    json.RawMessage
		optional bool
	}{
		{"implementer", "config.implementerRouting", c.ImplementerRouting, false},
		{"reviewer", "config.reviewerRouting", c.ReviewerRouting, false},
		{"follow-up reviewer", "config.followUpReviewerRouting", factoryUnsetRoute(c.FollowUpReviewerRouting), true},
	} {
		role := spec.role
		field := spec.field
		route := spec.route
		if role == "implementer" && pool != "" {
			// The pool stands for the implementer's route; there is no pinned
			// route to check, and a pinned one was refused above.
			continue
		}
		if spec.optional && len(route) == 0 {
			continue
		}
		if _, isAgent := factoryAgentRouteOf(route); isAgent {
			if err := a.factoryValidateAgentRoute(ctx, role, field, route, c); err != nil {
				return err
			}
			continue
		}
		var read factoryRouteRead
		if len(route) == 0 || json.Unmarshal(route, &read) != nil {
			return factoryConfigRefusal(field, "explicit "+role+" model required", nil)
		}
		model := strings.TrimSpace(read.Model)
		if model == "" {
			if read.Profile == "" {
				return factoryConfigRefusal(field, "explicit "+role+" model required", nil)
			}
			// The preset-era route: the profile's model is the configuration's
			// default, which is what the profile's preset resolves to.
			model = modelConfig.Models.Default
			if model == "" {
				return factoryConfigRefusal(field, "explicit "+role+" model required", nil)
			}
		}
		if err := factoryValidateRouteModel(modelConfig, field, role, model, strings.TrimSpace(read.Thinking), false); err != nil {
			return err
		}
	}
	// V7: when no route of the item names a Marshal model to structure the
	// reports on — a selected pool's routes count as the implementer's — the
	// host's default model is what answers.
	if len(factoryReportRouteWithPool(c, poolRoutes)) == 0 && strings.TrimSpace(modelConfig.Models.Default) == "" {
		return factoryConfigRefusal("config.reviewerRouting", "a Marshal model is needed to structure the reports; set a default model", nil)
	}
	return nil
}

// factoryValidateRoute applies the route rules to one role's route, naming the
// role and the field at fault in every refusal. optional makes an empty route
// acceptable: the role states no route of its own and inherits.
//
// It reads the same model catalog factoryValidateRoutes does and checks the
// model through factoryValidateRouteModel, so the configuration rules and the
// bulk route change cannot disagree about what a route may name.
func (a *factoryAPI) factoryValidateRoute(ctx context.Context, role, field string, route json.RawMessage, optional bool) error {
	if optional && len(route) == 0 {
		return nil
	}
	modelConfig, err := a.factoryModelConfigFor(ctx)
	if err != nil {
		return err
	}
	var read factoryRouteRead
	if len(route) == 0 || json.Unmarshal(route, &read) != nil {
		return factoryConfigRefusal(field, "explicit "+role+" model required", nil)
	}
	model := strings.TrimSpace(read.Model)
	if model == "" {
		if read.Profile == "" {
			return factoryConfigRefusal(field, "explicit "+role+" model required", nil)
		}
		// The preset-era route: the profile's model is the configuration's
		// default, which is what the profile's preset resolves to.
		model = modelConfig.Models.Default
		if model == "" {
			return factoryConfigRefusal(field, "explicit "+role+" model required", nil)
		}
	}
	return factoryValidateRouteModel(modelConfig, field, role, model, strings.TrimSpace(read.Thinking), false)
}

// factoryValidateRouteSelection validates only the routes a request names, and
// names them by the fields the request carried them in.
//
// A route no request field names is not validated: it is not changing, and a
// route the approval already holds is the retry path's to check.
func (a *factoryAPI) factoryValidateRouteSelection(ctx context.Context, sel factoryRouteSelection) error {
	for _, spec := range []struct {
		role  string
		field string
		route json.RawMessage
		named bool
	}{
		{"implementer", "routes.implementer", sel.implementer, sel.hasImplementer},
		{"reviewer", "routes.reviewer", sel.reviewer, sel.hasReviewer},
		{"follow-up reviewer", "routes.followUpReviewer", sel.followUpReviewer, sel.hasFollowUpReviewer},
	} {
		if !spec.named {
			continue
		}
		if _, isAgent := factoryAgentRouteOf(spec.route); isAgent {
			// The bulk change re-points every item in flight at one route; an
			// external agent is a per-item choice, with its own project and
			// permission to check.
			return factoryConfigRefusal(spec.field, "an external agent is set on named items with set_route, not on every item in flight", nil)
		}
		if err := a.factoryValidateRoute(ctx, spec.role, spec.field, spec.route, false); err != nil {
			return err
		}
	}
	return nil
}

// factoryModelConfigFor reads the model catalog the route rules validate
// against: the configured providers and their credentials, the flat model slots
// and the discovered model list.
func (a *factoryAPI) factoryModelConfigFor(ctx context.Context) (factoryModelConfig, error) {
	if a == nil || a.fleet == nil {
		return factoryModelConfig{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	raw, err := a.fleet.controlCall(ctx, "config/get", nil, false)
	if err != nil {
		return factoryModelConfig{}, fmt.Errorf("%w: model configuration unavailable", ErrFactoryUnavailable)
	}
	var modelConfig factoryModelConfig
	if json.Unmarshal(raw, &modelConfig) != nil {
		return factoryModelConfig{}, fmt.Errorf("%w: invalid model configuration", ErrFactoryUnavailable)
	}
	return modelConfig, nil
}

// factoryValidateRouteModel applies the route rules to one model reference and
// the thinking level it starts at: a canonical "<provider>/<model>" reference, a
// configured provider, the provider's credential when it needs one, the engine
// support when engine is set (a pool route may only name a provider engine the
// factory's implementer can run a turn through), and a thinking level discovery
// offered when it advertised any.
//
// field names the configuration member the route came from and role names whose
// route it is, so the refusal points at what the person has to change.
func factoryValidateRouteModel(modelConfig factoryModelConfig, field, role, model, thinking string, engine bool) error {
	provider, modelID, ok := parseBridgeModelRef(model)
	if !ok {
		return factoryConfigRefusal(field, "invalid "+role+" model", nil)
	}
	p, ok := modelConfig.Providers[provider]
	if !ok || p.Type == "" {
		return factoryConfigRefusal(field, role+" provider unavailable", nil)
	}
	if engine && !factoryPoolProviderEngineSupported(p.Type) {
		return factoryConfigRefusal(field, role+" provider engine unsupported", nil)
	}
	if p.Type != "openai_codex" && (p.Type == "anthropic" || p.APIKeyEnv != "") && !p.HasKey {
		return factoryConfigRefusal(field, role+" provider credential unavailable", nil)
	}
	if !factoryThinkingValid(thinking) {
		return factoryConfigRefusal(field, "invalid "+role+" thinking level", nil)
	}
	if thinking == "" {
		return nil
	}
	// A model discovery knows the controls of constrains its levels: an
	// offered level is the only one the provider will start a turn at.
	if levels, known := modelConfig.factoryDiscoveredThinkingLevels(provider, modelID); known && len(levels) > 0 {
		offered := false
		for _, level := range levels {
			offered = offered || level == thinking
		}
		if !offered {
			return factoryConfigRefusal(field, "invalid "+role+" thinking level", nil)
		}
	}
	return nil
}

// factoryResolvePoolRoutes returns the ordered routes a named host pool stands
// for, validated through the model catalog: the pool must exist on the host, it
// must have routes, and every route is checked by the same rules a pinned route
// is, engine support included. A pool the host does not define, or one whose
// routes the catalog refuses, is the configuration's refusal, never a silent
// skip.
//
// An external agent route (factory provider lists, L2 and L3) is left out of a
// reviewer's pool, and an implementer's is checked as a pinned agent route is.
// One that fails its check is left out and the others stand; a pool left with
// nothing answers the last such refusal.
func (a *factoryAPI) factoryResolvePoolRoutes(ctx context.Context, modelConfig factoryModelConfig, conf FactoryConfig, name, field, role string) ([]FactoryProviderPoolRoute, error) {
	if a == nil || a.store == nil {
		return nil, fmt.Errorf("%w: host provider pools unavailable", ErrFactoryUnavailable)
	}
	settings, _, err := a.store.HostSettings()
	if err != nil {
		return nil, fmt.Errorf("%w: host provider pools unavailable", ErrFactoryUnavailable)
	}
	routes, ok := factoryPoolByName(settings, name)
	if !ok {
		return nil, factoryConfigRefusal(field, "unknown "+role+" pool", nil)
	}
	if len(routes) == 0 {
		return nil, factoryConfigRefusal(field, role+" pool has no routes", nil)
	}
	if role == "reviewer" {
		// A model that must not review is left out of the reviewer's pool
		// (priority routing R10): the local model is never drawn for a review.
		// An agent is left out too (provider lists L2).
		usable := make([]FactoryProviderPoolRoute, 0, len(routes))
		for _, route := range routes {
			if _, isAgent := factoryPoolAgentRoute(route); isAgent {
				continue
			}
			provider, _, ok := parseBridgeModelRef(strings.TrimSpace(route.Model))
			if ok {
				if p, known := modelConfig.Providers[provider]; known && factoryProviderIsLocal(p.BaseURL) {
					continue
				}
			}
			usable = append(usable, route)
		}
		if len(usable) == 0 {
			return nil, factoryConfigRefusal(field, role+" pool has no route that may review", nil)
		}
		routes = usable
	}
	var refusal error
	kept := make([]FactoryProviderPoolRoute, 0, len(routes))
	for _, route := range routes {
		if _, isAgent := factoryPoolAgentRoute(route); isAgent {
			if err := a.factoryValidateAgentRoute(ctx, role, field, factoryPoolAgentRouting(route), conf); err != nil {
				if errors.Is(err, errFactoryConfig) {
					refusal = err
					continue
				}
				return nil, err
			}
			kept = append(kept, route)
			continue
		}
		if err := factoryValidateRouteModel(modelConfig, field, role, strings.TrimSpace(route.Model), strings.TrimSpace(route.Thinking), true); err != nil {
			return nil, err
		}
		kept = append(kept, route)
	}
	if len(kept) == 0 && refusal != nil {
		return nil, refusal
	}
	return factoryClonePoolRoutes(kept), nil
}

// factoryProviderIsLocal reports whether a provider's base URL targets the
// local machine, as the agent's routing.IsLocalProvider does. A provider with
// no base URL is not treated as local: a real configuration always names one,
// and an unset URL is a fixture, not a local server.
func factoryProviderIsLocal(baseURL string) bool {
	base := strings.TrimSpace(baseURL)
	if base == "" {
		return false
	}
	u, err := url.Parse(base)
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

// factoryFreezeProviderPools resolves both of a configuration's pools for an
// approval. Either answer is nil when that role selects no pool. A route whose
// provider is not open to by is left out; a pool that leaves no routes is
// refused.
func (a *factoryAPI) factoryFreezeProviderPools(ctx context.Context, c FactoryConfig, by *Actor) (implementer, reviewer []FactoryProviderPoolRoute, err error) {
	return a.factoryFreezeProviderPoolsWith(ctx, c, by, nil, nil)
}

// factoryFreezeProviderPoolsWith is factoryFreezeProviderPools with a model
// catalog and host settings a caller already read: a batch that resolves many
// items' pools reads both once and passes them in.
func (a *factoryAPI) factoryFreezeProviderPoolsWith(ctx context.Context, c FactoryConfig, by *Actor, cachedModelConfig *factoryModelConfig, hostSettings *FactoryHostSettings) (implementer, reviewer []FactoryProviderPoolRoute, err error) {
	implementerName := strings.TrimSpace(c.ImplementerPool)
	reviewerName := strings.TrimSpace(c.ReviewerPool)
	if implementerName == "" && reviewerName == "" {
		return nil, nil, nil
	}
	var modelConfig factoryModelConfig
	if cachedModelConfig != nil {
		modelConfig = *cachedModelConfig
	} else {
		modelConfig, err = a.factoryModelConfigFor(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	var budgets map[string]FactoryProviderBudget
	if hostSettings != nil {
		budgets = hostSettings.ProviderBudgets
	} else if a.store != nil {
		settings, _, serr := a.store.HostSettings()
		if serr != nil {
			return nil, nil, fmt.Errorf("%w: host provider budgets unavailable", ErrFactoryUnavailable)
		}
		budgets = settings.ProviderBudgets
	}
	// An agent route runs on the approver's own account of that agent when the
	// project says so (provider lists L4): the route is written with that
	// account's name. An account the approver lacks leaves the route out, and
	// a pool left with none answers the last such refusal. A sign-in limited
	// to someone else is left out for work its owner did not approve.
	var (
		agentList     map[string]contract.ExternalAgent
		agentListRead bool
	)
	loadAgents := func() (map[string]contract.ExternalAgent, error) {
		if agentListRead {
			return agentList, nil
		}
		agentListRead = true
		if a.fleet == nil {
			return nil, nil
		}
		raw, err := a.fleet.controlCall(ctx, "config/external_agents", map[string]any{"root": c.ProjectRoot}, false)
		if err != nil {
			return nil, err
		}
		var answer contract.ExternalAgents
		if err := json.Unmarshal(raw, &answer); err != nil {
			return nil, fmt.Errorf("bridge: decode the external agents answer: %w", err)
		}
		agentList = answer.Agents
		return agentList, nil
	}
	approverRoutes := func(routes []FactoryProviderPoolRoute) ([]FactoryProviderPoolRoute, error) {
		out := make([]FactoryProviderPoolRoute, 0, len(routes))
		var refusal error
		for _, route := range routes {
			agent, isAgent := factoryPoolAgentRoute(route)
			if !isAgent {
				out = append(out, route)
				continue
			}
			probe := factoryCloneConfig(c)
			probe.ImplementerRouting = factoryPoolAgentRouting(route)
			probe.ReviewerRouting = nil
			probe.FollowUpReviewerRouting = nil
			moved, changed, err := a.factoryApproverConfig(ctx, probe, by)
			if err != nil {
				if errors.Is(err, errFactoryConfig) {
					refusal = err
					continue
				}
				return nil, err
			}
			if changed {
				if chosen, ok := factoryAgentRouteOf(moved.ImplementerRouting); ok {
					route.Model = factoryAgentProvider(chosen.Agent, agent.Options["model"])
				}
			}
			if finalAgent, ok := factoryPoolAgentRoute(route); ok {
				agents, err := loadAgents()
				if err != nil {
					return nil, err
				}
				if ownerRefusal := factoryAgentOwnerRefusal(agents, finalAgent.Agent, by); ownerRefusal != nil {
					refusal = ownerRefusal
					continue
				}
			}
			out = append(out, route)
		}
		if len(out) == 0 && refusal != nil {
			return nil, refusal
		}
		return out, nil
	}
	openRoutes := func(routes []FactoryProviderPoolRoute, pool, field string) ([]FactoryProviderPoolRoute, error) {
		open := make([]FactoryProviderPoolRoute, 0, len(routes))
		for _, route := range routes {
			provider, _, ok := parseBridgeModelRef(strings.TrimSpace(route.Model))
			if !ok || factoryProviderOpenTo(budgets[provider], by) {
				open = append(open, route)
			}
		}
		if len(open) == 0 {
			return nil, factoryConfigRefusal(field, fmt.Sprintf("every provider in %q is for other people", pool), nil)
		}
		return factoryClonePoolRoutes(open), nil
	}
	if implementerName != "" {
		implementer, err = a.factoryResolvePoolRoutes(ctx, modelConfig, c, implementerName, "config.implementerPool", "implementer")
		if err != nil {
			return nil, nil, err
		}
		if implementer, err = approverRoutes(implementer); err != nil {
			return nil, nil, err
		}
		if implementer, err = openRoutes(implementer, implementerName, "config.implementerPool"); err != nil {
			return nil, nil, err
		}
	}
	if reviewerName != "" {
		reviewer, err = a.factoryResolvePoolRoutes(ctx, modelConfig, c, reviewerName, "config.reviewerPool", "reviewer")
		if err != nil {
			return nil, nil, err
		}
		if reviewer, err = openRoutes(reviewer, reviewerName, "config.reviewerPool"); err != nil {
			return nil, nil, err
		}
	}
	return implementer, reviewer, nil
}

// ValidateRoutes runs the route rules over a configuration's routes. It is the
// seam a transport that does not hold the fleet — the MCP tools — checks a
// route change through before it takes the policy lock.
func (a *factoryAPI) ValidateRoutes(ctx context.Context, c FactoryConfig) error {
	return a.factoryValidateRoutes(ctx, c)
}

// factoryRouteSelectionOf reads the two routing fields a retry command
// carries.
//
// A field that is absent leaves its route alone. A field that is present
// with the JSON value null is invalid input: null is not a route, and
// reading it as "unchanged" would make the client's intent ambiguous.
func factoryRouteSelectionOf(c FactoryCommand) (factoryRouteSelection, error) {
	sel := factoryRouteSelection{}
	route, has, err := factoryRouteField("implementerRouting", c.ImplementerRouting)
	if err != nil {
		return factoryRouteSelection{}, err
	}
	sel.implementer, sel.hasImplementer = route, has
	route, has, err = factoryRouteField("reviewerRouting", c.ReviewerRouting)
	if err != nil {
		return factoryRouteSelection{}, err
	}
	sel.reviewer, sel.hasReviewer = route, has
	route, has, err = factoryRouteField("followUpReviewerRouting", c.FollowUpReviewerRouting)
	if err != nil {
		return factoryRouteSelection{}, err
	}
	sel.followUpReviewer, sel.hasFollowUpReviewer = route, has
	return sel, nil
}

// factoryRouteField reads one named routing field of a request.
//
// A field that is absent leaves its route alone. A field that is present
// with the JSON value null is invalid input: null is not a route, and
// reading it as "unchanged" would make the client's intent ambiguous. name is
// the field as the caller's request spells it, so the refusal names the field
// the person can fix.
func factoryRouteField(name string, raw json.RawMessage) (json.RawMessage, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false, fmt.Errorf("%w: %s must be a routing object, not null", errFactoryInput, name)
	}
	return raw, true, nil
}

// named reports whether the selection names at least one role.
func (s factoryRouteSelection) named() bool {
	return s.hasImplementer || s.hasReviewer || s.hasFollowUpReviewer ||
		s.implementerDefault || s.reviewerDefault
}

// factoryRouteSetSelectionOf reads the routes a bulk change names, under the
// field labels the bulk request spells them with.
func factoryRouteSetSelectionOf(s contract.FactoryRouteSet) (factoryRouteSelection, error) {
	sel := factoryRouteSelection{}
	route, has, err := factoryRouteField("routes.implementer", s.Implementer)
	if err != nil {
		return factoryRouteSelection{}, err
	}
	sel.implementer, sel.hasImplementer = route, has
	route, has, err = factoryRouteField("routes.reviewer", s.Reviewer)
	if err != nil {
		return factoryRouteSelection{}, err
	}
	sel.reviewer, sel.hasReviewer = route, has
	route, has, err = factoryRouteField("routes.followUpReviewer", s.FollowUpReviewer)
	if err != nil {
		return factoryRouteSelection{}, err
	}
	sel.followUpReviewer, sel.hasFollowUpReviewer = route, has
	if s.ImplementerDefault && sel.hasImplementer {
		return factoryRouteSelection{}, fmt.Errorf("%w: routes.implementerDefault cannot be combined with routes.implementer", errFactoryInput)
	}
	if s.ReviewerDefault && (sel.hasReviewer || sel.hasFollowUpReviewer) {
		return factoryRouteSelection{}, fmt.Errorf("%w: routes.reviewerDefault cannot be combined with a reviewer route", errFactoryInput)
	}
	sel.implementerDefault = s.ImplementerDefault
	sel.reviewerDefault = s.ReviewerDefault
	return sel, nil
}

// factoryRouteApplied replaces the named routes in a configuration. A route
// the selection does not name is left byte for byte alone. Naming a role's
// route also clears that role's pool: the selected route is what the revision
// runs on, never a stale pool beside it, so a candidate carrying both (which
// factoryValidateRoutes refuses) is never validated.
func factoryRouteApplied(conf FactoryConfig, sel factoryRouteSelection) FactoryConfig {
	if sel.hasImplementer {
		conf.ImplementerRouting = sel.implementer
		conf.ImplementerPool = ""
		conf.ImplementerFollows = false
	}
	if sel.hasReviewer {
		conf.ReviewerRouting = sel.reviewer
		conf.ReviewerPool = ""
		conf.ReviewerFollows = false
	}
	if sel.hasFollowUpReviewer {
		conf.FollowUpReviewerRouting = sel.followUpReviewer
		conf.ReviewerPool = ""
		conf.ReviewerFollows = false
	}
	if sel.implementerDefault {
		conf.ImplementerFollows = true
	}
	if sel.reviewerDefault {
		conf.ReviewerFollows = true
	}
	return conf
}

// factoryRouteCandidate returns the configuration a retry command is
// validated and applied against, and whether the command names a route at
// all.
//
// A command that carries a replacement is validated against the
// replacement's configuration; a command that does not is validated against
// the latest approval's, which is what a route-only retry inherits from.
func factoryRouteCandidate(item FactoryItem, cmd FactoryCommand) (FactoryConfig, bool, error) {
	sel, err := factoryRouteSelectionOf(cmd)
	if err != nil {
		return FactoryConfig{}, false, err
	}
	if !sel.named() {
		return FactoryConfig{}, false, nil
	}
	base := FactoryConfig{}
	switch {
	case cmd.Replacement != nil:
		base = cmd.Replacement.Config
	case len(item.Approvals) > 0:
		base = item.Approvals[len(item.Approvals)-1].Config
	default:
		return FactoryConfig{}, false, fmt.Errorf("%w: no approved configuration to change", errFactoryConfig)
	}
	return factoryRouteApplied(base, sel), true, nil
}

// factoryRouteOnlyApproval returns the approval a route-only change appends,
// and whether one is appended at all.
//
// The plan, the specification and the plan hash are carried over verbatim: a
// route change moves the approval revision, not the approved work. An
// approval is appended only when at least one route actually differs from
// the latest approval's, so a retry that re-states the routes in force
// behaves exactly as a plain retry.
func factoryRouteOnlyApproval(i FactoryItem, c FactoryCommand, now time.Time) (FactoryApproval, bool, error) {
	sel, err := factoryRouteSelectionOf(c)
	if err != nil {
		return FactoryApproval{}, false, err
	}
	return factoryRouteApproval(i, sel, now)
}

// factoryRouteApproval returns the approval a route change appends for a
// selection, and whether one is appended at all: a change that re-states the
// routes in force appends nothing. A retry, set_route and the bulk route change
// all reach it, so they cannot disagree about what a route change carries.
func factoryRouteApproval(i FactoryItem, sel factoryRouteSelection, now time.Time) (FactoryApproval, bool, error) {
	if !sel.named() {
		return FactoryApproval{}, false, nil
	}
	if len(i.Approvals) == 0 {
		return FactoryApproval{}, false, fmt.Errorf("%w: no approved configuration to change", errFactoryConfig)
	}
	last := i.Approvals[len(i.Approvals)-1]
	// factoryRouteApplied clears the moved role's pool, so the new revision
	// never carries a pool beside the route that replaced it.
	candidate := factoryRouteApplied(last.Config, sel)
	// The pools are part of what a route change decides: naming a role's
	// route clears its pool, so a command that names the route already in
	// force still appends the revision that takes the item off its pool.
	if bytes.Equal(candidate.ImplementerRouting, last.Config.ImplementerRouting) &&
		bytes.Equal(candidate.ReviewerRouting, last.Config.ReviewerRouting) &&
		bytes.Equal(candidate.FollowUpReviewerRouting, last.Config.FollowUpReviewerRouting) &&
		candidate.ImplementerPool == last.Config.ImplementerPool &&
		candidate.ReviewerPool == last.Config.ReviewerPool &&
		candidate.ImplementerFollows == last.Config.ImplementerFollows &&
		candidate.ReviewerFollows == last.Config.ReviewerFollows {
		return FactoryApproval{}, false, nil
	}
	approval := FactoryApproval{
		Revision: uint64(len(i.Approvals) + 1),
		Plan:     last.Plan,
		Spec:     last.Spec,
		PlanHash: last.PlanHash,
		// The pictures are part of what the plan hash binds: a route change
		// carries them with it, or the hash would name pictures the revision no
		// longer holds (pictures P1).
		Pictures:                 factoryClonePictures(last.Pictures),
		Config:                   factoryCloneConfig(candidate),
		AcceptanceCriteria:       factoryCloneResolvedCriteria(last.AcceptanceCriteria),
		AcceptanceCriteriaDigest: last.AcceptanceCriteriaDigest,
		ApprovedAt:               now,
	}
	if !sel.hasImplementer {
		// Moving the reviewer's route leaves the implementer's pool in force; an
		// implementer route change clears ImplementerPool above and freezes none.
		approval.ImplementerPoolRoutes = factoryClonePoolRoutes(last.ImplementerPoolRoutes)
	}
	if !sel.hasReviewer && !sel.hasFollowUpReviewer {
		// Moving the implementer's route leaves the reviewer's pool in force; a
		// reviewer route change clears ReviewerPool above and freezes none.
		approval.ReviewerPoolRoutes = factoryClonePoolRoutes(last.ReviewerPoolRoutes)
	}
	return approval, true, nil
}

// factoryAppendRouteOnlyApproval appends the route-only approval a command
// asks for, when one of its routes differs from the latest approval's, and
// journals the change as a `route_changed` event. It reports whether it
// appended. A retry and the set_route command both write their revision
// through it, so the two cannot disagree about what a route change carries.
//
// A route change moves the revision, not the approved work: the selection
// rides along with the plan, the specification and the digest that already
// binds it, and the frozen subagent settings are carried over for the same
// reason — moving a route does not re-open what the previous revision froze,
// and re-deriving them would let a default change reach an approval that was
// already made.
//
// routeOnly marks the revision as one that only moved routes, which is what
// lets the evidence written against the revision before it keep standing
// (factoryRevisionsAlike). A retry leaves it unmarked: a retry is the person
// restarting an item that stopped, and the stop's evidence is not carried
// across it.
func factoryAppendRouteOnlyApproval(i *FactoryItem, c FactoryCommand, routeOnly bool, now time.Time) (bool, error) {
	approval, appended, err := factoryRouteOnlyApproval(*i, c, now)
	if err != nil || !appended {
		return false, err
	}
	factoryAppendRouteApproval(i, approval, routeOnly, now)
	return true, nil
}

// factoryAppendRouteApproval appends the approval factoryRouteApproval built for
// i, carrying over everything the previous revision froze that a route change
// does not decide, and journals it as a `route_changed` event. The retry and
// set_route commands and the bulk route change all write through it. i must hold
// at least one approval.
func factoryAppendRouteApproval(i *FactoryItem, approval FactoryApproval, routeOnly bool, now time.Time) {
	previous := i.Approvals[len(i.Approvals)-1]
	approval.EditSnapshot = factoryCloneSnapshot(previous.EditSnapshot)
	// Where the approved text came from rides along with it: the route moved,
	// and the work did not.
	approval.PlanFrom = factoryCloneSource(previous.PlanFrom)
	approval.SpecFrom = factoryCloneSource(previous.SpecFrom)
	approval.ImplementerSubagents = previous.ImplementerSubagents
	approval.ReviewerSubagents = previous.ReviewerSubagents
	approval.PrePublish = factoryClonePrePublish(previous.PrePublish)
	// The frozen pool routes are carried (or dropped) by factoryRouteApproval,
	// which every route-change path reaches, so they are cloned there alone.
	// The approved criteria and their digest describe the work, not the route:
	// a route-only revision carries them verbatim, so moving a route can never
	// lower or change what was approved.
	approval.AcceptanceCriteria = factoryCloneResolvedCriteria(previous.AcceptanceCriteria)
	approval.AcceptanceCriteriaDigest = previous.AcceptanceCriteriaDigest
	approval.RouteOnly = routeOnly
	i.Approvals = append(i.Approvals, approval)
	i.History = append(i.History, FactoryEvent{At: now, Kind: "route_changed", Message: factoryRouteChangeMessage(previous.Config, approval.Config)})
}

// factorySetRouteRefusal is why an item takes no route change now, or nil.
//
// A route change is the one way to move the routes of an approved item that is
// not waiting on a decision, so it is admitted in every state in which the
// factory may still start a worker: queued, preparing, implementing, reviewing,
// checking, repairing, recovering, ready and needs_input. A draft has no
// approved route (its routes are the draft's to edit), and an item that is
// stopping, stopped, closed or discarded starts no further worker.
func factorySetRouteRefusal(i FactoryItem) error {
	switch i.State {
	case "draft":
		return fmt.Errorf("%w: the item is a draft and has no approved route to change; edit the draft's routes instead", ErrFactoryConflict)
	case "stopping", "stopped", "closed", "discarded":
		return fmt.Errorf("%w: the item is %s and starts no further worker, so a route change would apply to nothing", ErrFactoryConflict, i.State)
	}
	if len(i.Approvals) == 0 {
		return fmt.Errorf("%w: the item has no approved configuration to change", ErrFactoryConflict)
	}
	if n, pending := factoryRevisionActivationPending(i); pending {
		// The same guard a retry that moves a route meets: an authorized
		// amendment waits for its safe boundary, and nothing is appended
		// behind it until it has activated or been superseded.
		return fmt.Errorf("%w: proposal %s is authorized and waits for a safe boundary; change the route after it activates or supersede it first", ErrFactoryConflict, i.Proposals[n].ID)
	}
	return nil
}

// factoryApplySetRoute applies the set_route command: it moves the named
// routes of an approved item without a retry, a grant of rounds, a change to
// the decision the item waits on, or any change to the plan, the specification
// or the digest that binds them.
//
// The new route is read by the next worker the factory starts for the role. A
// worker already running keeps the model it started on until it ends: nothing
// here stops, parks or restarts one, and nothing is derived from the change
// until the factory next picks a worker.
func factoryApplySetRoute(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if err := factorySetRouteRefusal(*i); err != nil {
		return err
	}
	sel, err := factoryRouteSelectionOf(c)
	if err != nil {
		return err
	}
	if !sel.named() {
		return fmt.Errorf("%w: set_route names no route; give implementerRouting, reviewerRouting or followUpReviewerRouting", errFactoryInput)
	}
	appended, err := factoryAppendRouteOnlyApproval(i, c, true, now)
	if err != nil {
		return err
	}
	if !appended {
		// Re-stating the routes in force changes nothing and is not an error.
		return nil
	}
	changed := &i.History[len(i.History)-1]
	if reason := strings.TrimSpace(c.Reason); reason != "" {
		changed.Message += ": " + reason
	}
	changed.Provenance = p.provenance("")
	return nil
}

// factoryApprovalRouteOnlyStep reports whether next is a revision a set_route
// appended: marked route-only, and — checked rather than trusted — differing
// from prev in its routes alone: the same plan, specification, digest, edit
// selection, frozen subagent settings and every other configuration field. Such
// a revision moves which model a worker starts on and nothing the review, the
// checks or an amendment were written against.
func factoryApprovalRouteOnlyStep(prev, next FactoryApproval) bool {
	if !next.RouteOnly || prev.Plan != next.Plan || prev.Spec != next.Spec || prev.PlanHash != next.PlanHash ||
		prev.ImplementerSubagents != next.ImplementerSubagents || prev.ReviewerSubagents != next.ReviewerSubagents ||
		prev.AcceptanceCriteriaDigest != next.AcceptanceCriteriaDigest ||
		!reflect.DeepEqual(prev.AcceptanceCriteria, next.AcceptanceCriteria) ||
		!reflect.DeepEqual(prev.EditSnapshot, next.EditSnapshot) {
		return false
	}
	a, b := prev.Config, next.Config
	a.ImplementerRouting, a.ReviewerRouting, a.FollowUpReviewerRouting = nil, nil, nil
	b.ImplementerRouting, b.ReviewerRouting, b.FollowUpReviewerRouting = nil, nil, nil
	a.ImplementerPool, a.ReviewerPool = "", ""
	b.ImplementerPool, b.ReviewerPool = "", ""
	a.ImplementerFollows, a.ReviewerFollows = false, false
	b.ImplementerFollows, b.ReviewerFollows = false, false
	// The field decides nothing, and items approved between #890 and this
	// change hold route-only revisions that differ in it. Without this line
	// those items lose their reviews.
	a.ImplementerAuto, b.ImplementerAuto = false, false
	return reflect.DeepEqual(a, b)
}

// factoryRouteOnlyStepAt reports whether i's approval at index n, which must be
// at least 1, only moved routes. It is factoryApprovalRouteOnlyStep, and also
// true for a revision a bulk route change appended before those were marked
// route-only (factoryUnmarkedBulkRoute): read unmarked, one bulk change made
// every running item repeat reviewed work.
func factoryRouteOnlyStepAt(i FactoryItem, n int) bool {
	prev, next := i.Approvals[n-1], i.Approvals[n]
	if !next.RouteOnly && factoryUnmarkedBulkRoute(i, prev, next) {
		next.RouteOnly = true
	}
	return factoryApprovalRouteOnlyStep(prev, next)
}

// factoryUnmarkedBulkRouteWithin bounds how long one bulk route change took to
// reach an item after it began.
const factoryUnmarkedBulkRouteWithin = time.Minute

// factoryUnmarkedBulkRoute reports whether the journal shows that a bulk route
// change appended next. Such a change dated every approval when it began and
// journalled each `route_changed` event later, as it wrote that item; a retry
// and a set_route date both the same. A retry's revision is unmarked on
// purpose, so an event at the approval's own time answers false.
func factoryUnmarkedBulkRoute(i FactoryItem, prev, next FactoryApproval) bool {
	message := factoryRouteChangeMessage(prev.Config, next.Config)
	found := false
	for _, ev := range i.History {
		if ev.Kind != "route_changed" || ev.Message != message {
			continue
		}
		if ev.At.Equal(next.ApprovedAt) {
			return false
		}
		if ev.At.After(next.ApprovedAt) && ev.At.Sub(next.ApprovedAt) <= factoryUnmarkedBulkRouteWithin {
			found = true
		}
	}
	return found
}

// factoryRevisionsAlike reports whether two approval revisions of one item
// stand for the same approved work: they are the same revision, or every
// revision between them moved a route and nothing else.
//
// This is what keeps a route change from reading as a change to the approved
// work. A review, a round's evidence, a ready mark and an amendment's base are
// all written against a revision; when the revisions since then only moved a
// route, they still describe what is approved now, so a route change never
// invalidates a review, forces a repair or makes a proposal stale.
func factoryRevisionsAlike(i FactoryItem, a, b uint64) bool {
	if a == b {
		return true
	}
	if a > b {
		a, b = b, a
	}
	if a == 0 || b > uint64(len(i.Approvals)) {
		return false
	}
	for n := a; n < b; n++ {
		if !factoryRouteOnlyStepAt(i, int(n)) {
			return false
		}
	}
	return true
}

// factoryRevisionCurrent reports whether rev stands for the approved work in
// force: the newest revision, or one that only its routes have moved on from.
func factoryRevisionCurrent(i FactoryItem, rev uint64) bool {
	return len(i.Approvals) > 0 && factoryRevisionsAlike(i, rev, i.Approvals[len(i.Approvals)-1].Revision)
}

// factoryLatestWorkApproval is the newest approval that changed the approved
// work: the latest one, stepping back over revisions that only moved a route.
func factoryLatestWorkApproval(i FactoryItem) FactoryApproval {
	n := len(i.Approvals) - 1
	for n > 0 && factoryRouteOnlyStepAt(i, n) {
		n--
	}
	return i.Approvals[n]
}

// factoryRouteRoleChanges names each role whose route moved, in implementer,
// reviewer, follow-up reviewer order.
//
// The result's roles are JSON keys, the journal message's are prose, so the two
// iterate their own role tables; the test that pins them asserts they report
// the same set of moved roles rather than that one is built from the other.
func factoryRouteRoleChanges(before, after FactoryConfig) []contract.FactoryRouteRoleChange {
	out := []contract.FactoryRouteRoleChange{}
	for _, r := range []struct {
		role      string
		old, next json.RawMessage
	}{
		{"implementer", before.ImplementerRouting, after.ImplementerRouting},
		{"reviewer", before.ReviewerRouting, after.ReviewerRouting},
		{"followUpReviewer", before.FollowUpReviewerRouting, after.FollowUpReviewerRouting},
	} {
		if bytes.Equal(r.old, r.next) {
			continue
		}
		out = append(out, contract.FactoryRouteRoleChange{
			Role: r.role,
			From: factoryRouteLabel(r.old),
			To:   factoryRouteLabel(r.next),
		})
	}
	return out
}

// factoryRouteChangeMessage names the old and the new profile of every role
// whose route changed.
func factoryRouteChangeMessage(before, after FactoryConfig) string {
	parts := []string{}
	for _, r := range []struct {
		role      string
		old, next json.RawMessage
	}{
		{"implementer", before.ImplementerRouting, after.ImplementerRouting},
		{"reviewer", before.ReviewerRouting, after.ReviewerRouting},
		{"follow-up reviewer", before.FollowUpReviewerRouting, after.FollowUpReviewerRouting},
	} {
		if bytes.Equal(r.old, r.next) {
			continue
		}
		parts = append(parts, r.role+" route "+factoryRouteLabel(r.old)+" -> "+factoryRouteLabel(r.next))
	}
	for _, r := range []struct {
		role      string
		old, next bool
	}{
		{"implementer", before.ImplementerFollows, after.ImplementerFollows},
		{"reviewer", before.ReviewerFollows, after.ReviewerFollows},
	} {
		if r.old == r.next {
			continue
		}
		if r.next {
			parts = append(parts, r.role+" follows the default")
		} else {
			parts = append(parts, r.role+" no longer follows the default")
		}
	}
	return strings.Join(parts, "; ")
}
