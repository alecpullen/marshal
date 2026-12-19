package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// capacityClock is a clock a capacity test moves.
type capacityClock struct{ at time.Time }

func (c *capacityClock) now() time.Time { return c.at }

// TestCapacityReportsFloorsAndFreeSlots is task 1's capacity report: each host
// answers with its slot limit and free slots, the free disk above its floor,
// the memory it has available or unknown, and the projects and workspaces it
// can run for the home (multi-host factory design H5, decision 1).
func TestCapacityReportsFloorsAndFreeSlots(t *testing.T) {
	ctx := context.Background()
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, _, err := store.PutHostSettings(FactoryHostSettings{Lanes: 1, DiskFloor: "10%"}, ""); err != nil {
		t.Fatalf("disk floor: %v", err)
	}
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "unused", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	fleet.slots = newSlots(8)
	for n := 0; n < 3; n++ {
		if err := fleet.slots.acquire(ctx); err != nil {
			t.Fatal(err)
		}
	}
	clock := &capacityClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(store, NewFactoryEffects(fleet), clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	fleet.factory = c
	c.diskSpace = func(string) (int64, int64, bool) { return 50 << 30, 100 << 30, true }
	available := int64(6 << 30)
	c.memoryAvailable = func() (int64, bool) { return available, true }

	h := newFactoryLocalHost(fleet, newFactoryWorkers(fleet), newFactoryGit(fleet))
	got, err := h.Capacity(ctx, FactoryItem{})
	if err != nil {
		t.Fatalf("capacity: %v", err)
	}
	if got.SlotLimit != 8 || got.FreeSlots != 5 {
		t.Fatalf("slots = %d free, limit %d; want 5 free of 8", got.FreeSlots, got.SlotLimit)
	}
	// The floor is a tenth of 100 GiB: 40 GiB is free above it.
	if !got.DiskKnown || got.FreeDisk != 40<<30 {
		t.Fatalf("free disk above floor = %d (known %v), want %d", got.FreeDisk, got.DiskKnown, int64(40<<30))
	}
	if got.MemoryAvailable == nil || *got.MemoryAvailable != available {
		t.Fatalf("available memory = %v, want %d", got.MemoryAvailable, available)
	}
	if got.InstanceID == "" {
		t.Fatal("the capacity report named no instance identity")
	}
	found := false
	for _, project := range got.Projects {
		if project == root {
			found = true
		}
	}
	if !found {
		t.Fatalf("projects = %v, want the registered project %q", got.Projects, root)
	}

	// A platform that cannot read memory reports it unknown, not zero.
	c.memoryAvailable = func() (int64, bool) { return 0, false }
	got, err = h.Capacity(ctx, FactoryItem{})
	if err != nil {
		t.Fatal(err)
	}
	if got.MemoryAvailable != nil {
		t.Fatalf("unknown memory reported %d, want unknown", *got.MemoryAvailable)
	}

	// Below the disk floor the free disk above it is negative.
	c.diskSpace = func(string) (int64, int64, bool) { return 5 << 30, 100 << 30, true }
	got, err = h.Capacity(ctx, FactoryItem{})
	if err != nil {
		t.Fatal(err)
	}
	if !got.DiskKnown || got.FreeDisk >= 0 {
		t.Fatalf("below the floor reports free disk %d (known %v), want negative", got.FreeDisk, got.DiskKnown)
	}
}

// TestStaleCapacityPlacesNothingNew is task 1's home cache: a report is read on
// the scheduling cadence, and once it is stale the host is reachable with
// unknown capacity, so nothing new is placed there (design H5, decision 1).
func TestStaleCapacityPlacesNothingNew(t *testing.T) {
	ctx := context.Background()
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	clock := &capacityClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	hosts := map[string]factoryHost{
		factoryHostLocal: &recordingFactoryHost{},
		"box":            &recordingFactoryHost{},
	}
	effects := &factoryEffects{fleet: &Fleet{}, hosts: hosts}
	c := NewFactoryController(store, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })

	reads := 0
	fail := false
	c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		reads++
		if fail {
			return FactoryHostCapacity{}, ErrFactoryUnreachable
		}
		available := int64(8 << 30)
		return FactoryHostCapacity{
			Host: hostID, SlotLimit: 8, FreeSlots: 6, FreeDisk: 20 << 30, DiskKnown: true,
			MemoryAvailable: &available, Projects: []string{"/p"},
		}, nil
	}

	if err := c.refreshCapacities(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.hostCapacity("box"); !ok {
		t.Fatal("a fresh capacity report does not stand")
	}
	// Within the poll cadence nothing is read again.
	clock.at = clock.at.Add(factoryCapacityPollEvery - time.Second)
	if err := c.refreshCapacities(ctx); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Fatalf("capacity reads = %d after one cadence, want 2 (local and box)", reads)
	}
	// Past its TTL the report is stale even before another read is due: the
	// host's capacity is unknown and nothing new is placed there.
	clock.at = clock.at.Add(factoryCapacityTTL)
	if _, ok := c.hostCapacity("box"); ok {
		t.Fatal("a stale capacity report still stands")
	}
	if err := c.refreshCapacities(ctx); err != nil {
		t.Fatal(err)
	}
	if reads != 4 {
		t.Fatalf("capacity reads = %d after a stale cadence, want 4", reads)
	}
	if _, ok := c.hostCapacity("box"); !ok {
		t.Fatal("a re-read capacity report does not stand")
	}
	// A failed read leaves the host reachable with unknown capacity.
	fail = true
	clock.at = clock.at.Add(factoryCapacityPollEvery)
	if err := c.refreshCapacities(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.hostCapacity("box"); ok {
		t.Fatal("a failed capacity read still stands as a report")
	}
	// It is not retried on every pass: the cadence still holds.
	before := reads
	clock.at = clock.at.Add(time.Second)
	if err := c.refreshCapacities(ctx); err != nil {
		t.Fatal(err)
	}
	if reads != before {
		t.Fatalf("a failed read was retried on every pass: %d reads, want %d", reads, before)
	}
	// Once the host answers again the report stands again.
	fail = false
	clock.at = clock.at.Add(factoryCapacityPollEvery)
	if err := c.refreshCapacities(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.hostCapacity("box"); !ok {
		t.Fatal("the recovered host's capacity report does not stand")
	}
}

// TestCapacityOverThePeerFamily checks the read-only capacity call travels the
// peer family under the grant and answers the host's slot limit and free slots.
func TestCapacityOverThePeerFamily(t *testing.T) {
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	host.f.slots = newSlots(6)
	host.f.slots.running = 2

	item := factoryPeerItem(host, "item-1")
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	req := contract.CoordinatorPeerFactoryRequest{
		Origin: home.instanceID(), Host: host.instanceID(), ProjectID: host.projectA,
		ItemID: item.ID, Operation: "capacity", Item: raw,
	}
	receipt, rec := factoryPeerCall(t, host, "capacity", token, req)
	if rec.Code != 200 || receipt.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the capacity call = %d %s (%s)", rec.Code, rec.Body, receipt.State)
	}
	var out struct {
		Capacity FactoryHostCapacity `json:"capacity"`
	}
	if err := json.Unmarshal(receipt.Result, &out); err != nil {
		t.Fatalf("decode capacity: %v", err)
	}
	if out.Capacity.SlotLimit != 6 || out.Capacity.FreeSlots != 4 {
		t.Fatalf("capacity slots = %d free of %d, want 4 free of 6", out.Capacity.FreeSlots, out.Capacity.SlotLimit)
	}
	if out.Capacity.InstanceID != host.instanceID() {
		t.Fatalf("capacity instance = %q, want %q", out.Capacity.InstanceID, host.instanceID())
	}
	if len(out.Capacity.Projects) != 1 || out.Capacity.Projects[0] != host.rootA {
		t.Fatalf("capacity projects = %v, want the grant's project %q", out.Capacity.Projects, host.rootA)
	}
}
