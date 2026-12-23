package bridge

import (
	"encoding/json"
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

// factoryDiscardStateRefusal answers why one item cannot be discarded at all,
// or nil when it can be: only a draft, and only one that was never approved.
func factoryDiscardStateRefusal(i FactoryItem) error {
	if i.State != "draft" {
		return fmt.Errorf("%w: the item is %s, and only a draft can be discarded", ErrFactoryConflict, i.State)
	}
	if len(i.Approvals) > 0 {
		// Today a draft with an approval cannot exist. The rule is stated
		// anyway, so a later "return to draft" cannot open a hole: approved work
		// ends through stop or its pull request, never by being thrown away.
		return fmt.Errorf("%w: the item was approved once, and approved work is stopped, not discarded", ErrFactoryConflict)
	}
	return nil
}

// factoryDiscardRefusal answers why one item cannot be discarded, or nil when
// it can: its own state, and any live item that names it. It is the single-item
// rule, where the set being discarded holds one id.
func factoryDiscardRefusal(i FactoryItem, items factoryItems) error {
	if err := factoryDiscardStateRefusal(i); err != nil {
		return err
	}
	if blockers := factoryDiscardBlockers(map[string]bool{i.ID: true}, factoryItemsOf(items)); len(blockers) > 0 {
		return fmt.Errorf("%w: %s", ErrFactoryConflict, factoryDiscardBlockerText(blockers))
	}
	return nil
}

// factoryDiscardSetRefusal answers the dependents rule for a whole request, and
// names the request's own member the blocking items point at.
//
// The rule is about the set and not about one member: a live item that needs an
// id in the set blocks the request whichever member is read first, so the item
// named beside the reason must be the one the dependents actually point at — the
// member the caller must drop from the request, or include the dependents in.
func factoryDiscardSetRefusal(discarding map[string]bool, request []FactoryDiscardItem, items factoryItems) (string, error) {
	blockers := factoryDiscardBlockers(discarding, factoryItemsOf(items))
	if len(blockers) == 0 {
		return "", nil
	}
	blocked := ""
	for _, entry := range request {
		named := map[string]bool{entry.ID: true}
		for _, blocker := range blockers {
			if factoryNamesOneOf(blocker.Needs, named) || factoryNamesOneOf(blocker.NotAlongside, named) {
				blocked = entry.ID
				break
			}
		}
		if blocked != "" {
			break
		}
	}
	return blocked, fmt.Errorf("%w: %s", ErrFactoryConflict, factoryDiscardBlockerText(blockers))
}

// factoryDiscardItemError is a refusal about one item of a discard request: the
// item in the request that could not be discarded. It carries that id beside the
// reason, so a transport can name the item in its conflict body and a client can
// say which one to drop or include, rather than searching the reason's prose.
type factoryDiscardItemError struct {
	itemID string
	err    error
}

func (e *factoryDiscardItemError) Error() string { return e.err.Error() }

func (e *factoryDiscardItemError) Unwrap() error { return e.err }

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
	// A discard ends the hold as a forge close does: a terminal item is not
	// held, and dependents do not wait on an owner of a discarded item.
	i.Hold = nil
	message := reason
	if message == "" {
		message = "draft discarded"
	}
	// The event is journalled whether or not there is a principal: the reason is
	// the person's note, and a Studio command has no attribution to lose.
	i.History = append(i.History, p.event("discarded", message, "", now))
}

// Discard ends every draft one request names, or none of them.
//
// The usual case is a whole set of plans that went wrong together, so the whole
// set is checked under this store's lock before the first append: an item that
// is not here, has moved on, is no longer a draft, was ever approved, or is
// still named by a live item outside the set refuses the whole request naming
// the item that blocked it, and nothing is written.
//
// The call's request id is the replay identity of the whole request, hashed as
// sent, the way a submission's request is (factorySubmission.go): a repeat of
// the same call answers the same items, and a different call under one request
// id is refused as a conflict. Each item's record carries a request id derived
// from the call's, so a repeat after a partial write finishes the rest instead
// of discarding anything twice.
//
// Edges between two items of the same request do not block either of them: a
// chain of drafts that need each other goes in one call, which is what lets a
// person throw away a feature's whole plan set.
func (s *FactoryStore) Discard(req FactoryDiscardRequest, p *factoryPrincipal, now time.Time) ([]FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return nil, ErrFactoryUnavailable
	}
	if strings.TrimSpace(req.RequestID) == "" {
		return nil, fmt.Errorf("%w: requestId required", errFactoryInput)
	}
	if len(req.Items) == 0 {
		// A malformed request, like a missing request id: the shape is wrong,
		// not the journal's state.
		return nil, fmt.Errorf("%w: a discard names no items", errFactoryInput)
	}
	if len(req.Items) > factorySubmissionMaxPlans {
		return nil, fmt.Errorf("%w: a discard names %d items, and at most %d may be discarded in one request", ErrFactoryConflict, len(req.Items), factorySubmissionMaxPlans)
	}
	reason, err := factoryDiscardReason(req.Reason)
	if err != nil {
		return nil, err
	}
	// The set the call ends, by id: an item named twice is one item, and the
	// duplicate is refused rather than silently written twice.
	discarding := make(map[string]bool, len(req.Items))
	for _, entry := range req.Items {
		if strings.TrimSpace(entry.ID) == "" {
			return nil, fmt.Errorf("%w: a discard names an item with no id", errFactoryInput)
		}
		if entry.ExpectedVersion == 0 {
			return nil, fmt.Errorf("%w: item %s names no expected version", errFactoryInput, entry.ID)
		}
		if discarding[entry.ID] {
			return nil, fmt.Errorf("%w: item %s is named twice in one discard", ErrFactoryConflict, entry.ID)
		}
		discarding[entry.ID] = true
	}

	// The whole request, hashed as sent, is what a repeat is recognised by: the
	// reason and every expected version are part of it, so a call that differs
	// in any of them is a different call rather than a repeat.
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	canonical, err := factoryCanonical(raw)
	if err != nil {
		return nil, err
	}
	hash := factoryDigest(append([]byte("discard:"), canonical...))
	// A record this request id already wrote tells a repeat from a different
	// call under one id, before any item is read.
	prefix := req.RequestID + ":"
	for request, payload := range s.requests {
		if !strings.HasPrefix(request, prefix) {
			continue
		}
		if payload.CommandHash != hash {
			return nil, fmt.Errorf("%w: the request id was already used for a different discard", ErrFactoryConflict)
		}
		break
	}

	// Every item the journal holds, so a refusal names the live dependents of
	// the set rather than only the ones read so far.
	all := make([]FactoryItem, 0, len(s.items))
	for _, stored := range s.items {
		all = append(all, factoryCopy(stored))
	}
	itemsFunc := func() []FactoryItem { return all }

	// The dependents rule is about the set, not about one member: checked once,
	// before any item is read, it refuses the whole request and names the member
	// the live dependents point at. Edges inside the set block nothing, which is
	// what lets a chain of drafts go in one call.
	if blocked, err := factoryDiscardSetRefusal(discarding, req.Items, itemsFunc); err != nil {
		return nil, &factoryDiscardItemError{itemID: blocked, err: err}
	}

	// The call's answer, in the call's order, and the appends this call will
	// write once every item has been checked.
	out := make([]FactoryItem, len(req.Items))
	type discardAppend struct {
		at      int
		request string
		item    FactoryItem
	}
	var appends []discardAppend
	for at, entry := range req.Items {
		request := prefix + entry.ID
		if written, ok, replayErr := s.replayRequest(request, entry.ID, hash); ok {
			if replayErr != nil {
				return nil, replayErr
			}
			// A repeat of this call: this item was already discarded, and the
			// item that request answers is the result. Compaction may have
			// removed the request's record, so that is the item at its current
			// version, not necessarily the one the request produced.
			out[at] = written
			continue
		}
		old, ok := s.items[entry.ID]
		if !ok {
			return nil, fmt.Errorf("%w: item %s", ErrFactoryNotFound, entry.ID)
		}
		if old.Version != entry.ExpectedVersion {
			// The stale refusal names the item that moved on, so a transport can
			// report which one of several the client must read again instead of
			// leaving it in the request's prose (spec 1 §4.1).
			return nil, &factoryDiscardItemError{
				itemID: entry.ID,
				err:    &factoryStaleError{current: old.Version, expected: entry.ExpectedVersion},
			}
		}
		next := factoryCopy(old)
		if err := factoryDiscardStateRefusal(next); err != nil {
			// The refusal names the item in the request that could not go, so a
			// transport can say which one the caller must drop or include.
			return nil, &factoryDiscardItemError{itemID: entry.ID, err: err}
		}
		if err := factoryHoldAdmits(next, FactoryCommand{Kind: "discard"}, p, now); err != nil {
			// A held draft is changed by its owner alone (D6), and this route
			// reaches the store without the controller's command path.
			return nil, &factoryDiscardItemError{itemID: entry.ID, err: err}
		}
		factoryApplyDiscardState(&next, reason, p, now)
		next.Version++
		next.UpdatedAt = now.UTC()
		factoryBoundCheckLogs(&next)
		if err := validateFactoryItem(next); err != nil {
			return nil, err
		}
		out[at] = next
		appends = append(appends, discardAppend{at: at, request: request, item: next})
	}

	// Every item was checked, so the writes go in the request's order. An append
	// that fails part way leaves the items before it discarded, and a repeat of
	// the call finishes the rest.
	for _, next := range appends {
		stored, err := s.append(next.request, hash, next.item)
		if err != nil {
			return nil, err
		}
		out[next.at] = stored
	}
	return out, nil
}
