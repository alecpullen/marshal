package bridge

import (
	"testing"
	"time"
)

// TestPlacementPrefersTheNeedsHost is task 3's placement order: a host already
// holding a need's checkout is chosen ahead of one with more free lanes
// (multi-host factory design H5, choice order 1), and the placement is
// journalled with the host's instance identity and a `place` record.
func TestPlacementPrefersTheNeedsHost(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 1})
	root := t.TempDir()
	r.report("local", 4, []string{root}, nil, "local-inst")
	r.report("box", 1, []string{root}, nil, "box-inst")

	need := r.approve(r.draft("need", root, factoryHostAny, nil, true, ""))
	need = r.shape(need.ID, "need-checkout", func(dst *FactoryItem) {
		// The need is met (its delivery pull request merged) and holds its
		// checkout on box; it is already past queued so it schedules nothing.
		dst.State = "checking"
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "n1", HeadRef: dst.Branch, BaseRef: "main", HeadSHA: "need-head", BaseSHA: "base", State: "merged"}}
		dst.Workers = []FactoryWorker{{AgentID: "need-box", SessionID: "need-session", Role: "implementer", Host: "box", Parked: true}}
	})
	item := r.approve(r.draft("item", root, factoryHostAny, []string{need.ID}, true, ""))
	item = r.shape(item.ID, "stack-ready", func(dst *FactoryItem) {
		dst.Stack = &FactoryStack{
			BaseBranch: "main", Kind: factoryStackNeed, State: factoryStackStacked,
			Needs: []FactoryStackNeed{{ItemID: need.ID, HeadSHA: "base"}},
		}
	})

	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil {
		t.Fatalf("the item was not placed: %+v", got)
	}
	if got.Placement.Name != "box" || got.Placement.InstanceID != "box-inst" {
		t.Fatalf("placement = %+v, want the need's host box (box-inst)", got.Placement)
	}
	if count := r.placeEvents(item.ID, "box-inst"); count != 1 {
		t.Fatalf("the item has %d place records, want 1", count)
	}
	if host := factoryItemHost(got); host != "box" {
		t.Fatalf("the item's effects run on %q, want box", host)
	}
	if !r.spawned(item.ID) {
		t.Fatalf("the placed item did not prepare its spawn on box: %+v", got.Effects)
	}
}

// TestPlacementPicksMostFreeLanes is task 3's second choice: among eligible
// hosts with no checkout in common, the host with the most free lanes is
// chosen (multi-host factory design H5, choice order 2).
func TestPlacementPicksMostFreeLanes(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 2, []string{root, "/other"}, nil, "local-inst") // effective 2
	r.report("box", 3, []string{root}, nil, "box-inst")               // effective 3

	item := r.approve(r.draft("item", root, factoryHostAny, nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" || got.Placement.InstanceID != "box-inst" {
		t.Fatalf("placement = %+v, want box (3 free lanes against local's 2)", got.Placement)
	}
	if count := r.placeEvents(item.ID, "box-inst"); count != 1 {
		t.Fatalf("the item has %d place records, want 1", count)
	}
	if !r.spawned(item.ID) {
		t.Fatalf("the placed item did not prepare its spawn: %+v", got.Effects)
	}
}

// TestNoEligibleHostSaysWhatEachLacks is task 3's refusal: an item placed on
// no host waits for a lane, saying why — "no eligible host" names what each
// host lacks (multi-host factory design H5, decision 3).
func TestNoEligibleHostSaysWhatEachLacks(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 4, []string{"/other"}, nil, "local-inst") // project not registered there
	r.report("box", 0, []string{root}, nil, "box-inst")         // no free lane there

	item := r.approve(r.draft("item", root, factoryHostAny, nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement != nil {
		t.Fatalf("an item placed on no host has placement %+v", got.Placement)
	}
	for _, e := range got.Effects {
		if e.Kind == "spawn" {
			t.Fatalf("the item prepared a spawn although no host was eligible: %+v", got.Effects)
		}
	}
	entry := r.queueEntryOf(item.ID)
	if entry.Waiting != factoryWaitHost {
		t.Fatalf("the waiting item reports %q, want %q", entry.Waiting, factoryWaitHost)
	}
	if lacks := entry.Lacks["local"]; len(lacks) != 1 || lacks[0] != "project" {
		t.Fatalf("local host lacks %v, want [project]", lacks)
	}
	if lacks := entry.Lacks["box"]; len(lacks) != 1 || lacks[0] != "lanes" {
		t.Fatalf("box host lacks %v, want [lanes]", lacks)
	}
}

// TestPinnedItemWaitsForItsHost is task 3's pin: an approval pinned to a
// host places the item there and waits for its host when that host has no free
// lane, never falling to another (multi-host factory design H5, decision 4).
func TestPinnedItemWaitsForItsHost(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 4, []string{root}, nil, "local-inst")
	r.report("box", 0, []string{root}, nil, "box-inst")

	item := r.approve(r.draft("item", root, "box", nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement != nil {
		t.Fatalf("the pinned item was placed although box has no lane: %+v", got.Placement)
	}
	if entry := r.queueEntryOf(item.ID); entry.Waiting != factoryWaitHost {
		t.Fatalf("the pinned item reports waiting %q, want %q", entry.Waiting, factoryWaitHost)
	} else if lacks := entry.Lacks["box"]; len(lacks) != 1 || lacks[0] != "lanes" {
		t.Fatalf("box lacks %v, want [lanes]", lacks)
	}
	if _, ok := r.queueEntryOf(item.ID).Lacks["local"]; ok {
		t.Fatal("the pinned item recorded a lack for a host it may not be placed on")
	}

	// Box gains a lane: the pinned item is placed there and starts.
	r.report("box", 2, []string{root}, nil, "box-inst")
	r.refresh()
	r.tick()
	got = r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" || got.Placement.InstanceID != "box-inst" {
		t.Fatalf("after box had a lane, placement = %+v, want box (box-inst)", got.Placement)
	}
	if count := r.placeEvents(item.ID, "box-inst"); count != 1 {
		t.Fatalf("the item has %d place records, want 1", count)
	}
	if !r.spawned(item.ID) {
		t.Fatalf("the pinned item did not start once its host had a lane: %+v", got.Effects)
	}
}

// TestLocalApprovalStaysLocal is task 3's compatibility rule: an approval with
// hostId local keeps meaning local, even when another host has more free lanes
// (multi-host factory design H5, decision 4).
func TestLocalApprovalStaysLocal(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 1, []string{root}, nil, "local-inst")
	r.report("box", 5, []string{root}, nil, "box-inst")

	item := r.approve(r.draft("item", root, "local", nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != factoryHostLocal || got.Placement.InstanceID != "local-inst" {
		t.Fatalf("placement = %+v, want local (local-inst)", got.Placement)
	}
	if host := factoryItemHost(got); host != factoryHostLocal {
		t.Fatalf("the item's effects run on %q, want local", host)
	}
	if count := r.placeEvents(item.ID, "local-inst"); count != 1 {
		t.Fatalf("the item has %d place records, want 1", count)
	}
	if !r.spawned(item.ID) {
		t.Fatalf("the local item did not prepare its spawn: %+v", got.Effects)
	}
}

// TestApprovalHostPreferenceRules is task 3's approval rule: "any" is the
// default for a draft, a known host or "any" is accepted, and an unknown host
// is refused (multi-host factory design H5, decision 4).
func TestApprovalHostPreferenceRules(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 1, "box": 1})
	root := t.TempDir()
	defaultDraft := r.draft("default", root, "", nil, true, "")
	if got := defaultDraft.Draft.Config.HostID; got != factoryHostAny {
		t.Fatalf("a draft's default hostId = %q, want %q", got, factoryHostAny)
	}
	if _, err := r.s.Create(func() FactoryCreate {
		req := factoryReq()
		req.RequestID, req.Title = "unknown", "unknown"
		req.Config = FactoryConfig{RepoID: "repo", ProjectRoot: root, HostID: "nowhere", TargetBranch: "main", Native: true, NoRequiredCIAcknowledged: true}
		return req
	}(), r.clock.advance(time.Minute)); err == nil {
		t.Fatal("the store accepted an unknown hostId")
	}
	// A known peer host is accepted.
	boxDraft := r.draft("box-pin", root, "box", nil, true, "")
	if got := boxDraft.Draft.Config.HostID; got != "box" {
		t.Fatalf("a draft pinned to a known host stores %q, want box", got)
	}
	if got := boxDraft.HostID; got != "box" {
		t.Fatalf("the legacy item HostID = %q, want box for a pinned host", got)
	}
	if got := defaultDraft.HostID; got != factoryHostLocal {
		t.Fatalf("an any-preferring draft's legacy HostID = %q, want local", got)
	}
}

// unobserved keeps one item's forge read from happening until the clock moves a
// day, so its remembered lane want stands unrenewed across the next placement
// pass without the item being derived again.
func (r *hostLaneRig) unobserved(id string) {
	r.t.Helper()
	r.c.obsMu.Lock()
	defer r.c.obsMu.Unlock()
	if r.c.obs.failing == nil {
		r.c.obs.failing = map[string]*factoryObserveFailing{}
	}
	r.c.obs.failing[id] = &factoryObserveFailing{since: r.clock.at, count: 1, next: r.clock.at.Add(24 * time.Hour)}
}

// TestPlacementPrefersHostWithoutPriorityWaiters is the first repair: a free
// lane a higher-priority waiter claims is not immediately claimable, so an
// unpinned item places and spawns on the eligible host whose free lane no
// waiter has reserved (multi-host factory design H5).
func TestPlacementPrefersHostWithoutPriorityWaiters(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 1, "box": 1})
	root := t.TempDir()
	r.report("local", 1, []string{root}, nil, "local-inst")
	r.report("box", 1, []string{root}, nil, "box-inst")

	// The local host's only lane is held while a higher-priority started item
	// is refused it and remembers its want; the want reserves that lane once
	// the holder gives it back.
	holder := r.place(scheduleFixture(t, r.c, r.s, "holder", r.clock.advance(time.Minute), scheduleUncertain), factoryHostLocal)
	urgent := r.place(scheduleFixture(t, r.c, r.s, "urgent", r.clock.advance(time.Minute), scheduleWaitingOnCI), factoryHostLocal)
	urgent = r.priority(urgent, "urgent")
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()
	r.unobserved(urgent.ID)
	r.release(holder.ID)
	r.f.observation = FactoryObservation{BaseSHA: "base"}

	item := r.approve(r.draft("item", root, factoryHostAny, nil, true, ""))
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "box" || got.Placement.InstanceID != "box-inst" {
		t.Fatalf("placement = %+v, want box (box-inst): local's free lane is reserved by a higher-priority waiter", got.Placement)
	}
	if count := r.placeEvents(item.ID, "box-inst"); count != 1 {
		t.Fatalf("the item has %d place records, want 1", count)
	}
	if !r.spawned(item.ID) {
		t.Fatalf("the item did not prepare its spawn on box: %+v", got.Effects)
	}
}

// TestPlacementDeferredWhenGatedByPartnerOrLane is the second repair: an
// unpinned item whose first spawn a not-alongside partner or a priority lane
// waiter holds back keeps no placement on the gated pass, and spawns on the
// eligible host that opens first, recording its placement with the prepared
// spawn effect (multi-host factory design H5).
func TestPlacementDeferredWhenGatedByPartnerOrLane(t *testing.T) {
	t.Run("partner", func(t *testing.T) {
		r := newHostLaneRig(t, map[string]int{"local": 1, "box": 1})
		root := t.TempDir()
		r.report("local", 1, []string{root}, nil, "local-inst")
		r.report("box", 1, []string{root}, nil, "box-inst")
		r.refresh()

		partner := r.place(scheduleFixture(t, r.c, r.s, "partner", r.clock.advance(time.Minute), scheduleUncertain), factoryHostLocal)
		item := r.approve(r.draft("item", root, factoryHostAny, nil, true, ""))
		item = r.shape(item.ID, "not-alongside", func(dst *FactoryItem) {
			dst.NotAlongside = []string{partner.ID}
		})
		r.tick()
		got := r.get(item.ID)
		if got.Placement != nil {
			t.Fatalf("the gated item was placed on %+v before its partner gave its lane back", got.Placement)
		}
		if r.spawned(item.ID) {
			t.Fatalf("the gated item prepared a spawn behind its partner: %+v", got.Effects)
		}
		if count := r.placeEvents(item.ID, ""); count != 0 {
			t.Fatalf("the gated item has %d place records, want 0", count)
		}

		// The partner gives its lane back: the local host opens first and the
		// item spawns there, its placement recorded with the spawn effect.
		r.release(partner.ID)
		r.tick()
		got = r.get(item.ID)
		if got.Placement == nil || got.Placement.Name != factoryHostLocal || got.Placement.InstanceID != "local-inst" {
			t.Fatalf("after the partner gave its lane back, placement = %+v, want local (local-inst)", got.Placement)
		}
		if count := r.placeEvents(item.ID, "local-inst"); count != 1 {
			t.Fatalf("the spawned item has %d place records, want 1", count)
		}
		if !r.spawned(item.ID) {
			t.Fatalf("the item did not prepare its spawn with its placement: %+v", got.Effects)
		}
	})

	t.Run("lane waiter", func(t *testing.T) {
		r := newHostLaneRig(t, map[string]int{"local": 1, "box": 1})
		root := t.TempDir()
		r.report("local", 1, []string{root}, nil, "local-inst")
		r.report("box", 0, []string{root}, nil, "box-inst")
		r.refresh()

		// The local host's only lane is held while a higher-priority started
		// item is refused it and remembers its want; box has no lane yet.
		holder := r.place(scheduleFixture(t, r.c, r.s, "holder", r.clock.advance(time.Minute), scheduleUncertain), factoryHostLocal)
		urgent := r.place(scheduleFixture(t, r.c, r.s, "urgent", r.clock.advance(time.Minute), scheduleWaitingOnCI), factoryHostLocal)
		urgent = r.priority(urgent, "urgent")
		r.f.observation = finishedChecks(r.clock.at)
		r.tick()
		r.unobserved(urgent.ID)
		r.release(holder.ID)
		r.f.observation = FactoryObservation{BaseSHA: "base"}

		item := r.approve(r.draft("item", root, factoryHostAny, nil, true, ""))
		r.tick()
		got := r.get(item.ID)
		if got.Placement != nil {
			t.Fatalf("the gated item was placed on %+v while a higher-priority waiter claimed its lane", got.Placement)
		}
		if r.spawned(item.ID) {
			t.Fatalf("the gated item prepared a spawn behind the lane waiter: %+v", got.Effects)
		}
		if count := r.placeEvents(item.ID, ""); count != 0 {
			t.Fatalf("the gated item has %d place records, want 0", count)
		}

		// Box opens: it is the eligible host whose lane the item can claim now
		// (local's free lane is still reserved), so the item spawns there and
		// its placement is recorded with the spawn effect.
		r.report("box", 1, []string{root}, nil, "box-inst")
		r.refresh()
		r.tick()
		got = r.get(item.ID)
		if got.Placement == nil || got.Placement.Name != "box" || got.Placement.InstanceID != "box-inst" {
			t.Fatalf("once box opened, placement = %+v, want box (box-inst)", got.Placement)
		}
		if count := r.placeEvents(item.ID, "box-inst"); count != 1 {
			t.Fatalf("the spawned item has %d place records, want 1", count)
		}
		if !r.spawned(item.ID) {
			t.Fatalf("the item did not prepare its spawn with its placement: %+v", got.Effects)
		}
	})
}
