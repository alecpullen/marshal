package bridge

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// errFactoryNeedPending marks a plan that cannot name a base yet because one of
// the item's needs has not reached ready. A dependent waits for such a need and
// builds on it once it is ready; it is never the person's question, so a caller
// that meets one derives a wait where it would otherwise raise a decision
// (spec §4.1, §4.3).
var errFactoryNeedPending = errors.New("bridge: a need is not ready yet")

// FactoryStack and FactoryStackNeed are contract.FactoryStack and
// contract.FactoryStackNeed: the base a stacked item starts on is a wire type,
// because Studio draws it.
type (
	FactoryStack     = contract.FactoryStack
	FactoryStackNeed = contract.FactoryStackNeed
)

// A stacked item is built on the ready work of the items it needs (queue spec
// §4.2). Its base is fixed once, before it starts, and journalled on the item
// as a FactoryStack: which heads made it, which branch its delivery pull request
// merges into, and what kind of base it is. Everything later — the spawn's
// checkout, the pull request's base, and the review's own diff — reads that
// record instead of re-deriving it, so a need that moves afterwards cannot move
// the base the item already started on.

// The stack's kinds: what its base was made from.
const (
	// factoryStackNeed is one unmerged need's ready head, and its branch is the
	// base the item's delivery pull request merges into.
	factoryStackNeed = "need"
	// factoryStackIntegration is a merge commit of several unmerged needs'
	// heads, on a branch of the item's own.
	factoryStackIntegration = "integration"
	// factoryStackTarget is the target branch itself, because every need the
	// item waits for has already merged into it.
	factoryStackTarget = "target"
)

// The stack's states. A stack is journalled waiting when it is planned and
// stacked once the base commit exists; restacking belongs to the restack step
// (spec §4.3), which reopens a stacked item's base.
const (
	factoryStackWaiting = "waiting"
	factoryStackStacked = "stacked"
	// factoryStackRestacking is a stacked item whose base a need moved: the
	// restack is due at the item's next boundary, and every step between the
	// decision and the effect — the draft of a ready pull request, the resume of
	// a parked implementer — carries the state so the step after it is the
	// restack itself (spec §4.3).
	factoryStackRestacking = "restacking"
)

// factoryPRBase is the branch the item's delivery pull request merges into: the
// branch its stack was made on, or the target branch for an item that needs
// nothing (spec §4.2, decision 7). A legacy item has no stack, so its base is
// the target branch and its behaviour is exactly what it was.
func factoryPRBase(i FactoryItem) string {
	if i.Stack != nil && i.Stack.BaseBranch != "" {
		return i.Stack.BaseBranch
	}
	return factoryTargetBranch(i)
}

// factoryIntegrationBranch is the branch several needs are merged on for one
// item. It is a branch of the item's own rather than a need's, because the base
// must not move when a need does: a restack makes a new one (spec §4.3).
//
// It sits beside the item's branch, never beneath it: refs/heads/marshal/
// factory/<id> cannot coexist with a branch under that name, so a base named
// marshal/factory/<id>/base would stop the item from ever pushing its own
// branch. The base's own namespace keeps the two independent.
func factoryIntegrationBranch(itemID string) string { return "marshal/factory-base/" + itemID }

// factoryNeedMerged reports whether a need is satisfied by a merge: its
// delivery pull request has merged. The rule is the one factoryNeedStateOf
// reads, kept here so a stack and the needs gate cannot disagree.
func factoryNeedMerged(need FactoryItem) bool {
	return len(need.PRs) > 0 && need.PRs[len(need.PRs)-1].State == "merged"
}

// factoryNeedHead is the head a need's ready work stands on: the published head
// of its delivery pull request, or the head of its last round.
func factoryNeedHead(need FactoryItem) string {
	if len(need.PRs) > 0 && need.PRs[len(need.PRs)-1].HeadSHA != "" {
		return need.PRs[len(need.PRs)-1].HeadSHA
	}
	if len(need.Rounds) > 0 {
		return need.Rounds[len(need.Rounds)-1].HeadSHA
	}
	return ""
}

// factoryNeedBranch is the branch a need's work is published on: the branch its
// delivery pull request stands behind.
func factoryNeedBranch(need FactoryItem) string {
	if need.Branch != "" {
		return need.Branch
	}
	return "marshal/factory/" + need.ID
}

// factoryNeedStartSatisfied reports whether a queued item may start on need
// (stacked early start D1): the need has merged, or its Round 1 published a
// clean head onto an open delivery pull request — whether the checks on that
// head are green or still running. A need that failed, or that has not published
// Round 1, still holds its dependent back.
func factoryNeedStartSatisfied(need FactoryItem) bool {
	if factoryNeedMerged(need) {
		return true
	}
	if factoryHeld(need) {
		// A held item's branch may still move, so it is no head to start on.
		return false
	}
	// A failed need is the one factoryNeedStateOf already names: reading that
	// rule here keeps the start gate and the needs gate from drifting apart.
	if factoryNeedStateOf(need, true) == factoryNeedFailed {
		return false
	}
	if len(need.Rounds) == 0 {
		return false
	}
	head := need.Rounds[0].HeadSHA
	if head == "" {
		return false
	}
	if !factoryNeedPublishClean(need, head) {
		return false
	}
	if len(need.PRs) == 0 {
		return false
	}
	return need.PRs[len(need.PRs)-1].State == "open"
}

// factoryNeedPublishClean reports whether need holds a confirmed, error-free
// publish effect whose outcome records head: the evidence early start reads that
// Round 1 reached the remote.
func factoryNeedPublishClean(need FactoryItem, head string) bool {
	for _, e := range need.Effects {
		if e.Kind != "publish" || e.Status != "completed" || e.Outcome == nil {
			continue
		}
		if !e.Outcome.Confirmed || e.Outcome.Error != "" {
			continue
		}
		if e.Outcome.HeadSHA == head {
			return true
		}
	}
	return false
}

// factoryEarlyStartEnabled reports whether settings allow item to start on a
// need's published Round 1 before it merges (stacked early start D3): the
// host's stackedEarlyStart setting can turn it off for every item it runs, and
// an explicit earlyStart: false opts the item out; nil everywhere keeps it
// enabled.
func factoryEarlyStartEnabled(settings FactoryHostSettings, i FactoryItem) bool {
	if host := settings.StackedEarlyStart; host != nil && !*host {
		return false
	}
	return factoryItemEarlyStart(i)
}

// factoryItemEarlyStart reports whether the item's own configuration leaves it
// open to early start. An existing stack keeps planning against this setting:
// the host toggle gates new starts, and turning it off later does not strand a
// child that already stacked on its parent's published Round 1.
func factoryItemEarlyStart(i FactoryItem) bool {
	early := factoryItemConfig(i).EarlyStart
	return early == nil || *early
}

// factoryNeedsStart answers whether a queued item may start on its needs
// (stacked early start D1): every need has either met the old rule or, unless
// early start is disabled for the item, published Round 1 cleanly onto an open
// pull request. A failed need is still named apart, so a caller asks the person
// about it.
func factoryNeedsStart(settings FactoryHostSettings, view factoryItemView, i FactoryItem) (met bool, failed, waiting []string) {
	early := factoryEarlyStartEnabled(settings, i)
	for _, id := range i.Needs {
		need, ok := factoryEdgeTarget(view, id)
		switch factoryNeedStateOf(need, ok) {
		case factoryNeedMet:
		case factoryNeedFailed:
			failed = append(failed, id)
		default:
			if early && !factoryHeld(need) && factoryNeedStartSatisfied(need) {
				continue
			}
			waiting = append(waiting, id)
		}
	}
	return len(failed) == 0 && len(waiting) == 0, failed, waiting
}

// factoryStackPlan answers the base a queued item is about to start on, and the
// heads an integration merge needs, in rank order (spec §4.2, decision 9):
//
//   - one unmerged need: that need's ready head, based on the need's branch;
//   - several unmerged needs: their heads, merged on the item's integration
//     branch;
//   - every need merged: the target branch's head, as an item with no needs has.
//
// The view is the journal as the caller reads it under the store's lock, so a
// plan cannot be made against needs that are about to change. A need that is
// missing or not yet met is an error rather than a plan: the scheduler gates a
// dependent on its needs before it asks for one.
func factoryStackPlan(view factoryItemView, i FactoryItem) (FactoryStack, []string, error) {
	stack := FactoryStack{BaseBranch: factoryTargetBranch(i), Kind: factoryStackTarget, State: factoryStackWaiting, Needs: []FactoryStackNeed{}}
	if len(i.Needs) == 0 {
		return stack, nil, nil
	}
	needs := make([]FactoryItem, 0, len(i.Needs))
	for _, id := range i.Needs {
		need, ok := factoryEdgeTarget(view, id)
		if !ok {
			return FactoryStack{}, nil, &factoryNeedBlock{need: id, kind: factoryNeedMissing, cause: fmt.Errorf("%w: need %s is not in this factory", ErrFactoryConflict, id)}
		}
		if factoryNeedStateOf(need, ok) != factoryNeedMet && !(factoryItemEarlyStart(i) && factoryNeedStartSatisfied(need)) {
			// A need that has not reached ready is a wait, not a conflict: the
			// dependent builds on it once it is ready again (spec §4.3). The
			// conflict stays in the chain, because a plan this build cannot
			// make is still one every caller refuses.
			return FactoryStack{}, nil, &factoryNeedBlock{need: id, kind: factoryNeedPending, cause: fmt.Errorf("%w: need %s is not met yet (%w)", ErrFactoryConflict, id, errFactoryNeedPending)}
		}
		needs = append(needs, need)
	}
	// The heads are merged in rank order, which is the order the person reads
	// the queue in: a merge commit's parents then say which need came first.
	sort.SliceStable(needs, func(a, b int) bool { return factoryRankLess(needs[a], needs[b]) })
	var heads []string
	unmerged := make([]FactoryItem, 0, len(needs))
	for _, need := range needs {
		entry := FactoryStackNeed{ItemID: need.ID, Merged: factoryNeedMerged(need)}
		if !entry.Merged {
			entry.HeadSHA = factoryNeedHead(need)
			if entry.HeadSHA == "" {
				return FactoryStack{}, nil, &factoryNeedBlock{need: need.ID, kind: factoryNeedUnpublished, cause: fmt.Errorf("%w: need %s has no published head", ErrFactoryConflict, need.ID)}
			}
			heads = append(heads, entry.HeadSHA)
			unmerged = append(unmerged, need)
		}
		stack.Needs = append(stack.Needs, entry)
	}
	// A merged need contributes the target branch's head, because its work is
	// only there: it leaves no commit of its own for the other needs to be
	// merged onto (spec §4.3). So as soon as one need has merged and another has
	// not, the base is an integration of the unmerged heads on the target's —
	// MakeIntegrationBase puts the target head underneath them — and the stack's
	// recorded needs carry the contribution as Merged. A single unmerged need's
	// own branch is the base only while nothing else has merged.
	merged := len(needs) - len(unmerged)
	switch {
	case len(unmerged) == 0:
		stack.Kind, stack.BaseBranch = factoryStackTarget, factoryTargetBranch(i)
	case merged > 0:
		stack.Kind, stack.BaseBranch = factoryStackIntegration, factoryIntegrationBranch(i.ID)
	case len(unmerged) == 1:
		stack.Kind, stack.BaseBranch = factoryStackNeed, factoryNeedBranch(unmerged[0])
	default:
		stack.Kind, stack.BaseBranch = factoryStackIntegration, factoryIntegrationBranch(i.ID)
	}
	return stack, heads, nil
}

// factoryStackHasMerged reports whether a need the stack was made from has
// merged since: its work is then only in the target branch, which the base has
// to include (spec §4.3).
func factoryStackHasMerged(stack FactoryStack) bool {
	for _, need := range stack.Needs {
		if need.Merged {
			return true
		}
	}
	return false
}

// factoryEveryNeedMerged reports whether every need an item names has merged
// its delivery pull request. Their work is then only in the target branch, and
// no two of their heads remain that could fail to share a base.
func factoryEveryNeedMerged(view factoryItemView, i FactoryItem) bool {
	if len(i.Needs) == 0 {
		return false
	}
	for _, id := range i.Needs {
		need, ok := factoryEdgeTarget(view, id)
		if !ok || !factoryNeedMerged(need) {
			return false
		}
	}
	return true
}

// factoryStackHeads answers the heads a stack's base was made from, in the order
// the plan recorded them: the unmerged needs' heads. It is what an integration
// merge replays, and a merged need has none.
func factoryStackHeads(stack FactoryStack) []string {
	heads := make([]string, 0, len(stack.Needs))
	for _, need := range stack.Needs {
		if !need.Merged && need.HeadSHA != "" {
			heads = append(heads, need.HeadSHA)
		}
	}
	return heads
}

// factoryStackNeedOf names the need a head belongs to, for a message meant for
// a person. A head the stack does not record is named by its own short form, so
// a conflict is never reported anonymously.
func factoryStackNeedOf(stack FactoryStack, head string) string {
	for _, need := range stack.Needs {
		if need.HeadSHA == head {
			return need.ItemID
		}
	}
	return factorySeedShortSHA(head)
}

// factoryStackConflictNeedIDs names the needs whose heads could not share one
// base, in the order the conflict names them. A head the stack does not record
// is left out: the reason still names it by its short id.
func factoryStackConflictNeedIDs(i FactoryItem, heads []string) []string {
	if i.Stack == nil {
		return nil
	}
	var ids []string
	for _, head := range heads {
		for _, need := range i.Stack.Needs {
			if need.HeadSHA == head {
				ids = append(ids, need.ItemID)
				break
			}
		}
	}
	return ids
}

// factoryNeedActive reports whether need is unmerged and still owned by the
// factory: one of the active working states whose own turns move its head. A
// ready, merged, stopped or closed need is settled, and a conflict it is part
// of is the person's to resolve.
func factoryNeedActive(need FactoryItem) bool {
	if factoryNeedMerged(need) {
		return false
	}
	switch need.State {
	case "queued", "implementing", "reviewing", "repairing", "checking":
		return true
	}
	return false
}

// factoryConflictNeedsWaiting answers the conflicting needs that are unmerged
// and still owned by the factory. When at least one is, the conflict is a wait
// and no need_conflict question is raised until every conflicting need is
// settled.
func factoryConflictNeedsWaiting(view factoryItemView, ids []string) []string {
	var waiting []string
	for _, id := range ids {
		need, ok := factoryEdgeTarget(view, id)
		if !ok || !factoryNeedActive(need) {
			continue
		}
		waiting = append(waiting, id)
	}
	return waiting
}

// factoryNeedBlockID answers the need a factoryStackPlan error names.
func factoryNeedBlockID(err error) (string, bool) {
	var block *factoryNeedBlock
	if !errors.As(err, &block) || block.need == "" {
		return "", false
	}
	return block.need, true
}

// factoryNeedConflictStackSnapshot is the plan a waiting need conflict records:
// it names every need at its head and merge state when the item began waiting,
// so stacking is tried again once a need's head moves or merges.
func factoryNeedConflictStackSnapshot(view factoryItemView, i FactoryItem) FactoryStack {
	stack := FactoryStack{BaseBranch: factoryTargetBranch(i), Kind: factoryStackTarget, State: factoryStackWaiting}
	if i.Stack != nil {
		stack = *i.Stack
		stack.State = factoryStackWaiting
		stack.Needs = append([]FactoryStackNeed(nil), i.Stack.Needs...)
	}
	if len(stack.Needs) == 0 {
		for _, id := range i.Needs {
			stack.Needs = append(stack.Needs, FactoryStackNeed{ItemID: id})
		}
	}
	for n := range stack.Needs {
		need, ok := factoryEdgeTarget(view, stack.Needs[n].ItemID)
		if !ok {
			stack.Needs[n].Merged = false
			stack.Needs[n].HeadSHA = ""
			continue
		}
		stack.Needs[n].Merged = factoryNeedMerged(need)
		stack.Needs[n].HeadSHA = factoryNeedHead(need)
	}
	return stack
}

// factoryNeedConflictWaitingMessage is the history message a need-conflict wait
// journals, naming the needs it waits for when the view holds them.
func factoryNeedConflictWaitingMessage(view factoryItemView, ids []string) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, factoryNeedLabel(view, id))
	}
	if len(names) == 0 {
		return "waiting for a conflicting need that is still in progress to move or merge; stacking is tried again when it does"
	}
	return "waiting for the conflicting need " + factoryJoinNeedLabels(names) + " to move or merge; stacking is tried again when it does"
}

// factoryWaitNeedConflict records the item waiting on a need conflict instead
// of raising the person's need_conflict question. The item waits in the queue,
// with the needs' heads recorded, so stacking is tried again when a need's head
// moves or merges.
func factoryWaitNeedConflict(i *FactoryItem, view factoryItemView, ids []string, now time.Time) {
	if i == nil || i.Decision != nil {
		return
	}
	stack := factoryNeedConflictStackSnapshot(view, *i)
	i.State = "queued"
	i.Stack = &stack
	i.History = append(i.History, FactoryEvent{At: now, Kind: "need_conflict_waiting", Message: factoryNeedConflictWaitingMessage(view, ids), Auto: true})
}

// factoryNeedConflictWaiting reports whether the item's newest need-conflict
// event is a wait: a conflict with needs the factory still owns, waiting for a
// need's head to move or merge rather than for the person to answer.
func factoryNeedConflictWaiting(i FactoryItem) bool {
	for n := len(i.History) - 1; n >= 0; n-- {
		switch i.History[n].Kind {
		case "need_conflict_waiting":
			return i.Stack != nil && i.Stack.State == factoryStackWaiting && i.Decision == nil
		case "need_conflict_resolved", "need_conflict_answered", "need_conflict_retry":
			return false
		}
	}
	return false
}

// factoryNeedConflictWaitingChanged reports whether a need's head or merge
// state has moved since the item began waiting on a need conflict.
func factoryNeedConflictWaitingChanged(view factoryItemView, i FactoryItem) bool {
	if i.Stack == nil {
		return true
	}
	for _, need := range i.Stack.Needs {
		current, ok := factoryEdgeTarget(view, need.ItemID)
		if !ok {
			return true
		}
		if factoryNeedMerged(current) != need.Merged {
			return true
		}
		if factoryNeedHead(current) != need.HeadSHA {
			return true
		}
	}
	return false
}

// The kinds of need a plan cannot build on. They tell the decision that raises
// the block which sentence to write; the plan's own wrapped errors are unchanged.
const (
	factoryNeedMissing     = "missing"
	factoryNeedPending     = "pending"
	factoryNeedUnpublished = "unpublished"
)

// factoryNeedBlock is the error factoryStackPlan returns for a need it cannot
// build on. It names the need and wraps the sentinel the plan always wrapped, so
// errors.Is answers as before; the decision that raises it reads the need from
// here rather than from the wording of the message.
type factoryNeedBlock struct {
	need  string
	kind  string
	cause error
}

func (e *factoryNeedBlock) Error() string { return e.cause.Error() }

func (e *factoryNeedBlock) Unwrap() error { return e.cause }

// factoryShortNeedID is the form a person sees an id in: its first eight
// characters. A full id is never shown in a reason.
func factoryShortNeedID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// factoryNeedLabel names a need for a person: its title and short id when the
// view holds the need with a title, the short id alone when it does not.
func factoryNeedLabel(view factoryItemView, id string) string {
	short := factoryShortNeedID(id)
	if need, ok := factoryEdgeTarget(view, id); ok {
		if title := strings.TrimSpace(need.Title); title != "" {
			return fmt.Sprintf(`"%s" (%s)`, title, short)
		}
	}
	return short
}

// factoryJoinNeedLabels joins names as a sentence does: "A", "A and B", or
// "A, B and C".
func factoryJoinNeedLabels(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// factoryNeedBlockReason says, in words meant for a person, why a need stops an
// item's base and what they can do about it. It is the reason of the decision
// the plan's error raises; an error that carries no need gets the general
// answer, never its own text.
func factoryNeedBlockReason(view factoryItemView, err error) string {
	var block *factoryNeedBlock
	if !errors.As(err, &block) {
		return "a need this item builds on cannot be built on yet. Drop the need or stop this item to go on."
	}
	label := factoryNeedLabel(view, block.need)
	switch block.kind {
	case factoryNeedMissing:
		return fmt.Sprintf("The need %s, which this item builds on, is no longer in the factory. Drop the need or stop this item to go on.", label)
	case factoryNeedUnpublished:
		return fmt.Sprintf("The need %s, which this item builds on, has no published branch to build on yet. Retry this item once it has pushed its work, or drop the need.", label)
	}
	return fmt.Sprintf("The need %s, which this item builds on, is not ready yet. The item waits for it.", label)
}

// factoryStackConflictReason says, in words meant for a person, which needs
// cannot be combined into one base and what they can do about it. A need the
// view does not hold, or a stack that does not name the head, is named by its
// short id alone.
func factoryStackConflictReason(view factoryItemView, stack FactoryStack, conflict []string) string {
	names := make([]string, 0, len(conflict))
	for _, head := range conflict {
		names = append(names, factoryNeedLabel(view, factoryStackNeedOf(stack, head)))
	}
	return fmt.Sprintf("The needs %s cannot be combined into one base: their changes conflict with each other. Resolve it in one of them, or drop a need, then retry.", factoryJoinNeedLabels(names))
}

// factoryRestackNeeded reports whether a stacked item's base has been overtaken
// by its needs, so the item must be rebased onto a new one (spec §4.3): a need's
// current head differs from the head its base was made from, or a need has
// merged since. merged, when the caller gives one, records which needs were
// found merged, so the caller journals what it saw instead of reading it again.
//
// A forge saying the delivery pull request conflicts with its base is the third
// trigger, and it is the caller's to read: it is an observation, not a fact of
// the journal, and factoryRestackDue adds it.
func factoryRestackNeeded(view factoryItemView, i FactoryItem, observedBase string, merged map[string]bool) bool {
	if i.Stack == nil {
		return false
	}
	for _, need := range i.Stack.Needs {
		current, ok := factoryEdgeTarget(view, need.ItemID)
		if need.Merged {
			// A need that was already on the target branch when the base was
			// made contributes nothing of its own — unless it has left that
			// merge since (spec §4.3). Its work is then not on the base the
			// item stands on any more, and the dependent waits for it and
			// rebuilds on it exactly as it does for a need that moved.
			if !ok || view == nil {
				continue
			}
			if factoryNeedStateOf(current, ok) != factoryNeedMet {
				return true
			}
			continue
		}
		if !ok {
			// A deleted need is the needs gate's question, never a restack.
			continue
		}
		if factoryNeedMerged(current) {
			if merged != nil {
				merged[need.ItemID] = true
			}
			return true
		}
		if head := factoryNeedHead(current); head != "" && head != need.HeadSHA {
			return true
		}
	}
	if view != nil {
		return false
	}
	// A caller with no view (a command applied to one item alone) still knows
	// what the stack recorded: the forge's own report of the base moving away
	// from the base commit is the same evidence a need's head gives.
	return observedBase != "" && i.BaseSHA != "" && observedBase != i.BaseSHA
}

// factoryRestackDue reports whether the item's next boundary is a restack: a
// restack the journal already owes (the stack says so, and the draft or the
// resume in between carried that state), or a base its needs have moved under
// it. The forge's word that the pull request conflicts with its base is not that
// news by itself: a stacked item never merges its base, it rebases onto it
// (spec §4.3), so the word restacks only a base the journal — or, for a target
// stack, a readable target head — says has moved.
func factoryRestackDue(view factoryItemView, i FactoryItem, o FactoryObservation) bool {
	if i.Stack == nil {
		return false
	}
	if factoryRestackRepairPending(i) != nil {
		// A rebase git could not apply is answered by the implementer's repair
		// round, and the journal moved the item onto the new base for that round
		// to stand on although the branch itself was not rebased. Until a publish
		// records the repaired branch, a restack would replay the branch from a
		// base it does not descend from, so none is owed however the turn between
		// them ended (a refused turn, a park, a retry).
		return false
	}
	if factoryRestackUncleanPending(i) {
		// A restack refused because the implementer's checkout was not clean on
		// the item's own branch. Stack.State stays at factoryStackRestacking so
		// the owed restack is not forgotten, but it must wait across any park,
		// resume, or daemon restart until the implementer publishes a clean
		// branch.
		return false
	}
	if i.Stack.State == factoryStackRestacking {
		return true
	}
	if i.Stack.State != factoryStackStacked || o.PR == nil || o.PR.State != "open" {
		return false
	}
	if o.PR.Mergeable == "conflicting" {
		// A rebase git could not apply is answered by the implementer's turn,
		// not by the same rebase again (unchanged).
		if factoryRestackRepair(factoryLastEffect(i)) {
			return factoryRestackNeeded(view, i, o.PR.BaseSHA, nil)
		}
		// The forge's word says the merge conflicts, not that the base moved.
		// A target stack stands on that branch's head, so a readable target
		// head that differs is news; everything else rests on the journal.
		if i.Stack.Kind == factoryStackTarget && o.TargetHead != "" && o.TargetHead != i.BaseSHA {
			return true
		}
		return factoryRestackNeeded(view, i, o.PR.BaseSHA, nil)
	}
	// The journal is the evidence, not the forge. A forge reports a pull
	// request's base as the branch stood when it was opened and never moves it
	// (factoryRoundPRBase), so waiting for the observed base SHA to differ would
	// never restack a dependent whose need took a repair round: the stack's own
	// record of each need's head is what says the need moved, and a need that
	// merged since is the same news (spec §4.3).
	return factoryRestackNeeded(view, i, o.PR.BaseSHA, nil)
}

// factoryRestackUncleanPending reports whether a restack refused because the
// implementer's checkout was not clean on the item's own branch and no clean
// implement, publish, or restack has completed since.
func factoryRestackUncleanPending(i FactoryItem) bool {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Status != "completed" || e.Outcome == nil || !e.Outcome.Confirmed {
			continue
		}
		switch e.Kind {
		case "implement", "publish", "restack":
			if e.Outcome.Error == "" {
				return false
			}
			if e.Kind == "restack" && strings.Contains(e.Outcome.Error, factoryRestackRequiresClean) {
				return true
			}
		}
	}
	return false
}

// factoryRestackRePlanOwed reports whether the item's stack names a base a
// restack could not make and the question that raised has been answered: the
// last effect was a restack that completed with no base, the plan that failed is
// still on the item, and no decision stands. The plan goes with the base it
// could not make, so the derivation plans again from the needs the journal
// holds now (factory-polish D5).
//
// The failed plan is kept until the derivation reads it again: the delivery
// pull request's recorded base is asked of it (factoryPRBase), so a need or an
// integration stack is not conflicted for the base the plan it lost named.
func factoryRestackRePlanOwed(i FactoryItem) bool {
	if i.Stack == nil || i.Decision != nil {
		return false
	}
	if factoryRestackRefusedUncleanSettled(i) {
		// The restack refused on its own precondition and never tried to make
		// a base: the conflict it was to repair is not what failed, so the
		// plan is not re-planned. The implementer's round comes first, whose
		// uncommitted work is why the restack refused.
		return false
	}
	if factoryNeedConflictRetryOwed(i) {
		// A need conflict ended for an item that already had a base: the retry
		// left its stack waiting and returned it to checking, and the new plan
		// is the restack's (spec D1).
		return true
	}
	last := factoryLastEffect(i)
	return last != nil && last.Kind == "restack" && last.Status == "completed" && last.Outcome != nil &&
		last.Outcome.Error != "" && last.Outcome.BaseSHA == ""
}

// factoryNeedConflictRetryOwed reports whether an item that already made a base
// waited on a need conflict, the wait's need moved, and the retry left the item
// in checking with its stack restacking to be planned again (spec D1). The
// newest need-conflict event is the retry and the stack still says a restack is
// owed; once the restack completes the stack is stacked again and the plan is no
// longer owed.
func factoryNeedConflictRetryOwed(i FactoryItem) bool {
	if i.Stack == nil || i.Stack.State != factoryStackRestacking || !factoryStackMade(i) {
		return false
	}
	for n := len(i.History) - 1; n >= 0; n-- {
		switch i.History[n].Kind {
		case "need_conflict_retry":
			return true
		case "need_conflict_waiting", "need_conflict_resolved", "need_conflict_answered":
			return false
		}
	}
	return false
}

// factoryRestackRepairBefore returns the restack whose conflict the effects
// before index n still owe a repair: the newest restack in them, when git could
// not apply its rebase and neither a publish nor an adoption has recorded the
// branch since, so no round has recorded that the branch stands on the base
// that restack moved the item to. A head adopted after the restack is the same
// record as a publish (factoryHeadAdoptedAfter): the branch moved off the head
// the restack could not rebase, by a push the factory or a person took as the
// item's own. A restack that was refused before it touched anything (no base,
// an error) is passed over, since it changed nothing. Anything else between — a
// refused or failed repair turn, a park, a resume — leaves the repair owed.
func factoryRestackRepairBefore(i FactoryItem, n int) *FactoryEffect {
	if n > len(i.Effects) {
		n = len(i.Effects)
	}
	for k := n - 1; k >= 0; k-- {
		e := i.Effects[k]
		switch e.Kind {
		case "publish":
			if e.Status == "completed" && (e.Outcome == nil || e.Outcome.Error == "") && factoryPublishPushed(i, e.ID) {
				return nil
			}
		case "restack":
			if factoryRestackRepair(&e) {
				if factoryHeadAdoptedAfter(i, e.ID) {
					return nil
				}
				return &e
			}
			if e.Outcome != nil && e.Outcome.Error != "" && e.Outcome.BaseSHA == "" {
				continue
			}
			return nil
		}
	}
	return nil
}

// factoryRestackRepairPending is factoryRestackRepairBefore over the whole
// journal: the restack whose conflict the item's next work is the repair of.
func factoryRestackRepairPending(i FactoryItem) *FactoryEffect {
	return factoryRestackRepairBefore(i, len(i.Effects))
}

// factoryHeadAdoptedAfter reports whether the journal records a head adopted
// after the restack effectID conflicted. The restack's own entry in the history
// is what an adoption must follow to say anything about it: the conflict is
// journalled when the restack completes, and a `pr_head_adopted` entry after it
// — the factory's own adoption of a head git proved descends from the recorded
// one (factoryAdoptForwardHead), or a person's adopt_head — is the record that
// the branch moved off the head the restack could not rebase. An adoption
// journalled before the restack, and a restack whose conflict left no entry to
// order an adoption by, pay nothing.
func factoryHeadAdoptedAfter(i FactoryItem, effectID string) bool {
	conflicted := -1
	for n, ev := range i.History {
		if ev.Kind == "restack_conflict" && ev.EffectID == effectID {
			conflicted = n
		}
	}
	if conflicted < 0 {
		return false
	}
	for n := conflicted + 1; n < len(i.History); n++ {
		if i.History[n].Kind == "pr_head_adopted" {
			return true
		}
	}
	return false
}

// factoryRoundAwaitsAnswer reports whether the newest round is one whose
// implement turn ended in a question and has not published its head. Such a
// round holds the implementer's work in progress — uncommitted in its checkout —
// and the turn that continues it, once the person has answered, is what
// publishes the head. A restack refuses over that work (the checkout is not
// clean), so it is derived after the round, never before it.
//
// The round's own implement effect is the evidence: the report it journalled is
// the question, and the round recording no head is the work not yet published.
func factoryRoundAwaitsAnswer(i FactoryItem) bool {
	if len(i.Rounds) == 0 {
		return false
	}
	r := i.Rounds[len(i.Rounds)-1]
	if r.HeadSHA != "" || r.ImplementEffectID == "" {
		return false
	}
	for _, e := range i.Effects {
		if e.ID != r.ImplementEffectID {
			continue
		}
		return e.Kind == "implement" && e.Status == "completed" && e.Outcome != nil && e.Outcome.Report != nil && e.Outcome.Report.Outcome == "needs_input"
	}
	return false
}

// factoryRestackConflictReason says, in words meant for the implementer that
// resolves it, the base a rebase could not be applied onto and the paths that
// conflicted. The full base is named because the turn rebases onto it.
func factoryRestackConflictReason(base string, paths []string) string {
	return fmt.Sprintf("rebasing onto %s conflicts in %s", base, strings.Join(paths, ", "))
}

// factoryRestackOffBaseReason says, for the implementer that merges it, why a
// restack could not replay the branch: the branch does not stand on the base the
// journal recorded for it, so it takes the new base by a merge. The paths a merge
// would conflict in are named as a rebase's conflict names them; with none, the
// merge is clean and the sentence says the branch is off its base instead.
func factoryRestackOffBaseReason(newBase, oldBase string, paths []string) string {
	if len(paths) > 0 {
		return factoryRestackConflictReason(newBase, paths)
	}
	return fmt.Sprintf("the branch does not stand on %s, the base the factory recorded for it, so it cannot be rebased onto %s", factorySeedShortSHA(oldBase), newBase)
}

// factoryRestackMergedReason says, for the implementer that merges it, why a
// restack could not replay a branch that already merged the base it stands on:
// a rebase would linearize the merge and replay the base's own commits. The
// paths a merge of the new base would conflict in are named as a rebase's
// conflict names them.
func factoryRestackMergedReason(newBase string, paths []string) string {
	if len(paths) > 0 {
		return factoryRestackConflictReason(newBase, paths)
	}
	return fmt.Sprintf("the branch has merged its base, so it cannot be rebased onto %s; it takes the base by a merge", newBase)
}

// factoryRestackRepairStandsOnBase reports whether the item's newest restack is
// one whose rebase git could not apply and the item still stands on the base that
// restack moved it to. The restack is the factory's own act: the journal moved
// the item (and its pull request's recorded base) onto that base, so the forge
// reporting some other base is the forge catching up, not a change made outside
// the factory's ownership.
func factoryRestackRepairStandsOnBase(i FactoryItem) bool {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind != "restack" {
			continue
		}
		return e.Status == "completed" && factoryRestackRepair(&e) && e.Outcome.BaseSHA == i.BaseSHA
	}
	return false
}

// factoryStackExplainsBase reports whether a base a forge reports for a stacked
// item's delivery pull request is one the item's own journal explains: the base
// it stands on, a head the stack records for a need, the base one of its rounds
// stood on, or the base a restack the journal records moved it from (spec §4.3).
//
// A forge reports a pull request's base as the branch stood when the pull
// request was opened and never moves it (factoryRoundPRBase), so after a restack
// the base it names is the one the journal itself moved the item off. That is
// not a change outside factory ownership, and a stacked item must not be
// conflicted for it.
func factoryStackExplainsBase(i FactoryItem, observed string) bool {
	if i.Stack == nil || observed == "" {
		return false
	}
	if observed == i.BaseSHA {
		return true
	}
	for _, need := range i.Stack.Needs {
		if need.HeadSHA != "" && need.HeadSHA == observed {
			return true
		}
	}
	for _, r := range i.Rounds {
		if r.BaseSHA != "" && r.BaseSHA == observed {
			return true
		}
	}
	for _, e := range i.Effects {
		if e.Kind == "restack" && e.Status == "completed" && e.ExpectedBase != "" && e.ExpectedBase == observed {
			return true
		}
	}
	return false
}

// factoryPRBaseSeen reports whether a forge's report of the base a delivery
// pull request stands on is one the item can be read against: the base the
// round's pull request records, or one its own stack explains (spec §4.3). Only
// a stacked item has the second answer; a legacy item is read exactly as it was.
func factoryPRBaseSeen(i FactoryItem, r FactoryRound, observed string) bool {
	return observed == factoryRoundPRBase(i, r) || factoryStackExplainsBase(i, observed)
}

// factoryReadyBaseSeen reports whether the base a forge reports for a delivery
// pull request is the one the ready step expects, or one the item's own stack
// explains (spec §4.3). A restacked item's pull request keeps naming the base it
// was opened on, because a forge never moves it, so the ready step must read
// that base as its own history rather than as a revision somebody else made.
func factoryReadyBaseSeen(i FactoryItem, observed, expected string) bool {
	return observed == expected || factoryStackExplainsBase(i, observed)
}

// factoryForgeRetarget reports whether the forge moved the item's delivery pull
// request onto the item's own target branch. A forge does that itself when the
// branch a pull request was opened on is deleted, which is what a need's merge
// does to the branch a stacked item was built on.
//
// The move is the retarget the controller's own pass makes (retargetDependent,
// which journals pr_retargeted), so it is accepted rather than raised as a change
// outside factory ownership — but only when the plan the item's needs now name is
// that same branch. A retarget anywhere else is still somebody else's, and the
// ownership check stops the item for it (design D2).
func factoryForgeRetarget(view factoryItemView, i FactoryItem, observed FactoryPR) bool {
	if i.Stack == nil || view == nil || len(i.PRs) == 0 || observed.State != "open" {
		return false
	}
	target := factoryTargetBranch(i)
	if target == "" || i.Stack.BaseBranch == "" || i.Stack.BaseBranch == target || observed.BaseRef != target {
		return false
	}
	saved := i.PRs[len(i.PRs)-1]
	if observed.Number != saved.Number || factoryForgeID(observed) != factoryForgeID(saved) || observed.HeadRef != i.Branch || saved.HeadRef != i.Branch || saved.BaseRef != i.Stack.BaseBranch {
		return false
	}
	plan, _, err := factoryStackPlan(view, i)
	return err == nil && plan.BaseBranch == target
}

// factoryAcceptRetarget records the retarget the forge made, where the
// controller's own retarget records it: the stack stands on the branch the pull
// request now merges into, and the restack onto that branch's head follows at the
// item's next boundary (design D2, spec §4.5). A journal write is what makes the
// move real, so a pass that cannot read the plan leaves the record alone.
func factoryAcceptRetarget(i *FactoryItem, view factoryItemView, observed FactoryPR, now time.Time) {
	if i.Stack == nil {
		return
	}
	plan, _, err := factoryStackPlan(view, *i)
	if err != nil {
		return
	}
	previous := i.Stack.BaseBranch
	plan.State = factoryStackRestacking
	i.Stack = &plan
	i.PRs[len(i.PRs)-1].BaseRef = observed.BaseRef
	if strings.TrimSpace(observed.BaseSHA) != "" {
		i.PRs[len(i.PRs)-1].BaseSHA = observed.BaseSHA
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_retargeted", Message: fmt.Sprintf("pull request #%d moved from %s to %s", observed.Number, previous, observed.BaseRef)})
}

// factoryStackNeverMade reports whether an item with needs has never had a
// base made: it holds no effect, or every effect it holds is a completed
// `stack` that made no base — a need conflict. Such an item is stacked again
// by the scheduler once nothing is asked of a person (factory-polish R1, D1).
func factoryStackNeverMade(i FactoryItem) bool {
	for _, e := range i.Effects {
		if e.Kind != "stack" || e.Status != "completed" || e.Outcome == nil || e.Outcome.Error == "" || e.Outcome.BaseSHA != "" {
			return false
		}
	}
	return true
}

// factoryStackMade reports whether the item ever stood on a base of its own: a
// stack of it completed without an error. Such an item is restacked when its
// needs move, never stacked as a first run is.
func factoryStackMade(i FactoryItem) bool {
	for _, e := range i.Effects {
		if e.Kind == "stack" && e.Status == "completed" && (e.Outcome == nil || e.Outcome.Error == "") {
			return true
		}
	}
	return false
}

// stackQueued journals and dispatches the `stack` effect that fixes a queued
// item's base before anything runs on it (spec §4.2). The plan is journalled
// waiting with the effect, so the effect makes exactly the base the journal
// names and nothing else can move it; the outcome marks it stacked and records
// the commit.
func (c *FactoryController) stackQueued(ctx context.Context, i FactoryItem, view factoryItemView) error {
	stack, _, err := factoryStackPlan(view, i)
	if err != nil {
		return err
	}
	now := c.now()
	next := factoryCopy(i)
	e := factoryNext(&next, "stack", "", 0, now)
	stack.State = factoryStackWaiting
	next.Stack = &stack
	saved, err := c.internalUpdate(i, "stack", func(dst *FactoryItem) error {
		*dst = next
		dst.Version = i.Version
		return nil
	})
	if err != nil {
		return err
	}
	return c.dispatchIfLaneFree(ctx, saved, *e)
}

// factoryStackedConflictPersists reports whether a stacked item's delivery
// pull request still conflicts after the factory did what it can do about it: a
// restack that git could not apply was answered by an implementer's turn, and
// the forge still says the pull request conflicts with a base the item already
// stands on. Nothing in the factory's rules rebases or merges again, so the
// conflict is the person's to resolve, and the item says so rather than waiting
// for checks the forge will not run on a conflicting pull request.
//
// A target that has moved on from the base the item stands on is not a base
// the item stands on: the restack onto it is what the factory owes next, so the
// conflict is raised only once the item is on that head.
func factoryStackedConflictPersists(i FactoryItem, o FactoryObservation) bool {
	if i.Stack == nil || o.Error != "" || o.PR == nil || o.PR.State != "open" || o.PR.Mergeable != "conflicting" {
		return false
	}
	if factoryRestackRepair(factoryLastEffect(i)) {
		return false
	}
	// The repair is paid and the target has moved on from the base the item
	// stands on: a restack onto the target's head is owed instead
	// (factoryRestackDue derives it at the next boundary, which is the one
	// after the adoption when an adoption is what paid the repair). While the
	// repair is still owed the stop stays, and so it does where the target's
	// head could not be read.
	if factoryRestackRepairPending(i) == nil && i.Stack.State == factoryStackStacked && i.Stack.Kind == factoryStackTarget && o.TargetHead != "" && o.TargetHead != i.BaseSHA {
		return false
	}
	for _, e := range i.Effects {
		if factoryRestackRepair(&e) {
			return true
		}
	}
	return false
}

// factoryStackedConflictReason is the sentence a persistent conflict is raised
// with.
func factoryStackedConflictReason(i FactoryItem, o FactoryObservation) string {
	return fmt.Sprintf("pull request #%d still conflicts with %s after the implementer resolved the conflict of its restack, and the item already stands on the target's head, so nothing more is rebased or merged for it; resolve the conflict by hand, retry, or stop this item", o.PR.Number, factoryTargetBranch(i))
}
