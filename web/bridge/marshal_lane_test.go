package bridge

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// marshalLaneSettings is a pool of one unlimited provider with four turns, two
// of them at full speed, so extra slower work is possible.
func marshalLaneSettings() FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: 4,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "beta/model"}}},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"beta": {Turns: 4, FullSpeedTurns: 2, Kind: contract.FactoryProviderUnlimited},
		},
	}
}

// marshalLaneItem journals one item holding a dispatched implement turn on
// beta/model, which reserves one of beta's turns.
func marshalLaneItem() FactoryItem {
	route := FactoryProviderPoolRoute{Model: "beta/model"}
	return FactoryItem{
		ID: "holder",
		Effects: []FactoryEffect{{
			ID: "e", Kind: "implement", Status: "dispatched", PoolRoute: &route,
		}},
	}
}

// TestAMarshalTurnTakesOneLane pins that the always-on Marshal thread's turn
// takes one lane of the provider it runs on: with two full-speed lanes and one
// factory turn, the next normal turn is extra slower work, and the pool status
// reports the Marshal turn and the budget's full-speed turns (R7).
func TestAMarshalTurnTakesOneLane(t *testing.T) {
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	settings := marshalLaneSettings()
	routes := settings.ProviderPools[0].Routes
	items := []FactoryItem{marshalLaneItem()}

	c := NewFactoryController(nil, nil, func() time.Time { return now })
	c.SetMarshalTurn(func() string { return "beta" })
	capacity := c.factoryPoolCapacityFor(routes, items, settings, normalTier(), now)
	if got := capacity["beta"].Reserved; got != 2 {
		t.Fatalf("beta's reserved turns with a Marshal turn = %d, want 2 (one factory, one Marshal)", got)
	}
	noSpill := func(string, string) bool { return false }
	planned := factoryPlanPoolRoutes(routes, settings.ProviderBudgets, contract.FactoryPriorityNormal, nil, false, noSpill)
	route, extra, ok := factorySelectPoolRoute(planned, capacity, now)
	if !ok || route.Model != "beta/model" || !extra {
		t.Fatalf("selected %+v extra=%v ok=%v, want beta/model as extra work", route, extra, ok)
	}

	// With no Marshal turn, the same factory turn leaves a full-speed lane free.
	c.SetMarshalTurn(func() string { return "" })
	capacity = c.factoryPoolCapacityFor(routes, items, settings, normalTier(), now)
	route, extra, ok = factorySelectPoolRoute(planned, capacity, now)
	if !ok || route.Model != "beta/model" || extra {
		t.Fatalf("selected %+v extra=%v ok=%v, want beta/model at full speed", route, extra, ok)
	}
}

// TestAMarshalTurnOnAnotherProviderTakesNone pins that a Marshal turn on
// another provider takes no lane here, and that the pool status marks only the
// provider it runs on (R7).
func TestAMarshalTurnOnAnotherProviderTakesNone(t *testing.T) {
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	settings := marshalLaneSettings()
	routes := settings.ProviderPools[0].Routes
	items := []FactoryItem{marshalLaneItem()}

	c := NewFactoryController(nil, nil, func() time.Time { return now })
	c.SetMarshalTurn(func() string { return "alpha" })
	capacity := c.factoryPoolCapacityFor(routes, items, settings, normalTier(), now)
	if got := capacity["beta"].Reserved; got != 1 {
		t.Fatalf("beta's reserved turns with a Marshal turn on alpha = %d, want 1", got)
	}
	planned := factoryPlanPoolRoutes(routes, settings.ProviderBudgets, contract.FactoryPriorityNormal, nil, false, nil)
	route, extra, ok := factorySelectPoolRoute(planned, capacity, now)
	if !ok || route.Model != "beta/model" || extra {
		t.Fatalf("selected %+v extra=%v ok=%v, want beta/model at full speed", route, extra, ok)
	}

	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, _, err := store.PutHostSettings(settings, ""); err != nil {
		t.Fatal(err)
	}
	statusController := NewFactoryController(store, nil, func() time.Time { return now })
	statusController.SetMarshalTurn(func() string { return "beta" })
	pools := statusController.providerPoolStatus()
	if len(pools) != 1 {
		t.Fatalf("pool status has %d entries, want 1", len(pools))
	}
	if !pools[0].MarshalTurn || pools[0].FullSpeedTurns != 2 || pools[0].Turns != 4 || pools[0].Reserved != 0 {
		t.Fatalf("pool status = %+v, want MarshalTurn with 2 full-speed turns of 4 and no factory reservation", pools[0])
	}
}

// TestTheMarshalLaneIsFreedWhenItsTurnEnds pins that the Marshal lane comes
// back the moment the seam answers no provider (R7).
func TestTheMarshalLaneIsFreedWhenItsTurnEnds(t *testing.T) {
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	settings := marshalLaneSettings()
	routes := settings.ProviderPools[0].Routes
	items := []FactoryItem{marshalLaneItem()}
	noSpill := func(string, string) bool { return false }
	planned := factoryPlanPoolRoutes(routes, settings.ProviderBudgets, contract.FactoryPriorityNormal, nil, false, noSpill)

	c := NewFactoryController(nil, nil, func() time.Time { return now })
	provider := "beta"
	c.SetMarshalTurn(func() string { return provider })
	if got := c.factoryPoolCapacityFor(routes, items, settings, normalTier(), now)["beta"].Reserved; got != 2 {
		t.Fatalf("beta's reserved turns while the Marshal turn runs = %d, want 2", got)
	}
	provider = ""
	capacity := c.factoryPoolCapacityFor(routes, items, settings, normalTier(), now)
	if got := capacity["beta"].Reserved; got != 1 {
		t.Fatalf("beta's reserved turns after the Marshal turn ended = %d, want 1", got)
	}
	route, extra, ok := factorySelectPoolRoute(planned, capacity, now)
	if !ok || route.Model != "beta/model" || extra {
		t.Fatalf("selected %+v extra=%v ok=%v, want beta/model at full speed after the Marshal turn ended", route, extra, ok)
	}
}

// TestMarshalSlotPassReadsOnTheFleetContext pins that the model configuration
// read a pass starts outlives the pass that started it: the coordinator worker
// cancels its pass context as soon as the pass returns, and the read must still
// finish so the Marshal slot's provider is learned (R7).
func TestMarshalSlotPassReadsOnTheFleetContext(t *testing.T) {
	ctl := newFakeAgent()
	ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/get" {
			return map[string]any{"models": map[string]any{"marshal": "beta/model"}}, nil, true
		}
		return nil, nil, false
	}
	f := ctlFleet(t, ctl)
	srv := NewServer(f, noCoordinatorWorker{})
	svc, err := srv.coordinatorAvailable()
	if err != nil {
		t.Fatalf("coordinator unavailable: %v", err)
	}
	task, _, err := svc.store.EnsurePrimary()
	if err != nil {
		t.Fatalf("EnsurePrimary: %v", err)
	}
	if _, err := svc.store.SetTaskSession(task.ID, "s-primary"); err != nil {
		t.Fatalf("SetTaskSession: %v", err)
	}

	// The pass returns at once, as the coordinator worker's pass does, and its
	// own context is cancelled then. The read must not be cancelled with it.
	srv.marshalSlotPass()
	waitFor(t, 5*time.Second, "the Marshal slot's provider to be read", func() bool {
		p := srv.marshalSlotProvider.Load()
		return p != nil && *p == "beta"
	})
}

// TestAnUnknownMarshalProviderTakesNone pins that a Marshal turn whose provider
// is unknown, or on a provider outside the pool, takes no lane of any pool
// route (R7).
func TestAnUnknownMarshalProviderTakesNone(t *testing.T) {
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	settings := marshalLaneSettings()
	routes := settings.ProviderPools[0].Routes
	items := []FactoryItem{marshalLaneItem()}
	for _, tc := range []struct {
		name string
		fn   func() string
	}{
		{name: "empty provider", fn: func() string { return "" }},
		{name: "provider not in the pool", fn: func() string { return "gamma" }},
		{name: "no seam", fn: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewFactoryController(nil, nil, func() time.Time { return now })
			if tc.fn != nil {
				c.SetMarshalTurn(tc.fn)
			}
			capacity := c.factoryPoolCapacityFor(routes, items, settings, normalTier(), now)
			if got := capacity["beta"].Reserved; got != 1 {
				t.Fatalf("beta's reserved turns = %d, want 1", got)
			}
		})
	}
}
