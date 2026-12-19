package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// hostLossHost is the "box" host seam a host-loss test uses: it records each
// call and the test states what the host answers.
type hostLossHost struct {
	*recordingFactoryHost
	spawnErrs      map[string]error
	spawnUncertain int
	spawnAnswer    func(role, effectID string) FactoryWorker
	spawnIDs       []string
	spawnCount     int
	releases       []FactoryWorker
	releaseKeys    []string
	spawnReceipt   map[string]FactoryWorker
}

func (h *hostLossHost) Spawn(_ context.Context, _ FactoryItem, role, effectID string) (FactoryWorker, error) {
	h.record("Spawn")
	h.spawnCount++
	h.spawnIDs = append(h.spawnIDs, effectID)
	var w FactoryWorker
	if h.spawnReceipt != nil {
		if held, ok := h.spawnReceipt[effectID]; ok {
			w = held
		} else if h.spawnAnswer != nil {
			w = h.spawnAnswer(role, effectID)
		} else {
			w = FactoryWorker{AgentID: "box-agent-" + effectID, SessionID: "box-session-" + effectID, Role: role, SpawnEffectID: effectID, Host: "box"}
		}
		h.spawnReceipt[effectID] = w
	} else if h.spawnAnswer != nil {
		w = h.spawnAnswer(role, effectID)
	} else {
		w = FactoryWorker{AgentID: "box-agent-" + effectID, SessionID: "box-session-" + effectID, Role: role, SpawnEffectID: effectID, Host: "box"}
	}
	if h.spawnUncertain > 0 {
		// The host ran the spawn and wrote its receipt; its answer was lost
		// on the way home (design H7, decision 2).
		h.spawnUncertain--
		return FactoryWorker{}, ErrFactoryUncertain
	}
	if err := h.spawnErrs[effectID]; err != nil {
		return FactoryWorker{}, err
	}
	return w, nil
}

// hostLossEffects routes each effect to the host it runs on, through the fake
// host seam a test states: the controller's own execution path, without a forge
// or a fleet behind it.
type hostLossEffects struct {
	*loopEffects
	hosts         map[string]factoryHost
	publishResult func(ctx context.Context, item FactoryItem, worker FactoryWorker, head, tree, expectedRemote string, lease bool) (string, string, error)
}

func (f *hostLossEffects) factoryHosts() map[string]factoryHost { return f.hosts }

func (f *hostLossEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	saved, err := f.store.Get(item.ID)
	if err != nil {
		return FactoryOutcome{}, err
	}
	if len(saved.Effects) == 0 || saved.Effects[len(saved.Effects)-1].ID != e.ID || saved.Effects[len(saved.Effects)-1].Status != "dispatched" {
		return FactoryOutcome{}, fmt.Errorf("effect was not durable before dispatch")
	}
	f.mu.Lock()
	f.seen = append(f.seen, e.Kind)
	f.mu.Unlock()
	hostID := factoryEffectHost(item, e)
	host := f.hosts[hostID]
	if host == nil {
		host = f.hosts[factoryHostLocal]
	}
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "spawn":
		w, err := host.Spawn(ctx, item, e.WorkerRole, e.ID)
		if err != nil {
			return out, err
		}
		out.Worker = &w
	case "seed":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: seed worker missing", ErrFactoryRefused)
		}
		head, tree, err := host.Seed(ctx, item, *e.Worker)
		if err != nil {
			return out, err
		}
		out.HeadSHA, out.TreeSHA = head, tree
	case "publish":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: publish worker missing", ErrFactoryRefused)
		}
		res, err := host.ProduceResult(ctx, item, *e.Worker, "")
		if err != nil {
			return out, err
		}
		head, tree := res.HeadSHA, res.TreeSHA
		if f.publishResult != nil {
			head, tree, err = f.publishResult(ctx, item, *e.Worker, head, tree, item.Branch, true)
			if err != nil {
				return out, err
			}
		}
		out.HeadSHA, out.TreeSHA = head, tree
	case "implement", "review", "describe":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: turn worker missing", ErrFactoryRefused)
		}
		return host.ExecuteTurn(ctx, item, e)
	case "park":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: park worker missing", ErrFactoryRefused)
		}
		if err := host.Park(ctx, item, *e.Worker); err != nil {
			return out, err
		}
	case "resume":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: resume worker missing", ErrFactoryRefused)
		}
		if err := host.Resume(ctx, item, *e.Worker); err != nil {
			return out, err
		}
	case "create_pr":
		// The home opens the pull request; nothing is a host effect.
	}
	out.Confirmed = true
	return out, nil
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
	effects     *hostLossEffects
	root        string
	boxDown     bool
	boxSince    time.Time
	capacityErr bool
}

func newHostLossRig(t *testing.T) *hostLossRig {
	t.Helper()
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	box := &hostLossHost{recordingFactoryHost: &recordingFactoryHost{}}
	local := r.f.hosts[factoryHostLocal]
	effects := &hostLossEffects{
		loopEffects: r.f.loopEffects,
		hosts:       map[string]factoryHost{factoryHostLocal: local, "box": box},
	}
	r.c.effects = effects
	r.c.hosts["box"] = box
	rig := &hostLossRig{hostLaneRig: r, box: box, root: t.TempDir(), effects: effects}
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

// historyCount counts the item's journal entries of one kind.
func historyCount(item FactoryItem, kind string) int {
	n := 0
	for _, ev := range item.History {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

// TestUncertainSpawnReconcilesToOneWorker is task 2, decision 2: an effect
// whose answer was lost stays uncertain while its host is unreachable, and when
// the host answers again the effect is repeated with its own key. The host's
// receipt answers the outcome, so one worker exists.
func TestUncertainSpawnReconcilesToOneWorker(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(0, 4)
	r.box.spawnReceipt = map[string]FactoryWorker{}
	r.box.spawnUncertain = 1
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" {
		t.Fatalf("the item was not placed on box: %+v", got.Placement)
	}
	if len(got.Effects) == 0 || got.Effects[len(got.Effects)-1].Status != "uncertain" {
		t.Fatalf("the lost spawn is %+v, want uncertain", got.Effects)
	}
	if got.Decision != nil {
		t.Fatalf("a lost answer on a host raised a decision: %+v", got.Decision)
	}
	// The host's tunnel is down while it answers nothing: no effect is sent.
	r.boxDown, r.boxSince = true, r.clock.advance(time.Minute)
	r.tick()
	if r.box.spawnCount != 1 {
		t.Fatalf("the uncertain spawn was repeated while the host was unreachable: %d spawns", r.box.spawnCount)
	}
	// The host answers again: the effect is repeated with its own key, its
	// receipt answers the worker, and the item has one worker.
	r.boxDown = false
	r.tick()
	got = r.get(item.ID)
	if r.box.spawnCount != 2 {
		t.Fatalf("the spawn was called %d times, want the one repeat", r.box.spawnCount)
	}
	if len(r.box.spawnIDs) != 2 || r.box.spawnIDs[0] != r.box.spawnIDs[1] {
		t.Fatalf("the repeat used another key: %v", r.box.spawnIDs)
	}
	if len(got.Workers) != 1 || factoryWorkerHost(got.Workers[0]) != "box" {
		t.Fatalf("the item has workers %+v, want one on box", got.Workers)
	}
	if len(got.Effects) == 0 || got.Effects[len(got.Effects)-1].Status != "completed" {
		t.Fatalf("the reconciled spawn is %+v, want completed", got.Effects)
	}
	if got.Decision != nil {
		t.Fatalf("the reconciled spawn raised a decision: %+v", got.Decision)
	}
}

// TestEffectThatRanIsRecordedOnce is task 2's receipt: an effect that ran on
// the host before its answer was lost is recorded as having run, once, when the
// repeated request reads the host's receipt.
func TestEffectThatRanIsRecordedOnce(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(0, 4)
	r.box.spawnReceipt = map[string]FactoryWorker{}
	r.box.spawnUncertain = 1
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	r.tick()
	r.tick()
	got := r.get(item.ID)
	if len(r.box.spawnReceipt) != 1 {
		t.Fatalf("the host holds %d worker receipts, want 1", len(r.box.spawnReceipt))
	}
	spawns, completed := 0, 0
	for _, e := range got.Effects {
		if e.Kind != "spawn" {
			continue
		}
		spawns++
		if e.Status == "completed" {
			completed++
		}
	}
	if spawns != 1 || completed != 1 {
		t.Fatalf("the item holds %d spawn effects (%d completed), want one completed", spawns, completed)
	}
	if n := historyCount(got, "host_uncertain"); n != 1 {
		t.Fatalf("the item recorded the lost answer %d times, want 1", n)
	}
	if n := historyCount(got, "effect_reconcile"); n != 1 {
		t.Fatalf("the item recorded the repeat %d times, want 1", n)
	}
	if len(got.Workers) != 1 {
		t.Fatalf("the item has %d workers, want 1", len(got.Workers))
	}
}

// hostLossEvents answers the item's host_lost records, in journal order.
func hostLossEvents(item FactoryItem) []*FactoryHostLoss {
	var out []*FactoryHostLoss
	for _, ev := range item.History {
		if ev.Kind == "host_lost" && ev.HostLoss != nil {
			out = append(out, ev.HostLoss)
		}
	}
	return out
}

// indexOfHistory answers the position of the item's first journal entry of kind.
func indexOfHistory(item FactoryItem, kind string) int {
	for n, ev := range item.History {
		if ev.Kind == kind {
			return n
		}
	}
	return -1
}

// shapeLostHostItem records an item placed on box with one published round,
// one unpublished result and one in-flight implement turn on box.
func shapeLostHostItem(r *hostLossRig, itemID string) (FactoryItem, FactoryWorker) {
	w := FactoryWorker{AgentID: "box-worker", SessionID: "box-session", Role: "implementer", SpawnEffectID: "spawn-1", Host: "box"}
	return r.shape(itemID, "placed", func(dst *FactoryItem) {
		dst.Placement = &FactoryPlacement{Name: "box", InstanceID: "box-inst", At: r.clock.at}
		dst.HostID = "box"
		dst.State = "implementing"
		dst.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "pub-head", TreeSHA: "pub-tree", StartedAt: r.clock.at, FinishedAt: r.clock.at},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "pub-head", ImplementEffectID: "implement-1", StartedAt: r.clock.at},
		}
		dst.Workers = []FactoryWorker{w}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &w}},
			{ID: "unpub-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, Outcome: &FactoryOutcome{EffectID: "unpub-1", Confirmed: true, HeadSHA: "unpub-head", TreeSHA: "unpub-tree"}},
			{ID: "implement-1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Worker: &w, Round: 2, ApprovalRevision: 1},
		}
	}), w
}

// TestLostHostItemMovesAfterTheGrace is task 3, decisions 3 and 5: before the
// grace, an item placed on an unreachable host keeps its placement; after it,
// the home records its workers lost with the reason and what was unpublished,
// places it again off the lost host, and starts fresh from the published head.
func TestLostHostItemMovesAfterTheGrace(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	item, old := shapeLostHostItem(r, item.ID)
	r.reportBoth(4, 4)
	r.refresh()
	r.boxDown, r.boxSince = true, r.clock.advance(time.Minute)
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" {
		t.Fatalf("before the grace the item left box: %+v", got.Placement)
	}
	if n := historyCount(got, "host_lost"); n != 0 {
		t.Fatalf("before the grace the item recorded the host lost %d times", n)
	}
	r.clock.advance(30 * time.Minute)
	r.tick()
	got = r.get(item.ID)
	losts := hostLossEvents(got)
	if len(losts) != 1 {
		t.Fatalf("after the grace the item has %d host_lost records, want 1", len(losts))
	}
	loss := losts[0]
	if loss.Host != "box" || loss.Key == "" || loss.Reason == "" || loss.InstanceID != "box-inst" {
		t.Fatalf("the host loss record = %+v, want box with a key, reason and instance", loss)
	}
	if len(loss.Workers) != 1 || loss.Workers[0].AgentID != old.AgentID {
		t.Fatalf("the loss records workers %+v, want %s", loss.Workers, old.AgentID)
	}
	if loss.Unpublished == nil || loss.Unpublished.HeadSHA != "unpub-head" || loss.Unpublished.Published != "pub-head" {
		t.Fatalf("the unpublished record = %+v, want unpub-head against pub-head", loss.Unpublished)
	}
	if got.Placement == nil || got.Placement.Name != "local" {
		t.Fatalf("the item was placed on %+v, want local (the lost host excluded)", got.Placement)
	}
	if len(got.Rounds) != 1 || got.Rounds[0].HeadSHA != "pub-head" {
		t.Fatalf("the item's rounds = %+v, want the published round alone", got.Rounds)
	}
	if len(got.Workers) != 1 || factoryWorkerHost(got.Workers[0]) != factoryHostLocal || got.Workers[0].AgentID == old.AgentID {
		t.Fatalf("the item's workers = %+v, want a fresh worker on local", got.Workers)
	}
	if r.box.spawnCount != 0 {
		t.Fatalf("the lost host was sent %d spawns", r.box.spawnCount)
	}
	// The journal held the loss record before the replacement started.
	if lossAt, placeAt := indexOfHistory(got, "host_lost"), indexOfHistory(got, "place"); lossAt < 0 || placeAt < 0 || lossAt > placeAt {
		t.Fatalf("loss record at %d and place at %d, want the loss before the replacement", lossAt, placeAt)
	}
}

// TestPinnedItemRaisesADecision is task 3's pin: an item pinned to the lost
// host waits instead and raises a decision for a person.
func TestPinnedItemRaisesADecision(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "box", nil, true, ""))
	r.refresh()
	item, _ = shapeLostHostItem(r, item.ID)
	r.reportBoth(4, 4)
	r.refresh()
	r.boxDown, r.boxSince = true, r.clock.advance(time.Minute)
	r.clock.advance(30 * time.Minute)
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" {
		t.Fatalf("the pinned item moved off box: %+v", got.Placement)
	}
	if got.Decision == nil || got.Decision.Kind != "host_lost_pinned" {
		t.Fatalf("the pinned item's decision = %+v, want host_lost_pinned", got.Decision)
	}
	if n := historyCount(got, "host_lost"); n != 0 {
		t.Fatalf("the pinned item recorded the host lost %d times", n)
	}
	if r.box.spawnCount != 0 {
		t.Fatalf("the lost host was sent %d spawns", r.box.spawnCount)
	}
}

// TestReplacementStartsFromThePublishedHead is task 3's fresh start: the
// replacement runs from the published head, and the unpublished result is lost.
func TestReplacementStartsFromThePublishedHead(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	item, _ = shapeLostHostItem(r, item.ID)
	r.reportBoth(4, 4)
	r.refresh()
	r.boxDown, r.boxSince = true, r.clock.advance(time.Minute)
	r.clock.advance(30 * time.Minute)
	r.tick()
	got := r.get(item.ID)
	if len(got.Rounds) != 1 || got.Rounds[0].HeadSHA != "pub-head" {
		t.Fatalf("the replacement starts from rounds %+v, want pub-head", got.Rounds)
	}
	if len(got.Effects) == 0 {
		t.Fatalf("the replacement started no effect: %+v", got)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "spawn" || last.Status != "completed" {
		t.Fatalf("the replacement effect = %+v, want a completed spawn", last)
	}
	if last.Outcome == nil || last.Outcome.Worker == nil || last.Outcome.Worker.Host != factoryHostLocal {
		t.Fatalf("the replacement worker = %+v, want one on local", last.Outcome)
	}
	if got.Placement == nil || got.Placement.Name != factoryHostLocal {
		t.Fatalf("the replacement placement = %+v, want local", got.Placement)
	}
}

// TestEffectForAnItemPlacedElsewhereIsNeverSent is task 3, decision 5: an
// effect for an item placed elsewhere is refused on the home's side and never
// sent.
func TestEffectForAnItemPlacedElsewhereIsNeverSent(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	w := FactoryWorker{AgentID: "box-worker", SessionID: "box-session", Role: "implementer", SpawnEffectID: "spawn-1", Host: "box"}
	r.shape(item.ID, "placed-local", func(dst *FactoryItem) {
		dst.Placement = &FactoryPlacement{Name: factoryHostLocal, InstanceID: "local-inst", At: r.clock.at}
		dst.HostID = factoryHostLocal
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{w}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &w}},
			{ID: "implement-1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Worker: &w, Round: 1, ApprovalRevision: 1},
		}
	})
	r.tick()
	got := r.get(item.ID)
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !strings.Contains(last.Outcome.Error, "placed on local") {
		t.Fatalf("the effect for an item placed elsewhere = %+v, want refused on the home", last)
	}
	if r.box.callsOf("Spawn") != 0 || r.box.callsOf("ExecuteTurn") != 0 {
		t.Fatalf("the effect for an item placed elsewhere was sent: %v", r.box.calls)
	}
	if n := historyCount(got, "effect_refused"); n != 1 {
		t.Fatalf("the item recorded the refusal %d times, want 1", n)
	}
}

// TestReturningHostReleasesLostWorkers is task 4, decision 4: when a lost host
// answers again, the home sends release for every worker it recorded lost
// there, keyed by the loss. The host's receipt for the release says abandoned.
func TestReturningHostReleasesLostWorkers(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	w1 := FactoryWorker{AgentID: "box-worker-1", SessionID: "box-session-1", Role: "implementer", SpawnEffectID: "spawn-1", Host: "box"}
	w2 := FactoryWorker{AgentID: "box-worker-2", SessionID: "box-session-2", Role: "reviewer", SpawnEffectID: "spawn-2", Host: "box"}
	r.shape(item.ID, "lost", func(dst *FactoryItem) {
		dst.Placement = &FactoryPlacement{Name: factoryHostLocal, InstanceID: "local-inst", At: r.clock.at}
		dst.HostID = factoryHostLocal
		dst.State = "implementing"
		dst.History = append(dst.History, FactoryEvent{At: r.clock.at, Kind: "host_lost", EffectID: "lost-box-box-inst-1",
			HostLoss: &FactoryHostLoss{Host: "box", InstanceID: "box-inst", Key: "lost-box-box-inst-1", Reason: "host box was unreachable", Workers: []FactoryWorker{w1, w2}}})
	})
	r.tick()
	if len(r.box.releases) != 2 {
		t.Fatalf("the returning host was sent %d releases, want 2", len(r.box.releases))
	}
	for n, w := range []FactoryWorker{w1, w2} {
		if r.box.releases[n].AgentID != w.AgentID || r.box.releaseKeys[n] != "lost-box-box-inst-1" {
			t.Fatalf("the release = %+v keyed %q, want %s keyed by the loss", r.box.releases[n], r.box.releaseKeys[n], w.AgentID)
		}
	}
	if n := historyCount(r.get(item.ID), "host_returned"); n != 1 {
		t.Fatalf("the item recorded the return %d times, want 1", n)
	}
	r.tick()
	if len(r.box.releases) != 2 {
		t.Fatalf("the returning host was released again: %d releases", len(r.box.releases))
	}

	// The host's own receipt for the release says abandoned.
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	peerItem := factoryPeerItem(host, "item-1")
	payload, err := json.Marshal(map[string]any{
		"worker":    FactoryWorker{AgentID: "box-worker-1", SessionID: "box-session-1", Role: "implementer", SpawnEffectID: "spawn-1"},
		"abandoned": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(peerItem)
	if err != nil {
		t.Fatal(err)
	}
	req := contract.CoordinatorPeerFactoryRequest{
		Origin: home.instanceID(), Host: host.instanceID(), ProjectID: host.projectA,
		ItemID: peerItem.ID, EffectID: "lost-box-box-inst-1", Operation: "release",
		Item: raw, Payload: payload,
	}
	receipt, rec := factoryPeerCall(t, host, "release", token, req)
	if rec.Code != 200 || receipt.State != contract.CoordinatorPeerFactoryAbandoned {
		t.Fatalf("the abandoned release receipt = %d %s (%s), want abandoned", rec.Code, rec.Body, receipt.State)
	}
}

// TestAbandonedWorkersResultNeverReachesTheForge is task 4's second half:
// nothing an abandoned worker does after the loss reaches the forge, because
// only the home pushes.
func TestAbandonedWorkersResultNeverReachesTheForge(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	w := FactoryWorker{AgentID: "box-worker", SessionID: "box-session", Role: "implementer", SpawnEffectID: "spawn-1", Host: "box"}
	r.shape(item.ID, "moved-local", func(dst *FactoryItem) {
		dst.Placement = &FactoryPlacement{Name: factoryHostLocal, InstanceID: "local-inst", At: r.clock.at}
		dst.HostID = factoryHostLocal
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{
			{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &w}},
			{ID: "publish-1", Kind: "publish", Status: "prepared", WorkerRole: "implementer", Worker: &w, Round: 1, ApprovalRevision: 1},
		}
	})
	pushed := 0
	r.effects.publishResult = func(context.Context, FactoryItem, FactoryWorker, string, string, string, bool) (string, string, error) {
		pushed++
		return "head", "tree", nil
	}
	r.tick()
	got := r.get(item.ID)
	if pushed != 0 {
		t.Fatalf("the abandoned worker's result reached the forge %d times", pushed)
	}
	if r.box.callsOf("ProduceResult") != 0 {
		t.Fatalf("the abandoned worker's result was produced on the host: %v", r.box.calls)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !strings.Contains(last.Outcome.Error, "placed on local") {
		t.Fatalf("the abandoned worker's effect = %+v, want refused on the home", last)
	}
}

// TestRevocationIsALossWithoutGrace is task 5, decision 6: a revocation is a
// loss with no grace, and the host has already stopped the workers.
func TestRevocationIsALossWithoutGrace(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	item, old := shapeLostHostItem(r, item.ID)
	r.reportBoth(4, 4)
	r.refresh()
	// The grant is revoked: the host already stopped the workers, so the loss
	// is recorded with no grace.
	r.c.hostGranted = func(hostID, projectRoot string) bool { return false }
	r.tick()
	got := r.get(item.ID)
	losts := hostLossEvents(got)
	if len(losts) != 1 {
		t.Fatalf("the revoked item has %d host_lost records, want 1", len(losts))
	}
	loss := losts[0]
	if !loss.Revoked || !strings.HasPrefix(loss.Key, "revoked-") || loss.Host != "box" {
		t.Fatalf("the revocation's loss record = %+v, want revoked box", loss)
	}
	if len(loss.Workers) != 1 || loss.Workers[0].AgentID != old.AgentID {
		t.Fatalf("the revocation's loss records workers %+v, want %s", loss.Workers, old.AgentID)
	}
	if got.Placement == nil || got.Placement.Name != factoryHostLocal {
		t.Fatalf("the revoked item was placed on %+v, want local", got.Placement)
	}
	if r.box.spawnCount != 0 {
		t.Fatalf("the revoked host was sent %d spawns", r.box.spawnCount)
	}
	if len(r.box.releases) != 0 {
		t.Fatalf("the revoked host was released after revocation: %v", r.box.releases)
	}
}

// restart builds the home again over the same journal and host seam, the way
// a restarted bridge reads its factory (multi-host factory design H7).
func (r *hostLossRig) restart(t *testing.T) {
	t.Helper()
	c := NewFactoryController(r.s, r.effects, r.clock.now)
	c.admitAfterRecovery()
	t.Cleanup(func() { _ = c.Quiesce() })
	c.hosts[factoryHostLocal] = r.f.hosts[factoryHostLocal]
	c.hosts["box"] = r.box
	c.hostOrder = r.c.hostOrder
	c.capacitySource = r.c.capacitySource
	c.diskSpace = r.c.diskSpace
	c.memoryAvailable = r.c.memoryAvailable
	c.slotLimit = r.c.slotLimit
	c.hostTunnel = r.c.hostTunnel
	r.c = c
}

// TestInterruptionAcrossTwoBridges is task 6, in the two-bridge test from
// plan 4: cut the host mid-round, restart the home, bring the host back
// after the grace, and assert exactly one implementer and one published head.
func TestInterruptionAcrossTwoBridges(t *testing.T) {
	r := newHostLossRig(t)
	r.reportBoth(4, 4)
	item := r.approve(r.draft("item", r.root, "any", nil, true, ""))
	r.refresh()
	item, old := shapeLostHostItem(r, item.ID)
	r.reportBoth(4, 4)
	r.refresh()
	// The host is cut mid-round while the implementer's turn is in flight.
	r.boxDown, r.boxSince = true, r.clock.advance(time.Minute)
	r.tick()
	// The home restarts: a fresh bridge reads the same journal and host.
	r.restart(t)
	r.clock.advance(30 * time.Minute)
	r.tick()
	// The host comes back after the grace.
	r.boxDown = false
	r.tick()
	got := r.get(item.ID)
	if n := historyCount(got, "host_lost"); n != 1 {
		t.Fatalf("the interrupted item recorded the host lost %d times, want 1", n)
	}
	if len(r.box.releases) != 1 || r.box.releases[0].AgentID != old.AgentID {
		t.Fatalf("the returning host released %+v, want %s", r.box.releases, old.AgentID)
	}
	implementers := 0
	for _, w := range got.Workers {
		if w.Role == "implementer" {
			implementers++
		}
	}
	if implementers != 1 {
		t.Fatalf("the item has %d implementers, want exactly 1", implementers)
	}
	heads := map[string]int{}
	published := 0
	for _, rnd := range got.Rounds {
		if rnd.HeadSHA != "" {
			published++
			heads[rnd.HeadSHA]++
		}
	}
	if published != 1 || heads["pub-head"] != 1 {
		t.Fatalf("the item's published heads = %v, want one pub-head", heads)
	}
}
