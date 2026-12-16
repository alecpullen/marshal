//go:build linux || darwin || freebsd || openbsd || dragonfly || netbsd || solaris

package bridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// poolAcceptanceServer is one fixture provider server of the acceptance run:
// it counts the inference requests it serves at once, so the run asserts the
// primary server's maximum simultaneous requests.
type poolAcceptanceServer struct {
	mu       sync.Mutex
	active   int
	peak     int
	answered int
	release  map[string]chan struct{}
	entered  map[string]bool
}

func newPoolAcceptanceServer() *poolAcceptanceServer {
	return &poolAcceptanceServer{
		release: map[string]chan struct{}{},
		entered: map[string]bool{},
	}
}

// channel is the turn's release, closed once by the test when the turn
// finishes.
func (s *poolAcceptanceServer) channel(id string) chan struct{} {
	ch, ok := s.release[id]
	if !ok {
		ch = make(chan struct{})
		s.release[id] = ch
	}
	return ch
}

// Release finishes a turn the adapter is holding open.
func (s *poolAcceptanceServer) Release(id string) {
	s.mu.Lock()
	ch := s.channel(id)
	s.mu.Unlock()
	select {
	case <-ch:
	default:
		close(ch)
	}
}

// Entered reports whether a turn reached this server.
func (s *poolAcceptanceServer) Entered(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entered[id]
}

// Peak is the most requests this server served at once.
func (s *poolAcceptanceServer) Peak() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak
}

func (s *poolAcceptanceServer) begin(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entered[id] = true
	s.active++
	s.answered++
	if s.active > s.peak {
		s.peak = s.active
	}
	if s.release[id] == nil {
		s.release[id] = make(chan struct{})
	}
}

// served is the number of requests the server answered so far.
func (s *poolAcceptanceServer) served() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answered
}

func (s *poolAcceptanceServer) finish(id string) {
	s.mu.Lock()
	s.active--
	s.mu.Unlock()
}

// poolAcceptanceGate leases one request slot per in-flight inference request
// from the shared slot lease state, as the provider transport does: the same
// lock-file namespace providerProfileInFlight reads.
type poolAcceptanceGate struct {
	dir   string
	slots int
}

func (g *poolAcceptanceGate) take(ctx context.Context) (func(), error) {
	if g == nil || g.slots <= 0 {
		return func() {}, nil
	}
	for {
		for n := 0; n < g.slots; n++ {
			file, err := os.OpenFile(filepath.Join(g.dir, fmt.Sprintf("slot-%d.lock", n)), os.O_RDWR, 0o600)
			if err != nil {
				return nil, err
			}
			if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				_ = file.Close()
				continue
			}
			once := sync.Once{}
			return func() {
				once.Do(func() {
					_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
					_ = file.Close()
				})
			}, nil
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// poolAcceptanceEffects is the acceptance run's provider transport: each
// implement turn leases one of its profile's request slots from the shared
// slot lease state, holds the slot while the turn is in flight, and counts
// the request at the fixture server of the route it was admitted on. It is a
// fixture: no provider credential and no paid account is used.
type poolAcceptanceEffects struct {
	mu      sync.Mutex
	obs     FactoryObservation
	servers map[string]*poolAcceptanceServer // provider → fixture server
	gates   map[string]*poolAcceptanceGate    // provider → request slots
	hold    map[string]bool                  // turn ids held open at the server
	refuse  map[string]string                // turn ids a capacity code refuses
	tools   map[string]bool                  // turn ids that perform a tool call before the refusal
	// nodes is each turn's transcript stack depth: a completed tool action
	// adds a node, which is what the bridge reads to tell a progressed
	// refusal from a refused first call (factoryProviderTurnProgressed).
	nodes map[string]int
}

func newPoolAcceptanceEffects() *poolAcceptanceEffects {
	return &poolAcceptanceEffects{
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
		servers: map[string]*poolAcceptanceServer{},
		gates:   map[string]*poolAcceptanceGate{},
		hold:    map[string]bool{},
		refuse:  map[string]string{},
		tools:   map[string]bool{},
		nodes:   map[string]int{},
	}
}

func (f *poolAcceptanceEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

// toolCall records the tool action a turn performed: a completed tool call is
// one more node of the turn's transcript stack.
func (f *poolAcceptanceEffects) toolCall(id string) {
	f.mu.Lock()
	f.nodes[id]++
	f.mu.Unlock()
}

// stackNodes is the turn's transcript stack depth, read as the worker reads it
// before the provider is asked again.
func (f *poolAcceptanceEffects) stackNodes(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nodes[id]
}

// progressed reports whether the refused turn did tool work before the
// refusal, by the comparison factoryProviderTurnProgressed makes: the stack
// after the failure holds more nodes than the pre-turn read.
func (f *poolAcceptanceEffects) progressed(before int, id string) bool {
	return f.stackNodes(id) > before
}

func (f *poolAcceptanceEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if e.Kind != "implement" {
		return out, nil
	}
	profile := ""
	if e.PoolRoute != nil {
		profile, _, _ = parseBridgeModelRef(e.PoolRoute.Model)
	}
	f.mu.Lock()
	server, gate := f.servers[profile], f.gates[profile]
	hold := f.hold[e.ID]
	code, refusing := f.refuse[e.ID]
	toolWork := f.tools[e.ID]
	f.mu.Unlock()
	// The turn's transcript stack before the provider is asked: the worker
	// reads it to tell a progressed refusal from a refused first call.
	before := f.stackNodes(e.ID)
	if refusing && toolWork {
		// The turn performs a tool call before its provider refuses it: the
		// completed tool action is one more node of its transcript stack.
		f.toolCall(e.ID)
	}
	// The request slot the provider transport holds while the exchange is in
	// flight: a slot another request already holds is waited for.
	release, err := gate.take(ctx)
	if err != nil {
		return out, err
	}
	if server != nil {
		server.begin(e.ID)
	}
	defer func() {
		if server != nil {
			server.finish(e.ID)
		}
		release()
	}()
	if refusing {
		// The provider profile refused the turn with its configured capacity
		// code: the route is temporarily unavailable, not the provider paused.
		// Progressed is read from the transcript stack's nodes, never set by
		// the test.
		return out, &FactoryProviderCapacityError{Provider: profile, Code: code, Progressed: f.progressed(before, e.ID), Cause: errors.New("HTTP 429")}
	}
	if hold && server != nil {
		// The request is in flight while the test keeps the turn open.
		server.mu.Lock()
		ch := server.channelLocked(e.ID)
		server.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
	head := "head-" + item.ID
	out.HeadSHA, out.TreeSHA = head, "tree"
	out.Report = scheduleCompleteReport(e, head)
	return out, nil
}

// childRequest is a delegated child's own inference request while its parent
// turn holds a route reservation: it leases a request slot of the same profile
// from the same shared slot lease state the worker processes use, and counts
// at the profile's fixture server exactly as a parent turn's request does.
func (f *poolAcceptanceEffects) childRequest(ctx context.Context, profile, id string) error {
	f.mu.Lock()
	server, gate := f.servers[profile], f.gates[profile]
	f.mu.Unlock()
	release, err := gate.take(ctx)
	if err != nil {
		return err
	}
	if server != nil {
		server.begin(id)
	}
	defer func() {
		if server != nil {
			server.finish(id)
		}
		release()
	}()
	return nil
}

func (s *poolAcceptanceServer) channelLocked(id string) chan struct{} {
	ch, ok := s.release[id]
	if !ok {
		ch = make(chan struct{})
		s.release[id] = ch
	}
	return ch
}

// TestFactoryProviderPoolAcceptanceRun drives the pilot end to end on fixture
// servers and fake state: twelve lanes, eight primary turns holding the primary
// server at once, four overflow turns on the second provider, a later primary
// backfill and an injected capacity limit. It asserts the primary server's
// maximum simultaneous requests is eight and that saturation raises no Needs
// You items.
func TestFactoryProviderPoolAcceptanceRun(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(filepath.Join(dir, "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := schedulePoolSettings()
	settings.ProviderBudgets = map[string]FactoryProviderBudget{
		"alpha": {Turns: 8, Requests: 8, CapacityErrorCodes: []string{"plan_slots_busy"}},
		"beta":  {Turns: 4},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	stateDir := dir
	alphaDir := filepath.Join(stateDir, providerSlotsSubpath, providerSlotDirName("alpha"))
	if err := ensureProviderSlotDir(alphaDir, 8); err != nil {
		t.Fatalf("prepare the primary slot leases: %v", err)
	}
	fx := newPoolAcceptanceEffects()
	fx.servers["alpha"] = newPoolAcceptanceServer()
	fx.servers["beta"] = newPoolAcceptanceServer()
	fx.gates["alpha"] = &poolAcceptanceGate{dir: alphaDir, slots: 8}
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	items := make([]FactoryItem, 0, 12)
	for n := 0; n < 12; n++ {
		item := schedulePoolItem(t, s, fmt.Sprintf("turn-%02d", n), schedulePoolRoutes(), clock.now())
		items = append(items, item)
	}
	for n, item := range items {
		e := item.Effects[len(item.Effects)-1]
		if n < 8 {
			fx.hold[e.ID] = true
		}
	}
	for _, item := range items {
		stored := getItem(t, s, item.ID)
		e := stored.Effects[len(stored.Effects)-1]
		if err := c.dispatch(context.Background(), stored, e); err != nil {
			t.Fatalf("dispatch %s: %v", item.ID, err)
		}
	}
	for n, item := range items {
		fx.servers["alpha"].mu.Lock()
		var entered bool
		if fx.hold[item.Effects[len(item.Effects)-1].ID] {
			entered = fx.servers["alpha"].entered[item.Effects[len(item.Effects)-1].ID]
		}
		fx.servers["alpha"].mu.Unlock()
		if n < 8 && !entered {
			t.Fatalf("primary turn %d never reached the primary server", n)
		}
	}
	waitFor(t, 5*time.Second, "the eight primary turns to reach the primary server", func() bool {
		return fx.servers["alpha"].served() >= 8
	})
	if peak := fx.servers["alpha"].Peak(); peak != 8 {
		t.Fatalf("the primary server's maximum simultaneous requests is %d, want 8", peak)
	}
	// The live count is read from the shared slot lease state, not inferred
	// from turns.
	fleet := &Fleet{stateDir: stateDir}
	if live, ok := fleet.providerProfileInFlight("alpha", 8); !ok || live != 8 {
		t.Fatalf("the lease state reports %d in flight (%v), want 8", live, ok)
	}
	// Four overflow turns ran on the overflow server, and no item asks the
	// person anything: saturation is a queue wait, never a Needs You item.
	// The four overflow turns settle on the second provider.
	waitFor(t, 5*time.Second, "the overflow turns to settle", func() bool {
		settled := 0
		for n := 8; n < 12; n++ {
			stored := getItem(t, s, items[n].ID)
			if stored.Effects[len(stored.Effects)-1].Status == "completed" {
				settled++
			}
		}
		return settled == 4
	})
	for n, item := range items {
		stored := getItem(t, s, item.ID)
		if stored.Decision != nil {
			t.Fatalf("turn %d raised a Needs You decision under saturation: %+v", n, stored.Decision)
		}
		e := stored.Effects[len(stored.Effects)-1]
		if n >= 8 {
			if e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" {
				t.Fatalf("turn %d is %s on %+v, want the overflow beta/model", n, e.Status, e.PoolRoute)
			}
			if e.Status != "completed" {
				t.Fatalf("overflow turn %d is %s, want it settled on the overflow", n, e.Status)
			}
		} else if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "alpha/model" {
			t.Fatalf("primary turn %d is %s on %+v, want it in flight on alpha/model", n, e.Status, e.PoolRoute)
		}
	}

	// A delegated child's own inference request shares the profile's eight
	// request slots: it waits while all eight primary turns hold theirs, and
	// the first released slot lets it run, so the primary server never served
	// more than eight requests at once.
	childCtx, cancelChild := context.WithCancel(context.Background())
	defer cancelChild()
	childDone := make(chan error, 1)
	go func() { childDone <- fx.childRequest(childCtx, "alpha", "child-1") }()

	// A later primary backfill: one primary turn settles, its slot frees, and
	// a fresh item takes the primary route.
	first := getItem(t, s, items[0].ID)
	fx.servers["alpha"].Release(first.Effects[len(first.Effects)-1].ID)
	waitFor(t, 5*time.Second, "the primary turn to settle", func() bool {
		return getItem(t, s, first.ID).Effects[len(first.Effects)-1].Status == "completed"
	})
	// The child's request leased the slot that turn released, and the primary
	// server's maximum simultaneous requests stayed eight: the slot it took was
	// the freed one, never a ninth.
	select {
	case err := <-childDone:
		if err != nil {
			t.Fatalf("the child's request: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the delegated child's request never leased the released slot")
	}
	if !fx.servers["alpha"].Entered("child-1") {
		t.Fatal("the child's request never reached the primary server")
	}
	if peak := fx.servers["alpha"].Peak(); peak != 8 {
		t.Fatalf("the primary server's maximum simultaneous requests is %d with the child's request, want 8", peak)
	}
	extra := schedulePoolItem(t, s, "turn-extra", schedulePoolRoutes(), clock.now())
	stored := getItem(t, s, extra.ID)
	if err := c.dispatch(context.Background(), stored, stored.Effects[len(stored.Effects)-1]); err != nil {
		t.Fatalf("dispatch the backfill: %v", err)
	}
	backfilled := getItem(t, s, extra.ID)
	be := backfilled.Effects[len(backfilled.Effects)-1]
	if be.Status != "dispatched" || be.PoolRoute == nil || be.PoolRoute.Model != "alpha/model" {
		t.Fatalf("the backfilled turn is %s on %+v, want the primary alpha/model", be.Status, be.PoolRoute)
	}
	if peak := fx.servers["alpha"].Peak(); peak != 8 {
		t.Fatalf("the primary server's maximum simultaneous requests is %d after the backfill, want 8", peak)
	}

	// An injected provider limit on a turn that did tool work: the route is
	// held for its capacity wait, the turn keeps its round and is parked, and
	// nothing asks the person.
	fx.servers["alpha"].Release(be.ID)
	waitFor(t, 5*time.Second, "the backfilled turn to settle", func() bool {
		return getItem(t, s, extra.ID).Effects[len(extra.Effects)-1].Status == "completed"
	})
	injected := schedulePoolItem(t, s, "turn-injected", schedulePoolRoutes(), clock.now())
	ie := injected.Effects[len(injected.Effects)-1]
	fx.refuse[ie.ID] = "plan_slots_busy"
	// The turn performs a tool call before its provider refuses it: a completed
	// tool action adds a node to the turn's transcript stack, which is what the
	// bridge reads to tell a progressed refusal from a refused first call —
	// so the refusal is parked with its round and the route held.
	fx.tools[ie.ID] = true
	stored = getItem(t, s, injected.ID)
	if err := c.dispatch(context.Background(), stored, stored.Effects[len(stored.Effects)-1]); err != nil {
		t.Fatalf("dispatch the injected capacity refusal: %v", err)
	}
	waitFor(t, 5*time.Second, "the injected capacity refusal to settle", func() bool {
		return scheduleHasHistory(getItem(t, s, injected.ID), factoryEventProviderCapacity)
	})
	// The turn's tool call is on its transcript stack, which is what made the
	// refusal a progressed one rather than a refused first call.
	if got := fx.stackNodes(ie.ID); got != 1 {
		t.Fatalf("the injected turn's transcript stack holds %d nodes, want 1 tool call", got)
	}
	refused := getItem(t, s, injected.ID)
	if refused.Decision != nil {
		t.Fatalf("the injected capacity limit raised a Needs You decision: %+v", refused.Decision)
	}
	if len(refused.Rounds) != 1 {
		t.Fatalf("the injected capacity limit moved the round: %+v", refused.Rounds)
	}
	if until, held := c.providerRouteUnavailable("alpha"); !held || !until.After(clock.at) {
		t.Fatalf("alpha's route is held until %v (%v), want it held past %v", until, held, clock.at)
	}
	for n, item := range append(items, extra) {
		if got := getItem(t, s, item.ID); got.Decision != nil {
			t.Fatalf("item %d raised a Needs You decision: %+v", n, got.Decision)
		}
	}
}
