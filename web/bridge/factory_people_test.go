package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func newFactoryPeopleFixture(t *testing.T, pools []FactoryProviderPool, budgets map[string]FactoryProviderBudget) *factoryDefaultsFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	f.agent.results["config/get"] = factoryPoolModelConfig()
	f.srv.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	if pools == nil {
		pools = []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "alpha/model", Thinking: "high"},
				{Model: "beta/model"},
			},
		}}
	}
	if budgets == nil {
		budgets = map[string]FactoryProviderBudget{
			"alpha": {Turns: 8, People: []string{"sam@example.com"}},
			"beta":  {Turns: 4},
		}
	}
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12, ProviderPools: pools, ProviderBudgets: budgets,
	}, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	return f
}

func actorCtx(person string) context.Context {
	if person == "" {
		return WithActor(context.Background(), Actor{Kind: ActorOwner})
	}
	return WithActor(context.Background(), Actor{Kind: ActorPerson, Name: person})
}

func (f *factoryDefaultsFixture) poolDraft(t *testing.T, requestID, pool string) FactoryItem {
	t.Helper()
	req := f.handoff(requestID, f.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerPool = pool
	req.Config.ReviewerRouting = factoryDefaultsRouting()
	return f.created(t, req)
}

func approveAs(t *testing.T, f *factoryDefaultsFixture, item FactoryItem, person, requestID string) (FactoryItem, error) {
	t.Helper()
	api := f.api.(*factoryAPI)
	return api.Command(actorCtx(person), item.ID, FactoryCommand{
		RequestID: requestID, Kind: "approve", ExpectedVersion: item.Version,
		SettingsVersion: f.settingsVersion(t),
	})
}

func TestAnApprovalSkipsAProviderForOthers(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	item := f.poolDraft(t, "create-pool", "pilot")
	approved, err := approveAs(t, f, item, "bob@example.com", "approve-bob")
	if err != nil {
		t.Fatalf("approve as bob: %v", err)
	}
	routes := approved.Approvals[0].ImplementerPoolRoutes
	if len(routes) != 1 || routes[0].Model != "beta/model" {
		t.Fatalf("frozen routes = %+v, want only the open beta/model", routes)
	}
}

func TestItsOwnPeopleKeepTheProvider(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	item := f.poolDraft(t, "create-pool", "pilot")
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	routes := approved.Approvals[0].ImplementerPoolRoutes
	if len(routes) != 2 || routes[0].Model != "alpha/model" || routes[1].Model != "beta/model" {
		t.Fatalf("frozen routes = %+v, want both routes", routes)
	}
}

func TestTheOwnerSocketKeepsEveryProvider(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	item := f.poolDraft(t, "create-pool", "pilot")
	approved, err := approveAs(t, f, item, "", "approve-owner")
	if err != nil {
		t.Fatalf("approve as the owner: %v", err)
	}
	if routes := approved.Approvals[0].ImplementerPoolRoutes; len(routes) != 2 {
		t.Fatalf("frozen routes = %+v, want both routes", routes)
	}
}

func TestAPoolForOthersOnlyIsRefused(t *testing.T) {
	f := newFactoryPeopleFixture(t,
		[]FactoryProviderPool{{
			Name:   "alphaonly",
			Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}},
		}},
		map[string]FactoryProviderBudget{"alpha": {Turns: 8, People: []string{"sam@example.com"}}})
	item := f.poolDraft(t, "create-pool", "alphaonly")
	_, err := approveAs(t, f, item, "bob@example.com", "approve-bob")
	if err == nil || !strings.Contains(err.Error(), `every provider in "alphaonly" is for other people`) {
		t.Fatalf("approval as bob = %v, want the pool's people refusal", err)
	}
	if refusal, ok := factoryRefusalOf(err); !ok || refusal.Field != "config.implementerPool" {
		t.Fatalf("refusal = %+v, want the implementerPool field", refusal)
	}
}

func TestAPinnedRouteForOthersIsRefused(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	req := f.handoff("create-pinned", f.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = json.RawMessage(`{"model":"alpha/model"}`)
	req.Config.ReviewerRouting = factoryDefaultsRouting()
	item := f.created(t, req)

	if _, err := approveAs(t, f, item, "bob@example.com", "approve-bob"); err == nil ||
		!strings.Contains(err.Error(), "alpha is for other people") {
		t.Fatalf("approval as bob = %v, want the pinned route refusal", err)
	}

	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	api := f.api.(*factoryAPI)

	_, err = api.Command(actorCtx("bob@example.com"), approved.ID, FactoryCommand{
		RequestID: "set-route-bob", Kind: "set_route", ExpectedVersion: approved.Version,
		ImplementerRouting: json.RawMessage(`{"model":"alpha/model"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "alpha is for other people") {
		t.Fatalf("set_route as bob = %v, want the pinned route refusal", err)
	}

	_, err = api.changeFactoryRoutes(actorCtx("bob@example.com"), contract.FactoryRouteChangeRequest{
		RequestID: "bulk-bob",
		Routes: contract.FactoryRouteSet{
			Implementer: json.RawMessage(`{"model":"alpha/model"}`),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "alpha is for other people") {
		t.Fatalf("bulk change as bob = %v, want the pinned route refusal", err)
	}
}

func TestARouteChangeChecksOnlyWhatItNames(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	req := f.handoff("create-pinned", f.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = json.RawMessage(`{"model":"alpha/model"}`)
	req.Config.ReviewerRouting = factoryDefaultsRouting()
	item := f.created(t, req)
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	api := f.api.(*factoryAPI)
	if _, err := api.Command(actorCtx("bob@example.com"), approved.ID, FactoryCommand{
		RequestID: "set-reviewer-bob", Kind: "set_route", ExpectedVersion: approved.Version,
		ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
	}); err != nil {
		t.Fatalf("set_route naming only an open route = %v, want success", err)
	}
	if _, err := api.changeFactoryRoutes(actorCtx("bob@example.com"), contract.FactoryRouteChangeRequest{
		RequestID: "bulk-reviewer-bob",
		Routes: contract.FactoryRouteSet{
			Reviewer: json.RawMessage(`{"model":"test/model"}`),
		},
	}); err != nil {
		t.Fatalf("bulk change naming only an open route = %v, want success", err)
	}
}

func TestNoPeopleMeansEveryone(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, map[string]FactoryProviderBudget{
		"alpha": {Turns: 8},
		"beta":  {Turns: 4},
	})
	item := f.poolDraft(t, "create-pool", "pilot")
	approved, err := approveAs(t, f, item, "bob@example.com", "approve-bob")
	if err != nil {
		t.Fatalf("approve as bob: %v", err)
	}
	if routes := approved.Approvals[0].ImplementerPoolRoutes; len(routes) != 2 {
		t.Fatalf("frozen routes = %+v, want both routes when no people are named", routes)
	}
	if !factoryProviderOpenTo(FactoryProviderBudget{}, nil) {
		t.Fatal("a provider naming no people refused a nil actor")
	}
}

func TestPeopleAreValidated(t *testing.T) {
	for _, tc := range []struct {
		name   string
		people []string
		want   string
	}{
		{"blank", []string{" "}, "no login"},
		{"whitespace", []string{" sam@example.com"}, "surrounding whitespace"},
		{"duplicate", []string{"sam@example.com", "SAM@example.com"}, "twice"},
	} {
		err := factoryValidateProviderBudgets(map[string]FactoryProviderBudget{
			"alpha": {People: tc.people},
		})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestAnMCPApprovalFreezesItsPools(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	item := f.poolDraft(t, "create-pool", "pilot")
	api := f.api.(*factoryAPI)
	approved, err := api.CommandAuthorized(context.Background(), item.ID, FactoryCommand{
		RequestID: "mcp-approve-1", Kind: "approve", ExpectedVersion: item.Version,
	}, factoryPrincipal{
		ClientID: "c1", Action: "factory.approve_and_queue",
		Actor: Actor{Kind: ActorClient, Name: "c1"},
	})
	if err != nil {
		t.Fatalf("CommandAuthorized approve: %v", err)
	}
	routes := approved.Approvals[0].ImplementerPoolRoutes
	if len(routes) != 1 || routes[0].Model != "beta/model" {
		t.Fatalf("frozen routes = %+v, want only the open beta/model", routes)
	}
}

func TestALaterLimitLeavesApprovedWorkAlone(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, map[string]FactoryProviderBudget{
		"alpha": {Turns: 8},
		"beta":  {Turns: 4},
	})
	item := f.poolDraft(t, "create-pool", "pilot")
	approved, err := approveAs(t, f, item, "bob@example.com", "approve-bob")
	if err != nil {
		t.Fatalf("approve as bob: %v", err)
	}
	if len(approved.Approvals[0].ImplementerPoolRoutes) != 2 {
		t.Fatalf("frozen routes = %+v, want both routes", approved.Approvals[0].ImplementerPoolRoutes)
	}
	// A later limit on alpha leaves the approved item's frozen routes alone.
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
			"alpha": {Turns: 8, People: []string{"sam@example.com"}},
			"beta":  {Turns: 4},
		},
	}, ""); err != nil {
		t.Fatalf("later host settings: %v", err)
	}
	stored, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if routes := stored.Approvals[0].ImplementerPoolRoutes; len(routes) != 2 {
		t.Fatalf("a later limit changed an approved item's routes: %+v", routes)
	}
}
