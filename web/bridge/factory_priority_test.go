package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// The priority fixtures: an item's own tier, the tier the scheduler uses, and
// the item that raised it. Every case below is a journal snapshot the queue,
// the statuses and the lane gate all read the same way.

// priorityItem is one journalled item in the shape these cases need: a state,
// its own tier, and its edges.
func priorityItem(id, state, priority string) FactoryItem {
	return FactoryItem{ID: id, Title: "title " + id, State: state, Priority: priority}
}

// priorityOf answers one item's derived priority, failing when the pass did not
// answer for it at all.
func priorityOf(t *testing.T, eff map[string]factoryEffectivePriority, id string) factoryEffectivePriority {
	t.Helper()
	got, ok := eff[id]
	if !ok {
		t.Fatalf("no effective priority derived for %s", id)
	}
	return got
}

// TestFactoryPriorityNormalizationAndRefusal holds the vocabulary to its stated
// shape: "" and "normal" both mean normal and both store as "", the three other
// tiers store themselves, and anything else is refused rather than coerced to a
// neighbour (design D1).
func TestFactoryPriorityNormalizationAndRefusal(t *testing.T) {
	for _, tc := range []struct{ raw, stored, canonical string }{
		{"", "", contract.FactoryPriorityNormal},
		{"normal", "", contract.FactoryPriorityNormal},
		{" normal ", "", contract.FactoryPriorityNormal},
		{"urgent", contract.FactoryPriorityUrgent, contract.FactoryPriorityUrgent},
		{"high", contract.FactoryPriorityHigh, contract.FactoryPriorityHigh},
		{"low", contract.FactoryPriorityLow, contract.FactoryPriorityLow},
	} {
		stored, canonical, err := factoryNormalizePriority(tc.raw)
		if err != nil {
			t.Fatalf("factoryNormalizePriority(%q): %v", tc.raw, err)
		}
		if stored != tc.stored || canonical != tc.canonical {
			t.Fatalf("factoryNormalizePriority(%q) = (%q, %q), want (%q, %q)", tc.raw, stored, canonical, tc.stored, tc.canonical)
		}
	}
	for _, bad := range []string{"critical", "HIGH", "0", "urgentish"} {
		if _, _, err := factoryNormalizePriority(bad); err == nil {
			t.Fatalf("factoryNormalizePriority(%q) was accepted", bad)
		}
	}
}

// TestFactoryPriorityNormalizeRefusesUnknownTierByName pins the refusal a create
// answers: a structured input refusal naming the field, not a conflict and not a
// silent normal.
func TestFactoryPriorityNormalizeRefusesUnknownTierByName(t *testing.T) {
	req := factoryReq()
	req.Priority = "critical"
	if err := factoryNormalize(&req); err == nil {
		t.Fatal("a create with an unknown tier was accepted")
	} else if refusal, ok := factoryRefusalOf(err); !ok || refusal.Field != "priority" {
		t.Fatalf("refusal = %+v, want one naming the priority field", refusal)
	}
	// A create authored at normal stores "" and keeps an item's bytes identical
	// to one written before priorities existed.
	req = factoryReq()
	req.Priority = "normal"
	if err := factoryNormalize(&req); err != nil {
		t.Fatal(err)
	}
	if req.Priority != "" {
		t.Fatalf("a normal priority stored %q, want the empty canonical form", req.Priority)
	}
	// A stored item's tier is validated too, so a corrupt journal is refused
	// rather than read as normal when the queue schedules it.
	stored := priorityItem("a", "queued", "critical")
	if err := validateFactoryItem(stored); err == nil {
		t.Fatal("an item storing an unknown tier was validated")
	}
}

// TestFactoryEffectivePriorityTransitiveNeedsAndRootDonor proves inheritance
// runs along Needs transitively and names the root donor, not the middle of the
// chain: C urgent needs B normal needs A normal raises both B and A to urgent
// and points both at C (design D2).
func TestFactoryEffectivePriorityTransitiveNeedsAndRootDonor(t *testing.T) {
	a := priorityItem("a", "queued", "")
	b := priorityItem("b", "queued", "")
	b.Needs = []string{"a"}
	c := priorityItem("c", "queued", contract.FactoryPriorityUrgent)
	c.Needs = []string{"b"}

	eff := factoryEffectivePriorities([]FactoryItem{a, b, c})

	if got := priorityOf(t, eff, "c"); got.Own != contract.FactoryPriorityUrgent || got.Effective != contract.FactoryPriorityUrgent || got.InheritedFrom != "" {
		t.Fatalf("c = %+v, want own and effective urgent with no donor", got)
	}
	for _, id := range []string{"b", "a"} {
		got := priorityOf(t, eff, id)
		if got.Own != contract.FactoryPriorityNormal {
			t.Fatalf("%s own = %q, want normal", id, got.Own)
		}
		if got.Effective != contract.FactoryPriorityUrgent {
			t.Fatalf("%s effective = %q, want urgent", id, got.Effective)
		}
		if got.InheritedFrom != "c" {
			t.Fatalf("%s inherited from %q, want the root donor c", id, got.InheritedFrom)
		}
	}
	// An item whose own tier already matches what it would inherit reports no
	// donor: it is urgent on its own merits.
	c2 := priorityItem("c2", "queued", contract.FactoryPriorityUrgent)
	c2.Needs = []string{"d"}
	d := priorityItem("d", "queued", contract.FactoryPriorityUrgent)
	eff = factoryEffectivePriorities([]FactoryItem{c2, d})
	if got := priorityOf(t, eff, "d"); got.InheritedFrom != "" || got.Effective != contract.FactoryPriorityUrgent {
		t.Fatalf("d = %+v, want own urgent with no donor", got)
	}
}

// TestFactoryEffectivePriorityIgnoresDraftStoppedClosedMergedAndNotAlongside
// holds the donation rule: only an owned, unmerged item raises what it needs,
// and NotAlongside is never a prerequisite.
func TestFactoryEffectivePriorityIgnoresDraftStoppedClosedMergedAndNotAlongside(t *testing.T) {
	cases := []struct {
		name   string
		donor  func(*FactoryItem)
		raises bool
	}{
		{"draft does not donate", func(i *FactoryItem) { i.State = "draft" }, false},
		{"stopped does not donate", func(i *FactoryItem) { i.State = "stopped" }, false},
		{"closed does not donate", func(i *FactoryItem) { i.State = "closed" }, false},
		{"discarded does not donate", func(i *FactoryItem) { i.State = "discarded" }, false},
		{"merged does not donate", func(i *FactoryItem) {
			i.State = "queued"
			i.PRs = []FactoryPR{{Number: 1, State: "merged"}}
		}, false},
		{"queued donates", func(i *FactoryItem) { i.State = "queued" }, true},
		{"implementing donates", func(i *FactoryItem) { i.State = "implementing" }, true},
		{"ready donates", func(i *FactoryItem) { i.State = "ready" }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := priorityItem("a", "queued", "")
			donor := priorityItem("b", "queued", contract.FactoryPriorityUrgent)
			donor.Needs = []string{"a"}
			tc.donor(&donor)
			got := priorityOf(t, factoryEffectivePriorities([]FactoryItem{a, donor}), "a")
			if tc.raises {
				if got.Effective != contract.FactoryPriorityUrgent || got.InheritedFrom != "b" {
					t.Fatalf("a = %+v, want urgent inherited from b", got)
				}
				return
			}
			if got.Effective != contract.FactoryPriorityNormal || got.InheritedFrom != "" {
				t.Fatalf("a = %+v, want its own normal tier with no donor", got)
			}
		})
	}

	// NotAlongside is mutual exclusion, not a prerequisite, so it transmits no
	// priority in either direction.
	a := priorityItem("a", "queued", contract.FactoryPriorityLow)
	partner := priorityItem("p", "queued", contract.FactoryPriorityUrgent)
	partner.NotAlongside = []string{"a"}
	a.NotAlongside = []string{"p"}
	eff := factoryEffectivePriorities([]FactoryItem{a, partner})
	for _, id := range []string{"a", "p"} {
		got := priorityOf(t, eff, id)
		if got.Effective != got.Own || got.InheritedFrom != "" {
			t.Fatalf("%s = %+v, want no inheritance over a not-alongside edge", id, got)
		}
	}
}

// TestFactoryEffectivePriorityTieBreakDeterministicByRank proves two donors at
// the same tier always report the same one, chosen by queue order, so a read is
// stable between two passes over one journal.
func TestFactoryEffectivePriorityTieBreakDeterministicByRank(t *testing.T) {
	a := priorityItem("a", "queued", "")
	a.Rank = "5"

	late := priorityItem("z-donor", "queued", contract.FactoryPriorityUrgent)
	late.Needs = []string{"a"}
	late.Rank = "7"
	early := priorityItem("a-donor", "queued", contract.FactoryPriorityUrgent)
	early.Needs = []string{"a"}
	early.Rank = "1"

	// Both orders of the input must answer the same donor.
	for _, items := range [][]FactoryItem{
		{a, late, early},
		{a, early, late},
	} {
		got := priorityOf(t, factoryEffectivePriorities(items), "a")
		if got.Effective != contract.FactoryPriorityUrgent {
			t.Fatalf("a effective = %q, want urgent", got.Effective)
		}
		if got.InheritedFrom != "a-donor" {
			t.Fatalf("a inherited from %q, want the earliest donor a-donor", got.InheritedFrom)
		}
	}
}

// TestFactoryEffectivePriorityCycleGuardOnHandEditedJournal proves a journal
// that holds a cycle among needs — which factoryCheckEdges refuses to write but
// a hand edit can — terminates and yields tiers from the closed vocabulary
// rather than recursing for ever.
func TestFactoryEffectivePriorityCycleGuardOnHandEditedJournal(t *testing.T) {
	a := priorityItem("a", "queued", "")
	b := priorityItem("b", "queued", contract.FactoryPriorityHigh)
	a.Needs = []string{"b"}
	b.Needs = []string{"a"}

	done := make(chan map[string]factoryEffectivePriority, 1)
	go func() { done <- factoryEffectivePriorities([]FactoryItem{a, b}) }()
	var eff map[string]factoryEffectivePriority
	select {
	case eff = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the derivation did not terminate on a cycle among needs")
	}
	for _, id := range []string{"a", "b"} {
		got := priorityOf(t, eff, id)
		if factoryPriorityWeight(got.Effective) > factoryPriorityWeight(got.Own) {
			t.Fatalf("%s = %+v, want an effective tier no worse than its own", id, got)
		}
		for _, tier := range []string{got.Own, got.Effective} {
			if tier != contract.FactoryPriorityUrgent && tier != contract.FactoryPriorityHigh && tier != contract.FactoryPriorityNormal && tier != contract.FactoryPriorityLow {
				t.Fatalf("%s reported %q, which is not a tier", id, tier)
			}
		}
	}
}

// TestFactoryStatusesServeEffectivePriorityAndInheritedFrom proves the status
// route serves the same derivation the queue does, carrying canonical tiers
// rather than the sparse stored form (design D2, D6).
func TestFactoryStatusesServeEffectivePriorityAndInheritedFrom(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	dependency := statusItem(t, store, "dependency", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})
	urgent := statusItem(t, store, "urgent", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Priority = contract.FactoryPriorityUrgent
		dst.Needs = []string{dependency.ID}
		return nil
	})

	api := &factoryAPI{store: store}
	statuses := api.Statuses(context.Background())

	got, ok := statuses.Statuses[dependency.ID]
	if !ok {
		t.Fatalf("no status served for the dependency")
	}
	if got.Priority != contract.FactoryPriorityNormal {
		t.Fatalf("dependency priority = %q, want the canonical normal", got.Priority)
	}
	if got.EffectivePriority != contract.FactoryPriorityUrgent {
		t.Fatalf("dependency effectivePriority = %q, want urgent", got.EffectivePriority)
	}
	if got.InheritedFrom != urgent.ID {
		t.Fatalf("dependency inheritedFrom = %q, want %q", got.InheritedFrom, urgent.ID)
	}

	own, ok := statuses.Statuses[urgent.ID]
	if !ok {
		t.Fatalf("no status served for the urgent item")
	}
	if own.Priority != contract.FactoryPriorityUrgent || own.EffectivePriority != contract.FactoryPriorityUrgent || own.InheritedFrom != "" {
		t.Fatalf("urgent status = %+v, want own and effective urgent with no donor", own)
	}
}

// TestFactoryPrioritySurvivesTheJournal proves the stored tier is journalled in
// its sparse form and read back, so a normal item keeps the bytes it always had
// and an urgent one survives a reopen (design D6).
func TestFactoryPrioritySurvivesTheJournal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	req := factoryReq()
	req.RequestID = "urgent-create"
	req.Priority = contract.FactoryPriorityUrgent
	item, err := store.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if item.Priority != contract.FactoryPriorityUrgent || item.Draft.Priority != contract.FactoryPriorityUrgent {
		t.Fatalf("created item priority = %q / draft %q, want urgent on both", item.Priority, item.Draft.Priority)
	}
	plainReq := factoryReq()
	plainReq.RequestID = "normal-create"
	plain, err := store.Create(plainReq, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(encoded); containsKey(got, `"priority"`) {
		t.Fatalf("a normal item wrote a priority key: %s", got)
	}
	store.Close()

	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	back, err := reopened.Get(item.ID)
	if err != nil {
		t.Fatalf("item %s did not replay: %v", item.ID, err)
	}
	if back.Priority != contract.FactoryPriorityUrgent {
		t.Fatalf("replayed priority = %q, want urgent", back.Priority)
	}
}

// containsKey reports whether the JSON object text holds the given key at its
// top level, which is what "the field was omitted" means for a journal record.
func containsKey(object, key string) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(object), &fields); err != nil {
		return false
	}
	_, ok := fields[key[1:len(key)-1]]
	return ok
}

// setPriorityCommand is one `set_priority` command with a reason, in the shape
// the route and the MCP tool both send.
func setPriorityCommand(requestID, tier, reason string) FactoryCommand {
	return FactoryCommand{
		Kind: "set_priority", RequestID: requestID, Reason: reason,
		Queue: &FactoryQueueCommand{Priority: tier},
	}
}

// TestFactorySetPriorityCommandTakesEveryLiveState proves the command is
// admitted wherever a queue decision still makes sense, and refused once the
// item is ending (design D5).
func TestFactorySetPriorityCommandTakesEveryLiveState(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	for _, state := range []string{"draft", "queued", "implementing", "checking", "repairing", "reviewing", "ready"} {
		t.Run(state, func(t *testing.T) {
			peer := FactoryItem{ID: "peer", Title: "a peer", State: "queued", Priority: contract.FactoryPriorityUrgent, Rank: "1"}
			item := FactoryItem{ID: "item", Title: "the item", State: state, Rank: "5"}
			if state == "draft" {
				// A draft has no place in the queue until it is approved.
				item.Rank = ""
			}
			all := []FactoryItem{peer, item}
			view, items := priorityQueueItems(all)

			i := item
			if err := factoryApplyCommandFrom(&i, setPriorityCommand("r", contract.FactoryPriorityUrgent, "drop everything"), nil, false, nil, view, items, now); err != nil {
				t.Fatalf("set_priority on a %s item: %v", state, err)
			}
			if i.Priority != contract.FactoryPriorityUrgent {
				t.Fatalf("priority = %q, want urgent", i.Priority)
			}
			last := i.History[len(i.History)-1]
			if last.Kind != "priority_changed" || last.Message != "normal -> urgent: drop everything" {
				t.Fatalf("history event = %+v, want the change and its reason", last)
			}
			if state == "draft" {
				// A draft records the tier twice and takes no rank yet: approval
				// places it at the bottom of its own tier.
				if i.Draft.Priority != contract.FactoryPriorityUrgent || i.Rank != "" {
					t.Fatalf("draft priority = %q rank = %q, want the tier on both and no new rank", i.Draft.Priority, i.Rank)
				}
				return
			}
			if i.Rank <= peer.Rank {
				t.Fatalf("rank = %q, want it at the bottom of the urgent tier, after %q", i.Rank, peer.Rank)
			}
		})
	}
}

// TestFactorySetPriorityCommandRefusesEndingStates proves a queue decision is
// refused once the item has stopped or is ending: it holds no place in the
// queue for the decision to be about (design D5).
func TestFactorySetPriorityCommandRefusesEndingStates(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	for _, state := range []string{"stopping", "stopped", "closed", "discarded"} {
		t.Run(state, func(t *testing.T) {
			item := FactoryItem{ID: "item", Title: "the item", State: state, Rank: "5"}
			_, items := priorityQueueItems([]FactoryItem{item})
			i := item
			err := factoryApplyCommandFrom(&i, setPriorityCommand("r", contract.FactoryPriorityHigh, ""), nil, false, nil, nil, items, now)
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("set_priority on a %s item = %v, want a conflict", state, err)
			}
			if i.Priority != "" || len(i.History) != 0 {
				t.Fatalf("the refused command changed the item: %+v", i)
			}
		})
	}
}

// TestFactorySetPriorityIsIdempotentOnRank proves setting an item to the tier it
// already holds is a no-op on its rank: bulk-setting a submission must not
// reshuffle the members that were already there (design D5).
func TestFactorySetPriorityIsIdempotentOnRank(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "item", Title: "the item", State: "queued", Priority: contract.FactoryPriorityHigh, Rank: "7"}
	_, items := priorityQueueItems([]FactoryItem{item})

	i := item
	if err := factoryApplyCommandFrom(&i, setPriorityCommand("r", contract.FactoryPriorityHigh, "same tier"), nil, false, nil, nil, items, now); err != nil {
		t.Fatalf("set_priority to the item's own tier: %v", err)
	}
	if i.Rank != "7" {
		t.Fatalf("rank = %q, want the position a person gave it unchanged", i.Rank)
	}
	if i.Priority != contract.FactoryPriorityHigh {
		t.Fatalf("priority = %q, want high", i.Priority)
	}
	if len(i.History) != 0 {
		t.Fatalf("history = %+v, want no event when nothing changed", i.History)
	}

	// The canonical spelling of the same tier is the same command.
	plain := FactoryItem{ID: "plain", Title: "another item", State: "queued", Rank: "8"}
	_, items = priorityQueueItems([]FactoryItem{plain})
	p := plain
	if err := factoryApplyCommandFrom(&p, setPriorityCommand("r2", contract.FactoryPriorityNormal, ""), nil, false, nil, nil, items, now); err != nil {
		t.Fatalf("set_priority to normal on a normal item: %v", err)
	}
	if p.Rank != "8" || len(p.History) != 0 {
		t.Fatalf("a normal item moved: rank=%q history=%+v", p.Rank, p.History)
	}
}

// TestFactorySetPrioritySucceedsUnderAnInheritedFloor proves the stored tier is
// the person's to set even while a dependent holds the item up, and that the
// elevation is still visible afterwards: a refusal here would make an item's own
// priority immutable for as long as anything needs it (design D5).
func TestFactorySetPrioritySucceedsUnderAnInheritedFloor(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	dependency := FactoryItem{ID: "dep", Title: "the dependency", State: "queued", Rank: "1"}
	urgent := FactoryItem{ID: "urgent", Title: "the urgent fix", State: "queued", Priority: contract.FactoryPriorityUrgent, Rank: "2", Needs: []string{"dep"}}
	_, items := priorityQueueItems([]FactoryItem{dependency, urgent})

	i := dependency
	if err := factoryApplyCommandFrom(&i, setPriorityCommand("r", contract.FactoryPriorityLow, "background now"), nil, false, nil, nil, items, now); err != nil {
		t.Fatalf("set_priority below the inherited floor: %v", err)
	}
	if i.Priority != contract.FactoryPriorityLow {
		t.Fatalf("stored priority = %q, want the tier the person asked for", i.Priority)
	}
	// The read side reports both, so the elevation the move did not remove is
	// still visible.
	eff := factoryEffectivePriorities([]FactoryItem{i, urgent})
	got := eff[i.ID]
	if got.Own != contract.FactoryPriorityLow || got.Effective != contract.FactoryPriorityUrgent || got.InheritedFrom != urgent.ID {
		t.Fatalf("derived priority = %+v, want own low, effective urgent from %q", got, urgent.ID)
	}
}

// TestFactorySetPriorityRefusesAnUnknownTier pins the refusal shape a bad tier
// answers: an input refusal, before anything is written.
func TestFactorySetPriorityRefusesAnUnknownTier(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "item", Title: "the item", State: "queued", Rank: "5"}
	_, items := priorityQueueItems([]FactoryItem{item})
	i := item
	err := factoryApplyCommandFrom(&i, setPriorityCommand("r", "critical", ""), nil, false, nil, nil, items, now)
	if !errors.Is(err, errFactoryInput) {
		t.Fatalf("unknown tier = %v, want an input refusal", err)
	}
	if i.Priority != "" {
		t.Fatalf("the refused command changed the item to %q", i.Priority)
	}
}

// TestFactoryPrioritySurvivesCompaction proves a stored tier is a journalled
// field and nothing else: it survives a format-2 compaction and a reopen.
func TestFactoryPrioritySurvivesCompaction(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	urgentReq := factoryReq()
	urgentReq.RequestID = "compaction-urgent"
	urgentReq.Priority = contract.FactoryPriorityUrgent
	urgent, err := store.Create(urgentReq, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	plainReq := factoryReq()
	plainReq.RequestID = "compaction-plain"
	plain, err := store.Create(plainReq, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	low, err := store.Update(plain.ID, "compaction-low", plain.Version, json.RawMessage(`{"low":true}`), func(dst *FactoryItem) error {
		dst.Priority = contract.FactoryPriorityLow
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Compaction runs on open, so the reopen below writes the format-2 preamble
	// and replays from it.
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	for _, want := range []struct{ id, tier string }{
		{urgent.ID, contract.FactoryPriorityUrgent},
		{low.ID, contract.FactoryPriorityLow},
	} {
		got, err := reopened.Get(want.id)
		if err != nil {
			t.Fatalf("read %s after compaction: %v", want.id, err)
		}
		if got.Priority != want.tier {
			t.Fatalf("priority of %s after compaction = %q, want %q", want.id, got.Priority, want.tier)
		}
	}
}
