package bridge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The escalation ladder (factory stop escalation): before a convergence stop or
// a spent allowance reaches a person, the factory spends a configured budget:
// one guided round with the retry brief as its reason, then one round on a
// fallback implementer route, which is switched back afterwards.
//
// The ladder's steps are journalled as events and its grants as grants, so a
// budget is derived from the journal and survives a restart.

const (
	factoryEscalationGrantKind    = "escalation_grant"
	factoryEscalationFallbackKind = "escalation_fallback"
	factoryEscalationRestoreKind  = "escalation_restore"
)

// factoryEscalationConfig is the escalation budget the latest approval carries,
// or nil when none was configured.
func factoryEscalationConfig(i FactoryItem) *FactoryEscalation {
	if len(i.Approvals) == 0 {
		return nil
	}
	return i.Approvals[len(i.Approvals)-1].Config.Escalation
}

// factoryEscalate applies the next rung of the ladder in place of a stop of
// kind ("not_converging" or "exhausted"). It reports whether it acted; when
// it did not, tried lists what was already spent, for the stop's reason.
func factoryEscalate(i *FactoryItem, kind string, now time.Time) (acted bool, tried []string, err error) {
	stopReason := factoryEscalationStopReason(*i, kind)
	return factoryEscalateFrom(i, kind, stopReason, now)
}

// factoryEscalateFrom is factoryEscalate with the stop's reason given by the
// caller, so an allowance stop's own reason is the grant's reason when the
// retry brief is empty.
func factoryEscalateFrom(i *FactoryItem, kind, stopReason string, now time.Time) (acted bool, tried []string, err error) {
	if factoryHeld(*i) {
		return false, nil, nil
	}
	cfg := factoryEscalationConfig(*i)
	if cfg == nil {
		return false, nil, nil
	}
	// The budget belongs to the approved work: a route-only revision the
	// fallback and the restore append does not reset it.
	approvedAt := factoryLatestWorkApproval(*i).ApprovedAt
	grants, fallbacks := 0, 0
	for _, e := range i.History {
		if e.At.Before(approvedAt) {
			continue
		}
		switch e.Kind {
		case factoryEscalationGrantKind:
			grants++
		case factoryEscalationFallbackKind:
			fallbacks++
		}
	}
	// Guided rung: grant rounds with the retry brief as the reason, until the
	// configured guided rounds are spent.
	if grants < cfg.Rounds {
		reason := factoryRetryBrief(*i)
		if reason == "" {
			reason = factoryEscalationBrief(*i, kind, stopReason)
		}
		i.Grants = append(i.Grants, FactoryGrant{
			ID:               factoryEscalationGrantID(*i),
			Reason:           reason,
			AdditionalRounds: 1,
			At:               now,
		})
		i.History = append(i.History, FactoryEvent{
			At:      now,
			Kind:    factoryEscalationGrantKind,
			Message: "guided round granted instead of " + kind,
			Auto:    true,
		})
		return true, nil, nil
	}
	// Fallback rung: switch the implementer to the configured fallback route
	// for its fallback rounds, once per approval revision.
	if len(cfg.ImplementerFallback) > 0 && fallbacks == 0 {
		previous := i.Approvals[len(i.Approvals)-1].Config
		appended, err := factoryAppendRouteOnlyApproval(i, FactoryCommand{
			Kind:               "set_route",
			ImplementerRouting: cfg.ImplementerFallback,
			Reason:             "escalation fallback",
		}, true, factoryRouteAutoKept, now)
		if err != nil {
			return false, nil, err
		}
		// A fallback route that is already the route in force moves nothing:
		// the journal says the route stays as it is rather than naming the
		// same route on both sides of an arrow.
		message := "implementer route " + factoryRouteLabel(previous.ImplementerRouting) + " -> " + factoryRouteLabel(cfg.ImplementerFallback)
		if !appended {
			message = "implementer route " + factoryRouteLabel(cfg.ImplementerFallback) + " is already in force; a fallback round granted instead of " + kind
		}
		reason := factoryRetryBrief(*i)
		if reason == "" {
			reason = factoryEscalationBrief(*i, kind, stopReason)
		}
		i.Grants = append(i.Grants, FactoryGrant{
			ID:               factoryEscalationGrantID(*i),
			Reason:           reason,
			AdditionalRounds: max(cfg.FallbackRounds, 1),
			At:               now,
		})
		i.History = append(i.History, FactoryEvent{
			At:      now,
			Kind:    factoryEscalationFallbackKind,
			Message: message,
			Auto:    true,
		})
		return true, nil, nil
	}
	// Nothing left: report what was already spent so the stop's reason says so.
	if grants > 0 {
		if grants == 1 {
			tried = append(tried, "1 guided round")
		} else {
			tried = append(tried, fmt.Sprintf("%d guided rounds", grants))
		}
	}
	if fallbacks > 0 {
		rounds := max(cfg.FallbackRounds, 1)
		label := factoryRouteLabel(cfg.ImplementerFallback)
		if rounds == 1 {
			tried = append(tried, "1 round on "+label)
		} else {
			tried = append(tried, fmt.Sprintf("%d rounds on %s", rounds, label))
		}
	}
	return false, tried, nil
}

// factoryEscalationBrief is the retry brief for the stop being escalated. The
// stop's decision has not been written yet, so a convergence stop's brief is
// read from its reviews and the stop's own reason is the fallback.
func factoryEscalationBrief(i FactoryItem, kind, stopReason string) string {
	if kind == "not_converging" {
		if brief := factoryNotConvergingBrief(i); brief != "" {
			return brief
		}
		if reviews := factoryApprovalReviews(i); len(reviews) > 0 {
			return factoryNotConvergingReason(i, reviews)
		}
	}
	if stopReason != "" {
		return stopReason
	}
	if i.Decision != nil && strings.TrimSpace(i.Decision.Reason) != "" {
		return i.Decision.Reason
	}
	return "the factory escalated instead of " + kind
}

// factoryEscalationStopReason is the reason a convergence or allowance stop
// would carry, read for the grant's reason when the retry brief is empty.
func factoryEscalationStopReason(i FactoryItem, kind string) string {
	if kind == "not_converging" {
		if reviews := factoryApprovalReviews(i); len(reviews) > 0 {
			return factoryNotConvergingReason(i, reviews)
		}
	}
	if i.Decision != nil && strings.TrimSpace(i.Decision.Reason) != "" {
		return i.Decision.Reason
	}
	return ""
}

// factoryEscalationGrantID is the next grant's identity: unique per item and
// grant count, so a grant is never mistaken for another.
func factoryEscalationGrantID(i FactoryItem) string {
	return fmt.Sprintf("escalation-%s-%d", i.ID, len(i.Grants)+1)
}

// factoryEscalationFallbackEvent is the newest fallback event that no later
// restore event answered, and whether one exists.
func factoryEscalationFallbackEvent(i FactoryItem) (FactoryEvent, bool) {
	var fallback FactoryEvent
	found := false
	for _, e := range i.History {
		switch e.Kind {
		case factoryEscalationFallbackKind:
			fallback, found = e, true
		case factoryEscalationRestoreKind:
			found = false
		}
	}
	return fallback, found
}

// factoryEscalationRestoreDue reports whether a fallback route's rounds are
// spent and the previous implementer route must be restored.
func factoryEscalationRestoreDue(i FactoryItem) bool {
	event, ok := factoryEscalationFallbackEvent(i)
	if !ok {
		return false
	}
	cfg := factoryEscalationConfig(i)
	if cfg == nil {
		return false
	}
	rounds := 0
	for _, r := range i.Rounds {
		if !r.FinishedAt.IsZero() && r.FinishedAt.After(event.At) {
			rounds++
		}
	}
	return rounds >= max(cfg.FallbackRounds, 1)
}

// factoryEscalationSuperseded reports whether a later approval moved the
// implementer route again since the fallback event, so the rung is superseded:
// a person's set_route or a retry naming another route during the fallback
// window is the route in force, and the restore must not walk it back.
func factoryEscalationSuperseded(i FactoryItem, event FactoryEvent) bool {
	cfg := factoryEscalationConfig(i)
	if cfg == nil || len(cfg.ImplementerFallback) == 0 {
		return false
	}
	for _, a := range i.Approvals {
		if a.ApprovedAt.Before(event.At) {
			continue
		}
		if !bytes.Equal(a.Config.ImplementerRouting, cfg.ImplementerFallback) {
			return true
		}
	}
	return false
}

// factoryEscalationRestore switches the implementer back to the route the
// approval before the fallback recorded, and journals the restore event. A
// route a later approval moved during the fallback window supersedes the rung:
// the restore is skipped and the journal says so, so the person's choice stays
// in force.
func factoryEscalationRestore(i *FactoryItem, now time.Time) error {
	event, ok := factoryEscalationFallbackEvent(*i)
	if !ok {
		return nil
	}
	if factoryEscalationSuperseded(*i, event) {
		i.History = append(i.History, FactoryEvent{
			At:      now,
			Kind:    factoryEscalationRestoreKind,
			Message: "implementer route moved after the fallback; the route was not restored",
			Auto:    true,
		})
		return nil
	}
	route := factoryEscalationRouteBefore(*i, event.At)
	if len(route) == 0 {
		return nil
	}
	appended, err := factoryAppendRouteOnlyApproval(i, FactoryCommand{
		Kind:               "set_route",
		ImplementerRouting: route,
		Reason:             "escalation restore",
	}, true, factoryRouteAutoKept, now)
	if err != nil {
		return err
	}
	message := "implementer route restored after the fallback rounds"
	if !appended {
		// The fallback route was already the route in force, so there is
		// nothing to move back: the journal says the route stands.
		message = "implementer route already stands on the route the approval before the fallback recorded"
	}
	i.History = append(i.History, FactoryEvent{
		At:      now,
		Kind:    factoryEscalationRestoreKind,
		Message: message,
		Auto:    true,
	})
	return nil
}

// factoryEscalationRouteBefore is the implementer route recorded on the
// approval whose ApprovedAt precedes at; when no approval precedes it (the
// fallback route change shares the event's clock reading), it is the approval
// before the route-only fallback approval.
func factoryEscalationRouteBefore(i FactoryItem, at time.Time) json.RawMessage {
	var route json.RawMessage
	found := false
	for _, a := range i.Approvals {
		if a.ApprovedAt.Before(at) {
			route = a.Config.ImplementerRouting
			found = true
		}
	}
	if found {
		return route
	}
	if n := len(i.Approvals); n > 1 && i.Approvals[n-1].RouteOnly {
		return i.Approvals[n-2].Config.ImplementerRouting
	}
	return nil
}
