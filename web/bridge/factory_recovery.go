package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// factoryContinuationEvidence is what a worker session's own transcript proves
// about one delegated continuation. Known is false for a transcript the bridge
// could not read, and a transcript that proves no dispatch is the only thing
// that authorizes sending one: an unread session is never evidence of absence.
type factoryContinuationEvidence struct {
	Known      bool
	Dispatched bool
	Accepted   bool
	Report     string
	Turn       string
}

// factoryDelegatedEffect is the effect whose turn handed back delegated work.
// Only the newest effect can still be waiting: an earlier turn settled before
// the next effect was prepared.
func factoryDelegatedEffect(i FactoryItem) (FactoryEffect, bool) {
	if len(i.Effects) == 0 {
		return FactoryEffect{}, false
	}
	e := i.Effects[len(i.Effects)-1]
	if e.Delegated == nil {
		return FactoryEffect{}, false
	}
	if e.Status != "dispatched" && e.Status != "uncertain" {
		return FactoryEffect{}, false
	}
	return e, true
}

// factoryDelegatedSettled reports whether every child the delegated turn waited
// on is proven terminal by its own session's projection. A projection the
// bridge could not read, a child it does not name and a state it does not name
// as finished are all unknown work, so none of them is settled.
func factoryDelegatedSettled(d FactoryDelegatedTurn, obs FactoryObservation) bool {
	var projection *FactoryChildSession
	for n := range obs.Children {
		if obs.Children[n].SessionID == d.SessionID {
			projection = &obs.Children[n]
			break
		}
	}
	if projection == nil || !projection.Known {
		return false
	}
	terminal := make(map[int64]bool, len(projection.Children))
	for _, child := range projection.Children {
		terminal[child.ID] = child.Terminal
	}
	for _, id := range d.ChildIDs {
		if done, ok := terminal[id]; !ok || !done {
			return false
		}
	}
	return true
}

// factoryContinuationID names one continuation iteration. It is derived from the
// turn it continues, the children it waited on and the continuation that came
// before it, so the same iteration always derives the same identity — which is
// what makes a repeated attempt a conflict rather than a second prompt — while
// every further round is a new identity.
func factoryContinuationID(e FactoryEffect) string {
	d := e.Delegated
	if d == nil {
		return ""
	}
	ids := make([]string, len(d.ChildIDs))
	for n, id := range d.ChildIDs {
		ids[n] = strconv.FormatInt(id, 10)
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{e.ID, d.WorkerID, d.SessionID, d.ParentTurnID, strings.Join(ids, ","), d.ContinuationID}, "\x00")))
	return "cont-" + hex.EncodeToString(digest[:8])
}

// Recover examines every unfinished item before opening the dispatch gate.
// Ambiguous effects retain their ownership and need an explicit decision.
func (c *FactoryController) Recover(ctx context.Context) error {
	if c.store == nil || c.effects == nil {
		return ErrFactoryUnavailable
	}
	// A restart builds the waiting list again: every unfinished item is visited
	// below.
	c.obsMu.Lock()
	c.obs.forgeWaiting = nil
	c.obsMu.Unlock()
	var errs []error
	// Recovery visits every item at start-up, archived ones included (spec D3):
	// an unfinished item closed more than a day ago still needs its effects
	// reconciled.
	for _, item := range c.store.ListAll() {
		if err := ctx.Err(); err != nil {
			return err
		}
		// An OCR run still marked running at recovery has no process left to
		// finish it. It becomes unavailable once and is never repeated, so the
		// journal cannot present an interrupted run as clean (factory OCR D4).
		if factoryOCRHasRunning(item) {
			saved, err := c.internalUpdate(item, "ocr_interrupted", func(dst *FactoryItem) error {
				if !factoryOCRMarkInterrupted(dst) {
					return ErrFactoryConflict
				}
				return nil
			})
			if err != nil && !errors.Is(err, ErrFactoryConflict) {
				slog.Default().Warn("webbridge: factory recovery", "item", item.ID, "err", err)
				errs = append(errs, err)
				continue
			}
			if err == nil {
				item = saved
			}
		}
		if item.State == "draft" || item.State == "closed" || item.State == "stopped" || item.State == "discarded" {
			continue
		}
		for _, w := range item.Workers {
			if w.Parked {
				continue
			}
			if host, err := c.hostForWorker(item, &w); err == nil {
				_ = host.Reattach(ctx, item, w)
			}
		}
		// Once a rate limit is known, the items behind it are not read at the
		// forge: they are recorded as waiting too, after their workers are
		// reattached above.
		if pause := c.forgePauseUntil(); !pause.IsZero() && c.now().Before(pause) {
			c.recordForgeWaiting(item, &factoryForgeWait{Until: pause}, c.now())
			continue
		}
		if _, err := c.reconcile(ctx, item, false, ""); err != nil {
			var wait *factoryForgeWait
			if errors.As(err, &wait) {
				// A failure waiting can cure is neither an error nor a question:
				// the item is recorded as waiting and checked again once the
				// forge answers.
				c.recordForgeWaiting(item, wait, c.now())
				continue
			}
			if errors.Is(err, ErrFactoryConflict) {
				// Another writer won: the journal's state is the one that reads.
				continue
			}
			slog.Default().Warn("webbridge: factory recovery", "item", item.ID, "err", err)
			errs = append(errs, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.admitAfterRecovery()
	return errors.Join(errs...)
}

// factoryForgeWait is a forge failure that waiting can cure, met while an item
// was reconciled. Until is when a rate limit lifts, or zero.
type factoryForgeWait struct {
	Until time.Time
	Cause error
	// Refused is true when the forge refused the saved token.
	Refused bool
}

func (e *factoryForgeWait) Error() string {
	if e == nil {
		return "forge failure"
	}
	if e.Refused {
		return "forge refused the saved token: " + e.Cause.Error()
	}
	if !e.Until.IsZero() {
		return fmt.Sprintf("forge rate limited until %s: %v", e.Until.UTC().Format(time.RFC3339), e.Cause)
	}
	if e.Cause != nil {
		return "forge did not answer: " + e.Cause.Error()
	}
	return "forge did not answer"
}

func (e *factoryForgeWait) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// forgePauseUntil answers the recorded forge rate limit pause, or zero.
func (c *FactoryController) forgePauseUntil() time.Time {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	return c.obs.pauseUntil
}

// forgeDisplayName names the item's forge in the words its messages use.
func (c *FactoryController) forgeDisplayName(item FactoryItem) string {
	if n, ok := c.effects.(factoryForgeNamer); ok {
		if name := n.ForgeName(item); name != "" {
			return name
		}
	}
	return "The forge"
}

// forgeWaitReason is the sentence a status and a refused check-again use for a
// forge failure that waiting cures.
func forgeWaitReason(name string, until time.Time) string {
	if !until.IsZero() {
		return name + " is limiting requests until " + until.UTC().Format(time.RFC3339) + ". Marshal checks again by itself after that."
	}
	return name + " did not answer. Try again in a minute."
}

// forgeWaitMessage is the refusal a person's reconcile or recover command
// answers with when it meets a forge failure that waiting cures.
func (c *FactoryController) forgeWaitMessage(item FactoryItem, wait *factoryForgeWait) string {
	name := c.forgeDisplayName(item)
	if wait.Refused {
		return tokenRefusedReason(name)
	}
	return forgeWaitReason(name, wait.Until)
}

// recordForgeWaiting remembers that item is waiting for the forge to answer
// again, and the words its status says while it does.
func (c *FactoryController) recordForgeWaiting(item FactoryItem, wait *factoryForgeWait, now time.Time) {
	name := c.forgeDisplayName(item)
	reason := forgeWaitReason(name, wait.Until)
	if wait.Refused {
		reason = tokenRefusedReason(name)
	}
	rec := factoryForgeWaitRecord{
		reason: reason,
		since:  now,
		until:  wait.Until,
	}
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if c.obs.forgeWaiting == nil {
		c.obs.forgeWaiting = map[string]factoryForgeWaitRecord{}
	}
	if old, ok := c.obs.forgeWaiting[item.ID]; ok && !old.since.IsZero() {
		rec.since = old.since
	}
	c.obs.forgeWaiting[item.ID] = rec
}

// clearForgeWaiting ends an item's forge wait: the next reconcile settled it or
// left it a question of its own.
func (c *FactoryController) clearForgeWaiting(id string) {
	c.obsMu.Lock()
	delete(c.obs.forgeWaiting, id)
	c.obsMu.Unlock()
}

// isForgeWaiting reports whether the item waits for the forge to answer again.
func (c *FactoryController) isForgeWaiting(id string) bool {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	_, ok := c.obs.forgeWaiting[id]
	return ok
}

// forgeWaitRecord answers what the status says while the item waits for the
// forge.
func (c *FactoryController) forgeWaitRecord(id string) (factoryForgeWaitRecord, bool) {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	rec, ok := c.obs.forgeWaiting[id]
	return rec, ok
}

// forgeWaitingIDs is a snapshot of the items waiting for the forge.
func (c *FactoryController) forgeWaitingIDs() []string {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if len(c.obs.forgeWaiting) == 0 {
		return nil
	}
	ids := make([]string, 0, len(c.obs.forgeWaiting))
	for id := range c.obs.forgeWaiting {
		ids = append(ids, id)
	}
	return ids
}

// reconcileForgeWaiters reconciles the items Recover recorded as waiting for
// the forge, once a rate limit pause has lifted and each transient failure's
// backoff has passed. An item leaves the list when reconcile returns anything
// other than a wait.
func (c *FactoryController) reconcileForgeWaiters(ctx context.Context) error {
	ids := c.forgeWaitingIDs()
	if len(ids) == 0 {
		return nil
	}
	now := c.now()
	if pause := c.forgePauseUntil(); !pause.IsZero() && now.Before(pause) {
		return nil
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := c.store.Get(id)
		if err != nil || !factoryOwnsState(item.State) {
			c.clearForgeWaiting(id)
			continue
		}
		c.obsMu.Lock()
		f := c.obs.failing[id]
		backoff := f != nil && now.Before(f.next)
		ref, refused := c.obs.refused[item.RepoID]
		c.obsMu.Unlock()
		if backoff || (refused && now.Before(ref.next)) {
			continue
		}
		_, err = c.reconcile(ctx, item, false, "")
		var wait *factoryForgeWait
		switch {
		case errors.As(err, &wait):
			c.recordForgeWaiting(item, wait, c.now())
		case err != nil && !errors.Is(err, ErrFactoryConflict):
			c.clearForgeWaiting(id)
			c.logItemError(id, err)
		default:
			c.clearForgeWaiting(id)
		}
	}
	return nil
}

// forgeFailureWait answers the wait a reconcile stops for when failure is one
// waiting cures, or nil when the failure is permanent or a transient failure
// has outlasted factoryTransientWindow.
func (c *FactoryController) forgeFailureWait(item FactoryItem, failure error, class factoryObserveClass, until time.Time) *factoryForgeWait {
	if failure == nil {
		return nil
	}
	switch class {
	case observeRateLimited:
		return &factoryForgeWait{Until: until, Cause: failure}
	case observeUnauthorized:
		now := c.now()
		forgeName := c.forgeDisplayName(item)
		c.obsMu.Lock()
		c.noteTokenRefusalLocked(item.RepoID, forgeName, now)
		c.obsMu.Unlock()
		return &factoryForgeWait{Refused: true, Cause: failure}
	case observeCancelled:
		return &factoryForgeWait{Cause: failure}
	case observeTransient:
		now := c.now()
		c.obsMu.Lock()
		c.noteObserveOutcomeLocked(item.ID, failure, class, until, now)
		f := c.obs.failing[item.ID]
		expired := f != nil && now.Sub(f.since) >= factoryTransientWindow
		c.obsMu.Unlock()
		if expired {
			return nil
		}
		return &factoryForgeWait{Cause: failure}
	}
	return nil
}

// factorySeedDidNotRun reports a clean checkout still at the approved base,
// which proves the seed commit never landed.
func factorySeedDidNotRun(item FactoryItem, o FactoryObservation) bool {
	return o.Error == "" && !o.Dirty && item.BaseSHA != "" && o.HeadSHA == item.BaseSHA
}

// factoryRestackDidNotRun reports a restack that provably never rewrote the
// branch. Restack refuses before it touches anything when the checkout is not
// clean on the item's own branch, and a restack that ran leaves HEAD rebased
// onto the new base — a head of its own that nothing has published yet, so it
// is not the head the item's pull request records. A clean checkout still
// standing at that recorded head is therefore the refusal and nothing else.
//
// Without this, a restack that refused on its own precondition is journalled
// uncertain like an effect whose outcome nobody can read: no proof can settle
// it, an operator's attestation is refused while the worker's runtime is live,
// and both retry and accept refuse while an effect is uncertain. The item then
// waits forever on a rebase that never started.
//
// A dirty checkout is the same refusal when the rest of the proof stands: a
// restack that ran moved HEAD off the recorded head or left a rebase in
// progress, and an implementer's work in progress is uncommitted changes on the
// branch at the head it published. So the checkout must be on the item's own
// branch, at the recorded head, with no rebase or merge under way; with those,
// what the tree holds is the implementer's own work, which the restack
// refused to rebase over and never touched.
func factoryRestackDidNotRun(item FactoryItem, o FactoryObservation) bool {
	if o.Error != "" || o.HeadSHA == "" || len(item.PRs) == 0 {
		return false
	}
	if o.HeadSHA != item.PRs[len(item.PRs)-1].HeadSHA {
		return false
	}
	if !o.Dirty {
		return true
	}
	return item.Branch != "" && o.Branch == item.Branch && !o.InProgress
}

// factoryRestackRefusedOnBase reports whether the uncertain restack e is the
// refusal Restack makes before it changes anything because the checkout does not
// stand on the base the restack replays from, while the conflict of an earlier
// restack is still owed its repair round. That earlier restack moved the item's
// recorded base onto the new one without rebasing the branch, so a restack
// derived from the record names a base the checkout cannot descend from.
//
// The refusal was journalled as an uncertain outcome with a recovery event
// carrying its text, which is all the record there is, so that text is matched on
// a recovery event no older than the effect. A restack that failed any other way
// stays uncertain, and so does one with no repair owed before it: nothing else
// says the checkout was the thing that was wrong.
func factoryRestackRefusedOnBase(item FactoryItem, e FactoryEffect) bool {
	if !factoryRestackRefusalOnBaseJournalled(item, e) {
		return false
	}
	return factoryRestackRepairBefore(item, len(item.Effects)-1) != nil
}

// factoryRestackRefusedUnclean reports whether the uncertain restack e is the
// refusal Restack makes before it changes anything because the implementer's
// checkout is not clean on the item's own branch. The refusal changes nothing,
// and its text is what the journal records, matched on a recovery event no older
// than the effect. A restack that failed any other way stays uncertain.
func factoryRestackRefusedUnclean(item FactoryItem, e FactoryEffect) bool {
	if e.Kind != "restack" || e.Status != "uncertain" || e.Outcome != nil || len(item.Effects) == 0 || item.Effects[len(item.Effects)-1].ID != e.ID {
		return false
	}
	for _, h := range item.History {
		if h.Kind == "recovery" && !h.At.Before(e.CreatedAt) && strings.Contains(h.Message, "restack: factory: "+factoryRestackRequiresClean) {
			return true
		}
	}
	return false
}

// factoryRestackRefusedUncleanSettled reports whether the item's newest effect
// is a restack recovery settled as the definite refusal it is: the implementer's
// checkout was not clean on the item's own branch, so the restack changed
// nothing. The outcome carries that refusal text and no base, which is the same
// shape a restack that could not make its base has (factoryRestackRePlanOwed),
// so the refusal text is what tells the two apart: the refused restack never
// tried to make a base, and the implementer's round is what comes before it.
func factoryRestackRefusedUncleanSettled(i FactoryItem) bool {
	last := factoryLastEffect(i)
	return last != nil && last.Kind == "restack" && last.Status == "completed" && last.Outcome != nil &&
		last.Outcome.Error != "" && last.Outcome.BaseSHA == "" &&
		strings.Contains(last.Outcome.Error, factoryRestackRequiresClean)
}

// factoryRestackRefusalOnBaseJournalled reports whether e is the newest effect,
// a restack journalled uncertain, and a recovery event no older than it carries
// the text of the refusal Restack makes when the checkout does not stand on the
// base it replays from. The refusal changes nothing; whether a repair was owed
// before it is what factoryRestackRefusedOnBase adds.
func factoryRestackRefusalOnBaseJournalled(item FactoryItem, e FactoryEffect) bool {
	if e.Kind != "restack" || e.Status != "uncertain" || e.Outcome != nil || len(item.Effects) == 0 || item.Effects[len(item.Effects)-1].ID != e.ID {
		return false
	}
	for _, h := range item.History {
		if h.Kind == "recovery" && !h.At.Before(e.CreatedAt) && strings.Contains(h.Message, "restack: factory: "+factoryRestackNotOnBase) {
			return true
		}
	}
	return false
}

// factoryRestackRefusedOffBase reports a restack that refused on its base with nothing
// owed before it, while the checkout is observed clean on the item's own branch
// at the head the journal recorded. That is the branch standing off a base the
// journal says it is on — a conflicted restack moved the item onto the new base
// and the repair that followed published without merging it — and the refusal
// is exactly the fault Restack now answers as an owed merge. The observation
// is the proof the checkout is as the refusal left it, so it is not read for an
// item whose work in progress makes the tree anything but clean.
func factoryRestackRefusedOffBase(item FactoryItem, e FactoryEffect, o FactoryObservation) bool {
	if e.ExpectedBase == "" || o.Dirty || o.InProgress {
		return false
	}
	if o.Branch != "" && item.Branch != "" && o.Branch != item.Branch {
		return false
	}
	return factoryRestackRefusalOnBaseJournalled(item, e) && factoryRestackDidNotRun(item, o)
}

// settleRestackOffBase gives an item whose restack refused on its base the merge
// that restack could not make. The restack is completed as the definite outcome
// it would have had: the base the journal named is the one the branch has to
// take, which the implementer's repair merges. The recovery decision that named
// the refusal is cleared and no attestation is needed or recorded.
func (c *FactoryController) settleRestackOffBase(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	copy := factoryCopy(item)
	copy.Effects[len(copy.Effects)-1].Status = "dispatched"
	next, err := CompleteFactoryEffect(copy, e.ID, FactoryOutcome{
		EffectID:  e.ID,
		BaseSHA:   e.ExpectedBase,
		Error:     factoryRestackOffBaseReason(e.ExpectedBase, e.ExpectedBase, nil),
		Confirmed: true,
	}, c.now())
	if err != nil {
		return item, err
	}
	if next.Decision != nil && next.Decision.Kind == "recovery" {
		next.Decision = nil
	}
	if next.State == "needs_input" || next.State == "recovering" {
		next.State = factoryStateAfterRecovery(next.Effects[len(next.Effects)-1])
	}
	return c.internalUpdate(item, "reconciled", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
}

// factoryRestackNotRunReason says what was observed about a checkout whose
// restack never rewrote the branch: whether it was clean, which branch it was
// on, and that it stands at the head the journal recorded. A dirty checkout is
// the restack's own precondition refusing over uncommitted work, and is named
// so; a clean one is not, because the restack can stop for other reasons.
func factoryRestackNotRunReason(item FactoryItem, o FactoryObservation) string {
	where := "the item's own branch"
	if o.Branch != "" {
		where = "branch " + o.Branch
		if o.Branch != item.Branch {
			where += " (not the item's own)"
		}
	}
	if o.Dirty {
		return fmt.Sprintf("the restack did not run: the checkout was not clean (it holds uncommitted changes) on %s, and it still stands at the head the journal recorded", where)
	}
	return fmt.Sprintf("the restack did not run: the checkout was clean on %s, and it still stands at the head the journal recorded, so the restack stopped before it rewrote anything", where)
}

// settleRestackRefusedOnBase records that the restack refused and rewrote
// nothing, and gives the item back to the repair of the conflict it still owes.
// The recovery decision that named the refusal is cleared, the item goes back to
// the state its step runs in, and no round is used and no attestation is needed
// or recorded: the next derivation is the repair turn on the base the conflicting
// restack named (the failed restack is passed over, factoryRestackRepairBefore).
func (c *FactoryController) settleRestackRefusedOnBase(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	return c.internalUpdate(item, "restack_refused_cleared", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		const msg = "the restack refused before it changed anything: the checkout does not stand on the base it replays from, because the conflict of the earlier restack has not been repaired yet"
		last.Status = "completed"
		last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: msg, Confirmed: true}
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.Stack != nil && dst.Stack.State == factoryStackRestacking {
			dst.Stack.State = factoryStackStacked
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "restack_refused_cleared", EffectID: e.ID, Message: msg, Auto: true})
		return nil
	})
}

// settleRestackRefusedUnclean records that the restack refused on its own
// precondition and rewrote nothing: the checkout was not clean on the item's own
// branch. The effect is completed with a confirmed error, the recovery decision
// that named the refusal is cleared, and the item goes back to the state its
// step runs in. No round is used and nothing is dispatched: the implementer's
// next round is the derivation's own, which commits or sets aside its
// uncommitted work before the next restack.
//
// The stack is left at factoryStackRestacking, which is the journal's only
// durable record that a restack is still owed: the plan recorded each need's
// head when the base was made, so factoryRestackNeeded reads the needs as
// unmoved however far the restack's replaced base moved them. The restack is
// therefore derived again once the implementer's round has published, exactly
// as the answered-question path keeps it owed.
func (c *FactoryController) settleRestackRefusedUnclean(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	return c.internalUpdate(item, "restack_refused_cleared", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		const msg = "the restack refused before it changed anything: the implementer's checkout is not clean on the item's own branch"
		last.Status = "completed"
		last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: "factory: " + factoryRestackRequiresClean, Confirmed: true}
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "restack_refused_cleared", EffectID: e.ID, Message: msg, Auto: true})
		return nil
	})
}

// executing reports whether an execution of the effect id is in flight in this
// controller.
// factoryPublishDidNotLand reports whether an unconfirmed publish is known to
// have changed nothing: the checkout is clean with a head of its own, and the
// remote branch still holds exactly the head the item had published, which is
// what a push that was rejected or never sent leaves behind. A push that landed
// leaves the remote at the checkout's head, which the publish outcome accepts
// instead, and a remote at any other commit is someone else's work, so neither
// is read as "did not land". A first publish has no published head to compare
// with and is never settled this way.
func factoryPublishDidNotLand(item FactoryItem, o FactoryObservation) bool {
	expected := factoryPublishExpected(item)
	return expected != "" && o.Error == "" && !o.Dirty && o.HeadSHA != "" && o.HeadSHA != expected && o.RemoteHead == expected
}

func (c *FactoryController) executing(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.execCancels[id]
	return ok
}

// factorySpawnDidNotRun reports whether an uncertain spawn provably made no
// worker. A spawn persists its ownership tag before any runtime can begin work,
// and the tag is the only evidence recovery accepts for it (Observe), so an
// observation that read cleanly and found no agent carrying this effect's tag
// proves nothing was started. A tagged agent the spawn never gave a session to
// (a startRuntime or session/new that failed after the tag was written) is not
// a worker the spawn made, so it does not count as one here.
func factorySpawnDidNotRun(e FactoryEffect, o FactoryObservation) bool {
	if o.Error != "" {
		return false
	}
	for _, w := range o.Workers {
		if w.SpawnEffectID == e.ID && w.SessionID != "" {
			return false
		}
	}
	return true
}

func recoveryStopConfirmed(item FactoryItem, obs FactoryObservation) bool {
	for _, w := range item.Workers {
		if !w.Parked && (!obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || !obs.WorkIdle) {
			return false
		}
	}
	// The children a turn launched are its work too: a stop is confirmed only
	// when each one is proven terminal by its own session's projection. An
	// unread projection is unknown work, never a settled stop.
	if e, ok := factoryDelegatedEffect(item); ok && len(e.Delegated.ChildIDs) > 0 && !factoryDelegatedSettled(*e.Delegated, obs) {
		return false
	}
	return true
}

// factoryDraftStep reports whether kind only changes a pull request's draft
// flag: set_ready or set_draft.
func factoryDraftStep(kind string) bool {
	return kind == "set_ready" || kind == "set_draft"
}

// factoryDraftStepMerged reports that the observation read the item's own
// delivery pull request, by number, and it merged.
func factoryDraftStepMerged(item FactoryItem, obs FactoryObservation) bool {
	if obs.Error != "" || obs.PR == nil || len(item.PRs) == 0 {
		return false
	}
	return obs.PR.Number == item.PRs[len(item.PRs)-1].Number && obs.PR.State == "merged"
}

// factoryStopUnsettled reports whether the item is stopping and its last
// effect is a worker turn whose outcome is uncertain. The scheduler skips
// an item with an uncertain effect, so nothing else finishes this stop
// before the next daemon start (factory stop settles D1).
func factoryStopUnsettled(i FactoryItem) bool {
	if i.State != "stopping" || len(i.Effects) == 0 || len(i.Workers) == 0 {
		return false
	}
	e := i.Effects[len(i.Effects)-1]
	return e.Status == "uncertain" && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review" || factoryDraftStep(e.Kind))
}

// settleCancelledStops finishes each stopping item whose last step is an
// uncertain worker turn, once its workers are observed idle. Without that
// proof the item is left as it is for the next pass: reconcile is not
// called, because it would raise a recovery decision over the person's stop
// (factory stop settles D1, D2).
func (c *FactoryController) settleCancelledStops(ctx context.Context) error {
	for _, item := range c.store.List() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !factoryStopUnsettled(item) || c.executing(item.Effects[len(item.Effects)-1].ID) {
			continue
		}
		obs, err := c.effects.Observe(ctx, item)
		if err != nil || !recoveryStopConfirmed(item, obs) {
			continue
		}
		if _, err := c.reconcile(ctx, item, false, ""); err != nil && !errors.Is(err, ErrFactoryConflict) {
			c.logItemError(item.ID, err)
		}
	}
	return nil
}

// factoryStaleReviewerProved reports whether the item and observation prove the
// exact reviewer one review effect names is owned, its runtime, turn and active
// work idle, and its checkout head readable and other than the one the review
// was dispatched for (factory stop recovery F2, R2). Any unknown reading is no
// proof, so the recovery decision stands.
func factoryStaleReviewerProved(i FactoryItem, e FactoryEffect, o FactoryObservation) bool {
	if e.Kind != "review" || e.Worker == nil || e.Worker.Role != "reviewer" || e.Worker.SessionID == "" {
		return false
	}
	if !o.RuntimeKnown || !o.TurnIdle || !o.ActiveWorkKnown || !o.WorkIdle {
		return false
	}
	if o.HeadSHA == "" || o.HeadSHA == e.ExpectedHead {
		return false
	}
	owned := false
	for _, w := range i.Workers {
		if w.AgentID == e.Worker.AgentID && w.SessionID == e.Worker.SessionID && w.Role == e.Worker.Role && w.SpawnEffectID == e.Worker.SpawnEffectID {
			owned = !w.Parked
		}
	}
	if !owned {
		return false
	}
	for _, w := range o.Workers {
		if w.AgentID == e.Worker.AgentID && w.SessionID == e.Worker.SessionID && w.Role == e.Worker.Role && w.SpawnEffectID == e.Worker.SpawnEffectID {
			return !w.Parked
		}
	}
	return false
}

// settleStaleReview completes a review whose checkout head differed from the
// one it was dispatched for, once the exact idle reviewer proved it (factory
// stop recovery F2, R2, R3). The stale report is discarded as evidence no
// one can use, the reviewer is parked through the normal park effect, and the
// machine-readable failure code is recorded on the effect. The next derivation
// starts a fresh reviewer at the round's head, spending no repair round and
// asking nothing of a person.
func settleStaleReview(i FactoryItem, e *FactoryEffect, o FactoryOutcome, effectID string, now time.Time) (FactoryItem, error) {
	out := factoryCopy(o)
	out.EffectID = effectID
	out.Confirmed = true
	out.Report = nil
	e.Status = "completed"
	e.Outcome = &out
	e.FailureCode = factoryFailureReviewCheckoutChanged
	// The obsolete reviewer is parked through the normal park effect, which
	// records the reviewer it releases and the step the item resumes into: the
	// round's current review, which the #577 head check turns into a fresh
	// reviewer at the round's head.
	park := factoryNext(&i, "park", "reviewer", 0, now)
	park.Worker = e.Worker
	park.ResumeTo = "review"
	last := &i.Effects[len(i.Effects)-1]
	last.Status = "completed"
	last.Worker = e.Worker
	last.ResumeTo = "review"
	last.Outcome = &FactoryOutcome{EffectID: last.ID, Confirmed: true}
	for n := range i.Workers {
		// The park matches the exact reviewer the proof authorised: the same
		// agent, session, role and spawn effect factoryStaleReviewerProved
		// required, so no other reviewer row can be released.
		if e.Worker != nil && i.Workers[n].AgentID == e.Worker.AgentID && i.Workers[n].SessionID == e.Worker.SessionID && i.Workers[n].Role == e.Worker.Role && i.Workers[n].SpawnEffectID == e.Worker.SpawnEffectID {
			i.Workers[n].Parked = true
		}
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "stale_review_settled", EffectID: effectID,
		Message: fmt.Sprintf("the review's checkout stood at a head other than %s; the stale report was discarded and the reviewer parked for a fresh review at the round's head", e.ExpectedHead)})
	return i, nil
}

// recoveryOutcome accepts only evidence that identifies the exact effect.
// There is no ACP completion receipt for an interrupted model prompt. A
// continuation is accepted only on the proof its own session's transcript
// carries, which the caller reads before calling this.
func (c *FactoryController) recoveryOutcome(ctx context.Context, item FactoryItem, e FactoryEffect, o FactoryObservation, proof factoryContinuationEvidence) (FactoryOutcome, bool) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "spawn":
		var matches []FactoryWorker
		for _, w := range o.Workers {
			if w.SpawnEffectID == e.ID && w.Role == e.WorkerRole && w.AgentID != "" && w.SessionID != "" {
				matches = append(matches, w)
			}
		}
		if len(matches) != 1 {
			return out, false
		}
		out.Worker = &matches[0]
	case "seed":
		// Seed creates the owned branch and commits locally; it never pushes.
		// A remote head is therefore not evidence of a seed, and requiring one
		// would leave every seed effect permanently unconfirmed. The seed
		// commit landing on a clean checkout is the evidence.
		if o.Error != "" || o.Dirty || o.HeadSHA == "" || o.TreeSHA == "" || o.HeadSHA == item.BaseSHA {
			return out, false
		}
		out.HeadSHA, out.TreeSHA = o.HeadSHA, o.TreeSHA
	case "publish":
		if o.Error != "" || o.Dirty || o.HeadSHA == "" || o.TreeSHA == "" || o.RemoteHead != o.HeadSHA {
			return out, false
		}
		if e.ExpectedHead != "" && o.RemoteHead == e.ExpectedHead {
			return out, false
		}
		out.HeadSHA, out.TreeSHA = o.HeadSHA, o.TreeSHA
	case "create_pr":
		// The base is the stack's branch for a stacked item and the target
		// branch for a legacy one, so a recovery compares the pull request
		// against the base the factory would have made it against (spec §4.2,
		// decision 7) rather than against the target branch alone, which would
		// never adopt a stacked item's draft.
		if len(item.Approvals) == 0 || o.Error != "" || o.PR == nil || o.PR.Number <= 0 || !o.PR.Draft || o.PR.State != "open" || o.PR.HeadRef != item.Branch || o.PR.BaseRef != factoryPRBase(item) || o.PR.HeadSHA == "" {
			return out, false
		}
		out.PR = o.PR
	case "park", "resume":
		if e.Worker == nil {
			return out, false
		}
		found := false
		for _, w := range o.Workers {
			matchingSession := w.SessionID == e.Worker.SessionID
			if e.Kind == "resume" && factoryFreshResume(item, e) {
				matchingSession = w.SessionID != "" && w.SessionID != e.Worker.SessionID
			}
			if w.AgentID == e.Worker.AgentID && matchingSession && w.SpawnEffectID == e.Worker.SpawnEffectID && w.Parked == (e.Kind == "park") {
				found = true
				if e.Kind == "resume" {
					out.Worker = &w
				}
			}
		}
		if !found {
			return out, false
		}
	case "set_ready", "set_draft":
		if o.Error != "" || o.PR == nil || o.PR.Number <= 0 || o.PR.HeadSHA != e.ExpectedHead || o.PR.BaseSHA != e.ExpectedBase || o.PR.Draft != (e.Kind == "set_draft") {
			return out, false
		}
		out.PR = o.PR
	case "implement", "describe", "review":
		if e.Delegated != nil {
			return c.recoveryContinuationOutcome(ctx, item, e, o, proof)
		}
		if factoryStaleReviewerProved(item, e, o) {
			// The exact reviewer is owned and idle and its checkout head is
			// readable and off the one the review was dispatched for: a
			// definite invalid review, not an unknown outcome (factory stop
			// recovery F2, R2). Its findings are discarded and the reviewer
			// parks for a fresh review at the round's head.
			out.Confirmed = true
			out.Error = (&factoryReviewCheckoutChangedError{Expected: e.ExpectedHead, Head: o.HeadSHA}).Error()
			out.FailureCode = factoryFailureReviewCheckoutChanged
			out.HeadSHA, out.TreeSHA = o.HeadSHA, o.TreeSHA
			return out, true
		}
		// An ordinary worker prompt has no completion receipt: its report
		// reached the journal or it did not.
		return out, false
	default:
		return out, false
	}
	return out, true
}

// recoveryContinuationOutcome accepts a continuation's report only when the
// worker session's own transcript proves the dispatch ran and wrote a fresh
// report for this worker and this candidate. The turn is bound by the prompt the
// bridge sent, with the named continuation ID kept for the legacy fallback. A
// prompt that was sent with no proof stays unknown: it is never accepted and
// never re-sent.
func (c *FactoryController) recoveryContinuationOutcome(ctx context.Context, item FactoryItem, e FactoryEffect, o FactoryObservation, proof factoryContinuationEvidence) (FactoryOutcome, bool) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	d := e.Delegated
	if d == nil || e.Worker == nil || d.ContinuationID == "" || !proof.Accepted {
		return out, false
	}
	// A report is never accepted while children a continuation launched remain
	// running or unknown.
	if len(d.ChildIDs) > 0 && !factoryDelegatedSettled(*d, o) {
		return out, false
	}
	var worker *FactoryWorker
	for n := range o.Workers {
		if o.Workers[n].AgentID == d.WorkerID {
			worker = &o.Workers[n]
			break
		}
	}
	if worker == nil || worker.SessionID != d.SessionID || worker.Role != e.Worker.Role {
		return out, false
	}
	// A recovered report is accepted on its own terms when it already parses as
	// a legacy JSON report — that costs no extra call. A turn that reported in
	// plain markdown is synthesized through the same seam a live turn uses, and
	// a synthesis that fails or is unavailable leaves the effect uncertain
	// rather than guessing: recovery never fabricates a result.
	report, err := parseFactoryReport(proof.Report, e.ID, worker.Role, e.Kind, e.ExpectedBase, e.ExpectedHead, factoryReviewRequiredAnswerIDs(item, e))
	if err != nil {
		synthesizer, ok := c.effects.(factoryReportSynthesizer)
		if !ok {
			return out, false
		}
		var event string
		report, event, err = synthesizer.SynthesizeRecoveredReport(ctx, item, e, *worker, proof.Report)
		if err != nil {
			return out, false
		}
		out.ReportEvent = event
	}
	out.Report = &report
	out.Worker = worker
	out.Continuation = d.ContinuationID
	if report.Outcome == "needs_input" {
		return out, true
	}
	out.BaseSHA = item.BaseSHA
	if worker.Role == "reviewer" {
		if o.Dirty || o.HeadSHA == "" || o.HeadSHA != e.ExpectedHead {
			return out, false
		}
		out.HeadSHA, out.TreeSHA = o.HeadSHA, o.TreeSHA
		return out, true
	}
	if o.Error != "" || o.Dirty || o.HeadSHA == "" || o.TreeSHA == "" {
		return out, false
	}
	// A recovered completion is accepted on exactly the evidence a live turn is:
	// every isolated child of the session must have reached the head being
	// reported, or the recovery is not proven and the effect stays uncertain
	// (design D2).
	if err := c.checkDelegatedIntegration(ctx, item, *worker, factoryChildSession(o, worker.SessionID), o.HeadSHA, &report); err != nil {
		return out, false
	}
	out.HeadSHA, out.TreeSHA = o.HeadSHA, o.TreeSHA
	return out, true
}

// factoryContinuationSeams is the two reads a delegated continuation needs from
// an adapter: what the worker session's own transcript proves, and how to run
// the second turn that report is asked for.
type factoryContinuationSeams interface {
	ContinuationEvidence(context.Context, FactoryItem, FactoryEffect) (factoryContinuationEvidence, error)
	Continue(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error)
}

func (c *FactoryController) continuationSeams() (factoryContinuationSeams, bool) {
	seams, ok := c.effects.(factoryContinuationSeams)
	return seams, ok
}

// reconcileDelegated reconciles a turn that handed back delegated work. A
// waiting turn resumes its cycle; a prepared continuation is sent only when the
// session provably has none, and a dispatched one is accepted only on the fresh
// report that names it. Everything else becomes uncertain and surfaces the
// existing recovery decision: nothing here re-sends a prompt on a guess, and a
// report is never accepted while new children remain running or unknown.
func (c *FactoryController) reconcileDelegated(ctx context.Context, item FactoryItem, e FactoryEffect, obs FactoryObservation, attest bool, reason string) (FactoryItem, error) {
	d := *e.Delegated
	if item.State == "stopping" {
		// A stop owns this turn's children: cancel them and wait for terminal
		// outcomes. The stop path above completes the effect once they are
		// proven stopped.
		return c.stopDelegated(ctx, item, e, obs)
	}
	switch d.State {
	case "", factoryDelegatedWaiting, factoryDelegatedAbandoned:
		// The turn is still waiting on its children: the scheduler resumes the
		// cycle, and no prompt is sent from here. A continuation an
		// attestation settled is terminal and has nothing left to reconcile.
		return item, nil
	case factoryDelegatedPrepared:
		proof, err := c.continuationEvidence(ctx, item, e)
		if err != nil || !proof.Known {
			return c.delegatedUncertain(item, e, "continuation dispatch cannot be proven absent: "+factoryReason(err))
		}
		if proof.Dispatched {
			return c.delegatedUncertain(item, e, "continuation was dispatched without a recorded dispatch")
		}
		// The send itself is reserved by dispatchPreparedContinuation on the way
		// through dispatchContinuation, so a restart that meets a fence leaves the
		// continuation prepared and sends it after admission reopens. Recovery
		// observes and reconciles; it never dispatches around the gate.
		return c.dispatchPreparedContinuation(ctx, item, e)
	case factoryDelegatedDispatched, factoryDelegatedUncertain:
		proof, err := c.continuationEvidence(ctx, item, e)
		if err == nil {
			if out, ok := c.recoveryOutcome(ctx, item, e, obs, proof); ok {
				next, completeErr := CompleteFactoryEffect(factoryCopy(item), e.ID, out, c.now())
				if completeErr != nil {
					return c.delegatedUncertain(item, e, "continuation report rejected: "+completeErr.Error())
				}
				next.Version = item.Version
				next.Decision = nil
				next.History = append(next.History, FactoryEvent{At: c.now(), Kind: "continuation_accepted", EffectID: e.ID, Message: d.ContinuationID})
				return c.internalUpdate(item, "continuation_accepted", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
			}
		}
		// A continuation whose turn kept running through the restart is
		// collected from that turn when its worker's runtime is live; only a
		// worker whose runtime is gone falls through to the recovery
		// decision.
		if next, ok := c.collectWorkerEffect(item, e); ok {
			return next, nil
		}
		w := factoryDelegatedWorker(item, e)
		if attest {
			refused := factoryWorkerAttestationRefusal(item, w, obs, reason)
			if refused == "" && !factoryDelegatedSettled(d, obs) && !factoryWorkerGone(obs, w.AgentID) {
				// The worker's children are not proven stopped and its runtime
				// is not absent, so they may still be running: an attestation
				// that the worker stopped cannot settle them.
				refused = "the turn's child work is not proven stopped"
			}
			if refused != "" {
				return c.delegatedUncertain(item, e, "attestation refused: "+refused)
			}
			return c.attestEffect(item, e, w, reason)
		}
		if d.State == factoryDelegatedUncertain {
			// A delegated turn left uncertain says why it still is, so the
			// timeline and the decision card tell the person what settles it.
			msg := "continuation outcome unconfirmed"
			if factoryWorkerGone(obs, w.AgentID) {
				msg = "worker runtime gone; confirm worker " + w.AgentID + " stopped to settle"
			}
			if item.Decision != nil && item.Decision.Reason == msg {
				return item, nil
			}
			return c.delegatedUncertain(item, e, msg)
		}
		return c.delegatedUncertain(item, e, "continuation outcome unconfirmed: "+factoryReason(err))
	}
	return c.delegatedUncertain(item, e, "continuation state "+d.State+" is not reconcilable")
}

// attestEffect records the operator's attestation that the effect's worker known
// stopped, completing the effect with an unconfirmed outcome.
//
// The attestation is journalled as the park it stands for, so the rest of the
// journal reads it the way it reads any other park: the worker it released, and
// the step the retry that follows resumes (spec §3.3). The step is derived
// from the completed effect, because a failed turn resumes that turn and never
// the step it would have handed on to. A delegated continuation the
// attestation settles becomes terminal: nothing of it is re-sent or reconciled.
func (c *FactoryController) attestEffect(item FactoryItem, e FactoryEffect, known FactoryWorker, reason string) (FactoryItem, error) {
	return c.internalUpdate(item, "attested", func(dst *FactoryItem) error {
		now := c.now()
		last := &dst.Effects[len(dst.Effects)-1]
		last.Status = "completed"
		last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: "operator attested previous worker stopped: " + known.AgentID + "; " + reason, Confirmed: false}
		if d := last.Delegated; d != nil {
			next := *d
			next.State = factoryDelegatedAbandoned
			last.Delegated = &next
		}
		attested := known
		derive := factoryCopy(*dst)
		derive.Decision = nil
		derive.State = "needs_input"
		last.Worker = &attested
		last.ResumeTo = factoryResumeTo(derive, now)
		// Parked, so the reconcile pass stops asking after a runtime the
		// attestation has already accounted for and the lane the worker
		// held is released to the factory.
		for n := range dst.Workers {
			if dst.Workers[n].AgentID == known.AgentID {
				dst.Workers[n].Parked = true
			}
		}
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "operator_attestation", EffectID: e.ID, Message: "previous worker " + known.AgentID + " stopped: " + reason})
		factoryDecision(dst, "worker_failed", factoryWorkerStoppedReason, now)
		return nil
	})
}

// stopDelegated asks the children this turn owns to stop and waits for their
// terminal outcomes. An acknowledgement is not one, so the item keeps stopping
// until the projection says each child finished.
func (c *FactoryController) stopDelegated(ctx context.Context, item FactoryItem, e FactoryEffect, obs FactoryObservation) (FactoryItem, error) {
	worker := factoryDelegatedWorker(item, e)
	absent := factoryWorkerGone(obs, worker.AgentID)
	if e.BootID != "" && e.BootID != c.bootID() && (absent || (obs.RuntimeKnown && obs.TurnIdle)) {
		// A delegated turn from an earlier boot whose worker's turn is idle, or
		// whose runtime is gone, cannot still have children running: their
		// parent process is gone. The stop settles them as abandoned by that
		// restart rather than waiting for a projection that will never report
		// them terminal.
		return c.settleStoppedDelegated(item, e)
	}
	if !factoryDelegatedSettled(*e.Delegated, obs) && !absent {
		if err := c.cancelDelegatedChildren(ctx, item); err != nil {
			_, _ = c.internalUpdate(item, "stop_cancel_children", func(dst *FactoryItem) error {
				c.journalStopCancelChildren(dst, e.ID, err.Error())
				return nil
			})
		}
	}
	if recoveryStopConfirmed(item, obs) {
		return c.internalUpdate(item, "stop_confirmed_idle", func(dst *FactoryItem) error {
			last := &dst.Effects[len(dst.Effects)-1]
			last.Status = "completed"
			last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: "stopped after turn and child work observed terminal", Confirmed: false}
			dst.Decision = nil
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "stop_observed_idle", EffectID: e.ID, Message: "turn and every child observed terminal; prompt outcome unknown"})
			return nil
		})
	}
	return c.internalUpdate(item, "stop_wait_children", func(dst *FactoryItem) error {
		factoryDecision(dst, "recovery", "waiting for the turn's child work to stop", c.now())
		dst.State = "stopping"
		return nil
	})
}

// journalStopCancelChildren appends the stop_cancel_children_uncertain event
// unless the item's newest such event already says the same thing in this boot.
// A cancellation that keeps failing journals once per reason per boot, so the
// journal does not grow a record on every pass that retries it.
func (c *FactoryController) journalStopCancelChildren(dst *FactoryItem, effectID, message string) {
	key := dst.ID + "\x00" + message
	for n := len(dst.History) - 1; n >= 0; n-- {
		h := dst.History[n]
		if h.Kind != "stop_cancel_children_uncertain" {
			continue
		}
		c.noteMu.Lock()
		seen := c.stopCancelSeen[key]
		c.noteMu.Unlock()
		if h.Message != message || !seen {
			break
		}
		return
	}
	c.noteMu.Lock()
	if c.stopCancelSeen == nil {
		c.stopCancelSeen = map[string]bool{}
	}
	c.stopCancelSeen[key] = true
	c.noteMu.Unlock()
	dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "stop_cancel_children_uncertain", EffectID: effectID, Message: message})
}

// delegatedUncertain records a continuation whose dispatch or outcome the
// bridge cannot prove. The effect stops being schedulable and the existing
// recovery decision is what surfaces it; nothing is retried from here.
func (c *FactoryController) delegatedUncertain(item FactoryItem, e FactoryEffect, reason string) (FactoryItem, error) {
	return c.internalUpdate(item, "continuation_uncertain", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Delegated == nil {
			return ErrFactoryConflict
		}
		next := *last.Delegated
		next.State = factoryDelegatedUncertain
		last.Delegated = &next
		last.Status = "uncertain"
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "continuation_uncertain", EffectID: e.ID, Message: reason})
		factoryDecision(dst, "recovery", reason, c.now())
		return nil
	})
}

// continuationEvidence reads the transcript proof one delegated continuation
// needs. An adapter that cannot read it proves nothing.
func (c *FactoryController) continuationEvidence(ctx context.Context, item FactoryItem, e FactoryEffect) (factoryContinuationEvidence, error) {
	seams, ok := c.continuationSeams()
	if !ok {
		return factoryContinuationEvidence{}, fmt.Errorf("%w: continuation evidence unsupported", ErrFactoryUncertain)
	}
	return seams.ContinuationEvidence(ctx, item, e)
}

// factoryReason renders an error for a journaled decision.
func factoryReason(err error) string {
	if err == nil {
		return "no proof in the worker session's transcript"
	}
	return err.Error()
}

// factoryTurnCollectingReason is what a status says while the factory is
// collecting a live worker's turn that kept running through a restart: the step
// is in flight again, and nothing about it is the person's to decide.
const factoryTurnCollectingReason = "Marshal restarted while this step was running; it is finishing"

// factoryCollectingTurn reports what the journal says while the recovery pass is
// collecting the item's newest effect, or "" when it is not.
//
// The effect is in flight again, its worker's turn is the one the journal
// named, and the newest word on the item is that the turn kept running through
// a restart. An item that carries a decision of its own asks the person: the
// collection is the factory's work and never hides that.
func factoryCollectingTurn(item FactoryItem) string {
	e := factoryLastEffect(item)
	if e == nil || e.Status != "dispatched" || e.Kind != "implement" && e.Kind != "review" {
		return ""
	}
	if e.Worker == nil || e.TurnID == "" || e.PreTurn == nil || e.Delegated != nil || item.Decision != nil {
		return ""
	}
	for n := len(item.History) - 1; n >= 0; n-- {
		if h := item.History[n]; h.Kind == "turn_collecting" && h.EffectID == e.ID {
			return h.Message
		}
	}
	return ""
}

// collectTurn journals that the recovery pass is collecting the live turn of the
// item's newest effect e: the item carries no recovery decision, its state is
// the step's own again, and the effect is in flight until its outcome is
// journalled.
func (c *FactoryController) collectTurn(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	return c.internalUpdate(item, "turn_collecting", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID {
			return ErrFactoryConflict
		}
		last.Status = "dispatched"
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.Decision == nil && dst.State != "stopping" && (dst.State == "needs_input" || dst.State == "recovering") {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "turn_collecting", EffectID: e.ID, Message: factoryTurnCollectingReason})
		return nil
	})
}

// factoryNoNewReport reports whether err is the invalid result a turn's
// collection returns when the turn has reported nothing new: no final report,
// or nothing since the one the journal already recorded. That is not a failure
// of the turn — the collection proved nothing — so the effect stays dispatched
// for a later pass to collect again.
func factoryNoNewReport(err error) bool {
	return errors.Is(err, ErrFactoryInvalidResult) && strings.Contains(err.Error(), "no new final report in turn")
}

// factoryCollectFailed reports whether the recovery pass already collected
// effect e's turn and the collection failed: the journal records a
// turn_collecting_failed event for it. The item holds the recovery decision
// the failure raised, and a later pass does not collect the same turn again
// (fast restart, R2 decision 2).
func factoryCollectFailed(item FactoryItem, e FactoryEffect) bool {
	for n := len(item.History) - 1; n >= 0; n-- {
		if h := item.History[n]; h.Kind == "turn_collecting_failed" && h.EffectID == e.ID {
			return true
		}
	}
	return false
}

// factoryCollectRetries is how many times the recovery pass collects a turn
// again after a collection whose report synthesis failed for a transient
// reason. The journal's turn_collecting_failed events for the effect are the
// count, so no field of its own is needed and the bound survives a restart.
const factoryCollectRetries = 2

// factoryCollectRetryable reports whether effect e's failed collection may be
// tried again: the newest turn_collecting_failed event for it is an uncertain
// outcome — nothing answered, as when a report's answer stream was cut off or
// its synthesis call timed out — the retries are not spent, and the item's only
// question is that recovery.
//
// Without it such a failure latches the item: the effect stays uncertain, so a
// retry is refused, and a check again leaves it to the latch. A collection only
// reads the turn and asks for its report, so reading it again re-sends nothing.
// A report the controller rejected is never retried here: another call would
// only transcribe the same turn differently; nor is a turn the session no longer
// names, which is not an uncertain outcome.
func factoryCollectRetryable(item FactoryItem, e FactoryEffect) bool {
	if item.Decision != nil && item.Decision.Kind != "recovery" {
		return false
	}
	failures, newest := 0, ""
	for _, h := range item.History {
		if h.Kind == "turn_collecting_failed" && h.EffectID == e.ID {
			failures++
			newest = h.Message
		}
	}
	return failures > 0 && failures <= factoryCollectRetries &&
		(e.FailureCode == factoryFailureReportUnwritable || factoryCollectUncertainText(newest))
}

// factoryCollectUncertainText reports whether a journalled collection failure
// is an uncertain outcome rather than a definite one.
func factoryCollectUncertainText(text string) bool {
	return strings.Contains(text, ErrFactoryUncertain.Error()) && !strings.Contains(text, ErrFactoryInvalidResult.Error())
}

// factoryCollector is one background collection of a dispatched worker effect.
// It is identified by its pointer, so a collector's clean-up removes its own
// cancel and never a newer collector's for the same effect.
type factoryCollector struct {
	itemID string
	cancel context.CancelFunc
}

// factoryCollectableTurn reports whether effect e is a worker turn the next image
// can collect from the worker's own session: an implement, describe or review
// turn that names its turn, its pre-turn facts and its worker. A describe turn
// is the implementer's, so it is collectable on the same terms. A turn that
// handed back delegated work is collectable too while its continuation is
// dispatched or uncertain: the continuation's own turn is the one the journal
// names, so a restart that met it in flight reads its outcome from that turn
// instead of asking a person to settle a step the factory can read.
//
// The recovery pass collects such an effect from where the journal left it; a
// shutdown leaves only a worker turn with no delegated work dispatched
// (factoryShutdownCollectableTurn), so a continuation the shutdown met is left
// uncertain as before and collected from there.
func factoryCollectableTurn(e FactoryEffect) bool {
	if e.Kind != "implement" && e.Kind != "describe" && e.Kind != "review" {
		return false
	}
	if e.TurnID == "" || e.PreTurn == nil {
		return false
	}
	if e.Delegated == nil {
		return e.Worker != nil
	}
	if e.Delegated.State != factoryDelegatedDispatched && e.Delegated.State != factoryDelegatedUncertain {
		return false
	}
	// A continuation names the worker its own turn runs on; the effect's worker
	// row is the same worker when it was recorded, and a journal written before
	// it was names only the continuation's identity.
	return e.Delegated.WorkerID != "" || e.Worker != nil
}

// factoryShutdownCollectableTurn reports whether a shutdown (Quiesce) leaves
// effect e dispatched for the next image to collect: a worker turn the next
// image can collect from the worker's own session, which has no delegated work.
// A turn that handed back a continuation is marked uncertain by the shutdown as
// before — the journal records that the continuation was sent, and the next
// image's recovery pass is what collected the turn it names, from the uncertain
// step the shutdown left (fast restart, R2 decision 6).
func factoryShutdownCollectableTurn(e FactoryEffect) bool {
	return e.Delegated == nil && factoryCollectableTurn(e)
}

// factoryEffectWorkerFor is the worker an effect's turn runs on: the worker the
// effect itself names, or — for a delegated continuation whose effect names no
// worker row — the item's own row for the worker the continuation names. A
// journal may carry only the continuation's identity, and the item's rows are
// where that worker's session and checkout are recorded. ok is false when
// neither names a worker, so nothing is guessed.
func factoryEffectWorkerFor(item FactoryItem, e FactoryEffect) (FactoryWorker, bool) {
	if e.Worker != nil {
		return *e.Worker, true
	}
	if e.Delegated == nil || e.Delegated.WorkerID == "" {
		return FactoryWorker{}, false
	}
	for _, w := range item.Workers {
		if w.AgentID == e.Delegated.WorkerID && w.SessionID == e.Delegated.SessionID {
			return w, true
		}
	}
	return FactoryWorker{}, false
}

// collectWorkerEffect completes a dispatched worker effect from the turn the
// journal named, when that worker's runtime is live again (fast restart, R2
// decision 6). It reports whether it handled the effect — either taken it over
// or already attempted a collection of this turn and seen it fail; false leaves
// it to the recovery decision, as every in-flight step was before this existed.
//
// The collection runs beside the recovery pass: a turn that is still running is
// waited for, and blocking the daemon's start-up on a half-hour implementer turn
// is exactly what a restart is meant to stop doing. The effect stays dispatched
// — in flight — until the outcome is journalled.
func (c *FactoryController) collectWorkerEffect(item FactoryItem, e FactoryEffect) (FactoryItem, bool) {
	if c.effects == nil {
		return item, false
	}
	if !factoryCollectableTurn(e) {
		return item, false
	}
	if c.executing(e.ID) {
		// The turn is being run by this process: nothing a restart left is
		// waiting to be collected.
		return item, false
	}
	worker, ok := factoryEffectWorkerFor(item, e)
	if !ok {
		// No worker row names the session to ask: nothing here can collect
		// the turn, and the recovery decision is what settles the step.
		return item, false
	}
	host, err := c.hostForWorker(item, &worker)
	if err != nil || !host.WorkerLive(context.Background(), item, worker) {
		// The worker's runtime is gone: its session cannot be asked anything.
		return item, false
	}
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return item, false
	}
	if _, running := c.collectCancels[e.ID]; running {
		// One collector per effect: a collection already runs for this effect,
		// so the recovery pass leaves the effect to it rather than starting
		// another, and a second collection never asks the same turn twice.
		c.mu.Unlock()
		return item, true
	}
	c.mu.Unlock()
	if factoryCollectingTurn(item) == "" {
		if factoryCollectFailed(item, e) && !factoryCollectRetryable(item, e) {
			// A collection of this turn was tried and failed: the item holds
			// the recovery decision it raised, and another pass does not
			// collect the same turn again (fast restart, R2 decision 2). A
			// collection that failed with an uncertain outcome is the
			// exception, up to factoryCollectRetries times: reading the turn
			// again re-sends nothing, and asking for its report may answer.
			return item, true
		}
		next, err := c.collectTurn(item, e)
		if err != nil {
			// The item moved under the collection, so what it asks is not this
			// step's any more: the journal's state is the one that reads.
			return item, false
		}
		item = next
	}
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return item, false
	}
	collectCtx, cancel := context.WithCancel(context.Background())
	collector := &factoryCollector{itemID: item.ID, cancel: cancel}
	c.collectCancels[e.ID] = collector
	c.collectors.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.collectors.Done()
		defer c.finishCollector(e.ID, collector)
		// The turn outlives the recovery pass, so the read runs on a lifetime of
		// its own rather than the pass's — but not one no shutdown can close:
		// Quiesce cancels it, Collect reports the cancellation, and the effect
		// stays dispatched for the next boot to collect.
		out, err := host.CollectTurn(withFactoryEffect(collectCtx, e.ID), item, e)
		c.applyCollected(item, e, out, err)
	}()
	return item, true
}

// finishCollector ends one collection: it forgets the collector only if it is
// still the effect's own, and cancels its context.
func (c *FactoryController) finishCollector(effectID string, collector *factoryCollector) {
	c.mu.Lock()
	if c.collectCancels[effectID] == collector {
		delete(c.collectCancels, effectID)
	}
	c.mu.Unlock()
	collector.cancel()
}

// applyCollected journals what a collected turn proved: the step completed, the
// delegated work it handed back, or — when nothing named the turn any more — an
// uncertain effect with the recovery decision every unreadable step raises.
//
// factoryClearSettledRecovery clears the recovery decision raised for effect
// effectID once that effect is completed and no effect is dispatched or
// uncertain: the step settled and the decision was only about its outcome. The
// item takes the state its next step runs in, as factoryStateAfterRecovery does.
func factoryClearSettledRecovery(dst *FactoryItem, effectID string) {
	if dst.Decision == nil || dst.Decision.Kind != "recovery" {
		return
	}
	var settled *FactoryEffect
	for n := range dst.Effects {
		e := &dst.Effects[n]
		if e.ID == effectID {
			settled = e
			continue
		}
		if e.Status == "dispatched" || e.Status == "uncertain" {
			return
		}
	}
	if settled == nil || settled.Status != "completed" {
		return
	}
	dst.Decision = nil
	if dst.State == "recovering" || dst.State == "needs_input" {
		dst.State = factoryStateAfterRecovery(*settled)
	}
}

// A step the journal left uncertain because the bridge shut down before its turn
// ended, or because its dispatch was cancelled, is completed too: the turn the
// journal names the collection read is proof of what the step did, whatever the
// shutdown or the cancellation left in the journal (fast restart, R2 decision
// 6). That settles journals written by an image before a shutdown left the
// turn in flight.
func (c *FactoryController) applyCollected(item FactoryItem, e FactoryEffect, out FactoryOutcome, err error) {
	c.mu.Lock()
	closing := c.closing
	c.mu.Unlock()
	if closing {
		return
	}
	latest, getErr := c.store.Get(item.ID)
	if getErr != nil {
		return
	}
	if len(latest.Effects) == 0 {
		return
	}
	last := latest.Effects[len(latest.Effects)-1]
	if last.ID != e.ID || (last.Status != "dispatched" && last.Status != "uncertain") {
		return
	}
	// A step uncertain when the collection started is either still uncertain,
	// or — when the collection put it back in flight — the step the journal
	// says is being collected.
	uncertain := last.Status == "uncertain" || factoryCollectingTurn(latest) != ""
	if errors.Is(err, ErrFactoryTurnEndedNoReport) {
		// The turn the journal names has ended and reported nothing new: the
		// collection proved the turn ended without a report, so the step is
		// re-dispatched within the same bounded, journalled stall budget a
		// stalled stream uses, rather than left dispatched forever.
		c.mu.Lock()
		serr := c.settleStreamStalled(latest, e, "the turn ended without a report", "")
		c.mu.Unlock()
		if serr == nil {
			c.Wake()
		}
		return
	}
	if err != nil && factoryNoNewReport(err) {
		// The collection proved nothing: the turn has not reported anything
		// new yet, so the effect stays dispatched exactly as the collection
		// found it and a later pass collects the same turn again. Nothing is
		// journalled and no decision is raised.
		return
	}
	if err != nil {
		// Nothing proved what this turn did, so the step stays uncertain and the
		// person's recovery decision stands, exactly as an unreadable dispatch
		// did before a turn could be named. The failed attempt is journalled so
		// a later pass does not collect the same turn again; a step that is
		// already uncertain is left exactly as it stands.
		_, uerr := c.internalUpdate(latest, "collected_uncertain", func(dst *FactoryItem) error {
			last := &dst.Effects[len(dst.Effects)-1]
			if last.ID != e.ID || last.Status != "dispatched" {
				return ErrFactoryConflict
			}
			last.Status = "uncertain"
			if d := last.Delegated; d != nil && d.State != factoryDelegatedUncertain {
				next := *d
				next.State = factoryDelegatedUncertain
				last.Delegated = &next
			}
			var reportUnread *factoryReportUnreadError
			if errors.As(err, &reportUnread) {
				last.FailureCode = factoryFailureReportUnwritable
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "turn_collecting_failed", EffectID: e.ID, Message: err.Error()})
			if dst.State != "stopping" {
				factoryDecision(dst, "recovery", err.Error(), c.now())
			}
			return nil
		})
		if uerr == nil {
			c.Wake()
		}
		return
	}
	if out.Delegated != nil {
		delegated := *out.Delegated
		_, uerr := c.internalUpdate(latest, "collected_delegated", func(dst *FactoryItem) error {
			last := &dst.Effects[len(dst.Effects)-1]
			if last.ID != e.ID || (last.Status != "dispatched" && last.Status != "uncertain") {
				return ErrFactoryConflict
			}
			if last.Status == "uncertain" {
				// The turn is in flight again, waiting on the children it
				// launched: the step keeps its dispatch and the recovery
				// decision goes, exactly as a dispatched turn's does.
				last.Status = "dispatched"
				if dst.Decision != nil && dst.Decision.Kind == "recovery" {
					dst.Decision = nil
				}
				dst.State = factoryStateAfterRecovery(e)
			}
			last.Delegated = &delegated
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "delegated_waiting", EffectID: e.ID, Message: fmt.Sprintf("waiting on %d child(ren) the collected turn launched", len(delegated.ChildIDs))})
			return nil
		})
		if uerr == nil {
			c.Wake()
		}
		return
	}
	if out.EffectID == "" {
		out.EffectID = e.ID
	}
	copy := factoryCopy(latest)
	copy.Effects[len(copy.Effects)-1].Status = "dispatched"
	next, cerr := CompleteFactoryEffect(copy, e.ID, out, c.now())
	if cerr != nil {
		// The outcome was rejected, so what the step did is not proved: the
		// effect becomes uncertain with the recovery decision every unreadable
		// step raises, rather than staying dispatched with no collector.
		_, uerr := c.internalUpdate(latest, "collected_uncertain", func(dst *FactoryItem) error {
			last := &dst.Effects[len(dst.Effects)-1]
			if last.ID != e.ID || (last.Status != "dispatched" && last.Status != "uncertain") {
				return ErrFactoryConflict
			}
			last.Status = "uncertain"
			if d := last.Delegated; d != nil && d.State != factoryDelegatedUncertain {
				next := *d
				next.State = factoryDelegatedUncertain
				last.Delegated = &next
			}
			var reportUnread *factoryReportUnreadError
			if errors.As(cerr, &reportUnread) {
				last.FailureCode = factoryFailureReportUnwritable
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "turn_collecting_failed", EffectID: e.ID, Message: cerr.Error()})
			if dst.State != "stopping" {
				factoryDecision(dst, "recovery", cerr.Error(), c.now())
			}
			return nil
		})
		if uerr == nil {
			c.Wake()
		}
		return
	}
	if latest.State == "recovering" && next.State == "recovering" {
		next.State = factoryStateAfterRecovery(e)
	}
	if uncertain && next.State == "needs_input" {
		// The step completed although the shutdown left it for a person: the
		// item returns to the state its step runs in, exactly as it does after
		// a recovery of that kind.
		next.State = factoryStateAfterRecovery(e)
	}
	factoryClearSettledRecovery(&next, e.ID)
	if uncertain {
		next.History = append(next.History, FactoryEvent{At: c.now(), Kind: "collected", EffectID: e.ID,
			Message: "the turn the journal named was collected after the step was left uncertain; its outcome completes the " + e.Kind + " step"})
	}
	_, uerr := c.internalUpdate(latest, "collected", func(dst *FactoryItem) error {
		*dst = next
		dst.Version = latest.Version
		return nil
	})
	if uerr == nil {
		c.Wake()
	}
}

// factoryNoEffectInFlight reports whether every effect the item journalled has
// settled: nothing is dispatched or uncertain waiting on the forge or a worker to
// say how it ended. A decision the person is asked on a settled item is the
// item's to act on; one asked while an effect is still in flight waits until
// that effect is reconciled.
func factoryNoEffectInFlight(item FactoryItem) bool {
	for _, e := range item.Effects {
		if e.Status == "dispatched" || e.Status == "uncertain" {
			return false
		}
	}
	return true
}

// settleRunningEffect clears a recovery decision from an item whose step this
// process is running, and puts it back in the state the step runs in. A
// person's own decision stands: the step settling is the factory's work and
// never clears it.
func (c *FactoryController) settleRunningEffect(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	if item.Decision != nil && item.Decision.Kind != "recovery" {
		return item, nil
	}
	want := factoryStateAfterRecovery(e)
	clearDecision := item.Decision != nil && item.Decision.Kind == "recovery"
	if !clearDecision && item.State == want {
		return item, nil
	}
	return c.internalUpdate(item, "running_step", func(dst *FactoryItem) error {
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.Decision == nil {
			dst.State = want
		}
		return nil
	})
}

func (c *FactoryController) reconcile(ctx context.Context, item FactoryItem, attest bool, reason string) (FactoryItem, error) {
	if factoryHeld(item) && item.State != "stopping" {
		// A held item starts nothing and raises no recovery decision: an
		// effect in flight stays recorded as the hold leaves it, and is
		// settled when the hold is released (H2). A stop already recorded
		// still settles below, so a held stopping item is never wedged.
		return item, nil
	}
	if e := factoryLastEffect(item); e != nil && e.Status == "dispatched" && c.executing(e.ID) && item.State != "stopping" {
		// This process is running the step now, so nothing about it is
		// unconfirmed: it settles by itself. A recovery decision the item
		// already carried is cleared and the item takes the state its step
		// runs in.
		return c.settleRunningEffect(item, *e)
	}
	for _, w := range item.Workers {
		if w.Parked {
			continue
		}
		if host, err := c.hostForWorker(item, &w); err == nil {
			_ = host.Reattach(ctx, item, w)
		}
	}
	if e := factoryLastEffect(item); e != nil && e.Kind == "publish" && (e.Status == "dispatched" || e.Status == "uncertain") {
		if next, handled, err := c.reconcileDetachedPublish(ctx, item, *e); handled {
			return next, err
		}
	}
	obs, observeErr := c.effects.Observe(ctx, item)
	if observeErr != nil {
		obs.Error = observeErr.Error()
	}
	failure := factoryObservationFailure(obs, observeErr)
	class, until := classifyObservationFailure(ctx, failure, c.now())
	if class == observeRateLimited {
		c.obsMu.Lock()
		c.noteForgeRateLimitLocked(item.ID, until, failure)
		c.obsMu.Unlock()
	}
	if len(item.Effects) > 0 {
		e := item.Effects[len(item.Effects)-1]
		if e.Status == "dispatched" || e.Status == "uncertain" {
			if item.State == "stopping" && len(item.Workers) > 0 && recoveryStopConfirmed(item, obs) &&
				((e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review") || (factoryDraftStep(e.Kind) && !c.executing(e.ID))) {
				return c.internalUpdate(item, "stop_confirmed_idle", func(dst *FactoryItem) error {
					last := &dst.Effects[len(dst.Effects)-1]
					last.Status = "completed"
					msg, event := "stopped after turn and active work observed idle", "turn and active work observed idle; prompt outcome unknown"
					if factoryDraftStep(e.Kind) {
						msg = "stopped before the " + e.Kind + " step was confirmed"
						event = "every worker is idle; whether the " + e.Kind + " step ran is unknown"
					}
					last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: msg, Confirmed: false}
					dst.Decision = nil
					dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "stop_observed_idle", EffectID: e.ID, Message: event})
					return nil
				})
			}
			// A turn the worker's process refused while a drain closed its gate never
			// started. Older journals recorded that refusal as an uncertain outcome
			// with a recovery decision, which neither a retry nor an attestation
			// (the worker's runtime is live and idle) can clear.
			if factoryDrainRefusedDispatch(item, e) && !c.executing(e.ID) {
				return c.settleDrainRefusal(item, e)
			}
			// A park recorded as uncertain while its worker was still busy did
			// nothing to the worker; once the worker is seen idle the step goes
			// back to be tried rather than leaving the item on the question. An
			// observation that already proves the worker parked completes the
			// park below instead.
			if e.Kind == "park" && e.Status == "uncertain" && item.State != "stopping" && !c.executing(e.ID) && obs.Error == "" && recoveryStopConfirmed(item, obs) {
				if _, complete := c.recoveryOutcome(ctx, item, e, obs, factoryContinuationEvidence{}); !complete {
					return c.settleBusyPark(item, e)
				}
			}
			// A turn the worker's model provider refused with a limit ended
			// without an outcome to doubt. Older journals recorded it as
			// uncertain with a recovery decision, which a retry refuses and an
			// attestation cannot clear while the worker's runtime is live.
			if provider, ok := factoryProviderLimitedDispatch(item, e); ok && !c.executing(e.ID) {
				return c.settleProviderLimitRecovery(item, e, provider)
			}
			// A restart the factory can prove took this effect is recovered by
			// the factory itself, the way its kind allows (design D1). It comes
			// before everything below that reads the turn's own progress: a
			// process that died holding the turn cannot have advanced it, so
			// its continuation state, its "did not run" reading and its
			// unconfirmed-outcome question are all beside the point.
			if saved, recovered, err := c.reconcileRestartCasualty(ctx, item, e, obs); recovered || err != nil {
				return saved, err
			}
			// An acceptance criterion evaluation in flight when the process
			// stopped is interrupted: every criterion with no recorded result
			// for this effect is recorded interrupted explicitly, never left
			// uncertain (design D4).
			if e.Kind == "verify_criteria" && !c.executing(e.ID) {
				return c.settleCriteriaInterrupted(item, e)
			}
			// A turn that handed back delegated work is reconciled against the
			// continuation it journaled, never against the observation alone.
			if e.Delegated != nil {
				return c.reconcileDelegated(ctx, item, e, obs, attest, reason)
			}
			// A step whose turn the journal named is collected from that turn
			// when its worker's runtime is live: the agent kept the turn running
			// across the restart, and session/turn says how it ended. Only a turn
			// that is gone, or one the agent no longer names, stays uncertain
			// (fast restart, R2 decision 6).
			if next, ok := c.collectWorkerEffect(item, e); ok {
				return next, nil
			}
			if out, ok := c.recoveryOutcome(ctx, item, e, obs, factoryContinuationEvidence{}); ok {
				// CompleteFactoryEffect only accepts a dispatched intent.
				copy := factoryCopy(item)
				copy.Effects[len(copy.Effects)-1].Status = "dispatched"
				next, err := CompleteFactoryEffect(copy, e.ID, out, c.now())
				if err == nil {
					factoryClearSettledRecovery(&next, e.ID)
					if (e.Kind == "spawn" || e.Kind == "resume") && !obs.RuntimeKnown {
						factoryDecision(&next, "recovery", "worker found; runtime and active work remain unconfirmed", c.now())
						next.State = "recovering"
					} else if item.State == "recovering" && next.State == "recovering" {
						next.State = factoryStateAfterRecovery(e)
					}
					if next.Decision == nil && next.State == "needs_input" {
						// The step the reconcile just confirmed is the factory's
						// own: an item that still reads as stopped on a decision
						// no longer carries one, so it holds the state its step
						// runs in rather than a decisionless needs_input.
						next.State = factoryStateAfterRecovery(e)
					}
					return c.internalUpdate(item, "reconciled", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
				}
			}
			if factoryDraftStep(e.Kind) && !c.executing(e.ID) && factoryDraftStepMerged(item, obs) {
				// The item's own pull request merged, so whether the draft or
				// ready step ran no longer matters (factory merged step E1).
				return c.internalUpdate(item, "draft_step_merged", func(dst *FactoryItem) error {
					last := &dst.Effects[len(dst.Effects)-1]
					if last.ID != e.ID || (last.Status != "dispatched" && last.Status != "uncertain") {
						return ErrFactoryConflict
					}
					msg := "the pull request merged, so whether the " + e.Kind + " step ran no longer matters"
					last.Status = "completed"
					last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: msg, Confirmed: true}
					if dst.Decision != nil && dst.Decision.Kind == "recovery" {
						dst.Decision = nil
					}
					if dst.State == "recovering" {
						dst.State = factoryStateAfterRecovery(e)
					}
					dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "draft_step_merged", EffectID: e.ID, Message: msg})
					return nil
				})
			}
			if e.Kind == "seed" && !c.executing(e.ID) && factorySeedDidNotRun(item, obs) {
				// A clean checkout still at the approved base proves the seed
				// never ran. Record a definite failure so the operator can
				// retry it instead of leaving the item uncertain forever.
				copy := factoryCopy(item)
				copy.Effects[len(copy.Effects)-1].Status = "dispatched"
				next, err := CompleteFactoryEffect(copy, e.ID, FactoryOutcome{
					EffectID:  e.ID,
					Error:     "seed did not run: checkout is clean at the approved base",
					Confirmed: true,
				}, c.now())
				if err == nil {
					return c.internalUpdate(item, "seed_not_run", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
				}
			}
			if e.Kind == "restack" && !c.executing(e.ID) && factoryRestackRefusedOnBase(item, e) {
				return c.settleRestackRefusedOnBase(item, e)
			}
			if e.Kind == "restack" && !c.executing(e.ID) && factoryRestackRefusedOffBase(item, e, obs) {
				// The restack refused because the branch does not stand on the
				// base the journal replays from, and the checkout is clean at the
				// recorded head, so nothing was rewritten. A retry would derive
				// the same restack and the same refusal; the merge of that base
				// is the implementer's repair, which is what the item is given.
				return c.settleRestackOffBase(item, e)
			}
			if e.Kind == "restack" && !c.executing(e.ID) && factoryRestackRefusedUnclean(item, e) {
				// The restack refused on its own precondition and rewrote
				// nothing: the checkout was not clean on the item's own branch.
				// That is a definite outcome, not an unreadable effect the
				// person can only stop; the implementer's next round is the
				// derivation's own.
				return c.settleRestackRefusedUnclean(item, e)
			}
			if e.Kind == "restack" && !c.executing(e.ID) && factoryRestackDidNotRun(item, obs) {
				// The checkout still stands at the head the journal recorded, on
				// the item's own branch with no rebase under way, so the restack
				// refused on its own precondition and never rewrote the branch.
				// Record that as the definite failure it is: an uncertain effect
				// refuses every retry, and this one has no outcome to wait for.
				// Nothing is re-run from here — a restack failing for any other
				// reason would otherwise re-run on every recovery pass — so the
				// person's retry is what continues the item.
				return c.internalUpdate(item, "restack_not_run", func(dst *FactoryItem) error {
					last := &dst.Effects[len(dst.Effects)-1]
					msg := factoryRestackNotRunReason(item, obs)
					last.Status = "completed"
					last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: msg, Confirmed: true}
					dst.Stage = e.Kind
					dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "restack_not_run", EffectID: e.ID, Message: msg})
					factoryDecision(dst, "worker_failed", msg, c.now())
					return nil
				})
			}
			if e.Kind == "publish" && !c.executing(e.ID) && factoryPublishDidNotLand(item, obs) {
				// The remote still holds the head the item published, so the
				// push changed nothing. Record a definite failure so the retry
				// publishes again — through the publish path as it stands now,
				// which a rejected push may not have had when it ran — instead
				// of leaving the item uncertain forever: a retry is refused
				// while an effect is uncertain.
				copy := factoryCopy(item)
				copy.Effects[len(copy.Effects)-1].Status = "dispatched"
				next, err := CompleteFactoryEffect(copy, e.ID, FactoryOutcome{
					EffectID:  e.ID,
					Error:     "publish did not land: the remote branch is still at " + factorySeedShortSHA(obs.RemoteHead),
					Confirmed: true,
				}, c.now())
				if err == nil {
					return c.internalUpdate(item, "publish_not_landed", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
				}
			}
			if e.Kind == "spawn" && !c.executing(e.ID) && factorySpawnDidNotRun(e, obs) {
				// No agent carries this spawn's ownership tag, so it started
				// nothing. Record a definite failure so the operator can retry
				// it instead of leaving the item uncertain forever.
				//
				// Only a spawn with no execution in flight: a recover sent while
				// a spawn still waits for its slot would otherwise mark it not
				// run, and the spawn would then start a worker no item owns. A
				// spawn that completes between this check and the write below
				// changes the item's version, so the write conflicts.
				copy := factoryCopy(item)
				copy.Effects[len(copy.Effects)-1].Status = "dispatched"
				next, err := CompleteFactoryEffect(copy, e.ID, FactoryOutcome{
					EffectID:  e.ID,
					Error:     "spawn did not run: no agent carries its ownership tag",
					Confirmed: true,
				}, c.now())
				if err == nil {
					return c.internalUpdate(item, "spawn_not_run", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
				}
			}
			refused := ""
			if attest {
				refused = factoryAttestationRefusal(item, e, obs, reason)
			}
			if attest && refused == "" {
				known := factoryAttestedWorker(item, &e)
				return c.attestEffect(item, e, known, reason)
			}
			// An effect a cancellation or a bridge shutdown left uncertain is
			// classified from the observation the pass already reads, after every
			// proof that settles an effect on its own terms has had its chance
			// (factory cancel reconciliation D1). It comes before the recovery
			// decision only when it settles the effect, and it never re-sends
			// what it cannot prove safe.
			if factoryCancelInterrupted(item, e) {
				if next, handled, err := c.reconcileCancelInterrupted(item, e, obs); handled || err != nil {
					return next, err
				}
			}
			if wait := c.forgeFailureWait(item, failure, class, until); wait != nil {
				return item, wait
			}
			return c.internalUpdate(item, "recovering", func(dst *FactoryItem) error {
				stopping := dst.State == "stopping"
				msg := fmt.Sprintf("%s outcome or worker ownership unconfirmed", e.Kind)
				if obs.Error != "" {
					msg += ": " + obs.Error
				}
				if refused != "" {
					msg += "; attestation refused: " + refused
				}
				if note := c.factoryPendingQuestionNote(ctx, item, e.Worker); note != "" {
					// The worker is waiting on a question: the recovery
					// message names it rather than leaving the person to
					// read an unconfirmed outcome (factory worker
					// questions D4).
					msg += "; " + note
				}
				last := &dst.Effects[len(dst.Effects)-1]
				if last.Status == "dispatched" || last.Status == "uncertain" {
					if last.Kind == "review" && obs.HeadSHA != "" && obs.HeadSHA != last.ExpectedHead {
						// The checkout the review finished on is readable and off
						// the head the review was dispatched for, but the idle
						// proof that would settle it is missing, so recoveryOutcome
						// refused: the recovery decision stands and its cause is
						// the outcome the bridge cannot confirm, never the
						// replacement a proved stale checkout promises (R3, R4).
						last.FailureCode = factoryFailureOutcomeUnconfirmed
					} else if (last.Kind == "implement" || last.Kind == "describe" || last.Kind == "review") && last.FailureCode == "" {
						last.FailureCode = factoryFailureOutcomeUnconfirmed
					}
				}
				factoryDecision(dst, "recovery", msg, c.now())
				if stopping {
					dst.State = "stopping"
				} else {
					dst.State = "recovering"
				}
				return nil
			})
		}
	}
	if item.State == "stopping" && !recoveryStopConfirmed(item, obs) {
		if wait := c.forgeFailureWait(item, failure, class, until); wait != nil {
			return item, wait
		}
		return c.internalUpdate(item, "stop_wait", func(dst *FactoryItem) error {
			factoryDecision(dst, "recovery", "waiting for turn and active work to stop", c.now())
			dst.State = "stopping"
			return nil
		})
	}
	if saved, settled, err := c.settleRestartRefusal(item, obs); settled || err != nil {
		return saved, err
	}
	for _, w := range item.Workers {
		if factoryWorkerRestartLost(item, obs, w) {
			// A restart took this worker's process, and nothing the journal holds
			// is in flight: the worker was idle, and its saved session is
			// intact. That is not unconfirmed work, so no recovery question is
			// raised for it. A step already refused for want of it, or waiting
			// to be sent to it, is settled by parking the worker so the
			// derivation resumes it; with nothing owed it is left as it is, and
			// the first step that needs it settles the same way when it is
			// dispatched.
			if last := factoryLastEffect(item); item.Decision == nil && last.Status == "prepared" && (last.Kind == "implement" || last.Kind == "describe" || last.Kind == "review") && last.Delegated == nil && last.Worker != nil && last.Worker.AgentID == w.AgentID {
				step := *last
				return c.internalUpdate(item, "worker_restarted", func(dst *FactoryItem) error {
					return factorySettleRestartedWorker(dst, step, w, c.now())
				})
			}
			continue
		}
		if !w.Parked && factoryWorkerAbsent(item, obs, w) && item.Decision != nil && item.Decision.Kind != "recovery" {
			// A restart took this worker's process and the item is stopped for
			// the person with a decision of its own. Replacing that decision
			// with a recovery question would hide it, and the worker has
			// nothing running to confirm: the controller parks it on its next
			// pass (parkWaiting), which is all that is owed.
			continue
		}
		if !w.Parked && (!obs.RuntimeKnown || !obs.ActiveWorkKnown || !obs.TurnIdle || !obs.WorkIdle) {
			// Every effect has settled, so the unconfirmed worker is between
			// steps and no effect names it: a daemon restart took its runtime,
			// and reattach cannot bring a host worker back. The attestation is
			// the operator's way out here exactly as it is for an effect in
			// flight, and is held to the same refusals.
			refused := ""
			if attest && factoryAttestable(item, w) {
				refused = factoryWorkerAttestationRefusal(item, w, obs, reason)
				if refused == "" {
					return c.attestSettledWorker(item, w, reason)
				}
			}
			if wait := c.forgeFailureWait(item, failure, class, until); wait != nil {
				return item, wait
			}
			return c.internalUpdate(item, "worker_unknown", func(dst *FactoryItem) error {
				msg := "previous worker or detached work remains unconfirmed: " + w.AgentID
				if refused != "" {
					msg += "; attestation refused: " + refused
				}
				factoryDecision(dst, "recovery", msg, c.now())
				dst.State = "recovering"
				return nil
			})
		}
	}
	if obs.Error != "" {
		if factoryNeverStarted(item) || factoryRecoveringNeverStarted(item) {
			// Nothing has started for this item: no effect, worker or pull
			// request is in flight whose outcome the forge failure could have
			// lost. A transient observation error (a forge 503) leaves it
			// queued for the next pass rather than raising a recovery
			// question that a retry and an attestation both refuse. One
			// already wedged in recovering is likewise returned unchanged
			// so the observation error does not rewrite the decision and
			// bump the version on every pass until a clean pass clears it.
			return item, nil
		}
		if wait := c.forgeFailureWait(item, failure, class, until); wait != nil {
			return item, wait
		}
		return c.internalUpdate(item, "observe_unknown", func(dst *FactoryItem) error {
			factoryDecision(dst, "recovery", obs.Error, c.now())
			dst.State = "recovering"
			return nil
		})
	}
	if item.Decision != nil && (item.Decision.Kind == "nothing_to_repair" || item.Decision.Kind == factoryStalledKind) && factoryNoEffectInFlight(item) {
		// "Check the item again" on an item stopped for nothing to repair
		// clears the decision rather than bumping its version with nothing
		// behind it (factory nothing-to-repair D3): the item returns to the
		// state its last effect runs in, a re-derivation reads its pull
		// request, checks and review again from the evidence it now carries,
		// and the scheduler is woken so the next pass derives that step.
		//
		// A stalled item is cleared the same way: the scheduler looks for its
		// next step again, and an item that is still stalled stops again after
		// the same patience (factory-stalled-items R5).
		tag, kind, message := "nothing_to_repair_rechecked", "nothing_to_repair_rechecked",
			"check again cleared the nothing_to_repair decision; the item re-reads its pull request, checks and review"
		if item.Decision.Kind == factoryStalledKind {
			tag, kind, message = "stalled_rechecked", "stalled_rechecked",
				"check again cleared the stalled decision; the factory looks for the item's next step again"
		}
		saved, err := c.internalUpdate(item, tag, func(dst *FactoryItem) error {
			dst.Decision = nil
			dst.State = "queued"
			if last := factoryLastEffect(*dst); last != nil {
				dst.State = factoryStateAfterRecovery(*last)
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: kind, Message: message})
			return nil
		})
		if err == nil {
			c.Wake()
		}
		return saved, err
	}
	if item.State == "recovering" && item.Decision != nil && item.Decision.Kind == "recovery" {
		if len(item.Effects) == 0 && len(item.Workers) == 0 && len(item.PRs) == 0 {
			// The item never started, so there is no effect to recover, no
			// worker to confirm and no pull request to observe: the recovery
			// decision that a forge failure raised would wedge it for good,
			// since both retry and attestation refuse while it stands. Return
			// it to the queue and clear the decision.
			return c.internalUpdate(item, "recovered", func(dst *FactoryItem) error {
				dst.Decision = nil
				dst.State = "queued"
				return nil
			})
		}
		if len(item.Effects) > 0 {
			return c.internalUpdate(item, "recovered", func(dst *FactoryItem) error {
				dst.Decision = nil
				dst.State = factoryStateAfterRecovery(dst.Effects[len(dst.Effects)-1])
				return nil
			})
		}
	}
	return item, nil
}

// factoryDrainRefusedDispatch reports whether effect e, which the journal calls
// uncertain, is a worker turn that its process refused because a restart drain
// had closed the gate: the turn never started.
//
// The refusal was journalled before it had a type, so the only record is the
// text of the recovery event the failed dispatch raised, which carries the
// bridge's rendering of the daemon_draining refusal whole
// (factoryDrainRefusedWire). That text is matched exactly, on a recovery event
// no older than the effect, and only for an effect with no outcome of its own.
// A later reconcile replaces the item's decision with a different sentence but
// leaves this event in the history, which is why the history is read rather than
// the decision. Any other error, including a process that died mid-turn, does
// not match and stays uncertain.
func factoryDrainRefusedDispatch(item FactoryItem, e FactoryEffect) bool {
	if e.Status != "uncertain" || e.Outcome != nil || (e.Kind != "implement" && e.Kind != "describe" && e.Kind != "review") {
		return false
	}
	if d := e.Delegated; d != nil && d.State != factoryDelegatedDispatched && d.State != factoryDelegatedUncertain {
		return false
	}
	for _, h := range item.History {
		if h.Kind == "recovery" && !h.At.Before(e.CreatedAt) && strings.Contains(h.Message, factoryDrainRefusedWire) {
			return true
		}
	}
	return false
}

// settleDrainRefusal records that an uncertain worker turn never started and
// returns its step to the scheduler: the effect is prepared again (a
// continuation, a prepared continuation), the recovery decision that named the
// refusal is cleared and the item goes back to the state its step runs in. No
// round is consumed and no attestation is needed or recorded; the dispatch
// itself waits for the bridge's gate like any other.
func (c *FactoryController) settleDrainRefusal(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	return c.internalUpdate(item, "drain_refusal_settled", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		if d := last.Delegated; d != nil {
			next := *d
			next.State = factoryDelegatedPrepared
			last.Delegated = &next
			last.Status = "dispatched"
		} else {
			last.Status = "prepared"
		}
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "drain_refusal_settled", EffectID: e.ID,
			Message: "the worker's process refused the " + e.Kind + " turn while a restart drain held its gate, so it never started; it is sent again, with no round used"})
		return nil
	})
}

// factoryCancelReconciledEvent is the history entry the recovery pass writes
// when it settles an effect a cancellation left uncertain: the effect, the
// evidence the pass read and what it did — settled, sent again, or left to a
// person (factory cancel reconciliation D2). It names the effect so the count
// the retry budget starts from is the journal's own.
const factoryCancelReconciledEvent = "cancel_reconciled"

// factoryShutdownUnconfirmed is the recovery reason a bridge shutdown leaves
// behind it: the bridge closed before the effect's outcome was confirmed
// (Quiesce). An effect an uncertain outcome of this kind left is classified
// exactly as one a cancelled context left.
const factoryShutdownUnconfirmed = "bridge shut down before effect outcome was confirmed"

// factoryCancelRetryLimit is how many times one step a cancellation
// interrupted may be sent again before the person is told: a step that keeps
// being interrupted is a situation the factory cannot settle on its own. The
// count is the journal's own cancel_reconciled entries that sent a step again,
// so it holds across a daemon restart and an entry that settled an effect never
// spends another step's attempts (factory cancel reconciliation D2).
const factoryCancelRetryLimit = 3

// factoryCancelRetriedMark and factoryCancelEscalatedMark are the actions the
// cancel_reconciled entries record: that the step is sent again by the
// reconciliation, and that the effect was left to a person. Only the entries
// that send a step again spend an attempt, and an escalation already
// journalled for an effect is never journalled a second time (factory cancel
// reconciliation D2).
//
// The retry mark is the phrase only redispatchCancelReconciled writes: a settled
// entry says the step runs again, never that it is sent again, so an item whose
// cancellations were all settled from the observation spends no attempt at all
// and cannot be escalated for a budget it never used.
const (
	factoryCancelRetriedMark   = "a cancellation interrupted is sent again"
	factoryCancelEscalatedMark = "left to a person"
)

// factoryCancelInterrupted reports whether effect e is the item's newest effect,
// journalled uncertain with no outcome, and a recovery event no older than the
// effect records that a cancellation ended it: the context the effect ran on was
// cancelled, or the bridge shut down before the effect's outcome was confirmed.
//
// Neither sentence says the effect failed or succeeded, so recovery never
// assumes either: what settles it is the observation the pass already reads and
// the proofs it already has (factory cancel reconciliation D1). The text is
// matched on a recovery event, the way factoryDrainRefusedDispatch matches the
// drain's refusal, because the decision that carried it is what an operator's
// later Check replaces while the event stays in the history.
func factoryCancelInterrupted(item FactoryItem, e FactoryEffect) bool {
	if e.Status != "uncertain" || e.Outcome != nil {
		return false
	}
	if len(item.Effects) == 0 || item.Effects[len(item.Effects)-1].ID != e.ID {
		return false
	}
	for _, h := range item.History {
		if h.Kind != "recovery" || h.At.Before(e.CreatedAt) {
			continue
		}
		if strings.Contains(h.Message, "context canceled") || strings.Contains(h.Message, factoryShutdownUnconfirmed) {
			return true
		}
	}
	return false
}

// factoryCancelRetries counts the times the item's cancel reconciliation has
// already sent step kind again, read from the journal alone: every
// cancel_reconciled entry that records a retry of an effect of that kind
// (factoryCancelRetriedMark).
// Entries that settled an effect from the observation, or that left it to a
// person, spend no attempt, so a long-lived item's settled cancellations
// cannot exhaust a later step's budget. Nothing is held in memory, so a crash
// loop cannot spin the factory forever across a daemon restart (factory cancel
// reconciliation D2).
func factoryCancelRetries(item FactoryItem, kind string) int {
	kinds := make(map[string]string, len(item.Effects))
	for _, e := range item.Effects {
		kinds[e.ID] = e.Kind
	}
	count := 0
	for _, h := range item.History {
		if h.Kind == factoryCancelReconciledEvent && kinds[h.EffectID] == kind && strings.Contains(h.Message, factoryCancelRetriedMark) {
			count++
		}
	}
	return count
}

// factoryWorkerQuiet reports whether the observation proves every worker of the
// item runs nothing: its runtime is known, its turn is idle, and its active work
// is known and idle. An unknown reading is never proof, and a turn that is
// running is exactly what a cancellation may not send a second time.
func factoryWorkerQuiet(obs FactoryObservation) bool {
	return obs.RuntimeKnown && obs.TurnIdle && obs.ActiveWorkKnown && obs.WorkIdle
}

// factoryWorkerGone reports whether the observation proved the agent carrying a
// worker's runtime was taken by a restart and marked interrupted: the registry
// accounts for it, the fleet holds no runtime for it, and it runs nothing. Such
// a worker has no process to confirm idle, so RuntimeKnown stays false for it
// (factory cancel reconciliation D1).
func factoryWorkerGone(obs FactoryObservation, agentID string) bool {
	if agentID == "" {
		return false
	}
	for _, id := range obs.AbsentWorkers {
		if id == agentID {
			return true
		}
	}
	return false
}

// factoryCancelWorkerParked reports whether the observation or the journal
// proves the worker parked: the fleet's own reading of the worker says so, or
// the row the journal keeps for it does. Either is the confirmed parking a
// park effect a cancellation interrupted completes with.
func factoryCancelWorkerParked(item FactoryItem, w FactoryWorker, obs FactoryObservation) bool {
	for _, o := range obs.Workers {
		if o.AgentID == w.AgentID && o.SessionID == w.SessionID && o.SpawnEffectID == w.SpawnEffectID && o.Parked {
			return true
		}
	}
	for _, row := range item.Workers {
		if row.AgentID == w.AgentID && row.SessionID == w.SessionID && row.SpawnEffectID == w.SpawnEffectID && row.Parked {
			return true
		}
	}
	return false
}

// factoryDraftStateDidNotTake reports that the open pull request the observation
// read still stands at the head and base the step was derived for, with the draft
// flag the step would have changed: the ready or draft step never reached the
// pull request. That is the proof a cancelled set_ready or set_draft settles as
// a step that did not run (factory cancel reconciliation D1 point 4).
func factoryDraftStateDidNotTake(e FactoryEffect, o FactoryObservation) bool {
	if o.Error != "" || o.PR == nil || o.PR.Number <= 0 || o.PR.State != "open" {
		return false
	}
	if e.ExpectedHead == "" || o.PR.HeadSHA != e.ExpectedHead || o.PR.BaseSHA != e.ExpectedBase {
		return false
	}
	return o.PR.Draft != (e.Kind == "set_draft")
}

// factoryWorkerResumed reports the worker the observation shows running the
// session a resume asked for: a live runtime of the item's worker whose session
// is the one the journal recorded. That is the proof the resume its
// cancellation interrupted completes with (D1).
func factoryWorkerResumed(w FactoryWorker, obs FactoryObservation) (FactoryWorker, bool) {
	live := false
	for _, id := range obs.LiveRuntimes {
		if id == w.AgentID {
			live = true
			break
		}
	}
	if !live {
		return FactoryWorker{}, false
	}
	for _, o := range obs.Workers {
		if o.AgentID == w.AgentID && o.SessionID == w.SessionID && o.SpawnEffectID == w.SpawnEffectID {
			return o, true
		}
	}
	return FactoryWorker{}, false
}

// factoryCancelUnproved names the fact a mutating Git or forge effect a
// cancellation interrupted left unproved, so the person reads what is missing
// rather than a generic sentence (factory cancel reconciliation D2).
func factoryCancelUnproved(e FactoryEffect, obs FactoryObservation) string {
	if obs.Error != "" {
		return "the observation could not be read: " + obs.Error
	}
	switch e.Kind {
	case "seed":
		return "the checkout was not observed clean at the approved base, so whether the seed commit landed is unproved"
	case "publish":
		return "the remote branch was not proven unchanged on a clean checkout, so whether the push landed is unproved"
	case "restack":
		return "the checkout was not proven standing at the head the journal recorded, so whether the restack rewrote the branch is unproved"
	case "set_ready", "set_draft":
		return "the pull request the observation read does not prove the " + e.Kind + " took effect"
	}
	return "the observation proves nothing about what the " + e.Kind + " step did"
}

// reconcileCancelInterrupted settles the item's newest effect that a
// cancellation or a bridge shutdown left uncertain, from the evidence the
// recovery pass already reads: the observation and the journal (factory cancel
// reconciliation D1). It reports whether it handled the effect — a lifecycle
// effect settled or sent again, a worker turn settled as not started, or a
// mutating effect left to a person with the fact the observation lacks — so
// false leaves the effect to the recovery decision exactly as it was before.
//
// It runs only after every proof the pass has, so an effect the observation
// settles on its own terms — a seed that never ran, a publish that never
// landed, a restack that refused, a turn the journal named — is never read as
// a cancellation first.
func (c *FactoryController) reconcileCancelInterrupted(item FactoryItem, e FactoryEffect, obs FactoryObservation) (FactoryItem, bool, error) {
	if c.executing(e.ID) {
		// The effect is running in this process: there is nothing to settle and
		// nothing to send a second time (D1).
		return item, false, nil
	}
	exhausted := factoryCancelRetries(item, e.Kind) >= factoryCancelRetryLimit
	switch e.Kind {
	case "park":
		return c.reconcileCancelPark(item, e, obs, exhausted)
	case "resume":
		return c.reconcileCancelResume(item, e, obs, exhausted)
	case "rerun":
		// A re-run changed nothing locally: the forge's run is all it asked
		// for, so it did not complete and the derivation asks again cleanly
		// through the scheduler (D1).
		if exhausted {
			return c.escalateCancelInterrupted(item, e, "the forge re-run it asked for is still unrequested after "+fmt.Sprint(factoryCancelRetryLimit)+" attempts")
		}
		next, err := c.settleCancelNotRun(item, e, "the forge re-run it asked for was not sent")
		return next, err == nil, err
	case "describe":
		if !factoryWorkerQuiet(obs) && !(e.Worker != nil && factoryWorkerGone(obs, e.Worker.AgentID)) {
			// The worker may still be running the description turn: nothing is
			// settled while its work is not proven quiet (D1).
			return item, false, nil
		}
		if exhausted {
			return c.escalateCancelInterrupted(item, e, "the worker was not proven quiet after "+fmt.Sprint(factoryCancelRetryLimit)+" interrupted description turns")
		}
		next, err := c.settleCancelNotRun(item, e, "the description turn it asked for did not run")
		return next, err == nil, err
	case "implement", "review":
		if e.TurnID != "" {
			// The journal named a turn: collecting it is the proof of what the
			// step did, and a turn that ran is never sent a second time (D1).
			return item, false, nil
		}
		if !factoryWorkerQuiet(obs) && !(e.Worker != nil && factoryWorkerGone(obs, e.Worker.AgentID)) {
			// The worker's turn is neither proven idle nor proven taken by a
			// restart: it may still be running, so nothing is sent again.
			return item, false, nil
		}
		if exhausted {
			return c.escalateCancelInterrupted(item, e, "the "+e.Kind+" turn it dispatched was interrupted and the worker was not proven to have started it after "+fmt.Sprint(factoryCancelRetryLimit)+" attempts")
		}
		// No turn was admitted and the worker runs nothing, so the step never
		// started: it is completed as that definite outcome, which the
		// derivation sends again in the same round with no round charged and
		// no decision raised (D1).
		next, err := c.settleCancelNotRun(item, e, "the worker was proven idle, so the turn was never admitted")
		return next, err == nil, err
	case "set_ready", "set_draft":
		if !factoryDraftStateDidNotTake(e, obs) {
			return c.escalateCancelInterrupted(item, e, factoryCancelUnproved(e, obs))
		}
		if exhausted {
			return c.escalateCancelInterrupted(item, e, "the pull request still stands in the state before the "+e.Kind+" step after "+fmt.Sprint(factoryCancelRetryLimit)+" attempts")
		}
		// The pull request's own draft flag is the proof: it stands open at
		// the head and base the step was derived for, still in the state the
		// step would have changed, so the step never reached it and the
		// derivation sends it again (D1 point 4).
		next, err := c.settleCancelNotRun(item, e, "the pull request still stands in the state before the "+e.Kind+" step")
		return next, err == nil, err
	case "seed", "publish", "restack":
		// The proofs that settle a mutating effect have already had their
		// chance: what is left cannot be proved from the observation, so the
		// person is told the fact that is missing (D1, D2).
		return c.escalateCancelInterrupted(item, e, factoryCancelUnproved(e, obs))
	}
	return item, false, nil
}

// reconcileCancelPark settles a park a cancellation interrupted: it completes
// when the worker is proven absent or parked, and is sent again when it is not
// proven so.
func (c *FactoryController) reconcileCancelPark(item FactoryItem, e FactoryEffect, obs FactoryObservation, exhausted bool) (FactoryItem, bool, error) {
	if e.Worker == nil {
		return item, false, nil
	}
	if factoryWorkerGone(obs, e.Worker.AgentID) || factoryCancelWorkerParked(item, *e.Worker, obs) {
		next, err := c.completeCancelReconciled(item, e, FactoryOutcome{EffectID: e.ID, Confirmed: true},
			"the worker is absent or confirmed parked")
		return next, err == nil, err
	}
	if !factoryWorkerQuiet(obs) {
		// The worker's turn is not proven idle: an unknown reading is never
		// proof, and sending the park again could park a worker mid-turn, so
		// nothing is sent while the reading is unknown or the turn runs (D1).
		return item, false, nil
	}
	if exhausted {
		return c.escalateCancelInterrupted(item, e, "the worker was not proven parked after "+fmt.Sprint(factoryCancelRetryLimit)+" interrupted park effects")
	}
	next, err := c.redispatchCancelReconciled(item, e, "the worker's parking is not confirmed yet")
	return next, err == nil, err
}

// reconcileCancelResume settles a resume a cancellation interrupted: it
// completes when the worker's session is live again, and is sent again when the
// worker is proven absent and interrupted.
func (c *FactoryController) reconcileCancelResume(item FactoryItem, e FactoryEffect, obs FactoryObservation, exhausted bool) (FactoryItem, bool, error) {
	if e.Worker == nil {
		return item, false, nil
	}
	if w, ok := factoryWorkerResumed(*e.Worker, obs); ok {
		next, err := c.completeCancelReconciled(item, e, FactoryOutcome{EffectID: e.ID, Confirmed: true, Worker: &w},
			"the worker has a live runtime on the session the resume reloads")
		return next, err == nil, err
	}
	if !factoryWorkerGone(obs, e.Worker.AgentID) {
		// Nothing proves the worker absent and interrupted, and a live worker
		// is what a resume may not send again.
		return item, false, nil
	}
	if exhausted {
		return c.escalateCancelInterrupted(item, e, "the worker's resume stayed unconfirmed after "+fmt.Sprint(factoryCancelRetryLimit)+" attempts")
	}
	next, err := c.redispatchCancelReconciled(item, e, "the worker is absent and interrupted, so the resume is sent again")
	return next, err == nil, err
}

// completeCancelReconciled completes a lifecycle effect a cancellation
// interrupted with the confirmed outcome the observation proved, journaling the
// evidence it read and clearing the recovery decision.
func (c *FactoryController) completeCancelReconciled(item FactoryItem, e FactoryEffect, out FactoryOutcome, evidence string) (FactoryItem, error) {
	copy := factoryCopy(item)
	copy.Effects[len(copy.Effects)-1].Status = "dispatched"
	next, err := CompleteFactoryEffect(copy, e.ID, out, c.now())
	if err != nil {
		return item, err
	}
	if next.Decision != nil && next.Decision.Kind == "recovery" {
		next.Decision = nil
	}
	if next.State == "needs_input" || next.State == "recovering" {
		next.State = factoryStateAfterRecovery(next.Effects[len(next.Effects)-1])
	}
	next.History = append(next.History, FactoryEvent{At: c.now(), Kind: factoryCancelReconciledEvent, EffectID: e.ID,
		Message: "the " + e.Kind + " step a cancellation interrupted is settled from the observation: " + evidence})
	saved, err := c.internalUpdate(item, factoryCancelReconciledEvent, func(dst *FactoryItem) error {
		*dst = next
		dst.Version = item.Version
		return nil
	})
	return saved, err
}

// settleCancelNotRun completes an effect a cancellation interrupted before it
// changed anything, as the confirmed-cancelled outcome it is: the step never
// started, so the derivation sends it again through the scheduler with no round
// charged and no decision raised (factory cancel reconciliation D1).
//
// The recovery decision the cancellation raised is cleared and the item returns
// to the state its step runs in, exactly as a recovered step does. No decision
// is raised for the error the effect records, because nothing about the work is
// unknown: the outcome is the proof that the step did not run.
func (c *FactoryController) settleCancelNotRun(item FactoryItem, e FactoryEffect, evidence string) (FactoryItem, error) {
	return c.internalUpdate(item, factoryCancelReconciledEvent, func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		msg := "the " + e.Kind + " step a cancellation interrupted did not run: " + evidence
		last.Status = "completed"
		last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: msg, Confirmed: true}
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryCancelReconciledEvent, EffectID: e.ID,
			Message: msg + "; the derivation runs the step again with no round charged"})
		return nil
	})
}

// redispatchCancelReconciled returns an effect a cancellation interrupted to
// the step the scheduler dispatches from, so the same effect is sent again: the
// recovery decision goes and the item returns to the state its step runs in.
// Nothing is sent from here and no round is charged.
func (c *FactoryController) redispatchCancelReconciled(item FactoryItem, e FactoryEffect, evidence string) (FactoryItem, error) {
	return c.internalUpdate(item, factoryCancelReconciledEvent, func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		last.Status = "prepared"
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryCancelReconciledEvent, EffectID: e.ID,
			Message: "the " + e.Kind + " step a cancellation interrupted is sent again: " + evidence})
		return nil
	})
}

// factoryCancelCodeMissing reports whether the generic recovery path would
// record the unconfirmed-outcome code for effect e — it reads the code for an
// implement, describe or review effect — and the item's effect does not carry
// it yet.
func factoryCancelCodeMissing(item FactoryItem, e FactoryEffect) bool {
	if e.Kind != "implement" && e.Kind != "describe" && e.Kind != "review" {
		return false
	}
	for n := len(item.Effects) - 1; n >= 0; n-- {
		if item.Effects[n].ID == e.ID {
			return item.Effects[n].FailureCode == ""
		}
	}
	return false
}

// escalateCancelInterrupted raises the person's recovery decision for an effect
// a cancellation interrupted and reconciliation could not settle, naming the
// fact that stayed unverified rather than a generic sentence (factory cancel
// reconciliation D2). It also journals what was read, so the count the retry
// budget starts from is the journal's own — once, because an escalation the
// journal already records for this effect is never journalled a second time, and
// the question already standing is raised no further.
func (c *FactoryController) escalateCancelInterrupted(item FactoryItem, e FactoryEffect, fact string) (FactoryItem, bool, error) {
	msg := "the " + e.Kind + " step a cancellation interrupted is still unconfirmed: " + fact
	recorded := false
	for _, h := range item.History {
		if h.Kind == factoryCancelReconciledEvent && h.EffectID == e.ID && strings.Contains(h.Message, factoryCancelEscalatedMark) {
			recorded = true
			break
		}
	}
	state := "recovering"
	if item.State == "stopping" {
		state = "stopping"
	}
	// The question already stands in the state the item keeps: nothing is
	// written a second time for the same effect (D2).
	if recorded && item.Decision != nil && item.Decision.Kind == "recovery" && item.Decision.Reason == msg && item.State == state && !factoryCancelCodeMissing(item, e) {
		return item, true, nil
	}
	next, err := c.internalUpdate(item, factoryCancelReconciledEvent, func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		if factoryCancelCodeMissing(*dst, e) {
			// The generic recovery path records this code for the same kinds,
			// so a surface reading the reason sees it here too.
			last.FailureCode = factoryFailureOutcomeUnconfirmed
		}
		stopping := dst.State == "stopping"
		if dst.Decision == nil || dst.Decision.Kind != "recovery" || dst.Decision.Reason != msg {
			factoryDecision(dst, "recovery", msg, c.now())
		}
		if stopping {
			// A person's stop was under way when the cancellation ended the
			// effect: the item stays in its stop rather than parking itself
			// on the recovery question, exactly as the generic path kept it.
			dst.State = "stopping"
		} else {
			dst.State = "recovering"
		}
		if !recorded {
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryCancelReconciledEvent, EffectID: e.ID,
				Message: msg + "; " + factoryCancelEscalatedMark})
		}
		return nil
	})
	if err != nil {
		return item, false, err
	}
	return next, true, nil
}

// factoryAttestedWorker is the worker an attestation on item is about: the
// worker the effect e names when it names one, and otherwise the item's last
// worker. The last worker alone is wrong once a later worker has been spawned
// — a reviewer after the implementer — because the turn nobody can read still
// belongs to the earlier worker: it is that worker's runtime the stop ends
// and that worker the attestation parks (factory-polish R4, D4).
func factoryAttestedWorker(item FactoryItem, e *FactoryEffect) FactoryWorker {
	if e != nil && e.Worker != nil {
		return *e.Worker
	}
	if len(item.Workers) == 0 {
		return FactoryWorker{}
	}
	return item.Workers[len(item.Workers)-1]
}

// factoryDelegatedWorker is the worker a delegated turn ran on: the item's worker
// whose agent is the delegated worker, falling back to the effect's worker.
func factoryDelegatedWorker(item FactoryItem, e FactoryEffect) FactoryWorker {
	if d := e.Delegated; d != nil && d.WorkerID != "" {
		for _, w := range item.Workers {
			if w.AgentID == d.WorkerID {
				return w
			}
		}
	}
	return factoryAttestedWorker(item, &e)
}

// factoryAttestationWorker is the worker an attestation on item is about when
// it is chosen from the item alone: the worker the item's last effect names
// while that effect is still dispatched or uncertain, and the item's last
// worker otherwise. The command's pre-check, stopWorker and the person's
// recover all choose it, so a reason that names the worker the refusal
// demands is never refused by the pre-check for naming another (factory-polish
// R4).
func factoryAttestationWorker(item FactoryItem) FactoryWorker {
	if last := factoryLastEffect(item); last != nil && (last.Status == "dispatched" || last.Status == "uncertain") {
		return factoryAttestedWorker(item, last)
	}
	if len(item.Workers) == 0 {
		return FactoryWorker{}
	}
	return item.Workers[len(item.Workers)-1]
}

// factoryAttestationRefusal says why an operator's attestation that the
// previous worker stopped cannot settle effect e, or "" when it can. The
// attestation stands in for evidence the bridge cannot read, so it is refused
// only where the bridge holds evidence against it: a worker runtime that is
// live in the fleet right now. A fully parked item reads as known-idle
// (Observe's parked shortcut), and that must not be mistaken for a runtime:
// a parked worker whose resume failed has none, and the attestation is the
// only way out of the uncertain resume.
func factoryAttestationRefusal(item FactoryItem, e FactoryEffect, obs FactoryObservation, reason string) string {
	if e.Kind == "spawn" {
		return "a spawn is settled by its ownership tag, not by attestation"
	}
	return factoryWorkerAttestationRefusal(item, factoryAttestedWorker(item, &e), obs, reason)
}

// factoryWorkerAttestationRefusal is the part of the refusal that is about the
// worker and not about the effect: the reason must name the worker w, and no
// runtime may be live for any of the item's workers. The worker is the one the
// attestation is about (factoryAttestedWorker), which is the effect's worker
// when the effect names one.
func factoryWorkerAttestationRefusal(item FactoryItem, w FactoryWorker, obs FactoryObservation, reason string) string {
	if len(item.Workers) == 0 {
		return "the item has no worker to attest"
	}
	known := w
	if !strings.Contains(reason, known.AgentID) {
		return "the reason does not name worker " + known.AgentID
	}
	if len(obs.LiveRuntimes) > 0 {
		return "a runtime is still live for " + strings.Join(obs.LiveRuntimes, ", ")
	}
	return ""
}

// factoryAttestable reports whether an attestation can settle worker w of an
// item whose effects have all completed: the worker is the item's last, and no
// effect is still prepared, dispatched or uncertain (those are reconciled by
// the effect, not by the worker).
func factoryAttestable(item FactoryItem, w FactoryWorker) bool {
	if len(item.Workers) == 0 || item.Workers[len(item.Workers)-1].AgentID != w.AgentID || len(item.Effects) == 0 {
		return false
	}
	for _, e := range item.Effects {
		if e.Status != "completed" {
			return false
		}
	}
	return true
}

// attestSettledWorker records the operator's attestation that worker w stopped,
// for an item whose last effect completed and so has nothing to attest on.
//
// The completed effect keeps its real outcome. The attestation is journalled as
// a completed park of the worker instead: the park is what the worker's stop
// means to the rest of the journal. The worker row is parked, which frees its
// lane and lets the reconcile pass stop asking after it; the retained checkout
// is untouched; and the park carries the step the item was about to take, so
// the fresh resume the operator's retry starts continues into that step on the
// kept work (spec §3.3), exactly as the resume after any other park does.
func (c *FactoryController) attestSettledWorker(item FactoryItem, w FactoryWorker, reason string) (FactoryItem, error) {
	return c.internalUpdate(item, "attested", func(dst *FactoryItem) error {
		now := c.now()
		// The step is derived while the worker still counts as live, because a
		// parked implementer would make every step derive its own resume first.
		derive := factoryCopy(*dst)
		derive.Decision = nil
		derive.State = "needs_input"
		resumeTo := factoryResumeTo(derive, now)
		attested := w
		e := factoryNext(dst, "park", w.Role, 0, now)
		last := &dst.Effects[len(dst.Effects)-1]
		last.Status = "completed"
		last.Worker = &attested
		last.ResumeTo = resumeTo
		last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: "operator attested previous worker stopped: " + w.AgentID + "; " + reason, Confirmed: false}
		for n := range dst.Workers {
			if dst.Workers[n].AgentID == w.AgentID {
				dst.Workers[n].Parked = true
			}
		}
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "operator_attestation", EffectID: e.ID, Message: "previous worker " + w.AgentID + " stopped: " + reason})
		factoryDecision(dst, "worker_failed", factoryWorkerStoppedReason, now)
		return nil
	})
}

// factoryWorkerStoppedReason is what a confirmed stop asks the person. The
// retry it offers continues the work the stopped worker held — the round it was
// in, resumed in place (design D2) — so it spends no allowance and the decision
// says so rather than demanding one.
const factoryWorkerStoppedReason = "Previous worker stopped; the retry resumes the work it held"

// factoryNeverStarted reports whether item has never started: it is still queued
// with no effect, worker or pull request, so nothing about it is in flight.
func factoryNeverStarted(item FactoryItem) bool {
	return item.State == "queued" && len(item.Effects) == 0 && len(item.Workers) == 0 && len(item.PRs) == 0
}

// factoryRecoveringNeverStarted reports whether item has never started but is
// already in recovering with a recovery decision: no effect, worker or pull
// request exists to recover.
func factoryRecoveringNeverStarted(item FactoryItem) bool {
	return item.State == "recovering" && item.Decision != nil && item.Decision.Kind == "recovery" &&
		len(item.Effects) == 0 && len(item.Workers) == 0 && len(item.PRs) == 0
}

func factoryStateAfterRecovery(e FactoryEffect) string {
	switch e.Kind {
	case "spawn", "seed", "create_pr":
		return "preparing"
	case "implement":
		if e.Round > 1 {
			return "repairing"
		}
		return "implementing"
	case "describe":
		return "implementing"
	case "review":
		return "reviewing"
	case "park":
		// A park hands the item's worker back to the factory: the item waits
		// on the factory to resume the step the park recorded, and never on a
		// person. A decision of the person's owns the item and keeps it.
		return "queued"
	case "resume":
		if e.WorkerRole == "reviewer" {
			return "reviewing"
		}
		return "implementing"
	default:
		return "checking"
	}
}

// factoryLastAttested reports whether the item's newest effect is one an
// attestation settled: a person's, or the factory's own after a restart. Both
// start the same fresh resume — the worker stopped, so the next step resumes it
// from its saved session in the checkout it kept — and the difference is only
// who decided it, which the journal's own entry records.
func factoryLastAttested(i FactoryItem) bool {
	if len(i.Effects) == 0 {
		return false
	}
	e := i.Effects[len(i.Effects)-1]
	kind, ok := factoryAttestedEffect(e)
	if !ok {
		return false
	}
	want := "operator_attestation"
	if kind == factoryRestartAttestation {
		want = factoryAttestationKind
	}
	for _, h := range i.History {
		if h.Kind == want && h.EffectID == e.ID {
			return true
		}
	}
	return false
}

func factoryFreshResume(i FactoryItem, e FactoryEffect) bool {
	if e.Kind != "resume" || len(i.Effects) < 2 || i.Effects[len(i.Effects)-1].ID != e.ID {
		return false
	}
	previous := factoryCopy(i)
	previous.Effects = previous.Effects[:len(previous.Effects)-1]
	return factoryLastAttested(previous)
}

func factoryPublishRetryCount(item FactoryItem, effectID string) int {
	count := 0
	for _, event := range item.History {
		if event.Kind == factoryPublishRetryEvent && event.EffectID == effectID {
			count++
		}
	}
	return count
}

func (c *FactoryController) requeuePublish(item FactoryItem, e FactoryEffect, message string) (FactoryItem, error) {
	return c.internalUpdate(item, "publish_retry", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || dst.State == "stopping" {
			return ErrFactoryConflict
		}
		last.Status = "prepared"
		dst.Decision = nil
		dst.State = "repairing"
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryPublishRetryEvent, EffectID: e.ID, Message: message})
		return nil
	})
}

func (c *FactoryController) holdPublish(item FactoryItem, e FactoryEffect, cause error) (FactoryItem, error) {
	reason := cause.Error()
	reason = strings.TrimPrefix(reason, errFactoryPublishHeld.Error()+": ")
	if errors.Is(cause, errFactoryPublishRemoteMoved) && item.State != "stopping" {
		return c.internalUpdate(item, "publish_ownership_changed", func(dst *FactoryItem) error {
			last := factoryLastEffect(*dst)
			if last == nil || last.ID != e.ID {
				return ErrFactoryConflict
			}
			last.Status = "completed"
			last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: reason, Confirmed: true}
			factoryDecision(dst, "conflict", reason, c.now())
			dst.Decision.EffectID = e.ID
			return nil
		})
	}
	if item.Decision != nil && item.Decision.Kind == "recovery" && item.Decision.EffectID == e.ID && item.Decision.Reason == reason {
		return item, nil
	}
	return c.internalUpdate(item, "publish_held", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID {
			return ErrFactoryConflict
		}
		last.Status = "uncertain"
		stopping := dst.State == "stopping"
		factoryDecision(dst, "recovery", reason, c.now())
		dst.Decision.EffectID = e.ID
		dst.History[len(dst.History)-1].Kind = factoryCausePublishFailed
		dst.History[len(dst.History)-1].EffectID = e.ID
		dst.State = "recovering"
		if stopping {
			dst.State = "stopping"
		}
		return nil
	})
}

// reconcileDetachedPublish only observes or requeues a proven effect. Its
// ref writes and pre-push check belong to the ordinary admitted dispatch.
func (c *FactoryController) reconcileDetachedPublish(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryItem, bool, error) {
	f, ok := c.effects.(*factoryEffects)
	if !ok || item.State == "stopping" {
		return item, false, nil
	}
	if c.executing(e.ID) {
		return item, true, nil
	}
	co, recover, err := f.git.inspectPublishRecovery(ctx, item, e)
	if !recover {
		return item, false, nil
	}
	if ctx.Err() != nil {
		return item, true, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, errFactoryImplementationHeadDiffers) {
			if next, adopted, aerr := c.adoptImplementationHead(ctx, f, item, e, co); adopted {
				return next, true, aerr
			}
		}
		next, err := c.holdPublish(item, e, err)
		return next, true, err
	}
	if e.PublishPreparation != nil && co.remote == e.PublishPreparation.Target && co.branch == item.Branch {
		p := e.PublishPreparation
		if _, err := f.git.preparePublishTarget(ctx, item, e, co); err != nil {
			next, err := c.holdPublish(item, e, err)
			return next, true, err
		}
		copy := factoryCopy(item)
		copy.Decision = nil
		copy.Effects[len(copy.Effects)-1].Status = "dispatched"
		next, err := CompleteFactoryEffect(copy, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: p.Target, TreeSHA: p.TargetTree}, c.now())
		if err != nil {
			return item, true, err
		}
		saved, err := c.internalUpdate(item, "publish_reconciled", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
		return saved, true, err
	}
	if factoryPublishRetryCount(item, e.ID) >= factoryRepeatedFailureLimit-1 {
		next, err := c.holdPublish(item, e, errors.New("the detached publication reached its retry limit"))
		return next, true, err
	}
	next, err := c.requeuePublish(item, e, "Resumed the verified detached publication from the journal")
	return next, true, err
}

// adoptImplementationHead settles a publish held because the checkout stands
// past the head the journal recorded for the finished implementation. The
// implementer's own commits — a merge of the target it resolved, the repair on
// top of it — make exactly this difference when the outcome was recorded from a
// checkout other than the implementer's, and a hold on it can never lift: the
// record is what stays stale.
//
// It adopts the checkout's head only when every one of these holds, each read
// from git: the checkout is the owned delivery branch and clean, its head
// descends from the recorded head (so nothing recorded was lost), and the
// publish has not been prepared. The implementation effect and the round then
// name the real head, the publish is requeued with it, and the ordinary publish
// path — pre-push checks, lease, read-back — runs on it unchanged. It reports
// false when any condition fails, and the hold stands as it was.
func (c *FactoryController) adoptImplementationHead(ctx context.Context, f *factoryEffects, item FactoryItem, e FactoryEffect, co factoryPublishCheckout) (FactoryItem, bool, error) {
	if e.PublishPreparation != nil || co.dirty || co.branch == "" || co.branch != item.Branch || item.State == "stopping" ||
		!factoryCommitPattern.MatchString(co.head) || !factoryCommitPattern.MatchString(co.tree) {
		return item, false, nil
	}
	candidate := factoryPublishCandidate(item, e)
	if candidate == nil || candidate.HeadSHA == co.head {
		return item, false, nil
	}
	if _, err := f.git.git(ctx, co.dir, "merge-base", "--is-ancestor", candidate.HeadSHA, co.head); err != nil {
		return item, false, nil
	}
	recorded := candidate.HeadSHA
	saved, err := c.internalUpdate(item, "implementation_head_adopted", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" || dst.State == "stopping" || len(dst.Rounds) == 0 {
			return ErrFactoryConflict
		}
		r := &dst.Rounds[len(dst.Rounds)-1]
		var implement *FactoryEffect
		for n := len(dst.Effects) - 1; n >= 0; n-- {
			if dst.Effects[n].Kind == "implement" {
				implement = &dst.Effects[n]
				break
			}
		}
		if implement == nil || implement.Outcome == nil || implement.Outcome.HeadSHA != recorded || r.HeadSHA != recorded {
			return ErrFactoryConflict
		}
		implement.Outcome.HeadSHA, implement.Outcome.TreeSHA = co.head, co.tree
		factoryRoundMovesTo(r, co.head)
		r.TreeSHA = co.tree
		last.ExpectedHead = co.head
		last.Status = "prepared"
		dst.Decision = nil
		dst.State = "repairing"
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "implementation_head_adopted", EffectID: e.ID,
			Message: fmt.Sprintf("the implementer's checkout is at %s, a clean descendant of the %s recorded for its implementation; recorded as the implementation's head", factorySeedShortSHA(co.head), factorySeedShortSHA(recorded))})
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return item, false, nil
	}
	return saved, true, err
}

// settleCriteriaInterrupted records what recovery knows about an acceptance
// criterion evaluation that was in flight when its process stopped: every
// approved criterion with no recorded result for this effect is recorded
// interrupted explicitly, never left uncertain (design D4). The effect completes
// confirmed, so the item advances and the interrupted evidence stays visible
// as history while never counting as the current candidate's pass.
func (c *FactoryController) settleCriteriaInterrupted(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	outcome := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	approval := factoryCriteriaApproval(item)
	if approval != nil {
		base, head, tree := "", "", ""
		if len(item.Rounds) > 0 {
			r := item.Rounds[len(item.Rounds)-1]
			base, head, tree = r.BaseSHA, r.HeadSHA, r.TreeSHA
		}
		for _, criterion := range approval.AcceptanceCriteria {
			recorded := false
			for _, ev := range item.Verification {
				if ev.ID == criterion.ID && ev.EffectID == e.ID {
					recorded = true
					break
				}
			}
			if recorded {
				continue
			}
			outcome.Verification = append(outcome.Verification, FactoryCriterionEvidence{
				ID:               criterion.ID,
				Assertion:        criterion.Assertion,
				Profile:          criterion.Profile,
				ProfileDigest:    criterion.ProfileDigest,
				CaseID:           criterion.CaseID,
				Mode:             criterion.Mode,
				ApprovalRevision: approval.Revision,
				BaseSHA:          base,
				HeadSHA:          head,
				TreeSHA:          tree,
				Verdict:          "interrupted",
				ExitReason:       "interrupted",
				Diagnostic:       "the acceptance verification effect was interrupted when the daemon stopped",
				EffectID:         e.ID,
				ObservedAt:       c.now(),
			})
		}
	}
	copy := factoryCopy(item)
	copy.Effects[len(copy.Effects)-1].Status = "dispatched"
	next, err := CompleteFactoryEffect(copy, e.ID, outcome, c.now())
	if err != nil {
		return item, err
	}
	if next.Decision != nil && next.Decision.Kind == "recovery" {
		next.Decision = nil
	}
	if next.State == "needs_input" || next.State == "recovering" {
		next.State = factoryStateAfterRecovery(next.Effects[len(next.Effects)-1])
	}
	return c.internalUpdate(item, "criteria_interrupted", func(dst *FactoryItem) error {
		*dst = next
		dst.Version = item.Version
		return nil
	})
}
