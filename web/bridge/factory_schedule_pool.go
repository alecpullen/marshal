package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// The concurrent schedule (spec D1, D2, D3): the per-item loop of a pass runs
// on a bounded pool, and admission keeps the order slots, lanes and pool routes
// are granted in.
//
// # Shared-state audit (plan task 1)
//
// scheduleItem and every controller method it reaches were walked for state
// another goroutine of the pool could touch at the same time. Each field, its
// guard, and whether the pool changes it:
//
//	field                     guard                  note
//	store                     FactoryStore's mu      List/Get/HostSettings lock inside
//	effects                   immutable after wire   factoryEffects.hosts and
//	                                                 hostOrder are written only by
//	                                                 SetPeerHost, before Run calls
//	                                                 Set; fleet slots and each git
//	                                                 mirror carry their own lock
//	hosts, hostOrder          immutable after wire   read only
//	now                       immutable after wire   read only
//	mu                        sync.Mutex             guards pendingSlots, execCancels,
//	                                                 collectCancels, closing
//	pendingSlots              c.mu                   dispatch claims under c.mu
//	execCancels               c.mu                   dispatch writes under c.mu
//	collectCancels            c.mu                   recovery writes under c.mu
//	collectors, active        sync.WaitGroup         WaitGroup
//	ready, closing            c.mu / not written     read only once Run starts
//	tickWait                  immutable after wire   read only
//	beforeExecute,            immutable after wire   test seams, read only
//	afterAdmission,
//	beforeHandOverCreate,
//	queueContextHook
//	pause                     atomic.Pointer           atomic
//	completionProgress        atomic.Bool              atomic
//	retireSweptAt             none, but not touched   written by
//	                                                 retireFinishedCheckouts,
//	                                                 which runs after wg.Wait
//	stuckDir                  immutable after wire   read only
//	selfRestart               immutable after wire   read only
//	obsMu                     sync.Mutex             guards every obs field below
//	obs                       c.obsMu                 observed, last, lastAt,
//	                                                 failing, pauseUntil, logged,
//	                                                 laneWants, partnerWaits,
//	                                                 poolWants, providers,
//	                                                 providerItems,
//	                                                 routeCapacityUntil: every
//	                                                 reader and writer holds
//	                                                 c.obsMu (noteStepWant,
//	                                                 notePartnerWait,
//	                                                 notePoolWant,
//	                                                 clearLaneWant, clearPoolWant,
//	                                                 clearPartnerWait,
//	                                                 observeFor, logItemError,
//	                                                 pauseProvider, Health)
//	tickObs                   c.obsMu                 set and cleared under obsMu;
//	                                                 the pool shares it by item id
//	healthMu                  sync.Mutex             taken alone, and before obsMu
//	health                    c.healthMu              notePassWork, notePassItem,
//	                                                 noteStuckPass, Health
//	health.passItems          c.healthMu              the pool marks an item in
//	                                                 flight and out of flight
//	slotLimit                 immutable after wire   read only
//	capacityMu                sync.Mutex             guards capacities
//	capacities                c.capacityMu            read and written under it
//	hostOrder (hosts)         immutable after wire   read only
//	capacitySource,           immutable after wire   seams, read only
//	memoryAvailable,
//	hostGranted, diskSpace
//	hostWaitsMu               sync.Mutex             guards hostWaits
//	hostWaits                 c.hostWaitsMu          noteHostWait etc.
//	planUsageMu               sync.Mutex             guards planUsage
//	planUsage                 c.planUsageMu          read and written under it
//	workerAsk, workerRequest, immutable after wire   read only
//	workerRefuse,
//	providerSlotProbe
//	projectSettings           immutable after wire   read only
//	planner, pulls,           immutable after wire   read only
//	observeItem
//	hostReachMu               sync.Mutex             guards reach
//	reach                     c.hostReachMu           read and written under it
//
// Two things were found that the pool had to settle and that are not fields:
//
//   - The queue context built once per pass (factoryQueueContext) caches its
//     answers without a lock, because one read used it from one goroutine. The
//     pool feeds the pass from that one context in the loop's own goroutine
//     (the backfill check), and scheduleItem builds its own context per call
//     (factoryLaneFree, factoryNeedView), so no context is shared across
//     goroutines.
//   - The items slice is a snapshot of the journal taken once per pass, and
//     each item is a value the pool hands to exactly one goroutine. Nothing
//     another goroutine could have written is read from it: the journal is
//     re-read (c.store.Get / List) wherever the current record matters.
//
// No new mutex was needed: every map and slice written without a lock that
// scheduleItem reaches already had one, and every order-dependent piece is
// admitted per item or re-read.
//
// One more order-dependent piece turned up on the pool, and it became part of
// admission (spec D2, plan task 1): the lane gate a derivation asks
// (stepGate, inside advanceFactoryGated) and the prepared spawn or resume
// that derivation writes. A prepared lane effect counts as holding the lane
// (spec §3.1, factoryHoldsLane), so two items deriving lane steps at once
// each prepare one and refuse the other's gate — the phantom lane the
// sequential pass never has, because it gates, prepares and dispatches one
// item before it visits the next. scheduleItem therefore waits for its ticket
// before the derivation's gate, as dispatchAdmitted does before its own. The
// prepared effect reaches dispatchAdmitted with the same ticket, where the wait
// is already satisfied (ticket <= next) and the ticket is released exactly
// once, after the reservation or when the goroutine is done.
//
// The items slice the loop hands out is the other piece: it is read-only, and
// each goroutine gets its own value of one item, never the slice another
// goroutine writes.

// factoryScheduleConcurrencyDefault is how many items one pass schedules at a
// time when no project states a value (spec D1). Six overlaps the slow parts
// of a handful of items without spending more forge reads than the prefetch
// already makes a few at a time.
const factoryScheduleConcurrencyDefault = 6

// factoryScheduleConcurrencyMax is the largest pool a project may set. A value
// outside 1..factoryScheduleConcurrencyMax is refused by validation rather
// than clamped: a silently reduced pool is not the setting the operator chose.
const factoryScheduleConcurrencyMax = 32

// factoryAdmissionWait is how long a ticket waits for the tickets below it
// before it is skipped for this pass (spec D2): an item stuck before admission
// delays the items behind it no longer than this, and it may still dispatch
// afterwards, from a later position.
const factoryAdmissionWait = 60 * time.Second

// factoryAdmission orders admission by ticket: an item's ticket is its index in
// factoryScheduleOrder, and the admission section of dispatch waits until every
// lower ticket has passed or released (spec D2).
//
// A ticket passes when its item reaches admission and finishes the reservation
// (release), and is released when its item returns without reaching admission
// (the pool worker releases it after scheduleItem returns). release is
// idempotent. A ticket a slow lower item held past factoryAdmissionWait is
// skipped for this pass: every lower ticket is marked done and the item may
// dispatch from a later position.
type factoryAdmission struct {
	mu   sync.Mutex
	cond *sync.Cond
	// next is the lowest ticket not yet passed.
	next int
	// done holds the tickets passed or released out of order.
	done map[int]bool
}

// newFactoryAdmission builds an empty admission order: ticket 0 is next.
func newFactoryAdmission() *factoryAdmission {
	a := &factoryAdmission{done: map[int]bool{}}
	a.cond = sync.NewCond(&a.mu)
	return a
}

// wait blocks until this ticket is admitted: every lower ticket has passed or
// released. blocked is the wait; it returns skipped = true when max elapsed
// first and the tickets below this one were skipped for the pass, and false
// when the ticket is admitted (or the context ended, which admits nothing and
// skips nothing).
//
// A watcher goroutine broadcasts on the context ending and, at max, marks the
// tickets below this one as done and broadcasts. The log line names the item
// the item context carries, and the ticket.
func (a *factoryAdmission) wait(ctx context.Context, ticket int, max time.Duration) (skipped bool) {
	if a == nil || ctx == nil {
		return false
	}
	if max <= 0 {
		max = factoryAdmissionWait
	}
	skipped = func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		if ticket <= a.next || ctx.Err() != nil {
			// Already admitted (a ticket with a lower number than next passed
			// or was released), or the pass's context ended: nothing waits.
			return false
		}
		stop := make(chan struct{})
		expired := false
		go func() {
			timer := time.NewTimer(max)
			defer timer.Stop()
			select {
			case <-stop:
			case <-timer.C:
				a.mu.Lock()
				if !expired && ticket > a.next && ctx.Err() == nil {
					// The item below this ticket did not reach admission in
					// time: every ticket below this one is skipped for this
					// pass, so this item may dispatch from a later position.
					expired = true
					a.skipLocked(ticket)
				}
				a.mu.Unlock()
			case <-ctx.Done():
				a.mu.Lock()
				a.cond.Broadcast()
				a.mu.Unlock()
			}
		}()
		for ticket > a.next && ctx.Err() == nil && !expired {
			a.cond.Wait()
		}
		close(stop)
		return expired
	}()
	if skipped {
		slog.Default().Warn("webbridge: factory admission skipped a slow item",
			"item", admissionItemFrom(ctx), "ticket", ticket)
	}
	return skipped
}

// release marks one ticket as passed: its item reached admission and finished
// the reservation, or it returned without reaching admission. It is idempotent,
// and it advances next past every ticket already done so the items waiting
// behind it are admitted.
func (a *factoryAdmission) release(ticket int) {
	if a == nil || ticket < 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ticket < a.next {
		// Already passed or skipped: a second release is a no-op.
		return
	}
	if a.done == nil {
		a.done = map[int]bool{}
	}
	a.done[ticket] = true
	a.advanceLocked()
	a.cond.Broadcast()
}

// skipLocked marks every ticket below ticket as done, so the items waiting
// behind a slow item are admitted for this pass. a.mu is held.
func (a *factoryAdmission) skipLocked(ticket int) {
	if a.done == nil {
		a.done = map[int]bool{}
	}
	for t := a.next; t < ticket; t++ {
		a.done[t] = true
	}
	a.advanceLocked()
	a.cond.Broadcast()
}

// advanceLocked moves next past every ticket already done, deleting the
// entries as it goes. a.mu is held.
func (a *factoryAdmission) advanceLocked() {
	for a.done[a.next] {
		delete(a.done, a.next)
		a.next++
	}
}

// admissionTicketKey is the context key the admission ticket travels under.
type admissionTicketKey struct{}

// admissionTicket is what the context carries: the admission order and the
// ticket of one item's step in this pass.
type admissionTicket struct {
	a      *factoryAdmission
	ticket int
}

// withAdmissionTicket returns a context carrying the admission ticket a step
// must wait for before it takes a slot, a lane or a pool route.
func withAdmissionTicket(ctx context.Context, a *factoryAdmission, ticket int) context.Context {
	if a == nil || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, admissionTicketKey{}, admissionTicket{a: a, ticket: ticket})
}

// admissionFrom answers the admission order and ticket a context carries, and
// false when it carries none: a path that is not the pool's scheduler (a
// person's command, a recovery pass, a test's direct dispatch) waits for
// nothing and is admitted at once.
func admissionFrom(ctx context.Context) (*factoryAdmission, int, bool) {
	if ctx == nil {
		return nil, 0, false
	}
	t, ok := ctx.Value(admissionTicketKey{}).(admissionTicket)
	if !ok || t.a == nil {
		return nil, 0, false
	}
	return t.a, t.ticket, true
}

// admissionItemKey is the context key the item's id travels under, beside the
// ticket: the ticket orders admission, the id only names the item in the log
// line a skipped ticket writes.
type admissionItemKey struct{}

// withAdmissionItem returns a context naming the item whose step it is, so a
// ticket skipped after factoryAdmissionWait says which item was slow.
func withAdmissionItem(ctx context.Context, itemID string) context.Context {
	if itemID == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, admissionItemKey{}, itemID)
}

// admissionItemFrom answers the item id a context names, or "" when it names
// none.
func admissionItemFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(admissionItemKey{}).(string)
	return id
}

// schedulePass visits every item a pass schedules, in the order of spec §3.2,
// on up to scheduleConcurrency goroutines (spec D1), with admission keeping
// the order slots, lanes and pool routes are granted in (spec D2).
//
// Each item a pass schedules is handled by exactly one goroutine, and the
// pool is bounded: the feeding loop holds a token of the semaphore for each
// goroutine it starts, so a pass never has more items in flight than the
// pool. An item the backfill lane owns is left for the backfill pass, exactly
// as the sequential loop left it: the check is made in the feeding loop, in
// the order the pass visits items in.
//
// The context's cancellation stops feeding new items and waits for the ones
// in flight (spec D4): the goroutines run their steps to completion and the
// pass waits for them before it reports the context's error.
func (c *FactoryController) schedulePass(ctx context.Context, queue *factoryQueueContext, order []FactoryItem) error {
	n := c.scheduleConcurrency()
	if n <= 1 {
		// One goroutine is the pass the scheduler always ran: inline, with no
		// goroutines and no admission to wait on, so tracebacks and the
		// single-tick tests see exactly what they saw before (spec D1).
		return c.scheduleSequential(ctx, queue, order)
	}
	adm := newFactoryAdmission()
	sem := make(chan struct{}, n)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
feed:
	for ticket, item := range order {
		if ctx.Err() != nil {
			break
		}
		if queue.backfillEligible(item) {
			// An approved item with every need met and no holder is the
			// backfill lane's work: the normal pass leaves it queued, and
			// the backfill pass starts it only while capacity sits idle,
			// journaling why (idle-slot backfill spec D1, D3). No token is
			// taken for it, and its ticket is released here: the item returns
			// from the pass without reaching admission (spec D2), and every
			// ticket above it would otherwise wait out factoryAdmissionWait
			// for a ticket no goroutine ever holds.
			adm.release(ticket)
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break feed
		}
		wg.Add(1)
		go func(ticket int, item FactoryItem) {
			// Every path out of the item gives back its token, its ticket
			// and its place in the pass's work, and a panic is this item's
			// error rather than the process's: the pass-level recover does
			// not cover a goroutine of its own, and a panic in one item
			// must not crash the bridge.
			defer func() {
				if r := recover(); r != nil {
					err := fmt.Errorf("item %s panicked: %v", item.ID, r)
					slog.Default().Error("webbridge: factory schedule item panicked",
						"item", item.ID, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
				}
			}()
			defer wg.Done()
			defer func() { <-sem }()
			// The ticket is released when the goroutine is done, which is
			// idempotent: an item that reached admission already released it
			// right after its reservation, and one that returned before
			// admission releases it here. Either way the items behind it are
			// admitted once this item's step is over.
			defer adm.release(ticket)
			defer c.notePassItem(item.ID, false)
			c.notePassItem(item.ID, true)
			itemCtx := withAdmissionItem(withAdmissionTicket(ctx, adm, ticket), item.ID)
			if err := c.passTimed("schedule item "+item.ID, func() error { return c.scheduleItem(itemCtx, item) }); err != nil {
				// Losing a write to another observer of the same item — the
				// ready monitor watching its pull request, a completion, a
				// person's command — is not this tick's failure, exactly as
				// in the sequential pass.
				if errors.Is(err, ErrFactoryConflict) {
					return
				}
				if ctx.Err() != nil {
					// The pass's context ended: the pass reports it once it
					// has waited for the items in flight (spec D4).
					return
				}
				c.logItemError(item.ID, err)
				mu.Lock()
				errs = append(errs, fmt.Errorf("item %s: %w", item.ID, err))
				mu.Unlock()
			}
		}(ticket, item)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(errs...)
}

// scheduleSequential is the pass with a pool of one: the loop the scheduler
// always ran, inline and in order, with no goroutines and no admission to
// wait on (spec D1). It is the off switch the setting gives a host.
func (c *FactoryController) scheduleSequential(ctx context.Context, queue *factoryQueueContext, order []FactoryItem) error {
	var itemErrs []error
	for _, item := range order {
		// Named for the stuck-pass warning (factory_health.go): a pass held
		// on one item says which, so a person reading the log knows where
		// it stopped. No lock is held here.
		c.notePassWork("schedule item " + item.ID)
		if queue.backfillEligible(item) {
			// An approved item with every need met and no holder is the
			// backfill lane's work: the normal pass leaves it queued, and
			// the backfill pass below starts it only while capacity sits
			// idle, journaling why (idle-slot backfill spec D1, D3).
			continue
		}
		c.notePassItem(item.ID, true)
		err := c.passTimed("schedule item "+item.ID, func() error { return c.scheduleItem(ctx, item) })
		c.notePassItem(item.ID, false)
		if err != nil {
			// Losing a write to another observer of the same item — the
			// ready monitor watching its pull request, a completion, a
			// person's command — is not this tick's failure. The winner's
			// journal entry is the truth, the item is revisited next pass,
			// and the items behind it must still be scheduled (spec §3.2).
			// The closure pass above tolerates the same conflict for the
			// same reason.
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			// Any other failure is this item's: the items behind it are
			// still scheduled, and the tick reports every one it met, so one
			// item that cannot advance does not starve the rest.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.logItemError(item.ID, err)
			itemErrs = append(itemErrs, fmt.Errorf("item %s: %w", item.ID, err))
		}
	}
	return errors.Join(itemErrs...)
}

// scheduleConcurrency is how many items one pass schedules at a time: the
// host's factory default when the host's default project states one, else
// factoryScheduleConcurrencyDefault (spec D1).
//
// The host-level pool size is read through the controller's project settings
// seam, which answers a project's settings for a root: the host's default
// project is the project its factory items belong to. A controller with no
// seam, no items, or a project that states nothing keeps the constant
// default, so a host with no setting schedules exactly as it did before.
func (c *FactoryController) scheduleConcurrency() int {
	if c == nil || c.projectSettings == nil || c.store == nil {
		return factoryScheduleConcurrencyDefault
	}
	for _, item := range c.store.List() {
		if item.ProjectRoot == "" {
			continue
		}
		ps, ok := c.projectSettings(item.ProjectRoot)
		if ok && ps.FactoryDefaults != nil {
			if n := ps.FactoryDefaults.ScheduleConcurrency; n >= 1 && n <= factoryScheduleConcurrencyMax {
				return n
			}
		}
		// The first project the host's items belong to is the host's default
		// project: a project that states nothing keeps the documented default,
		// and the next item's project does not override it.
		break
	}
	return factoryScheduleConcurrencyDefault
}
