package bridge

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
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

// backlogReconcileDay is how a note states a day: date only, in UTC, so the
// same correction written twice reads the same and settles nothing.
const backlogReconcileDay = "2006-01-02"

// backlogItemSource answers one factory item by id. The fleet's own
// (*Fleet).backlogItem is the production implementation — it asks the factory
// controller — and a test passes a map lookup, so each state is exact.
type backlogItemSource func(id string) (FactoryItem, bool)

// backlogReconciler follows the started backlog entries of one bridge to their
// work: the working draft each began as, the factory item that draft became,
// and how that item ended.
type backlogReconciler struct {
	store  *BacklogStore
	drafts *WorkingDraftStore
	items  backlogItemSource
	now    func() time.Time
}

func newBacklogReconciler(store *BacklogStore, drafts *WorkingDraftStore, items backlogItemSource, now func() time.Time) *backlogReconciler {
	if now == nil {
		now = time.Now
	}
	return &backlogReconciler{store: store, drafts: drafts, items: items, now: now}
}

// Reconcile follows every started entry, of every project, once. It is the
// start-up pass, and the repair for whatever moved while no bridge was running
// (decision 5): the entries are compared with the work as it is now, not with
// what an event said it was.
func (r *backlogReconciler) Reconcile() error {
	if r == nil || r.store == nil {
		return nil
	}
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
// special: every started entry is compared with its work again, which is what
// repairs the change that arrived while nothing was watching (decision 1). A
// failed pass is reported and left for the next one.
func (r *backlogReconciler) Observe(item FactoryItem) {
	if err := r.Reconcile(); err != nil {
		slog.Default().Warn("webbridge: reconcile backlog entries", "item", item.ID, "err", err)
	}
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
