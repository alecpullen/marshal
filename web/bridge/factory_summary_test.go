package bridge

import (
	"strings"
	"testing"
)

// The worded confirmation (factory-manager design D5, decision 6).
//
// A user-direction challenge carries a sentence the bridge words from the
// operation itself: the action and the items by title. The session shows it as
// the reason for the ask, so a person confirming reads what the operation does
// rather than a tool name and a wall of arguments.

func TestChallengeCarriesASummary(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, operateDirectionAccess(factoryAuthorityUserDirected))
	item := fx.createMarshalDraft(t, "summary-1")
	item = marshalSeed(t, fx, item, func(dst *FactoryItem) error {
		dst.Title = "Floor attention 3"
		return stoppedReadItem(t)(dst)
	})

	args := map[string]any{
		"projectId": fx.projectID, "requestId": "summary-act", "action": "retry",
		"items": []map[string]any{{"itemId": item.ID, "expectedVersion": item.Version, "rounds": 2}},
	}
	reply, failure := fx.callBuiltin(t, "", factoryToolAct, args)
	_ = challenge(t, reply, failure)
	summary, _ := failure["summary"].(string)
	if want := "Retry *Floor attention 3* with 2 more rounds"; summary != want {
		t.Fatalf("the challenge's summary = %q, want %q", summary, want)
	}
}

func TestSummaryNamesEveryItemOfAList(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, directionAccess(factoryAuthorityUserDirected))
	first := fx.createMarshalDraft(t, "summary-list-1")
	first = marshalSeed(t, fx, first, func(dst *FactoryItem) error {
		dst.Title = "Floor attention 3"
		return nil
	})
	second := fx.createMarshalDraft(t, "summary-list-2")
	second = marshalSeed(t, fx, second, func(dst *FactoryItem) error {
		dst.Title = "Restack the base"
		return nil
	})

	args := map[string]any{
		"projectId": fx.projectID, "requestId": "summary-list", "authority": factoryAuthorityUserDirected,
		"items": []map[string]any{
			{"itemId": first.ID, "expectedVersion": first.Version},
			{"itemId": second.ID, "expectedVersion": second.Version},
		},
	}
	reply, failure := fx.callBuiltin(t, "", factoryToolApproveAndQueue, args)
	_ = challenge(t, reply, failure)
	summary, _ := failure["summary"].(string)
	// One sentence names the whole list: the count, then every title, because a
	// person approving two drafts has to see both of them.
	if want := "Approve and queue 2 drafts: *Floor attention 3*, *Restack the base*"; summary != want {
		t.Fatalf("the list's summary = %q, want %q", summary, want)
	}
}

// TestSummaryIsAbsentWhereNothingIsConfirmed proves the field is additive: a
// refusal that asks for no confirmation carries no sentence, so it marshals as
// it always did.
func TestSummaryIsAbsentWhereNothingIsConfirmed(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	draft := f.seedItem(t, "draft", nil)
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolAct,
		actArgs(f.projectID, "summary-none", "retry", actItem(draft.ID, draft.Version, nil)))
	if !reply.IsError {
		t.Fatalf("a retry on a draft succeeded: %v", value)
	}
	if summary, ok := value["summary"]; ok && summary != "" {
		t.Fatalf("a state refusal carried a confirmation summary: %v", value)
	}
	if code, _ := value["code"].(string); strings.TrimSpace(code) == "" {
		t.Fatalf("the refusal carries no code: %v", value)
	}
}

// TestSummaryNamesTheMergeGrant proves a confirmation calls what a retry grants:
// the merges beside the rounds, because a merge grant is what the person is
// agreeing to.
func TestSummaryNamesTheMergeGrant(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, operateDirectionAccess(factoryAuthorityUserDirected))
	item := fx.createMarshalDraft(t, "summary-merges")
	item = marshalSeed(t, fx, item, func(dst *FactoryItem) error {
		dst.Title = "Floor attention 3"
		return stoppedReadItem(t)(dst)
	})

	args := map[string]any{
		"projectId": fx.projectID, "requestId": "summary-merges-act", "action": "retry",
		"items": []map[string]any{{"itemId": item.ID, "expectedVersion": item.Version, "rounds": 2, "merges": 3}},
	}
	reply, failure := fx.callBuiltin(t, "", factoryToolAct, args)
	_ = challenge(t, reply, failure)
	summary, _ := failure["summary"].(string)
	if want := "Retry *Floor attention 3* with 2 more rounds and 3 more merges"; summary != want {
		t.Fatalf("the challenge's summary = %q, want %q", summary, want)
	}
}
