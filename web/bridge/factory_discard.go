package bridge

import (
	"fmt"
	"strings"
	"time"
)

// Discarding a draft ends work that never ran.
//
// A draft that turned out to be wrong — a plan split badly, a specification
// replaced by placeholder text — should be thrown away and made again, not kept
// for ever as a draft nobody will approve and not overwritten in place as if it
// had always said the new thing. The discard is one more journalled command
// that moves an item from `draft` to the terminal state `discarded`.
//
// It is deliberately not `closed`. `closed` means "its pull request closed or
// merged": the completion and readiness code reads it that way, the queue
// treats a closed need as failed, and the Floor files closed items under Merged
// today. A discarded draft has no pull request and never ran, so folding it
// into `closed` would make every one of those readers ask a second question.

// factoryDiscardReasonLimit is the longest reason a discard may carry. A reason
// is a note to the next person, not a document: the plan and the spec the draft
// held are already journalled beside it.
const factoryDiscardReasonLimit = 500

// factoryDiscardBlockers answers the live items that name one of the ids being
// discarded in their needs or not-alongside edges, and are not themselves in
// the set.
//
// The rule exists because the queue treats a missing or failed need as a
// failure: an item left pointing at a discarded draft would stop with a
// confusing reason the moment it was approved. Naming every dependent is what
// lets a caller discard the whole set in one request instead of guessing which
// edges to drop first (spec 1 D2).
//
// A live item is one that is not discarded: a discarded item's own edges are
// history, and they block nothing.
func factoryDiscardBlockers(discarding map[string]bool, items []FactoryItem) []FactoryItem {
	var blockers []FactoryItem
	for _, item := range items {
		if discarding[item.ID] || item.State == "discarded" {
			continue
		}
		if factoryNamesOneOf(item.Needs, discarding) || factoryNamesOneOf(item.NotAlongside, discarding) {
			blockers = append(blockers, item)
		}
	}
	return blockers
}

// factoryNamesOneOf reports whether ids names one of the ids in set.
func factoryNamesOneOf(ids []string, set map[string]bool) bool {
	for _, id := range ids {
		if set[id] {
			return true
		}
	}
	return false
}

// factoryDiscardBlockerText renders the refusal a blocked discard answers. It
// names every dependent up to five, then counts the rest, so a person discarding
// a feature's whole set can see what a single-item request would break.
func factoryDiscardBlockerText(blockers []FactoryItem) string {
	const named = 5
	parts := make([]string, 0, named+1)
	for n, blocker := range blockers {
		if n == named {
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%s) needs this item; discard it in the same request or drop the edge first", blocker.Title, blocker.ID))
	}
	text := strings.Join(parts, "; ")
	if len(blockers) > named {
		text = fmt.Sprintf("%s; and %d more", text, len(blockers)-named)
	}
	return text
}

// factoryDiscardRefusal answers why one item cannot be discarded, or nil when
// it can. Every rule is stated before the first append, so a refusal of any
// item in a set leaves the journal exactly as it was.
func factoryDiscardRefusal(i FactoryItem, discarding map[string]bool, items factoryItems) error {
	if i.State != "draft" {
		return fmt.Errorf("%w: the item is %s, and only a draft can be discarded", ErrFactoryConflict, i.State)
	}
	if len(i.Approvals) > 0 {
		// Today a draft with an approval cannot exist. The rule is stated
		// anyway, so a later "return to draft" cannot open a hole: approved work
		// ends through stop or its pull request, never by being thrown away.
		return fmt.Errorf("%w: the item was approved once, and approved work is stopped, not discarded", ErrFactoryConflict)
	}
	if blockers := factoryDiscardBlockers(discarding, factoryItemsOf(items)); len(blockers) > 0 {
		return fmt.Errorf("%w: %s", ErrFactoryConflict, factoryDiscardBlockerText(blockers))
	}
	return nil
}

// factoryDiscardReason checks a discard's reason and answers the text to store.
// A reason is optional, and one longer than the limit is refused as input
// rather than clipped: it is the caller's note, and silently shortening it
// would say something the caller did not.
func factoryDiscardReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > factoryDiscardReasonLimit {
		return "", fmt.Errorf("%w: a discard reason is at most %d characters", errFactoryInput, factoryDiscardReasonLimit)
	}
	return reason, nil
}

// factoryApplyDiscardState is the mutation every discard path shares: the item
// ends, it leaves the queue, and the reason the caller gave is journalled with
// the caller's attribution.
func factoryApplyDiscardState(i *FactoryItem, reason string, p *factoryPrincipal, now time.Time) {
	i.State = "discarded"
	// A discarded item is not in the queue, so it holds no rank. Clearing it is
	// what stops a rank that was set before the discard from placing it among
	// the items that are.
	i.Rank = ""
	message := reason
	if message == "" {
		message = "draft discarded"
	}
	// The event is journalled whether or not there is a principal: the reason is
	// the person's note, and a Studio command has no attribution to lose.
	i.History = append(i.History, p.event("discarded", message, "", now))
}
