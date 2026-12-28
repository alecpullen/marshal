package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryRouteNamedRoles reports every role the selection names, with the route
// it holds both before and after: the spec's `from == to`.
//
// It is what an item already on the requested route reports. An empty list
// would leave a reader unable to tell "no role moved" from "no role was asked
// about at all", and the Studio's confirmation says which roles it asked.
func factoryRouteNamedRoles(conf FactoryConfig, sel factoryRouteSelection) []contract.FactoryRouteRoleChange {
	out := []contract.FactoryRouteRoleChange{}
	for _, r := range []struct {
		role  string
		named bool
		route json.RawMessage
	}{
		{"implementer", sel.hasImplementer, conf.ImplementerRouting},
		{"reviewer", sel.hasReviewer, conf.ReviewerRouting},
		{"followUpReviewer", sel.hasFollowUpReviewer, conf.FollowUpReviewerRouting},
	} {
		if !r.named {
			continue
		}
		label := factoryRouteLabel(r.route)
		out = append(out, contract.FactoryRouteRoleChange{Role: r.role, From: label, To: label})
	}
	return out
}

// factoryRouteFilter narrows which items a bulk route change reaches.
type factoryRouteFilter struct {
	ProjectRoot string
	ItemIDs     []string
}

// ChangeRoutes re-points the routes one request names on every in-scope item.
//
// It is a fan-out of independent durable writes, not a transaction: an item
// that cannot be written is refused on its own and the rest still change.
// A turn that is already running keeps the route it started with, because the
// new approval revision is read when the item next prepares a step, and a
// pending decision stays pending so the person still answers what they were
// asked.
func (c *FactoryController) ChangeRoutes(sel factoryRouteSelection, f factoryRouteFilter, requestID, reason string) contract.FactoryRouteChangeResult {
	out := contract.FactoryRouteChangeResult{Results: []contract.FactoryRouteChange{}}
	if c == nil || c.store == nil {
		return out
	}
	named := make(map[string]bool, len(f.ItemIDs))
	for _, id := range f.ItemIDs {
		named[strings.TrimSpace(id)] = true
	}
	items := c.Items()
	sort.Slice(items, func(a, b int) bool { return items[a].ID < items[b].ID })
	now := c.now()
	for _, item := range items {
		change := factoryRouteChangeFor(c, item, sel, f, named, now)
		switch change.Outcome {
		case contract.FactoryRouteChanged:
			out.Changed++
		case contract.FactoryRouteUnchanged:
			out.Unchanged++
		case contract.FactoryRouteRefused:
			out.Refused++
		default:
			out.Skipped++
		}
		out.Results = append(out.Results, change)
	}
	return out
}

// factoryRouteChangeFor decides one item's outcome and, when it changes,
// writes it.
func factoryRouteChangeFor(c *FactoryController, item FactoryItem, sel factoryRouteSelection, f factoryRouteFilter, named map[string]bool, now time.Time) contract.FactoryRouteChange {
	skip := func(why string) contract.FactoryRouteChange {
		return contract.FactoryRouteChange{ItemID: item.ID, Outcome: contract.FactoryRouteSkipped, Error: why}
	}
	if f.ProjectRoot != "" && item.ProjectRoot != f.ProjectRoot {
		return skip("the item belongs to another project")
	}
	if len(named) > 0 && !named[item.ID] {
		return skip("the item is not one of the items named")
	}
	if !factoryOwnsState(item.State) {
		return skip("the item has ended")
	}
	if item.State == "stopping" {
		return skip("the item is stopping")
	}
	if len(item.Approvals) == 0 {
		return skip("the item has no approval to change")
	}
	if last := factoryLastEffect(item); last != nil && last.Status == "uncertain" {
		return contract.FactoryRouteChange{
			ItemID:  item.ID,
			Outcome: contract.FactoryRouteRefused,
			Error:   factoryUnsettledEffectText(last, "retry"),
		}
	}
	approval, changed, err := factoryRouteApproval(item, sel, now)
	if err != nil {
		return contract.FactoryRouteChange{ItemID: item.ID, Outcome: contract.FactoryRouteRefused, Error: err.Error()}
	}
	if !changed {
		last := item.Approvals[len(item.Approvals)-1]
		return contract.FactoryRouteChange{
			ItemID:   item.ID,
			Outcome:  contract.FactoryRouteUnchanged,
			Roles:    factoryRouteNamedRoles(last.Config, sel),
			Revision: last.Revision,
		}
	}
	roles := factoryRouteRoleChanges(item.Approvals[len(item.Approvals)-1].Config, approval.Config)
	saved, err := c.internalUpdate(item, "routes", func(dst *FactoryItem) error {
		if len(dst.Approvals) == 0 {
			return fmt.Errorf("%w: no approved configuration to change", errFactoryConfig)
		}
		next := approval
		next.Revision = uint64(len(dst.Approvals) + 1)
		// The approved work is carried over, not re-derived, and the revision is
		// marked route-only: the reviews and checks written against the one
		// before it still stand.
		at := c.now()
		next.ApprovedAt = at
		factoryAppendRouteApproval(dst, next, true, at)
		return nil
	})
	if err != nil {
		why := "the route change could not be written"
		if errors.Is(err, ErrFactoryConflict) {
			why = "the item changed while the route update ran; try again"
		}
		return contract.FactoryRouteChange{ItemID: item.ID, Outcome: contract.FactoryRouteRefused, Error: why}
	}
	return contract.FactoryRouteChange{
		ItemID:   item.ID,
		Outcome:  contract.FactoryRouteChanged,
		Roles:    roles,
		Revision: saved.Approvals[len(saved.Approvals)-1].Revision,
	}
}

// factoryUnsettledEffectText is the sentence for an effect whose outcome is not
// settled. It restates, for this command, the text factory_controller.go's
// command gate already gives, naming the step and what the person may do.
func factoryUnsettledEffectText(e *FactoryEffect, verb string) string {
	return fmt.Sprintf("the %s step %s is %s, so its outcome is not settled; check the item again before you %s it", e.Kind, e.ID, e.Status, verb)
}

// changeFactoryRoutes validates one HTTP or MCP request and applies it.
//
// Validation runs before any write, which is what makes "an invalid route
// changes nothing" a structural fact rather than a hope: a request naming a
// model the host cannot run is refused before the first item is read.
func (a *factoryAPI) changeFactoryRoutes(ctx context.Context, req contract.FactoryRouteChangeRequest) (contract.FactoryRouteChangeResult, error) {
	sel, err := factoryRouteSetSelectionOf(req.Routes)
	if err != nil {
		return contract.FactoryRouteChangeResult{}, err
	}
	if !sel.named() {
		return contract.FactoryRouteChangeResult{}, fmt.Errorf("%w: routes names no role to change", errFactoryInput)
	}
	if err := a.factoryValidateRouteSelection(ctx, sel); err != nil {
		return contract.FactoryRouteChangeResult{}, err
	}
	if err := a.factoryCheckRoutePeople(ctx, factoryRouteSelectionConfig(sel), requestActor(ctx)); err != nil {
		return contract.FactoryRouteChangeResult{}, err
	}
	if a.controller == nil {
		return contract.FactoryRouteChangeResult{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	result := a.controller.ChangeRoutes(sel, factoryRouteFilter{ProjectRoot: req.ProjectRoot, ItemIDs: req.ItemIDs}, req.RequestID, req.Reason)
	if sel.implementerDefault || sel.reviewerDefault {
		// The bulk change gave the field back; the route it resolves to is
		// written before the request answers. A refusal of the new default is
		// already an event on the item, so it does not fail the whole request;
		// a write or read failure does.
		if err := a.factoryFollowBulkDefaults(ctx); err != nil {
			return contract.FactoryRouteChangeResult{}, err
		}
	}
	// The plan keeps request identity out of an item's FactoryEvent: that
	// event's kind and message are the journal's fixed vocabulary. The bridge
	// log is the place for an accepted command's own identity and reason.
	slog.Default().Info("webbridge: factory routes changed",
		"requestId", strings.TrimSpace(req.RequestID),
		"reason", strings.TrimSpace(req.Reason),
		"changed", result.Changed,
		"unchanged", result.Unchanged,
		"skipped", result.Skipped,
		"refused", result.Refused,
	)
	return result, nil
}
