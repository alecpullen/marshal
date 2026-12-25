package bridge

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests pin the watcher's pure half (MA-3 task 1): what in one factory
// read is worth telling (D5), the flap the gather window forgives, and the
// pacing an update obeys (D6, D7). Each is a table so the next state is a row.

// watcherItem is one changed item with just what the watcher reads.
func watcherItem(id, title, state string) FactoryItem {
	return FactoryItem{ID: id, Title: title, State: state}
}

// watcherOwnHistory is an item whose latest change was Marshal's own: an
// operation the bridge's own limits admitted.
func watcherOwnHistory(id, state string) FactoryItem {
	item := watcherItem(id, "Retry the parser fix", state)
	item.History = []FactoryEvent{{Kind: "retry",
		Provenance: &FactoryProvenance{ClientID: "c", Action: "act",
			AuthorityOrigin: factoryAuthorityOriginMarshalLimits}},
	}
	return item
}

// watcherHealth answers the health a test asks with.
func watcherHealth(scheduler string) contract.FactoryHealth {
	return contract.FactoryHealth{Scheduler: scheduler}
}

func TestNotableStates(t *testing.T) {
	// An entry into one of D5's states is notable, from anywhere; a move
	// between two states that are not on the list is the factory working.
	for _, row := range []struct {
		state string
		want  bool
	}{
		{"needs_input", true},
		{"recovering", true},
		{"stopped", true},
		{"ready", true},
		{"closed", true},
		{"checking", false},
		{"approved", false},
		{"draft", false},
		{"discarded", false},
	} {
		prev := map[string]string{"item-a": "checking"}
		items := []FactoryItem{watcherItem("item-a", "Ship the parser fix", row.state)}
		got := marshalNotableChanges(prev, items, nil, watcherHealth(factorySchedulerRunning))
		if want := row.want; want != (len(got) == 1) {
			t.Errorf("state %q gave %d notables, want notable=%v (%v)", row.state, len(got), want, got)
			continue
		}
		if !row.want {
			continue
		}
		n := got[0]
		if n.ItemID != "item-a" || n.From != "checking" || n.To != row.state || n.Title != "Ship the parser fix" {
			t.Errorf("notable = %+v, want the item's change from checking", n)
		}
		if n.Detail == "" {
			t.Errorf("state %q carried no words", row.state)
		}
		if n.Urgent {
			t.Errorf("an item's change is never urgent")
		}
	}
}

func TestNotableCommittedItem(t *testing.T) {
	prev := map[string]string{"item-a": "checking"}
	items := []FactoryItem{watcherItem("item-a", "Ship the parser fix", "approved")}

	// Any state change of a committed item is notable, list or no list.
	got := marshalNotableChanges(prev, items, map[string]bool{"item-a": true}, watcherHealth(factorySchedulerRunning))
	if len(got) != 1 || got[0].ItemID != "item-a" || got[0].From != "checking" || got[0].To != "approved" {
		t.Fatalf("a committed item's change = %+v, want one notable from checking to approved", got)
	}

	// And no read at all holds nothing back: an item that did not move since
	// it was read is not a change to retell.
	same := marshalNotableChanges(map[string]string{"item-a": "approved"},
		[]FactoryItem{watcherItem("item-a", "Ship the parser fix", "approved")},
		map[string]bool{"item-a": true}, watcherHealth(factorySchedulerRunning))
	if len(same) != 0 {
		t.Fatalf("an unchanged committed item gave %v, want none", same)
	}
}

func TestNotableFlapDropped(t *testing.T) {
	state := "checking"
	prev := map[string]string{"item-a": state}
	// The item moved away and came back before it was read: the latest read is
	// the state it was last read at, so there is no story.
	items := []FactoryItem{watcherItem("item-a", "Ship the parser fix", state)}
	got := marshalNotableChanges(prev, items, nil, watcherHealth(factorySchedulerRunning))
	if len(got) != 0 {
		t.Fatalf("a flap read back at %q gave %v, want none", state, got)
	}
}

func TestNotableOwnActionSkipped(t *testing.T) {
	own := watcherOwnHistory("item-b", "recovering")

	// The retry Marshal itself ran is not a change to tell it about.
	got := marshalNotableChanges(map[string]string{}, []FactoryItem{own}, nil, watcherHealth(factorySchedulerRunning))
	if len(got) != 0 {
		t.Fatalf("Marshal's own action gave %v, want none", got)
	}

	// A press of a card Marshal raised is Marshal's own too.
	pressed := watcherItem("item-c", "The conflict merge", "closed")
	pressed.History = []FactoryEvent{{Kind: "merge_pr",
		Provenance: &FactoryProvenance{ClientID: "c", RequestID: "marshal-answer-dec-1-merge"}}}
	if got := marshalNotableChanges(map[string]string{}, []FactoryItem{pressed}, nil, watcherHealth(factorySchedulerRunning)); len(got) != 0 {
		t.Fatalf("a pressed card gave %v, want none", got)
	}
	// A change of an ordinary person's command stays notable.
	person := watcherItem("item-d", "The ordinary fix", "stopped")
	person.History = []FactoryEvent{{Kind: "stop",
		Provenance: &FactoryProvenance{ClientID: "c", RequestID: "person-1"}}}
	if got := marshalNotableChanges(map[string]string{}, []FactoryItem{person}, nil, watcherHealth(factorySchedulerRunning)); len(got) != 1 {
		t.Fatalf("a person's own command gave %v, want one", got)
	}

	// Unless the item is committed: then Marshal hears about it whatever made
	// it move, because the commitment is Marshal's own promise to follow.
	if got := marshalNotableChanges(map[string]string{}, []FactoryItem{own},
		map[string]bool{"item-b": true}, watcherHealth(factorySchedulerRunning)); len(got) != 1 {
		t.Fatalf("a committed item Marshal moved itself gave %v, want one", got)
	}
}

func TestSchedulerNotableOnce(t *testing.T) {
	// The scheduler stopping is one urgent notable.
	got := marshalNotableChanges(nil, nil, nil, watcherHealth(factorySchedulerStopped))
	if len(got) != 1 || !got[0].Urgent || got[0].ItemID != "" {
		t.Fatalf("a stopped scheduler gave %v, want one urgent change", got)
	}
	if detail := got[0].Detail; detail == "" {
		t.Fatal("a stopped scheduler said nothing")
	}
	// A stuck pass is the second one.
	got = marshalNotableChanges(nil, nil, nil, watcherHealth(factorySchedulerStuck))
	if len(got) != 1 || !got[0].Urgent {
		t.Fatalf("a stuck pass gave %v, want one urgent change", got)
	}
	// Waiting, paused and running are not urgent: waiting is start-up and a
	// pause is the person's own halt.
	for _, state := range []string{factorySchedulerWaiting, factorySchedulerPaused, factorySchedulerRunning} {
		if got := marshalNotableChanges(nil, nil, nil, watcherHealth(state)); len(got) != 0 {
			t.Fatalf("a %s scheduler gave %v, want none", state, got)
		}
	}
	// And the pure read says when the condition is over.
	if !marshalSchedulerClears(watcherHealth(factorySchedulerRunning)) {
		t.Fatal("a running scheduler did not clear the urgent condition")
	}
	if marshalSchedulerClears(watcherHealth(factorySchedulerStopped)) {
		t.Fatal("a stopped scheduler cleared its own condition")
	}
}

func TestUpdateDuePacing(t *testing.T) {
	held := []marshalNotable{{ItemID: "item-a", To: "needs_input"}}
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	one := func(st marshalPace, when time.Time) bool {
		return marshalUpdateDue(st, held, when)
	}

	// Not before the gather is out.
	if one(marshalPace{FirstHeldAt: now.Add(-59 * time.Second)}, now) {
		t.Fatal("an update was due 59 seconds after the first held change")
	}
	if !one(marshalPace{FirstHeldAt: now.Add(-marshalGather)}, now) {
		t.Fatal("an update was not due at the gather")
	}
	// Nothing marks the hold: not due.
	if one(marshalPace{}, now) {
		t.Fatal("an update was due with no hold recorded")
	}

	// The gap since the last update holds the next one.
	recent := marshalPace{FirstHeldAt: now.Add(-2 * marshalGather), LastUpdateAt: now.Add(-marshalUpdateGap + time.Second)}
	if one(recent, now) {
		t.Fatal("an update was due inside the gap since the last one")
	}
	if !one(marshalPace{FirstHeldAt: now.Add(-2 * marshalGather), LastUpdateAt: now.Add(-marshalUpdateGap)}, now) {
		t.Fatal("an update was not due when the gap stood")
	}

	// The person's quiet holds the next one.
	spoke := marshalPace{FirstHeldAt: now.Add(-2 * marshalGather), LastPersonAt: now.Add(-marshalPersonQuiet + time.Second)}
	if one(spoke, now) {
		t.Fatal("an update was due inside the person's quiet")
	}
	if !one(marshalPace{FirstHeldAt: now.Add(-2 * marshalGather), LastPersonAt: now.Add(-marshalPersonQuiet)}, now) {
		t.Fatal("an update was not due after the person's quiet")
	}
	if !one(marshalPace{FirstHeldAt: now.Add(-2 * marshalGather)}, now) {
		t.Fatal("an update was not due with no person heard at all")
	}

	// Paused holds everything.
	if one(marshalPace{Paused: true, FirstHeldAt: now.Add(-2 * marshalGather)}, now) {
		t.Fatal("a paused watch was due")
	}
	// Busy holds everything too: the changes wait for the turn.
	if one(marshalPace{Busy: true, FirstHeldAt: now.Add(-2 * marshalGather)}, now) {
		t.Fatal("a busy conversation was due")
	}
}

func TestUrgentSkipsWaitNotBusy(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	urgent := []marshalNotable{{Title: "the factory scheduler", Detail: "stopped", Urgent: true}}

	// No gather, no gap: the urgent one is due at once.
	st := marshalPace{FirstHeldAt: now}
	if !marshalUpdateDue(st, urgent, now) {
		t.Fatal("an urgent change was not due at once")
	}
	// An earlier update does not hold it either.
	st.LastUpdateAt = now.Add(-time.Second)
	if !marshalUpdateDue(st, urgent, now) {
		t.Fatal("an urgent change waited for the gap since the last update")
	}
	// The person's quiet still holds it: D7 is the one rule it does not skip.
	st.LastPersonAt = now.Add(-time.Minute)
	if marshalUpdateDue(st, urgent, now) {
		t.Fatal("an urgent change talked over a person who had just spoken")
	}
	// And a turn in flight holds it, as it holds everything.
	st.LastPersonAt = time.Time{}
	st.Busy = true
	if marshalUpdateDue(st, urgent, now) {
		t.Fatal("an urgent change started while a turn was running")
	}
}

// TestPersonChangeIsQuiet pins which latest journal entries are the person's
// own act (M15): those changes are held and told with the next update, not a
// reason for one.
func TestPersonChangeIsQuiet(t *testing.T) {
	cases := []struct {
		name  string
		item  FactoryItem
		quiet bool
	}{
		{"approve", personChangeItem("checking", "approve", false, nil), true},
		{"answer", personChangeItem("checking", "answer", false, nil), true},
		{"accept", personChangeItem("checking", "accept", false, nil), true},
		{"retry", personChangeItem("checking", "retry", false, nil), true},
		{"closed_by_person", personChangeItem("checking", "closed_by_person", false, nil), true},
		{"stop_requested", personChangeItem("checking", "stop_requested", false, nil), true},
		{"stop_requested auto", personChangeItem("checking", "stop_requested", true, nil), false},
		{"stopped", personChangeItem("checking", "stopped", false, nil), true},
		{"stopped auto", personChangeItem("checking", "stopped", true, nil), false},
		{"closed state", personChangeItem("closed", "pr_closed", false, nil), true},
		{"another kind", personChangeItem("checking", "recovery", false, nil), false},
		{"Marshal's own retry", personChangeItem("checking", "retry", false,
			&FactoryProvenance{ClientID: "c", AuthorityOrigin: factoryAuthorityOriginMarshalLimits}), false},
		{"no history", FactoryItem{ID: "item-none", State: "closed"}, false},
	}
	for _, row := range cases {
		if got := marshalPersonChange(row.item); got != row.quiet {
			t.Errorf("%s: person change = %v, want %v", row.name, got, row.quiet)
		}
	}
}

func personChangeItem(state, kind string, auto bool, p *FactoryProvenance) FactoryItem {
	return FactoryItem{
		ID:    "item-person",
		State: state,
		History: []FactoryEvent{{
			Kind: kind, Auto: auto, Provenance: p,
		}},
	}
}

// TestMarshalRoutine pins W1 and W2: entering a waking state is not routine,
// any other state is, and a change that finishes an open commitment is never
// routine whatever state it lands in.
func TestMarshalRoutine(t *testing.T) {
	for _, row := range []struct {
		state string
		want  bool
	}{
		{"needs_input", false},
		{"recovering", false},
		{"stopped", false},
		{"ready", false},
		{"closed", true},
		{"checking", true},
		{"reviewing", true},
		{"repairing", true},
		{"approved", true},
		{"draft", true},
		{"", true},
	} {
		if got := marshalRoutine(row.state, false); got != row.want {
			t.Errorf("marshalRoutine(%q, false) = %v, want %v", row.state, got, row.want)
		}
		if marshalRoutine(row.state, true) {
			t.Errorf("marshalRoutine(%q, true) = true, want false: finishing a commitment wakes", row.state)
		}
	}
}

// TestRoutineAloneWaitsAnHour pins W3: routine news held on its own starts no
// update until the hour is out, and does at the hour.
func TestRoutineAloneWaitsAnHour(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	held := []marshalNotable{{ItemID: "item-a", To: "reviewing", Routine: true}}

	if marshalUpdateDue(marshalPace{RoutineHeldAt: now.Add(-59 * time.Minute)}, held, now) {
		t.Fatal("a routine change alone was due after 59 minutes")
	}
	if !marshalUpdateDue(marshalPace{RoutineHeldAt: now.Add(-marshalRoutineWait)}, held, now) {
		t.Fatal("a routine change alone was not due after an hour")
	}
	// With no routine hold recorded it is never due on its own.
	if marshalUpdateDue(marshalPace{FirstHeldAt: now.Add(-2 * marshalRoutineWait)}, held, now) {
		t.Fatal("a routine change with no routine hold recorded was due")
	}
}

// TestRoutineRidesWithAWakingChange pins W2: a routine change does not delay
// or block an update that a waking change starts.
func TestRoutineRidesWithAWakingChange(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	held := []marshalNotable{
		{ItemID: "item-a", To: "ready"},
		{ItemID: "item-b", To: "reviewing", Routine: true},
	}
	if got := marshalLoud(held); got != 1 {
		t.Fatalf("marshalLoud = %d, want only the waking change counted", got)
	}
	// The waking change is due at the ordinary gather, long before the routine
	// hour.
	if !marshalUpdateDue(marshalPace{FirstHeldAt: now.Add(-marshalGather)}, held, now) {
		t.Fatal("a waking change with a routine change beside it was not due at the gather")
	}
}

// TestRoutineHourStillWaitsForThePerson pins W4: the routine hour skips the
// gather, never the busy turn, the pause, the person's quiet or the gap since
// the last update.
func TestRoutineHourStillWaitsForThePerson(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	held := []marshalNotable{{ItemID: "item-a", To: "reviewing", Routine: true}}
	base := func() marshalPace {
		return marshalPace{RoutineHeldAt: now.Add(-marshalRoutineWait)}
	}

	if !marshalUpdateDue(base(), held, now) {
		t.Fatal("a routine hour was not due with everything else clear")
	}
	busy := base()
	busy.Busy = true
	if marshalUpdateDue(busy, held, now) {
		t.Fatal("a routine hour started while a turn was running")
	}
	paused := base()
	paused.Paused = true
	if marshalUpdateDue(paused, held, now) {
		t.Fatal("a routine hour started while the watch was paused")
	}
	spoke := base()
	spoke.LastPersonAt = now.Add(-marshalPersonQuiet + time.Second)
	if marshalUpdateDue(spoke, held, now) {
		t.Fatal("a routine hour talked over a person who had just spoken")
	}
	gap := base()
	gap.LastUpdateAt = now.Add(-marshalUpdateGap + time.Second)
	if marshalUpdateDue(gap, held, now) {
		t.Fatal("a routine hour skipped the gap since the last update")
	}
}
