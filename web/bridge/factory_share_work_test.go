package bridge

import (
	"reflect"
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

func shareRoomFunc(rooms map[string]factoryProviderRoom) func(string) factoryProviderRoom {
	return func(provider string) factoryProviderRoom {
		return rooms[provider]
	}
}

func TestShareRoutes(t *testing.T) {
	settings := shareTestSettings()
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	both := func(alpha, beta factoryProviderRoom) func(string) factoryProviderRoom {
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
	busySeam.day = func(provider string) (contract.ProviderDay, bool) { return busyDay, true }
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
		room    func(string) factoryProviderRoom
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
		seam.day = func(p string) (contract.ProviderDay, bool) {
			d, ok := days[p]
			return d, ok
		}
		c := NewFactoryController(nil, nil, func() time.Time { return now })
		c.SetPlanUsage(seam)
		return c.factoryProviderRoom(settings, items, now)(provider)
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
				seam.day = func(p string) (contract.ProviderDay, bool) {
					d, ok := tc.days[p]
					return d, ok
				}
				c := NewFactoryController(nil, nil, func() time.Time { return now })
				c.SetPlanUsage(seam)
				if got := c.factoryProviderRoom(settings, nil, now)("alpha"); !roomClose(got, tc.want) {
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
		seam.day = func(string) (contract.ProviderDay, bool) {
			return contract.ProviderDay{Window: "week", Room: 0.2, Today: 0.05, DaysLeft: 4}, true
		}
		c := NewFactoryController(nil, nil, func() time.Time { return now })
		c.SetPlanUsage(seam)
		route := FactoryProviderPoolRoute{Model: "alpha/m1"}
		items := []FactoryItem{{ID: "a", Effects: []FactoryEffect{{ID: "e", Kind: "implement", Status: "dispatched", PoolRoute: &route}}}}
		got := c.factoryProviderRoom(settings, items, now)("alpha")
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
		seam.day = func(string) (contract.ProviderDay, bool) {
			return contract.ProviderDay{Window: "week", Room: 0.2, Today: 0.05, DaysLeft: 4}, true
		}
		c := NewFactoryController(nil, nil, func() time.Time { return now })
		c.SetPlanUsage(seam)
		if got := c.factoryProviderRoom(host, nil, now)("alpha"); got.Tight {
			t.Fatalf("a 5-hour window at 55%% is tight at a 60%% spill, room = %+v", got)
		}
	})
}
