package bridge

import (
	"fmt"
	"sort"
	"strings"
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

// factoryItemsOf answers the items an update handed a mutation, or none.
func factoryItemsOf(items factoryItems) []FactoryItem {
	if items == nil {
		return nil
	}
	return items()
}

// factoryQueueOrder is every other item, in the order the queue is read in.
func factoryQueueOrder(items factoryItems, self string) []FactoryItem {
	all := factoryItemsOf(items)
	order := make([]FactoryItem, 0, len(all))
	for _, item := range all {
		if item.ID == self {
			continue
		}
		order = append(order, item)
	}
	sort.SliceStable(order, func(a, b int) bool { return factoryRankLess(order[a], order[b]) })
	return order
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

// factoryApplyRank moves one item in the queue. The named neighbour must exist
// and must not be closed, and naming both a Before and an After is refused:
// a placement sits beside one of them. Neither name puts the item at the bottom
// of the queue, as approval does.
//
// A closed item is refused, because it is not in the queue any more. An item
// with no rank cannot be the neighbour something is placed after — every rank
// sorts before it — so that placement is refused rather than silently put
// somewhere else.
func factoryApplyRank(i *FactoryItem, c FactoryCommand, items factoryItems) error {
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
	neighbour := before
	if neighbour == "" {
		neighbour = after
	}
	if neighbour == "" {
		i.Rank = factoryRankBetween(factoryLastRank(items), "")
		return nil
	}
	if neighbour == i.ID {
		return fmt.Errorf("%w: an item cannot be ranked beside itself", errFactoryInput)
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
	if before != "" {
		i.Rank = factoryRankBetween(factoryRankedBefore(order, pos), order[pos].Rank)
		return nil
	}
	if order[pos].Rank == "" {
		return fmt.Errorf("%w: item %s has no rank yet, so nothing can be ranked after it", ErrFactoryConflict, neighbour)
	}
	i.Rank = factoryRankBetween(order[pos].Rank, factoryRankedAfter(order, pos))
	return nil
}
