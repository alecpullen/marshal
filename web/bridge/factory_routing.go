package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
func factoryWorkerRoute(route json.RawMessage, role string) json.RawMessage {
	route = factoryUnsetRoute(route)
	if len(route) == 0 || (role != "implementer" && role != "reviewer") {
		return route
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

// factoryModelConfig is the slice of config/get the route rules read: the
// configured providers and their credentials, the flat direct-model slots, and
// the model list each provider was discovered to offer with its thinking
// levels.
type factoryModelConfig struct {
	Providers map[string]struct {
		HasKey    bool   `json:"hasKey"`
		Type      string `json:"type"`
		APIKeyEnv string `json:"apiKeyEnv"`
	} `json:"providers"`
	Models struct {
		Default  string `json:"default"`
		Fast     string `json:"fast"`
		Reviewer string `json:"reviewer"`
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
// The preflight and the route-only retry both call this, so "the same rules
// apply" is a structural property rather than a convention. Every message
// names the role whose route was at fault, because the helper checks both
// routes of a configuration.
//
// The optional follow-up reviewer route is the one route a configuration may
// leave unset: an empty one states no route and is skipped.
func (a *factoryAPI) factoryValidateRoutes(ctx context.Context, c FactoryConfig) error {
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
		if err := a.factoryValidateRoute(ctx, spec.role, spec.field, spec.route, spec.optional); err != nil {
			return err
		}
	}
	return nil
}

// factoryValidateRoute applies the route rules to one role's route, naming the
// role and the field at fault in every refusal. optional makes an empty route
// acceptable: the role states no route of its own and inherits.
//
// The rules are the ones factoryValidateRoutes describes, and this helper is
// their one implementation: the configuration rules, the bulk route change and
// the route-only retry all reach them through it.
func (a *factoryAPI) factoryValidateRoute(ctx context.Context, role, field string, route json.RawMessage, optional bool) error {
	if optional && len(route) == 0 {
		return nil
	}
	if a.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	raw, err := a.fleet.controlCall(ctx, "config/get", nil, false)
	if err != nil {
		return fmt.Errorf("%w: model configuration unavailable", ErrFactoryUnavailable)
	}
	var modelConfig factoryModelConfig
	if json.Unmarshal(raw, &modelConfig) != nil {
		return fmt.Errorf("%w: invalid model configuration", ErrFactoryUnavailable)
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
	provider, modelID, ok := parseBridgeModelRef(model)
	if !ok {
		return factoryConfigRefusal(field, "invalid "+role+" model", nil)
	}
	p, ok := modelConfig.Providers[provider]
	if !ok || p.Type == "" {
		return factoryConfigRefusal(field, role+" provider unavailable", nil)
	}
	if p.Type != "openai_codex" && (p.Type == "anthropic" || p.APIKeyEnv != "") && !p.HasKey {
		return factoryConfigRefusal(field, role+" provider credential unavailable", nil)
	}
	thinking := strings.TrimSpace(read.Thinking)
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
		if err := a.factoryValidateRoute(ctx, spec.role, spec.field, spec.route, false); err != nil {
			return err
		}
	}
	return nil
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
	return s.hasImplementer || s.hasReviewer || s.hasFollowUpReviewer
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
	return sel, nil
}

// factoryRouteApplied replaces the named routes in a configuration. A route
// the selection does not name is left byte for byte alone.
func factoryRouteApplied(conf FactoryConfig, sel factoryRouteSelection) FactoryConfig {
	if sel.hasImplementer {
		conf.ImplementerRouting = sel.implementer
	}
	if sel.hasReviewer {
		conf.ReviewerRouting = sel.reviewer
	}
	if sel.hasFollowUpReviewer {
		conf.FollowUpReviewerRouting = sel.followUpReviewer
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

// factoryRouteOnlyApproval returns the approval a route-only retry appends,
// and whether one is appended at all. The command's selection is the only
// thing a route-only retry contributes, so it reads it and defers to
// factoryRouteApproval.
func factoryRouteOnlyApproval(i FactoryItem, c FactoryCommand, now time.Time) (FactoryApproval, bool, error) {
	sel, err := factoryRouteSelectionOf(c)
	if err != nil {
		return FactoryApproval{}, false, err
	}
	return factoryRouteApproval(i, sel, now)
}

// factoryRouteApproval returns the approval a route change appends, and whether
// one is appended at all: a change that re-states the routes in force appends
// nothing.
//
// The plan, the specification, the plan hash, the edit snapshot and both
// subagent settings are carried over verbatim, because a route change moves a
// model, not the approved work. EditSnapshot and the two subagent settings are
// left to the caller that writes the approval — it re-reads them from the
// approval the change replaces — so this helper states only what a route
// change itself decides.
func factoryRouteApproval(i FactoryItem, sel factoryRouteSelection, now time.Time) (FactoryApproval, bool, error) {
	if !sel.named() {
		return FactoryApproval{}, false, nil
	}
	if len(i.Approvals) == 0 {
		return FactoryApproval{}, false, fmt.Errorf("%w: no approved configuration to change", errFactoryConfig)
	}
	last := i.Approvals[len(i.Approvals)-1]
	candidate := factoryRouteApplied(last.Config, sel)
	if bytes.Equal(candidate.ImplementerRouting, last.Config.ImplementerRouting) &&
		bytes.Equal(candidate.ReviewerRouting, last.Config.ReviewerRouting) &&
		bytes.Equal(candidate.FollowUpReviewerRouting, last.Config.FollowUpReviewerRouting) {
		return FactoryApproval{}, false, nil
	}
	return FactoryApproval{
		Revision:   uint64(len(i.Approvals) + 1),
		Plan:       last.Plan,
		Spec:       last.Spec,
		PlanHash:   last.PlanHash,
		Config:     candidate,
		ApprovedAt: now,
	}, true, nil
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
	return strings.Join(parts, "; ")
}
