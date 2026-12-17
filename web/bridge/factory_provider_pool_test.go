package bridge

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// factoryPoolModelConfig is the canned model catalog the pool tests validate
// against: three configured profiles and a discovered model list that
// advertises thinking levels for one of them.
func factoryPoolModelConfig() map[string]any {
	return map[string]any{
		"providers": map[string]any{
			"alpha": map[string]any{"type": "openai_compatible", "hasKey": true},
			"beta":  map[string]any{"type": "ollama", "hasKey": true},
			"test":  map[string]any{"type": "openai_compatible", "hasKey": true},
		},
		"models": map[string]any{"default": "test/model", "fast": "test/model", "reviewer": "test/model"},
		"discovered": map[string]any{
			"alpha": []map[string]any{
				{"id": "model", "thinkingLevels": []string{"low", "high"}},
			},
		},
	}
}

// newFactoryPoolFixture is the defaults harness with a two-profile catalog and
// an implementer pool ready on the host.
func newFactoryPoolFixture(t *testing.T) *factoryDefaultsFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	f.agent.results["config/get"] = factoryPoolModelConfig()
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "alpha/model", Thinking: "high"},
				{Model: "beta/model"},
			},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 8, Requests: 8, CapacityErrorCodes: []string{"plan_slots_busy"}},
			"beta":  {Turns: 4},
		},
	}, ""); err != nil {
		t.Fatalf("seed host provider pool: %v", err)
	}
	return f
}

func TestFactoryHostProviderPoolRoundTrip(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	settings := FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "alpha/model", Thinking: "high"},
				{Model: "beta/model"},
			},
		}, {
			Name:   "shared",
			Routes: []FactoryProviderPoolRoute{{Model: "alpha/fast"}},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 8, Requests: 8, CapacityErrorCodes: []string{"plan_slots_busy"}},
			"beta":  {Requests: 4},
		},
	}
	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/host-settings", nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("get host settings: status %d, body %s", rec.Code, rec.Body.String())
	}
	etag := strings.Trim(rec.Header().Get("ETag"), `"`)
	if etag == "" {
		t.Fatal("host settings GET carried no ETag")
	}
	headers := f.headers()
	headers["If-Match"] = `"` + etag + `"`
	rec = doReq(t, f.srv, http.MethodPut, "/api/factory/host-settings", settings, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("put host settings: status %d, body %s", rec.Code, rec.Body.String())
	}
	var state FactoryHostSettingsState
	decodeBody(t, rec, &state)
	if state.ETag == etag {
		t.Fatal("the written host settings kept the old ETag")
	}
	if len(state.Settings.ProviderPools) != 2 || state.Settings.ProviderPools[0].Name != "pilot" {
		t.Fatalf("pools = %+v", state.Settings.ProviderPools)
	}
	if routes := state.Settings.ProviderPools[0].Routes; len(routes) != 2 ||
		routes[0].Model != "alpha/model" || routes[0].Thinking != "high" || routes[1].Thinking != "" {
		t.Fatalf("pilot routes = %+v, want the canonical refs and thinking options in order", routes)
	}
	// Shared profile limits: two pools and one budget entry keyed by the
	// profile, with the exact capacity error code preserved.
	if got := state.Settings.ProviderBudgets["alpha"]; got.Turns != 8 || got.Requests != 8 ||
		len(got.CapacityErrorCodes) != 1 || got.CapacityErrorCodes[0] != "plan_slots_busy" {
		t.Fatalf("alpha budget = %+v", got)
	}
	eTagged := doReq(t, f.srv, http.MethodGet, "/api/factory/host-settings", nil, f.headers())
	if eTagged.Code != http.StatusOK {
		t.Fatalf("re-read host settings: status %d", eTagged.Code)
	}
	var reread FactoryHostSettingsState
	decodeBody(t, eTagged, &reread)
	if reread.ETag != state.ETag || len(reread.Settings.ProviderPools) != 2 || reread.Settings.ProviderBudgets["beta"].Requests != 4 {
		t.Fatalf("re-read host settings = %+v, want what was written", reread)
	}
	// A stale If-Match is a conflict and changes nothing.
	staleHeaders := f.headers()
	staleHeaders["If-Match"] = `"` + etag + `"`
	stale := doReq(t, f.srv, http.MethodPut, "/api/factory/host-settings",
		FactoryHostSettings{Lanes: 1}, staleHeaders)
	if stale.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale host settings write: status %d, want 412: %s", stale.Code, stale.Body.String())
	}
	if kept, _, err := f.store.HostSettings(); err != nil || kept.Lanes != 12 || len(kept.ProviderPools) != 2 {
		t.Fatalf("the refused write changed the settings: %+v %v", kept, err)
	}
}

// TestFactoryHostSettingsRefusesInvalidProviderPools pins the structural rules:
// duplicate pool names, a profile named twice in one pool, an empty pool, a
// route with no canonical ref, an invalid thinking level and invalid budgets
// are refused before anything is stored.
func TestFactoryHostSettingsRefusesInvalidProviderPools(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings FactoryHostSettings
		want     string
	}{
		{
			"duplicate pool name",
			FactoryHostSettings{Lanes: 1, ProviderPools: []FactoryProviderPool{
				{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}}},
				{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "beta/model"}}},
			}},
			"defined twice",
		},
		{
			"duplicate profile definition",
			FactoryHostSettings{Lanes: 1, ProviderPools: []FactoryProviderPool{
				{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}, {Model: "alpha/other"}}},
			}},
			"names provider profile \"alpha\" twice",
		},
		{
			"empty pool",
			FactoryHostSettings{Lanes: 1, ProviderPools: []FactoryProviderPool{{Name: "pilot"}}},
			"has no routes",
		},
		{
			"route without a canonical ref",
			FactoryHostSettings{Lanes: 1, ProviderPools: []FactoryProviderPool{
				{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "noslash"}}},
			}},
			"not a canonical provider/model reference",
		},
		{
			"invalid thinking level",
			FactoryHostSettings{Lanes: 1, ProviderPools: []FactoryProviderPool{
				{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "alpha/model", Thinking: "high low"}}},
			}},
			"invalid thinking level",
		},
		{
			"negative turn limit",
			FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {Turns: -1},
			}},
			"turn limit",
		},
		{
			"negative request limit",
			FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {Requests: -1},
			}},
			"request limit",
		},
		{
			"empty capacity error code",
			FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {CapacityErrorCodes: []string{""}},
			}},
			"capacity error code",
		},
		{
			"namespace with surrounding whitespace",
			FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {Requests: 1, Namespace: " shared"},
			}},
			"namespace has surrounding whitespace",
		},
		{
			"namespace without a request limit",
			FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {Namespace: "shared"},
			}},
			"names a namespace with no request limit",
		},
		{
			"aliases naming one namespace with different request limits",
			FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {Requests: 8, Namespace: "shared"},
				"beta":  {Requests: 4, Namespace: "shared"},
			}},
			"share namespace",
		},
		{
			"an alias naming another profile's own namespace",
			FactoryHostSettings{Lanes: 1, ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha":   {Requests: 8},
				"alpha-2": {Requests: 4, Namespace: "alpha"},
			}},
			"share namespace",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, _, err := s.PutHostSettings(tc.settings, ""); !errors.Is(err, errFactoryInput) {
				t.Fatalf("error = %v, want errFactoryInput", err)
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to name %q", err.Error(), tc.want)
			}
			got, _, err := s.HostSettings()
			if err != nil {
				t.Fatal(err)
			}
			if len(got.ProviderPools) != 0 || len(got.ProviderBudgets) != 0 {
				t.Fatalf("a refused write stored %+v", got)
			}
		})
	}
}

// TestFactoryValidateRoutesImplementerPool pins the route rules a pool selection
// answers to: a pool the host defines validates through the model catalog, and
// ambiguous, unknown, unsupported and empty selections are refused.
func TestFactoryValidateRoutesImplementerPool(t *testing.T) {
	f := newFactoryPoolFixture(t)
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	valid := FactoryConfig{
		ImplementerPool: "pilot",
		ReviewerRouting: factoryDefaultsRouting(),
	}
	if err := api.factoryValidateRoutes(context.Background(), valid); err != nil {
		t.Fatalf("the host pool was refused: %v", err)
	}
	t.Run("ambiguous pool plus pinned route", func(t *testing.T) {
		conf := valid
		conf.ImplementerRouting = factoryDefaultsRouting()
		err := api.factoryValidateRoutes(context.Background(), conf)
		if err == nil || !strings.Contains(err.Error(), "select either implementerPool or an implementer routing") {
			t.Fatalf("error = %v, want the ambiguous-selection refusal", err)
		}
	})
	t.Run("unknown pool", func(t *testing.T) {
		conf := valid
		conf.ImplementerPool = "missing"
		err := api.factoryValidateRoutes(context.Background(), conf)
		if err == nil || !strings.Contains(err.Error(), "unknown implementer pool") {
			t.Fatalf("error = %v, want the unknown-pool refusal", err)
		}
	})
	t.Run("unknown route provider", func(t *testing.T) {
		if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
			Lanes: 1,
			ProviderPools: []FactoryProviderPool{{
				Name:   "ghost",
				Routes: []FactoryProviderPoolRoute{{Model: "nope/model"}},
			}},
		}, ""); err != nil {
			t.Fatalf("store pool: %v", err)
		}
		conf := valid
		conf.ImplementerPool = "ghost"
		err := api.factoryValidateRoutes(context.Background(), conf)
		if err == nil || !strings.Contains(err.Error(), "implementer provider unavailable") {
			t.Fatalf("error = %v, want the unavailable-provider refusal", err)
		}
	})
	t.Run("unsupported external engine", func(t *testing.T) {
		catalog := factoryPoolModelConfig()
		catalog["providers"].(map[string]any)["ext"] = map[string]any{"type": "external_engine", "hasKey": true}
		f.agent.results["config/get"] = catalog
		if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
			Lanes: 1,
			ProviderPools: []FactoryProviderPool{{
				Name:   "engine",
				Routes: []FactoryProviderPoolRoute{{Model: "ext/model"}},
			}},
		}, ""); err != nil {
			t.Fatalf("store pool: %v", err)
		}
		conf := valid
		conf.ImplementerPool = "engine"
		err := api.factoryValidateRoutes(context.Background(), conf)
		if err == nil || !strings.Contains(err.Error(), "implementer provider engine unsupported") {
			t.Fatalf("error = %v, want the unsupported-engine refusal", err)
		}
		f.agent.results["config/get"] = factoryPoolModelConfig()
	})
	t.Run("invalid thinking level", func(t *testing.T) {
		if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
			Lanes: 1,
			ProviderPools: []FactoryProviderPool{{
				Name:   "thinking",
				Routes: []FactoryProviderPoolRoute{{Model: "alpha/model", Thinking: "medium"}},
			}},
		}, ""); err != nil {
			t.Fatalf("store pool: %v", err)
		}
		conf := valid
		conf.ImplementerPool = "thinking"
		err := api.factoryValidateRoutes(context.Background(), conf)
		if err == nil || !strings.Contains(err.Error(), "invalid implementer thinking level") {
			t.Fatalf("error = %v, want the thinking-level refusal", err)
		}
	})
}

// TestFactoryProviderPoolApprovalFreezesRoutes pins the approval freeze: the
// ordered routes are written on the approval, a host edit afterwards cannot
// change an approved item's route order or add a provider to it, and a host
// settings change between review and approval is a conflict.
func TestFactoryProviderPoolApprovalFreezesRoutes(t *testing.T) {
	f := newFactoryPoolFixture(t)
	req := f.handoff("create-pool", f.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerPool = "pilot"
	req.Config.ReviewerRouting = factoryDefaultsRouting()
	item := f.created(t, req)
	if item.Draft.Config.ImplementerPool != "pilot" {
		t.Fatalf("draft pool = %q, want pilot", item.Draft.Config.ImplementerPool)
	}
	if route := strings.TrimSpace(string(item.Draft.Config.ImplementerRouting)); route != "" && route != "null" {
		t.Fatalf("a pool draft carried a pinned implementer route: %s", item.Draft.Config.ImplementerRouting)
	}

	// A host edit between review and approval is refused as settings changed.
	reviewed := f.settingsVersion(t)
	if !strings.Contains(reviewed, ":host=") {
		t.Fatalf("settings version %q does not carry the host settings ETag", reviewed)
	}
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "beta/model"},
				{Model: "alpha/model", Thinking: "high"},
			},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 8, Requests: 8, CapacityErrorCodes: []string{"plan_slots_busy"}},
			"beta":  {Turns: 4},
		},
	}, ""); err != nil {
		t.Fatalf("host edit: %v", err)
	}
	stale := f.approve(t, item.ID, FactoryCommand{RequestID: "approve-stale", Kind: "approve", ExpectedVersion: 1, SettingsVersion: reviewed})
	if stale.Code != http.StatusConflict {
		t.Fatalf("approval after a host edit: status %d, body %s", stale.Code, stale.Body.String())
	}

	// Put the reviewed order back, approve, and check the frozen routes.
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "alpha/model", Thinking: "high"},
				{Model: "beta/model"},
			},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 8, Requests: 8, CapacityErrorCodes: []string{"plan_slots_busy"}},
			"beta":  {Turns: 4},
		},
	}, ""); err != nil {
		t.Fatalf("host edit back: %v", err)
	}
	approved := f.approve(t, item.ID, FactoryCommand{RequestID: "approve-1", Kind: "approve", ExpectedVersion: 1, SettingsVersion: f.settingsVersion(t)})
	if approved.Code != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", approved.Code, approved.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, approved, &body)
	if len(body.Item.Approvals) != 1 {
		t.Fatalf("approvals = %+v, want one", body.Item.Approvals)
	}
	frozen := body.Item.Approvals[0].ImplementerPoolRoutes
	want := []FactoryProviderPoolRoute{{Model: "alpha/model", Thinking: "high"}, {Model: "beta/model"}}
	if len(frozen) != len(want) || frozen[0] != want[0] || frozen[1] != want[1] {
		t.Fatalf("frozen pool routes = %+v, want %+v", frozen, want)
	}

	// A host edit after approval reorders the pool and adds a destination
	// provider. Neither reaches the approved item, and a fresh item approved
	// afterwards does freeze the new order — a current item keeps its older
	// approval's routes.
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "beta/model"},
				{Model: "alpha/model", Thinking: "high"},
			},
		}, {
			Name:   "extra",
			Routes: []FactoryProviderPoolRoute{{Model: "test/model"}},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{"alpha": {Turns: 8, Requests: 8}},
	}, ""); err != nil {
		t.Fatalf("later host edit: %v", err)
	}
	stored, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.Approvals[0].ImplementerPoolRoutes; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("a host edit changed an approved item's routes: %+v", got)
	}
	for _, r := range stored.Approvals[0].ImplementerPoolRoutes {
		if r.Model == "test/model" {
			t.Fatal("a host edit added a provider to an approved item")
		}
	}

	// A second item approved now freezes the new order: the older item keeps
	// running on its own older approval.
	req2 := f.handoff("create-pool-2", f.root)
	req2.Config.TargetBranch = "main"
	req2.Config.ImplementerPool = "pilot"
	req2.Config.ReviewerRouting = factoryDefaultsRouting()
	item2 := f.created(t, req2)
	approved2 := f.approve(t, item2.ID, FactoryCommand{RequestID: "approve-2", Kind: "approve", ExpectedVersion: 1, SettingsVersion: f.settingsVersion(t)})
	if approved2.Code != http.StatusOK {
		t.Fatalf("second approve: status %d, body %s", approved2.Code, approved2.Body.String())
	}
	var body2 struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, approved2, &body2)
	newRoutes := body2.Item.Approvals[0].ImplementerPoolRoutes
	if len(newRoutes) != 2 || newRoutes[0].Model != "beta/model" {
		t.Fatalf("second item's frozen routes = %+v, want the new order", newRoutes)
	}
	first, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Approvals[0].ImplementerPoolRoutes[0].Model != "alpha/model" {
		t.Fatalf("the older item's approval moved with the host edit: %+v", first.Approvals[0].ImplementerPoolRoutes)
	}
}

// TestFactoryProviderPoolDefaultResolutionKeepsPinnedRoutes pins the legacy
// default resolution: a pinned implementer route still inherits the project's
// routing, and a pool selection is not given a pinned route by any default.
func TestFactoryProviderPoolDefaultResolutionKeepsPinnedRoutes(t *testing.T) {
	f := newFactoryPoolFixture(t)
	routing := factoryDefaultsRouting()
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:       "main",
		ImplementerRouting: routing,
		ReviewerRouting:    routing,
	}})

	// A pinned route keeps inheriting the project's implementer routing.
	pinned := f.created(t, f.handoff("create-pinned", f.root))
	if len(pinned.Draft.Config.ImplementerRouting) == 0 {
		t.Fatal("a pinned implementer draft no longer inherits the project route")
	}

	// A pool draft is not given a pinned route, and validates.
	req := f.handoff("create-pool", f.root)
	req.Config.ImplementerPool = "pilot"
	pooled := f.created(t, req)
	if route := strings.TrimSpace(string(pooled.Draft.Config.ImplementerRouting)); route != "" && route != "null" {
		t.Fatalf("a pool draft inherited a pinned implementer route: %s", pooled.Draft.Config.ImplementerRouting)
	}
	if pooled.Draft.Config.ImplementerPool != "pilot" {
		t.Fatalf("pool = %q, want pilot", pooled.Draft.Config.ImplementerPool)
	}
}
