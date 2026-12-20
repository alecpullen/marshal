package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// hostLaneEffects is the lane rig's effects adapter with more than one host
// registered, so the controller's per-host placement and lanes apply.
type hostLaneEffects struct {
	*loopEffects
	hosts map[string]factoryHost
}

func (f *hostLaneEffects) factoryHosts() map[string]factoryHost { return f.hosts }

// hostLaneRig is a factory with two hosts (the local host and "box") whose host
// settings state per-host lanes and whose capacity reports the test controls.
type hostLaneRig struct {
	t     *testing.T
	s     *FactoryStore
	f     *hostLaneEffects
	c     *FactoryController
	clock *scheduleClock
	caps  map[string]FactoryHostCapacity
	hosts map[string]*recordingFactoryHost
}

func newHostLaneRig(t *testing.T, lanes map[string]int) *hostLaneRig {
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
	localHost, boxHost := &recordingFactoryHost{}, &recordingFactoryHost{}
	effects := &hostLaneEffects{
		loopEffects: loop,
		hosts: map[string]factoryHost{
			factoryHostLocal: localHost,
			"box":            boxHost,
		},
	}
	clock := &scheduleClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	r := &hostLaneRig{
		t: t, s: s, f: effects, c: c, clock: clock, caps: map[string]FactoryHostCapacity{},
		hosts: map[string]*recordingFactoryHost{factoryHostLocal: localHost, "box": boxHost},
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

// report states one host's full capacity report, including the projects,
// workspaces and instance identity placement reads.
func (r *hostLaneRig) report(host string, freeSlots int, projects, workspaces []string, instanceID string) {
	r.t.Helper()
	available := int64(8 << 30)
	r.caps[host] = FactoryHostCapacity{
		Host: host, InstanceID: instanceID, SlotLimit: 8, FreeSlots: freeSlots,
		DiskKnown: true, FreeDisk: 50 << 30, MemoryAvailable: &available,
		Projects: projects, Workspaces: workspaces,
	}
}

// draft creates a draft with the given project, host preference, needs, native
// mode and workspace.
func (r *hostLaneRig) draft(name, root, hostPref string, needs []string, native bool, workspace string) FactoryItem {
	r.t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config = FactoryConfig{
		RepoID: "repo", ProjectRoot: root, HostID: hostPref, TargetBranch: "main",
		Native: native, Workspace: workspace, NoRequiredCIAcknowledged: true, MaxRounds: 5,
	}
	req.Needs = needs
	draft, err := r.s.Create(req, r.clock.advance(time.Minute))
	if err != nil {
		r.t.Fatalf("create %s: %v", name, err)
	}
	return draft
}

// approve approves a draft through the controller's command path.
func (r *hostLaneRig) approve(item FactoryItem) FactoryItem {
	r.t.Helper()
	approved, err := r.c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "approve-" + item.ID, Kind: "approve", ExpectedVersion: item.Version,
	})
	if err != nil {
		r.t.Fatalf("approve %s: %v", item.Title, err)
	}
	return approved
}

// shape updates an item in the journal through the store.
func (r *hostLaneRig) shape(id, event string, mutate func(*FactoryItem)) FactoryItem {
	r.t.Helper()
	cur := r.get(id)
	saved, err := r.s.Update(id, event, cur.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		mutate(dst)
		return nil
	}, r.clock.advance(time.Second))
	if err != nil {
		r.t.Fatalf("shape %s: %v", id, err)
	}
	return saved
}

// queueEntryOf returns one item's entry in the queue status.
func (r *hostLaneRig) queueEntryOf(id string) FactoryQueueEntry {
	r.t.Helper()
	for _, entry := range r.c.Queue().Items {
		if entry.ItemID == id {
			return entry
		}
	}
	r.t.Fatalf("item %s missing from the queue", id)
	return FactoryQueueEntry{}
}

// placeEventCount counts the item's `place` records and checks each names the
// host instance identity.
func (r *hostLaneRig) placeEvents(id, instanceID string) int {
	r.t.Helper()
	count := 0
	for _, ev := range r.get(id).History {
		if ev.Kind != "place" {
			continue
		}
		count++
		if instanceID != "" && !strings.Contains(ev.Message, instanceID) {
			r.t.Fatalf("place record %q names no instance %q", ev.Message, instanceID)
		}
	}
	return count
}

// capacity states one host's capacity report. The rig's items carry no project
// root (queueItem and scheduleFixture leave it empty), so the report names
// that project: a host whose report names none has no project registered
// there, and an item placed on it waits on its host naming that (multi-host
// factory design H5, decision 3).
func (r *hostLaneRig) capacity(host string, freeSlots int, freeDisk int64, memory *int64) {
	r.t.Helper()
	r.caps[host] = FactoryHostCapacity{
		Host: host, SlotLimit: 8, FreeSlots: freeSlots, DiskKnown: true, FreeDisk: freeDisk,
		MemoryAvailable: memory, Projects: []string{""},
	}
}

// place places an item on host through the journal.
func (r *hostLaneRig) place(item FactoryItem, host string) FactoryItem {
	r.t.Helper()
	saved, err := r.s.Update(item.ID, "place-"+item.ID+"-"+host, item.Version, json.RawMessage(`{"place":true}`), func(dst *FactoryItem) error {
		dst.Placement = &FactoryPlacement{InstanceID: "instance-" + host, Name: host, At: r.clock.at}
		return nil
	}, r.clock.advance(time.Second))
	if err != nil {
		r.t.Fatalf("place %s on %s: %v", item.Title, host, err)
	}
	return saved
}

// priority sets the item's priority tier through the journal.
func (r *hostLaneRig) priority(item FactoryItem, tier string) FactoryItem {
	r.t.Helper()
	saved, err := r.s.Update(item.ID, "priority-"+item.ID+"-"+tier, item.Version, json.RawMessage(`{"priority":"`+tier+`"}`), func(dst *FactoryItem) error {
		dst.Priority = tier
		dst.Draft.Priority = tier
		return nil
	}, r.clock.advance(time.Second))
	if err != nil {
		r.t.Fatalf("set priority %s on %s: %v", tier, item.Title, err)
	}
	return saved
}

func (r *hostLaneRig) tick() {
	r.t.Helper()
	if err := r.c.tick(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

// refresh reads the hosts' capacity on the scheduling cadence.
func (r *hostLaneRig) refresh() {
	r.t.Helper()
	r.clock.advance(factoryCapacityPollEvery)
	if err := r.c.refreshCapacities(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *hostLaneRig) get(id string) FactoryItem {
	r.t.Helper()
	i, err := r.s.Get(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return i
}

func (r *hostLaneRig) spawned(id string) bool {
	for _, e := range r.get(id).Effects {
		if e.Kind == "spawn" {
			return true
		}
	}
	return false
}

func (r *hostLaneRig) waiting(id string) string {
	for _, entry := range r.c.Queue().Items {
		if entry.ItemID == id {
			return entry.Waiting
		}
	}
	return ""
}

// release stops the item and settles its uncertain effect, giving its lane back.
func (r *hostLaneRig) release(id string) {
	r.t.Helper()
	cur := r.get(id)
	if _, err := r.s.Update(id, "release", cur.Version, json.RawMessage(`{"release":true}`), func(dst *FactoryItem) error {
		dst.State = "stopped"
		for n := range dst.Workers {
			dst.Workers[n].Parked = true
		}
		for n := range dst.Effects {
			if dst.Effects[n].Status == "uncertain" {
				dst.Effects[n].Status = "completed"
			}
		}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		r.t.Fatal(err)
	}
}

// TestLanesArePerHostAndSum is task 2's lanes per host: host settings state a
// lanes value per host, the factory's total is their sum, and each host admits
// at most its own lanes (multi-host factory design H5, decision 2).
func TestLanesArePerHostAndSum(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 2, "box": 1})
	r.capacity("local", 3, 50<<30, nil) // effective: min(2, 3) = 2
	r.capacity("box", 5, 50<<30, nil)   // effective: min(1, 5) = 1
	r.refresh()

	l1 := r.place(queueItem(t, r.c, r.s, "l1", r.clock.advance(time.Minute)), "local")
	l2 := r.place(queueItem(t, r.c, r.s, "l2", r.clock.advance(time.Minute)), "local")
	l3 := r.place(queueItem(t, r.c, r.s, "l3", r.clock.advance(time.Minute)), "local")
	b1 := r.place(queueItem(t, r.c, r.s, "b1", r.clock.advance(time.Minute)), "box")

	if lanes := r.c.Queue().Lanes; lanes != 0 {
		t.Fatalf("a stale capacity report counted %d lanes, want 0 (unknown capacity)", lanes)
	}
	r.tick()
	if lanes := r.c.Queue().Lanes; lanes != 3 {
		t.Fatalf("factory lanes = %d, want 2 on the local host plus 1 on box", lanes)
	}
	for _, i := range []FactoryItem{l1, l2, b1} {
		if !r.spawned(i.ID) {
			t.Fatalf("%s did not take a lane of its own host", i.Title)
		}
	}
	if r.spawned(l3.ID) {
		t.Fatalf("the third item took a lane the local host does not have: %+v", r.get(l3.ID).Effects)
	}
	if waiting := r.waiting(l3.ID); waiting != factoryWaitLane {
		t.Fatalf("the waiting item reports %q, want %q", waiting, factoryWaitLane)
	}
}

// TestPriorityHoldsWithinAHost is task 2's priority rule: #356's priority
// applies within each host, among the items placed there, and to queued items
// for any host they are eligible for (design H5, decision 2).
func TestPriorityHoldsWithinAHost(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 1, "box": 1})
	r.capacity("local", 2, 50<<30, nil)
	r.capacity("box", 2, 50<<30, nil)

	holder := r.place(scheduleFixture(t, r.c, r.s, "holder", r.clock.advance(time.Minute), scheduleUncertain), "local")
	urgent := r.place(r.priority(queueItem(t, r.c, r.s, "urgent", r.clock.advance(time.Minute)), "urgent"), "local")
	normal := r.place(queueItem(t, r.c, r.s, "normal", r.clock.advance(time.Minute)), "local")
	other := r.place(queueItem(t, r.c, r.s, "other", r.clock.advance(time.Minute)), "box")

	r.tick()
	if !r.spawned(other.ID) {
		t.Fatal("a normal item on box waited behind an urgent item on the local host")
	}
	if r.spawned(urgent.ID) || r.spawned(normal.ID) {
		t.Fatalf("an item started while the local host's lane was held: urgent=%v normal=%v", r.spawned(urgent.ID), r.spawned(normal.ID))
	}

	// The local host's lane frees: within that host the urgent item goes first.
	r.release(holder.ID)
	r.tick()
	if !r.spawned(urgent.ID) {
		t.Fatalf("the urgent item did not take the local host's freed lane: %+v", r.get(urgent.ID))
	}
	if r.spawned(normal.ID) {
		t.Fatalf("the normal item took the local host's lane ahead of the urgent one: %+v", r.get(normal.ID))
	}
	if waiting := r.waiting(normal.ID); waiting != factoryWaitLane {
		t.Fatalf("the waiting normal item reports %q, want %q", waiting, factoryWaitLane)
	}
}

// TestHostBelowItsFloorHasNoLanes is task 2's floors: a host whose capacity
// report is below its disk floor or under its memory floor (1 GiB by default)
// has zero effective lanes (design H5, decision 2).
func TestHostBelowItsFloorHasNoLanes(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 2, "box": 2})
	low := int64(512 << 20)
	healthy := int64(4 << 30)
	// The local host is below its disk floor (free disk above it is negative);
	// box has room.
	r.capacity("local", 2, -1<<30, &healthy)
	r.capacity("box", 2, 50<<30, &healthy)
	r.refresh()

	local := r.place(queueItem(t, r.c, r.s, "local-item", r.clock.advance(time.Minute)), "local")
	box := r.place(queueItem(t, r.c, r.s, "box-item", r.clock.advance(time.Minute)), "box")
	r.tick()
	if lanes := r.c.Queue().Lanes; lanes != 2 {
		t.Fatalf("factory lanes = %d, want 2: only box has lanes above the floor", lanes)
	}
	if r.spawned(local.ID) {
		t.Fatal("an item started on a host below its disk floor")
	}
	if !r.spawned(box.ID) {
		t.Fatal("an item did not start on a host above its floor")
	}

	// The local host is above its disk floor but under the default 1 GiB memory
	// floor: still no lanes.
	r.capacity("local", 2, 50<<30, &low)
	r.refresh()
	if lanes := r.c.Queue().Lanes; lanes != 2 {
		t.Fatalf("factory lanes = %d with local under its memory floor, want 2", lanes)
	}
	// Above the floor it has its 2 lanes, plus box's 2.
	r.capacity("local", 2, 50<<30, &healthy)
	r.refresh()
	if lanes := r.c.Queue().Lanes; lanes != 4 {
		t.Fatalf("factory lanes = %d with both hosts healthy, want 4", lanes)
	}
}

// TestHostCapacitiesListsEachHostsLastReport pins the Floor's read of each
// host's last capacity report (multi-host factory design H9, decision 1): the
// local host first and then the peer host, a host whose read failed keeping
// the answer it last gave, and a host that never answered left out rather
// than drawn as a host with no room.
func TestHostCapacitiesListsEachHostsLastReport(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{factoryHostLocal: 1, "box": 1})
	r.refresh()
	got := r.c.HostCapacities()
	if len(got) != 2 {
		t.Fatalf("capacities = %d hosts, want 2", len(got))
	}
	if got[0].Host != factoryHostLocal || got[1].Host != "box" {
		t.Fatalf("hosts = %q, %q, want local then box", got[0].Host, got[1].Host)
	}

	// A host whose capacity read fails keeps the answer it last gave: the
	// Floor still says what it can run, and nothing new is placed there.
	base := r.c.capacitySource
	r.c.capacitySource = func(ctx context.Context, hostID string, item FactoryItem) (FactoryHostCapacity, error) {
		if hostID == "box" {
			return FactoryHostCapacity{}, context.DeadlineExceeded
		}
		return base(ctx, hostID, item)
	}
	r.refresh()
	got = r.c.HostCapacities()
	if len(got) != 2 || got[1].Host != "box" || got[1].FreeSlots != 6 {
		t.Fatalf("capacities after a failed read = %+v, want box kept from its last answer", got)
	}

	// A host that never answered is left out.
	fresh := newHostLaneRig(t, map[string]int{factoryHostLocal: 1, "box": 1})
	fresh.c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		if hostID == "box" {
			return FactoryHostCapacity{}, context.DeadlineExceeded
		}
		return FactoryHostCapacity{Host: hostID, SlotLimit: 8, FreeSlots: 3}, nil
	}
	fresh.refresh()
	got = fresh.c.HostCapacities()
	if len(got) != 1 || got[0].Host != factoryHostLocal {
		t.Fatalf("capacities = %+v, want only the local host that answered", got)
	}
}
