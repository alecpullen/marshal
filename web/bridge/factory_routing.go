package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// factoryRouteSelection reports which of the two routes a retry command
// replaces. The routes are independent: one may change without the other.
//
// A route that is not named is inherited from the latest approval, byte for
// byte. A route that is named replaces the previous route wholesale, so any
// per-role override the previous routing object carried is dropped with it:
// the operator re-stated the route.
type factoryRouteSelection struct {
	implementer    json.RawMessage
	reviewer       json.RawMessage
	hasImplementer bool
	hasReviewer    bool
}

// factoryRouteBinding is one role's binding inside a routing profile, as the
// route rules read it. It carries the custom agent as well as the preset
// because a role bound to an agent alone is bound: the agent's
// EffectiveBinding says so, and a reader that ignored the name would fall
// through to the implementer's preset and check a preset the role never runs.
type factoryRouteBinding struct {
	Preset      string `json:"preset"`
	CustomAgent string `json:"customAgent"`
}

// bound reports whether the binding binds anything, which is what
// EffectiveBinding tests: a role with neither a preset nor a custom agent is
// unbound and falls through to the implementer.
func (b factoryRouteBinding) bound() bool {
	return b.Preset != "" || b.CustomAgent != ""
}

// factoryRoutePreset is a model preset as the route rules read it.
type factoryRoutePreset struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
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
// with: the role's approved route, with the worker's role named.
//
// A session's turns resolve a role of the engine's choosing, by task class: an
// editing turn the implementer, a question turn (every turn of a read-only
// reviewer) the repo scout. A profile that binds those roles itself, as the
// implicit default profile does for every role, leaves the approved route's
// binding for the worker's own role unused, whichever other roles the route
// overrides. Naming the role asks the engine to run the session's turns on
// that role's binding, which is the one the route was approved for and
// validated against (factoryValidateRoutes). A route that is not an object, or
// absent, is returned as it is: nothing was approved to name a role in.
func factoryWorkerRoute(route json.RawMessage, role string) json.RawMessage {
	route = factoryUnsetRoute(route)
	if len(route) == 0 || (role != "implementer" && role != "reviewer") {
		return route
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(route, &fields) != nil || fields == nil {
		return route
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

// factoryApprovedRoute is the route an approval froze for one worker role.
func factoryApprovedRoute(conf FactoryConfig, role string) json.RawMessage {
	if role == "reviewer" {
		return conf.ReviewerRouting
	}
	return conf.ImplementerRouting
}

// factoryImplicitDefaultBindings synthesises the profile a configuration's
// default names but does not store: every role bound to the active preset, or
// — when no preset is active — to the only preset there is. That is the
// profile the agent builds for the same default, so naming it validates here.
//
// It reports false when the name is not the default, or when no preset can be
// determined, which leaves the caller's "unknown profile" refusal to report
// it: a default that cannot be resolved names no profile at all.
func factoryImplicitDefaultBindings(profile, defaultProfile, activePreset string, presets map[string]factoryRoutePreset) (map[string]factoryRouteBinding, bool) {
	if defaultProfile == "" || profile != defaultProfile {
		return nil, false
	}
	preset := activePreset
	if preset == "" {
		if len(presets) != 1 {
			return nil, false
		}
		for name := range presets {
			preset = name
		}
	}
	// Only the implementer is stated: a role the synthesised profile does not
	// bind uses the implementer's binding, exactly as a stored profile's
	// unbound role does.
	return map[string]factoryRouteBinding{"implementer": {Preset: preset}}, true
}

// factoryRolePreset returns the preset a profile binds one role to. A role the
// profile does not bind uses the profile's implementer binding, which is the
// agent's EffectiveBinding rule: a profile that states only an implementer
// serves every other role from it. A binding that names nothing is not a
// binding, so it falls through to the same fallback, and an empty result is
// the caller's "model preset unavailable" refusal.
//
// A binding that names a custom agent and no preset is bound, so it does not
// fall through: the agent runs that role on the profile's own preset, which
// this payload cannot name and therefore cannot check. Answering with its
// preset would validate a preset against the wrong role, so it answers empty
// and the caller refuses — the same refusal this route met when only
// implementer bindings were read.
func factoryRolePreset(bindings map[string]factoryRouteBinding, role string) string {
	bound := func(r string) (factoryRouteBinding, bool) {
		b, ok := bindings[r]
		if !ok || !b.bound() {
			return factoryRouteBinding{}, false
		}
		return b, true
	}
	if b, ok := bound(role); ok {
		return b.Preset
	}
	if b, ok := bound("implementer"); ok {
		return b.Preset
	}
	return ""
}

// factoryValidateRoutes applies the route rules to both routes of a
// configuration: an explicit routing profile, a known profile, a resolvable
// preset, a configured provider and its credential.
//
// A profile the configuration's default names is known by name even when it is
// not stored, and a role the profile does not bind uses its implementer
// binding.
//
// The preflight and the route-only retry both call this, so "the same rules
// apply" is a structural property rather than a convention. Every message
// names the role whose route was at fault, because the helper checks both
// routes of a configuration.
func (a *factoryAPI) factoryValidateRoutes(ctx context.Context, c FactoryConfig) error {
	if a.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	raw, err := a.fleet.controlCall(ctx, "config/get", nil, false)
	if err != nil {
		return fmt.Errorf("%w: model configuration unavailable", ErrFactoryUnavailable)
	}
	var modelConfig struct {
		Providers map[string]struct {
			HasKey    bool   `json:"hasKey"`
			Type      string `json:"type"`
			APIKeyEnv string `json:"apiKeyEnv"`
		} `json:"providers"`
		Presets        map[string]factoryRoutePreset             `json:"presets"`
		Profiles       map[string]map[string]factoryRouteBinding `json:"profiles"`
		DefaultProfile string                                    `json:"defaultProfile"`
		ActivePreset   string                                    `json:"activePreset"`
	}
	if json.Unmarshal(raw, &modelConfig) != nil {
		return fmt.Errorf("%w: invalid model configuration", ErrFactoryUnavailable)
	}
	for n, route := range []json.RawMessage{c.ImplementerRouting, c.ReviewerRouting} {
		role := "implementer"
		if n == 1 {
			role = "reviewer"
		}
		var selection struct {
			Profile   string            `json:"profile"`
			Overrides map[string]string `json:"overrides"`
		}
		if len(route) == 0 || json.Unmarshal(route, &selection) != nil {
			return fmt.Errorf("%w: explicit %s routing required", errFactoryConfig, role)
		}
		if selection.Profile == "" {
			return fmt.Errorf("%w: explicit %s routing profile required", errFactoryConfig, role)
		}
		profile := selection.Profile
		if profile == "" {
			profile = modelConfig.DefaultProfile
		}
		bindings, ok := modelConfig.Profiles[profile]
		if !ok {
			// The implicit default profile is valid by name: it is the profile
			// the agent synthesises for defaultProfile, so it is not stored.
			bindings, ok = factoryImplicitDefaultBindings(profile, modelConfig.DefaultProfile, modelConfig.ActivePreset, modelConfig.Presets)
		}
		if !ok {
			return fmt.Errorf("%w: unknown %s routing profile", errFactoryConfig, role)
		}
		preset := selection.Overrides[role]
		if preset == "" {
			preset = factoryRolePreset(bindings, role)
		}
		p, ok := modelConfig.Presets[preset]
		if !ok || p.Model == "" || p.Provider == "" {
			return fmt.Errorf("%w: %s model preset unavailable", errFactoryConfig, role)
		}
		provider, ok := modelConfig.Providers[p.Provider]
		if !ok || provider.Type == "" {
			return fmt.Errorf("%w: %s provider unavailable", errFactoryConfig, role)
		}
		if provider.Type != "openai_codex" && (provider.Type == "anthropic" || provider.APIKeyEnv != "") && !provider.HasKey {
			return fmt.Errorf("%w: %s provider credential unavailable", errFactoryConfig, role)
		}
	}
	return nil
}

// factoryRouteSelectionOf reads the two routing fields a retry command
// carries.
//
// A field that is absent leaves its route alone. A field that is present
// with the JSON value null is invalid input: null is not a route, and
// reading it as "unchanged" would make the client's intent ambiguous.
func factoryRouteSelectionOf(c FactoryCommand) (factoryRouteSelection, error) {
	sel := factoryRouteSelection{}
	if c.ImplementerRouting != nil {
		if bytes.Equal(bytes.TrimSpace(c.ImplementerRouting), []byte("null")) {
			return sel, fmt.Errorf("%w: implementerRouting must be a routing object, not null", errFactoryInput)
		}
		sel.implementer, sel.hasImplementer = c.ImplementerRouting, true
	}
	if c.ReviewerRouting != nil {
		if bytes.Equal(bytes.TrimSpace(c.ReviewerRouting), []byte("null")) {
			return sel, fmt.Errorf("%w: reviewerRouting must be a routing object, not null", errFactoryInput)
		}
		sel.reviewer, sel.hasReviewer = c.ReviewerRouting, true
	}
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
	if !sel.hasImplementer && !sel.hasReviewer {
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
	if !sel.hasImplementer && !sel.hasReviewer {
		return FactoryApproval{}, false, nil
	}
	if len(i.Approvals) == 0 {
		return FactoryApproval{}, false, fmt.Errorf("%w: no approved configuration to change", errFactoryConfig)
	}
	last := i.Approvals[len(i.Approvals)-1]
	candidate := factoryRouteApplied(last.Config, sel)
	if bytes.Equal(candidate.ImplementerRouting, last.Config.ImplementerRouting) && bytes.Equal(candidate.ReviewerRouting, last.Config.ReviewerRouting) {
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
	} {
		if bytes.Equal(r.old, r.next) {
			continue
		}
		parts = append(parts, r.role+" route "+factoryRouteProfile(r.old)+" -> "+factoryRouteProfile(r.next))
	}
	return strings.Join(parts, "; ")
}

// factoryRouteProfile names the routing profile a route selects, or "-" when
// the route names none.
func factoryRouteProfile(route json.RawMessage) string {
	var selection struct {
		Profile string `json:"profile"`
	}
	if json.Unmarshal(route, &selection) != nil || selection.Profile == "" {
		return "-"
	}
	return selection.Profile
}
