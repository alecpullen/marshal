package bridge

import (
	"path/filepath"
	"strings"
	"testing"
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
