package bridge

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

// factoryResolveDefaults applies the project's defaults to a handoff.
//
// Resolution has two precedence levels, and the handoff wins over both. Each
// level only fills a field the levels above it left unset, so a value the
// handoff states itself is never rewritten:
//
//  1. the project's factory defaults (FactoryDefaults), which cover every
//     inheritable factory field;
//  2. the project's agent defaults (ProjectSettings.Workspace and the routing
//     profile in ProjectSettings.Routing), which apply to exactly three
//     fields: the workspace, the implementer's routing and the reviewer's
//     routing.
//
// Both levels are read from one snapshot of the project's settings, and
// existing normalisation and validation then run on the result unchanged.
//
// The project is the one the handoff names, because a valid handoff always
// names a registered, trusted root and the handoff is the primary place
// configuration is selected. The repository's intake project is consulted only
// when the handoff names no root, and then only to choose which defaults are
// read: that fallback never writes a root into the configuration, and a
// rootless handoff is rejected by preflight before any work item exists.
//
// The defaults are validated again here, even though they were validated when
// they were written: a workspace file can be written by an older binary that
// does not know the field, or edited by hand. A default that is invalid on its
// own is an error naming the project's defaults as the source, never a silent
// fallback to the handoff's own values.
//
// The only cross-source conflict — a default workspace against a handoff that
// asks for a native run — is reported with both sources. A handoff that sets
// both fields itself is a handoff-internal conflict and is left to
// factoryNormalize, because the project's defaults are not involved.
//
// The retry path never calls this function: a retry replacement is an
// explicit, operator-authored configuration and is taken as written.
func (a *factoryAPI) factoryResolveDefaults(req FactoryCreate) (FactoryCreate, error) {
	resolved, _, err := a.factoryResolveDefaultsWithSources(req)
	return resolved, err
}

// factoryResolveDefaultsWithSources is factoryResolveDefaults with, for each
// inheritable field, the layer that filled it: the request itself, the
// project's factory defaults, the project's agent defaults, or nothing at all
// (factorySourceUnset).
//
// It is the one resolver: factoryResolveDefaults is this function with the map
// dropped, so the value a dry run reports and the value a real call stores
// cannot disagree. The map is keyed by the field's JSON name, because it is a
// wire answer (a dry run answers it) and because plan 4's defaults surface
// reads the same names.
//
// The sources are derived from the layers' own effects rather than recorded at
// each fill site: a layer's contribution is exactly the fields that were unset
// before it ran and are set after, so wrapping the two merge steps in a before
// and after comparison cannot drift from what they do. A field the request
// states is `request` even when a layer would also have supplied it, because
// resolution never rewrites a stated value.
func (a *factoryAPI) factoryResolveDefaultsWithSources(req FactoryCreate) (FactoryCreate, map[string]string, error) {
	// A route the request wrote as JSON null states no route, so it inherits
	// exactly as an omitted one does. req is a copy, so the request the
	// journal hashed for a replay keeps its own bytes.
	req.Config.ImplementerRouting = factoryUnsetRoute(req.Config.ImplementerRouting)
	req.Config.ReviewerRouting = factoryUnsetRoute(req.Config.ReviewerRouting)
	req.Config.FollowUpReviewerRouting = factoryUnsetRoute(req.Config.FollowUpReviewerRouting)
	// A handoff or a draft edit cannot say it follows a default: the field is
	// true only when this daemon left the role open to the default. Clear
	// whatever came in before the layers below decide.
	req.Config.ImplementerFollows = false
	req.Config.ReviewerFollows = false
	// What the request states itself, recorded once, before any layer runs.
	sources := factoryRequestSources(req.Config)
	if a == nil || a.fleet == nil || a.fleet.ws == nil {
		return req, sources, nil
	}
	root := req.Config.ProjectRoot
	if root == "" {
		// Defensive only: this chooses which defaults are consulted for a
		// handoff that preflight is about to reject. It never supplies a root.
		root = a.fleet.ws.ProjectRootByRepo(req.Config.RepoID)
	}
	if root == "" {
		return req, sources, nil
	}
	// One read of the settings serves both precedence levels, so resolution
	// never mixes a factory default from one snapshot with an agent default
	// from another.
	settings := a.fleet.ws.ProjectSettingsFor(root)
	defaults := settings.FactoryDefaults
	if defaults != nil {
		if err := factoryValidateDefaults(defaults); err != nil {
			// A default that is invalid on its own is refused here, before any
			// handoff field is read. The validator's own sentence is the
			// reason: it is bridge-authored and names the offending field. The
			// root is not, because it is a filesystem path, so it goes to the
			// log with the request id instead.
			slog.Default().Warn("webbridge: project factory defaults are invalid",
				"request", req.RequestID, "root", root, "err", err)
			return FactoryCreate{}, nil, factoryConfigRefusal("config", "project factory defaults are invalid: "+err.Error(), err)
		}
		// The only cross-source conflict is a project default workspace
		// against a handoff that asks for a native run. Native is the only
		// non-inheritable field that can collide with an inheritable one, so
		// it is the only conflict resolution has to report. A handoff that
		// sets both itself is a handoff-internal conflict: the project's
		// defaults are not involved, and factoryNormalize stays responsible
		// for it unchanged. The check runs before the lower level's workspace
		// fallback, which a native handoff suppresses rather than conflicts
		// with.
		if req.Config.Native && req.Config.Workspace == "" && defaults.Workspace != "" {
			// Both sources are named, because the handoff alone cannot be
			// fixed without knowing the workspace came from the project. The
			// root is not named: it is the path of the project the caller is
			// already creating in.
			return FactoryCreate{}, nil, factoryInputRefusal("config.workspace",
				"factory configuration conflict: workspace and native are mutually exclusive (project defaults set workspace; handoff sets native)")
		}
		before := req.Config
		req.Config = factoryMergeDefaults(req.Config, defaults)
		factoryRecordFilledSources(sources, before, req.Config, factorySourceProjectFactoryDefaults)
	}
	before := req.Config
	req.Config = factoryApplyProjectAgentDefaults(req.Config, settings)
	factoryRecordFilledSources(sources, before, req.Config, factorySourceProjectAgentDefaults)
	before = req.Config
	var hostErr error
	req.Config, hostErr = a.factoryApplyHostDefaultPools(req.Config)
	if hostErr != nil {
		// An unreadable host settings file is not "no host default": silently
		// dropping the layer would leave the item permanently not following.
		return FactoryCreate{}, nil, hostErr
	}
	factoryRecordFilledSources(sources, before, req.Config, factorySourceHostDefaults)
	return req, sources, nil
}

// factoryApplyHostDefaultPools fills a role the handoff and the project's
// defaults both left open from the host's default pools, and marks the role as
// following the default (model groups G5, G6). It marks the role following
// even when the host names no default pool, so a host default added later
// reaches the item.
func (a *factoryAPI) factoryApplyHostDefaultPools(c FactoryConfig) (FactoryConfig, error) {
	if a == nil || a.store == nil {
		return c, nil
	}
	settings, _, err := a.store.HostSettings()
	if err != nil {
		// The read failure is passed through rather than read as "no host
		// default": the store is unavailable or its settings file is corrupt,
		// and resolution must not answer as though the host named nothing.
		return FactoryConfig{}, fmt.Errorf("%w: host settings unavailable: %w", ErrFactoryUnavailable, err)
	}
	if c.ImplementerPool == "" && len(c.ImplementerRouting) == 0 {
		c.ImplementerFollows = true
		if settings.DefaultImplementerPool != "" {
			c.ImplementerPool = settings.DefaultImplementerPool
		}
	}
	if c.ReviewerPool == "" && len(c.ReviewerRouting) == 0 && len(c.FollowUpReviewerRouting) == 0 {
		c.ReviewerFollows = true
		if settings.DefaultReviewerPool != "" {
			c.ReviewerPool = settings.DefaultReviewerPool
		}
	}
	return c, nil
}

// The layers a resolved configuration field can come from. They are wire
// values: a dry run reports them, so their spelling is part of the answer.
const (
	factorySourceRequest                = "request"
	factorySourceProjectFactoryDefaults = "projectFactoryDefaults"
	factorySourceProjectAgentDefaults   = "projectAgentDefaults"
	factorySourceHostDefaults           = "hostDefaults"
	factorySourceUnset                  = "unset"
)

// factoryInheritableFields names every field resolution can fill, by its JSON
// name, with the test for whether a configuration states it. The test is the
// same per-type "unset" rule the merge layers apply (§4.3): an empty string, a
// zero int, a nil or zero-length raw message, and a nil check list. Native is
// not here because it is non-inheritable: resolution never fills it, so its
// source is always the request's own.
//
// The order is the order a source map reads in, and it is fixed so an answer
// is deterministic.
var factoryInheritableFields = []struct {
	name string
	set  func(FactoryConfig) bool
}{
	{"targetBranch", func(c FactoryConfig) bool { return c.TargetBranch != "" }},
	{"workspace", func(c FactoryConfig) bool { return c.Workspace != "" }},
	{"hostId", func(c FactoryConfig) bool { return c.HostID != "" }},
	{"implementerRouting", func(c FactoryConfig) bool { return len(c.ImplementerRouting) != 0 }},
	{"implementerPool", func(c FactoryConfig) bool { return c.ImplementerPool != "" }},
	{"reviewerPool", func(c FactoryConfig) bool { return c.ReviewerPool != "" }},
	{"reviewerRouting", func(c FactoryConfig) bool { return len(c.ReviewerRouting) != 0 }},
	{"followUpReviewerRouting", func(c FactoryConfig) bool { return len(c.FollowUpReviewerRouting) != 0 }},
	{"reviewerInstructions", func(c FactoryConfig) bool { return c.ReviewerInstructions != "" }},
	{"expectedChecks", func(c FactoryConfig) bool { return c.ExpectedChecks != nil }},
	{"maxRounds", func(c FactoryConfig) bool { return c.MaxRounds != 0 }},
	{"maxMerges", func(c FactoryConfig) bool { return c.MaxMerges != 0 }},
	{"ciPollSeconds", func(c FactoryConfig) bool { return c.CIPollSeconds != 0 }},
	{"ciWaitSeconds", func(c FactoryConfig) bool { return c.CIWaitSeconds != 0 }},
	{"prePublishProfile", func(c FactoryConfig) bool { return c.PrePublishProfile != "" }},
	{"ocr", func(c FactoryConfig) bool { return c.OCR != nil }},
	{"escalation", func(c FactoryConfig) bool { return c.Escalation != nil }},
}

// factoryRequestSources answers, for every inheritable field, whether the
// request states it: `request` when it does and `unset` when nobody has stated
// it yet. The layers below replace `unset` with their own name when they fill
// a field, and never replace `request`, because resolution never rewrites a
// value the request stated.
func factoryRequestSources(c FactoryConfig) map[string]string {
	sources := make(map[string]string, len(factoryInheritableFields))
	for _, field := range factoryInheritableFields {
		if field.set(c) {
			sources[field.name] = factorySourceRequest
		} else {
			sources[field.name] = factorySourceUnset
		}
	}
	return sources
}

// factoryRecordFilledSources records the fields one layer filled: those that
// were unset before it ran and are set after. It is what keeps the answer
// honest without a second copy of the layers' rules — a field the layer left
// alone is not attributed to it, and a field the request stated keeps `request`.
func factoryRecordFilledSources(sources map[string]string, before, after FactoryConfig, source string) {
	for _, field := range factoryInheritableFields {
		if field.set(before) || !field.set(after) {
			continue
		}
		sources[field.name] = source
	}
}

// factoryApplyProjectAgentDefaults is resolution's lower precedence level: it
// fills the three fields a project's agent settings cover — the workspace, the
// implementer's routing and the reviewer's routing — where the handoff and the
// project's factory defaults both left them unset.
//
// An explicit native handoff suppresses the workspace fallback instead of
// conflicting with it: native and a workspace are mutually exclusive, so
// inheriting a project workspace into a native run would turn a valid handoff
// into an invalid one. The fallback is the only direction the suppression
// runs: the backend never infers native from an empty project workspace, so a
// project with none leaves the handoff exactly as it was.
//
// The routing fallback is the project's own route and nothing else: the
// {model, thinking} pair its agent settings select, restated in the canonical
// shape so unknown keys the stored message carries do not travel with it. The
// project's per-role overrides belong to its interactive agents, not to this
// run, and an explicit factory or handoff route is never rewritten. A project
// with no usable route contributes no fallback at all, and the stored routing
// message is only ever read.
func factoryApplyProjectAgentDefaults(c FactoryConfig, ps ProjectSettings) FactoryConfig {
	// The subagent overrides are not among the fields this level fills: the
	// project's factory defaults state them with pointer fields, and the
	// draft keeps only what it states itself. Both are carried here exactly
	// as the handoff wrote them, so resolution still has the original
	// overrides and their absence, not a copy of a resolved value.
	if !c.Native && c.Workspace == "" {
		c.Workspace = ps.Workspace
	}
	// A role the handoff and the project's factory defaults both left open
	// follows the default (G6), whatever fills it at this layer — the
	// project's agent routing included. Marking it before the route is filled
	// keeps the flag independent of whether a FactoryDefaults record exists,
	// and of whether the host names a default pool at all.
	if c.ImplementerPool == "" && len(c.ImplementerRouting) == 0 {
		c.ImplementerFollows = true
	}
	if c.ReviewerPool == "" && len(c.ReviewerRouting) == 0 && len(c.FollowUpReviewerRouting) == 0 {
		c.ReviewerFollows = true
	}
	route := factoryProjectRouting(ps.Routing)
	if len(c.ImplementerRouting) == 0 && c.ImplementerPool == "" {
		// A configuration that selects an implementer pool states no pinned
		// implementer route, and a project's routing fallback must not supply
		// one: a pool plus a pinned route is refused as ambiguous, so filling it
		// here would turn a valid pool draft into one that cannot be approved.
		c.ImplementerRouting = route
	}
	if len(c.ReviewerRouting) == 0 {
		c.ReviewerRouting = route
	}
	var defaultsImplementer, defaultsReviewer, defaultsFollowUpReviewer json.RawMessage
	if ps.FactoryDefaults != nil {
		defaultsImplementer, defaultsReviewer, defaultsFollowUpReviewer = ps.FactoryDefaults.ImplementerRouting, ps.FactoryDefaults.ReviewerRouting, ps.FactoryDefaults.FollowUpReviewerRouting
	}
	c.ImplementerRouting = factoryRouteInheritingModel(c.ImplementerRouting, route, defaultsImplementer)
	c.ReviewerRouting = factoryRouteInheritingModel(c.ReviewerRouting, route, defaultsReviewer)
	c.FollowUpReviewerRouting = factoryRouteInheritingModel(c.FollowUpReviewerRouting, route, defaultsFollowUpReviewer)
	return c
}

// factoryRouteInheritingModel fills the model of a route that names a thinking
// level and no model, from the project's own routes: the route its agent
// settings select first, then the matching route in its factory defaults.
//
// A thinking-only route is what the working-draft editor produces from a
// separate effort field, and what a person means by "keep the model, raise the
// effort". Resolving it here rather than in the editor is what makes the
// conversion and a typed handoff agree: both resolve through this function.
// A route that names a model, names no thinking level, or finds no project
// model to inherit is returned unchanged, and so is a non-object route: none of
// them asks for inheritance, and none is rewritten.
func factoryRouteInheritingModel(route, projectRoute, defaultRoute json.RawMessage) json.RawMessage {
	if len(route) == 0 {
		return route
	}
	if _, isAgent := factoryAgentRouteOf(route); isAgent {
		// An agent route names no model to inherit: it is returned unchanged.
		return route
	}
	var read factoryRouteRead
	if json.Unmarshal(route, &read) != nil || strings.TrimSpace(read.Model) != "" || strings.TrimSpace(read.Thinking) == "" {
		return route
	}
	for _, candidate := range []json.RawMessage{projectRoute, defaultRoute} {
		var project factoryRouteRead
		if json.Unmarshal(candidate, &project) != nil {
			continue
		}
		if model := strings.TrimSpace(project.Model); model != "" {
			return factoryModelRouting(model, read.Thinking)
		}
	}
	return route
}

// factoryProjectRouting reads the route a project's agent settings select, or
// nil when they select none.
//
// Routing is stored as raw JSON, so an absent, null, malformed or routeless
// message all read as "none": the fallback contributes nothing rather than
// guessing, and nothing is ever written back to the stored message. A record
// written before direct models stores a preset profile instead of a model; it
// is carried through as the route it is, because the route rules still resolve
// a profile to the configuration's default model.
func factoryProjectRouting(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var route factoryRouteRead
	if err := json.Unmarshal(raw, &route); err != nil {
		return nil
	}
	if model := strings.TrimSpace(route.Model); model != "" {
		return factoryModelRouting(model, route.Thinking)
	}
	if profile := strings.TrimSpace(route.Profile); profile != "" {
		return factoryProfileRouting(profile)
	}
	return nil
}

// factoryMergeDefaults is resolution's upper precedence level: it applies a
// project's factory defaults to a handoff's configuration. The handoff wins
// for every field it sets; "unset" is per-type, as the specification's §4.3
// defines it: an empty string, a zero int, a nil or zero-length raw message,
// and a nil check list. A non-nil empty check list is an explicit choice and
// survives. Native is not among these fields: it is non-inheritable, so the
// handoff's value is the only one that can be in effect when the lower level
// (factoryApplyProjectAgentDefaults) decides whether to suppress its workspace
// fallback.
//
// The defaults are never mutated: the inherited check list is copied rather
// than aliased.
func factoryMergeDefaults(c FactoryConfig, d *FactoryDefaults) FactoryConfig {
	if d == nil {
		return c
	}
	if c.TargetBranch == "" {
		c.TargetBranch = d.TargetBranch
	}
	if c.Workspace == "" {
		c.Workspace = d.Workspace
	}
	if c.HostID == "" {
		c.HostID = d.HostID
	}
	if c.ImplementerPool == "" && len(c.ImplementerRouting) == 0 {
		// The handoff left the implementer open, so it follows the default.
		c.ImplementerFollows = true
		// An implementer default pool fills only when the handoff states
		// neither a pool nor a route; the pool wins over a default route
		// below, which is left unset in the answer when the pool is taken
		// (priority routing R12).
		c.ImplementerPool = d.ImplementerPool
	}
	if len(c.ImplementerRouting) == 0 && c.ImplementerPool == "" {
		c.ImplementerRouting = d.ImplementerRouting
	}
	if c.ReviewerPool == "" && len(c.ReviewerRouting) == 0 && len(c.FollowUpReviewerRouting) == 0 {
		// The handoff left the reviewer open, so it follows the default.
		c.ReviewerFollows = true
		// A reviewer default pool fills only when the handoff states no pool,
		// no reviewer route and no follow-up reviewer route (priority routing
		// R12).
		c.ReviewerPool = d.ReviewerPool
	}
	if len(c.ReviewerRouting) == 0 {
		c.ReviewerRouting = d.ReviewerRouting
	}
	if len(c.FollowUpReviewerRouting) == 0 {
		c.FollowUpReviewerRouting = d.FollowUpReviewerRouting
	}
	if c.ReviewerInstructions == "" {
		c.ReviewerInstructions = d.ReviewerInstructions
	}
	if c.ExpectedChecks == nil {
		// make, not append, so an inherited empty list stays non-nil.
		if d.ExpectedChecks != nil {
			c.ExpectedChecks = make([]FactoryCheckKey, len(d.ExpectedChecks))
			copy(c.ExpectedChecks, d.ExpectedChecks)
		}
	}
	if c.MaxRounds == 0 {
		c.MaxRounds = d.MaxRounds
	}
	if c.MaxMerges == 0 {
		c.MaxMerges = d.MaxMerges
	}
	if c.CIPollSeconds == 0 {
		c.CIPollSeconds = d.CIPollSeconds
	}
	if c.CIWaitSeconds == 0 {
		c.CIWaitSeconds = d.CIWaitSeconds
	}
	if c.PrePublishProfile == "" {
		c.PrePublishProfile = d.PrePublishProfile
	}
	if c.OCR == nil && d.OCR != nil {
		// A default states a mode and a profile only; a descriptor is resolved
		// from the host for the handoff, never inherited as authority.
		inherited := *d.OCR
		inherited.Digest, inherited.Origin, inherited.Model, inherited.Version = "", "", "", ""
		c.OCR = &inherited
	}
	if c.Escalation == nil && d.Escalation != nil {
		inherited := *d.Escalation
		c.Escalation = &inherited
	}
	// The subagent overrides are resolved per role and per field, not copied:
	// the handoff keeps only the overrides it stated, and the project's
	// overrides stay on the defaults where resolution reads them. Copying
	// either direction would collapse "inherit" into a value, which is what
	// lets a draft follow a changed default while its own override stays
	// fixed. Both fields are therefore carried unchanged, and
	// factoryResolveSubagents is the resolution.
	return c
}

// factorySubagentRuntime is the Marshal side of the inheritance chain: the
// child settings a session reports, and the digest of the config and route
// inputs they were derived from. It is read from the session's status JSON —
// the bridge never imports the agent side — and an absent report is nil, which
// contributes nothing to resolution.
type factorySubagentRuntime struct {
	// Settings is whether the session advertises per-session child settings.
	// A session that reports defaults but not the capability cannot be made to
	// enforce an override, so an override that demands one is unsupported.
	Settings    bool
	Enabled     bool
	Model       string
	Concurrency int
	Digest      string
}

// The sources a resolved field can come from, most specific first. They are
// part of the result: they are how a reviewer tells an inherited value from a
// stated one, and how the approval proves what it froze.
const (
	factorySubagentSourceItem    = "item"
	factorySubagentSourceProject = "project"
	factorySubagentSourceRuntime = "runtime"
)

// factorySubagentResolution is one role's resolved settings and, per field,
// the source it came from. A field no source states is empty and holds its
// zero value, which is exactly what an approval journalled before subagent
// settings existed records.
type factorySubagentResolution struct {
	Settings          FactorySubagentSettings
	EnabledSource     string
	ModelSource       string
	ConcurrencySource string
}

// factoryResolveSubagentRole resolves one role's settings: the item's
// override, then the project's, then the session's reported default. Each
// field resolves on its own, so a draft that states only a model still
// inherits enablement and concurrency.
//
// An override is a pointer, so an explicit false and an explicit empty model
// are values, not absences: they win over every source below them.
func factoryResolveSubagentRole(item, project *FactorySubagentOverrides, rt *factorySubagentRuntime) factorySubagentResolution {
	var out factorySubagentResolution
	for _, level := range []struct {
		overrides *FactorySubagentOverrides
		source    string
	}{
		{item, factorySubagentSourceItem},
		{project, factorySubagentSourceProject},
	} {
		if level.overrides == nil {
			continue
		}
		if out.EnabledSource == "" && level.overrides.Enabled != nil {
			out.Settings.Enabled = *level.overrides.Enabled
			out.EnabledSource = level.source
		}
		if out.ModelSource == "" && level.overrides.Model != nil {
			out.Settings.Model = *level.overrides.Model
			out.ModelSource = level.source
		}
		if out.ConcurrencySource == "" && level.overrides.Concurrency != nil {
			out.Settings.Concurrency = *level.overrides.Concurrency
			out.ConcurrencySource = level.source
		}
	}
	if rt != nil {
		if out.EnabledSource == "" {
			out.Settings.Enabled = rt.Enabled
			out.EnabledSource = factorySubagentSourceRuntime
		}
		if out.ModelSource == "" {
			out.Settings.Model = rt.Model
			out.ModelSource = factorySubagentSourceRuntime
		}
		if out.ConcurrencySource == "" {
			out.Settings.Concurrency = rt.Concurrency
			out.ConcurrencySource = factorySubagentSourceRuntime
		}
	}
	return out
}

// factoryResolveSubagents resolves both roles of a draft against the project's
// factory defaults and the session's reported defaults. It is the only place
// the chain is applied, so a draft view and an approval resolve the same way;
// it reads the stored overrides and never writes the draft.
func factoryResolveSubagents(c FactoryConfig, d *FactoryDefaults, rt *factorySubagentRuntime) (implementer, reviewer factorySubagentResolution) {
	var projectImplementer, projectReviewer *FactorySubagentOverrides
	if d != nil {
		projectImplementer, projectReviewer = d.ImplementerSubagents, d.ReviewerSubagents
	}
	return factoryResolveSubagentRole(c.ImplementerSubagents, projectImplementer, rt),
		factoryResolveSubagentRole(c.ReviewerSubagents, projectReviewer, rt)
}

// factorySubagentOverridesPresent reports whether one role's overrides state
// anything at all.
func factorySubagentOverridesPresent(o *FactorySubagentOverrides) bool {
	return o != nil && (o.Enabled != nil || o.Model != nil || o.Concurrency != nil)
}

// factorySubagentEnforcement reports whether an approval is asking the runtime
// to enforce subagent settings. A project default that states an override
// demands it just as a draft override does, because the run inherits it.
func factorySubagentEnforcement(c FactoryConfig, d *FactoryDefaults) bool {
	if factorySubagentOverridesPresent(c.ImplementerSubagents) || factorySubagentOverridesPresent(c.ReviewerSubagents) {
		return true
	}
	return d != nil && (factorySubagentOverridesPresent(d.ImplementerSubagents) || factorySubagentOverridesPresent(d.ReviewerSubagents))
}

// The cap a session enforces on agent.run children in flight. A snapshot
// outside this range is refused at approval rather than clamped: a silently
// reduced cap is not the setting the operator approved.
const (
	factorySubagentMinConcurrency = 1
	factorySubagentMaxConcurrency = 8
)

// factorySubagentConcurrencySupported reports whether a resolved concurrency
// is one a session can enforce. Zero means "no snapshot" and is allowed only
// where nothing is being enforced; a cap is validated, never clamped.
func factorySubagentConcurrencySupported(n int) bool {
	return n >= factorySubagentMinConcurrency && n <= factorySubagentMaxConcurrency
}

// factoryAnswersRecommendation reports whether a project lets the factory
// answer a worker's question with the worker's own in-scope recommendation
// (factory reliability finding 9). Nil is on: a project that says nothing gets
// the behaviour, and an explicit false is the project turning it off.
func factoryAnswersRecommendation(d *FactoryDefaults) bool {
	return d == nil || d.AutoAnswerRecommendation == nil || *d.AutoAnswerRecommendation
}

// factoryAutoSettle reports whether a project lets the factory run one automatic
// "Check again" before a recovery decision waits on a person. Nil is on: a
// project that says nothing gets the behaviour, and an explicit false turns it
// off.
func factoryAutoSettle(d *FactoryDefaults) bool {
	return d == nil || d.AutoSettle == nil || *d.AutoSettle
}

// factoryValidateDefaults checks a project's factory defaults on their own.
// It covers the parts of factoryNormalize that do not depend on a handoff:
// the limits, the local-host rule, and every expected check's identity.
//
// It never fills anything in. A zero limit means "unset" and stays unset, so
// a handoff can inherit it; the built-in limits are applied later, to the
// merged configuration.
//
// The checks run in a fixed order so the error is deterministic.
func factoryValidateDefaults(d *FactoryDefaults) error {
	if d == nil {
		return nil
	}
	if d.MaxRounds < 0 {
		return fmt.Errorf("factory defaults: maxRounds must not be negative")
	}
	if d.MaxMerges < 0 {
		return fmt.Errorf("factory defaults: maxMerges must not be negative")
	}
	if d.CIPollSeconds < 0 {
		return fmt.Errorf("factory defaults: ciPollSeconds must not be negative")
	}
	if d.CIWaitSeconds < 0 {
		return fmt.Errorf("factory defaults: ciWaitSeconds must not be negative")
	}
	if d.ScheduleConcurrency < 0 || d.ScheduleConcurrency > factoryScheduleConcurrencyMax {
		// Zero is "unset" and keeps the documented default; a value outside
		// 1..factoryScheduleConcurrencyMax is refused rather than clamped,
		// because a silently reduced pool is not the setting the operator
		// chose (factory concurrent schedule D1).
		return fmt.Errorf("factory defaults: scheduleConcurrency must be between 1 and %d, got %d", factoryScheduleConcurrencyMax, d.ScheduleConcurrency)
	}
	if d.HostID != "" && d.HostID != "local" && d.HostID != factoryHostAny {
		return fmt.Errorf("factory defaults: hostId must be local or any, got %q", d.HostID)
	}
	if d.ImplementerPool != "" && strings.TrimSpace(d.ImplementerPool) != d.ImplementerPool {
		return fmt.Errorf("factory defaults: implementerPool must not have surrounding white space")
	}
	if d.ReviewerPool != "" && strings.TrimSpace(d.ReviewerPool) != d.ReviewerPool {
		return fmt.Errorf("factory defaults: reviewerPool must not have surrounding white space")
	}
	for n, route := range []json.RawMessage{d.ImplementerRouting, d.ReviewerRouting, d.FollowUpReviewerRouting} {
		if err := factoryValidateDefaultRoute(route); err != nil {
			return fmt.Errorf("factory defaults: routing[%d] %v", n, err)
		}
	}
	if d.PrePublishProfile != "" {
		if err := factoryValidatePrePublishProfileName(d.PrePublishProfile); err != nil {
			return fmt.Errorf("factory defaults: %v", err)
		}
	}
	for n, k := range d.ExpectedChecks {
		// Duplicated from factoryNormalize deliberately: that function is
		// untouched by this slice, so the rule is not extracted from it.
		if k.Name == "" || (k.Kind != "check_run" && k.Kind != "commit_status") || (k.Kind == "check_run" && k.AppID <= 0) || (k.Kind == "commit_status" && k.AppID != 0) {
			return fmt.Errorf("factory defaults: expectedChecks[%d] has an invalid check identity", n)
		}
	}
	if len(d.ChecksNotWaited) > 50 {
		return fmt.Errorf("factory defaults: checksNotWaited must not have more than 50 entries, got %d", len(d.ChecksNotWaited))
	}
	for n, k := range d.ChecksNotWaited {
		if k.Name == "" || (k.Kind != "check_run" && k.Kind != "commit_status") || (k.Kind == "check_run" && k.AppID <= 0) || (k.Kind == "commit_status" && k.AppID != 0) {
			return fmt.Errorf("factory defaults: checksNotWaited[%d] has an invalid check identity", n)
		}
	}
	if err := factoryValidateOCRDefault(d.OCR); err != nil {
		return fmt.Errorf("factory defaults: ocr %v", err)
	}
	if e := d.Escalation; e != nil {
		if e.Rounds < 0 {
			return fmt.Errorf("factory defaults: escalation rounds must not be negative")
		}
		if e.FallbackRounds < 0 {
			return fmt.Errorf("factory defaults: escalation fallbackRounds must not be negative")
		}
		if len(e.ImplementerFallback) != 0 {
			if err := factoryValidateDefaultRoute(e.ImplementerFallback); err != nil {
				return fmt.Errorf("factory defaults: escalation implementerFallback %v", err)
			}
		}
	}
	return nil
}

// factoryValidateDefaultRoute checks a routing default on its own, without the
// model configuration a preflight would consult: it is a shape and spelling
// check, not a resolution. An unset route is fine, and so is the preset-era
// profile a defaults record written before direct models still carries — the
// route rules resolve it at preflight against the configuration's default
// model, which a defaults record alone cannot know.
func factoryValidateDefaultRoute(route json.RawMessage) error {
	if len(route) == 0 {
		return nil
	}
	if _, isAgent := factoryAgentRouteOf(route); isAgent {
		// A project default or an escalation fallback names a model; an
		// external agent is chosen on the work item.
		return fmt.Errorf("must name a model; an external agent is chosen on the work item")
	}
	var read factoryRouteRead
	if err := json.Unmarshal(route, &read); err != nil {
		return fmt.Errorf("must be a routing object")
	}
	model := strings.TrimSpace(read.Model)
	if model == "" {
		// A thinking-only route is completed from the project's own model by
		// resolution, so it is valid on its own; a route that states nothing
		// usable is not.
		if strings.TrimSpace(read.Thinking) != "" || strings.TrimSpace(read.Profile) != "" {
			return nil
		}
		return fmt.Errorf("must name a model or a profile")
	}
	if _, _, ok := parseBridgeModelRef(model); !ok {
		return fmt.Errorf("model %q is not a canonical \"<provider>/<model>\" reference", model)
	}
	if !factoryThinkingValid(strings.TrimSpace(read.Thinking)) {
		return fmt.Errorf("thinking level %q must not contain whitespace", read.Thinking)
	}
	return nil
}
