package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func newFollowFixture(t *testing.T, defaults *FactoryDefaults) (*factoryDefaultsFixture, *factoryAPI) {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	f.agent.results["config/get"] = factoryPoolModelConfig()
	if defaults != nil {
		if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: defaults}); err != nil {
			t.Fatalf("put project settings: %v", err)
		}
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T", f.api)
	}
	return f, api
}

func followPinnedDefaults(impl, rev string) *FactoryDefaults {
	return &FactoryDefaults{
		TargetBranch:       "main",
		HostID:             "local",
		ImplementerRouting: json.RawMessage(impl),
		ReviewerRouting:    json.RawMessage(rev),
	}
}

func followDraft(t *testing.T, f *factoryDefaultsFixture, requestID string, edit func(*FactoryCreate)) FactoryItem {
	t.Helper()
	req := f.handoff(requestID, f.root)
	if edit != nil {
		edit(&req)
	}
	return f.created(t, req)
}

func followApprove(t *testing.T, f *factoryDefaultsFixture, item FactoryItem, person, requestID string) FactoryItem {
	t.Helper()
	approved, err := approveAs(t, f, item, person, requestID)
	if err != nil {
		t.Fatalf("approve %s: %v", item.ID, err)
	}
	return approved
}

func followSetState(t *testing.T, f *factoryDefaultsFixture, item FactoryItem, mutate func(*FactoryItem) error) FactoryItem {
	t.Helper()
	updated, err := f.store.Update(item.ID, "test-state-"+item.ID+"-"+strconv.FormatUint(item.Version, 10), item.Version, json.RawMessage(`{}`), mutate, time.Now())
	if err != nil {
		t.Fatalf("update %s: %v", item.ID, err)
	}
	return updated
}

func TestDefaultsMarkTheRolesTheyFill(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))

	open := f.handoff("open", f.root)
	resolved, err := api.factoryResolveDefaults(open)
	if err != nil {
		t.Fatalf("resolve open: %v", err)
	}
	if !resolved.Config.ImplementerFollows || !resolved.Config.ReviewerFollows {
		t.Fatalf("open handoff flags = %v/%v, want both following", resolved.Config.ImplementerFollows, resolved.Config.ReviewerFollows)
	}

	chosen := f.handoff("chosen", f.root)
	chosen.Config.ImplementerRouting = json.RawMessage(`{"model":"test/chosen"}`)
	resolved, err = api.factoryResolveDefaults(chosen)
	if err != nil {
		t.Fatalf("resolve chosen: %v", err)
	}
	if resolved.Config.ImplementerFollows || !resolved.Config.ReviewerFollows {
		t.Fatalf("chosen flags = %v/%v, want only the reviewer following", resolved.Config.ImplementerFollows, resolved.Config.ReviewerFollows)
	}
}

// TestAgentRoutingDefaultFollows: a project with agent routing and no
// FactoryDefaults record fills an open role from its own route, and the role
// still follows the default (G6, G7). A chosen role is not marked following.
func TestAgentRoutingDefaultFollows(t *testing.T) {
	f, api := newFollowFixture(t, nil)
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{Routing: json.RawMessage(`{"model":"test/model"}`)}); err != nil {
		t.Fatalf("put project settings: %v", err)
	}
	resolved, err := api.factoryResolveDefaults(f.handoff("agent-open", f.root))
	if err != nil {
		t.Fatalf("resolve open: %v", err)
	}
	if !resolved.Config.ImplementerFollows || !resolved.Config.ReviewerFollows {
		t.Fatalf("open handoff flags = %v/%v, want both following the project's agent routing",
			resolved.Config.ImplementerFollows, resolved.Config.ReviewerFollows)
	}
	if string(resolved.Config.ImplementerRouting) != `{"model":"test/model"}` {
		t.Fatalf("implementer routing = %s, want the project's agent routing", resolved.Config.ImplementerRouting)
	}

	chosen := f.handoff("agent-chosen", f.root)
	chosen.Config.ImplementerRouting = json.RawMessage(`{"model":"test/chosen"}`)
	resolved, err = api.factoryResolveDefaults(chosen)
	if err != nil {
		t.Fatalf("resolve chosen: %v", err)
	}
	if resolved.Config.ImplementerFollows || !resolved.Config.ReviewerFollows {
		t.Fatalf("chosen flags = %v/%v, want only the reviewer following",
			resolved.Config.ImplementerFollows, resolved.Config.ReviewerFollows)
	}

	// The flag is what lets a changed project agent route reach an approved
	// item from its next turn.
	item := followDraft(t, f, "create-agent", func(req *FactoryCreate) {
		req.Config.TargetBranch = "main"
		req.Config.HostID = "local"
	})
	item = followApprove(t, f, item, "sam@example.com", "approve-agent")
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{Routing: json.RawMessage(`{"model":"test/later"}`)}); err != nil {
		t.Fatalf("change project routing: %v", err)
	}
	changed, waiting, err := api.followDefaults(context.Background())
	if err != nil {
		t.Fatalf("followDefaults: %v", err)
	}
	if changed != 1 || waiting != 0 {
		t.Fatalf("follow = changed %d waiting %d, want the item changed", changed, waiting)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 2 || string(got.Approvals[1].Config.ImplementerRouting) != `{"model":"test/later"}` {
		t.Fatalf("approvals after the routing change = %d, latest route %s", len(got.Approvals), got.Approvals[len(got.Approvals)-1].Config.ImplementerRouting)
	}
}

// TestUnreadableHostSettingsFailsResolution: a host settings file that cannot
// be read is an error, not "the host names no default", so resolution never
// silently drops the follow flags.
func TestUnreadableHostSettingsFailsResolution(t *testing.T) {
	f, api := newFollowFixture(t, nil)
	if err := os.WriteFile(filepath.Join(f.store.dir, factoryHostSettingsFile), []byte("{not json"), 0600); err != nil {
		t.Fatalf("corrupt host settings: %v", err)
	}
	_, err := api.factoryResolveDefaults(f.handoff("host-unreadable", f.root))
	if err == nil || !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("resolve with unreadable host settings = %v, want unavailable", err)
	}
}

func TestHostDefaultFillsAProjectWithoutOne(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.agent.results["config/get"] = factoryPoolModelConfig()
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 4,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}},
		}},
		DefaultImplementerPool: "pilot",
		DefaultReviewerPool:    "pilot",
	}, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	api := f.api.(*factoryAPI)
	resolved, err := api.factoryResolveDefaults(f.handoff("host-default", f.root))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Config.ImplementerPool != "pilot" || !resolved.Config.ImplementerFollows {
		t.Fatalf("implementer = pool %q follows %v, want the host default pool following",
			resolved.Config.ImplementerPool, resolved.Config.ImplementerFollows)
	}
	if resolved.Config.ReviewerPool != "pilot" || !resolved.Config.ReviewerFollows {
		t.Fatalf("reviewer = pool %q follows %v, want the host default pool following",
			resolved.Config.ReviewerPool, resolved.Config.ReviewerFollows)
	}
}

func TestAChosenModelDoesNotFollow(t *testing.T) {
	route := json.RawMessage(`{"model":"test/chosen"}`)
	out := factoryCrewApply(FactoryConfig{}, FactoryConfig{}, FactoryCrewCommand{
		Implementer: &FactoryCrewPick{Route: route},
	})
	if out.ImplementerFollows {
		t.Fatal("a chosen implementer route marked the role as following")
	}
	out = factoryCrewApply(out, FactoryConfig{ImplementerRouting: route}, FactoryCrewCommand{
		Implementer: &FactoryCrewPick{Default: true},
	})
	if !out.ImplementerFollows {
		t.Fatal("a default pick did not mark the implementer as following")
	}

	sel, err := factoryRouteSetSelectionOf(contract.FactoryRouteSet{Implementer: route})
	if err != nil {
		t.Fatalf("selection: %v", err)
	}
	applied := factoryRouteApplied(FactoryConfig{ImplementerFollows: true}, sel)
	if applied.ImplementerFollows {
		t.Fatal("a route change did not clear the follow field")
	}
}

func TestAHandoffCannotSayItFollows(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))
	req := f.handoff("lie", f.root)
	req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/chosen"}`)
	req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/chosen"}`)
	req.Config.ImplementerFollows = true
	req.Config.ReviewerFollows = true
	resolved, err := api.factoryResolveDefaults(req)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Config.ImplementerFollows || resolved.Config.ReviewerFollows {
		t.Fatalf("flags = %v/%v, want a handoff's own fields dropped",
			resolved.Config.ImplementerFollows, resolved.Config.ReviewerFollows)
	}
}

func TestBulkChangeGivesRolesBack(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/default"}`, `{"model":"test/default"}`))
	item := followDraft(t, f, "create-1", func(req *FactoryCreate) {
		req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/chosen"}`)
	})
	approved := followApprove(t, f, item, "sam@example.com", "approve-1")
	if approved.Approvals[0].Config.ImplementerFollows {
		t.Fatal("the chosen implementer route starts as following")
	}

	res, err := api.changeFactoryRoutes(context.Background(), contract.FactoryRouteChangeRequest{
		RequestID: "bulk-defaults",
		Routes:    contract.FactoryRouteSet{ImplementerDefault: true},
	})
	if err != nil {
		t.Fatalf("changeFactoryRoutes: %v", err)
	}
	if res.Changed != 1 || len(res.Results) != 1 || res.Results[0].ItemID != item.ID {
		t.Fatalf("result = %+v, want one changed item listed", res)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	latest := got.Approvals[len(got.Approvals)-1].Config
	if !latest.ImplementerFollows || string(latest.ImplementerRouting) != `{"model":"test/default"}` {
		t.Fatalf("latest config = follows %v route %s, want the default route following",
			latest.ImplementerFollows, latest.ImplementerRouting)
	}
}
