package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Model groups, default roles and following (model groups G6, G7, G8): an item
// whose role follows the default takes a change of the default, or of the pool
// it draws from, from its next turn. Each such change is appended as a
// route-only approval, so the approved plan, the reviews and the checks stay.

// factoryFollowRefusalKind is the history event kind for a new default the
// item's approver cannot use. It is recorded once per refusal, so a repeated
// run that meets the same refusal does not grow the history.
const factoryFollowRefusalKind = "route_refused"

// factoryFollowRetry is how long a waiting item waits before a run tries again.
var factoryFollowRetry = 30 * time.Second

// factoryRelevantHostChange reports whether a host settings save changed a
// group, a pool, a default role pool, or who a provider's work is for.
func factoryRelevantHostChange(prev, next FactoryHostSettings) bool {
	return !reflect.DeepEqual(prev.ModelGroups, next.ModelGroups) ||
		!reflect.DeepEqual(prev.ProviderPools, next.ProviderPools) ||
		prev.DefaultImplementerPool != next.DefaultImplementerPool ||
		prev.DefaultReviewerPool != next.DefaultReviewerPool ||
		!reflect.DeepEqual(prev.ProviderBudgets, next.ProviderBudgets)
}

// factoryRelevantProjectChange reports whether a project settings save changed
// its factory defaults or its agent routing, which resolution reads for the
// roles it leaves open.
func factoryRelevantProjectChange(prev, next ProjectSettings) bool {
	return !reflect.DeepEqual(prev.FactoryDefaults, next.FactoryDefaults) ||
		!bytes.Equal(prev.Routing, next.Routing) ||
		prev.AgentAccount != next.AgentAccount
}

// scheduleFollow starts a follow run in the background, or marks one to run
// after the one already running. A save answers without waiting for it.
func (a *factoryAPI) scheduleFollow() {
	if a == nil || a.controller == nil || a.store == nil {
		return
	}
	a.followMu.Lock()
	if a.followActive {
		a.followPend = true
		// Wake a loop sleeping on the retry timer so the save is not held for
		// the full interval.
		if a.followWake != nil {
			select {
			case a.followWake <- struct{}{}:
			default:
			}
		}
		a.followMu.Unlock()
		return
	}
	a.followActive = true
	a.followWake = make(chan struct{}, 1)
	a.followMu.Unlock()
	go a.followLoop()
}

// followLoop runs followDefaults, retrying every factoryFollowRetry while items
// wait, and again when a save arrived during a run.
func (a *factoryAPI) followLoop() {
	for {
		_, waiting, err := a.followDefaults(context.Background())
		if err != nil && waiting == 0 {
			a.followMu.Lock()
			if a.followPend {
				// A save arrived during the failed run; do that work instead
				// of dropping it.
				a.followPend = false
				a.followMu.Unlock()
				continue
			}
			a.followActive = false
			a.followMu.Unlock()
			return
		}
		if waiting > 0 {
			a.followMu.Lock()
			if a.followPend {
				a.followPend = false
				a.followMu.Unlock()
				continue
			}
			wake := a.followWake
			a.followMu.Unlock()
			wait := a.followAfter
			if wait == nil {
				wait = time.After
			}
			select {
			case <-wait(factoryFollowRetry):
			case <-wake:
				// A save arrived while sleeping; run again at once.
				a.followMu.Lock()
				a.followPend = false
				a.followMu.Unlock()
			}
			continue
		}
		a.followMu.Lock()
		if a.followPend {
			a.followPend = false
			a.followMu.Unlock()
			continue
		}
		a.followActive = false
		a.followMu.Unlock()
		return
	}
}

// followDefaults brings the items that follow a default, and those on a pool
// whose routes changed, up to the settings in force (G7). waiting is how many
// could not change now and are tried again.
func (a *factoryAPI) followDefaults(ctx context.Context) (changed, waiting int, err error) {
	if a == nil || a.controller == nil || a.controller.store == nil || a.store == nil {
		return 0, 0, nil
	}
	a.followRunMu.Lock()
	defer a.followRunMu.Unlock()
	c := a.controller
	hostSettings, _, herr := a.store.HostSettings()
	if herr != nil {
		return 0, 0, herr
	}
	items := c.Items()
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })

	defaultsFor := func(root, repoID string) (FactoryConfig, error) {
		resolved, rerr := a.factoryResolveDefaults(FactoryCreate{Config: FactoryConfig{RepoID: repoID, ProjectRoot: root}})
		if rerr != nil {
			return FactoryConfig{}, rerr
		}
		return resolved.Config, nil
	}
	var modelConfig *factoryModelConfig
	var modelConfigErr error
	readModelConfig := func() (*factoryModelConfig, error) {
		if modelConfig != nil || modelConfigErr != nil {
			return modelConfig, modelConfigErr
		}
		mc, mcErr := a.factoryModelConfigFor(ctx)
		if mcErr != nil {
			modelConfigErr = mcErr
			return nil, mcErr
		}
		modelConfig = &mc
		return modelConfig, nil
	}
	var defaultsCache = map[string]FactoryConfig{}
	var defaultsErrCache = map[string]error{}

	// fail counts an item as waiting and keeps a non-conflict write failure
	// as the run's error, so the bulk request that triggered the run reports
	// it rather than answering as though the write happened.
	fail := func(uerr error) {
		waiting++
		if !errors.Is(uerr, ErrFactoryConflict) && err == nil {
			err = uerr
		}
	}
	refuse := func(item FactoryItem, message string) {
		n, werr := a.recordFollowRefusal(c, item, message)
		if werr != nil {
			fail(werr)
			return
		}
		if n {
			changed++
		}
	}

	for _, item := range items {
		switch item.State {
		case "closed", "stopped", "discarded", "merged":
			continue
		case "stopping":
			waiting++
			continue
		}
		if factoryItemHasUncertainEffect(item) {
			waiting++
			continue
		}
		if _, pending := factoryRevisionActivationPending(item); pending {
			waiting++
			continue
		}

		root := item.ProjectRoot
		if root == "" {
			root = item.Draft.Config.ProjectRoot
		}
		repoID := item.RepoID
		if repoID == "" {
			repoID = item.Draft.Config.RepoID
		}
		key := root + "\x00" + repoID
		defaults, ok := defaultsCache[key]
		if !ok {
			var derr error
			defaults, derr = defaultsFor(root, repoID)
			if derr != nil {
				defaultsErrCache[key] = derr
			} else {
				defaultsCache[key] = defaults
			}
		}
		if derr := defaultsErrCache[key]; derr != nil {
			if errors.Is(derr, errFactoryConfig) {
				// The project's defaults themselves are refused: that is a
				// refusal the person has to fix, recorded once.
				refuse(item, derr.Error())
			} else {
				// Anything else (an unreadable host settings file, say) is
				// transient: wait and retry rather than journaling a refusal.
				fail(derr)
			}
			continue
		}

		if item.State == "draft" {
			conf := item.Draft.Config
			next, _ := factoryConfigFollowing(conf, defaults)
			if reflect.DeepEqual(next, conf) {
				continue
			}
			_, uerr := c.internalUpdate(item, "follow_default", func(dst *FactoryItem) error {
				if dst.State != "draft" {
					return ErrFactoryConflict
				}
				dst.Draft.Config = factoryCloneConfig(next)
				return nil
			})
			if uerr != nil {
				fail(uerr)
				continue
			}
			changed++
			continue
		}

		if len(item.Approvals) == 0 {
			continue
		}
		last := item.Approvals[len(item.Approvals)-1]
		nextConf, _ := factoryConfigFollowing(last.Config, defaults)

		var implRoutes, revRoutes []FactoryProviderPoolRoute
		if strings.TrimSpace(nextConf.ImplementerPool) != "" || strings.TrimSpace(nextConf.ReviewerPool) != "" {
			mc, mcErr := readModelConfig()
			if mcErr != nil {
				// A model-configuration read failure is not a refusal of the
				// new default: never journal it as one. Wait and retry.
				fail(mcErr)
				continue
			}
			var ferr error
			implRoutes, revRoutes, ferr = a.factoryFreezeProviderPoolsWith(ctx, nextConf, factoryItemApproverActor(item), mc, &hostSettings)
			if ferr != nil {
				var ownerRefusal ErrAccountOwner
				if errors.Is(ferr, errFactoryConfig) || errors.As(ferr, &ownerRefusal) {
					// The new default itself cannot be used (a provider not
					// open to the approver, a pool with no usable route, a
					// sign-in limited to another person): keep the routes and
					// record the refusal once.
					refuse(item, ferr.Error())
				} else {
					// A transient failure (host settings or a control call
					// unavailable) is not a refusal of the default: wait and
					// retry, never journal it.
					fail(ferr)
				}
				continue
			}
		}

		if reflect.DeepEqual(nextConf, last.Config) &&
			reflect.DeepEqual(implRoutes, last.ImplementerPoolRoutes) &&
			reflect.DeepEqual(revRoutes, last.ReviewerPoolRoutes) {
			continue
		}

		approval := FactoryApproval{
			Revision:                 uint64(len(item.Approvals) + 1),
			Plan:                     last.Plan,
			Spec:                     last.Spec,
			PlanHash:                 last.PlanHash,
			Pictures:                 factoryClonePictures(last.Pictures),
			Config:                   factoryCloneConfig(nextConf),
			AcceptanceCriteria:       factoryCloneResolvedCriteria(last.AcceptanceCriteria),
			AcceptanceCriteriaDigest: last.AcceptanceCriteriaDigest,
			ImplementerPoolRoutes:    factoryClonePoolRoutes(implRoutes),
			ReviewerPoolRoutes:       factoryClonePoolRoutes(revRoutes),
		}
		_, uerr := c.internalUpdate(item, "follow_default", func(dst *FactoryItem) error {
			if len(dst.Approvals) == 0 || dst.Approvals[len(dst.Approvals)-1].Revision != last.Revision {
				return ErrFactoryConflict
			}
			next := approval
			at := c.now()
			next.ApprovedAt = at
			previous := dst.Approvals[len(dst.Approvals)-1]
			factoryAppendRouteApproval(dst, next, true, at)
			dst.History[len(dst.History)-1].Message = factoryFollowRouteMessage(previous, next)
			return nil
		})
		if uerr != nil {
			fail(uerr)
			continue
		}
		changed++
	}
	return changed, waiting, err
}

// factoryItemHasUncertainEffect reports whether any of the item's effects is
// uncertain: its outcome is not settled, so a route change waits.
func factoryItemHasUncertainEffect(item FactoryItem) bool {
	for _, e := range item.Effects {
		if e.Status == "uncertain" {
			return true
		}
	}
	return false
}

// factoryItemApproverActor is the person who made the item's newest approval
// that is not route-only, read from the approval's provenance.
func factoryItemApproverActor(item FactoryItem) *Actor {
	if len(item.Approvals) == 0 {
		return nil
	}
	work := factoryLatestWorkApproval(item)
	var fallback *Actor
	for n := len(item.History) - 1; n >= 0; n-- {
		ev := item.History[n]
		if ev.Kind != "approve" || ev.Provenance == nil || ev.Provenance.Actor == nil {
			continue
		}
		if ev.At.Equal(work.ApprovedAt) {
			return ev.Provenance.Actor
		}
		if fallback == nil {
			fallback = ev.Provenance.Actor
		}
	}
	return fallback
}

// factoryConfigFollowing answers conf with the default for each role that
// follows it, keeping the item's own for the others.
func factoryConfigFollowing(conf, defaults FactoryConfig) (FactoryConfig, bool) {
	out := factoryCloneConfig(conf)
	changed := false
	if conf.ImplementerFollows {
		if out.ImplementerPool != defaults.ImplementerPool ||
			!bytes.Equal(factoryUnsetRoute(out.ImplementerRouting), factoryUnsetRoute(defaults.ImplementerRouting)) {
			changed = true
		}
		out.ImplementerPool = defaults.ImplementerPool
		out.ImplementerRouting = cloneRawMessage(defaults.ImplementerRouting)
		out.ImplementerFollows = true
	}
	if conf.ReviewerFollows {
		if out.ReviewerPool != defaults.ReviewerPool ||
			!bytes.Equal(factoryUnsetRoute(out.ReviewerRouting), factoryUnsetRoute(defaults.ReviewerRouting)) ||
			!bytes.Equal(factoryUnsetRoute(out.FollowUpReviewerRouting), factoryUnsetRoute(defaults.FollowUpReviewerRouting)) {
			changed = true
		}
		out.ReviewerPool = defaults.ReviewerPool
		out.ReviewerRouting = cloneRawMessage(defaults.ReviewerRouting)
		out.FollowUpReviewerRouting = cloneRawMessage(defaults.FollowUpReviewerRouting)
		out.ReviewerFollows = true
	}
	return out, changed
}

func cloneRawMessage(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	out := make(json.RawMessage, len(raw))
	copy(out, raw)
	return out
}

// recordFollowRefusal journals a refusal once, when the item's newest history
// event does not already carry the same refusal.
func (a *factoryAPI) recordFollowRefusal(c *FactoryController, item FactoryItem, message string) (bool, error) {
	if len(item.History) > 0 {
		last := item.History[len(item.History)-1]
		if last.Kind == factoryFollowRefusalKind && last.Message == message {
			return false, nil
		}
	}
	_, err := c.internalUpdate(item, "follow_refused", func(dst *FactoryItem) error {
		if len(dst.History) > 0 {
			last := dst.History[len(dst.History)-1]
			if last.Kind == factoryFollowRefusalKind && last.Message == message {
				return ErrFactoryConflict
			}
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryFollowRefusalKind, Message: message})
		return nil
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

// factoryFollowRouteMessage names what changed in the form
// factoryRouteChangeMessage uses, and that the default changed.
func factoryFollowRouteMessage(prev, next FactoryApproval) string {
	var parts []string
	if m := factoryRouteChangeMessage(prev.Config, next.Config); m != "" {
		parts = append(parts, m)
	}
	if !reflect.DeepEqual(prev.ImplementerPoolRoutes, next.ImplementerPoolRoutes) {
		parts = append(parts, "implementer route "+factoryPoolRoutesLabel(prev.ImplementerPoolRoutes)+" -> "+factoryPoolRoutesLabel(next.ImplementerPoolRoutes))
	}
	if !reflect.DeepEqual(prev.ReviewerPoolRoutes, next.ReviewerPoolRoutes) {
		parts = append(parts, "reviewer route "+factoryPoolRoutesLabel(prev.ReviewerPoolRoutes)+" -> "+factoryPoolRoutesLabel(next.ReviewerPoolRoutes))
	}
	msg := strings.Join(parts, "; ")
	if msg == "" {
		msg = "routes changed"
	}
	return msg + "; the default changed"
}

func factoryPoolRoutesLabel(routes []FactoryProviderPoolRoute) string {
	if len(routes) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(routes))
	for _, r := range routes {
		label := r.Model
		if r.Thinking != "" {
			label += " (thinking: " + r.Thinking + ")"
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, ", ")
}

// factoryFollowBulkDefaults resolves the default routes of the items a bulk
// default change touched, before its request answers. The pass outlives the
// request's cancellation: a client that disconnects must not leave half the
// scope unwritten or journal refusals for a read that was only cancelled.
func (a *factoryAPI) factoryFollowBulkDefaults(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_, _, err := a.followDefaults(context.WithoutCancel(ctx))
	return err
}
