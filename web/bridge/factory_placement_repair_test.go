package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// orderedHostLaneEffects is the lane rig's adapter with the order the operator
// listed its hosts in recorded beside the host map: SetPeerHost registers the
// hosts in that order on the adapter a home runs against a daemon.
type orderedHostLaneEffects struct {
	*hostLaneEffects
	order []string
}

func (f *orderedHostLaneEffects) factoryHostOrder() []string { return f.order }

// newOrderedHostLaneRig is a lane rig whose hosts were listed in order, so
// placement's last tie-break reads that order (multi-host factory design H5,
// choice order 3).
func newOrderedHostLaneRig(t *testing.T, lanes map[string]int, order []string) *hostLaneRig {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, HostLanes: lanes}, ""); err != nil {
		t.Fatalf("host lanes: %v", err)
	}
	loop := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	localHost, boxHost, aaaHost := &recordingFactoryHost{}, &recordingFactoryHost{}, &recordingFactoryHost{}
	base := &hostLaneEffects{
		loopEffects: loop,
		hosts: map[string]factoryHost{
			factoryHostLocal: localHost,
			"box":            boxHost,
			"aaa":            aaaHost,
		},
	}
	effects := &orderedHostLaneEffects{hostLaneEffects: base, order: order}
	clock := &scheduleClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	r := &hostLaneRig{
		t: t, s: s, f: base, c: c, clock: clock, caps: map[string]FactoryHostCapacity{},
		hosts: map[string]*recordingFactoryHost{factoryHostLocal: localHost, "box": boxHost, "aaa": aaaHost},
	}
	c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		if report, ok := r.caps[hostID]; ok {
			return report, nil
		}
		available := int64(8 << 30)
		return FactoryHostCapacity{
			Host: hostID, SlotLimit: 6, FreeSlots: 6, DiskKnown: true, FreeDisk: 50 << 30,
			MemoryAvailable: &available,
		}, nil
	}
	c.diskSpace = func(string) (int64, int64, bool) { return 500 << 30, 1000 << 30, true }
	return r
}

// TestOneHostWithHostLanesSchedules is the repair: a one-host factory whose
// settings name hostLanes reads its local host's capacity report and runs
// those lanes, and its host-settings state says the same count the scheduler
// uses (multi-host factory design H6, decision 6).
func TestOneHostWithHostLanesSchedules(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 0, HostLanes: map[string]int{factoryHostLocal: 2}}, ""); err != nil {
		t.Fatalf("host lanes: %v", err)
	}
	loop := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	localHost := &recordingFactoryHost{}
	effects := &hostLaneEffects{
		loopEffects: loop,
		hosts:       map[string]factoryHost{factoryHostLocal: localHost},
	}
	clock := &scheduleClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	reads := 0
	c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		reads++
		available := int64(8 << 30)
		return FactoryHostCapacity{
			Host: hostID, InstanceID: "local-inst", SlotLimit: 8, FreeSlots: 4,
			DiskKnown: true, FreeDisk: 50 << 30, MemoryAvailable: &available,
		}, nil
	}
	c.diskSpace = func(string) (int64, int64, bool) { return 500 << 30, 1000 << 30, true }

	settings, etag, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	// Before the host's report is read, nothing new is placed: the state says
	// the same zero the scheduler counts, and why.
	if state := c.factoryHostSettingsState(settings, etag); state.Effective != 0 || state.EffectiveReason == "" {
		t.Fatalf("state before a capacity report = %+v, want 0 effective lanes and a reason", state)
	}
	if lanes := c.Queue().Lanes; lanes != 0 {
		t.Fatalf("factory lanes before a capacity report = %d, want 0", lanes)
	}

	clock.advance(factoryCapacityPollEvery)
	if err := c.refreshCapacities(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatalf("capacity reads = %d, want 1 (the local host)", reads)
	}
	if lanes := c.Queue().Lanes; lanes != 2 {
		t.Fatalf("factory lanes = %d, want 2 (min of setting 2 and 4 free slots)", lanes)
	}
	if state := c.factoryHostSettingsState(settings, etag); state.Effective != 2 || state.EffectiveReason != "" {
		t.Fatalf("state = %+v, want 2 effective lanes and no reason", state)
	}

	first := queueItem(t, c, s, "first", clock.advance(time.Minute))
	second := queueItem(t, c, s, "second", clock.advance(time.Minute))
	third := queueItem(t, c, s, "third", clock.advance(time.Minute))
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, i := range []FactoryItem{first, second} {
		spawned := false
		for _, e := range c.store.List() {
			if e.ID != i.ID {
				continue
			}
			for _, ef := range e.Effects {
				if ef.Kind == "spawn" {
					spawned = true
				}
			}
		}
		if !spawned {
			t.Fatalf("%s did not take a lane of the local host's two", i.Title)
		}
	}
	waiting := ""
	for _, entry := range c.Queue().Items {
		if entry.ItemID == third.ID {
			waiting = entry.Waiting
		}
	}
	if waiting != factoryWaitLane {
		t.Fatalf("the third item reports %q, want %q", waiting, factoryWaitLane)
	}
}

// TestPlacementPicksTheHostTheOperatorListedFirst is the repair: among
// eligible hosts with equal free lanes and no checkout in common, the host the
// operator listed first is chosen, not the alphabetically first host (design
// H5, choice order 3).
func TestPlacementPicksTheHostTheOperatorListedFirst(t *testing.T) {
	r := newOrderedHostLaneRig(t,
		map[string]int{factoryHostLocal: 1, "box": 2, "aaa": 2},
		[]string{"box", "aaa"},
	)
	root := t.TempDir()
	// The local host lacks the item's project, so the tie is between the two
	// peer hosts; "aaa" is alphabetically first, "box" listed first.
	r.report(factoryHostLocal, 2, []string{"/other"}, nil, "local-inst")
	r.report("box", 2, []string{root}, nil, "box-inst")
	r.report("aaa", 2, []string{root}, nil, "aaa-inst")
	item := r.approve(r.draft("item", root, factoryHostAny, nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" || got.Placement.InstanceID != "box-inst" {
		t.Fatalf("placement = %+v, want box (box-inst): box was listed before aaa with equal free lanes", got.Placement)
	}
}

// TestMoveRefusedForAHostThatDoesNotAdmitTheItem is the repair: an operator's
// move names a host that admits the item — its project registered there, a
// grant covering it, its approved workspace available, a capacity report
// naming it (design H5). A target that lacks the project is refused and says
// what it lacks, and the item stays where it was.
func TestMoveRefusedForAHostThatDoesNotAdmitTheItem(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 4, []string{root}, nil, "local-inst")
	r.report("box", 4, []string{"/other"}, nil, "box-inst")
	r.refresh()

	item := movedItemDraft(t, r, "moving", root, false)
	r.refresh()
	_, err := r.c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "move-ineligible", Kind: "move", ExpectedVersion: item.Version,
		Move: &FactoryMoveCommand{Host: "box"},
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("move to a host lacking the project answered %v, want ErrFactoryConflict", err)
	}
	if !strings.Contains(err.Error(), "project") {
		t.Fatalf("the refusal %q does not name the project the host lacks", err)
	}
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != factoryHostLocal {
		t.Fatalf("the refused move changed the placement: %+v", got.Placement)
	}
	for _, ev := range got.History {
		if ev.Kind == "move" {
			t.Fatalf("the refused move was journalled: %+v", ev)
		}
	}
	for _, call := range r.hosts[factoryHostLocal].calls {
		if call == "Release" {
			t.Fatalf("the refused move asked the old host to release: %v", r.hosts[factoryHostLocal].calls)
		}
	}
}

// TestStaleCapacityLacksNameStaticLacks is the repair: a host whose capacity
// report is stale or unknown admits nothing new, and the lacks the home can
// state without it — the grant and what the host's last answer named — are
// still named beside "capacity" (design H5, decision 3).
func TestStaleCapacityLacksNameStaticLacks(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 4, []string{root}, nil, "local-inst")
	r.report("box", 4, []string{"/other"}, nil, "box-inst")
	r.refresh()

	item := r.draft("item", root, factoryHostAny, nil, true, "")
	r.clock.advance(factoryCapacityTTL + time.Second)

	if lacks := r.c.factoryHostLacks(item, "box"); len(lacks) != 2 || lacks[0] != "project" || lacks[1] != "capacity" {
		t.Fatalf("a stale box lacks %v, want [project capacity] from its last answer", lacks)
	}
	if lacks := r.c.factoryHostLacks(item, factoryHostLocal); len(lacks) != 1 || lacks[0] != "capacity" {
		t.Fatalf("a stale local host with the project registered lacks %v, want [capacity]", lacks)
	}
	if lacks := r.c.factoryHostLacks(item, "nowhere"); len(lacks) != 2 || lacks[0] != "grant" || lacks[1] != "capacity" {
		t.Fatalf("a host the home knows no grant for lacks %v, want [grant capacity]", lacks)
	}

	// A failed read keeps the host's last answer beside the unknown capacity.
	r.report("box", 4, []string{"/other"}, nil, "box-inst")
	r.refresh()
	r.c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		return FactoryHostCapacity{}, ErrFactoryUnreachable
	}
	r.clock.advance(factoryCapacityPollEvery)
	if err := r.c.refreshCapacities(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.c.hostCapacity("box"); ok {
		t.Fatal("a failed capacity read still stands as a fresh report")
	}
	if lacks := r.c.factoryHostLacks(item, "box"); len(lacks) != 2 || lacks[0] != "project" || lacks[1] != "capacity" {
		t.Fatalf("a failed read's box lacks %v, want [project capacity] from its last answer", lacks)
	}
}

// TestSummaryReportsPlacementAndHost is the repair: a list read names the host
// an item was placed on, with its instance identity and when, and the legacy
// field keeps its journal value (design H5, decision 3).
func TestSummaryReportsPlacementAndHost(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 4, []string{root}, nil, "local-inst")
	r.report("box", 4, []string{root}, nil, "box-inst")
	item := r.approve(r.draft("item", root, factoryHostAny, nil, true, ""))
	at := r.clock.advance(time.Minute)
	item = r.shape(item.ID, "placed", func(dst *FactoryItem) {
		dst.Placement = &FactoryPlacement{InstanceID: "box-inst", Name: "box", At: at}
	})

	summary := factorySummarize(r.get(item.ID))
	if summary.HostID != "box" {
		t.Fatalf("the summary's host = %q, want box", summary.HostID)
	}
	if summary.Placement == nil || summary.Placement.Name != "box" || summary.Placement.InstanceID != "box-inst" || !summary.Placement.At.Equal(at) {
		t.Fatalf("the summary's placement = %+v, want box (box-inst) at %v", summary.Placement, at)
	}
	if legacy := r.get(item.ID).HostID; legacy != factoryHostLocal {
		t.Fatalf("the journal's legacy HostID = %q, want local, left as it was", legacy)
	}
}

// TestOneHostHostLanesCapAtTheCeiling is the repair: on a one-host factory
// whose settings name hostLanes above the host's slot ceiling, the lanes read,
// scheduled and reported are the ceiling — the state's own LaneCeiling — never
// the stored setting (multi-host factory design H6, decision 2).
func TestOneHostHostLanesCapAtTheCeiling(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 0, HostLanes: map[string]int{factoryHostLocal: 4}}, ""); err != nil {
		t.Fatalf("host lanes: %v", err)
	}
	loop := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	localHost := &recordingFactoryHost{}
	effects := &hostLaneEffects{
		loopEffects: loop,
		hosts:       map[string]factoryHost{factoryHostLocal: localHost},
	}
	clock := &scheduleClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		available := int64(8 << 30)
		return FactoryHostCapacity{
			Host: hostID, InstanceID: "local-inst", SlotLimit: factoryDefaultSlotLimit, FreeSlots: factoryDefaultSlotLimit,
			DiskKnown: true, FreeDisk: 50 << 30, MemoryAvailable: &available,
		}, nil
	}
	c.diskSpace = func(string) (int64, int64, bool) { return 500 << 30, 1000 << 30, true }

	clock.advance(factoryCapacityPollEvery)
	if err := c.refreshCapacities(context.Background()); err != nil {
		t.Fatal(err)
	}
	settings, etag, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	ceiling := factoryLanesCeiling(factoryDefaultSlotLimit)
	if ceiling != 2 {
		t.Fatalf("the default %d slots give a ceiling of %d lanes, want 2", factoryDefaultSlotLimit, ceiling)
	}
	state := c.factoryHostSettingsState(settings, etag)
	if state.LaneCeiling != ceiling || state.Effective != ceiling {
		t.Fatalf("state = %+v, want %d effective lanes, its ceiling of %d", state, ceiling, state.LaneCeiling)
	}
	if state.EffectiveReason == "" {
		t.Fatalf("state = %+v: the host's four stored lanes were capped with no reason", state)
	}
	if lanes := c.Queue().Lanes; lanes != ceiling {
		t.Fatalf("factory lanes = %d, want the ceiling %d the state reports", lanes, ceiling)
	}

	items := []FactoryItem{
		queueItem(t, c, s, "first", clock.advance(time.Minute)),
		queueItem(t, c, s, "second", clock.advance(time.Minute)),
		queueItem(t, c, s, "third", clock.advance(time.Minute)),
	}
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	spawned := func(id string) bool {
		t.Helper()
		got, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range got.Effects {
			if e.Kind == "spawn" {
				return true
			}
		}
		return false
	}
	count := 0
	for _, i := range items {
		if spawned(i.ID) {
			count++
		}
	}
	if count != ceiling {
		t.Fatalf("%d items took a lane on the one host, want %d: a host runs at most its slot ceiling", count, ceiling)
	}
	waiting := ""
	for _, entry := range c.Queue().Items {
		if entry.ItemID == items[len(items)-1].ID {
			waiting = entry.Waiting
		}
	}
	if waiting != factoryWaitLane {
		t.Fatalf("the third item reports %q, want %q", waiting, factoryWaitLane)
	}
}

// newPeerHostLaneRig is a lane rig whose "box" host is a peer host the home
// registered under a grant for one project (SetPeerHost), and whose capacity
// reports the test controls.
func newPeerHostLaneRig(t *testing.T, lanes map[string]int) *hostLaneRig {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, HostLanes: lanes}, ""); err != nil {
		t.Fatalf("host lanes: %v", err)
	}
	loop := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	localHost := &recordingFactoryHost{}
	peer := newFactoryPeerHost(nil, "box", "box-inst", "box-project")
	effects := &hostLaneEffects{
		loopEffects: loop,
		hosts:       map[string]factoryHost{factoryHostLocal: localHost, "box": peer},
	}
	clock := &scheduleClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	r := &hostLaneRig{
		t: t, s: s, f: effects, c: c, clock: clock, caps: map[string]FactoryHostCapacity{},
		hosts: map[string]*recordingFactoryHost{factoryHostLocal: localHost},
	}
	c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		if report, ok := r.caps[hostID]; ok {
			return report, nil
		}
		available := int64(8 << 30)
		return FactoryHostCapacity{
			Host: hostID, SlotLimit: 8, FreeSlots: 8, DiskKnown: true, FreeDisk: 50 << 30,
			MemoryAvailable: &available, Projects: []string{""},
		}, nil
	}
	c.diskSpace = func(string) (int64, int64, bool) { return 500 << 30, 1000 << 30, true }
	return r
}

// TestMoveRefusedForAPeerHostWithNoGrantForTheItem is the repair: a peer host
// the home registered under a grant for one project admits nothing else, so an
// item of another project is never placed on it and a move to it is refused,
// naming the grant (multi-host factory design H4, H5).
func TestMoveRefusedForAPeerHostWithNoGrantForTheItem(t *testing.T) {
	r := newPeerHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report(factoryHostLocal, 4, []string{root}, nil, "local-inst")
	// The peer's grant covers another project: the projects its capacity
	// report names for the home are the grant's alone, and not this item's.
	r.report("box", 4, []string{"/elsewhere"}, nil, "box-inst")

	item := movedItemDraft(t, r, "moving", root, false)
	r.refresh()
	if placed := r.get(item.ID); placed.Placement == nil || placed.Placement.Name != factoryHostLocal {
		t.Fatalf("placement = %+v, want the local host: box's grant covers another project", placed.Placement)
	}
	if lacks := r.c.factoryHostLacks(item, "box"); !factoryHostLackName(lacks, "grant") {
		t.Fatalf("box lacks %v, want the grant it has no grant for this project", lacks)
	}
	_, err := r.c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "move-other-project", Kind: "move", ExpectedVersion: item.Version,
		Move: &FactoryMoveCommand{Host: "box"},
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("move to a peer host whose grant covers another project answered %v, want ErrFactoryConflict", err)
	}
	if !strings.Contains(err.Error(), "grant") {
		t.Fatalf("the refusal %q does not name the grant the item has none for", err)
	}
	if got := r.get(item.ID); got.Placement == nil || got.Placement.Name != factoryHostLocal {
		t.Fatalf("the refused move changed the placement: %+v", got.Placement)
	}

	// An item pinned to the peer waits for its host, naming the grant.
	pinned := r.approve(r.draft("pinned", root, "box", nil, true, ""))
	r.refresh()
	r.tick()
	if got := r.get(pinned.ID); got.Placement != nil {
		t.Fatalf("the pinned item was placed on box although its grant covers another project: %+v", got.Placement)
	}
	entry := r.queueEntryOf(pinned.ID)
	if entry.Waiting != factoryWaitHost {
		t.Fatalf("the pinned item reports waiting %q, want %q", entry.Waiting, factoryWaitHost)
	}
	if lacks := entry.Lacks["box"]; !factoryHostLackName(lacks, "grant") {
		t.Fatalf("the pinned item's box lacks %v, want the grant named", lacks)
	}
}

// TestPlacedItemReportsWhatItsHostLacks is the repair: an item placed on a
// host that no longer admits it waits on its host, naming what the host
// lacks, and still waits for a lane when its host has no free lane (multi-host
// factory design H5, decision 3; H6).
func TestPlacedItemReportsWhatItsHostLacks(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 2, "box": 2})
	root := t.TempDir()
	r.report(factoryHostLocal, 4, []string{root}, nil, "local-inst")
	r.report("box", 4, []string{root}, nil, "box-inst")
	item := r.place(r.approve(r.draft("item", root, factoryHostAny, nil, true, "")), factoryHostLocal)
	r.refresh()

	// The host's report loses the item's project: the placed item waits on
	// its host, naming the project.
	r.report(factoryHostLocal, 4, []string{"/elsewhere"}, nil, "local-inst")
	r.refresh()
	entry := r.queueEntryOf(item.ID)
	if entry.Waiting != factoryWaitHost {
		t.Fatalf("a placed item whose host lost its project reports %q, want %q", entry.Waiting, factoryWaitHost)
	}
	if lacks := entry.Lacks[factoryHostLocal]; !factoryHostLackName(lacks, "project") {
		t.Fatalf("the placed item's host lacks %v, want the project named", lacks)
	}

	// The host's report goes stale: the same wait names the unknown capacity.
	r.report(factoryHostLocal, 4, []string{root}, nil, "local-inst")
	r.refresh()
	r.clock.advance(factoryCapacityTTL + time.Second)
	entry = r.queueEntryOf(item.ID)
	if entry.Waiting != factoryWaitHost {
		t.Fatalf("a placed item on a host whose report went stale reports %q, want %q", entry.Waiting, factoryWaitHost)
	}
	if lacks := entry.Lacks[factoryHostLocal]; !factoryHostLackName(lacks, "capacity") {
		t.Fatalf("the placed item's stale host lacks %v, want the capacity named", lacks)
	}

	// The host's report answers again with no free lane: the item waits for
	// a lane on its host, never for a host.
	r.report(factoryHostLocal, 0, []string{root}, nil, "local-inst")
	r.refresh()
	entry = r.queueEntryOf(item.ID)
	if entry.Waiting != factoryWaitLane {
		t.Fatalf("a placed item on a host with no free lane reports %q, want %q", entry.Waiting, factoryWaitLane)
	}
}

// TestOneHostPlacedItemWaitsForItsLane is the repair: with one local host
// and one lanes setting no capacity report is read, so an item already placed
// on the local host waits for its lane — never for its host with a capacity
// the home never read (multi-host factory design H5, decision 6).
func TestOneHostPlacedItemWaitsForItsLane(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
		t.Fatalf("host settings: %v", err)
	}
	loop := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	localHost := &recordingFactoryHost{}
	effects := &hostLaneEffects{
		loopEffects: loop,
		hosts:       map[string]factoryHost{factoryHostLocal: localHost},
	}
	clock := &scheduleClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	reads := 0
	c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		reads++
		available := int64(8 << 30)
		return FactoryHostCapacity{
			Host: hostID, InstanceID: "local-inst", SlotLimit: 8, FreeSlots: 4,
			DiskKnown: true, FreeDisk: 50 << 30, MemoryAvailable: &available,
		}, nil
	}
	c.diskSpace = func(string) (int64, int64, bool) { return 500 << 30, 1000 << 30, true }

	first := queueItem(t, c, s, "first", clock.advance(time.Minute))
	second := queueItem(t, c, s, "second", clock.advance(time.Minute))
	// Both items were placed on the local host before the operator dropped
	// the peer hosts, so they keep their placement.
	for _, item := range []FactoryItem{first, second} {
		if _, err := s.Update(item.ID, "place-"+item.ID, item.Version, json.RawMessage(`{"place":true}`), func(dst *FactoryItem) error {
			dst.Placement = &FactoryPlacement{InstanceID: "local-inst", Name: factoryHostLocal, At: clock.advance(time.Second)}
			return nil
		}, clock.at); err != nil {
			t.Fatalf("place %s: %v", item.Title, err)
		}
	}
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reads != 0 {
		t.Fatalf("capacity reads = %d, want 0 in a one-host factory with one lanes setting", reads)
	}
	for _, id := range []string{first.ID, second.ID} {
		cur, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if lacks := c.factoryPlacedHostLacks(cur); len(lacks) != 0 {
			t.Fatalf("a placed item's host lacks %v, want nothing named while no report is read", lacks)
		}
	}
	waiting := ""
	for _, entry := range c.Queue().Items {
		if entry.ItemID != second.ID {
			continue
		}
		waiting = entry.Waiting
		if len(entry.Lacks) != 0 {
			t.Fatalf("the placed item's queue entry lacks %v, want none", entry.Lacks)
		}
	}
	if waiting != factoryWaitLane {
		t.Fatalf("a placed item in a one-host factory reports %q, want %q", waiting, factoryWaitLane)
	}
}

// TestPeerWithNoReportLacksOnlyCapacity is the repair: a peer host
// registered under a grant that has never answered a capacity read names the
// capacity the home does not know, never the grant its registration carries;
// a peer registered under no grant names the grant beside it (multi-host
// factory design H5, decision 3).
func TestPeerWithNoReportLacksOnlyCapacity(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, HostLanes: map[string]int{factoryHostLocal: 2, "box": 2}}, ""); err != nil {
		t.Fatalf("host lanes: %v", err)
	}
	loop := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	localHost := &recordingFactoryHost{}
	effects := &hostLaneEffects{
		loopEffects: loop,
		hosts: map[string]factoryHost{
			factoryHostLocal: localHost,
			"box":            newFactoryPeerHost(nil, "box", "box-inst", "box-project"),
			"nogrant":        newFactoryPeerHost(nil, "nogrant", "nogrant-inst", ""),
		},
	}
	clock := &scheduleClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	root := t.TempDir()
	available := int64(8 << 30)
	reports := map[string]FactoryHostCapacity{
		factoryHostLocal: {
			Host: factoryHostLocal, InstanceID: "local-inst", SlotLimit: 8, FreeSlots: 4,
			DiskKnown: true, FreeDisk: 50 << 30, MemoryAvailable: &available,
			Projects: []string{root},
		},
	}
	c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		if report, ok := reports[hostID]; ok {
			return report, nil
		}
		// box and nogrant have never answered a capacity read.
		return FactoryHostCapacity{}, ErrFactoryUnreachable
	}
	c.diskSpace = func(string) (int64, int64, bool) { return 500 << 30, 1000 << 30, true }

	req := factoryReq()
	req.RequestID, req.Title = "create-pinned", "pinned"
	req.Config.ProjectRoot, req.Config.HostID = root, "box"
	draft, err := s.Create(req, clock.advance(time.Minute))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	item, err := c.Command(context.Background(), draft.ID, FactoryCommand{
		RequestID: "approve-pinned", Kind: "approve", ExpectedVersion: draft.Version,
	})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	clock.advance(factoryCapacityPollEvery)
	if err := c.refreshCapacities(context.Background()); err != nil {
		t.Fatal(err)
	}

	if lacks := c.factoryHostLacks(item, "box"); len(lacks) != 1 || lacks[0] != "capacity" {
		t.Fatalf("a peer host that never answered lacks %v, want [capacity] alone: its grant is registered", lacks)
	}
	if lacks := c.factoryHostLacks(item, "nogrant"); len(lacks) != 2 || lacks[0] != "grant" || lacks[1] != "capacity" {
		t.Fatalf("a peer host registered under no grant lacks %v, want [grant capacity]", lacks)
	}
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	entry := FactoryQueueEntry{}
	for _, candidate := range c.Queue().Items {
		if candidate.ItemID == item.ID {
			entry = candidate
		}
	}
	if entry.Waiting != factoryWaitHost {
		t.Fatalf("the pinned item reports %q, want %q", entry.Waiting, factoryWaitHost)
	}
	if lacks := entry.Lacks["box"]; len(lacks) != 1 || lacks[0] != "capacity" {
		t.Fatalf("the pinned item's box lacks %v, want [capacity] alone", lacks)
	}
}
