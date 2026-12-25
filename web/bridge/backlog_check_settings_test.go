package bridge

import (
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func TestBacklogCheckNeedsAnUnlimitedProvider(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	budgets := map[string]FactoryProviderBudget{
		"spare":   {Kind: contract.FactoryProviderUnlimited, Turns: 2},
		"metered": {Turns: 2},
	}
	settings := FactoryHostSettings{
		Lanes:           1,
		ProviderBudgets: budgets,
		BacklogCheck:    &FactoryBacklogCheck{Model: "spare/model"},
	}
	if _, _, err := store.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("unlimited provider refused: %v", err)
	}

	for _, model := range []string{"metered/model", "missing/model", "no-slash"} {
		s := settings
		s.BacklogCheck = &FactoryBacklogCheck{Model: model}
		_, _, err := store.PutHostSettings(s, "")
		if err == nil {
			t.Fatalf("model %q was accepted", model)
		}
	}
	s := settings
	s.BacklogCheck = &FactoryBacklogCheck{Model: "metered/model"}
	_, _, err = store.PutHostSettings(s, "")
	if err == nil || !strings.Contains(err.Error(), `is not on an unlimited provider`) {
		t.Fatalf("error = %v, want the unlimited-provider refusal", err)
	}
}

func TestBacklogCheckDailyRange(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	base := FactoryHostSettings{
		Lanes:           1,
		ProviderBudgets: map[string]FactoryProviderBudget{"spare": {Kind: contract.FactoryProviderUnlimited, Turns: 2}},
	}
	for _, daily := range []int{0, 1, 2000} {
		s := base
		s.BacklogCheck = &FactoryBacklogCheck{Model: "spare/model", Daily: daily}
		if _, _, err := store.PutHostSettings(s, ""); err != nil {
			t.Fatalf("daily %d refused: %v", daily, err)
		}
	}
	for _, daily := range []int{-1, 2001} {
		s := base
		s.BacklogCheck = &FactoryBacklogCheck{Model: "spare/model", Daily: daily}
		if _, _, err := store.PutHostSettings(s, ""); err == nil {
			t.Fatalf("daily %d accepted", daily)
		}
	}
}
