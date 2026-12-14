package bridge

import (
	"fmt"
	"strings"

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
