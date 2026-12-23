package bridge

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// The queue's order. An item carries a rank — a fractional-index string over
// factoryRankDigits, compared bytewise — so a person who moves one item between
// two others rewrites that one item and nothing else. Approval puts a new item
// at the bottom of the queue, and the `rank` command moves one item.
//
// ApprovedAt is never rewritten by a move: it says when the item was approved,
// and the recovery rules that keep a route-only retry from reordering the queue
// rest on it. An item with no rank at all sorts after every ranked item, by
// ApprovedAt and id, which is the order every item had before ranks existed, so
// a journal written then replays in the order it always had.

// factoryItemView answers one item the journal holds, by its id, as a copy: a
// mutation must never reach the store's own value, and an id the journal does
// not hold is simply absent.
//
// It is how a rule that spans two items is checked under the store's lock, so
// two writers cannot each see a state the other is about to contradict.
type factoryItemView func(id string) (FactoryItem, bool)

// factoryItems answers every item the journal holds, as copies. A rank question
// is an ordering question — where the queue ends, which item stands beside a
// neighbour — so it needs the whole set and not one lookup. It is a function so
// an update that asks nothing pays nothing.
type factoryItems func() []FactoryItem

// factoryRankDigits is the alphabet a rank is written in, smallest first. No
// rank this file writes ends in the smallest digit: a rank that did would leave
// no string between it and its own prefix, and the space between two ranks is
// what the next move needs.
const factoryRankDigits = "0123456789abcdefghijklmnopqrstuvwxyz"

// factoryRankDigit is the position of c in the rank alphabet, or -1 for a byte
// it does not hold. A rank is written by factoryRankBetween, so a byte outside
// the alphabet is a corrupted record rather than a rank: every path below still
// terminates on one.
func factoryRankDigit(c byte) int { return strings.IndexByte(factoryRankDigits, c) }

// factoryRankPrefix is the length of the prefix before and after share.
func factoryRankPrefix(before, after string) int {
	n := 0
	for n < len(before) && n < len(after) && before[n] == after[n] {
		n++
	}
	return n
}

// factoryRankBetween answers a rank strictly between before and after, over
// factoryRankDigits and compared bytewise. An empty before is the queue's open
// low end and an empty after its open high end, so factoryRankBetween("", "")
// answers a first rank with room on both sides of it, and
// factoryRankBetween(last, "") answers the bottom of the queue.
//
// before must sort before after, which is what a caller reading the queue's
// order has. The answer is never empty and never ends in the smallest digit, so
// the space between any two ranks this function produced is never empty.
func factoryRankBetween(before, after string) string {
	last := len(factoryRankDigits) - 1
	switch {
	case before == "" && after == "":
		// An empty queue starts in the middle of the alphabet, so the first
		// person to rank anything can put it on either side.
		return string(factoryRankDigits[last/2])
	case before == "":
		digit := factoryRankDigit(after[0])
		if digit >= 2 {
			return string(factoryRankDigits[digit/2])
		}
		// Nothing fits above after's first digit: keep the open end's digit,
		// which is below it, and find room inside after's own tail.
		return string(factoryRankDigits[0]) + factoryRankBetween("", after[1:])
	case after == "":
		digit := factoryRankDigit(before[0])
		if digit < last {
			return string(factoryRankDigits[digit+1])
		}
		// before starts at the top of the alphabet: the room above it is above
		// its tail.
		return string(factoryRankDigits[last]) + factoryRankBetween(before[1:], "")
	}
	if n := factoryRankPrefix(before, after); n > 0 {
		return before[:n] + factoryRankBetween(before[n:], after[n:])
	}
	lo, hi := factoryRankDigit(before[0]), factoryRankDigit(after[0])
	if hi-lo >= 2 {
		mid := (lo + hi) / 2
		return string(factoryRankDigits[mid])
	}
	// The first digits are neighbours, so nothing fits between them: the answer
	// keeps before's first digit, which is below after's, and finds room above
	// its tail.
	return before[:1] + factoryRankBetween(before[1:], "")
}

// factoryRankLess orders two items as the queue is read: a ranked item before
// an unranked one, two ranks bytewise, and — for items with no rank, and for
// two that carry the same one — by approval time and then id, which is the
// order the queue had before ranks existed.
func factoryRankLess(a, b FactoryItem) bool {
	if (a.Rank == "") != (b.Rank == "") {
		return a.Rank != ""
	}
	if a.Rank != b.Rank {
		return a.Rank < b.Rank
	}
	if !a.ApprovedAt.Equal(b.ApprovedAt) {
		return a.ApprovedAt.Before(b.ApprovedAt)
	}
	return a.ID < b.ID
}

// factoryLastRank is the rank the queue ends at: the greatest rank any item
// holds, or "" when no item holds one.
func factoryLastRank(items factoryItems) string {
	last := ""
	for _, item := range factoryItemsOf(items) {
		if item.Rank > last {
			last = item.Rank
		}
	}
	return last
}

// factoryLastRankInTier is the rank the queue's tier ends at: the greatest rank
// any item whose effective priority is tier holds, or "" when the tier holds
// none.
//
// Ranks are ordered within a tier and never across one (design D4), so a new
// item is placed after the last rank of its own tier rather than after the last
// rank in the journal — an urgent item approved now must not land below a low
// item's rank, where the tier ordering would still show it first but the next
// move's neighbours would be read from the wrong tier.
func factoryLastRankInTier(items []FactoryItem, eff map[string]factoryEffectivePriority, tier string) string {
	last := ""
	for _, item := range items {
		if factoryPriorityTier(eff[item.ID].Effective) != tier {
			continue
		}
		if item.Rank > last {
			last = item.Rank
		}
	}
	return last
}

// factoryRankBetweenUnique answers a rank strictly between lo and hi that no
// item in items holds.
//
// A rank is only unique within a tier in principle: an item entering a tier it
// did not start in — through its own priority move, or through inheritance —
// can meet a rank string another item of that tier already holds. The generated
// candidate is therefore bisected toward lo until it is unused, which the dense
// alphabet makes terminate in a few steps.
func factoryRankBetweenUnique(lo, hi string, items []FactoryItem) string {
	held := make(map[string]bool, len(items))
	for _, item := range items {
		if item.Rank != "" {
			held[item.Rank] = true
		}
	}
	candidate := factoryRankBetween(lo, hi)
	for n := 0; held[candidate] && n < len(factoryRankDigits)*4; n++ {
		candidate = factoryRankBetween(lo, candidate)
	}
	return candidate
}

// factoryItemsOf answers the items an update handed a mutation, or none.
func factoryItemsOf(items factoryItems) []FactoryItem {
	if items == nil {
		return nil
	}
	return items()
}

// factoryItemByID answers one item the journal holds, by id, from the set a
// mutation was handed — discarded items included, which is what lets the queue
// commands answer a discarded id with the state it reached.
func factoryItemByID(items factoryItems, id string) (FactoryItem, bool) {
	for _, item := range factoryItemsOf(items) {
		if item.ID == id {
			return item, true
		}
	}
	return FactoryItem{}, false
}

// factoryQueueOrder is every other item, in the order the queue is read in: the
// item's effective priority tier first, then its rank within that tier. A
// discarded item is never in it: it was thrown away before it was approved, so
// it holds no rank that places it anywhere.
func factoryQueueOrder(items factoryItems, self string) []FactoryItem {
	all := factoryItemsOf(items)
	eff := factoryEffectivePriorities(all)
	order := make([]FactoryItem, 0, len(all))
	for _, item := range all {
		if item.ID == self || item.State == "discarded" {
			continue
		}
		order = append(order, item)
	}
	sort.SliceStable(order, func(a, b int) bool {
		return factoryQueueBefore(order[a], order[b], eff)
	})
	return order
}

// factoryQueueBefore orders two items as the queue is read: the better
// effective priority first, then factoryRankLess — the rank a person set and,
// for items carrying none, approval time and id.
func factoryQueueBefore(a, b FactoryItem, eff map[string]factoryEffectivePriority) bool {
	if wa, wb := eff[a.ID].weight(), eff[b.ID].weight(); wa != wb {
		return wa < wb
	}
	return factoryRankLess(a, b)
}

// factoryRankedBefore is the nearest ranked item above position pos, or "" for
// the open low end: the nearest one, not the first rank in the set, because an
// item with no rank sorts after every ranked one.
func factoryRankedBefore(order []FactoryItem, pos int) string {
	for n := pos - 1; n >= 0; n-- {
		if order[n].Rank != "" {
			return order[n].Rank
		}
	}
	return ""
}

// factoryRankedAfter is the nearest ranked item below position pos, or "" for
// the open high end.
func factoryRankedAfter(order []FactoryItem, pos int) string {
	for n := pos + 1; n < len(order); n++ {
		if order[n].Rank != "" {
			return order[n].Rank
		}
	}
	return ""
}

// factoryEdgeLimit is the most edges of either kind one item may carry. The
// queue is drawn and read by a person, so a list longer than this is a mistake
// rather than an intention.
const factoryEdgeLimit = 16

// factoryEdges answers one edge list the way the journal stores it: whitespace
// trimmed, bytewise sorted and without duplicates, and nil when it names
// nothing, so an item with no edges keeps the bytes it always had. Sorting and
// de-duplicating is normalization, not a rule: whether an edge may exist at all
// is a question about the journal's other items, answered by factoryCheckEdges.
func factoryEdges(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// factorySameEdges reports whether two edge lists name the same items. Both are
// normalized first, so an unsorted or duplicated journal record compares equal
// to the canonical list of the same edges.
func factorySameEdges(a, b []string) bool {
	x, y := factoryEdges(a), factoryEdges(b)
	if len(x) != len(y) {
		return false
	}
	for n := range x {
		if x[n] != y[n] {
			return false
		}
	}
	return true
}

// factoryEdgeTarget answers the item an edge names, or false when the view does
// not hold it — including when there is no view at all, which is what a command
// applied to one item alone has.
func factoryEdgeTarget(view factoryItemView, id string) (FactoryItem, bool) {
	if view == nil {
		return FactoryItem{}, false
	}
	return view(id)
}

// factoryCheckEdges refuses an edge set the queue cannot carry: an id this
// journal does not hold, the item itself, an item in another repository, more
// than factoryEdgeLimit edges of either kind, and a need that would make a
// cycle among needs. Every rule is answered from view, which the store reads
// under its own lock with every item visible, so two writers cannot each check
// against a journal the other is about to contradict.
//
// Duplicates are normalized away by factoryEdges rather than refused: a client
// that names one edge twice has said one thing.
func factoryCheckEdges(view factoryItemView, self FactoryItem, needs, notAlongside []string) error {
	needs, notAlongside = factoryEdges(needs), factoryEdges(notAlongside)
	for _, edge := range []struct {
		kind string
		ids  []string
	}{{"need", needs}, {"not-alongside", notAlongside}} {
		if len(edge.ids) > factoryEdgeLimit {
			return fmt.Errorf("%w: an item holds at most %d %s edges, and this one names %d", ErrFactoryConflict, factoryEdgeLimit, edge.kind, len(edge.ids))
		}
		for _, id := range edge.ids {
			switch {
			case id == "":
				return fmt.Errorf("%w: a %s edge names no item", ErrFactoryConflict, edge.kind)
			case id == self.ID:
				return fmt.Errorf("%w: item %s cannot be its own %s", ErrFactoryConflict, self.ID, edge.kind)
			}
			other, ok := factoryEdgeTarget(view, id)
			if !ok {
				return fmt.Errorf("%w: %s edge names item %s, which this factory does not hold", ErrFactoryConflict, edge.kind, id)
			}
			if other.State == "discarded" {
				// A discarded draft will never run, so an edge to it would leave
				// the dependent waiting for work nobody will do.
				return fmt.Errorf("%w: item %s was discarded", ErrFactoryConflict, id)
			}
			if other.RepoID != self.RepoID {
				return fmt.Errorf("%w: %s edge names item %s in repository %s, and this item is in %s", ErrFactoryConflict, edge.kind, id, other.RepoID, self.RepoID)
			}
		}
	}
	return factoryCheckNeedCycle(view, self, needs)
}

// factoryCheckNeedCycle refuses a needs list that would make a cycle among
// needs: following needs from one of the item's own needs must never lead back
// to the item itself. The walk is depth-first over the view, which is the
// journal as it stands under the lock, so it reads the needs a stored item
// carries rather than a copy that a racing write could have moved.
func factoryCheckNeedCycle(view factoryItemView, self FactoryItem, needs []string) error {
	if self.ID == "" {
		// An item that does not exist yet cannot be needed by anything, so no
		// cycle can pass through it.
		return nil
	}
	for _, need := range needs {
		if chain, found := factoryNeedChain(view, need, self.ID); found {
			return fmt.Errorf("%w: need on %s would make a cycle among needs: %s", ErrFactoryConflict, need, strings.Join(chain, " → "))
		}
	}
	return nil
}

// factoryNeedChain answers the chain of needs that leads from start back to
// target, inclusive, so a refusal can name the edges that close the cycle.
func factoryNeedChain(view factoryItemView, start, target string) ([]string, bool) {
	seen := map[string]bool{}
	var walk func(id string, path []string) ([]string, bool)
	walk = func(id string, path []string) ([]string, bool) {
		chain := append(append([]string(nil), path...), id)
		if id == target {
			return chain, true
		}
		if seen[id] {
			return nil, false
		}
		seen[id] = true
		item, ok := factoryEdgeTarget(view, id)
		if !ok {
			return nil, false
		}
		for _, next := range item.Needs {
			if found, ok := walk(next, chain); ok {
				return found, true
			}
		}
		return nil, false
	}
	return walk(start, nil)
}

// factoryApplySetEdges replaces an item's needs and not-alongside edges. Needs
// may move only while the item has no effects: a started item is running on the
// base its needs decided, and changing them under it would move that base.
// Not-alongside says only which items never share a lane, so it may move at any
// time.
func factoryApplySetEdges(i *FactoryItem, c FactoryCommand, view factoryItemView, now time.Time) error {
	q := c.Queue
	if q == nil {
		return fmt.Errorf("%w: queue payload required", errFactoryInput)
	}
	if i.State == "discarded" {
		// A discarded draft is terminal: its record is history, not work, so
		// an edge command that names it as its subject changes nothing.
		return fmt.Errorf("%w: item %s was discarded, so its edges cannot change", ErrFactoryConflict, i.ID)
	}
	needs, notAlongside := factoryEdges(q.Needs), factoryEdges(q.NotAlongside)
	if len(i.Effects) > 0 && !factorySameEdges(needs, i.Needs) {
		return fmt.Errorf("%w: item %s has started, so its needs cannot change", ErrFactoryConflict, i.ID)
	}
	if err := factoryCheckEdges(view, *i, needs, notAlongside); err != nil {
		return err
	}
	if !factorySameEdges(needs, i.Needs) {
		// Re-pointing the needs drops the deliberate soft-start override: the
		// item no longer branches from the need the person chose, so it waits
		// on its needs again until a new soft_start is asked for.
		factoryClearSoftStart(i, now, "the item's needs changed after it soft-started; the soft start was cleared")
	}
	i.Needs, i.NotAlongside = needs, notAlongside
	return nil
}

// A need's state is derived from the item it names, never stored on the item
// that depends on it (spec §4.1), so nothing drifts when the need moves: a need
// that reaches ready, or whose delivery pull request merges, satisfies its
// dependents the moment it does, and one that fails asks them.
type factoryNeedState int

const (
	// factoryNeedWaiting is a need that is neither done nor abandoned: a draft,
	// a queued item, or one still working.
	factoryNeedWaiting factoryNeedState = iota
	// factoryNeedMet is a need the dependent may start on: it is `ready`, or the
	// delivery pull request it stands on merged.
	factoryNeedMet
	// factoryNeedFailed is a need that will never satisfy the dependent: it was
	// closed without a merged delivery pull request, or deleted.
	factoryNeedFailed
)

// factoryNeedStateOf answers one need's state from the item it names. ok is
// false for an id the journal no longer holds, which is a failed need: an item
// that was deleted never becomes ready.
//
// A merged delivery pull request is checked before the state, because a merge is
// what closes an item that succeeded: closed-by-merge is a met need, and closed
// any other way is a failed one.
func factoryNeedStateOf(need FactoryItem, ok bool) factoryNeedState {
	if !ok {
		return factoryNeedFailed
	}
	if len(need.PRs) > 0 && need.PRs[len(need.PRs)-1].State == "merged" {
		return factoryNeedMet
	}
	switch need.State {
	case "closed", "discarded":
		// A closed or discarded item ended, whatever its hold says: a
		// discarded draft never runs, so it will never satisfy the item that
		// needs it. The discard rule refuses to leave a live item pointing at a
		// discarded draft, so this is only reachable from a journal written by
		// hand — and it is read as the failure it is, rather than as a need that
		// might still arrive. A closed need ended without its delivery pull
		// request merging, so it fails the dependent as it always did. A stale
		// hold on an ended item is no wait.
		return factoryNeedFailed
	}
	// A held item is not done, whatever its state: its branch may still move.
	// Only a merged delivery pull request meets a need.
	if factoryHeld(need) {
		return factoryNeedWaiting
	}
	switch need.State {
	case "ready":
		return factoryNeedMet
	case "stopped":
		// A paused need can resume (factory pause and close D5): its dependents
		// wait for it, exactly as they wait for a need that has not arrived
		// yet, so it is a wait and never a failure.
		return factoryNeedWaiting
	}
	return factoryNeedWaiting
}

// factoryNeedsMet answers whether a queued item may start (spec §4.1): every one
// of its needs is met. An item that needs nothing is met. The failed and
// waiting needs are named separately, so a caller can ask the person about the
// first failure and say what it is still waiting for.
func factoryNeedsMet(view factoryItemView, i FactoryItem) (met bool, failed, waiting []string) {
	for _, id := range i.Needs {
		need, ok := factoryEdgeTarget(view, id)
		switch factoryNeedStateOf(need, ok) {
		case factoryNeedMet:
		case factoryNeedFailed:
			failed = append(failed, id)
		default:
			waiting = append(waiting, id)
		}
	}
	return len(failed) == 0 && len(waiting) == 0, failed, waiting
}

// factorySoftStarted reports whether the item was soft-started: the person
// started a queued item on a blocking need's published pull request head while
// the need edge stayed in place (blast radius design D3). A later edge change
// clears it, so the override never survives a need it no longer branches from.
func factorySoftStarted(i FactoryItem) bool {
	for n := len(i.History) - 1; n >= 0; n-- {
		switch i.History[n].Kind {
		case "soft_started":
			return true
		case "soft_start_cleared":
			return false
		}
	}
	return false
}

// factoryClearSoftStart drops a soft-start override whose need edge has changed:
// the bypass, the stack base it recorded, and the base sha. The item waits on
// its needs again, and a later soft_start is offered on what remains.
func factoryClearSoftStart(i *FactoryItem, now time.Time, reason string) {
	if i == nil || !factorySoftStarted(*i) {
		return
	}
	i.Stack = nil
	i.BaseSHA = ""
	i.History = append(i.History, FactoryEvent{At: now, Kind: "soft_start_cleared", Message: reason})
}

// factoryNeedPublishedHead answers the head of a need's published pull request,
// or "" when it has none: a closed or merged pull request is not a head a
// dependent can start on.
func factoryNeedPublishedHead(need FactoryItem) string {
	if len(need.PRs) == 0 {
		return ""
	}
	p := need.PRs[len(need.PRs)-1]
	if p.State != "" && p.State != "open" {
		return ""
	}
	return strings.TrimSpace(p.HeadSHA)
}

// factoryApplySoftStart applies the deliberate soft_start override (blast radius
// design D3): a queued item blocked on an unmerged need with a published pull
// request head records that head as its stack base, without dropping the need
// edge. Hard merge-gating stays intact because the edge remains and the ready
// gate still reads it.
func factoryApplySoftStart(i *FactoryItem, p *factoryPrincipal, view factoryItemView, items factoryItems, now time.Time) error {
	if i.State != "queued" {
		return fmt.Errorf("%w: only a queued item can soft start; the item is %s", ErrFactoryConflict, i.State)
	}
	if len(i.Needs) == 0 {
		return fmt.Errorf("%w: the item needs nothing to soft start on", ErrFactoryConflict)
	}
	if factorySoftStarted(*i) {
		return fmt.Errorf("%w: the item already started on a current head", ErrFactoryConflict)
	}
	need, head, ok := factorySoftStartNeed(*i, view, items)
	if !ok {
		return fmt.Errorf("%w: no blocking need has a published pull request head to soft start on", ErrFactoryConflict)
	}
	stack := FactoryStack{
		Kind:       factoryStackNeed,
		BaseBranch: factoryNeedBranch(need),
		State:      factoryStackStacked,
		Needs:      []FactoryStackNeed{{ItemID: need.ID, HeadSHA: head}},
	}
	i.Stack = &stack
	i.BaseSHA = head
	message := fmt.Sprintf("the person started the item on need %s's current pull request head %s", need.ID, factorySeedShortSHA(head))
	if p != nil {
		i.History = append(i.History, p.event("soft_started", message, "", now))
	} else {
		i.History = append(i.History, FactoryEvent{At: now, Kind: "soft_started", Message: message})
	}
	return nil
}

// factorySoftStartNeed answers the blocking need a soft start branches from and
// the head of its published pull request. A met need blocks nothing, so it is
// never one.
func factorySoftStartNeed(i FactoryItem, view factoryItemView, items factoryItems) (FactoryItem, string, bool) {
	var all []FactoryItem
	lookup := func(id string) (FactoryItem, bool) {
		if need, ok := factoryEdgeTarget(view, id); ok {
			return need, true
		}
		if all == nil && items != nil {
			all = items()
			if all == nil {
				all = []FactoryItem{}
			}
		}
		for _, need := range all {
			if need.ID == id {
				return need, true
			}
		}
		return FactoryItem{}, false
	}
	for _, id := range i.Needs {
		need, ok := lookup(id)
		if !ok || factoryNeedStateOf(need, ok) == factoryNeedMet {
			continue
		}
		if head := factoryNeedPublishedHead(need); head != "" {
			return need, head, true
		}
	}
	return FactoryItem{}, "", false
}

// factoryDecisionNamesNeed reports whether d is a question a need raised —
// `need_failed`, or `need_conflict` for needs that cannot share one base —
// and names that need.
//
// The need is the decision's own field, so nothing is read out of prose. A
// decision journalled before that field existed names it only in its reason —
// which is also the text the person reads — and is read that way, so an item
// an earlier release parked can still be dropped.
func factoryDecisionNamesNeed(d *FactoryDecision, id string) bool {
	if d != nil && d.Kind == "need_conflict" {
		// A conflict names its needs structurally (factory-polish R2): the first
		// in NeedID, which the Studio's action reads, and all of them in
		// NeedIDs. A conflict journalled before those fields existed carries
		// neither, and is read from the reason text the person also reads, so an
		// item an earlier release parked can still be dropped.
		if d.NeedID == id {
			return true
		}
		for _, named := range d.NeedIDs {
			if named == id {
				return true
			}
		}
		return strings.Contains(d.Reason, id)
	}
	if d == nil || d.Kind != "need_failed" {
		return false
	}
	if d.NeedID != "" {
		return d.NeedID == id
	}
	return strings.Contains(d.Reason, id)
}

// factoryNeedFailedReason says, in words meant for a person, which need failed
// and what they can do about it. The need's id is in the text: it is the name
// `drop_need` takes, and factoryDecisionNamesNeed reads it back.
func factoryNeedFailedReason(view factoryItemView, id string) string {
	need, ok := factoryEdgeTarget(view, id)
	if !ok {
		return fmt.Sprintf("need %s was deleted; drop the need or stop this item to go on", id)
	}
	name := id
	if title := strings.TrimSpace(need.Title); title != "" {
		name = fmt.Sprintf("%s (%s)", id, title)
	}
	return fmt.Sprintf("need %s was closed without a merged delivery PR; drop the need or stop this item to go on", name)
}

// factoryNeedPausedReason says, in words meant for a person, that a need this
// item builds on is paused and what they can do about it (factory pause and
// close D5). A paused need is a wait, never a failure: the reason names the
// need, which is the name `drop_need` takes, and offers resume.
func factoryNeedPausedReason(view factoryItemView, id string) string {
	name := id
	if need, ok := factoryEdgeTarget(view, id); ok {
		if title := strings.TrimSpace(need.Title); title != "" {
			name = fmt.Sprintf("%s (%s)", id, title)
		}
	}
	return fmt.Sprintf("need %s is paused; resume it or drop the need", name)
}

// factoryHeldNeed is the need an item waits on that is held, unless that need's
// pull request merged, and whether it has one.
func factoryHeldNeed(view factoryItemView, i FactoryItem) (string, bool) {
	for _, id := range i.Needs {
		need, ok := factoryEdgeTarget(view, id)
		if ok && factoryHeld(need) && !factoryNeedMerged(need) {
			return id, true
		}
	}
	return "", false
}

// factoryNeedHeldReason words a wait on a held need for the status line.
func factoryNeedHeldReason(view factoryItemView, id string) string {
	title, owner := id, "someone"
	if need, ok := factoryEdgeTarget(view, id); ok {
		if t := strings.TrimSpace(need.Title); t != "" {
			title = t
		}
		if h := factoryHoldHolder(need.Hold); h != "" {
			owner = h
		}
	}
	return fmt.Sprintf("Waiting for %s, held by %s", title, owner)
}

// factoryPausedNeed is the need an item waits on that is paused: the first of
// its needs that is stopped, and whether it has one. A paused need is a wait,
// so a decision the item holds because of one can be cleared (factory pause
// and close D5).
func factoryPausedNeed(view factoryItemView, i FactoryItem) (string, bool) {
	for _, id := range i.Needs {
		need, ok := factoryEdgeTarget(view, id)
		if !ok {
			continue
		}
		if need.State == "stopped" && factoryNeedStateOf(need, ok) == factoryNeedWaiting {
			return id, true
		}
	}
	return "", false
}

// factoryNeedDecisionPaused answers the need a `need_failed` or `need_conflict`
// decision names that is stopped, and whether it names one at all. Such a
// decision was raised because a need was stopped, and a paused need is a wait
// now (factory pause and close D5): the item withdraws it on its next pass.
func factoryNeedDecisionPaused(view factoryItemView, i FactoryItem) (string, bool) {
	d := i.Decision
	if d == nil || (d.Kind != "need_failed" && d.Kind != "need_conflict") {
		return "", false
	}
	for _, id := range i.Needs {
		if !factoryDecisionNamesNeed(d, id) {
			continue
		}
		need, ok := factoryEdgeTarget(view, id)
		if ok && need.State == "stopped" && factoryNeedStateOf(need, ok) == factoryNeedWaiting {
			return id, true
		}
	}
	return "", false
}

// factoryApplyDropNeed removes one of an item's needs (spec §4.1). It is how a
// person resolves a `need_failed` decision: the dependent no longer waits for
// the item that failed, so the edge goes, and a decision raised for that need
// goes with it. An item that never started queues again; one that started
// takes the state its last completed effect implies, never `queued`, so the
// scheduler's queued gate cannot strand a live worker while a remaining need is
// not failed (factory-polish D3). Nothing else about the item changes: it is
// not started, stopped or re-approved here.
func factoryApplyDropNeed(i *FactoryItem, c FactoryCommand, now time.Time) error {
	if c.Queue == nil {
		return fmt.Errorf("%w: queue payload required", errFactoryInput)
	}
	id := strings.TrimSpace(c.Queue.ItemID)
	if id == "" {
		return fmt.Errorf("%w: drop_need names no item", errFactoryInput)
	}
	if i.State == "discarded" {
		// A discarded draft is terminal: its record is history, not work, so a
		// need it still lists cannot be dropped.
		return fmt.Errorf("%w: item %s was discarded, so its needs cannot change", ErrFactoryConflict, i.ID)
	}
	kept := make([]string, 0, len(i.Needs))
	found := false
	for _, need := range i.Needs {
		if need == id {
			found = true
			continue
		}
		kept = append(kept, need)
	}
	if !found {
		return fmt.Errorf("%w: item %s does not need %s", ErrFactoryConflict, i.ID, id)
	}
	if len(i.Effects) > 0 && !factoryDecisionNamesNeed(i.Decision, id) {
		// An item that has started keeps its needs: they are what it was built
		// on. The one exception is decision 19 — a need that failed or
		// conflicts, which the person answers by dropping exactly the need its
		// decision names, so the item returns to the queue.
		return fmt.Errorf("%w: item %s has started, so %s can be dropped only for the decision it raised", ErrFactoryConflict, i.ID, id)
	}
	i.Needs = factoryEdges(kept)
	if factoryDecisionNamesNeed(i.Decision, id) {
		i.Decision = nil
		if i.State != "stopping" {
			// A stopping item keeps its stop: the person already asked for it,
			// and dropping a need answers the question without cancelling the
			// stop in flight (factory-polish R2).
			if len(i.Effects) == 0 || factoryStackNeverMade(*i) {
				// An item with no effects, or whose only effects are stack
				// attempts that made no base, never started: it returns to the
				// queue, where the scheduler stacks it on its remaining need
				// (factory-polish R1/R2).
				i.State = "queued"
			} else if last := factoryLastEffect(*i); last != nil {
				// A started item goes back to the state its last completed effect
				// implies, never queued: the scheduler's queued gate would strand a
				// live worker while a remaining need is not failed (factory-polish D3).
				i.State = factoryStateAfterRecovery(*last)
				if i.State == "queued" {
					i.State = "checking"
				}
			} else {
				i.State = "queued"
			}
		}
	}
	// Dropping a need changes the edges the soft-start override branched on,
	// so the override is cleared with the edge it named.
	factoryClearSoftStart(i, now, "the item's needs changed after it soft-started; the soft start was cleared")
	i.History = append(i.History, FactoryEvent{At: now, Kind: "need_dropped", Message: id})
	return nil
}

// factoryApplyRank moves one item in the queue. The named neighbour must exist
// and must not be closed, and naming both a Before and an After is refused:
// a placement sits beside one of them. Neither name puts the item at the bottom
// of its own priority tier, as approval does.
//
// The queue is read in tier order, so the neighbour names the tier the item
// joins: a move beside an item of another tier adopts that tier, unless the
// item is held up by something that needs it (factoryInheritedFloor), and a
// move within a tier leaves its own priority alone. The rank is computed
// between the neighbours of the target tier only, because rank strings are
// independent across tiers.
//
// A closed item is refused, because it is not in the queue any more. An item
// with no rank cannot be the neighbour something is placed after — every rank
// sorts before it — so that placement is refused rather than silently put
// somewhere else.
func factoryApplyRank(i *FactoryItem, c FactoryCommand, items factoryItems, p *factoryPrincipal, now time.Time) error {
	q := c.Queue
	if q == nil {
		return fmt.Errorf("%w: queue payload required", errFactoryInput)
	}
	before, after := strings.TrimSpace(q.Before), strings.TrimSpace(q.After)
	if before != "" && after != "" {
		return fmt.Errorf("%w: name the neighbour the item goes before or after, not both", errFactoryInput)
	}
	if i.State == "closed" {
		return fmt.Errorf("%w: item %s is closed and is not in the queue", ErrFactoryConflict, i.ID)
	}
	if i.State == "discarded" {
		return fmt.Errorf("%w: item %s was discarded and is not in the queue", ErrFactoryConflict, i.ID)
	}
	all := factoryItemsOf(items)
	eff := factoryEffectivePriorities(all)
	ownTier := factoryPriorityTier(i.Priority)
	neighbour := before
	if neighbour == "" {
		neighbour = after
	}
	if neighbour == "" {
		// Neither name puts the item at the bottom of its own effective tier,
		// never at the bottom of the journal: a move must never demote an
		// urgent or a normal item to low on its way past.
		tier := eff[i.ID].tier()
		i.Rank = factoryRankBetweenUnique(factoryLastRankInTier(all, eff, tier), "", all)
		return nil
	}
	if neighbour == i.ID {
		return fmt.Errorf("%w: an item cannot be ranked beside itself", errFactoryInput)
	}
	// The queue's order leaves discarded items out, so a discarded neighbour is
	// named by the state it reached rather than being reported as an unknown id.
	if other, found := factoryItemByID(items, neighbour); found && other.State == "discarded" {
		return fmt.Errorf("%w: item %s was discarded and is not in the queue", ErrFactoryConflict, neighbour)
	}
	order := factoryQueueOrder(items, i.ID)
	pos := -1
	for n := range order {
		if order[n].ID == neighbour {
			pos = n
			break
		}
	}
	if pos < 0 {
		return fmt.Errorf("%w: item %s is not in this queue", ErrFactoryConflict, neighbour)
	}
	if order[pos].State == "closed" {
		return fmt.Errorf("%w: item %s is closed and is not in the queue", ErrFactoryConflict, neighbour)
	}
	targetTier := eff[order[pos].ID].tier()
	if targetTier != ownTier {
		// A cross-tier move adopts the neighbour's tier, unless a live dependent
		// is holding the item up: an inherited floor is not something a drag
		// overrides, because the drag would store a tier the scheduler immediately
		// overrides again — a silent no-op read as a successful move.
		if floorTier, donor, ok := factoryInheritedFloor(all, i.ID); ok && factoryPriorityWeight(floorTier) < factoryPriorityWeight(targetTier) {
			return fmt.Errorf("%w: %s", ErrFactoryConflict, factoryPriorityBelowFloorReason(*i, floorTier, donor))
		}
	}

	// The neighbours the rank is computed between are read from the target tier
	// only: a rank from an adjacent tier is an independent string and would
	// place the item somewhere it is not.
	inTier := func(n int) bool {
		return n >= 0 && n < len(order) && factoryPriorityTier(eff[order[n].ID].Effective) == targetTier
	}
	lo, hi := "", ""
	if before != "" {
		hi = order[pos].Rank
		for n := pos - 1; n >= 0; n-- {
			if !inTier(n) {
				continue
			}
			if r := order[n].Rank; r != "" && (hi == "" || r < hi) {
				lo = r
				break
			}
		}
		if hi == "" {
			// An unranked neighbour has nothing to sit before, so the nearest
			// ranked item of its tier below it is the bound instead — which is
			// what the open high end means.
			for n := pos + 1; n < len(order); n++ {
				if inTier(n) {
					if r := order[n].Rank; r != "" {
						hi = r
						break
					}
				}
			}
		}
	} else {
		lo = order[pos].Rank
		if lo == "" {
			return fmt.Errorf("%w: item %s has no rank yet, so nothing can be ranked after it", ErrFactoryConflict, neighbour)
		}
		for n := pos + 1; n < len(order); n++ {
			if !inTier(n) {
				continue
			}
			if r := order[n].Rank; r != "" && r > lo {
				hi = r
				break
			}
		}
	}
	// A hand-edited journal can hold two items of one tier with the same rank,
	// so the bounds are widened outward until lo sorts before hi: a rank is only
	// ever asked for between two that do.
	if lo != "" && hi != "" && lo >= hi {
		if before != "" {
			lo = ""
			for n := pos - 1; n >= 0; n-- {
				if !inTier(n) {
					continue
				}
				if r := order[n].Rank; r != "" && r < hi {
					lo = r
					break
				}
			}
		} else {
			hi = ""
			for n := pos + 1; n < len(order); n++ {
				if !inTier(n) {
					continue
				}
				if r := order[n].Rank; r != "" && r > lo {
					hi = r
					break
				}
			}
		}
	}
	i.Rank = factoryRankBetweenUnique(lo, hi, all)
	if targetTier == ownTier {
		return nil
	}
	stored, _, err := factoryNormalizePriority(targetTier)
	if err != nil {
		return err
	}
	i.Priority = stored
	if i.State == "draft" {
		// The draft and the item are one tier reported twice.
		i.Draft.Priority = stored
	}
	i.History = append(i.History, p.event("priority_changed", ownTier+" -> "+targetTier, "", now))
	return nil
}
