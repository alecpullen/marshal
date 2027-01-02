package bridge

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func shareTestSettings() FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: 4,
		ModelGroups: []FactoryModelGroup{
			{Name: "flash", Models: []FactoryGroupModel{{Model: "alpha/m1"}, {Model: "beta/m1"}}},
			{Name: "pro", Models: []FactoryGroupModel{{Model: "gamma/m2"}, {Model: "delta/m2"}}},
			{Name: "ordered", InOrder: true, Models: []FactoryGroupModel{{Model: "alpha/o"}, {Model: "beta/o"}}},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 8, Kind: contract.FactoryProviderMetered},
			"beta":  {Turns: 8, Kind: contract.FactoryProviderMetered},
			"gamma": {Turns: 8, Kind: contract.FactoryProviderMetered},
			"delta": {Turns: 8, Kind: contract.FactoryProviderMetered},
			"unlim": {Turns: 8, Kind: contract.FactoryProviderUnlimited},
		},
	}
}

func sharePlanned(models ...string) []factoryPlannedRoute {
	out := make([]factoryPlannedRoute, len(models))
	for n, m := range models {
		out[n] = factoryPlannedRoute{Route: FactoryProviderPoolRoute{Model: m}}
	}
	return out
}

func shareModels(planned []factoryPlannedRoute) []string {
	out := make([]string, len(planned))
	for n, p := range planned {
		out[n] = p.Route.Model
	}
	return out
}

// roomClose compares two rooms with a tolerance for the arithmetic's rounding.
func roomClose(a, b factoryProviderRoom) bool {
	if a.Known != b.Known || a.Tight != b.Tight {
		return false
	}
	d := a.Left - b.Left
	if d < 0 {
		d = -d
	}
	return d < 1e-9
}

func shareRoomFunc(rooms map[string]factoryProviderRoom) func(string, string) factoryProviderRoom {
	return func(provider, model string) factoryProviderRoom {
		return rooms[provider]
	}
}

func TestShareRoutes(t *testing.T) {
	settings := shareTestSettings()
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	both := func(alpha, beta factoryProviderRoom) func(string, string) factoryProviderRoom {
		return shareRoomFunc(map[string]factoryProviderRoom{"alpha": alpha, "beta": beta})
	}

	// The "busier one loses by its running turns" case reads the real room
	// reader: both providers have the same day, and alpha's running turns cost
	// it more of today's share.
	busyDay := contract.ProviderDay{Window: "week", Room: 0.5, Today: 0.2, DaysLeft: 4}
	busyReading := reading("alpha", "week", 0.4, 48*time.Hour, now)
	busyReadingBeta := reading("beta", "week", 0.4, 48*time.Hour, now)
	busyStub := newPlanUsageStub(busyReading, busyReadingBeta)
	busySeam := busyStub.seam()
	busySeam.day = func(provider, model string) (contract.ProviderDay, bool) { return busyDay, true }
	busyController := NewFactoryController(nil, nil, func() time.Time { return now })
	busyController.SetPlanUsage(busySeam)
	alphaRoute := FactoryProviderPoolRoute{Model: "alpha/m1"}
	busyItems := []FactoryItem{
		{ID: "a1", Effects: []FactoryEffect{{ID: "a1-1", Kind: "implement", Status: "dispatched", PoolRoute: &alphaRoute}}},
		{ID: "a2", Effects: []FactoryEffect{{ID: "a2-1", Kind: "implement", Status: "dispatched", PoolRoute: &alphaRoute}}},
	}
	busyRoom := busyController.factoryProviderRoom(settings, busyItems, now)

	cases := []struct {
		name    string
		planned []factoryPlannedRoute
		room    func(string, string) factoryProviderRoom
		last    string
		want    []string
	}{
		{
			name:    "two providers by what is left",
			planned: sharePlanned("alpha/m1", "beta/m1"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0.2},
				factoryProviderRoom{Known: true, Left: 0.7},
			),
			want: []string{"beta/m1", "alpha/m1"},
		},
		{
			name:    "the busier one loses by its running turns",
			planned: sharePlanned("alpha/m1", "beta/m1"),
			room:    busyRoom,
			want:    []string{"beta/m1", "alpha/m1"},
		},
		{
			name:    "an unlimited route in front and behind keeps its place",
			planned: sharePlanned("unlim/u", "alpha/m1", "beta/m1", "unlim/u"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0.2},
				factoryProviderRoom{Known: true, Left: 0.7},
			),
			want: []string{"unlim/u", "beta/m1", "alpha/m1", "unlim/u"},
		},
		{
			name:    "an unlimited route between two metered ones means no run",
			planned: sharePlanned("alpha/m1", "unlim/u", "beta/m1"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0.2},
				factoryProviderRoom{Known: true, Left: 0.7},
			),
			want: []string{"alpha/m1", "unlim/u", "beta/m1"},
		},
		{
			name:    "a tight five-hour window",
			planned: sharePlanned("alpha/m1", "beta/m1"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0.8, Tight: true},
				factoryProviderRoom{Known: true, Left: 0.3},
			),
			want: []string{"beta/m1", "alpha/m1"},
		},
		{
			name:    "no figure",
			planned: sharePlanned("alpha/m1", "beta/m1"),
			room: both(
				factoryProviderRoom{},
				factoryProviderRoom{Known: true, Left: 0.1},
			),
			want: []string{"beta/m1", "alpha/m1"},
		},
		{
			name:    "InOrder",
			planned: sharePlanned("alpha/o", "beta/o"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0.2},
				factoryProviderRoom{Known: true, Left: 0.7},
			),
			want: []string{"alpha/o", "beta/o"},
		},
		{
			name:    "two groups in one pool",
			planned: sharePlanned("alpha/m1", "beta/m1", "gamma/m2", "delta/m2"),
			room: shareRoomFunc(map[string]factoryProviderRoom{
				"alpha": {Known: true, Left: 0.4},
				"beta":  {Known: true, Left: 0.6},
				"gamma": {Known: true, Left: 0.2},
				"delta": {Known: true, Left: 0.9},
			}),
			want: []string{"beta/m1", "alpha/m1", "delta/m2", "gamma/m2"},
		},
		{
			name:    "staying at 19 points behind",
			planned: sharePlanned("alpha/m1", "beta/m1"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0.5},
				factoryProviderRoom{Known: true, Left: 0.69},
			),
			last: "alpha",
			want: []string{"alpha/m1", "beta/m1"},
		},
		{
			name:    "moving at 21 points behind",
			planned: sharePlanned("alpha/m1", "beta/m1"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0.5},
				factoryProviderRoom{Known: true, Left: 0.71},
			),
			last: "alpha",
			want: []string{"beta/m1", "alpha/m1"},
		},
		{
			name:    "staying ends when nothing is left",
			planned: sharePlanned("alpha/m1", "beta/m1"),
			room: both(
				factoryProviderRoom{Known: true, Left: 0},
				factoryProviderRoom{Known: true, Left: 0.1},
			),
			last: "alpha",
			want: []string{"beta/m1", "alpha/m1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shareModels(factoryShareRoutes(tc.planned, settings, tc.room, tc.last))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("routes = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProviderRoom(t *testing.T) {
	settings := shareTestSettings()
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

	roomFor := func(readings []contract.ProviderUsage, days map[string]contract.ProviderDay, provider string, items []FactoryItem) factoryProviderRoom {
		stub := newPlanUsageStub(readings...)
		seam := stub.seam()
		seam.day = func(p, model string) (contract.ProviderDay, bool) {
			d, ok := days[p]
			return d, ok
		}
		c := NewFactoryController(nil, nil, func() time.Time { return now })
		c.SetPlanUsage(seam)
		return c.factoryProviderRoom(settings, items, now)(provider, "")
	}

	weekReading := reading("alpha", "week", 0.25, 72*time.Hour, now)
	cases := []struct {
		name     string
		readings []contract.ProviderUsage
		days     map[string]contract.ProviderDay
		items    []FactoryItem
		want     factoryProviderRoom
	}{
		{
			name:     "a normal day",
			readings: []contract.ProviderUsage{weekReading},
			days:     map[string]contract.ProviderDay{"alpha": {Window: "week", Room: 0.2, Today: 0.05, DaysLeft: 4}},
			want:     factoryProviderRoom{Known: true, Left: 0.75},
		},
		{
			name:     "the last day",
			readings: []contract.ProviderUsage{weekReading},
			days:     map[string]contract.ProviderDay{"alpha": {Window: "week", Room: 0.1, Today: 0.04, DaysLeft: 1}},
			want:     factoryProviderRoom{Known: true, Left: 0.6},
		},
		{
			name:     "a day with more added",
			readings: []contract.ProviderUsage{weekReading},
			days:     map[string]contract.ProviderDay{"alpha": {Window: "week", Room: 0.4, Today: 0.1, Added: 1, DaysLeft: 4}},
			want:     factoryProviderRoom{Known: true, Left: 0.75},
		},
		{
			name:     "a day ignored",
			readings: []contract.ProviderUsage{weekReading},
			days:     map[string]contract.ProviderDay{"alpha": {Window: "week", Room: 0.2, Today: 0.1, Ignored: true, DaysLeft: 4}},
			want:     factoryProviderRoom{Known: true, Left: 0.5},
		},
		{
			name:     "a room of 0",
			readings: []contract.ProviderUsage{weekReading},
			days:     map[string]contract.ProviderDay{"alpha": {Window: "week", Room: 0, Today: 0, DaysLeft: 4}},
			want:     factoryProviderRoom{Known: true, Left: 0},
		},
		{
			name:     "no day",
			readings: []contract.ProviderUsage{reading("alpha", "5 hours", 0.3, 4*time.Hour, now)},
			days:     map[string]contract.ProviderDay{},
			want:     factoryProviderRoom{Known: true, Left: 0.7},
		},
		{
			name: "tight when another window is at the spill percentage",
			readings: []contract.ProviderUsage{{
				Provider: "alpha",
				Windows: []contract.UsageWindow{
					{Label: "week", Used: 0.2, ResetAt: now.Add(72 * time.Hour).UTC().Format(time.RFC3339)},
					{Label: "5 hours", Used: 0.5, ResetAt: now.Add(4 * time.Hour).UTC().Format(time.RFC3339)},
				},
				ObservedAt: now.UTC().Format(time.RFC3339),
			}},
			days: map[string]contract.ProviderDay{"alpha": {Window: "week", Room: 0.2, Today: 0.05, DaysLeft: 4}},
			want: factoryProviderRoom{Known: true, Left: 0.75, Tight: true},
		},
		{
			name:     "a stale reading has no figure",
			readings: []contract.ProviderUsage{weekReading},
			days:     map[string]contract.ProviderDay{"alpha": {Window: "week", Room: 0.2, Today: 0.05, DaysLeft: 4}},
			items:    nil,
			want:     factoryProviderRoom{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "a stale reading has no figure" {
				stub := newPlanUsageStub(tc.readings...)
				stub.stale("alpha")
				seam := stub.seam()
				seam.day = func(p, model string) (contract.ProviderDay, bool) {
					d, ok := tc.days[p]
					return d, ok
				}
				c := NewFactoryController(nil, nil, func() time.Time { return now })
				c.SetPlanUsage(seam)
				if got := c.factoryProviderRoom(settings, nil, now)("alpha", ""); !roomClose(got, tc.want) {
					t.Fatalf("room = %+v, want %+v", got, tc.want)
				}
				return
			}
			got := roomFor(tc.readings, tc.days, "alpha", tc.items)
			if !roomClose(got, tc.want) {
				t.Fatalf("room = %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("running turns cost their share", func(t *testing.T) {
		stub := newPlanUsageStub(weekReading)
		seam := stub.seam()
		seam.day = func(string, string) (contract.ProviderDay, bool) {
			return contract.ProviderDay{Window: "week", Room: 0.2, Today: 0.05, DaysLeft: 4}, true
		}
		c := NewFactoryController(nil, nil, func() time.Time { return now })
		c.SetPlanUsage(seam)
		route := FactoryProviderPoolRoute{Model: "alpha/m1"}
		items := []FactoryItem{{ID: "a", Effects: []FactoryEffect{{ID: "e", Kind: "implement", Status: "dispatched", PoolRoute: &route}}}}
		got := c.factoryProviderRoom(settings, items, now)("alpha", "")
		want := factoryProviderRoom{Known: true, Left: 0.75 - factoryShareTurnCost}
		if !roomClose(got, want) {
			t.Fatalf("room = %+v, want %+v", got, want)
		}
	})

	t.Run("the spill percentage comes from the host", func(t *testing.T) {
		host := settings
		host.ProviderSpillPercent = 60
		stub := newPlanUsageStub(contract.ProviderUsage{
			Provider: "alpha",
			Windows: []contract.UsageWindow{
				{Label: "week", Used: 0.2, ResetAt: now.Add(72 * time.Hour).UTC().Format(time.RFC3339)},
				{Label: "5 hours", Used: 0.55, ResetAt: now.Add(4 * time.Hour).UTC().Format(time.RFC3339)},
			},
			ObservedAt: now.UTC().Format(time.RFC3339),
		})
		seam := stub.seam()
		seam.day = func(string, string) (contract.ProviderDay, bool) {
			return contract.ProviderDay{Window: "week", Room: 0.2, Today: 0.05, DaysLeft: 4}, true
		}
		c := NewFactoryController(nil, nil, func() time.Time { return now })
		c.SetPlanUsage(seam)
		if got := c.factoryProviderRoom(host, nil, now)("alpha", ""); got.Tight {
			t.Fatalf("a 5-hour window at 55%% is tight at a 60%% spill, room = %+v", got)
		}
	})
}

// shareTurnSettings is a host whose pool pilot draws on the model group flash,
// two metered providers of one model.
func shareTurnSettings() FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: 24,
		ModelGroups: []FactoryModelGroup{{
			Name:   "flash",
			Models: []FactoryGroupModel{{Model: "alpha/model"}, {Model: "beta/model"}},
		}},
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "alpha/model"},
				{Model: "beta/model"},
			},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 30, Kind: contract.FactoryProviderMetered},
			"beta":  {Turns: 30, Kind: contract.FactoryProviderMetered},
		},
	}
}

func shareDay(room, today float64) contract.ProviderDay {
	return contract.ProviderDay{Window: "week", Room: room, Today: today, DaysLeft: 4}
}

// newShareWorkController seeds a store with settings and a controller whose
// plan usage gives each budgeted provider the same fresh reading and the days
// the test states.
func newShareWorkController(t *testing.T, settings FactoryHostSettings, days map[string]contract.ProviderDay) (*FactoryStore, *FactoryController, *safeClock, *poolBlockEffects) {
	t.Helper()
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)}
	readings := make([]contract.ProviderUsage, 0, len(settings.ProviderBudgets))
	for provider := range settings.ProviderBudgets {
		readings = append(readings, reading(provider, "week", 0.2, 240*time.Hour, clock.at))
	}
	stub := newPlanUsageStub(readings...)
	seam := stub.seam()
	seam.day = func(p, model string) (contract.ProviderDay, bool) {
		d, ok := days[p]
		return d, ok
	}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	c.SetPlanUsage(seam)
	t.Cleanup(func() { c.Quiesce() })
	return s, c, clock, fx
}

// shareChoiceItem is an item on pool pilot with the completed turns given.
func shareChoiceItem(priority string, effects ...FactoryEffect) FactoryItem {
	return FactoryItem{
		ID:       "share-item",
		Priority: priority,
		Approvals: []FactoryApproval{{
			Config: FactoryConfig{ImplementerPool: "pilot", ReviewerPool: "pilot"},
		}},
		Effects: effects,
	}
}

// TestTurnsAreSharedBetweenProviders pins that twenty ordinary turns on two
// equal providers whose figures never change are split ten and ten while they
// run, because each running turn costs its provider part of today's share
// (G12, G13).
func TestTurnsAreSharedBetweenProviders(t *testing.T) {
	settings := shareTurnSettings()
	days := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.04),
		"beta":  shareDay(0.2, 0.04),
	}
	s, c, clock, fx := newShareWorkController(t, settings, days)
	routes := settings.ProviderPools[0].Routes
	items := make([]FactoryItem, 0, 20)
	for n := 0; n < 20; n++ {
		items = append(items, schedulePoolItem(t, s, fmt.Sprintf("share-%02d", n), routes, clock.now()))
	}
	for _, item := range items {
		dispatchPoolTurn(t, c, s, fx, item.ID)
	}
	counts := map[string]int{}
	for _, item := range items {
		stored := getItem(t, s, item.ID)
		e := stored.Effects[len(stored.Effects)-1]
		if e.Status != "dispatched" || e.PoolRoute == nil {
			t.Fatalf("turn is %s with route %+v, want it dispatched on a selected route", e.Status, e.PoolRoute)
		}
		counts[factoryPoolRouteProfile(*e.PoolRoute)]++
	}
	if counts["alpha"] != 10 || counts["beta"] != 10 {
		t.Fatalf("turns split %v, want ten each", counts)
	}
}

// TestTheUnlimitedLaneStillComesFirst pins that a normal turn takes a free
// full-speed unlimited lane before sharing decides between the metered
// providers, and that sharing decides once the unlimited lane is busy (G11).
func TestTheUnlimitedLaneStillComesFirst(t *testing.T) {
	settings := shareTurnSettings()
	settings.ProviderPools[0].Routes = append([]FactoryProviderPoolRoute{{Model: "unlim/model"}}, settings.ProviderPools[0].Routes...)
	settings.ProviderBudgets["unlim"] = FactoryProviderBudget{Turns: 1, Kind: contract.FactoryProviderUnlimited}
	days := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.05),
		"beta":  shareDay(0.2, 0.02),
	}
	s, c, clock, fx := newShareWorkController(t, settings, days)
	routes := settings.ProviderPools[0].Routes
	first := schedulePoolItem(t, s, "unlim-first", routes, clock.now())
	dispatchPoolTurn(t, c, s, fx, first.ID)
	e := getItem(t, s, first.ID).Effects[1]
	if e.PoolRoute == nil || e.PoolRoute.Model != "unlim/model" {
		t.Fatalf("the first normal turn ran on %+v, want the unlimited route", e.PoolRoute)
	}
	second := schedulePoolItem(t, s, "unlim-busy", routes, clock.now())
	dispatchPoolTurn(t, c, s, fx, second.ID)
	e = getItem(t, s, second.ID).Effects[1]
	if e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" {
		t.Fatalf("the second normal turn ran on %+v, want beta/model with more of today's share left", e.PoolRoute)
	}
}

// TestAnItemStaysWithItsProvider pins that an item keeps the provider of its
// last turn while that provider is within twenty points of the best, and moves
// when the provider is held (G15).
func TestAnItemStaysWithItsProvider(t *testing.T) {
	settings := shareTurnSettings()
	days := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.05),
		"beta":  shareDay(0.2, 0.02),
	}
	_, c, _, _ := newShareWorkController(t, settings, days)
	routes := settings.ProviderPools[0].Routes
	alphaRoute := FactoryProviderPoolRoute{Model: "alpha/model"}
	item := shareChoiceItem(contract.FactoryPriorityNormal, FactoryEffect{
		ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolRoute: &alphaRoute,
	})
	route, reason, ok := c.choosePoolRoute(item, "implement", routes)
	if !ok || route.Model != "alpha/model" {
		t.Fatalf("chose %+v/%v, want alpha/model which it used last", route, ok)
	}
	if reason != "normal priority, stays with the provider it used" {
		t.Fatalf("reason = %q, want the staying sentence", reason)
	}
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "alpha", RetryAfter: time.Hour, Cause: errors.New("HTTP 429")})
	route, reason, ok = c.choosePoolRoute(item, "implement", routes)
	if !ok || route.Model != "beta/model" {
		t.Fatalf("chose %+v/%v, want beta/model once alpha is held", route, ok)
	}
	if reason != "normal priority, alpha had no room" {
		t.Fatalf("reason = %q, want the missed-provider sentence", reason)
	}
}

// TestABuilderAndAReviewerShareApart pins that the reviewer's last provider
// does not hold the builder: the last provider is read from the item's newest
// completed turn of the same kind.
func TestABuilderAndAReviewerShareApart(t *testing.T) {
	settings := shareTurnSettings()
	days := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.02),
		"beta":  shareDay(0.2, 0.05),
	}
	_, c, _, _ := newShareWorkController(t, settings, days)
	routes := settings.ProviderPools[0].Routes
	alphaRoute := FactoryProviderPoolRoute{Model: "alpha/model"}
	betaRoute := FactoryProviderPoolRoute{Model: "beta/model"}
	item := shareChoiceItem(contract.FactoryPriorityNormal,
		FactoryEffect{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolRoute: &alphaRoute},
		FactoryEffect{ID: "review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer", PoolRoute: &betaRoute},
	)
	route, _, ok := c.choosePoolRoute(item, "implement", routes)
	if !ok || route.Model != "alpha/model" {
		t.Fatalf("the builder chose %+v/%v, want alpha/model: the reviewer's beta does not hold it", route, ok)
	}
	route, _, ok = c.choosePoolRoute(item, "review", routes)
	if !ok || route.Model != "beta/model" {
		t.Fatalf("the reviewer chose %+v/%v, want beta/model which is within stays of alpha", route, ok)
	}
}

// TestAPoolWithoutGroupsKeepsItsOrder pins that a pool with no sharing group,
// and a group that keeps its order, put their routes first as listed.
func TestAPoolWithoutGroupsKeepsItsOrder(t *testing.T) {
	days := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.15),
		"beta":  shareDay(0.2, 0.0),
	}
	plain := shareTurnSettings()
	plain.ModelGroups = nil
	_, c, _, _ := newShareWorkController(t, plain, days)
	item := shareChoiceItem(contract.FactoryPriorityNormal)
	route, reason, ok := c.choosePoolRoute(item, "implement", plain.ProviderPools[0].Routes)
	if !ok || route.Model != "alpha/model" || reason != "normal priority" {
		t.Fatalf("a pool without groups chose %+v reason %q, want alpha/model in its listed order", route, reason)
	}

	ordered := shareTurnSettings()
	ordered.ModelGroups[0].InOrder = true
	_, c2, _, _ := newShareWorkController(t, ordered, days)
	route, reason, ok = c2.choosePoolRoute(item, "implement", ordered.ProviderPools[0].Routes)
	if !ok || route.Model != "alpha/model" || reason != "normal priority" {
		t.Fatalf("an InOrder group chose %+v reason %q, want alpha/model in its listed order", route, reason)
	}
}

// TestShareReasons pins the sentences a shared turn records: the provider with
// the most of today's share left, staying with the provider it used, and the
// old "had no room" sentence for the first provider in the turn's order.
func TestShareReasons(t *testing.T) {
	behind := map[string]contract.ProviderDay{
		"alpha": shareDay(0.2, 0.05),
		"beta":  shareDay(0.2, 0.02),
	}
	alphaRoute := FactoryProviderPoolRoute{Model: "alpha/model"}
	cases := []struct {
		name       string
		priority   string
		days       map[string]contract.ProviderDay
		last       *FactoryProviderPoolRoute
		hold       bool
		want       string
		wantReason string
	}{
		{
			name:       "most of today's share left",
			priority:   contract.FactoryPriorityNormal,
			days:       behind,
			want:       "beta/model",
			wantReason: "normal priority, most of today's share left",
		},
		{
			name:       "stays with the provider it used",
			priority:   contract.FactoryPriorityNormal,
			days:       behind,
			last:       &alphaRoute,
			want:       "alpha/model",
			wantReason: "normal priority, stays with the provider it used",
		},
		{
			name:       "the first provider had no room",
			priority:   contract.FactoryPriorityNormal,
			days:       behind,
			hold:       true,
			want:       "beta/model",
			wantReason: "normal priority, alpha had no room",
		},
		{
			name:       "high priority, most of today's share left",
			priority:   contract.FactoryPriorityHigh,
			days:       behind,
			want:       "beta/model",
			wantReason: "high priority, most of today's share left",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := shareTurnSettings()
			_, c, _, _ := newShareWorkController(t, settings, tc.days)
			if tc.hold {
				c.pauseProvider("", &FactoryProviderLimitedError{Provider: "alpha", RetryAfter: time.Hour, Cause: errors.New("HTTP 429")})
			}
			var effects []FactoryEffect
			if tc.last != nil {
				effects = append(effects, FactoryEffect{
					ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolRoute: tc.last,
				})
			}
			item := shareChoiceItem(tc.priority, effects...)
			route, reason, ok := c.choosePoolRoute(item, "implement", settings.ProviderPools[0].Routes)
			if !ok || route.Model != tc.want {
				t.Fatalf("chose %+v/%v, want %s", route, ok, tc.want)
			}
			if reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", reason, tc.wantReason)
			}
			if !tc.hold && tc.last == nil && strings.Contains(reason, "had no room") {
				t.Fatalf("reason = %q must not name a provider sharing merely moved down", reason)
			}
		})
	}
}
