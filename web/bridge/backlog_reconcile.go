package bridge

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// An entry follows its work without asking to be told: it starts as a working
// draft, becomes the factory item that draft converts into, and ends when that
// item does. The reconciler is what keeps the entry with it, and it is
// deliberately reconciling rather than exact (plan 4, decision 1): a pass
// compares every started entry with the draft and item it names — on start-up,
// and after every item change — and corrects whatever has moved. A repeated
// settlement writes nothing (BacklogStore.Settle is idempotent), so an event
// that was missed, or one that arrives twice, costs only the next pass.

// The notes a reopened entry carries name which piece of work ended, and when,
// so a list explains the state it shows (queue specification §6.3).
const backlogReconcileDraftDeleted = "Its working draft was deleted on "
const backlogReconcileItemClosed = "Its item was closed on "
const backlogReconcileItemStopped = "Its item was stopped on "
const backlogReconcileItemDiscarded = "Its item was discarded on "

// backlogReconcileDay is how a note states a day: date only, in UTC, so the
// same correction written twice reads the same and settles nothing.
const backlogReconcileDay = "2006-01-02"

// backlogItemSource answers one factory item by id. The fleet's own
// (*Fleet).backlogItem is the production implementation — it asks the factory
// controller — and a test passes a map lookup, so each state is exact.
type backlogItemSource func(id string) (FactoryItem, bool)

// backlogItemList answers every factory item. It is what lets a pass find the
// item that names an open entry — the link a start that could not be recorded
// leaves behind — which no id-based lookup can find. The fleet's controller is
// the production implementation.
type backlogItemList func() []FactoryItem

// backlogReconciler follows the started backlog entries of one bridge to their
// work: the working draft each began as, the factory item that draft became,
// and how that item ended.
//
// It carries the link the other way too: an item whose BacklogEntryID names an
// entry still open is work that was written and whose start was not, so the
// entry is adopted by the item rather than left open forever (backlogAdopt).
type backlogReconciler struct {
	store  *BacklogStore
	drafts *WorkingDraftStore
	items  backlogItemSource
	all    backlogItemList
	now    func() time.Time
}

func newBacklogReconciler(store *BacklogStore, drafts *WorkingDraftStore, items backlogItemSource, all backlogItemList, now func() time.Time) *backlogReconciler {
	if now == nil {
		now = time.Now
	}
	return &backlogReconciler{store: store, drafts: drafts, items: items, all: all, now: now}
}

// Reconcile follows every started entry, of every project, once, and then
// adopts any entry an item names. It is the start-up pass, and the repair for
// whatever moved while no bridge was running (decision 5): the entries are
// compared with the work as it is now, not with what an event said it was.
//
// Adoption runs first, so an entry this pass starts is followed by the same
// pass and settles all the way in one go.
func (r *backlogReconciler) Reconcile() error {
	if r == nil || r.store == nil {
		return nil
	}
	var errs []error
	if r.all != nil {
		for _, item := range r.all() {
			if err := r.fileReviews(item); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", item.ID, err))
			}
			if err := r.adopt(item); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", item.ID, err))
			}
		}
	}
	return errors.Join(append(errs, r.followStarted())...)
}

// followStarted compares every started entry with the work it names, once.
func (r *backlogReconciler) followStarted() error {
	entries, err := r.store.startedEntries()
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if err := r.follow(entry); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", entry.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Observe is the controller's item observer. The item that changed is not
// special beyond being the one whose link is repaired first: an item that names
// an entry which is still open is the lost start of decision 2, and every
// started entry is then compared with its work again, which is what repairs the
// change that arrived while nothing was watching (decision 1). A failed pass is
// reported and left for the next one.
func (r *backlogReconciler) Observe(item FactoryItem) {
	if err := r.fileReviews(item); err != nil {
		slog.Default().Warn("webbridge: file the review findings the factory set aside", "item", item.ID, "err", err)
	}
	if err := r.adopt(item); err != nil {
		slog.Default().Warn("webbridge: adopt the backlog entry an item names", "item", item.ID, "err", err)
	}
	if err := r.followStarted(); err != nil {
		slog.Default().Warn("webbridge: reconcile backlog entries", "item", item.ID, "err", err)
	}
}

// adopt settles the entry an item names when that entry is still open: a draft
// creation writes the item and then records the start, and a backlog write that
// lands between the two makes the start fail with the item already written and
// the entry still open (a create's admission and a submission's, both). The
// item's own link is the durable record that the work exists, so the entry is
// settled to it — done when the item's completion says the work is done — and
// the link is never lost.
//
// A start record cannot be on an open entry (backlogCheckEntry), so an open
// entry the item names is exactly the lost link. An item that ended without the
// work being done is skipped: the entry is already work again, and starting it
// would only reopen it on the next pass.
func (r *backlogReconciler) adopt(item FactoryItem) error {
	if r == nil || r.store == nil || strings.TrimSpace(item.BacklogEntryID) == "" {
		return nil
	}
	entry, err := r.store.Get(item.BacklogEntryID)
	if err != nil {
		// An entry this store does not hold is not a link to repair: nothing
		// says the work ended, and the item may belong to another project.
		if errors.Is(err, ErrFactoryNotFound) {
			return nil
		}
		return err
	}
	if entry.State != backlogOpen || entry.Started != nil {
		return nil
	}
	start := BacklogStart{ItemID: item.ID}
	if factoryCompletionStatus(item) == "complete" {
		return r.settle(entry, start, backlogDone, "")
	}
	switch item.State {
	case "closed", "stopped", "discarded":
		// A discarded draft never ran, so the link is not repaired: the entry
		// stays open, exactly as it does for a closed or stopped item.
		return nil
	}
	return r.settle(entry, start, backlogStarted, "")
}

// follow corrects one started entry to the work it names: its draft, the item
// that draft became, and that item's end.
func (r *backlogReconciler) follow(entry BacklogEntry) error {
	if entry.State != backlogStarted || entry.Started == nil {
		return nil
	}
	start := *entry.Started
	// A start that names a draft and no item is still on its way: the draft
	// becomes an item, is deleted, or is still being edited.
	if start.ItemID == "" {
		if start.DraftID == "" || r.drafts == nil {
			return nil
		}
		draft, err := r.drafts.Get(start.DraftID)
		if err != nil {
			// A draft this store does not know is not a deletion — nothing says
			// the work ended — so the entry keeps the state it has until one of
			// them is readable again.
			if errors.Is(err, ErrWorkingDraftNotFound) {
				return nil
			}
			return err
		}
		switch draft.State {
		case workingDraftDeleted:
			return r.settle(entry, BacklogStart{}, backlogOpen, backlogReconcileDraftDeleted+r.day(draft.UpdatedAt))
		case workingDraftConverted:
			if draft.FactoryItemID == "" {
				return nil
			}
			// The start record moves from the draft to the item, and the item
			// below decides the entry's state in this same pass, so a draft
			// whose item already ended settles all the way in one go.
			start.ItemID = draft.FactoryItemID
			settled, err := r.store.Settle(entry.ID, start, backlogStarted, "")
			if err != nil {
				return err
			}
			entry = settled
		default:
			// Editing or converting: the work has not become an item yet.
			return nil
		}
	}
	if start.ItemID == "" || r.items == nil {
		return nil
	}
	item, ok := r.items(start.ItemID)
	if !ok {
		return nil
	}
	switch {
	case factoryCompletionStatus(item) == "complete":
		// The work is done as far as the person is concerned, whatever the run
		// is doing, so completion is read before the item's state.
		return r.settle(entry, start, backlogDone, "")
	case item.State == "closed":
		return r.settle(entry, BacklogStart{}, backlogOpen, backlogReconcileItemClosed+r.day(item.UpdatedAt))
	case item.State == "stopped":
		return r.settle(entry, BacklogStart{}, backlogOpen, backlogReconcileItemStopped+r.day(item.UpdatedAt))
	case item.State == "discarded":
		// A discarded draft never ran, so the work it claimed is not done: the
		// entry goes back to open with the note that says which piece ended
		// (spec 1 D6).
		return r.settle(entry, BacklogStart{}, backlogOpen, backlogReconcileItemDiscarded+r.day(item.UpdatedAt))
	}
	return nil
}

// settle applies one correction. A conflict or a missing entry is not reported:
// the entry moved while this pass read it — a person deleted or reopened it —
// and the next pass sees the state they left (decision 1). Every other failure
// is, because it means the pass could not read what it follows.
func (r *backlogReconciler) settle(entry BacklogEntry, start BacklogStart, state, note string) error {
	if _, err := r.store.Settle(entry.ID, start, state, note); err != nil {
		if errors.Is(err, ErrFactoryConflict) || errors.Is(err, ErrFactoryNotFound) {
			return nil
		}
		return err
	}
	return nil
}

// day is the date a note states, in UTC so a repeat reads the same. A record
// with no time of its own is dated now.
func (r *backlogReconciler) day(t time.Time) string {
	if t.IsZero() {
		t = r.now()
	}
	return t.UTC().Format(backlogReconcileDay)
}

// startedEntries is the reconciler's own read of the journal: every started
// entry, of every project, in rank order. It lives beside its only caller so
// the store's API stays the one-project list the routes and tools ask for.
func (s *BacklogStore) startedEntries() ([]BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.readable(); e != nil {
		return nil, e
	}
	out := make([]BacklogEntry, 0, len(s.entries))
	for _, e := range s.entries {
		if e.State != backlogStarted {
			continue
		}
		out = append(out, factoryCopy(e))
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Rank != out[b].Rank {
			return out[a].Rank < out[b].Rank
		}
		return out[a].ID < out[b].ID
	})
	return out, nil
}
