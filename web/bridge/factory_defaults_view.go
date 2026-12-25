package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The defaults view answers what a draft inherits in one project before it is
// written (factory-authoring 3 D1): every inheritable field's effective value
// and the layer that supplied it, the fields nothing fills and a draft must
// state itself, the repositories and models it may name, and the settings
// version an approval is checked against.
//
// One function answers both surfaces — the factory_defaults tool and
// GET /api/factory/defaults — so an MCP client and a person read the same
// answer about the same project, and neither can disagree with what a create
// would inherit.

// factoryEffectiveRoutingTimeout bounds the model-configuration read a get view
// makes when a stored route can only be answered from the default model. The
// seam takes no caller's context — a get view is a read, and a client that
// asked for an item must not be held open by a control session that stopped
// answering — so the read is bounded here instead.
const factoryEffectiveRoutingTimeout = 30 * time.Second

// factoryDefaultsModelUnavailable is the sentence the view carries when the
// model configuration could not be read. It is not a refusal: the fields, the
// repositories and the version are still answered.
const factoryDefaultsModelUnavailable = "model configuration unavailable"

// factoryDefaultsNoModels is the note a provider that holds a key and offers no
// discovered model is listed with, so a client can tell "no models" from "no
// provider".
const factoryDefaultsNoModels = "no models discovered"

// Defaults answers what a draft inherits in one project.
//
// repos scopes the repositories the answer lists to the ones the caller may
// target. A nil repos admits every registered repository, which is what a
// surface with no client grant gets; both scopes mark the project's intake
// repository, because both answer where a draft's work would land by default.
func (a *factoryAPI) Defaults(ctx context.Context, root string, repos func(string) bool) (FactoryDefaultsView, error) {
	if a == nil || a.fleet == nil || a.fleet.ws == nil {
		return FactoryDefaultsView{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	root = strings.TrimSpace(root)
	if root == "" {
		return FactoryDefaultsView{}, fmt.Errorf("%w: project root required", errFactoryInput)
	}
	settings := a.fleet.ws.ProjectSettingsFor(root)
	// One resolution answers both the fields and the required list, so the two
	// cannot disagree about which layer filled what.
	res := factoryDefaultsSources(a, root, settings)
	if res.err != nil {
		return FactoryDefaultsView{}, res.err
	}
	view := FactoryDefaultsView{
		Fields:       factoryDefaultsFields(res, settings),
		Required:     a.factoryDefaultsRequired(res),
		Repositories: a.factoryDefaultsRepos(settings, repos),
	}
	models, unavailable := a.factoryDefaultsModels(ctx)
	view.Models, view.ModelsUnavailable = models, unavailable
	// The host's catalog is offered to a draft so a person can select a profile
	// and case. A host without the method leaves the list absent, keeping the
	// defaults answer an older daemon gave; no executable, path or argv leaves
	// the bridge here.
	if profiles, err := a.factoryVerificationProfiles(ctx, root); err == nil {
		for _, p := range profiles.Profiles {
			view.VerificationProfiles = append(view.VerificationProfiles, FactoryVerificationProfileView{
				Name:                p.Name,
				Cases:               append([]string(nil), p.Cases...),
				WorkspaceCapability: p.WorkspaceCapability,
				TimeoutSeconds:      p.TimeoutSeconds,
				Digest:              p.Digest,
				Available:           p.Available && profiles.Capability.Available,
			})
		}
	}
	version, err := a.factorySettingsVersion(ctx, root)
	if err != nil {
		return FactoryDefaultsView{}, err
	}
	view.SettingsVersion = version
	return view, nil
}

// factoryDefaultsSources answers, per inheritable field, the layer that would
// fill it for a draft that states nothing, together with the fields whose
// stored default does not validate.
//
// It is resolution's own answer (factoryResolveDefaultsWithSources on an empty
// request), so a view cannot disagree with what a create would inherit. The one
// case it cannot answer is a stored default that does not validate: resolution
// refuses such a record whole, and the view reports the offending fields with
// the refusal's sentence instead of a value, leaving every other field unset,
// because nothing may be inherited from a record that would be refused.
func factoryDefaultsSources(a *factoryAPI, root string, settings ProjectSettings) defaultResolution {
	// The request states nothing: every inheritable field is left to the
	// project's own two layers. The repository and the root say which project's
	// defaults are read; neither is inheritable, so neither appears in the
	// answer's fields.
	req := FactoryCreate{Config: FactoryConfig{RepoID: strings.TrimSpace(settings.Intake.RepoID), ProjectRoot: root}}
	resolved, sources, err := a.factoryResolveDefaultsWithSources(req)
	if err == nil {
		return defaultResolution{config: resolved.Config, sources: sources}
	}
	problems := factoryDefaultProblems(settings.FactoryDefaults)
	if len(problems) == 0 {
		// Not a stored default: nothing about the layers can be answered, and
		// the caller reports the error it got.
		return defaultResolution{err: err}
	}
	reason := err.Error()
	if refusal, ok := factoryRefusalOf(err); ok && refusal.Reason != "" {
		reason = refusal.Reason
	}
	return defaultResolution{sources: map[string]string{}, problems: problems, reason: reason}
}

// defaultResolution is factoryDefaultsSources' answer: the resolved
// configuration and each field's source, or the fields a stored default spoils
// and the sentence saying why.
type defaultResolution struct {
	config   FactoryConfig
	sources  map[string]string
	problems []string
	reason   string
	err      error
}

// factoryDefaultsFields renders every inheritable field of the answer: its
// value as a draft would inherit it, the layer that supplies it, or the problem
// that stops it being inherited.
func factoryDefaultsFields(res defaultResolution, settings ProjectSettings) map[string]FactoryDefaultField {
	values := factoryFieldValues(res.config)
	spoiled := make(map[string]bool, len(res.problems))
	for _, name := range res.problems {
		spoiled[name] = true
	}
	fields := make(map[string]FactoryDefaultField, len(factoryInheritableFields)+2)
	for _, field := range factoryInheritableFields {
		entry := FactoryDefaultField{Source: res.sources[field.name]}
		switch {
		case spoiled[field.name]:
			// The value is left out: nothing may be inherited from a default
			// that does not validate, and the sentence says what to fix.
			entry.Source = factorySourceProjectFactoryDefaults
			entry.Problem = res.reason
		case entry.Source == "":
			entry.Source = factorySourceUnset
		case entry.Source != factorySourceUnset:
			entry.Value = values[field.name]
		}
		fields[field.name] = entry
	}
	// The subagent overrides are reported as stored, never resolved: the chain
	// continues onto the session's own reported defaults, which a read of the
	// project's settings cannot see (factoryFreezeSubagents is where an approval
	// resolves it).
	for _, name := range []string{"implementerSubagents", "reviewerSubagents"} {
		fields[name] = FactoryDefaultField{Source: factorySourceUnset}
	}
	if defaults := settings.FactoryDefaults; defaults != nil {
		for name, override := range map[string]*FactorySubagentOverrides{
			"implementerSubagents": defaults.ImplementerSubagents,
			"reviewerSubagents":    defaults.ReviewerSubagents,
		} {
			if override == nil {
				continue
			}
			entry := FactoryDefaultField{Source: factorySourceProjectFactoryDefaults}
			if raw, err := json.Marshal(override); err == nil {
				entry.Value = raw
			}
			fields[name] = entry
		}
	}
	return fields
}

// factoryFieldValues renders a resolved configuration as the JSON of each of its
// fields, keyed by the name the source map and the answer use. It is the
// configuration's own encoding, so a field's value is exactly what a create
// would store.
func factoryFieldValues(c FactoryConfig) map[string]json.RawMessage {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return nil
	}
	return values
}

// factoryMissingWorkspaceReason is the one sentence for a configuration that states
// neither native nor a workspace: the defaults view and preflight both refuse with
// it, and it names the two settings itself, so neither appends a "; name one in ..."
// ending.
const factoryMissingWorkspaceReason = "set config.native to true, or name a published workspace in config.workspace"

// factoryMissingSetting is one setting a configuration still lacks after the
// project's defaults are laid under it: the field a refusal names, the sentence
// the defaults view gives it, and the phrase a thread card lists it with.
type factoryMissingSetting struct {
	field  string
	reason string
	phrase string
}

// factoryMissingSettings answers the settings a configuration still lacks after
// the project's defaults are laid under it: an implementer model (a route or a
// pool), a reviewer model, the target branch when its repository has none, the
// expected checks, the repository when none is named, and native-or-workspace
// when neither is stated. It is the one rule factoryDefaultsRequired and a
// thread card share, so the two lists cannot differ.
func (a *factoryAPI) factoryMissingSettings(c FactoryConfig) []factoryMissingSetting {
	missing := []factoryMissingSetting{}
	add := func(field, reason, phrase string) {
		missing = append(missing, factoryMissingSetting{field: field, reason: reason, phrase: phrase})
	}
	// An implementer pool fills the implementer side as a route does: a draft
	// that inherits a default pool needs no route of its own, and telling a
	// person to add one would give the item its own route, which beats the
	// pool (priority routing R12).
	if len(c.ImplementerRouting) == 0 && strings.TrimSpace(c.ImplementerPool) == "" {
		add("implementerRouting", "explicit implementer model required", "an implementer model (config.implementerRouting)")
	}
	// A reviewer pool does not replace a reviewer route: factoryValidateRoutes
	// still requires config.reviewerRouting beside it (priority routing 2,
	// task 1 step 3), so the reviewer side is missing exactly when no route is
	// stated.
	if len(c.ReviewerRouting) == 0 {
		add("reviewerRouting", "explicit reviewer model required", "a reviewer model (config.reviewerRouting)")
	}
	repoID := strings.TrimSpace(c.RepoID)
	if repoID == "" {
		add("repoId", "repository required", "a repository (config.repoId)")
	} else if a != nil && a.fleet != nil && a.fleet.ws != nil {
		// A repository's own default branch is the only other thing that could
		// fill the target branch, so it is required exactly when the named
		// repository has none.
		if repo, ok := a.fleet.ws.Repo(repoID); ok && repo.Branch == "" && strings.TrimSpace(c.TargetBranch) == "" {
			add("targetBranch", "target branch required", "the target branch (config.targetBranch)")
		}
	}
	if len(c.ExpectedChecks) == 0 && !c.NoRequiredCIAcknowledged {
		add("expectedChecks", factoryChecksRefusalText, "the expected checks (config.expectedChecks)")
	}
	if !c.Native && strings.TrimSpace(c.Workspace) == "" {
		// Native is never inherited, so an unset workspace means neither was
		// stated: preflight refuses a handoff with neither. The sentence already
		// names the two settings, so it carries no "; name one in ..." ending.
		add("workspace", factoryMissingWorkspaceReason, "native or a workspace (config.workspace)")
	}
	return missing
}

// ThreadResolvePlanConfig lays a project's defaults under one plan's
// configuration as PrepareDraft does and answers the configuration and the
// settings it still lacks. A thread card lists every missing setting from it
// before calling PrepareDraft, so nothing hides behind another refusal.
func (a *factoryAPI) ThreadResolvePlanConfig(req FactoryCreate) (FactoryConfig, []factoryMissingSetting, error) {
	resolved, _, err := a.factoryResolveDefaultsWithSources(req)
	if err != nil {
		return FactoryConfig{}, nil, err
	}
	return resolved.Config, a.factoryMissingSettings(resolved.Config), nil
}

// factoryDefaultsRequired answers the fields a draft must state itself, each
// with the sentence a refusal would give it (spec 3 D1). A field is required
// when no layer fills it and preflight would refuse the handoff without it:
// both routes, the target branch when the project's repository has no default
// branch, the expected checks, and native-or-workspace when neither is stated.
//
// A stored default that does not validate leaves the resolved configuration
// empty; the view already reports the spoiled fields with the refusal's reason,
// and a required list built from that empty configuration would name settings
// the project does state, contradicting its own repositories list.
func (a *factoryAPI) factoryDefaultsRequired(res defaultResolution) []FactoryRequiredField {
	required := []FactoryRequiredField{}
	if len(res.problems) > 0 {
		return required
	}
	for _, m := range a.factoryMissingSettings(res.config) {
		reason := m.reason
		// Workspace and checks already name every setting that satisfies them,
		// so neither carries a "; name one in ..." ending.
		if m.field != "workspace" && m.field != "expectedChecks" {
			reason += "; name one in config." + m.field
		}
		required = append(required, FactoryRequiredField{Field: "config." + m.field, Reason: reason})
	}
	return required
}

// factoryDefaultsRepos answers the repositories a draft may target: the
// registered ones repos admits, each with its forge and default branch, and the
// project's intake repository marked.
func (a *factoryAPI) factoryDefaultsRepos(settings ProjectSettings, repos func(string) bool) []FactoryDefaultsRepo {
	intake := strings.TrimSpace(settings.Intake.RepoID)
	out := []FactoryDefaultsRepo{}
	for _, repo := range a.fleet.ws.Repos() {
		// Repos is ordered by id, so the answer reads the same on every call.
		if repos != nil && !repos(repo.ID) {
			continue
		}
		out = append(out, FactoryDefaultsRepo{
			RepoID:        repo.ID,
			Forge:         repo.Forge,
			DefaultBranch: repo.Branch,
			Intake:        repo.ID == intake,
		})
	}
	return out
}

// factoryDefaultsModels answers the models a route may name: every provider the
// configuration holds a key for, with the models discovery advertised and the
// thinking levels each offers — the same data factoryValidateRoutes checks a
// route against, so a route copied from here passes and one that is absent
// fails.
//
// A model configuration that cannot be read is answered with the sentence
// saying so, never as a failure: a client that means to send its own routes
// still can.
func (a *factoryAPI) factoryDefaultsModels(ctx context.Context) ([]FactoryDefaultsModel, string) {
	raw, err := a.fleet.controlCall(ctx, "config/get", nil, false)
	if err != nil {
		return nil, factoryDefaultsModelUnavailable
	}
	var modelConfig factoryModelConfig
	if json.Unmarshal(raw, &modelConfig) != nil {
		return nil, factoryDefaultsModelUnavailable
	}
	providers := make([]string, 0, len(modelConfig.Providers))
	for provider := range modelConfig.Providers {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	models := []FactoryDefaultsModel{}
	for _, provider := range providers {
		if !modelConfig.Providers[provider].HasKey {
			continue
		}
		discovered := modelConfig.Discovered[provider]
		if len(discovered) == 0 {
			// A provider with a key and nothing discovered is listed by its
			// provider half: a route cannot name it, and a client is told why.
			models = append(models, FactoryDefaultsModel{Ref: provider + "/", Note: factoryDefaultsNoModels})
			continue
		}
		for _, model := range discovered {
			ref := provider + "/" + model.ID
			models = append(models, FactoryDefaultsModel{
				Ref:            ref,
				ThinkingLevels: model.ThinkingLevels,
				Default:        ref == modelConfig.Models.Default,
			})
		}
	}
	return models, ""
}

// factoryDefaultProblems names the stored defaults that do not validate, one
// field at a time, so the view can put the sentence under the field at fault.
// Each field is validated in the record it is stored in, so the answer cannot
// drift from what resolution refuses.
func factoryDefaultProblems(d *FactoryDefaults) []string {
	if d == nil {
		return nil
	}
	probes := []struct {
		name  string
		value func() *FactoryDefaults
	}{
		{"maxRounds", func() *FactoryDefaults { return &FactoryDefaults{MaxRounds: d.MaxRounds} }},
		{"maxMerges", func() *FactoryDefaults { return &FactoryDefaults{MaxMerges: d.MaxMerges} }},
		{"ciPollSeconds", func() *FactoryDefaults { return &FactoryDefaults{CIPollSeconds: d.CIPollSeconds} }},
		{"ciWaitSeconds", func() *FactoryDefaults { return &FactoryDefaults{CIWaitSeconds: d.CIWaitSeconds} }},
		{"hostId", func() *FactoryDefaults { return &FactoryDefaults{HostID: d.HostID} }},
		{"implementerRouting", func() *FactoryDefaults { return &FactoryDefaults{ImplementerRouting: d.ImplementerRouting} }},
		{"implementerPool", func() *FactoryDefaults { return &FactoryDefaults{ImplementerPool: d.ImplementerPool} }},
		{"reviewerPool", func() *FactoryDefaults { return &FactoryDefaults{ReviewerPool: d.ReviewerPool} }},
		{"reviewerRouting", func() *FactoryDefaults { return &FactoryDefaults{ReviewerRouting: d.ReviewerRouting} }},
		{"followUpReviewerRouting", func() *FactoryDefaults { return &FactoryDefaults{FollowUpReviewerRouting: d.FollowUpReviewerRouting} }},
		{"expectedChecks", func() *FactoryDefaults { return &FactoryDefaults{ExpectedChecks: d.ExpectedChecks} }},
		{"ocr", func() *FactoryDefaults { return &FactoryDefaults{OCR: d.OCR} }},
		{"escalation", func() *FactoryDefaults { return &FactoryDefaults{Escalation: d.Escalation} }},
	}
	problems := []string{}
	for _, probe := range probes {
		if factoryValidateDefaults(probe.value()) != nil {
			problems = append(problems, probe.name)
		}
	}
	return problems
}

// factoryEffectiveRoute answers one stored route in the canonical
// {model, thinking} shape a client can send back as it is (spec 3 D3).
//
// A route that names a model is answered as it is. The preset era's route names
// a profile instead, and resolves to the model its overrides name for this role
// or, when it names none, to the configuration's current default model, which is
// what the route rules check such a route against. Either preset-era answer is
// marked resolvedFrom: "profile", because the model was resolved now rather
// than frozen in the approval: an approval froze the route, not the model it
// stood for.
//
// An absent route answers nothing, and so does one that resolves to no model at
// all: an entry with an empty model is not a route a client can send. A route
// that names an external agent answers the agent and its options with Model
// empty.
func factoryEffectiveRoute(route json.RawMessage, role string, m factoryModelConfig) *FactoryEffectiveRoute {
	route = factoryUnsetRoute(route)
	if len(route) == 0 {
		return nil
	}
	if agent, ok := factoryAgentRouteOf(route); ok {
		return &FactoryEffectiveRoute{Agent: agent.Agent, Options: agent.Options}
	}
	var read factoryRouteRead
	if json.Unmarshal(route, &read) != nil {
		return nil
	}
	thinking := strings.TrimSpace(read.Thinking)
	if model := strings.TrimSpace(read.Model); model != "" {
		return &FactoryEffectiveRoute{Model: model, Thinking: thinking}
	}
	if strings.TrimSpace(read.Profile) == "" {
		return nil
	}
	model := strings.TrimSpace(read.Overrides[role])
	if model == "" {
		model = strings.TrimSpace(m.Models.Default)
	}
	if model == "" {
		return nil
	}
	return &FactoryEffectiveRoute{Model: model, Thinking: thinking, ResolvedFrom: "profile"}
}

// factoryEffectiveRouting answers both of a configuration's routes in the
// current shape, and nothing at all when neither names a route.
func factoryEffectiveRouting(conf FactoryConfig, m factoryModelConfig) *FactoryEffectiveRouting {
	routing := &FactoryEffectiveRouting{
		Implementer:      factoryEffectiveRoute(conf.ImplementerRouting, "implementer", m),
		Reviewer:         factoryEffectiveRoute(conf.ReviewerRouting, "reviewer", m),
		FollowUpReviewer: factoryEffectiveRoute(conf.FollowUpReviewerRouting, "reviewer", m),
	}
	if routing.Implementer == nil && routing.Reviewer == nil && routing.FollowUpReviewer == nil {
		return nil
	}
	return routing
}

// factoryRouteNeedsDefaultModel reports whether a route can only be answered
// from the configuration's default model: a preset-era route that names no
// model of its own for this role. It is what lets a get view skip the control
// round trip entirely for an item whose routes name their models.
func factoryRouteNeedsDefaultModel(route json.RawMessage, role string) bool {
	route = factoryUnsetRoute(route)
	if len(route) == 0 {
		return false
	}
	var read factoryRouteRead
	if json.Unmarshal(route, &read) != nil {
		return false
	}
	if strings.TrimSpace(read.Model) != "" {
		return false
	}
	return strings.TrimSpace(read.Profile) != "" && strings.TrimSpace(read.Overrides[role]) == ""
}

// EffectiveRouting answers an item's two routes in the shape the tools take,
// from the configuration in force: the latest approval's once the item is
// approved, and the draft's before that (factory-authoring 3 D3).
//
// It is computed on read and never journalled, so the stored configuration
// keeps its bytes and an approval or a replay is untouched. The model
// configuration is read only when a preset-era route needs the default model,
// so an item whose routes name their models costs no control round trip.
func (a *factoryAPI) EffectiveRouting(item FactoryItem) *FactoryEffectiveRouting {
	conf := item.Draft.Config
	if len(item.Approvals) > 0 {
		conf = item.Approvals[len(item.Approvals)-1].Config
	}
	var m factoryModelConfig
	if a != nil && a.fleet != nil &&
		(factoryRouteNeedsDefaultModel(conf.ImplementerRouting, "implementer") ||
			factoryRouteNeedsDefaultModel(conf.ReviewerRouting, "reviewer") ||
			factoryRouteNeedsDefaultModel(conf.FollowUpReviewerRouting, "reviewer")) {
		ctx, cancel := context.WithTimeout(context.Background(), factoryEffectiveRoutingTimeout)
		defer cancel()
		if raw, err := a.fleet.controlCall(ctx, "config/get", nil, false); err == nil {
			_ = json.Unmarshal(raw, &m)
		}
	}
	return factoryEffectiveRouting(conf, m)
}

// factoryEffectiveRoutingReader is what the get views need of the factory
// service to answer an item's routes in the current shape. It is asked of the
// concrete API for the same reason factoryListAllReader is: a transport that
// only serves the journal routes — and every fake that stands in for one —
// keeps implementing FactoryAPI unchanged, and answers no effectiveRouting.
type factoryEffectiveRoutingReader interface {
	EffectiveRouting(FactoryItem) *FactoryEffectiveRouting
}

// factoryDefaultsReader is what the defaults surface needs of the factory
// service: one answer, from one function, for both the tool and the route.
type factoryDefaultsReader interface {
	Defaults(ctx context.Context, root string, repos func(string) bool) (FactoryDefaultsView, error)
}
