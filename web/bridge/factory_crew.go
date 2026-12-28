package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryCrewValid refuses a crew command that names no role, or a pick that
// does not set exactly one of its fields.
func factoryCrewValid(c *FactoryCrewCommand) error {
	if c == nil || (c.Implementer == nil && c.Reviewer == nil && c.FollowUpReviewer == nil) {
		return factoryInputRefusal("crew", "choose who builds or who reviews")
	}
	check := func(field string, p *FactoryCrewPick) error {
		if p == nil {
			return nil
		}
		set := 0
		if p.Default {
			set++
		}
		if strings.TrimSpace(p.Pool) != "" {
			set++
		}
		if len(factoryUnsetRoute(p.Route)) > 0 {
			set++
		}
		if set != 1 {
			return factoryInputRefusal("crew."+field, "choose one of the project default, a provider list or a route")
		}
		return nil
	}
	if err := check("implementer", c.Implementer); err != nil {
		return err
	}
	if err := check("reviewer", c.Reviewer); err != nil {
		return err
	}
	if err := check("followUpReviewer", c.FollowUpReviewer); err != nil {
		return err
	}
	if c.FollowUpReviewer != nil && strings.TrimSpace(c.FollowUpReviewer.Pool) != "" {
		return factoryInputRefusal("crew.followUpReviewer", "a provider list reviews every round; choose it as the reviewer")
	}
	return nil
}

// factoryCrewCopy answers to with the crew fields of the roles asked for taken
// from from: the implementer's pool and route, and the reviewer's pool, route
// and follow-up route. It changes nothing else.
func factoryCrewCopy(to, from FactoryConfig, implementer, reviewer bool) FactoryConfig {
	if implementer {
		to.ImplementerPool = from.ImplementerPool
		to.ImplementerRouting = from.ImplementerRouting
		to.ImplementerFollows = from.ImplementerFollows
	}
	if reviewer {
		to.ReviewerPool = from.ReviewerPool
		to.ReviewerRouting = from.ReviewerRouting
		to.FollowUpReviewerRouting = from.FollowUpReviewerRouting
		to.ReviewerFollows = from.ReviewerFollows
	}
	return to
}

// factoryCrewApply answers conf with the picks applied. defaults is what the
// project would choose, from factoryCrewDefaults.
func factoryCrewApply(conf, defaults FactoryConfig, c FactoryCrewCommand) FactoryConfig {
	if p := c.Implementer; p != nil {
		switch {
		case p.Default:
			conf.ImplementerPool = defaults.ImplementerPool
			conf.ImplementerRouting = defaults.ImplementerRouting
			conf.ImplementerFollows = true
		case strings.TrimSpace(p.Pool) != "":
			conf.ImplementerPool = strings.TrimSpace(p.Pool)
			conf.ImplementerRouting = nil
			conf.ImplementerFollows = false
		default:
			conf.ImplementerPool = ""
			conf.ImplementerRouting = factoryUnsetRoute(p.Route)
			conf.ImplementerFollows = false
		}
	}
	if p := c.Reviewer; p != nil {
		switch {
		case p.Default:
			conf.ReviewerPool = defaults.ReviewerPool
			conf.ReviewerRouting = defaults.ReviewerRouting
			conf.FollowUpReviewerRouting = defaults.FollowUpReviewerRouting
			conf.ReviewerFollows = true
		case strings.TrimSpace(p.Pool) != "":
			conf.ReviewerPool = strings.TrimSpace(p.Pool)
			conf.FollowUpReviewerRouting = nil
			conf.ReviewerFollows = false
			route := factoryUnsetRoute(conf.ReviewerRouting)
			_, isAgent := factoryAgentRouteOf(route)
			if len(route) == 0 || isAgent {
				def := factoryUnsetRoute(defaults.ReviewerRouting)
				if _, defAgent := factoryAgentRouteOf(def); defAgent {
					conf.ReviewerRouting = nil
				} else {
					conf.ReviewerRouting = defaults.ReviewerRouting
				}
			}
		default:
			conf.ReviewerPool = ""
			conf.ReviewerRouting = factoryUnsetRoute(p.Route)
			conf.FollowUpReviewerRouting = nil
			conf.ReviewerFollows = false
		}
	}
	if p := c.FollowUpReviewer; p != nil {
		if p.Default {
			conf.FollowUpReviewerRouting = nil
			if c.Reviewer == nil && (conf.ReviewerFollows ||
				(conf.ReviewerPool == defaults.ReviewerPool &&
					factoryCrewRoutesEqual(conf.ReviewerRouting, defaults.ReviewerRouting))) {
				// Giving only the follow-up route back to the default does not
				// give a chosen reviewer back: the reviewer role follows only
				// when it already followed, or matches the default.
				conf.ReviewerFollows = true
			}
		} else {
			conf.FollowUpReviewerRouting = factoryUnsetRoute(p.Route)
			conf.ReviewerFollows = false
		}
	}
	return conf
}

// factoryCrewNeedsDefaults reports whether any pick needs the project's
// defaults: a pick that gives a role back to them, or a reviewer pool whose
// reviewer route has to fall back to the defaults.
func factoryCrewNeedsDefaults(c *FactoryCrewCommand) bool {
	if c == nil {
		return false
	}
	if c.Implementer != nil && c.Implementer.Default {
		return true
	}
	if c.Reviewer != nil {
		if c.Reviewer.Default || strings.TrimSpace(c.Reviewer.Pool) != "" {
			return true
		}
	}
	if c.FollowUpReviewer != nil && c.FollowUpReviewer.Default {
		// The follow-up default checks whether the reviewer role already
		// matches the project's defaults before it marks the role following,
		// so it needs the real defaults, not a zero value.
		return true
	}
	return false
}

// factoryCrewDefaults answers the crew fields the project's defaults give a
// draft of this repository and project that names nobody.
func (a *factoryAPI) factoryCrewDefaults(repoID, root string) (FactoryConfig, error) {
	resolved, err := a.factoryResolveDefaults(FactoryCreate{Config: FactoryConfig{RepoID: repoID, ProjectRoot: root}})
	if err != nil {
		return FactoryConfig{}, err
	}
	return resolved.Config, nil
}

// factoryCrewConfig answers conf with the picks applied and checked, as
// factoryResolveCrew does for a draft. factoryResolveCrew now checks the item's
// state and calls it.
func (a *factoryAPI) factoryCrewConfig(ctx context.Context, conf FactoryConfig, c *FactoryCrewCommand, by *Actor) (*FactoryConfig, error) {
	if err := factoryCrewValid(c); err != nil {
		return nil, err
	}
	var defaults FactoryConfig
	if factoryCrewNeedsDefaults(c) {
		var err error
		defaults, err = a.factoryCrewDefaults(conf.RepoID, conf.ProjectRoot)
		if err != nil {
			return nil, err
		}
	}
	candidate := factoryCrewApply(factoryCloneConfig(conf), defaults, *c)
	if err := a.factoryValidateRoutes(ctx, candidate); err != nil {
		return nil, err
	}
	if err := a.factoryCheckRoutePeople(ctx, candidate, by); err != nil {
		return nil, err
	}
	return &candidate, nil
}

// factoryResolveCrew answers the configuration a set_crew leaves the draft with,
// checked by the rules an approval applies to its routes. It refuses an item
// that is not a draft before it reads any model configuration.
func (a *factoryAPI) factoryResolveCrew(ctx context.Context, item FactoryItem, c *FactoryCrewCommand, by *Actor) (*FactoryConfig, error) {
	if item.State != "draft" {
		return nil, fmt.Errorf("%w: the item is %s, and only a draft's crew is set this way; change its route instead", ErrFactoryConflict, item.State)
	}
	conf := item.Draft.Config
	if conf.RepoID == "" {
		conf.RepoID = item.RepoID
	}
	if conf.ProjectRoot == "" {
		conf.ProjectRoot = item.ProjectRoot
	}
	return a.factoryCrewConfig(ctx, conf, c, by)
}

// factoryCrewMerge answers earlier with each role later names put in its place.
func factoryCrewMerge(earlier, later FactoryCrewCommand) FactoryCrewCommand {
	out := earlier
	if later.Implementer != nil {
		out.Implementer = later.Implementer
	}
	if later.Reviewer != nil {
		out.Reviewer = later.Reviewer
	}
	if later.FollowUpReviewer != nil {
		out.FollowUpReviewer = later.FollowUpReviewer
	}
	return out
}

// factoryCrewChoiceOf answers the record a choice leaves on an item, nil when
// both roles were given back to the project's defaults.
func factoryCrewChoiceOf(c FactoryCrewCommand, by *Actor, at time.Time) *FactoryCrewChoice {
	implementer := c.Implementer != nil && !c.Implementer.Default
	reviewer := (c.Reviewer != nil && !c.Reviewer.Default) ||
		(c.FollowUpReviewer != nil && !c.FollowUpReviewer.Default)
	if !implementer && !reviewer {
		return nil
	}
	return &FactoryCrewChoice{Implementer: implementer, Reviewer: reviewer, By: by, At: at}
}

// factoryApplySetCrew writes a person's choice onto a draft.
func factoryApplySetCrew(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if p.authorized() {
		return fmt.Errorf("%w: only a person may choose who builds and reviews a draft", ErrFactoryConflict)
	}
	if i.State != "draft" {
		return fmt.Errorf("%w: the item is %s, and only a draft's crew is set this way; change its route instead", ErrFactoryConflict, i.State)
	}
	if c.Crew == nil || c.CrewFreeze == nil {
		return fmt.Errorf("%w: a set_crew command needs a crew choice and its resolved configuration", ErrFactoryConflict)
	}
	implementer := c.Crew.Implementer != nil
	reviewer := c.Crew.Reviewer != nil || c.Crew.FollowUpReviewer != nil
	before := i.Draft.Config
	after := factoryCrewCopy(before, *c.CrewFreeze, implementer, reviewer)
	if factoryCrewConfigSame(before, after) {
		return nil
	}

	implChanged := before.ImplementerPool != after.ImplementerPool ||
		!bytes.Equal(factoryUnsetRoute(before.ImplementerRouting), factoryUnsetRoute(after.ImplementerRouting))
	revChanged := before.ReviewerPool != after.ReviewerPool ||
		!bytes.Equal(factoryUnsetRoute(before.ReviewerRouting), factoryUnsetRoute(after.ReviewerRouting))
	follChanged := !bytes.Equal(factoryUnsetRoute(before.FollowUpReviewerRouting), factoryUnsetRoute(after.FollowUpReviewerRouting))
	implFollowChanged := before.ImplementerFollows != after.ImplementerFollows
	revFollowChanged := before.ReviewerFollows != after.ReviewerFollows

	message := "builder " + factoryCrewRoleMessage(implChanged || implFollowChanged, implChanged,
		factoryCrewLabel(before.ImplementerPool, before.ImplementerRouting),
		factoryCrewLabel(after.ImplementerPool, after.ImplementerRouting),
		after.ImplementerFollows) +
		"; reviewer " + factoryCrewRoleMessage(revChanged || revFollowChanged, revChanged,
		factoryCrewLabel(before.ReviewerPool, before.ReviewerRouting),
		factoryCrewLabel(after.ReviewerPool, after.ReviewerRouting),
		after.ReviewerFollows)
	if follChanged {
		message += "; follow-up reviewer " + factoryCrewChange(true,
			factoryRouteLabel(factoryUnsetRoute(before.FollowUpReviewerRouting)),
			factoryRouteLabel(factoryUnsetRoute(after.FollowUpReviewerRouting)))
	}

	i.Draft.Config = after

	choice := FactoryCrewChoice{By: p.journalledActor(), At: now}
	if i.CrewChoice != nil {
		choice.Implementer = i.CrewChoice.Implementer
		choice.Reviewer = i.CrewChoice.Reviewer
	}
	if implementer {
		choice.Implementer = !c.Crew.Implementer.Default
	}
	if c.Crew.Reviewer != nil {
		choice.Reviewer = !c.Crew.Reviewer.Default
	}
	if c.Crew.FollowUpReviewer != nil && !c.Crew.FollowUpReviewer.Default {
		choice.Reviewer = true
	}
	if !choice.Implementer && !choice.Reviewer {
		i.CrewChoice = nil
	} else {
		i.CrewChoice = &choice
	}

	i.History = append(i.History, p.event("crew_changed", message, "", now))
	return nil
}

// factoryCrewConfigSame reports whether two configurations state the same
// crew: the same pools and routes for the implementer, the reviewer and the
// follow-up reviewer.
func factoryCrewConfigSame(a, b FactoryConfig) bool {
	return a.ImplementerPool == b.ImplementerPool &&
		bytes.Equal(factoryUnsetRoute(a.ImplementerRouting), factoryUnsetRoute(b.ImplementerRouting)) &&
		a.ImplementerFollows == b.ImplementerFollows &&
		a.ReviewerPool == b.ReviewerPool &&
		bytes.Equal(factoryUnsetRoute(a.ReviewerRouting), factoryUnsetRoute(b.ReviewerRouting)) &&
		bytes.Equal(factoryUnsetRoute(a.FollowUpReviewerRouting), factoryUnsetRoute(b.FollowUpReviewerRouting)) &&
		a.ReviewerFollows == b.ReviewerFollows
}

// factoryCrewChange names one role's move for the journal: "unchanged", or
// "<old> -> <new>".
func factoryCrewChange(changed bool, from, to string) string {
	if !changed {
		return "unchanged"
	}
	return from + " -> " + to
}

// factoryCrewRoleMessage names one role's move for the journal: "unchanged",
// "<old> -> <new>", or — when the pool and route are the same and only the
// follow flag changed — whether the role now follows the default.
func factoryCrewRoleMessage(moved, routeChanged bool, from, to string, followsAfter bool) string {
	if !moved {
		return "unchanged"
	}
	if !routeChanged {
		if followsAfter {
			return "now follows the default"
		}
		return "no longer follows the default"
	}
	return from + " -> " + to
}

// factoryCrewLabel names one role's choice for the journal: "the pool <name>",
// or factoryRouteLabel's words for a route.
func factoryCrewLabel(pool string, route json.RawMessage) string {
	if name := strings.TrimSpace(pool); name != "" {
		return "the pool " + name
	}
	return factoryRouteLabel(factoryUnsetRoute(route))
}

// factoryCrewRoutesEqual compares two routes after decoding them, so key order
// and whitespace do not matter.
func factoryCrewRoutesEqual(a, b json.RawMessage) bool {
	a, b = factoryUnsetRoute(a), factoryUnsetRoute(b)
	if len(a) == 0 || len(b) == 0 {
		return len(a) == 0 && len(b) == 0
	}
	var av, bv any
	if json.Unmarshal(a, &av) != nil || json.Unmarshal(b, &bv) != nil {
		return bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b))
	}
	return reflect.DeepEqual(av, bv)
}

// factoryOverviewCrew builds the overview's Crew part from the configuration in
// force. defaults is nil when the project's defaults could not be read, which
// leaves ProjectDefault false. pools are the host's.
func factoryOverviewCrew(item FactoryItem, conf FactoryConfig, defaults *FactoryConfig, pools []FactoryProviderPool) *contract.FactoryOverviewCrew {
	switch item.State {
	case "closed", "merged", "discarded":
		return nil
	}
	out := &contract.FactoryOverviewCrew{
		Implementer: factoryOverviewRole(conf.ImplementerPool, conf.ImplementerRouting, pools),
		Reviewer:    factoryOverviewRole(conf.ReviewerPool, conf.ReviewerRouting, pools),
		CanChange:   item.State == "draft",
	}
	followUp := factoryUnsetRoute(conf.FollowUpReviewerRouting)
	if len(followUp) > 0 && strings.TrimSpace(conf.ReviewerPool) == "" &&
		!factoryCrewRoutesEqual(followUp, conf.ReviewerRouting) {
		role := factoryOverviewRole("", followUp, pools)
		out.FollowUpReviewer = &role
	}
	if defaults != nil {
		out.Implementer.ProjectDefault = conf.ImplementerFollows ||
			(conf.ImplementerPool == defaults.ImplementerPool &&
				factoryCrewRoutesEqual(conf.ImplementerRouting, defaults.ImplementerRouting))
		out.Reviewer.ProjectDefault = conf.ReviewerFollows ||
			(conf.ReviewerPool == defaults.ReviewerPool &&
				factoryCrewRoutesEqual(conf.ReviewerRouting, defaults.ReviewerRouting) &&
				factoryCrewRoutesEqual(conf.FollowUpReviewerRouting, defaults.FollowUpReviewerRouting))
		if out.FollowUpReviewer != nil {
			out.FollowUpReviewer.ProjectDefault = conf.ReviewerFollows ||
				factoryCrewRoutesEqual(conf.FollowUpReviewerRouting, defaults.FollowUpReviewerRouting)
		}
	}
	if item.CrewChoice != nil {
		out.Implementer.ChosenByPerson = item.CrewChoice.Implementer
		out.Reviewer.ChosenByPerson = item.CrewChoice.Reviewer
		if out.FollowUpReviewer != nil {
			out.FollowUpReviewer.ChosenByPerson = item.CrewChoice.Reviewer
		}
	}
	return out
}

// factoryOverviewRole names one role's choice: a pool wins over a route, as it
// does when a turn starts.
func factoryOverviewRole(pool string, route json.RawMessage, pools []FactoryProviderPool) contract.FactoryOverviewRole {
	if name := strings.TrimSpace(pool); name != "" {
		role := contract.FactoryOverviewRole{Kind: contract.FactoryOverviewRolePool, Name: name}
		if routes, ok := factoryPoolByName(FactoryHostSettings{ProviderPools: pools}, name); ok {
			for _, r := range routes {
				role.Routes = append(role.Routes, r.Model)
			}
		}
		return role
	}
	route = factoryUnsetRoute(route)
	if agent, ok := factoryAgentRouteOf(route); ok {
		role := contract.FactoryOverviewRole{Kind: contract.FactoryOverviewRoleAgent, Name: agent.Agent}
		if len(agent.Options) > 0 {
			role.Options = make(map[string]string, len(agent.Options))
			for id, value := range agent.Options {
				role.Options[id] = value
			}
		}
		return role
	}
	var read factoryRouteRead
	if len(route) > 0 && json.Unmarshal(route, &read) == nil && strings.TrimSpace(read.Model) != "" {
		return contract.FactoryOverviewRole{
			Kind:     contract.FactoryOverviewRoleModel,
			Name:     strings.TrimSpace(read.Model),
			Thinking: strings.TrimSpace(read.Thinking),
		}
	}
	return contract.FactoryOverviewRole{Kind: contract.FactoryOverviewRoleNone}
}
