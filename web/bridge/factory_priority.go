package bridge

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// Queue priority (factory queue priority design D1–D2).
//
// The queue's rank orders items within a tier; priority decides which tier a
// lane is given to. An item's own priority is stored on it, sparsely: "" means
// normal, so an item written before priorities existed replays byte-for-byte
// unchanged and one reset to normal returns to that same canonical shape.
//
// The priority the scheduler actually uses is derived, never stored. When an
// urgent item needs a normal one, the normal one is raised to urgent for as
// long as the urgent item still wants it — so nobody has to remember to raise a
// dependency, and to lower it again afterwards. The derivation runs over the
// whole journal on every read and every scheduler pass, so the queue view, the
// statuses and the lane gate can never disagree about it.

// factoryPriorityTiers are the priorities in scheduling order, smallest first.
// The vocabulary is closed: a stored or requested value outside it is refused,
// never coerced to a neighbour.
var factoryPriorityTiers = []string{
	contract.FactoryPriorityUrgent,
	contract.FactoryPriorityHigh,
	contract.FactoryPriorityNormal,
	contract.FactoryPriorityLow,
}

// factoryNormalizePriority answers the value an item stores and the canonical
// tier it means. An empty priority and "normal" both mean normal, and both
// store as "": the field is omitted, so an item authored at normal keeps the
// bytes an item written before priorities existed has.
func factoryNormalizePriority(raw string) (stored, canonical string, err error) {
	switch value := strings.TrimSpace(raw); value {
	case "", contract.FactoryPriorityNormal:
		return "", contract.FactoryPriorityNormal, nil
	case contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh, contract.FactoryPriorityLow:
		return value, value, nil
	default:
		return "", "", fmt.Errorf("%q is not a priority: name urgent, high, normal or low", value)
	}
}

// factoryPriorityTier answers the canonical tier a stored priority means. A
// value outside the vocabulary reads as normal rather than as a tier of its
// own: the journal refuses one on load (validateFactoryItem), so this only ever
// answers for a record written by a newer bridge.
func factoryPriorityTier(stored string) string {
	_, canonical, err := factoryNormalizePriority(stored)
	if err != nil {
		return contract.FactoryPriorityNormal
	}
	return canonical
}

// factoryPriorityWeight is a tier's scheduling weight: urgent(0) first, then
// high(1), normal(2) and low(3). A lower weight takes the lane.
func factoryPriorityWeight(p string) int {
	switch factoryPriorityTier(p) {
	case contract.FactoryPriorityUrgent:
		return 0
	case contract.FactoryPriorityHigh:
		return 1
	case contract.FactoryPriorityLow:
		return 3
	default:
		return 2
	}
}

// factoryPriorityTierOfWeight answers the canonical tier a weight names. It is
// the inverse of factoryPriorityWeight for the four real weights, and normal
// for anything else, so a caller never renders an empty tier.
func factoryPriorityTierOfWeight(w int) string {
	if w < 0 || w >= len(factoryPriorityTiers) {
		return contract.FactoryPriorityNormal
	}
	return factoryPriorityTiers[w]
}

// factoryEffectivePriority is one item's own tier, the tier the scheduler uses,
// and — when something raised it — the root donor that raised it.
//
// Own and Effective are canonical tiers. InheritedFrom is empty when nothing
// raised the item, including when a dependent shares its tier: an item that is
// urgent on its own merits is not "inherited" urgent.
type factoryEffectivePriority struct {
	Own           string
	Effective     string
	InheritedFrom string
}

// weight is the effective tier's scheduling weight.
func (p factoryEffectivePriority) weight() int { return factoryPriorityWeight(p.Effective) }

// tier is the effective tier, canonical.
func (p factoryEffectivePriority) tier() string { return factoryPriorityTier(p.Effective) }

// factoryPriorityDonor reports whether an item donates its priority to the
// items it needs: it is owned — not a draft, stopped, closed or discarded — and
// not merged.
//
// A draft does not donate, because an unapproved plan must never escalate an
// approved item before a person approves it. A stopped, closed, discarded or
// merged item does not donate, so its dependencies drop back to their own
// priority the moment it ends.
func factoryPriorityDonor(i FactoryItem) bool {
	return factoryOwnsState(i.State) && !factoryNeedMerged(i)
}

// factoryEffectivePriorities derives every item's effective priority from the
// journal's items in one pass: for an owned item, the better of its own tier
// and the effective tier of every item that needs it, transitively along Needs
// only. NotAlongside is mutual exclusion, not a prerequisite, so it transmits
// nothing.
//
// The walk is guarded against cycles, which a hand-edited journal can hold even
// though factoryCheckEdges refuses to write one: a cycle contributes nothing
// beyond the tiers it already carries, and the derivation terminates.
func factoryEffectivePriorities(items []FactoryItem) map[string]factoryEffectivePriority {
	byID := make(map[string]FactoryItem, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	// dependents[id] names the live owned items that need id: the items whose
	// priority id inherits.
	dependents := make(map[string][]string, len(items))
	for _, item := range items {
		if !factoryPriorityDonor(item) {
			continue
		}
		for _, need := range item.Needs {
			if _, ok := byID[need]; !ok {
				continue
			}
			dependents[need] = append(dependents[need], item.ID)
		}
	}

	weights := make(map[string]int, len(items))
	visiting := make(map[string]bool, len(items))
	var solve func(id string) int
	solve = func(id string) int {
		if w, ok := weights[id]; ok {
			return w
		}
		item, ok := byID[id]
		if !ok {
			return factoryPriorityWeight(contract.FactoryPriorityNormal)
		}
		own := factoryPriorityWeight(item.Priority)
		if !factoryPriorityDonor(item) || visiting[id] {
			// A non-owner keeps its own tier, and a cycle stops here rather than
			// recursing for ever: the tiers already read are what it contributes.
			weights[id] = own
			return own
		}
		visiting[id] = true
		best := own
		for _, dependent := range dependents[id] {
			if w := solve(dependent); w < best {
				best = w
			}
		}
		delete(visiting, id)
		weights[id] = best
		return best
	}
	for _, item := range items {
		solve(item.ID)
	}

	eff := make(map[string]factoryEffectivePriority, len(items))
	for _, item := range items {
		own := factoryPriorityTier(item.Priority)
		entry := factoryEffectivePriority{Own: own, Effective: own}
		if factoryPriorityDonor(item) {
			if w := weights[item.ID]; w < factoryPriorityWeight(own) {
				entry.Effective = factoryPriorityTierOfWeight(w)
				entry.InheritedFrom = factoryPriorityRootDonor(byID, item.ID, entry.Effective)
			}
		}
		eff[item.ID] = entry
	}
	return eff
}

// factoryPriorityRootDonor names the item whose own priority raised id to tier:
// a live owned item that needs id, directly or through a chain of needs, and
// whose own tier is that tier. It is the root of the chain and not its middle —
// C urgent needs B normal needs A normal reports C for both B and A — so a
// person is pointed at the item they can act on.
//
// Ties are broken by queue order (factoryRankLess), so two urgent dependents
// always report the same one and a read is stable between passes.
func factoryPriorityRootDonor(byID map[string]FactoryItem, id, tier string) string {
	best, found := FactoryItem{}, false
	for _, donor := range byID {
		if donor.ID == id || !factoryPriorityDonor(donor) {
			continue
		}
		if factoryPriorityTier(donor.Priority) != tier {
			continue
		}
		if !factoryPriorityReaches(byID, donor.ID, id) {
			continue
		}
		if !found || factoryRankLess(donor, best) {
			best, found = donor, true
		}
	}
	if !found {
		return ""
	}
	return best.ID
}

// factoryPriorityReaches reports whether from needs target, directly or through
// a chain of needs. The walk is guarded, so a cycle in a hand-edited journal
// terminates; an id the journal does not hold ends its branch.
func factoryPriorityReaches(byID map[string]FactoryItem, from, target string) bool {
	if from == target {
		return true
	}
	seen := make(map[string]bool, len(byID))
	var walk func(id string) bool
	walk = func(id string) bool {
		if id == target {
			return true
		}
		if seen[id] {
			return false
		}
		seen[id] = true
		item, ok := byID[id]
		if !ok {
			return false
		}
		for _, need := range item.Needs {
			if walk(need) {
				return true
			}
		}
		return false
	}
	return walk(from)
}

// factoryInheritedFloor answers the best priority an item inherits from the
// live owned items that need it, and the root donor that gives it. ok is false
// when nothing live needs it, which is an item with no floor to be dragged
// below.
//
// It is the floor a cross-tier move is refused by: an urgent dependent raises
// its normal dependency to urgent, so dragging that dependency into low would
// store a tier the scheduler immediately overrides — a silent no-op the person
// would read as a successful drag.
func factoryInheritedFloor(items []FactoryItem, selfID string) (string, FactoryItem, bool) {
	byID := make(map[string]FactoryItem, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	if _, ok := byID[selfID]; !ok {
		return "", FactoryItem{}, false
	}
	eff := factoryEffectivePriorities(items)
	bestWeight, bestTier := -1, ""
	for _, dependent := range items {
		if dependent.ID == selfID || !factoryPriorityDonor(dependent) {
			continue
		}
		if !factoryPriorityReaches(byID, dependent.ID, selfID) {
			continue
		}
		if w := factoryPriorityWeight(eff[dependent.ID].Effective); bestWeight < 0 || w < bestWeight {
			bestWeight, bestTier = w, factoryPriorityTierOfWeight(w)
		}
	}
	if bestWeight < 0 {
		return "", FactoryItem{}, false
	}
	donorID := factoryPriorityRootDonor(byID, selfID, bestTier)
	donor, ok := byID[donorID]
	if !ok {
		// A floor raised through a chain whose root the tie-break could not
		// name is still a floor; the dependent that raised it stands in.
		for _, dependent := range items {
			if dependent.ID == selfID || !factoryPriorityDonor(dependent) {
				continue
			}
			if factoryPriorityWeight(eff[dependent.ID].Effective) == bestWeight && factoryPriorityReaches(byID, dependent.ID, selfID) {
				return bestTier, dependent, true
			}
		}
		return "", FactoryItem{}, false
	}
	return bestTier, donor, true
}

// factoryPriorityBelowFloorReason says, in words meant for a person, why an item
// cannot be moved into tier: the item that needs it is holding it up, and the
// two ways to let it down.
func factoryPriorityBelowFloorReason(i FactoryItem, tier string, donor FactoryItem) string {
	name := donor.ID
	if title := strings.TrimSpace(donor.Title); title != "" {
		name = fmt.Sprintf("%s (%s)", donor.ID, title)
	}
	return fmt.Sprintf("item %s inherits %s priority from %s; lower %s's priority or drop its need first", i.ID, tier, name, donor.ID)
}

// factoryPriorityReasonLimit is the longest reason a priority move may carry. A
// reason is a note to the next person, not a document.
const factoryPriorityReasonLimit = 500

// factoryPriorityReason checks a priority move's reason and answers the text to
// store. A reason is optional, and one longer than the limit is refused as input
// rather than clipped: it is the caller's note, and silently shortening it would
// say something the caller did not.
func factoryPriorityReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > factoryPriorityReasonLimit {
		return "", fmt.Errorf("%w: a priority reason is at most %d characters", errFactoryInput, factoryPriorityReasonLimit)
	}
	return reason, nil
}

// factoryPriorityStateRefusal answers why an item cannot be given a new priority
// at all, or nil when it can.
//
// The ending states are refused because a priority is a queue-scheduling
// decision: an item that is stopping, stopped, closed or discarded holds no
// place in the queue for the decision to be about. Everything else — a draft, a
// queued item, a running one, one waiting on the person — takes a new tier.
func factoryPriorityStateRefusal(i FactoryItem) error {
	switch i.State {
	case "stopping", "stopped", "closed", "discarded":
		return fmt.Errorf("%w: item %s is %s, and a priority is a queue decision it no longer takes", ErrFactoryConflict, i.ID, i.State)
	}
	return nil
}

// factoryPriorityItemError is a refusal about one item of a priority request:
// the item in the request the refusal is about. It carries that id beside the
// reason, so a transport can name the item in its conflict body and a client
// can say which one to drop or read again, rather than searching the reason's
// prose.
type factoryPriorityItemError struct {
	itemID string
	err    error
}

func (e *factoryPriorityItemError) Error() string { return e.err.Error() }

func (e *factoryPriorityItemError) Unwrap() error { return e.err }

// SetPriorityBatch moves every item one request names into one tier, or none of
// them (design D5).
//
// The usual case is a whole submission: a person marks a five-plan programme
// high or low in one call, and the plans keep the order they were submitted in.
// The whole set is therefore checked under this store's lock before the first
// append — an item that is not here, has moved on, or is in an ending state
// refuses the whole request and writes nothing — and the items are then applied
// in the queue's own order, so each one is ranked after the previous member of
// the same request rather than after whatever the tier happened to end at.
//
// The call's request id is the replay identity of the whole request, hashed as
// sent, the way a discard's is. Each item's record carries a request id derived
// from the call's, so a repeat after a partial write finishes the rest instead
// of moving anything twice.
func (s *FactoryStore) SetPriorityBatch(req FactorySetPriorityRequest, p *factoryPrincipal, now time.Time) ([]FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return nil, ErrFactoryUnavailable
	}
	if strings.TrimSpace(req.RequestID) == "" {
		return nil, fmt.Errorf("%w: requestId required", errFactoryInput)
	}
	if len(req.Items) == 0 {
		return nil, fmt.Errorf("%w: a priority request names no items", errFactoryInput)
	}
	if len(req.Items) > factorySubmissionMaxPlans {
		return nil, fmt.Errorf("%w: a priority request names %d items, and at most %d may move in one request", ErrFactoryConflict, len(req.Items), factorySubmissionMaxPlans)
	}
	target, _, err := factoryNormalizePriority(req.Priority)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", errFactoryInput, err.Error())
	}
	reason, err := factoryPriorityReason(req.Reason)
	if err != nil {
		return nil, err
	}
	named := make(map[string]bool, len(req.Items))
	for _, entry := range req.Items {
		if strings.TrimSpace(entry.ID) == "" {
			return nil, fmt.Errorf("%w: a priority request names an item with no id", errFactoryInput)
		}
		if entry.ExpectedVersion == 0 {
			return nil, fmt.Errorf("%w: item %s names no expected version", errFactoryInput, entry.ID)
		}
		if named[entry.ID] {
			return nil, fmt.Errorf("%w: item %s is named twice in one priority request", ErrFactoryConflict, entry.ID)
		}
		named[entry.ID] = true
	}

	// The whole request, hashed as sent, is what a repeat is recognised by: the
	// tier, the reason and every expected version are part of it, so a call that
	// differs in any of them is a different call rather than a repeat.
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	canonical, err := factoryCanonical(raw)
	if err != nil {
		return nil, err
	}
	hash := factoryDigest(append([]byte("priority:"), canonical...))
	prefix := req.RequestID + ":"
	for request, payload := range s.requests {
		if !strings.HasPrefix(request, prefix) {
			continue
		}
		if payload.CommandHash != hash {
			return nil, fmt.Errorf("%w: the request id was already used for a different priority request", ErrFactoryConflict)
		}
		break
	}

	// The snapshot every rank in this request is computed against. It is updated
	// as each member is prepared, so the next member of the same request lands
	// after the one before it and the group keeps its order.
	working := make([]FactoryItem, 0, len(s.items))
	for _, stored := range s.items {
		working = append(working, factoryCopy(stored))
	}

	// The queue's own order, so a group that is all moving keeps the order it
	// reads in now. Only the request's members are ordered, and they are read
	// from the snapshot so the derivation sees the same journal the ranks will.
	positions := make(map[string]int, len(working))
	for at, item := range working {
		positions[item.ID] = at
	}
	eff := factoryEffectivePriorities(working)
	order := make([]int, 0, len(req.Items))
	for at := range req.Items {
		order = append(order, at)
	}
	sort.SliceStable(order, func(x, y int) bool {
		a, b := req.Items[order[x]], req.Items[order[y]]
		return factoryQueueBefore(working[positions[a.ID]], working[positions[b.ID]], eff)
	})

	out := make([]FactoryItem, len(req.Items))
	type priorityAppend struct {
		at      int
		request string
		item    FactoryItem
	}
	appends := make([]priorityAppend, 0, len(req.Items))
	for _, at := range order {
		entry := req.Items[at]
		request := prefix + entry.ID
		if written, ok, replayErr := s.replayRequest(request, entry.ID, hash); ok {
			if replayErr != nil {
				return nil, replayErr
			}
			// A repeat of this call: this item already moved, and the item that
			// request answers is the result. Compaction may have removed the
			// request's record, so it is the item at its current version.
			out[at] = written
			continue
		}
		old, ok := s.items[entry.ID]
		if !ok {
			return nil, &factoryPriorityItemError{itemID: entry.ID, err: fmt.Errorf("%w: item %s", ErrFactoryNotFound, entry.ID)}
		}
		if old.Version != entry.ExpectedVersion {
			return nil, &factoryPriorityItemError{
				itemID: entry.ID,
				err:    &factoryStaleError{current: old.Version, expected: entry.ExpectedVersion},
			}
		}
		next := factoryCopy(old)
		snapshot := func() []FactoryItem { return working }
		if err := factoryApplySetPriority(&next, FactoryCommand{RequestID: request, Kind: "set_priority", Reason: reason, Queue: &FactoryQueueCommand{Priority: target}}, p, snapshot, now); err != nil {
			return nil, &factoryPriorityItemError{itemID: entry.ID, err: err}
		}
		next.Version++
		next.UpdatedAt = now.UTC()
		factoryBoundCheckLogs(&next)
		if err := validateFactoryItem(next); err != nil {
			return nil, err
		}
		out[at] = next
		appends = append(appends, priorityAppend{at: at, request: request, item: next})
		if pos, ok := positions[next.ID]; ok {
			working[pos] = next
		}
	}

	// Every item was checked, so the writes go in the queue's order. An append
	// that fails part way leaves the items before it moved, and a repeat of the
	// call finishes the rest.
	for _, next := range appends {
		stored, err := s.append(next.request, hash, next.item)
		if err != nil {
			return nil, err
		}
		out[next.at] = stored
	}
	return out, nil
}

// factoryApplySetPriority gives one item a new priority tier (design D5).
//
// An item whose own tier changes moves to the bottom of its new tier, because a
// rank string from another tier would otherwise place it by accident wherever it
// happened to sort — the tiers are ordered independently. An item already at the
// requested tier keeps its rank, so setting a whole submission to a tier it
// partly holds preserves the order of the members that were already there.
//
// A draft has no rank until it is approved, so it records the tier and nothing
// else: approval places it at the bottom of its own tier.
//
// The move always succeeds when the item has a higher inherited floor — an
// urgent dependent does not make its own priority immutable. The stored tier is
// what the person asked for, and the read side reports both the own and the
// effective tier so the elevation stays visible.
func factoryApplySetPriority(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, items factoryItems, now time.Time) error {
	q := c.Queue
	if q == nil {
		return fmt.Errorf("%w: queue payload required", errFactoryInput)
	}
	target, canonical, err := factoryNormalizePriority(q.Priority)
	if err != nil {
		return fmt.Errorf("%w: %s", errFactoryInput, err.Error())
	}
	reason, err := factoryPriorityReason(c.Reason)
	if err != nil {
		return err
	}
	if err := factoryPriorityStateRefusal(*i); err != nil {
		return err
	}
	own := factoryPriorityTier(i.Priority)
	i.Priority = target
	if i.State == "draft" {
		// The drafted tier and the item's are one value reported twice.
		i.Draft.Priority = target
	}
	if own == canonical {
		// Idempotent: the item's own tier did not move, so the position a person
		// gave it inside that tier is not the caller's to reset.
		return nil
	}
	message := own + " -> " + canonical
	if reason != "" {
		message += ": " + reason
	}
	i.History = append(i.History, p.event("priority_changed", message, "", now))
	if i.State == "draft" && i.Rank == "" {
		// Nothing has placed the draft in the queue yet; approval will.
		return nil
	}
	all := factoryItemsOf(items)
	eff := factoryEffectivePriorities(all)
	i.Rank = factoryRankBetweenUnique(factoryLastRankInTier(all, eff, canonical), "", all)
	return nil
}
