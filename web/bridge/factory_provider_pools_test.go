package bridge

import (
	"errors"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// TestPoolOrdersAreValidated pins the order rules: an unknown tier, an empty
// order, a model the pool has no route for and a model named twice are refused
// naming the pool, the tier and the model, while a well-formed order is stored.
func TestPoolOrdersAreValidated(t *testing.T) {
	base := func(orders map[string][]string) FactoryHostSettings {
		return FactoryHostSettings{
			Lanes: 1,
			ProviderPools: []FactoryProviderPool{{
				Name: "pilot",
				Routes: []FactoryProviderPoolRoute{
					{Model: "alpha/model"},
					{Model: "beta/model"},
				},
				Orders: orders,
			}},
		}
	}
	for _, tc := range []struct {
		name  string
		order map[string][]string
		want  []string
	}{
		{
			"an unknown tier",
			map[string][]string{"sometimes": {"alpha/model"}},
			[]string{"pilot", "sometimes"},
		},
		{
			"an empty order",
			map[string][]string{contract.FactoryPriorityHigh: {}},
			[]string{"pilot", "high", "empty"},
		},
		{
			"a model the pool has no route for",
			map[string][]string{contract.FactoryPriorityHigh: {"gamma/model"}},
			[]string{"pilot", "high", "gamma/model"},
		},
		{
			"a model named twice",
			map[string][]string{contract.FactoryPriorityNormal: {"alpha/model", "alpha/model"}},
			[]string{"pilot", "normal", "alpha/model"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			_, _, err = s.PutHostSettings(base(tc.order), "")
			if !errors.Is(err, errFactoryInput) {
				t.Fatalf("error = %v, want errFactoryInput", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want it to name %q", err.Error(), want)
				}
			}
		})
	}

	// A well-formed order is stored and read back in its stated order.
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	wantOrder := []string{"beta/model", "alpha/model"}
	if _, _, err := s.PutHostSettings(base(map[string][]string{
		contract.FactoryPriorityHigh:   wantOrder,
		contract.FactoryPriorityNormal: {"alpha/model"},
	}), ""); err != nil {
		t.Fatalf("a valid order was refused: %v", err)
	}
	got, _, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ProviderPools) != 1 {
		t.Fatalf("pools = %+v, want pilot", got.ProviderPools)
	}
	orders := got.ProviderPools[0].Orders
	if len(orders) != 2 || len(orders[contract.FactoryPriorityHigh]) != 2 ||
		orders[contract.FactoryPriorityHigh][0] != "beta/model" ||
		orders[contract.FactoryPriorityHigh][1] != "alpha/model" {
		t.Fatalf("orders = %+v, want the high order stored in order", orders)
	}
}

// TestAnOrderCoversItsPriority pins that a tier no provider's priorities takes
// passes the coverage check when the pool states an order for it, and is still
// refused without one.
func TestAnOrderCoversItsPriority(t *testing.T) {
	settings := FactoryHostSettings{
		Lanes: 1,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "alpha/model"},
				{Model: "beta/model"},
			},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 1, Priorities: []string{contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh, contract.FactoryPriorityNormal}},
			"beta":  {Turns: 1, Priorities: []string{contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh, contract.FactoryPriorityNormal}},
		},
	}
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(settings, ""); err == nil || !strings.Contains(err.Error(), "no provider for low priority") {
		t.Fatalf("error = %v, want the pool refused for low priority", err)
	}
	settings.ProviderPools[0].Orders = map[string][]string{
		contract.FactoryPriorityLow: {"beta/model", "alpha/model"},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("a pool with an order for low priority was refused: %v", err)
	}
}

// TestStoredPoolOrdersAreNotShared pins that changing settings returned by the
// store, or the settings handed to it, leaves the stored orders alone.
func TestStoredPoolOrdersAreNotShared(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	input := FactoryHostSettings{
		Lanes: 1,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}, {Model: "beta/model"}},
			Orders: map[string][]string{
				contract.FactoryPriorityHigh: {"beta/model", "alpha/model"},
			},
		}},
	}
	if _, _, err := s.PutHostSettings(input, ""); err != nil {
		t.Fatal(err)
	}
	// Mutate what the caller kept.
	input.ProviderPools[0].Orders[contract.FactoryPriorityHigh][0] = "alpha/model"
	first, _, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	// Mutate what the store returned.
	first.ProviderPools[0].Orders[contract.FactoryPriorityHigh][0] = "alpha/model"
	delete(first.ProviderPools[0].Orders, contract.FactoryPriorityHigh)
	second, _, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	got := second.ProviderPools[0].Orders[contract.FactoryPriorityHigh]
	if len(got) != 2 || got[0] != "beta/model" || got[1] != "alpha/model" {
		t.Fatalf("stored high order = %v, want beta/model then alpha/model", got)
	}
}
