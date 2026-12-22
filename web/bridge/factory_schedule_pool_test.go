package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The concurrent schedule (spec D1, D2, D3): the admission order that keeps
// slots, lanes and pool routes granted in the order of the sequential pass, and
// the bounded pool the per-item loop runs on.

// TestAdmissionOrdersTickets proves the admission section of dispatch waits
// for the tickets below it (spec D2): an item behind another is admitted only
// once the lower ticket has passed.
func TestAdmissionOrdersTickets(t *testing.T) {
	adm := newFactoryAdmission()
	admitted := make(chan int, 4)
	for _, ticket := range []int{2, 1} {
		go func(ticket int) {
			if skipped := adm.wait(context.Background(), ticket, 10*time.Second); skipped {
				t.Errorf("ticket %d was skipped, want it admitted in order", ticket)
			}
			admitted <- ticket
			adm.release(ticket)
		}(ticket)
	}
	// No higher ticket is admitted while ticket 0 holds admission.
	select {
	case got := <-admitted:
		t.Fatalf("ticket %d was admitted while ticket 0 held admission", got)
	case <-time.After(50 * time.Millisecond):
	}
	adm.release(0)
	if got := <-admitted; got != 1 {
		t.Fatalf("ticket %d was admitted first, want ticket 1", got)
	}
	if got := <-admitted; got != 2 {
		t.Fatalf("ticket %d was admitted second, want ticket 2", got)
	}
}

// TestAdmissionReleaseOutOfOrder proves a release out of order is remembered:
// a higher ticket that releases first does not move the order past the lower
// ticket that is still waiting, and the order skips it as soon as the lower
// one releases.
func TestAdmissionReleaseOutOfOrder(t *testing.T) {
	adm := newFactoryAdmission()
	adm.release(1)
	// The release is remembered, and ticket 0 is still next.
	next := func() int {
		adm.mu.Lock()
		defer adm.mu.Unlock()
		return adm.next
	}
	if got := next(); got != 0 {
		t.Fatalf("next ticket is %d after ticket 1 released out of order, want 0", got)
	}
	// Releasing a ticket twice is a no-op, and it never moves the order.
	adm.release(1)
	if got := next(); got != 0 {
		t.Fatalf("next ticket is %d after a repeated release, want 0", got)
	}
	admitted := make(chan int, 2)
	go func() {
		if skipped := adm.wait(context.Background(), 2, 10*time.Second); skipped {
			t.Errorf("ticket 2 was skipped, want it admitted in order")
		}
		admitted <- 2
	}()
	select {
	case got := <-admitted:
		t.Fatalf("ticket %d was admitted while ticket 0 held admission", got)
	case <-time.After(50 * time.Millisecond):
	}
	// Ticket 0's release moves next past ticket 1's remembered release to 2.
	adm.release(0)
	if got := next(); got != 2 {
		t.Fatalf("next ticket is %d after ticket 0 released, want 2", got)
	}
	if got := <-admitted; got != 2 {
		t.Fatalf("ticket %d was admitted, want ticket 2", got)
	}
}

// TestAdmissionSkipsAfterWait proves a ticket that waits longer than its bound
// is skipped for this pass, that the tickets below it are skipped with it, and
// that the skip is logged with the item and the ticket (spec D2).
func TestAdmissionSkipsAfterWait(t *testing.T) {
	sink := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	adm := newFactoryAdmission()
	// Ticket 0 never releases: ticket 1 waits with a small bound and is
	// skipped after it.
	ctx := withAdmissionItem(context.Background(), "slow")
	if skipped := adm.wait(ctx, 1, 20*time.Millisecond); !skipped {
		t.Fatal("ticket 1 was not skipped after waiting past its bound")
	}
	logged := sink.String()
	if !strings.Contains(logged, "factory admission skipped a slow item") {
		t.Fatalf("the skip was not logged:\n%s", logged)
	}
	if !strings.Contains(logged, "slow") || !strings.Contains(logged, "ticket=1") {
		t.Fatalf("the skip is not named with the item and the ticket:\n%s", logged)
	}
	// Ticket 0 was skipped with it, so ticket 0 waits for nothing now, and
	// ticket 1 is next: it has not passed until it releases.
	if skipped := adm.wait(context.Background(), 0, time.Minute); skipped {
		t.Fatal("ticket 0 waited again after it was skipped")
	}
	adm.release(1)
	// Ticket 2 waits for nothing: the tickets below it are both past.
	if skipped := adm.wait(context.Background(), 2, time.Minute); skipped {
		t.Fatal("ticket 2 waited after both lower tickets were skipped and released")
	}
}

// TestAdmissionContextCancel proves the pass's context ending ends the wait
// without skipping anything: the order stays where it was, so the tickets
// below are not treated as passed by a cancellation.
func TestAdmissionContextCancel(t *testing.T) {
	adm := newFactoryAdmission()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- adm.wait(ctx, 1, time.Minute) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case skipped := <-done:
		if skipped {
			t.Fatal("a cancelled wait was skipped, and skipping is the timeout's alone")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled wait did not return")
	}
	// Ticket 0 is still next: the cancellation skipped nothing.
	adm.release(0)
	if skipped := adm.wait(context.Background(), 1, 50*time.Millisecond); skipped {
		t.Fatal("ticket 1 was skipped after ticket 0 released")
	}
}

// poolProjectRoot is the project the pool tests' items belong to, which is the
// host's default project the controller's settings seam is asked about.
const poolProjectRoot = "/tmp/marshal-pool-test-project"

// poolEffects is the effects double the pool tests use: the lane rig's effects
// with an observation a test can block, and a free-slot count the controller's
// slot gate reads. A lane effect takes a slot from the count, as the fleet's
// spawn and resume do, so the count falls until the test gives it back.
type poolEffects struct {
	*loopEffects
	// observe, when set, answers the observation instead of the rig's: it can
	// block, so a test proves the pass overlaps the items' slow parts.
	observe func(ctx context.Context, i FactoryItem) (FactoryObservation, error)
	// free is how many agent slots the host has free now.
	free atomic.Int64
}

func (f *poolEffects) slotFree() bool { return f.free.Load() > 0 }

func (f *poolEffects) slotsAvailable() int { return int(f.free.Load()) }

func (f *poolEffects) Observe(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
	if f.observe != nil {
		return f.observe(ctx, i)
	}
	return f.loopEffects.Observe(ctx, i)
}

func (f *poolEffects) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	if factoryLaneEffects[e.Kind] {
		// A spawn or a resume takes a slot from the host: the worker it
		// starts holds one until the test gives it back.
		f.free.Add(-1)
	}
	return f.loopEffects.Execute(ctx, i, e)
}

// poolRig is the concurrent-schedule fixture: the lane rig with the pool's
// effects behind it, and the controller reading its pool size from the project
// settings seam for the project its items belong to.
type poolRig struct {
	*laneRig
	fx *poolEffects
}

func newPoolRig(t *testing.T, lanes, slots, concurrency int) *poolRig {
	t.Helper()
	r := newLaneRig(t, lanes)
	fx := &poolEffects{loopEffects: r.f}
	fx.free.Store(int64(slots))
	r.c.effects = fx
	r.c.SetProjectSettings(func(root string) (ProjectSettings, bool) {
		if root != poolProjectRoot {
			return ProjectSettings{}, false
		}
		return ProjectSettings{FactoryDefaults: &FactoryDefaults{ScheduleConcurrency: concurrency}}, true
	})
	return &poolRig{laneRig: r, fx: fx}
}

// poolItem creates one approved item in the pool's project, so the controller's
// settings seam answers the pool size for it, and reshapes it.
func poolItem(t *testing.T, c *FactoryController, s *FactoryStore, name string, at time.Time, shape func(*FactoryItem)) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.ProjectRoot = poolProjectRoot
	item, err := s.Create(req, at)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	approved, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "approve-" + name, Kind: "approve", ExpectedVersion: item.Version})
	if err != nil {
		t.Fatalf("approve %s: %v", name, err)
	}
	shaped, err := s.Update(approved.ID, "shape-"+name, approved.Version, json.RawMessage(`{"shape":"`+name+`"}`), func(dst *FactoryItem) error {
		dst.Grants = append(dst.Grants, FactoryGrant{ID: "schedule-rounds-" + name, Reason: "test fixture", AdditionalRounds: 3, At: at})
		shape(dst)
		return nil
	}, at)
	if err != nil {
		t.Fatalf("shape %s: %v", name, err)
	}
	return shaped
}

// runSchedulePass runs the scheduler's loop over the journal as it stands, the
// same loop tick runs, without the observation prefetch that would overlap the
// slow reads before the loop is reached.
func runSchedulePass(t *testing.T, c *FactoryController) error {
	t.Helper()
	items := c.store.List()
	return c.schedulePass(context.Background(), c.queueContextFor(items), factoryScheduleOrder(items))
}

// TestPoolOverlapsSlowItem proves the per-item loop runs on the bounded pool
// (spec D1): six items whose observation blocks for a second each finish the
// pass in about a second, not about six, and every one of them still makes
// its step.
func TestPoolOverlapsSlowItem(t *testing.T) {
	r := newPoolRig(t, 6, 12, factoryScheduleConcurrencyDefault)
	r.fx.observe = func(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
		time.Sleep(time.Second)
		return r.f.Observe(ctx, i)
	}
	for n := 0; n < 6; n++ {
		poolItem(t, r.c, r.s, fmt.Sprintf("item-%d", n), r.clock.advance(time.Minute), scheduleLiveImplementer)
	}
	start := time.Now()
	if err := runSchedulePass(t, r.c); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 4*time.Second {
		t.Fatalf("the pass took %s, want about a second: the pool did not overlap the slow observations", elapsed.Round(time.Millisecond))
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("the pass took %s, want about a second: the slow observations did not run", elapsed.Round(time.Millisecond))
	}
	// Every item still made its own step: each one's implement was sent.
	for _, item := range r.s.List() {
		last := lastEffectOf(t, r.s, item.ID)
		if last.Kind != "implement" || last.Status == "prepared" {
			t.Fatalf("%s: newest effect is %s/%s, want its implement sent", item.Title, last.Kind, last.Status)
		}
	}
}

// TestPoolKeepsPriorityForLastSlot proves admission keeps the order slots and
// lanes are granted in (spec D2): with one agent slot free, a high-priority
// item ordered first but slow before admission gets that slot, even though a
// normal-priority item reached the admission section before it.
func TestPoolKeepsPriorityForLastSlot(t *testing.T) {
	r := newPoolRig(t, 2, 1, factoryScheduleConcurrencyDefault)
	high := poolItem(t, r.c, r.s, "high", r.clock.advance(time.Minute), func(dst *FactoryItem) {
		scheduleParkedImplementer(dst)
		dst.Priority = "high"
	})
	normal := poolItem(t, r.c, r.s, "normal", r.clock.advance(time.Minute), scheduleParkedImplementer)
	// The high item is slow before admission and the normal one is fast, so
	// the normal item reaches its gate first.
	normalReached := make(chan struct{}, 1)
	r.fx.observe = func(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
		if i.ID == high.ID {
			<-normalReached
		} else {
			normalReached <- struct{}{}
		}
		return r.f.Observe(ctx, i)
	}
	order := factoryScheduleOrder(r.s.List())
	if len(order) != 2 || order[0].ID != high.ID {
		t.Fatalf("the schedule order is not the high item first: %d items", len(order))
	}
	if err := runSchedulePass(t, r.c); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	highLast := lastEffectOf(t, r.s, high.ID)
	if highLast.Kind != "resume" || highLast.Status == "prepared" {
		t.Fatalf("the high item's resume is %s, want it dispatched with the one free slot", highLast.Status)
	}
	normalLast := lastEffectOf(t, r.s, normal.ID)
	if normalLast.Kind != "resume" || normalLast.Status != "prepared" {
		t.Fatalf("the normal item's resume is %s, want it left prepared for a slot", normalLast.Status)
	}
}

// TestPoolConcurrencyOneIsSequential proves scheduleConcurrency = 1 is the pass
// the scheduler always ran (spec D1): the items' observations run one at a
// time, inline and in order, and every item still makes its step.
func TestPoolConcurrencyOneIsSequential(t *testing.T) {
	r := newPoolRig(t, 6, 12, 1)
	var inFlight, most atomic.Int64
	r.fx.observe = func(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
		n := inFlight.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)
		return r.f.Observe(ctx, i)
	}
	for n := 0; n < 4; n++ {
		poolItem(t, r.c, r.s, fmt.Sprintf("item-%d", n), r.clock.advance(time.Minute), scheduleLiveImplementer)
	}
	if got := r.c.scheduleConcurrency(); got != 1 {
		t.Fatalf("scheduleConcurrency = %d, want the project's one", got)
	}
	if err := runSchedulePass(t, r.c); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	if got := most.Load(); got != 1 {
		t.Fatalf("%d observations ran at once, want one: the off switch is sequential", got)
	}
	for _, item := range r.s.List() {
		last := lastEffectOf(t, r.s, item.ID)
		if last.Kind != "implement" || last.Status == "prepared" {
			t.Fatalf("%s: newest effect is %s/%s, want its implement sent", item.Title, last.Kind, last.Status)
		}
	}
}

// TestPoolPanicIsItemError proves a panic in one item's goroutine is that
// item's error and not the process's: the other items still make their steps,
// the ticket is released so the pass does not hang, and the pass reports the
// item that panicked (spec D1, D4).
func TestPoolPanicIsItemError(t *testing.T) {
	r := newPoolRig(t, 6, 12, factoryScheduleConcurrencyDefault)
	var panicked FactoryItem
	for n := 0; n < 3; n++ {
		item := poolItem(t, r.c, r.s, fmt.Sprintf("item-%d", n), r.clock.advance(time.Minute), scheduleLiveImplementer)
		if n == 0 {
			panicked = item
		}
	}
	r.fx.observe = func(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
		if i.ID == panicked.ID {
			panic("observation blew up")
		}
		return r.f.Observe(ctx, i)
	}
	done := make(chan error, 1)
	go func() { done <- runSchedulePass(t, r.c) }()
	var err error
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the pass did not return after one item panicked: the ticket was not released")
	}
	if err == nil {
		t.Fatal("the pass reported no error for the item that panicked")
	}
	if !strings.Contains(err.Error(), panicked.ID) || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("the pass reported %v, want the panicked item named", err)
	}
	// The items beside it still made their steps: the panic in one goroutine
	// is that item's error and not the pass's.
	for _, item := range r.s.List() {
		if item.ID == panicked.ID {
			continue
		}
		last := lastEffectOf(t, r.s, item.ID)
		if last.Kind != "implement" || last.Status == "prepared" {
			t.Fatalf("%s: newest effect is %s/%s, want its implement sent", item.Title, last.Kind, last.Status)
		}
	}
}

// TestScheduleConcurrencyValidated proves the pool size is validated rather
// than clamped: zero is the documented default, 1..32 is accepted, and
// anything else is refused (spec D1).
func TestScheduleConcurrencyValidated(t *testing.T) {
	for _, n := range []int{0, 1, 6, factoryScheduleConcurrencyMax} {
		if err := factoryValidateDefaults(&FactoryDefaults{ScheduleConcurrency: n}); err != nil {
			t.Fatalf("scheduleConcurrency %d was refused: %v", n, err)
		}
	}
	for _, n := range []int{-1, factoryScheduleConcurrencyMax + 1, 1000} {
		err := factoryValidateDefaults(&FactoryDefaults{ScheduleConcurrency: n})
		if err == nil {
			t.Fatalf("scheduleConcurrency %d was accepted, want it refused", n)
		}
		if !strings.Contains(err.Error(), "scheduleConcurrency") {
			t.Fatalf("the refusal of %d does not name the field: %v", n, err)
		}
	}
}

// TestPassWorkNamesInFlightItems proves the pass work is a set of the items in
// flight (spec D3): the warning lists them sorted and capped at ten, beside
// the step the pass is in.
func TestPassWorkNamesInFlightItems(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewFactoryController(s, &loopEffects{store: s}, time.Now)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	end := c.beginPass()
	defer end()

	c.notePassWork("step schedule")
	for n := 0; n < factoryPassWorkItems+2; n++ {
		c.notePassItem(fmt.Sprintf("item-%02d", n), true)
	}
	got := c.Health().PassWork
	want := "step schedule (items item-00, item-01, item-02, item-03, item-04, item-05, item-06, item-07, item-08, item-09 and 2 more)"
	if got != want {
		t.Fatalf("pass work = %q\n  want %q", got, want)
	}
	// One item out of flight leaves the rest listed, and none left leaves the
	// step alone.
	c.notePassItem("item-00", false)
	if got := c.Health().PassWork; strings.Contains(got, "item-00,") || strings.HasPrefix(got, "step schedule (items item-00") {
		t.Fatalf("an item out of flight is still listed: %q", got)
	}
	for n := 0; n < factoryPassWorkItems+2; n++ {
		c.notePassItem(fmt.Sprintf("item-%02d", n), false)
	}
	if got := c.Health().PassWork; got != "step schedule" {
		t.Fatalf("pass work = %q with no item in flight, want the step alone", got)
	}
}

// TestPoolPassHoldsItsItemsWhileTheyRun proves the pool marks its items in
// flight for the stuck-pass warning: while an item's step is held, the pass's
// work names it, and it is gone once the step returns (spec D3).
func TestPoolPassHoldsItsItemsWhileTheyRun(t *testing.T) {
	r := newPoolRig(t, 2, 4, factoryScheduleConcurrencyDefault)
	item := poolItem(t, r.c, r.s, "held", r.clock.advance(time.Minute), scheduleLiveImplementer)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	r.fx.observe = func(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
		once.Do(func() { close(entered) })
		<-release
		return r.f.Observe(ctx, i)
	}
	c := r.c
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	end := c.beginPass()
	done := make(chan error, 1)
	go func() { done <- runSchedulePass(t, c) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the item never reached its observation")
	}
	waitFor(t, 10*time.Second, "the item to be named as in flight", func() bool {
		return strings.Contains(c.Health().PassWork, item.ID)
	})
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	waitFor(t, 10*time.Second, "the item to leave the pass's work", func() bool {
		return !strings.Contains(c.Health().PassWork, item.ID)
	})
	end()
}
