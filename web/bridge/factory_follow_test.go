package bridge

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func TestANewDefaultReachesApprovedItems(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))
	var items []FactoryItem
	for _, state := range []string{"queued", "implementing", "ready"} {
		item := followDraft(t, f, "create-"+state, nil)
		item = followApprove(t, f, item, "sam@example.com", "approve-"+state)
		if state != "queued" {
			item = followSetState(t, f, item, func(dst *FactoryItem) error {
				dst.State = state
				dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1}}
				return nil
			})
		}
		items = append(items, item)
	}
	planHash := items[0].Approvals[0].PlanHash

	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: followPinnedDefaults(`{"model":"test/later"}`, `{"model":"test/later"}`)}); err != nil {
		t.Fatalf("change defaults: %v", err)
	}
	changed, waiting, err := api.followDefaults(context.Background())
	if err != nil {
		t.Fatalf("followDefaults: %v", err)
	}
	if changed != 3 || waiting != 0 {
		t.Fatalf("follow = changed %d waiting %d, want all three changed", changed, waiting)
	}
	for _, item := range items {
		got, err := f.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Approvals) != 2 {
			t.Fatalf("item %s approvals = %d, want 2", item.ID, len(got.Approvals))
		}
		next := got.Approvals[1]
		if !next.RouteOnly || next.PlanHash != planHash || next.Plan != got.Approvals[0].Plan {
			t.Fatalf("item %s approval = %+v, want the route-only revision keeping the plan", item.ID, next)
		}
		if string(next.Config.ImplementerRouting) != `{"model":"test/later"}` ||
			string(next.Config.ReviewerRouting) != `{"model":"test/later"}` {
			t.Fatalf("item %s routes = %s / %s, want the new default", item.ID, next.Config.ImplementerRouting, next.Config.ReviewerRouting)
		}
		if !next.Config.ImplementerFollows || !next.Config.ReviewerFollows {
			t.Fatalf("item %s flags = %v/%v, want both following", item.ID, next.Config.ImplementerFollows, next.Config.ReviewerFollows)
		}
		if len(got.Rounds) != len(item.Rounds) {
			t.Fatalf("item %s rounds changed", item.ID)
		}
	}
}

func TestAGroupsNewModelReachesApprovedItems(t *testing.T) {
	f, api := newFollowFixture(t, &FactoryDefaults{
		TargetBranch:    "main",
		HostID:          "local",
		ImplementerPool: "pilot",
		ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
	})
	seed := func(models []FactoryGroupModel) {
		t.Helper()
		if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
			Lanes: 4,
			ModelGroups: []FactoryModelGroup{{
				Name:   "flash",
				Models: models,
			}},
			ProviderPools: []FactoryProviderPool{{
				Name:   "pilot",
				Groups: []FactoryPoolGroup{{Name: "flash"}},
			}},
		}, ""); err != nil {
			t.Fatalf("seed host settings: %v", err)
		}
	}
	seed([]FactoryGroupModel{{Model: "alpha/model"}})
	item := followDraft(t, f, "create-group", nil)
	item = followApprove(t, f, item, "sam@example.com", "approve-group")
	if got := item.Approvals[0].ImplementerPoolRoutes; len(got) != 1 || got[0].Model != "alpha/model" {
		t.Fatalf("frozen routes = %+v, want alpha/model only", got)
	}
	seed([]FactoryGroupModel{{Model: "alpha/model"}, {Model: "beta/model"}})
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
	if len(got.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(got.Approvals))
	}
	routes := got.Approvals[1].ImplementerPoolRoutes
	if len(routes) != 2 || routes[0].Model != "alpha/model" || routes[1].Model != "beta/model" {
		t.Fatalf("routes = %+v, want the group's two models", routes)
	}
	if !got.Approvals[1].RouteOnly {
		t.Fatal("the group change revision is not route-only")
	}
}

func TestAChosenFollowUpRouteIsLeftAlone(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))
	item := followDraft(t, f, "create-follow-up", nil)
	if !item.Draft.Config.ReviewerFollows {
		t.Fatal("the draft's reviewer did not follow the default")
	}
	chosen, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "crew-follow-up", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{FollowUpReviewer: &FactoryCrewPick{Route: json.RawMessage(`{"model":"test/model"}`)}},
	})
	if err != nil {
		t.Fatalf("set_crew follow-up: %v", err)
	}
	if chosen.Draft.Config.ReviewerFollows {
		t.Fatal("choosing a follow-up route left the reviewer role following the default")
	}
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: followPinnedDefaults(`{"model":"test/later"}`, `{"model":"test/later"}`)}); err != nil {
		t.Fatalf("change defaults: %v", err)
	}
	changed, waiting, err := api.followDefaults(context.Background())
	if err != nil {
		t.Fatalf("followDefaults: %v", err)
	}
	if changed != 1 || waiting != 0 {
		t.Fatalf("follow = changed %d waiting %d, want only the following implementer changed", changed, waiting)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Draft.Config.FollowUpReviewerRouting) != `{"model":"test/model"}` {
		t.Fatalf("follow-up route = %s, want the chosen route kept", got.Draft.Config.FollowUpReviewerRouting)
	}
	if string(got.Draft.Config.ReviewerRouting) != `{"model":"test/model"}` {
		t.Fatalf("reviewer route = %s, want the chosen reviewer kept", got.Draft.Config.ReviewerRouting)
	}
}

func TestAChosenModelIsLeftAlone(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))
	item := followDraft(t, f, "create-chosen", func(req *FactoryCreate) {
		req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/chosen"}`)
		req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/chosen"}`)
	})
	item = followApprove(t, f, item, "sam@example.com", "approve-chosen")
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: followPinnedDefaults(`{"model":"test/later"}`, `{"model":"test/later"}`)}); err != nil {
		t.Fatalf("change defaults: %v", err)
	}
	changed, waiting, err := api.followDefaults(context.Background())
	if err != nil {
		t.Fatalf("followDefaults: %v", err)
	}
	if changed != 0 || waiting != 0 {
		t.Fatalf("follow = changed %d waiting %d, want the chosen item left alone", changed, waiting)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 1 {
		t.Fatalf("approvals = %d, want 1", len(got.Approvals))
	}
}

func TestFollowDoesNotJournalAModelConfigReadFailure(t *testing.T) {
	f, api := newFollowFixture(t, &FactoryDefaults{
		TargetBranch:    "main",
		HostID:          "local",
		ImplementerPool: "pilot",
		ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
	})
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 4,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}},
		}},
	}, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	item := followDraft(t, f, "create-read-fail", nil)
	item = followApprove(t, f, item, "sam@example.com", "approve-read-fail")
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:    "main",
		HostID:          "local",
		ImplementerPool: "pilot",
		ReviewerRouting: json.RawMessage(`{"model":"test/later"}`),
	}}); err != nil {
		t.Fatalf("change defaults: %v", err)
	}
	f.agent.refusals = map[string]*childError{"config/get": {Code: -32603, Message: "no configuration"}}
	changed, waiting, err := api.followDefaults(context.Background())
	if err == nil {
		t.Fatal("followDefaults = nil error with the model configuration unreadable")
	}
	if changed != 0 || waiting != 1 {
		t.Fatalf("follow = changed %d waiting %d err %v, want one waiting", changed, waiting, err)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range got.History {
		if ev.Kind == factoryFollowRefusalKind {
			t.Fatalf("a model configuration read failure was journaled as a refusal: %+v", ev)
		}
	}
	if len(got.Approvals) != 1 {
		t.Fatalf("approvals = %d, want the item untouched", len(got.Approvals))
	}

	f.agent.refusals = nil
	changed, waiting, err = api.followDefaults(context.Background())
	if err != nil || changed != 1 || waiting != 0 {
		t.Fatalf("after config is readable = changed %d waiting %d err %v, want it changed", changed, waiting, err)
	}
}

func TestFollowWritesEachItemOnce(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))
	item := followDraft(t, f, "create-once", nil)
	item = followApprove(t, f, item, "sam@example.com", "approve-once")
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: followPinnedDefaults(`{"model":"test/later"}`, `{"model":"test/later"}`)}); err != nil {
		t.Fatalf("change defaults: %v", err)
	}
	if changed, _, err := api.followDefaults(context.Background()); err != nil || changed != 1 {
		t.Fatalf("first run = changed %d err %v, want 1", changed, err)
	}
	first, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed, waiting, err := api.followDefaults(context.Background())
	if err != nil || changed != 0 || waiting != 0 {
		t.Fatalf("second run = changed %d waiting %d err %v, want nothing", changed, waiting, err)
	}
	second, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.Version != first.Version || len(second.Approvals) != len(first.Approvals) {
		t.Fatalf("the second run wrote item %s again", item.ID)
	}
}

func TestFollowWaitsForAnUncertainStep(t *testing.T) {
	f, api := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))
	item := followDraft(t, f, "create-wait", nil)
	item = followApprove(t, f, item, "sam@example.com", "approve-wait")
	item = followSetState(t, f, item, func(dst *FactoryItem) error {
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "e1", Kind: "implement", Status: "uncertain"})
		return nil
	})
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: followPinnedDefaults(`{"model":"test/later"}`, `{"model":"test/later"}`)}); err != nil {
		t.Fatalf("change defaults: %v", err)
	}
	changed, waiting, err := api.followDefaults(context.Background())
	if err != nil {
		t.Fatalf("followDefaults: %v", err)
	}
	if changed != 0 || waiting != 1 {
		t.Fatalf("follow = changed %d waiting %d, want one waiting", changed, waiting)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 1 {
		t.Fatalf("approvals = %d, want the uncertain item untouched", len(got.Approvals))
	}
	got = followSetState(t, f, got, func(dst *FactoryItem) error {
		dst.Effects[len(dst.Effects)-1].Status = "completed"
		return nil
	})
	changed, waiting, err = api.followDefaults(context.Background())
	if err != nil || changed != 1 || waiting != 0 {
		t.Fatalf("after settling = changed %d waiting %d err %v, want it changed", changed, waiting, err)
	}
}

func TestFollowRunsAgainAfterARestart(t *testing.T) {
	f, _ := newFollowFixture(t, followPinnedDefaults(`{"model":"test/model"}`, `{"model":"test/model"}`))
	item := followDraft(t, f, "create-restart", nil)
	item = followApprove(t, f, item, "sam@example.com", "approve-restart")
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: followPinnedDefaults(`{"model":"test/later"}`, `{"model":"test/later"}`)}); err != nil {
		t.Fatalf("change defaults: %v", err)
	}
	dir := f.store.dir
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { reopened.Close() })
	restarted := NewFactoryAPI(reopened, NewFactoryController(reopened, nil, nil), f.fleet)
	_ = restarted
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := reopened.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Approvals) == 2 {
			if string(got.Approvals[1].Config.ImplementerRouting) != `{"model":"test/later"}` {
				t.Fatalf("restarted routes = %s, want the saved default", got.Approvals[1].Config.ImplementerRouting)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the restarted factory never applied the saved default: approvals %d", len(got.Approvals))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestFollowDoesNotJournalATransientPoolFailure: a control call that fails
// while freezing a pool is not a refusal of the new default. It counts as
// waiting, is retried, and is never written to the item's history as
// route_refused.
func TestFollowDoesNotJournalATransientPoolFailure(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{
		AgentAccount: contract.AgentAccountApprover,
		FactoryDefaults: &FactoryDefaults{
			TargetBranch:    "main",
			HostID:          "local",
			ImplementerPool: "pilot",
			ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
		},
	})
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "alpha/model"}},
		}},
	}, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	api := f.api.(*factoryAPI)
	item := followDraft(t, f, "create-transient", nil)
	item = followApprove(t, f, item, "sam@example.com", "approve-transient")

	// The pool now names an external agent, so freezing it for sam asks the
	// control agent, which fails transiently.
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "agent:claude/haiku"}},
		}},
	}, ""); err != nil {
		t.Fatalf("move pool to an agent route: %v", err)
	}
	f.agent.refusals = map[string]*childError{"config/external_agents": {Code: -32603, Message: "no external agents"}}

	changed, waiting, err := api.followDefaults(context.Background())
	if err == nil {
		t.Fatal("followDefaults = nil error with the control agent unavailable")
	}
	if changed != 0 || waiting != 1 {
		t.Fatalf("follow = changed %d waiting %d err %v, want one waiting", changed, waiting, err)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range got.History {
		if ev.Kind == factoryFollowRefusalKind {
			t.Fatalf("a transient pool failure was journaled as a refusal: %+v", ev)
		}
	}
	if len(got.Approvals) != 1 {
		t.Fatalf("approvals = %d, want the item untouched", len(got.Approvals))
	}

	f.agent.refusals = nil
	changed, waiting, err = api.followDefaults(context.Background())
	if err != nil || changed != 1 || waiting != 0 {
		t.Fatalf("after the control agent answers = changed %d waiting %d err %v, want it changed", changed, waiting, err)
	}
}

// TestAFollowedDefaultWithAnOwnerLimitedSignInIsRecorded: a followed default
// pool whose only route names a sign-in limited to another person is a
// refusal to record, not a transient failure to retry forever.
func TestAFollowedDefaultWithAnOwnerLimitedSignInIsRecorded(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:    "main",
		HostID:          "local",
		ImplementerPool: "pilot",
		ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
	}}); err != nil {
		t.Fatalf("put project settings: %v", err)
	}
	api := f.api.(*factoryAPI)
	item := followDraft(t, f, "create-owner-refusal", nil)
	item = followApprove(t, f, item, "bob@example.com", "approve-owner-refusal")

	// The pool now names a sign-in limited to sam, so bob cannot approve work
	// on it.
	f.agent.results["config/external_agents"] = limitedAgentAnswer()
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "agent:claude@sam/haiku"}},
		}},
	}, ""); err != nil {
		t.Fatalf("move pool to a limited sign-in: %v", err)
	}

	if _, waiting, err := api.followDefaults(context.Background()); err != nil {
		t.Fatalf("followDefaults: %v", err)
	} else if waiting != 0 {
		t.Fatalf("waiting = %d, want the refusal recorded instead of waiting", waiting)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	refusals := 0
	for _, ev := range got.History {
		if ev.Kind == factoryFollowRefusalKind && strings.Contains(ev.Message, "Only sam@example.com can send messages on Claude Agent (Sam).") {
			refusals++
		}
	}
	if refusals != 1 {
		t.Fatalf("refusal events = %d, want one with the owner refusal's words (history %+v)", refusals, got.History)
	}
}

func TestADefaultClosedToTheApproverIsRecorded(t *testing.T) {
	f := newFactoryPeopleFixture(t, nil, nil)
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:    "main",
		HostID:          "local",
		ImplementerPool: "pilot",
		ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
	}}); err != nil {
		t.Fatalf("put project settings: %v", err)
	}
	api := f.api.(*factoryAPI)
	item := followDraft(t, f, "create-closed", nil)
	item = followApprove(t, f, item, "bob@example.com", "approve-bob")
	if got := item.Approvals[0].ImplementerPoolRoutes; len(got) != 1 || got[0].Model != "beta/model" {
		t.Fatalf("frozen routes = %+v, want beta/model only", got)
	}
	// Close beta to bob too, so the default pool has no provider open to the
	// approver any more.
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
			"beta":  {Turns: 4, People: []string{"sam@example.com"}},
		},
	}, ""); err != nil {
		t.Fatalf("close providers: %v", err)
	}
	_, waiting, err := api.followDefaults(context.Background())
	if err != nil {
		t.Fatalf("followDefaults: %v", err)
	}
	if waiting != 0 {
		t.Fatalf("waiting = %d, want the refusal recorded instead of waiting", waiting)
	}
	got, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 1 {
		t.Fatalf("approvals = %d, want routes kept", len(got.Approvals))
	}
	if !reflect.DeepEqual(got.Approvals[0].ImplementerPoolRoutes, item.Approvals[0].ImplementerPoolRoutes) {
		t.Fatalf("routes changed to %+v, want them kept", got.Approvals[0].ImplementerPoolRoutes)
	}
	refusals := 0
	for _, ev := range got.History {
		if ev.Kind == factoryFollowRefusalKind && strings.Contains(ev.Message, "for other people") {
			refusals++
		}
	}
	if refusals != 1 {
		t.Fatalf("refusal events = %d, want one with the refusal's words (history %+v)", refusals, got.History)
	}
	_, _, err = api.followDefaults(context.Background())
	if err != nil {
		t.Fatalf("second followDefaults: %v", err)
	}
	again, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	second := 0
	for _, ev := range again.History {
		if ev.Kind == factoryFollowRefusalKind {
			second++
		}
	}
	if second != 1 {
		t.Fatalf("refusal events after a second run = %d, want the refusal recorded once", second)
	}
}
