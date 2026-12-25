package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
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

// TestAReviewerPoolIsFrozenAtApproval pins that a configuration may name a
// reviewer pool and that its ordered routes are frozen on the approval, so a
// later host edit cannot reorder them (priority routing R9 to R12).
func TestAReviewerPoolIsFrozenAtApproval(t *testing.T) {
	f := newFactoryPoolFixture(t)
	req := f.handoff("create-reviewer-pool", f.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryDefaultsRouting()
	req.Config.ReviewerRouting = factoryDefaultsRouting()
	req.Config.ReviewerPool = "pilot"
	item := f.created(t, req)
	if item.Draft.Config.ReviewerPool != "pilot" {
		t.Fatalf("draft reviewerPool = %q, want pilot", item.Draft.Config.ReviewerPool)
	}
	approved := f.approve(t, item.ID, FactoryCommand{
		RequestID:       "approve-reviewer-pool",
		Kind:            "approve",
		ExpectedVersion: item.Version,
		SettingsVersion: f.settingsVersion(t),
	})
	if approved.Code != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", approved.Code, approved.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, approved, &body)
	frozen := body.Item.Approvals[0].ReviewerPoolRoutes
	want := schedulePoolRoutes()
	if len(frozen) != len(want) || frozen[0] != want[0] || frozen[1] != want[1] {
		t.Fatalf("frozen reviewer pool routes = %+v, want %+v", frozen, want)
	}

	// A host edit after approval reorders the pool: the approved item keeps
	// the routes it was approved with.
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "beta/model"},
				{Model: "alpha/model", Thinking: "high"},
			},
		}},
	}, ""); err != nil {
		t.Fatalf("later host edit: %v", err)
	}
	stored, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.Approvals[0].ReviewerPoolRoutes; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("a host edit changed an approved item's reviewer routes: %+v", got)
	}
}

// TestAReviewerPoolRefusesAnExternalAgent pins that a reviewer pool cannot sit
// beside an external agent, whether that agent is the reviewer or the
// follow-up reviewer (priority routing R11).
func TestAReviewerPoolRefusesAnExternalAgent(t *testing.T) {
	f := newFactoryPoolFixture(t)
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	f.agent.results["config/external_agents"] = externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()})
	agent := json.RawMessage(`{"agent":"claude"}`)
	for _, tc := range []struct {
		name string
		conf FactoryConfig
	}{
		{"as reviewer", FactoryConfig{
			ProjectRoot:     f.root,
			ImplementerPool: "pilot",
			ReviewerRouting: agent,
			ReviewerPool:    "pilot",
		}},
		{"as follow-up reviewer", FactoryConfig{
			ProjectRoot:             f.root,
			ImplementerPool:         "pilot",
			ReviewerRouting:         factoryDefaultsRouting(),
			FollowUpReviewerRouting: agent,
			ReviewerPool:            "pilot",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := api.factoryValidateRoutes(context.Background(), tc.conf)
			if err == nil || !strings.Contains(err.Error(), "an external agent reviews on its own; remove the reviewer pool") {
				t.Fatalf("error = %v, want the external-agent reviewer pool refusal", err)
			}
		})
	}
}

// TestADefaultReviewerPoolIsInherited pins the reviewer's half of R12: a
// project's factory defaults may name the reviewer's pool, and a handoff that
// states no reviewer pool, reviewer route or follow-up reviewer route inherits
// it.
func TestADefaultReviewerPoolIsInherited(t *testing.T) {
	f := newFactoryPoolFixture(t)
	routing := factoryDefaultsRouting()
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		ImplementerRouting: routing,
		ReviewerRouting:    routing,
		ReviewerPool:       "pilot",
	}})
	req := f.handoff("default-reviewer-pool", f.root)
	req.Config.TargetBranch = "main"
	resolved, sources := f.resolveWithSources(t, req)
	if resolved.ReviewerPool != "pilot" {
		t.Fatalf("reviewerPool = %q, want pilot", resolved.ReviewerPool)
	}
	assertFactorySources(t, sources, map[string]string{
		"reviewerPool":       factorySourceProjectFactoryDefaults,
		"implementerRouting": factorySourceProjectFactoryDefaults,
		"reviewerRouting":    factorySourceProjectFactoryDefaults,
		"targetBranch":       factorySourceRequest,
	})

	item := f.created(t, req)
	if item.Draft.Config.ReviewerPool != "pilot" {
		t.Fatalf("draft reviewerPool = %q, want pilot", item.Draft.Config.ReviewerPool)
	}
}

// TestAnItemsOwnReviewerBeatsTheDefaultPool pins that a reviewer chosen on the
// item wins over the project's default reviewer pool (priority routing R11,
// R12).
func TestAnItemsOwnReviewerBeatsTheDefaultPool(t *testing.T) {
	f := newFactoryPoolFixture(t)
	routing := factoryDefaultsRouting()
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		ImplementerRouting: routing,
		ReviewerRouting:    routing,
		ReviewerPool:       "pilot",
	}})
	for _, tc := range []struct {
		name  string
		apply func(*FactoryCreate)
	}{
		{name: "a named reviewer model", apply: func(req *FactoryCreate) {
			req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/model"}`)
		}},
		{name: "an external reviewer agent", apply: func(req *FactoryCreate) {
			req.Config.ReviewerRouting = json.RawMessage(`{"agent":"claude"}`)
		}},
		{name: "a reviewer effort only", apply: func(req *FactoryCreate) {
			req.Config.ReviewerRouting = json.RawMessage(`{"thinking":"high"}`)
		}},
		{name: "a follow-up reviewer route", apply: func(req *FactoryCreate) {
			req.Config.FollowUpReviewerRouting = json.RawMessage(`{"model":"test/model"}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := f.handoff("own-reviewer-"+strings.ReplaceAll(tc.name, " ", "-"), f.root)
			tc.apply(&req)
			resolved, sources := f.resolveWithSources(t, req)
			if resolved.ReviewerPool != "" {
				t.Fatalf("reviewerPool = %q, want empty when the item states its own reviewer", resolved.ReviewerPool)
			}
			if sources["reviewerPool"] != factorySourceUnset {
				t.Fatalf("reviewerPool source = %q, want unset", sources["reviewerPool"])
			}
		})
	}
}

// TestMovingTheReviewerRouteLeavesThePool pins that a route change naming a
// reviewer route drops the reviewer pool and its frozen routes, while moving
// the implementer route carries the reviewer pool over.
func TestMovingTheReviewerRouteLeavesThePool(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	p := &factoryPrincipal{ClientID: "studio", Action: "set_route"}

	i := loopItem()
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/implementer"}`)
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/reviewer"}`)
	i.Approvals[0].Config.ReviewerPool = "pilot"
	i.Approvals[0].ReviewerPoolRoutes = schedulePoolRoutes()
	if err := factoryApplySetRoute(&i, FactoryCommand{
		Kind:            "set_route",
		ReviewerRouting: json.RawMessage(`{"model":"test/other"}`),
	}, p, now); err != nil {
		t.Fatalf("set_route reviewer: %v", err)
	}
	if len(i.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(i.Approvals))
	}
	if i.Approvals[1].Config.ReviewerPool != "" {
		t.Fatalf("reviewerPool = %q, want cleared when the reviewer route moves", i.Approvals[1].Config.ReviewerPool)
	}
	if len(i.Approvals[1].ReviewerPoolRoutes) != 0 {
		t.Fatalf("reviewer pool routes = %+v, want none on the new revision", i.Approvals[1].ReviewerPoolRoutes)
	}
	if !factoryApprovalRouteOnlyStep(i.Approvals[0], i.Approvals[1]) {
		t.Fatal("moving the reviewer route was not read as a route-only revision")
	}

	j := loopItem()
	j.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/implementer"}`)
	j.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/reviewer"}`)
	j.Approvals[0].Config.ReviewerPool = "pilot"
	j.Approvals[0].ReviewerPoolRoutes = schedulePoolRoutes()
	if err := factoryApplySetRoute(&j, FactoryCommand{
		Kind:               "set_route",
		ImplementerRouting: json.RawMessage(`{"model":"test/other"}`),
	}, p, now); err != nil {
		t.Fatalf("set_route implementer: %v", err)
	}
	if len(j.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(j.Approvals))
	}
	if j.Approvals[1].Config.ReviewerPool != "pilot" {
		t.Fatalf("reviewerPool = %q, want pilot carried over", j.Approvals[1].Config.ReviewerPool)
	}
	if got := j.Approvals[1].ReviewerPoolRoutes; len(got) != 2 || got[0].Model != "alpha/model" {
		t.Fatalf("reviewer pool routes = %+v, want carried over", got)
	}
}

// TestNamingTheCurrentRouteTakesTheItemOffItsPool pins that a route change that
// names the route already in force still appends a revision and clears that
// role's pool: naming the route is the only way to take an item off its pool,
// and the revision must be journalled even though the route bytes are equal.
func TestNamingTheCurrentRouteTakesTheItemOffItsPool(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	p := &factoryPrincipal{ClientID: "studio", Action: "set_route"}

	for _, tc := range []struct {
		name  string
		apply func(FactoryItem, *FactoryCommand)
		pool  func(FactoryApproval) string
	}{
		{
			name: "reviewer",
			apply: func(i FactoryItem, cmd *FactoryCommand) {
				cmd.ReviewerRouting = i.Approvals[0].Config.ReviewerRouting
			},
			pool: func(a FactoryApproval) string { return a.Config.ReviewerPool },
		},
		{
			name: "implementer",
			apply: func(i FactoryItem, cmd *FactoryCommand) {
				cmd.ImplementerRouting = i.Approvals[0].Config.ImplementerRouting
			},
			pool: func(a FactoryApproval) string { return a.Config.ImplementerPool },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := loopItem()
			i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/implementer"}`)
			i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/reviewer"}`)
			i.Approvals[0].Config.ReviewerPool = "pilot"
			i.Approvals[0].ReviewerPoolRoutes = schedulePoolRoutes()
			i.Approvals[0].Config.ImplementerPool = "pilot"
			i.Approvals[0].ImplementerPoolRoutes = schedulePoolRoutes()
			cmd := FactoryCommand{Kind: "set_route"}
			tc.apply(i, &cmd)
			if err := factoryApplySetRoute(&i, cmd, p, now); err != nil {
				t.Fatalf("set_route naming the current %s route: %v", tc.name, err)
			}
			if len(i.Approvals) != 2 {
				t.Fatalf("approvals = %d, want 2: naming the current route appends the revision that clears its pool", len(i.Approvals))
			}
			if got := tc.pool(i.Approvals[1]); got != "" {
				t.Fatalf("%s pool = %q, want cleared", tc.name, got)
			}
		})
	}
}

// TestMovingTheImplementerRouteOnAPooledItemIsAccepted pins that the candidate
// set_route and route-only retry validate has the implementer pool cleared
// when the implementer route moves, so a pooled item can be moved off its pool
// by its own route controls instead of being refused for naming both a pool
// and a routing.
func TestMovingTheImplementerRouteOnAPooledItemIsAccepted(t *testing.T) {
	item := loopItem()
	item.Approvals[0].Config.ImplementerPool = "pilot"
	item.Approvals[0].ImplementerPoolRoutes = schedulePoolRoutes()
	candidate, named, err := factoryRouteCandidate(item, FactoryCommand{
		Kind:               "set_route",
		ImplementerRouting: json.RawMessage(`{"model":"test/other"}`),
	})
	if err != nil || !named {
		t.Fatalf("route candidate: named=%v err=%v", named, err)
	}
	if candidate.ImplementerPool != "" {
		t.Fatalf("implementerPool = %q, want cleared in the candidate", candidate.ImplementerPool)
	}
	if len(candidate.ImplementerRouting) == 0 {
		t.Fatal("the candidate carries no implementer route")
	}
}

// TestABulkRouteChangeCarriesTheFrozenPools pins that the bulk route change
// path builds its revision through the same pool rule as set_route: moving the
// implementer route clears the implementer's pool and its routes while keeping
// the reviewer's frozen pool, and moving the reviewer route clears the
// reviewer's pool and its routes while keeping the implementer's.
func TestABulkRouteChangeCarriesTheFrozenPools(t *testing.T) {
	f := newFactoryPoolFixture(t)
	c := routeChangeController(t, f)

	item := routeChangeItem(t, f, f.root, "bulk-implementer", func(a *FactoryApproval, dst *FactoryItem) {
		a.Config.ImplementerPool = "pilot"
		a.Config.ReviewerPool = "pilot"
		a.ImplementerPoolRoutes = schedulePoolRoutes()
		a.ReviewerPoolRoutes = schedulePoolRoutes()
		dst.State = "queued"
	})
	res := c.ChangeRoutes(factoryRouteSelection{
		implementer:    json.RawMessage(`{"model":"test/other"}`),
		hasImplementer: true,
	}, factoryRouteFilter{ItemIDs: []string{item.ID}}, "req-bulk-implementer", "move the implementer")
	if res.Changed != 1 {
		t.Fatalf("bulk implementer change = %+v, want one changed item", res)
	}
	moved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(moved.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(moved.Approvals))
	}
	next := moved.Approvals[1]
	if next.Config.ReviewerPool != "pilot" || len(next.ReviewerPoolRoutes) != 2 || next.ReviewerPoolRoutes[0].Model != "alpha/model" {
		t.Fatalf("moving the implementer route dropped the reviewer pool: %q %+v", next.Config.ReviewerPool, next.ReviewerPoolRoutes)
	}
	if next.Config.ImplementerPool != "" {
		t.Fatalf("moving the implementer route left implementerPool = %q, want cleared", next.Config.ImplementerPool)
	}
	if len(next.ImplementerPoolRoutes) != 0 {
		t.Fatalf("moving the implementer route left frozen implementer routes: %+v", next.ImplementerPoolRoutes)
	}

	reviewed := routeChangeItem(t, f, f.root, "bulk-reviewer", func(a *FactoryApproval, dst *FactoryItem) {
		a.Config.ImplementerPool = "pilot"
		a.Config.ReviewerPool = "pilot"
		a.ImplementerPoolRoutes = schedulePoolRoutes()
		a.ReviewerPoolRoutes = schedulePoolRoutes()
		dst.State = "queued"
	})
	res = c.ChangeRoutes(factoryRouteSelection{
		reviewer:    json.RawMessage(`{"model":"test/other"}`),
		hasReviewer: true,
	}, factoryRouteFilter{ItemIDs: []string{reviewed.ID}}, "req-bulk-reviewer", "move the reviewer")
	if res.Changed != 1 {
		t.Fatalf("bulk reviewer change = %+v, want one changed item", res)
	}
	cleared, err := f.store.Get(reviewed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := cleared.Approvals[1]; got.Config.ReviewerPool != "" || len(got.ReviewerPoolRoutes) != 0 {
		t.Fatalf("moving the reviewer route left a reviewer pool: %q %+v", got.Config.ReviewerPool, got.ReviewerPoolRoutes)
	}
	if got := cleared.Approvals[1]; len(got.ImplementerPoolRoutes) != 2 {
		t.Fatalf("moving the reviewer route dropped the implementer pool: %+v", got.ImplementerPoolRoutes)
	}
}

// TestALocalModelIsLeftOutOfTheReviewerPool pins R10: a pool route whose
// provider runs on the local machine is left out of the reviewer's pool, while
// the implementer's pool may still use it.
func TestALocalModelIsLeftOutOfTheReviewerPool(t *testing.T) {
	f := newFactoryPoolFixture(t)
	cfg := factoryPoolModelConfig()
	providers := cfg["providers"].(map[string]any)
	providers["local"] = map[string]any{"type": "openai_compatible", "hasKey": true, "baseUrl": "http://localhost:11434/v1"}
	f.agent.results["config/get"] = cfg
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "mixed",
			Routes: []FactoryProviderPoolRoute{
				{Model: "local/model"},
				{Model: "alpha/model"},
			},
		}},
	}, ""); err != nil {
		t.Fatalf("seed local pool: %v", err)
	}
	conf := FactoryConfig{
		ProjectRoot:     f.root,
		ImplementerPool: "mixed",
		ReviewerPool:    "mixed",
		ReviewerRouting: factoryDefaultsRouting(),
	}
	implementer, reviewer, err := api.factoryFreezeProviderPools(context.Background(), conf, nil)
	if err != nil {
		t.Fatalf("freeze pools: %v", err)
	}
	if len(implementer) != 2 {
		t.Fatalf("implementer routes = %+v, want both routes", implementer)
	}
	if len(reviewer) != 1 || reviewer[0].Model != "alpha/model" {
		t.Fatalf("reviewer routes = %+v, want only the remote alpha/model", reviewer)
	}

	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes:         12,
		ProviderPools: []FactoryProviderPool{{Name: "localonly", Routes: []FactoryProviderPoolRoute{{Model: "local/model"}}}},
	}, ""); err != nil {
		t.Fatalf("seed local-only pool: %v", err)
	}
	conf.ImplementerPool = ""
	conf.ReviewerPool = "localonly"
	if _, _, err := api.factoryFreezeProviderPools(context.Background(), conf, nil); err == nil || !strings.Contains(err.Error(), "reviewer pool has no route that may review") {
		t.Fatalf("local-only reviewer pool error = %v, want the no-review-route refusal", err)
	}
}
