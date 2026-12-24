package fleet

// Where a work item stands in being merged: the Go port of
// app/lib/src/model/merge_phase.dart, which the shared cases in
// testdata/floor-groups hold to the Studio's. A merge asked for leaves the
// item under Ready to merge until it lands, whatever the status beside it
// still says.

import (
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// floorMergeHolds reports whether a merge the bridge is driving keeps order
// where it is. A hold, a decision or a worker's request is the person's to
// answer and comes first.
func floorMergeHolds(order floorOrder) bool {
	item := order.Item
	return floorActiveMerge(item) != nil && item.Hold == nil && item.Decision == nil && order.WorkerAsk == nil
}

// floorMergeWaits reports whether item's merge has not started because another
// one in orders, on the same host, has: the bridge drives one step at a time.
func floorMergeWaits(order floorOrder, orders []floorOrder) bool {
	started := func(batch *contract.FactoryMergeBatch) bool {
		for _, step := range batch.Steps {
			if step.State != "unattempted" {
				return true
			}
		}
		return false
	}
	batch := floorActiveMerge(order.Item)
	if batch == nil || started(batch) {
		return false
	}
	for _, other := range orders {
		theirs := floorActiveMerge(other.Item)
		if other.Host == order.Host && other.Item.ID != order.Item.ID && theirs != nil && started(theirs) {
			return true
		}
	}
	return false
}

// floorMergeLanded reports whether item is merged and its completion recorded,
// though it is not yet closed.
func floorMergeLanded(item contract.FactoryItemSummary) bool {
	if item.Decision != nil || (item.State != "ready" && item.State != "stopping") {
		return false
	}
	receipt, ok := floorCompletionReceipt(item)
	return ok && receipt.Merged && item.Completion.Status == "complete"
}

// floorMergeFailed reports whether the merge the person asked for did not go
// through and is still theirs to look at. A pull request whose head has moved
// since is ready to be tried again.
func floorMergeFailed(item contract.FactoryItemSummary) bool {
	if item.State != "ready" || item.Decision != nil || item.Hold != nil {
		return false
	}
	step, ok := floorStoppedStep(item)
	if !ok {
		return false
	}
	head := ""
	for _, pr := range item.PRs {
		if pr.Number == step.Number {
			head = pr.HeadSHA
		}
	}
	return head == "" || head == step.HeadSHA
}

// floorStoppedStep is the merge step a stopped batch stopped on.
func floorStoppedStep(item contract.FactoryItemSummary) (contract.FactoryMergeStep, bool) {
	if item.Completion == nil || item.Completion.Batch == nil || item.Completion.Batch.State != "stopped" {
		return contract.FactoryMergeStep{}, false
	}
	for _, step := range item.Completion.Batch.Steps {
		if step.State == "failed" || step.State == "uncertain" {
			return step, true
		}
	}
	return contract.FactoryMergeStep{}, false
}

// floorStoppedWords is what a failed merge says of itself.
func floorStoppedWords(step contract.FactoryMergeStep) string {
	words := "The merge of #" + strconv.Itoa(step.Number) + " failed"
	if step.State == "uncertain" {
		words = "The merge of #" + strconv.Itoa(step.Number) + " may not have finished"
	}
	if result := strings.TrimSpace(step.Result); result != "" {
		return words + ": " + result
	}
	return words
}

// floorReadySince is when item became ready, from its own journal: the time
// the bridge dates a ready item's wait from.
func floorReadySince(item contract.FactoryItemSummary) (time.Time, bool) {
	for i := len(item.History) - 1; i >= 0; i-- {
		event := item.History[i]
		if event.Kind == "effect_completed" && event.Message == "set_ready" {
			return event.At, event.At.Year() > 1
		}
	}
	return time.Time{}, false
}
