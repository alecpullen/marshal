package bridge

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// factoryAutoSettleDelay is how long a recovery decision waits before the
// controller runs its own "Check again": a worker that is still finishing can
// settle the effect first (spec R1).
const factoryAutoSettleDelay = 30 * time.Second

// factoryAutoSettleOldLimitEvery is how often an old recovery decision naming a
// forge rate limit or outage is checked again before the forge answers. It is
// not limited to one check for each effect, and needs no effect at all.
const factoryAutoSettleOldLimitEvery = 5 * time.Minute

// factoryAutoReconcileKind is the journal entry the controller writes before
// its automatic reconcile, so a crash or a restart never repeats it (spec R2).
const factoryAutoReconcileKind = "auto_reconcile"

// factoryAutoSettleDue reports whether item's recovery decision is due its one
// automatic check at now: the item is parked on a recovery decision that is not
// the shutdown path, the delay has passed, and no automatic reconcile was
// journalled for the effect the decision is about.
func factoryAutoSettleDue(i FactoryItem, now time.Time) bool {
	if i.State != "needs_input" || i.Decision == nil || i.Decision.Kind != "recovery" {
		return false
	}
	if strings.Contains(i.Decision.Reason, factoryShutdownUnconfirmed) {
		return false
	}
	if now.Sub(i.Decision.CreatedAt) < factoryAutoSettleDelay {
		return false
	}
	last := factoryLastEffect(i)
	if last == nil {
		return false
	}
	for _, h := range i.History {
		if h.Kind == factoryAutoReconcileKind && h.EffectID == last.ID {
			return false
		}
	}
	return true
}

// factoryOldForgeLimitDecision reports whether d is the recovery decision an
// older build raised for a forge rate limit or outage: its reason contains the
// forge API error's own sentence, "forge API returned 403: ... rate limit", a
// 429, a 5xx, or a 401. The sentence can follow
// "set_draft outcome or worker ownership unconfirmed: " or
// "Checked again automatically at <time>: ".
func factoryOldForgeLimitDecision(d *FactoryDecision) bool {
	if d == nil || d.Kind != "recovery" {
		return false
	}
	_, rest, ok := strings.Cut(d.Reason, "forge API returned ")
	if !ok {
		return false
	}
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	if n == 0 {
		return false
	}
	status, err := strconv.Atoi(rest[:n])
	if err != nil {
		return false
	}
	switch {
	case status == 401:
		return true
	case status == 429:
		return true
	case status >= 500 && status <= 599:
		return true
	case status == 403:
		return strings.Contains(strings.ToLower(rest[n:]), "rate limit")
	}
	return false
}

// oldRateLimitAutoSettleDue reports whether item is a recovery decision an older
// build left in recovering for a forge rate limit or outage, due another
// automatic check: no pause is in force and one item is checked at most once in
// five minutes.
func (c *FactoryController) oldRateLimitAutoSettleDue(i FactoryItem, now time.Time) bool {
	if i.State != "recovering" || !factoryOldForgeLimitDecision(i.Decision) {
		return false
	}
	c.obsMu.Lock()
	pause := c.obs.pauseUntil
	ref, refused := c.obs.refused[i.RepoID]
	savedAt := c.obs.tokensSavedAt
	c.obsMu.Unlock()
	if !pause.IsZero() && now.Before(pause) {
		return false
	}
	if refused && now.Before(ref.next) {
		return false
	}
	var last time.Time
	for _, h := range i.History {
		if h.Kind == factoryAutoReconcileKind && h.At.After(last) {
			last = h.At
		}
	}
	if !last.IsZero() && now.Sub(last) < factoryAutoSettleOldLimitEvery {
		// A token saved after the last check sends it again at once.
		if savedAt.IsZero() || !last.Before(savedAt) {
			return false
		}
	}
	return true
}

// autoSettleRecoveries runs one automatic reconcile for every recovery
// decision that is due, following answerRecommendedQuestions: one item's conflict
// is not the pass's failure, and any other error is logged so it does not stop
// the items behind it.
//
// The attempt is journalled before reconcile runs, so a crash or a restart
// between the two never repeats it. The journal entry carries Auto, so the Studio
// can mark the factory's own check (spec R2, R3).
func (c *FactoryController) autoSettleRecoveries(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	for _, item := range c.store.List() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.Decision == nil || !factoryOwnsState(item.State) {
			continue
		}
		now := c.now()
		oldLimit := c.oldRateLimitAutoSettleDue(item, now)
		if !factoryAutoSettleDue(item, now) && !oldLimit {
			continue
		}
		if !c.autoSettles(item.ProjectRoot) {
			continue
		}
		last := factoryLastEffect(item)
		if last == nil && !oldLimit {
			continue
		}
		effectID := ""
		if last != nil {
			effectID = last.ID
		}
		updated, err := c.internalUpdate(item, factoryAutoReconcileKind, func(dst *FactoryItem) error {
			if dst.Decision == nil || dst.Decision.ID != item.Decision.ID || dst.State != item.State {
				return ErrFactoryConflict
			}
			dst.History = append(dst.History, FactoryEvent{
				At:       c.now(),
				Kind:     factoryAutoReconcileKind,
				EffectID: effectID,
				Message:  "checked again automatically",
				Auto:     true,
			})
			return nil
		})
		if err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			c.logItemError(item.ID, err)
			continue
		}
		next, err := c.reconcile(ctx, updated, false, "checked again automatically")
		if err != nil {
			var wait *factoryForgeWait
			if errors.As(err, &wait) || errors.Is(err, ErrFactoryConflict) {
				// Still waiting on the forge, or another writer won; the
				// decision stands and a later pass checks again.
				continue
			}
			c.logItemError(item.ID, err)
			continue
		}
		if next.Decision == nil || next.Decision.Kind != "recovery" {
			continue
		}
		if oldLimit {
			// An old rate-limit recovery keeps its own sentence so it is still
			// recognised and checked again after the next five minutes.
			continue
		}
		// The effect could not be proved, so the decision stays and says the
		// factory checked it again itself (spec R1).
		prefix := "Checked again automatically at " + c.now().Format(time.RFC3339) + ": "
		if strings.HasPrefix(next.Decision.Reason, prefix) {
			continue
		}
		if _, err := c.internalUpdate(next, factoryAutoReconcileKind+"_note", func(dst *FactoryItem) error {
			if dst.Decision == nil || dst.Decision.Kind != "recovery" || dst.Decision.ID != next.Decision.ID {
				return ErrFactoryConflict
			}
			dst.Decision.Reason = prefix + dst.Decision.Reason
			return nil
		}); err != nil && !errors.Is(err, ErrFactoryConflict) {
			c.logItemError(item.ID, err)
		}
	}
	return nil
}
