package bridge

import (
	"path/filepath"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// TestProviderBudgetKindIsValidated pins the provider budget's kind: metered,
// unlimited and absent are accepted, any other word is refused, and an
// unlimited budget without a turn limit is refused too (background lanes D1,
// D5).
func TestProviderBudgetKindIsValidated(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget FactoryProviderBudget
		ok     bool
		want   string
	}{
		{name: "absent kind", budget: FactoryProviderBudget{Turns: 2}, ok: true},
		{name: "metered", budget: FactoryProviderBudget{Turns: 2, Kind: "metered"}, ok: true},
		{name: "unlimited with turns", budget: FactoryProviderBudget{Turns: 2, Kind: "unlimited"}, ok: true},
		{name: "another word", budget: FactoryProviderBudget{Turns: 2, Kind: "fast"}, ok: false, want: `kind "fast", want metered or unlimited`},
		{name: "unlimited with no turns", budget: FactoryProviderBudget{Kind: "unlimited"}, ok: false, want: `is unlimited and needs a turn limit`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{"alpha": tc.budget}}
			err := factoryValidateProviderBudgets(settings.ProviderBudgets)
			if tc.ok {
				if err != nil {
					t.Fatalf("validated %+v: %v", tc.budget, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "host settings provider budget \"alpha\"") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validated %+v: got %v, want a refusal naming alpha and %q", tc.budget, err, tc.want)
			}
			if err := factoryValidateHostSettings(settings); err == nil {
				t.Fatal("the host settings accepted a budget the scheduler refuses")
			}
		})
	}
}

// TestProviderBudgetFullSpeedIsValidated pins the full-speed turn count: 0 and
// its turn limit are accepted, one more than its turn limit and a negative
// count are refused, and a provider with no turn limit admits no full-speed
// turns of its own (priority routing R3).
func TestProviderBudgetFullSpeedIsValidated(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget FactoryProviderBudget
		ok     bool
		want   string
	}{
		{name: "absent", budget: FactoryProviderBudget{Turns: 2}, ok: true},
		{name: "below the limit", budget: FactoryProviderBudget{Turns: 5, FullSpeedTurns: 2}, ok: true},
		{name: "at the limit", budget: FactoryProviderBudget{Turns: 5, FullSpeedTurns: 5}, ok: true},
		{name: "above the limit", budget: FactoryProviderBudget{Turns: 5, FullSpeedTurns: 6}, ok: false, want: `full-speed turns 6, want 0 to its turn limit 5`},
		{name: "no turn limit", budget: FactoryProviderBudget{FullSpeedTurns: 1}, ok: false, want: `full-speed turns 1, want 0 to its turn limit 0`},
		{name: "negative", budget: FactoryProviderBudget{Turns: 2, FullSpeedTurns: -1}, ok: false, want: `full-speed turns -1, want 0 to its turn limit 2`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{"alpha": tc.budget}}
			err := factoryValidateProviderBudgets(settings.ProviderBudgets)
			if tc.ok {
				if err != nil {
					t.Fatalf("validated %+v: %v", tc.budget, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), `host settings provider budget "alpha"`) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validated %+v: got %v, want a refusal naming alpha and %q", tc.budget, err, tc.want)
			}
			if err := factoryValidateHostSettings(settings); err == nil {
				t.Fatal("the host settings accepted a budget the scheduler refuses")
			}
		})
	}
}

// TestProviderBudgetPrioritiesAreValidated pins the priority tiers a provider
// takes: the four tiers are accepted, any other word and a tier listed twice
// are refused, and a budget that names none takes every tier (priority routing
// R5).
func TestProviderBudgetPrioritiesAreValidated(t *testing.T) {
	for _, tc := range []struct {
		name       string
		priorities []string
		ok         bool
		want       string
	}{
		{name: "none", priorities: nil, ok: true},
		{name: "one tier", priorities: []string{contract.FactoryPriorityHigh}, ok: true},
		{name: "all four", priorities: []string{contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh, contract.FactoryPriorityNormal, contract.FactoryPriorityLow}, ok: true},
		{name: "another word", priorities: []string{"fast"}, ok: false, want: `priority "fast", want urgent, high, normal or low`},
		{name: "whitespace around a tier", priorities: []string{" high "}, ok: false, want: `priority " high "`},
		{name: "listed twice", priorities: []string{contract.FactoryPriorityHigh, contract.FactoryPriorityHigh}, ok: false, want: `lists priority "high" twice`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := FactoryProviderBudget{Turns: 2, Priorities: tc.priorities}
			settings := FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{"alpha": budget}}
			err := factoryValidateProviderBudgets(settings.ProviderBudgets)
			if tc.ok {
				if err != nil {
					t.Fatalf("validated %+v: %v", budget, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), `host settings provider budget "alpha"`) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validated %+v: got %v, want a refusal naming alpha and %q", budget, err, tc.want)
			}
			if err := factoryValidateHostSettings(settings); err == nil {
				t.Fatal("the host settings accepted a budget the scheduler refuses")
			}
		})
	}
}

// TestAPoolCoversEveryPriority pins the pool coverage rule: a pool must have a
// provider for each of the four tiers, and one that does not is refused when
// the host settings are validated (priority routing R5).
func TestAPoolCoversEveryPriority(t *testing.T) {
	pools := []FactoryProviderPool{{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}}}}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 2, Priorities: []string{contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh, contract.FactoryPriorityNormal}},
	}
	if err := factoryValidateProviderPoolCoverage(pools, budgets); err == nil || !strings.Contains(err.Error(), `provider pool "pilot" has no provider for low priority`) {
		t.Fatalf("a pool with no low provider: got %v, want a refusal naming the missing tier", err)
	}
	if err := factoryValidateHostSettings(FactoryHostSettings{Lanes: 1, ProviderPools: pools, ProviderBudgets: budgets}); err == nil {
		t.Fatal("the host settings accepted a pool with no provider for low priority")
	}

	budgets["beta"] = FactoryProviderBudget{Turns: 2, Priorities: []string{contract.FactoryPriorityLow}}
	pools[0].Routes = append(pools[0].Routes, FactoryProviderPoolRoute{Model: "beta/model"})
	if err := factoryValidateHostSettings(FactoryHostSettings{Lanes: 1, ProviderPools: pools, ProviderBudgets: budgets}); err != nil {
		t.Fatalf("a pool covering every tier was refused: %v", err)
	}

	// A provider that names no tiers takes every tier, so one route suffices.
	delete(budgets, "beta")
	pools[0].Routes = pools[0].Routes[:1]
	budgets["alpha"] = FactoryProviderBudget{Turns: 2}
	if err := factoryValidateHostSettings(FactoryHostSettings{Lanes: 1, ProviderPools: pools, ProviderBudgets: budgets}); err != nil {
		t.Fatalf("a pool whose provider takes every tier was refused: %v", err)
	}
}

// TestProviderSpillPercentIsValidated pins the host's spill threshold: 0
// (absent), 50 and 100 are accepted and stored, and -1 and 101 are refused
// (background lanes D3).
func TestProviderSpillPercentIsValidated(t *testing.T) {
	for _, percent := range []int{0, 50, 100} {
		if err := factoryValidateHostSettings(FactoryHostSettings{Lanes: 1, ProviderSpillPercent: percent}); err != nil {
			t.Fatalf("spill percent %d was refused: %v", percent, err)
		}
	}
	for _, percent := range []int{-1, 101} {
		err := factoryValidateHostSettings(FactoryHostSettings{Lanes: 1, ProviderSpillPercent: percent})
		if err == nil || !strings.Contains(err.Error(), "provider spill percent") {
			t.Fatalf("spill percent %d: got %v, want a refusal naming the spill percent", percent, err)
		}
	}

	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, percent := range []int{0, 50, 100} {
		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, ProviderSpillPercent: percent}, ""); err != nil {
			t.Fatalf("store spill percent %d: %v", percent, err)
		}
		stored, _, err := s.HostSettings()
		if err != nil {
			t.Fatal(err)
		}
		if stored.ProviderSpillPercent != percent {
			t.Fatalf("stored spill percent %d, read %d", percent, stored.ProviderSpillPercent)
		}
	}
	for _, percent := range []int{-1, 101} {
		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, ProviderSpillPercent: percent}, ""); err == nil {
			t.Fatalf("store accepted spill percent %d", percent)
		}
	}
}
