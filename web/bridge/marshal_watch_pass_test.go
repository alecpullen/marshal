package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are the watch's durable half (MA-3 task 2): the pass over one
// real factory store, driving the watcher exactly as the coordinator worker
// does. A first pass tells nothing, a hold survives a restart, a quiet hour is
// counted in checks and not in writes, and a pass with nothing to keep writes
// nothing at all.

// watcherFixture is one daemon with a real factory store and controller behind
// its factory routes, its clock pinned, and the coordinator's watch store
// beside the coordinator's own state.
type watcherFixture struct {
	t          *testing.T
	f          *Fleet
	srv        *Server
	store      *FactoryStore
	controller *FactoryController
	// watchPath is watch.json on disk.
	watchPath string
	// now is what the fleet's, the coordinator's and the store's reads use.
	now time.Time
	// session is the conversation's session, when a test installed one.
	session string
	// fake is the conversation's fake agent, when a test installed one.
	fake *fakeAgent
}

func newWatcherFixture(t *testing.T) *watcherFixture {
	t.Helper()
	dir := t.TempDir()
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fx := &watcherFixture{
		t:     t,
		store: store,
		now:   time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC),
	}
	fx.f = NewFleet(NewWorkspace(filepath.Join(dir, "fleet.json")), "unused", nil, dir, Limits{}, "")
	fx.f.clock = func() time.Time { return fx.now }
	t.Cleanup(fx.f.Close)
	// The fixture drives every pass itself, so the home worker never starts:
	// NewServer starts one whenever the fleet has a state directory, and its
	// pass — reading the factory and writing watch.json beside the test's own
	// passes and its edits to the watch — loses what either side just wrote
	// (D7, D9). This is the test fixture that drives passes itself, which
	// coordinator.go's comment on the worker field assumes.
	fx.srv = NewServer(fx.f, noCoordinatorWorker{})
	fx.controller = NewFactoryController(store, &loopEffects{store: store}, fx.f.now)
	fx.srv.factoryRoutes(NewFactoryAPI(store, fx.controller, fx.f))
	fx.watchPath = filepath.Join(dir, coordinatorStateSubpath, marshalWatchName)
	return fx
}

// watcherItem creates one work item in the state named now.
func (fx *watcherFixture) item(id, title, state string) FactoryItem {
	fx.t.Helper()
	req := factoryReqNamed("watcher-"+id, title)
	req.Config.ProjectRoot = fx.f.stateDir
	item, err := fx.store.Create(req, fx.now)
	if err != nil {
		fx.t.Fatalf("create %s: %v", id, err)
	}
	if state != "draft" {
		if _, err := fx.store.Update(item.ID, "watcher-seed-"+id, item.Version, []byte(`{}`), func(dst *FactoryItem) error {
			dst.State = state
			return nil
		}, fx.now); err != nil {
			fx.t.Fatalf("move %s to %s: %v", id, state, err)
		}
	}
	moved, err := fx.store.Get(item.ID)
	if err != nil {
		fx.t.Fatal(err)
	}
	return moved
}

// move updates one item with the store's own version, as the controller does.
// requestID is unique per call, because the journal refuses a request id
// reused for a different command.
func (fx *watcherFixture) move(id string, fn func(dst *FactoryItem) error) FactoryItem {
	fx.t.Helper()
	item, err := fx.store.Get(id)
	if err != nil {
		fx.t.Fatalf("get %s: %v", id, err)
	}
	fx.now = fx.now.Add(time.Minute)
	saved, err := fx.store.Update(item.ID, "watcher-move-"+id+"-"+fx.now.Format("150405.000000000"),
		item.Version, []byte(`{}`), fn, fx.now)
	if err != nil {
		fx.t.Fatalf("move %s: %v", id, err)
	}
	return saved
}

// pass runs one watcher pass at the fixture's now.
func (fx *watcherFixture) pass() {
	fx.t.Helper()
	fx.srv.coordinatorWatchPass(fx.srv.coordinatorNow())
}

// state reads the watcher's durable state and the visible watch.
func (fx *watcherFixture) state() (marshalWatcherState, contract.MarshalWatching) {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatalf("coordinator: %v", err)
	}
	if _, werr := fx.srv.marshalWatchAvailable(); werr != nil {
		fx.t.Fatalf("watch store: %v", werr)
	}
	s, w := svc.watch.WatcherRead()
	return s, w
}

// reopen swaps the watch store for one read back from disk, which is what a
// restarted bridge holds.
func (fx *watcherFixture) reopen() {
	fx.t.Helper()
	dir := filepath.Dir(fx.watchPath)
	store, err := openMarshalWatchStore(dir, fx.f.now)
	if err != nil {
		fx.t.Fatalf("reopen watch store: %v", err)
	}
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatal(err)
	}
	svc.watch = store
}

// setScheduler pins the health read's scheduler state, replacing what the
// controller's run loop would have said.
func (fx *watcherFixture) setScheduler(state string) {
	fx.t.Helper()
	factoryLocked(&fx.controller.healthMu, func() {
		fx.controller.health.stopped = state == factorySchedulerStopped
		fx.controller.health.running = !fx.controller.health.stopped
		fx.controller.health.failures = 0
		fx.controller.health.passStartedAt = time.Time{}
		fx.controller.health.stuck = false
	})
}

func TestWatcherFirstPassTellsNothing(t *testing.T) {
	fx := newWatcherFixture(t)
	// A factory already at work: the first pass reads all of it and says
	// nothing, because what Marshal speaks first is a change.
	fx.item("first-pass-a", "Ship the parser fix", "checking")
	needy := fx.item("first-pass-b", "Harden the CLI", "needs_input")

	fx.pass()
	state, watching := fx.state()
	if state.Cursor == "" {
		t.Fatal("the first pass recorded no cursor")
	}
	if len(state.Held) != 0 || len(watching.Updates) != 0 {
		t.Fatalf("the first pass held %+v and answered %+v, want nothing told", state.Held, watching.Updates)
	}
	if len(state.States) != 2 {
		t.Fatalf("the first pass recorded %d states, want both items' (%v)", len(state.States), state.States)
	}
	if state.States[needy.ID] != "needs_input" {
		t.Fatalf("the recorded state was %+v", state.States)
	}
	// One quiet check: the first pass found nothing notable (D18).
	if watching.QuietChecks != 1 || watching.QuietSince == nil || watching.LastCheckAt.IsZero() {
		t.Fatalf("the first pass counted %+v, want one quiet check", watching)
	}
}

func TestWatcherHoldsAcrossRestart(t *testing.T) {
	fx := newWatcherFixture(t)
	item := fx.item("hold-a", "Ship the parser fix", "checking")

	fx.pass()
	if state, _ := fx.state(); state.Cursor == "" {
		t.Fatal("the first pass recorded no cursor")
	}

	// An item enters a notable state: the pass holds it.
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "needs_input"; return nil })
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 || watching.Held != 1 {
		t.Fatalf("held = %v / visible %d, want one", state.Held, watching.Held)
	}
	held := state.Held[0]
	if held.From != "checking" || held.To != "needs_input" || held.Title != "Ship the parser fix" {
		t.Fatalf("the held change = %+v, want the item's entry into needs_input", held)
	}
	if state.FirstHeldAt.IsZero() {
		t.Fatal("the hold began at no time")
	}

	// A restart: the bridge reads its watch from disk and keeps the hold.
	fx.reopen()
	fx.pass() // nothing changed; the hold is not retold and not duplicated
	state, watching = fx.state()
	if len(state.Held) != 1 || watching.Held != 1 {
		t.Fatalf("after a restart held = %v / visible %d, want the one held change", state.Held, watching.Held)
	}
	if state.Held[0].To != "needs_input" {
		t.Fatalf("the held change after a restart = %+v", state.Held[0])
	}

	// A change back to the state before it came back inside the window: the
	// hold is dropped, the gather forgives it.
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "checking"; return nil })
	fx.pass()
	if state, watching = fx.state(); len(state.Held) != 0 || watching.Held != 0 {
		t.Fatalf("a flap that came back held %v / visible %d, want nothing", state.Held, watching.Held)
	}
	if !state.FirstHeldAt.IsZero() {
		t.Fatalf("firstHeldAt = %v after the hold emptied", state.FirstHeldAt)
	}
}

func TestWatcherQuietCounting(t *testing.T) {
	fx := newWatcherFixture(t)
	item := fx.item("quiet-a", "Ship the parser fix", "checking")

	fx.pass()
	_, watching := fx.state()
	if watching.QuietChecks != 1 {
		t.Fatalf("the first check counted %d", watching.QuietChecks)
	}
	firstSince := watching.QuietSince
	firstCheck := watching.LastCheckAt

	// A pass inside the interval counts nothing and writes nothing.
	fx.now = fx.now.Add(20 * time.Second)
	fx.pass()
	_, watching = fx.state()
	if watching.QuietChecks != 1 || !watching.LastCheckAt.Equal(firstCheck) {
		t.Fatalf("a pass inside the interval counted %+v, want the one check", watching)
	}

	// The interval out, still nothing notable: a second check, the streak
	// unchanged.
	fx.now = firstCheck.Add(marshalCheckInterval + time.Second)
	fx.pass()
	_, watching = fx.state()
	if watching.QuietChecks != 2 {
		t.Fatalf("the second check counted %d, want 2", watching.QuietChecks)
	}
	if watching.QuietSince == nil || firstSince == nil || !watching.QuietSince.Equal(*firstSince) {
		t.Fatalf("quietSince moved to %v, want %v", watching.QuietSince, firstSince)
	}

	// A change worth telling starts a hold and resets the streak.
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "stopped"; return nil })
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 {
		t.Fatalf("held %v", state.Held)
	}
	if watching.QuietChecks != 0 || watching.QuietSince != nil {
		t.Fatalf("a hold left the streak at %+v, want it reset", watching)
	}
}

func TestWatcherUnchangedPassWritesNothing(t *testing.T) {
	fx := newWatcherFixture(t)
	fx.item("unchanged-a", "Ship the parser fix", "checking")
	fx.pass()
	readWatch := func() string {
		data, err := os.ReadFile(fx.watchPath)
		if err != nil {
			t.Fatalf("read watch.json: %v", err)
		}
		return string(data)
	}
	before := readWatch()

	// A pass inside the interval with no change writes nothing at all.
	fx.now = fx.now.Add(20 * time.Second)
	fx.pass()
	if after := readWatch(); after != before {
		t.Fatal("a pass with nothing to keep rewrote watch.json")
	}

	// The cursor never moved, so the same changes were not re-read.
	state, _ := fx.state()
	if state.Cursor == "" {
		t.Fatal("the cursor was lost")
	}

	// A check due again writes once.
	fx.now = fx.now.Add(marshalCheckInterval)
	fx.pass()
	if data, err := os.ReadFile(fx.watchPath); err != nil {
		t.Fatalf("read watch.json: %v", err)
	} else if string(data) == before {
		t.Fatal("a check due wrote nothing at all")
	}
}

// TestWatcherFirstPassOnEmptyFactoryTellsWhatAppears pins the first pass on
// an empty factory (D5): what was looked at is recorded without a cursor the
// empty journal left it, and the first item that later appears is a change
// the next pass holds — it was never read before, so nothing swallowed it.
func TestWatcherFirstPassOnEmptyFactoryTellsWhatAppears(t *testing.T) {
	fx := newWatcherFixture(t)

	fx.pass()
	state, _ := fx.state()
	if !state.FirstPassDone {
		t.Fatal("the first pass was not recorded as taken")
	}
	if len(state.States) != 0 {
		t.Fatalf("an empty factory left states %v", state.States)
	}

	// The first work item the factory makes enters a notable state: the next
	// pass reads it (nothing was read before) and holds it.
	item := fx.item("empty-birth-a", "Ship the parser fix", "needs_input")
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 || watching.Held != 1 {
		t.Fatalf("held %v / visible %d, want the first item's entry told", state.Held, watching.Held)
	}
	if held := state.Held[0]; held.ItemID != item.ID || held.From != "" || held.To != "needs_input" {
		t.Fatalf("the held change = %+v, want the item's arrival in needs_input", held)
	}
}

// TestWatcherPassKeepsWhatOthersWrote pins the pass's one critical section
// (D7, D9): a pause and a person's word written while passes run are read by
// the next pass as they stand, never lost to a state the pass computed
// before they landed.
func TestWatcherPassKeepsWhatOthersWrote(t *testing.T) {
	fx := newWatcherFixture(t)
	item := fx.item("race-pause-a", "Ship the parser fix", "checking")
	fx.pass()
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "needs_input"; return nil })

	// The routes write the watch exactly this way: a pause through
	// WatcherPause, and a person's word through the one mutation its hook
	// makes. One at a time, beside the passes the worker takes.
	store, err := fx.srv.marshalWatchAvailable()
	if err != nil {
		t.Fatal(err)
	}
	personAt := fx.now.Add(3 * time.Minute)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for n := 0; n < 32; n++ {
			if err := store.WatcherPause(n%2 == 0); err != nil {
				t.Error("pause:", err)
				return
			}
			store.WatcherApply(func(w *marshalWatcherEdit) (bool, bool) {
				w.Watcher.LastPersonAt = personAt
				return true, false
			})
		}
	}()
	for n := 0; n < 32; n++ {
		fx.now = fx.now.Add(time.Second)
		fx.pass()
	}
	close(stop)
	wg.Wait()

	// The last write the page made stands after a pass: a pass preserves a
	// pause it did not change, and the person's word it did not speak.
	_, visible := fx.state()
	paused := visible.Paused
	fx.pass()
	state, visible := fx.state()
	if !state.LastPersonAt.Equal(personAt) {
		t.Fatalf("lastPersonAt = %v, want %v: a pass lost the person's word", state.LastPersonAt, personAt)
	}
	if visible.Paused != paused {
		t.Fatalf("a pass moved the pause from %v to %v", paused, visible.Paused)
	}
	if len(state.Held) != 1 || state.Held[0].To != "needs_input" {
		t.Fatalf("held %v after the passes, want the one change", state.Held)
	}
}

// TestWatcherHoldFollowsTheItemsLaterMove pins a hold's truthful words: an
// item held at a notable state that then moves to one no read says anything
// about is held where it stands now, so the eventual update does not tell an
// old story.
func TestWatcherHoldFollowsTheItemsLaterMove(t *testing.T) {
	fx := newWatcherFixture(t)
	item := fx.item("follow-a", "Ship the parser fix", "checking")
	fx.pass()
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "needs_input"; return nil })
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 1 || state.Held[0].To != "needs_input" {
		t.Fatalf("held %v, want the item's entry into needs_input", state.Held)
	}

	// The item moves on to a state nothing notable is said about, and no
	// commitment watches it: the hold follows it.
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "reviewing"; return nil })
	fx.pass()
	state, _ := fx.state()
	if len(state.Held) != 1 {
		t.Fatalf("held %v, want the one held change, followed", state.Held)
	}
	if held := state.Held[0]; held.To != "reviewing" || held.Detail != "it moved from needs_input to reviewing" {
		t.Fatalf("the held change = %+v, want where the item stands now", held)
	}
}

// TestWatcherSchedulerSaidOnce pins the urgent change's one mention: a
// scheduler that stays stopped is not retold on every pass, and a second stop
// after a recovery is.
func TestWatcherSchedulerSaidOnce(t *testing.T) {
	fx := newWatcherFixture(t)
	fx.item("sched-a", "Ship the parser fix", "checking")
	fx.pass()

	// The scheduler stops: one urgent hold.
	fx.setScheduler(factorySchedulerStopped)
	fx.now = fx.now.Add(time.Second)
	fx.pass()
	state, _ := fx.state()
	if len(state.Held) != 1 || !state.Held[0].Urgent {
		t.Fatalf("held %v, want one urgent", state.Held)
	}
	if state.SchedulerSaid == "" {
		t.Fatal("the stop was not recorded as told")
	}

	// Nothing moves for several passes: the same stop is not retold.
	for n := 0; n < 3; n++ {
		fx.now = fx.now.Add(20 * time.Second)
		fx.pass()
	}
	if state, _ := fx.state(); len(state.Held) != 1 {
		t.Fatalf("held %v after quiet passes, want the one", state.Held)
	}

	// The scheduler runs again: the condition falls out of the record, and
	// the mention Marshal never heard falls out of the hold too — it is not
	// told a scheduler stopped after it recovered.
	fx.setScheduler(factorySchedulerRunning)
	fx.now = fx.now.Add(time.Second)
	fx.pass()
	state, _ = fx.state()
	if state.SchedulerSaid != "" {
		t.Fatalf("a running scheduler left %q recorded", state.SchedulerSaid)
	}
	if len(state.Held) != 0 {
		t.Fatalf("after the recovery held = %v, want nothing", state.Held)
	}
	// It stops a second time: that is a new episode, and one mention for it.
	fx.setScheduler(factorySchedulerStopped)
	fx.now = fx.now.Add(time.Second)
	fx.pass()
	state, _ = fx.state()
	if len(state.Held) != 1 || !state.Held[0].Urgent {
		t.Fatalf("held %v, want one urgent for the second stop", state.Held)
	}
	if state.SchedulerSaid != state.Held[0].Detail {
		t.Fatalf("said %q for held %+v, want the episode's words", state.SchedulerSaid, state.Held[0])
	}
}

// commit starts one open commitment watching the named items.
func (fx *watcherFixture) commit(title string, ids ...string) {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatal(err)
	}
	if _, err := svc.watch.PutCommitment(contract.MarshalCommitment{
		Title: title, ItemIDs: ids,
	}); err != nil {
		fx.t.Fatalf("put commitment: %v", err)
	}
}

// TestWatcherOneUpdateForAWholeRun pins the acceptance case: a committed item
// that walks through a whole run wakes one update, which says where it ended
// up, rather than one per step (W1–W3).
func TestWatcherOneUpdateForAWholeRun(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()
	item := fx.item("run-a", "Ship the parser fix", "draft")
	fx.pass()
	fx.commit("Watch the parser fix", item.ID)

	for _, state := range []string{"checking", "reviewing", "repairing", "checking", "ready"} {
		fx.now = fx.now.Add(10 * time.Minute)
		fx.move(item.ID, func(dst *FactoryItem) error { dst.State = state; return nil })
		fx.pass()
		if _, watching := fx.state(); len(watching.Updates) != 0 || watching.Held != 0 && state != "ready" {
			t.Fatalf("at %s the watch sent %+v and showed %d held, want it quiet until ready",
				state, watching.Updates, watching.Held)
		}
	}

	// The ready step wakes one update, after the ordinary gather.
	fx.now = fx.now.Add(marshalGather + time.Second)
	fx.pass()
	fx.settleTurn()
	_, watching := fx.state()
	if len(watching.Updates) != 1 {
		t.Fatalf("updates = %+v, want one for the whole run", watching.Updates)
	}
	if len(watching.Updates[0].Items) != 1 || watching.Updates[0].Items[0] != item.ID {
		t.Fatalf("update items = %+v, want the one item", watching.Updates[0].Items)
	}
	if receipts := fx.watchReceipts(session); len(receipts) != 1 {
		t.Fatalf("receipts = %+v, want one prompt", receipts)
	}
	if calls := fx.fake.calls("session/prompt"); len(calls) != 1 ||
		!strings.Contains(calls[0], "its pull request is ready for review") {
		t.Fatalf("the update prompt = %v, want it to say the item is ready", calls)
	}
}

// TestWatcherAnsweredQuestionBecomesRoutine pins the merge's recompute: a held
// "needs input" the person answered and moved on turns routine, and no longer
// wakes the model (W2).
func TestWatcherAnsweredQuestionBecomesRoutine(t *testing.T) {
	fx := newWatcherFixture(t)
	_ = fx.watchConversation()
	item := fx.item("answered-a", "Ship the parser fix", "checking")
	fx.pass()
	fx.commit("Watch the parser fix", item.ID)

	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "needs_input"; return nil })
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 1 || state.Held[0].Routine || state.Held[0].Quiet {
		t.Fatalf("held %+v, want the unanswered question loud", state.Held)
	}

	// The person answers; the factory goes on repairing.
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "repairing"
		dst.History = append(dst.History, FactoryEvent{Kind: "answer", At: fx.now})
		return nil
	})
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 || !state.Held[0].Routine || !state.Held[0].Quiet {
		t.Fatalf("held %+v, want the answered question routine and quiet", state.Held)
	}
	if watching.Held != 0 {
		t.Fatalf("visible held = %d, want the answered question counted quiet", watching.Held)
	}
	if !state.RoutineHeldAt.IsZero() {
		t.Fatalf("routineHeldAt = %v, want zero for a quiet hold", state.RoutineHeldAt)
	}
	fx.now = fx.now.Add(2 * marshalGather)
	fx.pass()
	fx.settleTurn()
	if _, watching := fx.state(); len(watching.Updates) != 0 {
		t.Fatalf("updates = %+v, want none for the answered question", watching.Updates)
	}
}

// TestWatcherFinishedCommitmentWakes pins W1: closing the last item of an open
// commitment wakes an update even though closing is otherwise routine.
func TestWatcherFinishedCommitmentWakes(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()
	item := fx.item("finished-a", "Ship the parser fix", "checking")
	fx.pass()
	fx.commit("Watch the parser fix", item.ID)

	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.History = append(dst.History, FactoryEvent{
			Kind: "pr_closed", Message: "external PR merged #9", At: fx.now,
		})
		return nil
	})
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 || state.Held[0].Routine || state.Held[0].Quiet || watching.Held != 1 {
		t.Fatalf("held %+v visible %d, want the finished commitment loud", state.Held, watching.Held)
	}

	fx.now = fx.now.Add(2 * marshalGather)
	fx.pass()
	fx.settleTurn()
	if _, watching := fx.state(); len(watching.Updates) != 1 {
		t.Fatalf("updates = %+v, want the finished commitment told once", watching.Updates)
	}
	if receipts := fx.watchReceipts(session); len(receipts) != 1 {
		t.Fatalf("receipts = %+v, want one prompt", receipts)
	}
}

// TestWatcherRoutineHoldSurvivesARestart pins that the routine clock is
// durable: a restarted bridge still tells the routine hold at its hour.
func TestWatcherRoutineHoldSurvivesARestart(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()
	item := fx.item("restart-routine", "Ship the parser fix", "checking")
	fx.pass()
	fx.commit("Watch the parser fix", item.ID)

	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "reviewing"; return nil })
	fx.pass()
	state, _ := fx.state()
	if len(state.Held) != 1 || !state.Held[0].Routine || state.RoutineHeldAt.IsZero() {
		t.Fatalf("held %+v routineHeldAt %v, want one routine hold with its clock", state.Held, state.RoutineHeldAt)
	}
	heldAt := state.RoutineHeldAt

	fx.reopen()
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 || !state.Held[0].Routine || !state.RoutineHeldAt.Equal(heldAt) {
		t.Fatalf("after restart held %+v routineHeldAt %v, want it preserved", state.Held, state.RoutineHeldAt)
	}
	if len(watching.Updates) != 0 {
		t.Fatalf("updates = %+v before the hour, want none", watching.Updates)
	}

	fx.now = heldAt.Add(marshalRoutineWait)
	fx.pass()
	fx.settleTurn()
	if _, watching := fx.state(); len(watching.Updates) != 1 {
		t.Fatalf("updates = %+v after the hour, want the routine hold told", watching.Updates)
	}
	if receipts := fx.watchReceipts(session); len(receipts) != 1 {
		t.Fatalf("receipts = %+v, want one prompt", receipts)
	}
}

// TestWatcherRoutineLeavesTheStreakQuiet pins W5: a routine hold is not
// counted as waiting to be told, and the quiet checks go on.
func TestWatcherRoutineLeavesTheStreakQuiet(t *testing.T) {
	fx := newWatcherFixture(t)
	fx.watchConversation()
	item := fx.item("streak-a", "Ship the parser fix", "checking")
	fx.pass()
	fx.commit("Watch the parser fix", item.ID)
	_, before := fx.state()

	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "reviewing"; return nil })
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 || !state.Held[0].Routine {
		t.Fatalf("held %+v, want the one routine hold", state.Held)
	}
	if watching.Held != 0 {
		t.Fatalf("visible held = %d, want 0 for a routine hold", watching.Held)
	}
	if !state.FirstHeldAt.IsZero() {
		t.Fatalf("firstHeldAt = %v, want zero while only routine news waits", state.FirstHeldAt)
	}
	if before.QuietChecks != watching.QuietChecks {
		t.Fatalf("the routine hold reset the quiet streak from %d to %d", before.QuietChecks, watching.QuietChecks)
	}

	// The checks keep counting past the next interval.
	fx.now = watching.LastCheckAt.Add(marshalCheckInterval + time.Second)
	fx.pass()
	_, after := fx.state()
	if after.QuietChecks != watching.QuietChecks+1 || after.QuietSince == nil {
		t.Fatalf("quiet checks = %d (since %v), want the streak to go on", after.QuietChecks, after.QuietSince)
	}
	if after.Held != 0 {
		t.Fatalf("visible held = %d, want 0", after.Held)
	}
}

// TestHandBackStillWakes pins that a thread's hand-back is never routine: it is
// appended after the routine flag is set, so it wakes the model.
func TestHandBackStillWakes(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})
	fx.pass()
	state, watching := fx.state()
	if len(state.Held) != 1 || state.Held[0].Routine || state.Held[0].Detail != "its thread could not take its question" {
		t.Fatalf("held %+v, want the hand-back loud", state.Held)
	}
	if watching.Held != 1 {
		t.Fatalf("visible held = %d, want the hand-back counted", watching.Held)
	}

	fx.now = fx.now.Add(2 * marshalGather)
	fx.pass()
	fx.settleTurn()
	if _, watching := fx.state(); len(watching.Updates) != 1 {
		t.Fatalf("updates = %+v, want the hand-back told once", watching.Updates)
	}
	if receipts := fx.watchReceipts(session); len(receipts) != 1 {
		t.Fatalf("receipts = %+v, want one prompt", receipts)
	}
}
