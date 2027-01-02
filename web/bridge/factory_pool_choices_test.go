package bridge

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// choiceRowsFor runs the same planner, selection and row states poolChoices
// runs for one pool and tier, with the capacity the test states.
func choiceRowsFor(settings FactoryHostSettings, routes []FactoryProviderPoolRoute, tier string, capacity map[string]factoryPoolCapacity, maySpill func(string, string) bool, now time.Time) []FactoryPoolChoiceRow {
	order := factoryPoolOrderFor(settings, "pilot", tier)
	planned := factoryPlanPoolRoutes(routes, settings.ProviderBudgets, tier, order, settings.WaitForFullSpeed, maySpill)
	chosen, _, found := factorySelectPoolRoute(planned, capacity, now)
	inPlan := map[string]bool{}
	for _, p := range planned {
		inPlan[p.Route.Model] = true
	}
	return poolChoiceRows(routes, settings, tier, order, capacity, inPlan, found, chosen, now, factoryShareRunGroups(planned, settings), nil)
}

// TestPoolChoicesNeverCallAPlannedRowKept pins the case that said "kept" and
// "Next" on one row: a pool with no unlimited route keeps its listed order, so
// its metered route is planned and is the next turn, not a kept one.
func TestPoolChoicesNeverCallAPlannedRowKept(t *testing.T) {
	settings := choicePoolSettings(4, 4)
	settings.ProviderBudgets["beta"] = FactoryProviderBudget{Turns: 4, Kind: contract.FactoryProviderMetered}
	routes := schedulePoolRoutes()
	rows := choiceRowsFor(settings, routes, contract.FactoryPriorityNormal, map[string]factoryPoolCapacity{}, func(string, string) bool { return false }, time.Now())
	for _, row := range rows {
		if row.State == contract.FactoryPoolKept {
			t.Fatalf("row %+v is kept, but the planner keeps it in order", row)
		}
	}
	if got := nextModel(rows); got != "alpha/model" {
		t.Fatalf("next = %q, want alpha/model (the first planned route)", got)
	}
}

func rowStates(rows []FactoryPoolChoiceRow) map[string]string {
	out := map[string]string{}
	for _, row := range rows {
		out[row.Model] = row.State
	}
	return out
}

func nextModel(rows []FactoryPoolChoiceRow) string {
	next := ""
	for _, row := range rows {
		if row.Next {
			if next != "" {
				return "two rows are next"
			}
			next = row.Model
		}
	}
	return next
}

// TestPoolChoicesNameTheNextRow pins the picture the Order page draws: with the
// unlimited beta route at full speed and the metered alpha route spilling only
// under its share, the next normal turn is beta, and alpha says it is kept.
func TestPoolChoicesNameTheNextRow(t *testing.T) {
	settings := choicePoolSettings(4, 4)
	routes := schedulePoolRoutes()
	rows := choiceRowsFor(settings, routes, contract.FactoryPriorityNormal, map[string]factoryPoolCapacity{}, func(string, string) bool { return false }, time.Now())
	if len(rows) != 2 || rows[0].Model != "alpha/model" || rows[1].Model != "beta/model" {
		t.Fatalf("rows = %+v, want alpha then beta in the pool's order", rows)
	}
	if rows[0].State != contract.FactoryPoolKept || rows[1].State != contract.FactoryPoolOpen {
		t.Fatalf("states = %+v, want alpha kept and beta open", rows)
	}
	if got := nextModel(rows); got != "beta/model" {
		t.Fatalf("next = %q, want beta/model", got)
	}
}

// TestPoolChoicesAgreeWithARealTurn pins that the row marked next is the route
// a real turn of the same tier is given: the choice is made by the same
// selection, over the same reservations, for each tier and capacity.
func TestPoolChoicesAgreeWithARealTurn(t *testing.T) {
	cases := []struct {
		name       string
		settings   FactoryHostSettings
		dispatched int
	}{
		{"open pool", choicePoolSettings(4, 4), 0},
		{"primary part used", choicePoolSettings(4, 4), 3},
		{"primary full", choicePoolSettings(2, 4), 2},
		{"both part used", choicePoolSettings(2, 3), 4},
		{"pool full", choicePoolSettings(1, 1), 2},
		{"wait for full speed", func() FactoryHostSettings {
			s := choicePoolSettings(2, 4)
			s.WaitForFullSpeed = true
			s.ProviderBudgets["beta"] = FactoryProviderBudget{Turns: 4, FullSpeedTurns: 1, Kind: contract.FactoryProviderUnlimited}
			return s
		}(), 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, _, err := s.PutHostSettings(tc.settings, ""); err != nil {
				t.Fatalf("seed host settings: %v", err)
			}
			clock := &safeClock{at: time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC)}
			fx := newPoolBlockEffects()
			c := NewFactoryController(s, fx, clock.now)
			defer c.Quiesce()
			for n := 0; n < tc.dispatched; n++ {
				item := schedulePoolItem(t, s, fmt.Sprintf("agree-%d", n), schedulePoolRoutes(), clock.now())
				dispatchPoolTurn(t, c, s, fx, item.ID)
			}
			routes := schedulePoolRoutes()
			for _, tier := range []string{contract.FactoryPriorityHigh, contract.FactoryPriorityNormal, contract.FactoryPriorityLow} {
				probe := FactoryItem{ID: "probe-" + tier, Priority: tier, Approvals: []FactoryApproval{{Config: FactoryConfig{ImplementerPool: "pilot"}}}}
				route, _, ok := c.choosePoolRoute(probe, "implement", routes)
				choices := c.poolChoices()
				var rows []FactoryPoolChoiceRow
				for _, choice := range choices {
					if choice.Pool == "pilot" && choice.Tier == tier {
						rows = choice.Rows
					}
				}
				if rows == nil {
					t.Fatalf("%s: no choice for tier %s", tc.name, tier)
				}
				if !ok {
					if got := nextModel(rows); got != "" {
						t.Fatalf("%s/%s: next is %q but a real turn finds no route", tc.name, tier, got)
					}
					continue
				}
				if got := nextModel(rows); got != route.Model {
					t.Fatalf("%s/%s: next is %q but a real turn takes %q", tc.name, tier, got, route.Model)
				}
			}
		})
	}
}

// waitingPoolSettings is choicePoolSettings with a normal turn waiting for a
// full-speed lane rather than running beyond it.
func waitingPoolSettings() FactoryHostSettings {
	s := choicePoolSettings(4, 4)
	s.WaitForFullSpeed = true
	return s
}

// TestPoolChoicesSayWhyARowIsClosed pins one state per row: each row's state is
// the first that holds, and a row the next turn would take is marked next.
func TestPoolChoicesSayWhyARowIsClosed(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	routes := schedulePoolRoutes()
	cases := []struct {
		name      string
		settings  FactoryHostSettings
		tier      string
		capacity  map[string]factoryPoolCapacity
		maySpill  bool
		alpha     string
		beta      string
		nextModel string
	}{
		{"held route is paused", choicePoolSettings(4, 4), contract.FactoryPriorityHigh,
			map[string]factoryPoolCapacity{"alpha": {Held: true}}, true,
			contract.FactoryPoolPaused, contract.FactoryPoolOpen, "beta/model"},
		{"timed route is paused", choicePoolSettings(4, 4), contract.FactoryPriorityHigh,
			map[string]factoryPoolCapacity{"alpha": {Until: now.Add(time.Hour)}}, true,
			contract.FactoryPoolPaused, contract.FactoryPoolOpen, "beta/model"},
		{"reserved to the cap is full", choicePoolSettings(4, 4), contract.FactoryPriorityHigh,
			map[string]factoryPoolCapacity{"alpha": {Turns: 4, Reserved: 4}}, true,
			contract.FactoryPoolFull, contract.FactoryPoolOpen, "beta/model"},
		{"full speed lanes busy while waiting is full", waitingPoolSettings(), contract.FactoryPriorityNormal,
			map[string]factoryPoolCapacity{"beta": {Turns: 4, FullSpeed: 1, Reserved: 1}}, false,
			contract.FactoryPoolKept, contract.FactoryPoolFull, ""},
		{"beyond the full speed lanes is slower", choicePoolSettings(4, 4), contract.FactoryPriorityHigh,
			map[string]factoryPoolCapacity{"alpha": {Held: true}, "beta": {Turns: 4, FullSpeed: 1, Reserved: 1}}, true,
			contract.FactoryPoolPaused, contract.FactoryPoolSlower, "beta/model"},
		{"metered past its spill share is kept", choicePoolSettings(4, 4), contract.FactoryPriorityNormal,
			map[string]factoryPoolCapacity{}, false,
			contract.FactoryPoolKept, contract.FactoryPoolOpen, "beta/model"},
		{"free route is open and next", choicePoolSettings(4, 4), contract.FactoryPriorityHigh,
			map[string]factoryPoolCapacity{}, true,
			contract.FactoryPoolOpen, contract.FactoryPoolOpen, "alpha/model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			maySpill := func(string, string) bool { return tc.maySpill }
			rows := choiceRowsFor(tc.settings, routes, tc.tier, tc.capacity, maySpill, now)
			states := rowStates(rows)
			if states["alpha/model"] != tc.alpha || states["beta/model"] != tc.beta {
				t.Fatalf("states = %+v, want alpha %s and beta %s", states, tc.alpha, tc.beta)
			}
			if got := nextModel(rows); got != tc.nextModel {
				t.Fatalf("next = %q, want %q", got, tc.nextModel)
			}
		})
	}
}

// TestPoolChoicesCarryTheUntilOfAPausedRow pins that a paused row says when it
// opens again, and that a row with no known time says nothing.
func TestPoolChoicesCarryTheUntilOfAPausedRow(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	until := now.Add(20 * time.Minute)
	rows := choiceRowsFor(choicePoolSettings(4, 4), schedulePoolRoutes(), contract.FactoryPriorityHigh,
		map[string]factoryPoolCapacity{"alpha": {Until: until}}, func(string, string) bool { return true }, now)
	if rows[0].Until == nil || !rows[0].Until.Equal(until) {
		t.Fatalf("alpha's until = %v, want %v", rows[0].Until, until)
	}
	if rows[1].Until != nil {
		t.Fatalf("an open row's until = %v, want none", rows[1].Until)
	}
}

// TestPoolChoicesWithEveryRowClosed pins that when no row is open no row is next.
func TestPoolChoicesWithEveryRowClosed(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	rows := choiceRowsFor(choicePoolSettings(4, 4), schedulePoolRoutes(), contract.FactoryPriorityHigh,
		map[string]factoryPoolCapacity{"alpha": {Held: true}, "beta": {Held: true}}, func(string, string) bool { return true }, now)
	for _, row := range rows {
		if row.Next {
			t.Fatalf("row %+v is next although every row is closed", row)
		}
		if row.State != contract.FactoryPoolPaused {
			t.Fatalf("row %+v should be paused", row)
		}
	}
}

// TestHealthWithoutPoolsHasNoChoices pins that a host with no pool reports no
// pool choices at all.
func TestHealthWithoutPoolsHasNoChoices(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, newPoolBlockEffects(), clock.now)
	defer c.Quiesce()
	if choices := c.Health().PoolChoices; choices != nil {
		t.Fatalf("health with no pool has choices %+v, want none", choices)
	}
}

// TestPoolChoicesShareTheNextTurn pins that the Studio's rows keep the order
// the person set while the row marked next is the shared choice, and that each
// row names its group and what is left of today's share there.
func TestPoolChoicesShareTheNextTurn(t *testing.T) {
	settings := shareTurnSettings()
	days := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.05),
		"beta":  shareDay(0.2, 0.02),
	}
	_, c, _, _ := newShareWorkController(t, settings, days)
	choices := c.poolChoices()
	var rows []FactoryPoolChoiceRow
	for _, choice := range choices {
		if choice.Pool == "pilot" && choice.Tier == contract.FactoryPriorityNormal {
			rows = choice.Rows
		}
	}
	if len(rows) != 2 || rows[0].Model != "alpha/model" || rows[1].Model != "beta/model" {
		t.Fatalf("rows = %+v, want the person's order alpha then beta", rows)
	}
	if got := nextModel(rows); got != "beta/model" {
		t.Fatalf("next = %q, want beta/model with more of today's share left", got)
	}
	for _, row := range rows {
		if row.Shared != "flash" {
			t.Fatalf("row %+v shared = %q, want flash", row, row.Shared)
		}
		if row.Left == nil {
			t.Fatalf("row %+v has no left figure", row)
		}
	}
	if rows[0].Left == nil || rows[1].Left == nil || !(*rows[0].Left < *rows[1].Left) {
		t.Fatalf("left = %v, %v; want alpha below beta", rows[0].Left, rows[1].Left)
	}

	// A pool with no sharing group names none and keeps its order.
	plain := shareTurnSettings()
	plain.ModelGroups = nil
	_, c2, _, _ := newShareWorkController(t, plain, days)
	for _, choice := range c2.poolChoices() {
		if choice.Pool != "pilot" || choice.Tier != contract.FactoryPriorityNormal {
			continue
		}
		for _, row := range choice.Rows {
			if row.Shared != "" {
				t.Fatalf("an ungrouped row %+v shared = %q, want none", row, row.Shared)
			}
		}
		if got := nextModel(choice.Rows); got != "alpha/model" {
			t.Fatalf("an ungrouped pool's next = %q, want alpha/model in its listed order", got)
		}
	}
}

// TestPoolChoicesAgreeWithATurn pins that with shared groups and running
// turns, the row marked next is the route a real turn of the same tier takes.
func TestPoolChoicesAgreeWithATurn(t *testing.T) {
	settings := shareTurnSettings()
	days := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.05),
		"beta":  shareDay(0.2, 0.02),
	}
	s, c, clock, fx := newShareWorkController(t, settings, days)
	routes := settings.ProviderPools[0].Routes
	for n := 0; n < 3; n++ {
		item := schedulePoolItem(t, s, fmt.Sprintf("agree-share-%d", n), routes, clock.now())
		dispatchPoolTurn(t, c, s, fx, item.ID)
	}
	probe := shareChoiceItem(contract.FactoryPriorityNormal)
	for _, tier := range []string{contract.FactoryPriorityHigh, contract.FactoryPriorityNormal, contract.FactoryPriorityLow} {
		probe.Priority = tier
		route, _, ok := c.choosePoolRoute(probe, "implement", routes)
		choices := c.poolChoices()
		var rows []FactoryPoolChoiceRow
		for _, choice := range choices {
			if choice.Pool == "pilot" && choice.Tier == tier {
				rows = choice.Rows
			}
		}
		if rows == nil {
			t.Fatalf("no choice for tier %s", tier)
		}
		if !ok {
			if got := nextModel(rows); got != "" {
				t.Fatalf("%s: next is %q but a real turn finds no route", tier, got)
			}
			continue
		}
		if got := nextModel(rows); got != route.Model {
			t.Fatalf("%s: next is %q but a real turn takes %q", tier, got, route.Model)
		}
	}
}
