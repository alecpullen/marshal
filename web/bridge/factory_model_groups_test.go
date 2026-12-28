package bridge

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func openGroupTestStore(t *testing.T) *FactoryStore {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestGroupFillsItsPools(t *testing.T) {
	s := openGroupTestStore(t)
	settings := FactoryHostSettings{
		Lanes: 1,
		ModelGroups: []FactoryModelGroup{{
			Name: "flash",
			Models: []FactoryGroupModel{
				{Model: "alpha/deepseek-v4.1-flash", Build: "deepseek/deepseek-v4.1-flash-1214"},
				{Model: "beta/deepseek-v4.1-flash"},
			},
		}},
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Groups: []FactoryPoolGroup{{Name: "flash", Thinking: "high"}},
		}},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("PutHostSettings: %v", err)
	}
	got, _, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	want := []FactoryProviderPoolRoute{
		{Model: "alpha/deepseek-v4.1-flash", Thinking: "high"},
		{Model: "beta/deepseek-v4.1-flash", Thinking: "high"},
	}
	if len(got.ProviderPools) != 1 || !reflect.DeepEqual(got.ProviderPools[0].Routes, want) {
		t.Fatalf("routes = %+v, want %+v", got.ProviderPools[0].Routes, want)
	}
}

func TestGroupGainsAModelInEveryOrder(t *testing.T) {
	s := openGroupTestStore(t)
	prev := FactoryHostSettings{
		Lanes: 1,
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Kind: contract.FactoryProviderMetered},
			"beta":  {Kind: contract.FactoryProviderMetered},
			"gamma": {Kind: contract.FactoryProviderUnlimited, Turns: 1},
			"delta": {Kind: contract.FactoryProviderMetered},
		},
		ModelGroups: []FactoryModelGroup{{
			Name: "g",
			Models: []FactoryGroupModel{
				{Model: "alpha/m1"},
				{Model: "beta/m1"},
				{Model: "gamma/u1"},
			},
		}},
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Groups: []FactoryPoolGroup{{Name: "g"}},
			Orders: map[string][]string{
				contract.FactoryPriorityNormal: {"alpha/m1", "gamma/u1", "beta/m1"},
			},
		}},
	}
	if _, _, err := s.PutHostSettings(prev, ""); err != nil {
		t.Fatalf("seed PutHostSettings: %v", err)
	}

	next := prev
	next.ModelGroups = []FactoryModelGroup{{
		Name: "g",
		Models: []FactoryGroupModel{
			{Model: "alpha/m1"},
			{Model: "beta/m1"},
			{Model: "gamma/u1"},
			{Model: "delta/m1"},
		},
	}}
	next.ProviderPools = []FactoryProviderPool{{
		Name:   "pilot",
		Groups: []FactoryPoolGroup{{Name: "g"}},
		Orders: map[string][]string{
			contract.FactoryPriorityNormal: {"alpha/m1", "gamma/u1", "beta/m1"},
		},
	}}
	if _, _, err := s.PutHostSettings(next, ""); err != nil {
		t.Fatalf("PutHostSettings: %v", err)
	}
	got, _, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	// delta is metered like alpha and beta, so it lands after the last metered
	// model of its group; the unlimited gamma stays where it was.
	want := []string{"alpha/m1", "gamma/u1", "beta/m1", "delta/m1"}
	if order := got.ProviderPools[0].Orders[contract.FactoryPriorityNormal]; !reflect.DeepEqual(order, want) {
		t.Fatalf("normal order = %v, want %v", order, want)
	}
	wantRoutes := []FactoryProviderPoolRoute{
		{Model: "alpha/m1"}, {Model: "beta/m1"}, {Model: "gamma/u1"}, {Model: "delta/m1"},
	}
	if !reflect.DeepEqual(got.ProviderPools[0].Routes, wantRoutes) {
		t.Fatalf("routes = %+v, want %+v", got.ProviderPools[0].Routes, wantRoutes)
	}
}

func TestGroupLosesAModel(t *testing.T) {
	s := openGroupTestStore(t)
	settings := FactoryHostSettings{
		Lanes: 1,
		ModelGroups: []FactoryModelGroup{{
			Name:   "g",
			Models: []FactoryGroupModel{{Model: "alpha/m1"}, {Model: "beta/m1"}},
		}},
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Groups: []FactoryPoolGroup{{Name: "g"}},
			Orders: map[string][]string{
				contract.FactoryPriorityNormal: {"alpha/m1", "beta/m1"},
				contract.FactoryPriorityHigh:   {"beta/m1"},
			},
		}},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed PutHostSettings: %v", err)
	}
	settings.ModelGroups[0].Models = []FactoryGroupModel{{Model: "alpha/m1"}}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("PutHostSettings: %v", err)
	}
	got, _, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	if routes := got.ProviderPools[0].Routes; len(routes) != 1 || routes[0].Model != "alpha/m1" {
		t.Fatalf("routes = %+v, want alpha/m1 only", routes)
	}
	orders := got.ProviderPools[0].Orders
	if order := orders[contract.FactoryPriorityNormal]; !reflect.DeepEqual(order, []string{"alpha/m1"}) {
		t.Fatalf("normal order = %v, want alpha/m1", order)
	}
	if _, still := orders[contract.FactoryPriorityHigh]; still {
		t.Fatalf("high order = %v, want it removed when it becomes empty", orders[contract.FactoryPriorityHigh])
	}
}

func TestModelGroupsAreChecked(t *testing.T) {
	valid := func() FactoryHostSettings {
		return FactoryHostSettings{
			Lanes: 1,
			ProviderPools: []FactoryProviderPool{{
				Name: "pilot",
				Routes: []FactoryProviderPoolRoute{
					{Model: "alpha/m1"},
				},
			}},
			ModelGroups: []FactoryModelGroup{{
				Name:   "g",
				Models: []FactoryGroupModel{{Model: "alpha/m1"}},
			}},
		}
	}
	cases := []struct {
		name string
		edit func(*FactoryHostSettings)
		want []string
	}{
		{
			"no name",
			func(s *FactoryHostSettings) { s.ModelGroups[0].Name = "" },
			[]string{"model group", "name"},
		},
		{
			"a name twice",
			func(s *FactoryHostSettings) { s.ModelGroups = append(s.ModelGroups, s.ModelGroups[0]) },
			[]string{"model group", "g", "twice"},
		},
		{
			"no model",
			func(s *FactoryHostSettings) { s.ModelGroups[0].Models = nil },
			[]string{"model group", "g", "no models"},
		},
		{
			"two models of one provider",
			func(s *FactoryHostSettings) {
				s.ModelGroups[0].Models = append(s.ModelGroups[0].Models, FactoryGroupModel{Model: "alpha/m2"})
			},
			[]string{"model group", "g", "alpha", "twice"},
		},
		{
			"a reference that is not canonical",
			func(s *FactoryHostSettings) { s.ModelGroups[0].Models[0].Model = "not-a-ref" },
			[]string{"model group", "g", "not-a-ref", "canonical"},
		},
		{
			"a pool that names an unknown group",
			func(s *FactoryHostSettings) {
				s.ProviderPools[0] = FactoryProviderPool{Name: "pilot", Groups: []FactoryPoolGroup{{Name: "missing"}}}
			},
			[]string{"pool", "pilot", "missing"},
		},
		{
			"a pool that names a group twice",
			func(s *FactoryHostSettings) {
				s.ProviderPools[0] = FactoryProviderPool{Name: "pilot", Groups: []FactoryPoolGroup{{Name: "g"}, {Name: "g"}}}
			},
			[]string{"pool", "pilot", "g", "twice"},
		},
		{
			"two groups of one pool sharing a provider",
			func(s *FactoryHostSettings) {
				s.ModelGroups = append(s.ModelGroups, FactoryModelGroup{
					Name:   "h",
					Models: []FactoryGroupModel{{Model: "alpha/m2"}},
				})
				s.ProviderPools[0] = FactoryProviderPool{
					Name:   "pilot",
					Groups: []FactoryPoolGroup{{Name: "g"}, {Name: "h"}},
				}
			},
			[]string{"pool", "pilot", "alpha"},
		},
		{
			"a default pool that does not exist",
			func(s *FactoryHostSettings) { s.DefaultImplementerPool = "missing" },
			[]string{"default implementer pool", "missing"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := valid()
			tc.edit(&settings)
			s := openGroupTestStore(t)
			_, _, err := s.PutHostSettings(settings, "")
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
}

func TestAPoolWithoutGroupsKeepsItsBytes(t *testing.T) {
	s := openGroupTestStore(t)
	settings := FactoryHostSettings{
		Lanes: 1,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "alpha/m1"}},
		}},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("PutHostSettings: %v", err)
	}
	raw, err := os.ReadFile(s.factoryHostSettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(want) {
		t.Fatalf("stored bytes = %s, want %s", raw, want)
	}
}
