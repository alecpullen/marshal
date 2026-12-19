package bridge

import (
	"context"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// hostLossHost is the "box" host seam a host-loss test uses: it records each
// call and the test states what the host answers.
type hostLossHost struct {
	*recordingFactoryHost
	spawnErrs    map[string]error
	spawnAnswer  func(role, effectID string) FactoryWorker
	spawnIDs     []string
	spawnCount   int
	releases     []FactoryWorker
	releaseKeys  []string
	spawnReceipt map[string]FactoryWorker
}

func (h *hostLossHost) Spawn(_ context.Context, _ FactoryItem, role, effectID string) (FactoryWorker, error) {
	h.record("Spawn")
	h.spawnCount++
	h.spawnIDs = append(h.spawnIDs, effectID)
	if err := h.spawnErrs[effectID]; err != nil {
		return FactoryWorker{}, err
	}
	if h.spawnReceipt != nil {
		if w, ok := h.spawnReceipt[effectID]; ok {
			return w, nil
		}
	}
	if h.spawnAnswer != nil {
		return h.spawnAnswer(role, effectID), nil
	}
	w := FactoryWorker{AgentID: "box-agent-" + effectID, SessionID: "box-session-" + effectID, Role: role, SpawnEffectID: effectID, Host: "box"}
	if h.spawnReceipt != nil {
		h.spawnReceipt[effectID] = w
	}
	return w, nil
}

func (h *hostLossHost) Release(ctx context.Context, _ FactoryItem, worker FactoryWorker) error {
	h.record("Release")
	h.releases = append(h.releases, worker)
	h.releaseKeys = append(h.releaseKeys, factoryLossFrom(ctx))
	return nil
}

func (h *hostLossHost) callsOf(name string) int {
	n := 0
	for _, c := range h.calls {
		if c == name {
			n++
		}
	}
	return n
}

// hostLossRig is a hostLaneRig whose "box" host the test states: what it
// answers, whether its tunnel is down, and whether its capacity call fails.
type hostLossRig struct {
	*hostLaneRig
	box         *hostLossHost
	root        string
	boxDown     bool
	boxSince    time.Time
	capacityErr bool
}

func newHostLossRig(t *testing.T) *hostLossRig {
	t.Helper()
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	box := &hostLossHost{recordingFactoryHost: &recordingFactoryHost{}}
	r.f.hosts["box"] = box
	r.c.hosts["box"] = box
	rig := &hostLossRig{hostLaneRig: r, box: box, root: t.TempDir()}
	r.c.capacitySource = func(_ context.Context, hostID string, _ FactoryItem) (FactoryHostCapacity, error) {
		if rig.capacityErr && hostID == "box" {
			return FactoryHostCapacity{}, context.DeadlineExceeded
		}
		if report, ok := r.caps[hostID]; ok {
			return report, nil
		}
		available := int64(8 << 30)
		return FactoryHostCapacity{Host: hostID, SlotLimit: 8, FreeSlots: 8, DiskKnown: true, FreeDisk: 50 << 30, MemoryAvailable: &available}, nil
	}
	r.c.hostTunnel = func(hostID string) (time.Time, bool) {
		if hostID == "box" && rig.boxDown {
			return rig.boxSince, true
		}
		return time.Time{}, false
	}
	return rig
}

// reportBoth states both hosts' capacity reports: local has localSlots and box
// has boxSlots, with the project registered on both.
func (r *hostLossRig) reportBoth(localSlots, boxSlots int) {
	r.t.Helper()
	r.report("local", localSlots, []string{r.root}, nil, "local-inst")
	r.report("box", boxSlots, []string{r.root}, nil, "box-inst")
}

// placeOnBox approves an item, places it on box, and returns it after the tick.
func (r *hostLossRig) placeOnBox(name string) FactoryItem {
	r.t.Helper()
	item := r.approve(r.draft(name, r.root, "any", nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" {
		r.t.Fatalf("%s was not placed on box: %+v", name, got.Placement)
	}
	return got
}

// TestUnreachableHostsItemsWaitAndSaySo is task 1, decision 1: a host is
// unreachable when its tunnel is down, or its capacity call failed for two
// consecutive reads. Its items keep their placement and wait, saying since when,
// and no effect is sent to it.
func TestUnreachableHostsItemsWaitAndSaySo(t *testing.T) {
	ctx := context.Background()
	for _, byTunnel := range []bool{true, false} {
		name := "capacity"
		if byTunnel {
			name = "tunnel"
		}
		t.Run(name, func(t *testing.T) {
			r := newHostLossRig(t)
			r.reportBoth(0, 4)
			item := r.placeOnBox("item")
			before := len(r.box.calls)
			now := r.clock.advance(time.Minute)
			if byTunnel {
				r.boxDown, r.boxSince = true, now
				r.tick()
			} else {
				r.capacityErr = true
				r.clock.advance(factoryCapacityPollEvery)
				if err := r.c.refreshCapacities(ctx); err != nil {
					t.Fatal(err)
				}
				if _, unreachable := r.c.hostUnreachable("box"); unreachable {
					t.Fatal("one failed capacity read made the host unreachable")
				}
				r.clock.advance(factoryCapacityPollEvery)
				if err := r.c.refreshCapacities(ctx); err != nil {
					t.Fatal(err)
				}
				if _, unreachable := r.c.hostUnreachable("box"); !unreachable {
					t.Fatal("two consecutive failed capacity reads did not make the host unreachable")
				}
				r.tick()
			}
			got := r.get(item.ID)
			if got.Placement == nil || got.Placement.Name != "box" {
				t.Fatalf("the item lost its placement on box: %+v", got.Placement)
			}
			since, unreachable := r.c.hostUnreachable("box")
			if !unreachable {
				t.Fatal("box is not unreachable")
			}
			entry := r.queueEntryOf(item.ID)
			if entry.Waiting != factoryWaitUnreachable {
				t.Fatalf("the waiting item reports %q, want %q", entry.Waiting, factoryWaitUnreachable)
			}
			if entry.HostReach == nil || entry.HostReach.Host != "box" || !entry.HostReach.Since.Equal(since) {
				t.Fatalf("the queue entry's host reach = %+v, want box since %v", entry.HostReach, since)
			}
			api := &factoryAPI{store: r.s, controller: r.c}
			st, err := api.Status(ctx, item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if st.WaitingOn != contract.FactoryWaitingUnreachable {
				t.Fatalf("the status says waiting on %q, want %q", st.WaitingOn, contract.FactoryWaitingUnreachable)
			}
			if st.HostReach == nil || st.HostReach.Host != "box" {
				t.Fatalf("the status's host reach = %+v, want box", st.HostReach)
			}
			if !st.WaitingSince.Equal(since) {
				t.Fatalf("the status says waiting since %v, want %v", st.WaitingSince, since)
			}
			if len(r.box.calls) != before {
				t.Fatalf("an effect was sent to the unreachable host: %v", r.box.calls[before:])
			}
		})
	}
}
