package bridge

import (
	"testing"
)

// backlogReconcileEnv is one backlog store, one working-draft store and the
// factory items a test says exist, so a reconciliation pass is exactly the
// state the test describes.
type backlogReconcileEnv struct {
	t      *testing.T
	store  *BacklogStore
	drafts *WorkingDraftStore
	items  map[string]FactoryItem
	follow *backlogReconciler
}

func newBacklogReconcileEnv(t *testing.T) *backlogReconcileEnv {
	t.Helper()
	store, _ := openBacklogStore(t)
	drafts, _ := openWorkingDraftStore(t)
	env := &backlogReconcileEnv{t: t, store: store, drafts: drafts, items: map[string]FactoryItem{}}
	env.follow = newBacklogReconciler(store, drafts, env.itemByID, backlogTestClock())
	return env
}

// itemByID is the reconciler's item source: the items this test says exist.
func (e *backlogReconcileEnv) itemByID(id string) (FactoryItem, bool) {
	item, ok := e.items[id]
	return item, ok
}

// item records one factory item the reconciler may read. A record with no time
// of its own is dated at the test clock, so a note's date is predictable.
func (e *backlogReconcileEnv) item(item FactoryItem) {
	e.t.Helper()
	if item.ID == "" {
		e.t.Fatal("an item needs an id")
	}
	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = backlogTestTime
	}
	e.items[item.ID] = item
}

// start creates an open entry and starts it the way the start route does: with
// a working draft built from the entry's own content.
func (e *backlogReconcileEnv) start(requestID, title string) (BacklogEntry, WorkingDraft) {
	e.t.Helper()
	entry, err := e.store.Create(backlogTestCreate(requestID, title), backlogTestPerson)
	if err != nil {
		e.t.Fatalf("create entry %q: %v", title, err)
	}
	draft, err := e.drafts.Create(entry.ProjectRoot, "draft-"+entry.ID, backlogDraftContent(entry))
	if err != nil {
		e.t.Fatalf("create draft for %q: %v", title, err)
	}
	started, err := e.store.Start(entry.ID, "start-"+entry.ID, entry.Version, BacklogStart{DraftID: draft.ID})
	if err != nil {
		e.t.Fatalf("start entry %q: %v", title, err)
	}
	return started, draft
}

// startWithItem starts an entry that already names the item it became, as the
// MCP create-draft path does.
func (e *backlogReconcileEnv) startWithItem(requestID, title, itemID string) BacklogEntry {
	e.t.Helper()
	entry, err := e.store.Create(backlogTestCreate(requestID, title), backlogTestPerson)
	if err != nil {
		e.t.Fatalf("create entry %q: %v", title, err)
	}
	started, err := e.store.Start(entry.ID, "start-"+entry.ID, entry.Version, BacklogStart{ItemID: itemID})
	if err != nil {
		e.t.Fatalf("start entry %q: %v", title, err)
	}
	return started
}

// converted turns a started draft into an item, as a conversion does: the
// intent is reserved, then associated with the item it produced.
func (e *backlogReconcileEnv) converted(draft WorkingDraft, itemID string) {
	e.t.Helper()
	if _, err := e.drafts.BeginConversion(draft.ID, "begin-"+draft.ID, draft.Version, workingDraftTestFactoryRequest(), "settings-1"); err != nil {
		e.t.Fatalf("begin conversion: %v", err)
	}
	if _, err := e.drafts.CompleteConversion(draft.ID, "done-"+draft.ID, itemID); err != nil {
		e.t.Fatalf("complete conversion: %v", err)
	}
}

// reconcile runs the start-up pass and requires it to succeed.
func (e *backlogReconcileEnv) reconcile() {
	e.t.Helper()
	if err := e.follow.Reconcile(); err != nil {
		e.t.Fatalf("reconcile: %v", err)
	}
}

// entry reads one entry as the store holds it now.
func (e *backlogReconcileEnv) entry(id string) BacklogEntry {
	e.t.Helper()
	entry, err := e.store.Get(id)
	if err != nil {
		e.t.Fatalf("get entry %s: %v", id, err)
	}
	return entry
}

// TestBacklogEntryFollowsDraftToItem is the whole chain of queue specification
// §6.3 up to the item: the draft a start makes carries the entry it came from,
// the conversion puts that id on the item it creates, and the entry's start
// record moves from the draft to the item.
func TestBacklogEntryFollowsDraftToItem(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	entry, draft := env.start("entry-1", "Ship the backlog")

	// The start's draft carries the entry, and the request a conversion derives
	// from it names the entry too.
	if draft.Content.BacklogEntryID != entry.ID {
		t.Fatalf("draft content backlog entry = %q, want %q", draft.Content.BacklogEntryID, entry.ID)
	}
	request, err := workingDraftFactoryRequest(draft, "factory-req-1")
	if err != nil {
		t.Fatalf("derive factory request: %v", err)
	}
	if request.BacklogEntryID != entry.ID {
		t.Fatalf("factory request backlog entry = %q, want %q", request.BacklogEntryID, entry.ID)
	}
	// The factory copies that id onto the item it stores, which is what a
	// client reads the link from.
	items, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	t.Cleanup(func() { _ = items.Close() })
	reviewed := workingDraftTestFactoryRequest()
	reviewed.BacklogEntryID = draft.Content.BacklogEntryID
	created, err := items.CreateResolved(reviewed, reviewed, backlogTestTime)
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	if created.BacklogEntryID != entry.ID {
		t.Fatalf("item backlog entry = %q, want %q", created.BacklogEntryID, entry.ID)
	}

	env.converted(draft, "item-1")
	env.item(FactoryItem{ID: "item-1", State: "draft", BacklogEntryID: entry.ID})
	env.reconcile()

	followed := env.entry(entry.ID)
	if followed.State != backlogStarted {
		t.Fatalf("entry is %s after its draft converted, want started", followed.State)
	}
	if followed.Started == nil || followed.Started.ItemID != "item-1" {
		t.Fatalf("entry start = %+v, want the item its draft became", followed.Started)
	}
	if followed.Started.DraftID != draft.ID {
		t.Fatalf("entry start = %+v, want it to keep the draft it came from", followed.Started)
	}
	// The record it now holds is the one a second pass would write: settling it
	// again changes nothing.
	settled, err := env.store.Settle(entry.ID, *followed.Started, backlogStarted, "")
	if err != nil || settled.Version != followed.Version {
		t.Fatalf("re-settling = version %d, %v; want the unchanged version %d", settled.Version, err, followed.Version)
	}
}

// TestBacklogEntryIsDoneWhenItsItemCompletes covers the end of the chain: the
// item's business completion ends the entry, wherever the run is.
func TestBacklogEntryIsDoneWhenItsItemCompletes(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	entry := env.startWithItem("entry-1", "Ship the backlog", "item-1")
	env.item(FactoryItem{ID: "item-1", State: "checking", Completion: &FactoryCompletion{Status: "complete"}})

	env.follow.Observe(env.items["item-1"])

	done := env.entry(entry.ID)
	if done.State != backlogDone {
		t.Fatalf("entry is %s after its item completed, want done", done.State)
	}
	if done.Started == nil || done.Started.ItemID != "item-1" {
		t.Fatalf("entry start = %+v, want it to keep the item it became", done.Started)
	}
	if done.Note != "" {
		t.Fatalf("entry note = %q, want none on a done entry", done.Note)
	}
}

// TestBacklogEntryReopensWhenItsItemCloses covers the item that ends without the
// work being done: the entry is work again, carrying a note that names which
// end it reached and when.
func TestBacklogEntryReopensWhenItsItemCloses(t *testing.T) {
	for _, tc := range []struct{ name, state, note string }{
		{"closed", "closed", "closed"},
		{"stopped", "stopped", "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newBacklogReconcileEnv(t)
			entry := env.startWithItem("entry-1", "Ship the backlog", "item-1")
			env.item(FactoryItem{ID: "item-1", State: tc.state})
			env.reconcile()

			reopened := env.entry(entry.ID)
			if reopened.State != backlogOpen {
				t.Fatalf("entry is %s after its item was %s, want open", reopened.State, tc.state)
			}
			if reopened.Started != nil {
				t.Fatalf("entry start = %+v, want none on a reopened entry", reopened.Started)
			}
			if want := "Its item was " + tc.note + " on " + backlogTestTime.Format(backlogReconcileDay); reopened.Note != want {
				t.Fatalf("entry note = %q, want %q", reopened.Note, want)
			}
		})
	}
	// Completion is read first: an item that closed after the work was done
	// leaves the entry done, not reopened.
	t.Run("closed after completion", func(t *testing.T) {
		env := newBacklogReconcileEnv(t)
		entry := env.startWithItem("entry-1", "Ship the backlog", "item-1")
		env.item(FactoryItem{ID: "item-1", State: "closed", Completion: &FactoryCompletion{Status: "complete"}})
		env.reconcile()

		if got := env.entry(entry.ID); got.State != backlogDone {
			t.Fatalf("entry is %s after its completed item closed, want done", got.State)
		}
	})
}

// TestBacklogEntryReopensWhenItsDraftIsDeleted covers the work that never became
// an item: a deleted draft is work the person still has to do.
func TestBacklogEntryReopensWhenItsDraftIsDeleted(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	entry, draft := env.start("entry-1", "Ship the backlog")
	if _, err := env.drafts.Delete(draft.ID, "delete-"+draft.ID, draft.Version); err != nil {
		t.Fatalf("delete draft: %v", err)
	}

	env.reconcile()

	reopened := env.entry(entry.ID)
	if reopened.State != backlogOpen {
		t.Fatalf("entry is %s after its draft was deleted, want open", reopened.State)
	}
	if reopened.Started != nil {
		t.Fatalf("entry start = %+v, want none on a reopened entry", reopened.Started)
	}
	want := "Its working draft was deleted on " + workingDraftTestTime.Format(backlogReconcileDay)
	if reopened.Note != want {
		t.Fatalf("entry note = %q, want %q", reopened.Note, want)
	}
	// The note names the deletion, not the pass: a second pass writes nothing.
	again := env.entry(entry.ID)
	env.reconcile()
	if after := env.entry(entry.ID); after.Version != again.Version {
		t.Fatalf("a second pass moved the entry from version %d to %d", again.Version, after.Version)
	}
}

// TestBacklogReconcilerRepairsAMissedEvent is decision 1's promise: the draft
// converts and the item completes while nothing is watching, and the next
// reconciliation — the start-up pass — finds both, so the entry is right without
// any event having been delivered.
func TestBacklogReconcilerRepairsAMissedEvent(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	entry, draft := env.start("entry-1", "Ship the backlog")
	// No Observe call is made for either change.
	env.converted(draft, "item-1")
	env.item(FactoryItem{ID: "item-1", State: "complete", Completion: &FactoryCompletion{Status: "complete"}})

	env.reconcile()

	repaired := env.entry(entry.ID)
	if repaired.State != backlogDone {
		t.Fatalf("entry is %s after the start-up pass, want done", repaired.State)
	}
	if repaired.Started == nil || repaired.Started.ItemID != "item-1" || repaired.Started.DraftID != draft.ID {
		t.Fatalf("entry start = %+v, want the draft it came from and the item it became", repaired.Started)
	}
	// The repair is written once: a second start-up pass changes nothing.
	env.reconcile()
	if after := env.entry(entry.ID); after.Version != repaired.Version {
		t.Fatalf("a second pass moved the entry from version %d to %d", repaired.Version, after.Version)
	}
}

// TestBacklogEntryFollowsAnItemUpdate is the wiring: the controller's item
// observer, the fleet it is installed on, and the reconciler the backlog setup
// gives it — nothing here calls the reconciler itself.
func TestBacklogEntryFollowsAnItemUpdate(t *testing.T) {
	f := testFleet(t)
	store, _ := openBacklogStore(t)
	drafts, _ := openWorkingDraftStore(t)
	items, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	t.Cleanup(func() { _ = items.Close() })
	controller := NewFactoryController(items, nil, backlogTestClock())
	f.SetFactoryController(controller)
	f.setBacklog(store, newBacklogReconciler(store, drafts, f.backlogItem, backlogTestClock()))

	// The work starts the way the backlog's start route starts it.
	created, err := store.Create(backlogTestCreate("entry-1", "Ship the backlog"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	working, err := drafts.Create(created.ProjectRoot, "draft-"+created.ID, backlogDraftContent(created))
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}
	started, err := store.Start(created.ID, "start-"+created.ID, created.Version, BacklogStart{DraftID: working.ID})
	if err != nil {
		t.Fatalf("start entry: %v", err)
	}
	request := workingDraftTestFactoryRequest()
	request.BacklogEntryID = working.Content.BacklogEntryID
	item, err := items.CreateResolved(request, request, backlogTestTime)
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	if _, err := drafts.BeginConversion(working.ID, "begin-"+working.ID, working.Version, request, "settings-1"); err != nil {
		t.Fatalf("begin conversion: %v", err)
	}
	if _, err := drafts.CompleteConversion(working.ID, "done-"+working.ID, item.ID); err != nil {
		t.Fatalf("complete conversion: %v", err)
	}

	// One journal update of the item is all the entry is told.
	if _, err := controller.internalUpdate(item, "test_complete", func(dst *FactoryItem) error {
		dst.Completion = &FactoryCompletion{Status: "complete"}
		return nil
	}); err != nil {
		t.Fatalf("update item: %v", err)
	}

	followed, err := store.Get(started.ID)
	if err != nil {
		t.Fatalf("get entry: %v", err)
	}
	if followed.State != backlogDone {
		t.Fatalf("entry is %s after its item completed, want done", followed.State)
	}
	if followed.Started == nil || followed.Started.ItemID != item.ID {
		t.Fatalf("entry start = %+v, want the item the draft became", followed.Started)
	}
}
