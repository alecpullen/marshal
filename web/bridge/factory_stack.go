package bridge

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"marshal/web/bridge/contract"
)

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
func factoryIntegrationBranch(itemID string) string { return "marshal/factory/" + itemID + "/base" }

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
			return FactoryStack{}, nil, fmt.Errorf("%w: need %s is not in this factory", ErrFactoryConflict, id)
		}
		if factoryNeedStateOf(need, ok) != factoryNeedMet {
			return FactoryStack{}, nil, fmt.Errorf("%w: need %s is not met", ErrFactoryConflict, id)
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
			// A merged need contributes nothing of its own: its work is already
			// in the target branch, which is what an item with no unmerged need
			// starts from.
			entry.HeadSHA = factoryNeedHead(need)
			if entry.HeadSHA == "" {
				return FactoryStack{}, nil, fmt.Errorf("%w: need %s has no published head", ErrFactoryConflict, need.ID)
			}
			heads = append(heads, entry.HeadSHA)
			unmerged = append(unmerged, need)
		}
		stack.Needs = append(stack.Needs, entry)
	}
	switch len(unmerged) {
	case 0:
		stack.Kind, stack.BaseBranch = factoryStackTarget, factoryTargetBranch(i)
	case 1:
		stack.Kind, stack.BaseBranch = factoryStackNeed, factoryNeedBranch(unmerged[0])
	default:
		stack.Kind, stack.BaseBranch = factoryStackIntegration, factoryIntegrationBranch(i.ID)
	}
	return stack, heads, nil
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

// factoryStackConflictReason says, in words meant for a person, which two needs
// could not be merged into one base and what they can do about it. The need ids
// are in the text: they are the names `drop_need` takes.
func factoryStackConflictReason(stack FactoryStack, conflict []string) string {
	names := make([]string, 0, len(conflict))
	for _, head := range conflict {
		names = append(names, factoryStackNeedOf(stack, head))
	}
	return fmt.Sprintf("needs %s cannot be merged into one base on %s; drop one of them or stop this item to go on", strings.Join(names, " and "), stack.BaseBranch)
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
