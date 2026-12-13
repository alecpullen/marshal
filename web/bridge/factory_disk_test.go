package bridge

import (
	"testing"
	"time"
)

// diskRig is the lane rig with the host's room under the test's control, so a
// disk floor can be stated without filling a disk.
type diskRig struct {
	*laneRig
	free, total int64
}

// newDiskRig builds a single-lane factory whose host has the room given.
func newDiskRig(t *testing.T, free, total int64) *diskRig {
	t.Helper()
	r := &diskRig{laneRig: newLaneRig(t, 1), free: free, total: total}
	r.c.diskSpace = func(string) (int64, int64, bool) {
		return r.free, r.total, true
	}
	return r
}

// waiting is one item's queue entry as the host reports it.
func (r *diskRig) waiting(id string) string {
	r.t.Helper()
	for _, entry := range r.c.Queue().Items {
		if entry.ItemID == id {
			return entry.Waiting
		}
	}
	return ""
}

// TestFactorySpawnWaitsBelowTheDiskFloor is design H8's floor: a factory spawn is
// not dispatched while the state directory's filesystem has less free space than
// the host's floor, and the item says it is waiting for room rather than for a
// lane.
func TestFactorySpawnWaitsBelowTheDiskFloor(t *testing.T) {
	// 20 GiB free of a 100 GiB filesystem: below the default floor of 10 GiB?
	// No — that is exactly a tenth. Use a host that is genuinely short.
	r := newDiskRig(t, 1<<30, 100<<30) // 1 GiB free: under both the tenth and 5 GiB
	item := queueItem(t, r.c, r.s, "short", r.clock.advance(time.Minute))

	r.tick()
	got := r.get(item.ID)
	if len(got.Effects) != 0 {
		t.Fatalf("a spawn was journalled with %d bytes free: %+v", r.free, got.Effects)
	}
	if len(got.Workers) != 0 {
		t.Fatalf("a worker was started with %d bytes free", r.free)
	}
	if waiting := r.waiting(item.ID); waiting != factoryWaitDisk {
		t.Fatalf("the item reports %q, want %q", waiting, factoryWaitDisk)
	}
	// The wait is the disk's, not a lane's: a free lane would not have helped.
	if !r.c.factoryDiskWanted(got) {
		t.Fatal("the item is not remembered as waiting on the disk floor")
	}

	// Room appears: the next pass starts the worker it held back.
	r.free = 50 << 30
	r.tick()
	got = r.get(item.ID)
	if len(got.Effects) == 0 || got.Effects[0].Kind != "spawn" {
		t.Fatalf("the item did not start once the host had room: %+v", got.Effects)
	}
	if waiting := r.waiting(item.ID); waiting == factoryWaitDisk {
		t.Fatal("the item still reports waiting on the disk floor after it started")
	}
}

// TestFactorySpawnHonoursTheConfiguredFloor: a host that states its own floor is
// held to that, not to the default. A 2 GiB floor admits a spawn with 3 GiB free,
// where the default would not.
func TestFactorySpawnHonoursTheConfiguredFloor(t *testing.T) {
	r := newDiskRig(t, 3<<30, 100<<30)
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 1, DiskFloor: "2147483648"}, ""); err != nil {
		t.Fatalf("floor: %v", err)
	}
	item := queueItem(t, r.c, r.s, "roomy", r.clock.advance(time.Minute))
	r.tick()
	if got := r.get(item.ID); len(got.Effects) == 0 || got.Effects[0].Kind != "spawn" {
		t.Fatalf("a 2 GiB floor held back a spawn with 3 GiB free: %+v", got.Effects)
	}
}

// TestFactorySpawnWaitsBelowAPercentageFloor checks the other form the setting
// takes: a share of the filesystem.
func TestFactorySpawnWaitsBelowAPercentageFloor(t *testing.T) {
	r := newDiskRig(t, 15<<30, 100<<30)
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 1, DiskFloor: "50%"}, ""); err != nil {
		t.Fatalf("floor: %v", err)
	}
	item := queueItem(t, r.c, r.s, "half", r.clock.advance(time.Minute))
	r.tick()
	if got := r.get(item.ID); len(got.Effects) != 0 {
		t.Fatalf("a 50%% floor admitted a spawn with 15%% free: %+v", got.Effects)
	}
	r.free = 60 << 30
	r.tick()
	if got := r.get(item.ID); len(got.Effects) == 0 {
		t.Fatal("the spawn did not run once the host was above its 50% floor")
	}
}

// TestFactoryResumeIgnoresTheDiskFloor: the floor is about making a checkout. A
// resume reloads one that already exists, so a host below its floor still brings
// its parked worker back.
func TestFactoryResumeIgnoresTheDiskFloor(t *testing.T) {
	r := newDiskRig(t, 1<<30, 100<<30)
	item := scheduleFixture(t, r.c, r.s, "parked", r.clock.advance(time.Minute), scheduleWaitingOnCI)
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()
	got := r.get(item.ID)
	// The implementer parks, and the reviewer's spawn is what the floor holds
	// back: it is a new checkout.
	if len(got.Effects) == 0 || got.Effects[len(got.Effects)-1].Kind != "park" {
		t.Fatalf("expected the parked item's next step to be a park: %+v", got.Effects)
	}
	for _, e := range got.Effects {
		if e.Kind == "spawn" && e.WorkerRole == "reviewer" {
			t.Fatalf("a reviewer was spawned with %d bytes free", r.free)
		}
	}
}

// TestOrdinarySpawnIgnoresTheFactoryFloor is the floor's scope: it is the
// factory's, and an ordinary agent spawn is not affected by it. The fleet's own
// disk control is the spawn-time budget, which is a different question.
func TestOrdinarySpawnIgnoresTheFactoryFloor(t *testing.T) {
	f := testFleetWithStateAndGate(t, gateResult{OK: true})
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, DiskFloor: "100%"}, ""); err != nil {
		t.Fatalf("floor: %v", err)
	}
	c := NewFactoryController(s, NewFactoryEffects(f), time.Now)
	t.Cleanup(func() { _ = c.Quiesce() })
	// A host with no room at all by its own factory floor.
	c.diskSpace = func(string) (int64, int64, bool) { return 1, 1 << 40, true }
	f.SetFactoryController(c)
	if c.factoryDiskAllowsSpawn() {
		t.Fatal("the factory floor admitted a spawn")
	}

	// An ordinary agent spawn is the fleet's, not the factory's: it runs.
	id := spawnGitAgent(t, f)
	if _, ok := f.ws.Agent(id); !ok {
		t.Fatal("an ordinary spawn was refused by the factory's disk floor")
	}
}

// TestFactoryDiskFloorDefaults pins the default the design names: the larger of a
// tenth of the filesystem and five gibibytes.
func TestFactoryDiskFloorDefaults(t *testing.T) {
	for _, tc := range []struct {
		name  string
		total int64
		want  int64
	}{
		{"a small filesystem keeps the absolute minimum", 20 << 30, factoryDefaultDiskFloorMin},
		{"a large one keeps a tenth", 100 << 30, 10 << 30},
	} {
		if got := (factoryDiskFloorSpec{}).floor(tc.total); got != tc.want {
			t.Errorf("%s: floor(%d) = %d, want %d", tc.name, tc.total, got, tc.want)
		}
	}
}

// TestFactoryDiskFloorParsing holds the stored forms the host setting accepts and
// the ones it refuses.
func TestFactoryDiskFloorParsing(t *testing.T) {
	for _, ok := range []struct {
		spec string
		want factoryDiskFloorSpec
	}{
		{"", factoryDiskFloorSpec{}},
		{"10%", factoryDiskFloorSpec{percent: 10}},
		{" 25 % ", factoryDiskFloorSpec{percent: 25}},
		{"5368709120", factoryDiskFloorSpec{bytes: 5 << 30}},
	} {
		got, err := factoryParseDiskFloor(ok.spec)
		if err != nil || got != ok.want {
			t.Errorf("parse %q = %+v, %v; want %+v", ok.spec, got, err, ok.want)
		}
	}
	for _, bad := range []string{"0%", "101%", "-1", "ten", "10%%", "1.5%"} {
		if _, err := factoryParseDiskFloor(bad); err == nil {
			t.Errorf("parse %q was accepted, want a refusal", bad)
		}
	}
}
