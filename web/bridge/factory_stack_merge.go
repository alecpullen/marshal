package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The stack merge types are contract types; the bridge aliases them here so its
// code reads them the way it reads every other journal type.
type (
	FactoryStackMerge        = contract.FactoryStackMerge
	FactoryStackMergeItem    = contract.FactoryStackMergeItem
	FactoryStackMergeState   = contract.FactoryStackMergeState
	FactoryStackPreview      = contract.FactoryStackPreview
	FactoryStackPreviewRow   = contract.FactoryStackPreviewRow
	FactoryStackMergeRequest = contract.FactoryStackMergeRequest
	FactoryStackMergeEntry   = contract.FactoryStackMergeEntry
	FactoryStackMergeAnswer  = contract.FactoryStackMergeAnswer
)

const (
	FactoryStackMergeWaiting = contract.FactoryStackMergeWaiting
	FactoryStackMergeMerging = contract.FactoryStackMergeMerging
	FactoryStackMergeMerged  = contract.FactoryStackMergeMerged
	FactoryStackMergeStopped = contract.FactoryStackMergeStopped
)

// The journal's records for a stack merge.
const (
	factoryEventStackApproved = "stack_merge_approved"
	factoryEventStackGoesOn   = "stack_merge_goes_on" // merged on its rebased head, no new press
	factoryEventStackStopped  = "stack_merge_stopped"
)

// factoryStackItemPR is the item's own delivery pull request: the newest pull
// request it stands behind, or zero when it has none.
func factoryStackItemPR(i FactoryItem) FactoryPR {
	if len(i.PRs) == 0 {
		return FactoryPR{}
	}
	return i.PRs[len(i.PRs)-1]
}

// factoryStackUnmergedNeedIDs names the item's needs that have not merged, in
// the order the item lists them. The queue's edges are the record; an item
// journalled before edges existed falls back to the needs its stack was made
// from.
func factoryStackUnmergedNeedIDs(view factoryItemView, i FactoryItem) []string {
	var out []string
	if len(i.Needs) > 0 {
		for _, id := range i.Needs {
			need, ok := factoryEdgeTarget(view, id)
			if !ok {
				continue
			}
			if factoryNeedMerged(need) {
				continue
			}
			out = append(out, id)
		}
		return out
	}
	if i.Stack != nil {
		for _, n := range i.Stack.Needs {
			if n.Merged {
				continue
			}
			out = append(out, n.ItemID)
		}
	}
	return out
}

// factoryStackMergeOpen reports whether the approval held by an item is one
// that has not settled: waiting or merging.
func factoryStackMergeOpen(m *FactoryStackMerge) bool {
	return m != nil && (m.State == FactoryStackMergeWaiting || m.State == FactoryStackMergeMerging)
}

// factoryStackRowChecks answers the checks state of the item's newest round in
// the preview's vocabulary: passed, pending, failed or none.
func factoryStackRowChecks(i FactoryItem) string {
	if len(i.Rounds) == 0 {
		return "none"
	}
	r := i.Rounds[len(i.Rounds)-1]
	if r.CI == nil || r.HeadSHA == "" || r.CI.HeadSHA != r.HeadSHA {
		return "none"
	}
	switch factoryRoundCIState(i, r) {
	case "passed":
		return "passed"
	case "failed":
		return "failed"
	default:
		return "pending"
	}
}

// factoryStackRowFindings counts the open findings the item's newest review
// left: an accepted round's findings are answered and not counted.
func factoryStackRowFindings(i FactoryItem) int {
	if len(i.Rounds) == 0 {
		return 0
	}
	r := i.Rounds[len(i.Rounds)-1]
	if r.Review == nil {
		return 0
	}
	if r.Acceptance != nil && r.Acceptance.HeadSHA == r.HeadSHA {
		return 0
	}
	return len(r.Review.Findings)
}

// factoryStackRowBlocked answers why the item cannot be part of the press, in
// one short sentence, or "" when it can. first is the first row of the preview:
// every row has to be of the same project as it.
func factoryStackRowBlocked(i, first FactoryItem) string {
	if i.State != "ready" {
		return "It is " + i.State + ", not ready."
	}
	if factoryHeld(i) {
		return "It is held."
	}
	if i.Decision != nil {
		return "It has a question waiting for a person."
	}
	completion := factoryCompletionOf(i)
	if completion.Batch != nil && completion.Batch.State == "active" {
		return "It already has an active merge."
	}
	if factoryStackMergeOpen(completion.Stack) {
		return "It is already part of a stack merge."
	}
	if factoryStackRowChecks(i) == "failed" {
		return "Its checks failed."
	}
	if reason := factoryStackOwnPRBlock(i); reason != "" {
		return reason
	}
	if i.ProjectRoot != first.ProjectRoot || i.RepoID != first.RepoID {
		return "It is in another project."
	}
	return ""
}

// factoryStackOwnPRBlock answers why the item cannot be merged as its own pull
// request: it has none, or it links one that is not its own.
func factoryStackOwnPRBlock(i FactoryItem) string {
	own := factoryStackItemPR(i)
	if own.Number <= 0 {
		return "It has no pull request to merge."
	}
	for _, link := range factoryCompletionOf(i).Links {
		if link.PR.Number != own.Number || factoryForgeID(link.PR) != factoryForgeID(own) {
			return "It links a pull request that is not its own."
		}
	}
	return ""
}

// factoryStackOrderRows orders rows so each stands after its unmerged needs,
// and by queue rank where that leaves a choice.
func factoryStackOrderRows(rows []FactoryItem, view factoryItemView) []FactoryItem {
	byID := make(map[string]FactoryItem, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	remaining := make(map[string]bool, len(rows))
	for _, r := range rows {
		remaining[r.ID] = true
	}
	out := make([]FactoryItem, 0, len(rows))
	for len(remaining) > 0 {
		// Pick the available item that comes first in the queue.
		var pick *FactoryItem
		for id := range remaining {
			r := byID[id]
			ready := true
			for _, needID := range factoryStackUnmergedNeedIDs(view, r) {
				if remaining[needID] {
					ready = false
					break
				}
			}
			if !ready {
				continue
			}
			if pick == nil || factoryRankLess(r, *pick) {
				c := r
				pick = &c
			}
		}
		if pick == nil {
			// A cycle among the rows: keep the queue's own order for the rest.
			rest := make([]FactoryItem, 0, len(remaining))
			for id := range remaining {
				rest = append(rest, byID[id])
			}
			sort.SliceStable(rest, func(a, b int) bool { return factoryRankLess(rest[a], rest[b]) })
			out = append(out, rest...)
			break
		}
		delete(remaining, pick.ID)
		out = append(out, *pick)
	}
	return out
}

// factoryStackPreview answers what a press on item id covers.
func (c *FactoryController) factoryStackPreview(id string) (FactoryStackPreview, error) {
	if c == nil || c.store == nil {
		return FactoryStackPreview{}, ErrFactoryUnavailable
	}
	items := c.store.List()
	byID := make(map[string]FactoryItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	root, ok := byID[id]
	if !ok {
		return FactoryStackPreview{}, ErrFactoryNotFound
	}
	view := func(id string) (FactoryItem, bool) {
		it, ok := byID[id]
		return it, ok
	}
	inRows := map[string]bool{root.ID: true}
	// Down: every unmerged need, transitively.
	down := []string{root.ID}
	for len(down) > 0 {
		cur := down[0]
		down = down[1:]
		it, ok := byID[cur]
		if !ok {
			continue
		}
		for _, needID := range factoryStackUnmergedNeedIDs(view, it) {
			if inRows[needID] {
				continue
			}
			if _, ok := byID[needID]; !ok {
				continue
			}
			inRows[needID] = true
			down = append(down, needID)
		}
	}
	// Up: ready items built on any row, whose every unmerged need is a row.
	for changed := true; changed; {
		changed = false
		for _, it := range items {
			if inRows[it.ID] || it.State != "ready" || factoryNeedMerged(it) {
				continue
			}
			needs := factoryStackUnmergedNeedIDs(view, it)
			if len(needs) == 0 {
				continue
			}
			builtOnRow, allInRows := false, true
			for _, needID := range needs {
				if !inRows[needID] {
					allInRows = false
					break
				}
				builtOnRow = true
			}
			if !builtOnRow || !allInRows {
				continue
			}
			inRows[it.ID] = true
			changed = true
		}
	}
	rows := make([]FactoryItem, 0, len(inRows))
	for rid := range inRows {
		rows = append(rows, byID[rid])
	}
	ordered := factoryStackOrderRows(rows, view)
	first := FactoryItem{}
	if len(ordered) > 0 {
		first = ordered[0]
	}
	preview := FactoryStackPreview{Rows: make([]FactoryStackPreviewRow, 0, len(ordered))}
	for _, it := range ordered {
		own := factoryStackItemPR(it)
		row := FactoryStackPreviewRow{
			ItemID:   it.ID,
			Title:    it.Title,
			Version:  it.Version,
			Number:   own.Number,
			URL:      own.URL,
			HeadSHA:  own.HeadSHA,
			Checks:   factoryStackRowChecks(it),
			Findings: factoryStackRowFindings(it),
		}
		for _, needID := range factoryStackUnmergedNeedIDs(view, it) {
			if inRows[needID] {
				row.Needs = append(row.Needs, needID)
			}
		}
		if len(ordered) > 1 {
			row.Blocked = factoryStackRowBlocked(it, first)
		} else {
			row.Blocked = ""
		}
		if preview.Blocked == "" && row.Blocked != "" {
			preview.Blocked = row.Blocked
		}
		preview.Rows = append(preview.Rows, row)
	}
	if len(ordered) < 2 {
		preview.Blocked = "The stack has only one item."
	}
	return preview, nil
}

// factoryStackMergeItems answers the approval's shared item list, in merge
// order, from the items as they are now.
func factoryStackMergeItems(items []FactoryItem) []FactoryStackMergeItem {
	out := make([]FactoryStackMergeItem, 0, len(items))
	for _, it := range items {
		own := factoryStackItemPR(it)
		out = append(out, FactoryStackMergeItem{ItemID: it.ID, Title: it.Title, Number: own.Number})
	}
	return out
}

// factoryStackMergeBy answers who pressed: the actor's name when one is known.
func factoryStackMergeBy(p *factoryPrincipal) string {
	if p == nil {
		return ""
	}
	if name := strings.TrimSpace(p.Actor.Name); name != "" {
		return name
	}
	if kind := strings.TrimSpace(p.Actor.Kind); kind != "" {
		return kind
	}
	if act := strings.TrimSpace(p.ActorFor); act != "" {
		return act
	}
	return ""
}

// factoryStackMergeRevision answers the approved revision the person saw.
func factoryStackMergeRevision(i FactoryItem) int {
	if len(i.Approvals) == 0 {
		return 0
	}
	return int(factoryLatestWorkApproval(i).Revision)
}

// factoryStackMergeAfterEffect answers the item's newest step when the person
// pressed.
func factoryStackMergeAfterEffect(i FactoryItem) string {
	if len(i.Effects) == 0 {
		return ""
	}
	return i.Effects[len(i.Effects)-1].ID
}

// factoryStackMergeRecord answers one item's copy of the approval.
func factoryStackMergeRecord(id, by, strategy string, items []FactoryStackMergeItem, revision int, afterEffect string, state FactoryStackMergeState, now time.Time) *FactoryStackMerge {
	return &FactoryStackMerge{
		ID:          id,
		By:          by,
		At:          now,
		Strategy:    strategy,
		Items:       items,
		Revision:    revision,
		AfterEffect: afterEffect,
		State:       state,
	}
}

// factoryStackMergeValidate checks the request as a whole against the journal:
// at least two items, every item free of the faults that block a press, each at
// the version and head the request names, and a merge order that puts every
// item after its unmerged needs with none left out.
func factoryStackMergeValidate(req FactoryStackMergeRequest, items []FactoryItem, view factoryItemView) error {
	if len(req.Items) < 2 {
		return fmt.Errorf("%w: a stack merge needs at least two items", errFactoryInput)
	}
	if !factoryMergeStrategies[strings.TrimSpace(req.Strategy)] {
		return fmt.Errorf("%w: the merge strategy must be merge, squash or rebase", errFactoryInput)
	}
	byID := make(map[string]FactoryItem, len(items))
	seen := make(map[string]int, len(items))
	for n, it := range items {
		if _, dup := seen[it.ID]; dup {
			return fmt.Errorf("%w: %s is named twice in the stack", errFactoryInput, it.Title)
		}
		seen[it.ID] = n
		byID[it.ID] = it
	}
	// Every unmerged need of a requested item has to be requested, in an
	// earlier position.
	for n, entry := range req.Items {
		it := byID[entry.ItemID]
		for _, needID := range factoryStackUnmergedNeedIDs(view, it) {
			pos, ok := seen[needID]
			if !ok {
				need, _ := view(needID)
				return fmt.Errorf("%w: the stack leaves out %s, which %s needs", ErrFactoryConflict, need.Title, it.Title)
			}
			if pos >= n {
				return fmt.Errorf("%w: %s has to merge after its need %s", ErrFactoryConflict, it.Title, byID[needID].Title)
			}
		}
	}
	first := items[0]
	for n, entry := range req.Items {
		it := byID[entry.ItemID]
		if reason := factoryStackRowBlocked(it, first); reason != "" {
			return fmt.Errorf("%w: %s cannot merge in this stack: %s", ErrFactoryConflict, it.Title, reason)
		}
		if it.Version != entry.ExpectedVersion {
			return fmt.Errorf("%w: %s changed; refresh the stack and try again", ErrFactoryConflict, it.Title)
		}
		own := factoryStackItemPR(it)
		if own.HeadSHA != strings.TrimSpace(entry.HeadSHA) || own.HeadSHA == "" {
			return fmt.Errorf("%w: %s changed; refresh the stack and try again", ErrFactoryConflict, it.Title)
		}
		_ = n
	}
	return nil
}

// factoryStackMergeStopWritten ends the approval on the items that were written
// before a later write failed, so none of them stays waiting.
func (c *FactoryController) factoryStackMergeStopWritten(written []FactoryItem, failed FactoryItem, id, by, strategy string, mergeItems []FactoryStackMergeItem, now time.Time) {
	reason := fmt.Sprintf("The stack was not started: %s changed.", failed.Title)
	for _, it := range written {
		current, err := c.store.Get(it.ID)
		if err != nil {
			continue
		}
		raw, _ := json.Marshal(map[string]any{"internal": "stack_merge_stopped", "version": current.Version})
		_, _ = c.store.Update(current.ID, fmt.Sprintf("stack-merge-stop-%s-%d", current.ID, current.Version), current.Version, raw, func(dst *FactoryItem) error {
			completion := factoryCompletionOf(*dst)
			if completion.Stack == nil || completion.Stack.ID != id {
				return ErrFactoryConflict
			}
			completion.Stack.State = FactoryStackMergeStopped
			completion.Stack.Reason = reason
			dst.Completion = &completion
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventStackStopped, Message: reason})
			return nil
		}, now)
	}
}

// AuthorizeStackMerge writes one approval to every item it covers. The items
// that wait are written first, the last to merge before the others, and the
// first item's merge is authorized last, so nothing merges unless every write
// succeeded. A write that fails stops the ones already made and is answered.
func (c *FactoryController) AuthorizeStackMerge(req FactoryStackMergeRequest, p *factoryPrincipal) (FactoryStackMergeAnswer, error) {
	if c == nil || c.store == nil {
		return FactoryStackMergeAnswer{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(req.RequestID) == "" {
		return FactoryStackMergeAnswer{}, fmt.Errorf("%w: a stack merge needs a request id", errFactoryInput)
	}
	id := "stack-" + req.RequestID
	now := c.now()
	view := c.factoryNeedView()
	// A repeated request finds its own writes and answers the items as they are
	// now, writing nothing.
	if current, err := c.store.Get(req.Items[0].ItemID); err == nil && len(req.Items) > 0 {
		if completion := factoryCompletionOf(current); completion.Stack != nil && completion.Stack.ID == id {
			return c.factoryStackMergeAnswer(req, id)
		}
	}
	items := make([]FactoryItem, 0, len(req.Items))
	for _, entry := range req.Items {
		it, err := c.store.Get(entry.ItemID)
		if err != nil {
			return FactoryStackMergeAnswer{}, err
		}
		items = append(items, it)
	}
	if err := factoryStackMergeValidate(req, items, view); err != nil {
		return FactoryStackMergeAnswer{}, err
	}
	by := factoryStackMergeBy(p)
	mergeItems := factoryStackMergeItems(items)
	// Write the waiting items from last to second.
	var written []FactoryItem
	for n := len(items) - 1; n >= 1; n-- {
		it := items[n]
		entry := req.Items[n]
		reqID := fmt.Sprintf("%s-%d", req.RequestID, n+1)
		raw, _ := json.Marshal(map[string]any{"kind": factoryEventStackApproved, "stack": id, "version": entry.ExpectedVersion})
		saved, err := c.store.UpdateWithView(it.ID, reqID, entry.ExpectedVersion, raw, func(dst *FactoryItem, v factoryItemView, _ factoryItems) error {
			if reason := factoryStackRowBlocked(*dst, *firstItem(items)); reason != "" {
				return fmt.Errorf("%w: %s changed: %s", ErrFactoryConflict, dst.Title, reason)
			}
			if factoryStackItemPR(*dst).HeadSHA != strings.TrimSpace(entry.HeadSHA) {
				return fmt.Errorf("%w: %s changed; refresh the stack and try again", ErrFactoryConflict, dst.Title)
			}
			completion := factoryCompletionOf(*dst)
			completion.Stack = factoryStackMergeRecord(id, by, req.Strategy, mergeItems, factoryStackMergeRevision(*dst), factoryStackMergeAfterEffect(*dst), FactoryStackMergeWaiting, now)
			dst.Completion = &completion
			dst.History = append(dst.History, p.event(factoryEventStackApproved, fmt.Sprintf("stack merge %s approved: merging %s", id, factoryStackMergeNumbers(mergeItems)), "", now))
			return nil
		}, now)
		if err != nil {
			c.factoryStackMergeStopWritten(written, it, id, by, req.Strategy, mergeItems, now)
			return FactoryStackMergeAnswer{}, err
		}
		written = append(written, saved)
	}
	// Write the first item last: it sets its state to merging and authorizes
	// its merge through the one place a merge is authorized.
	first := items[0]
	entry := req.Items[0]
	raw, _ := json.Marshal(map[string]any{"kind": "merge_and_complete", "stack": id, "version": entry.ExpectedVersion, "strategy": req.Strategy})
	_, err := c.store.UpdateWithView(first.ID, req.RequestID, entry.ExpectedVersion, raw, func(dst *FactoryItem, v factoryItemView, _ factoryItems) error {
		if reason := factoryStackRowBlocked(*dst, *firstItem(items)); reason != "" {
			return fmt.Errorf("%w: %s changed: %s", ErrFactoryConflict, dst.Title, reason)
		}
		if factoryStackItemPR(*dst).HeadSHA != strings.TrimSpace(entry.HeadSHA) {
			return fmt.Errorf("%w: %s changed; refresh the stack and try again", ErrFactoryConflict, dst.Title)
		}
		cmd := FactoryCommand{
			RequestID:       req.RequestID,
			Kind:            "merge_and_complete",
			ExpectedVersion: entry.ExpectedVersion,
			Completion: &FactoryCompletionCommand{
				PRs:           factoryMergeProbePRs(*dst),
				Strategy:      req.Strategy,
				CompleteAfter: true,
			},
		}
		if err := factoryApplyMergeCommand(dst, cmd, p, now); err != nil {
			return err
		}
		completion := factoryCompletionOf(*dst)
		completion.Stack = factoryStackMergeRecord(id, by, req.Strategy, mergeItems, factoryStackMergeRevision(*dst), factoryStackMergeAfterEffect(*dst), FactoryStackMergeMerging, now)
		dst.Completion = &completion
		dst.History = append(dst.History, p.event(factoryEventStackApproved, fmt.Sprintf("stack merge %s approved: merging %s", id, factoryStackMergeNumbers(mergeItems)), "", now))
		return nil
	}, now)
	if err != nil {
		c.factoryStackMergeStopWritten(written, first, id, by, req.Strategy, mergeItems, now)
		return FactoryStackMergeAnswer{}, err
	}
	return c.factoryStackMergeAnswer(req, id)
}

// firstItem answers the first of a list as a pointer, for the project comparison
// the blocked rule makes.
func firstItem(items []FactoryItem) *FactoryItem {
	if len(items) == 0 {
		return &FactoryItem{}
	}
	return &items[0]
}

// factoryStackMergeNumbers renders the approval's pull request numbers for the
// history entry.
func factoryStackMergeNumbers(items []FactoryStackMergeItem) string {
	numbers := make([]string, 0, len(items))
	for _, it := range items {
		numbers = append(numbers, fmt.Sprintf("#%d", it.Number))
	}
	return strings.Join(numbers, ", ")
}

// factoryStackMergeAnswer reads the request's items as they are now, in merge
// order.
func (c *FactoryController) factoryStackMergeAnswer(req FactoryStackMergeRequest, id string) (FactoryStackMergeAnswer, error) {
	out := FactoryStackMergeAnswer{ID: id, Items: make([]FactoryItem, 0, len(req.Items))}
	for _, entry := range req.Items {
		it, err := c.store.Get(entry.ItemID)
		if err != nil {
			return FactoryStackMergeAnswer{}, err
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

// StopStackMerge ends the approval for every item whose merge was not sent.
func (c *FactoryController) StopStackMerge(id string, p *factoryPrincipal) (FactoryStackMergeAnswer, error) {
	if c == nil || c.store == nil {
		return FactoryStackMergeAnswer{}, ErrFactoryUnavailable
	}
	now := c.now()
	var heldItems []FactoryItem
	for _, it := range c.store.List() {
		completion := factoryCompletionOf(it)
		if completion.Stack == nil || completion.Stack.ID != id {
			continue
		}
		if completion.Stack.State == FactoryStackMergeWaiting {
			heldItems = append(heldItems, it)
		}
	}
	if len(heldItems) == 0 {
		return FactoryStackMergeAnswer{}, fmt.Errorf("%w: no stack merge %s is waiting", ErrFactoryConflict, id)
	}
	order := append([]FactoryStackMergeItem(nil), factoryCompletionOf(heldItems[0]).Stack.Items...)
	for _, it := range heldItems {
		current, err := c.store.Get(it.ID)
		if err != nil {
			continue
		}
		raw, _ := json.Marshal(map[string]any{"internal": "stack_merge_stopped", "stack": id, "version": current.Version})
		_, err = c.store.Update(current.ID, fmt.Sprintf("stack-merge-stop-%s-%s-%d", id, current.ID, current.Version), current.Version, raw, func(dst *FactoryItem) error {
			completion := factoryCompletionOf(*dst)
			if completion.Stack == nil || completion.Stack.ID != id || completion.Stack.State != FactoryStackMergeWaiting {
				return ErrFactoryConflict
			}
			completion.Stack.State = FactoryStackMergeStopped
			completion.Stack.Reason = "You stopped the stack merge."
			dst.Completion = &completion
			dst.History = append(dst.History, p.event(factoryEventStackStopped, "stack merge "+id+" stopped by hand", "", now))
			return nil
		}, now)
		if err != nil && !errors.Is(err, ErrFactoryConflict) {
			return FactoryStackMergeAnswer{}, err
		}
	}
	answer := FactoryStackMergeAnswer{ID: id}
	for _, mi := range order {
		it, err := c.store.Get(mi.ItemID)
		if err != nil {
			continue
		}
		answer.Items = append(answer.Items, it)
	}
	return answer, nil
}
