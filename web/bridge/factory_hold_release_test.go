package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// releaseTestItem is an item held by alice whose delivery pull request stands
// on head, with a parked worker and a round that published that head.
func releaseTestItem(t *testing.T, head string) (FactoryItem, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{
		ID: "item-1", Version: 3, State: "checking", Title: "Hand back work",
		RepoID: "repo-1", Branch: "marshal/factory/item-1", BaseSHA: "base",
		Approvals: []FactoryApproval{{
			Revision: 1, Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"),
			Config: FactoryConfig{RepoID: "repo-1", TargetBranch: "main", Native: true, NoRequiredCIAcknowledged: true, MaxRounds: 5},
		}},
		PRs: []FactoryPR{{
			Number: 7, NodeID: "node-7", HeadRef: "marshal/factory/item-1", BaseRef: "main",
			HeadSHA: head, BaseSHA: "base", State: "open",
		}},
		Rounds: []FactoryRound{{
			Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: head,
			ImplementEffectID: "implement-1", StartedAt: now.Add(-time.Hour),
		}},
		Effects: []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, ExpectedHead: head,
		}, {
			ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, ExpectedHead: head,
		}},
		Hold: &contract.FactoryItemHold{
			ID: "hold-1", State: contract.FactoryHoldInForce,
			Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
			Reason: "finishing the UI by hand", Since: now.Add(-time.Hour), Head: head,
		},
	}
	return item, now
}

func releaseEvidence(head string, commits ...string) *factoryCompletionEvidence {
	pr := FactoryPR{
		Number: 7, NodeID: "node-7", HeadRef: "marshal/factory/item-1", BaseRef: "main",
		HeadSHA: head, BaseSHA: "base", State: "open",
	}
	return &factoryCompletionEvidence{HoldRelease: &factoryHoldReleaseEvidence{
		PR: &pr, RemoteHead: head, Proof: factoryBaseDescends, Commits: commits, CommitCount: len(commits),
	}}
}

func releaseCommand(mode contract.FactoryReleaseMode) FactoryCommand {
	return FactoryCommand{Kind: "release_hold", Reason: "done", Hold: &FactoryHoldCommand{HoldID: "hold-1", Mode: mode}}
}

func TestReleaseUnchangedContinues(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, releaseEvidence("aaaa"), nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if item.Hold != nil {
		t.Fatalf("release kept the hold: %+v", item.Hold)
	}
	if got := item.PRs[0].HeadSHA; got != "aaaa" {
		t.Fatalf("unchanged release moved the head to %q", got)
	}
	if factoryHistoryHas(item, "hold_head_adopted") {
		t.Fatalf("an unchanged branch was adopted: %+v", item.History)
	}
	if !factoryHistoryHas(item, "hold_released") {
		t.Fatalf("history %+v, want the release journalled", item.History)
	}
}

func TestReleaseForwardAdoptsAndReviews(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	ev := releaseEvidence("bbbb", "first push", "second push")
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if item.Hold != nil {
		t.Fatalf("release kept the hold: %+v", item.Hold)
	}
	if got := item.PRs[0].HeadSHA; got != "bbbb" {
		t.Fatalf("pull request head = %q, want the pushed head", got)
	}
	if got := item.Rounds[0].HeadSHA; got != "bbbb" {
		t.Fatalf("round head = %q, want the adopted head", got)
	}
	adopted := -1
	for n, e := range item.History {
		if e.Kind == "hold_head_adopted" {
			adopted = n
		}
	}
	if adopted < 0 {
		t.Fatalf("history %+v, want hold_head_adopted", item.History)
	}
	msg := item.History[adopted].Message
	if !strings.Contains(msg, "alice") || !strings.Contains(msg, "2 commits") {
		t.Fatalf("hold_head_adopted = %q, want the owner and the commit count", msg)
	}
	// The adopted head is checked and reviewed from the next boundary.
	obs := readyConflictObservation(item, "clean", "target")
	got, e, err := AdvanceFactory(item, obs, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (state %s), want the reviewer on the adopted head", e, got.State)
	}
	if e.ExpectedHead != "bbbb" {
		t.Fatalf("reviewer expected head = %q, want the adopted head", e.ExpectedHead)
	}
}

func TestReleaseFinishedReviewsWithoutImplementing(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	item.Rounds[0].Implementation = &FactoryReport{Outcome: "partial", Remaining: []string{"the rest of the plan"}}
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseFinished), alice, true, releaseEvidence("aaaa"), nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if item.Hold != nil {
		t.Fatalf("release kept the hold: %+v", item.Hold)
	}
	if item.State != "checking" {
		t.Fatalf("state = %q, want checking", item.State)
	}
	if item.Rounds[0].Review != nil || item.Rounds[0].CI != nil {
		t.Fatalf("a finished round kept its old evidence: %+v", item.Rounds[0])
	}
	held := false
	for _, cause := range item.Rounds[0].Causes {
		if cause == contract.FactoryRoundCauseHeldWork {
			held = true
		}
	}
	if !held {
		t.Fatalf("round causes = %v, want held_work", item.Rounds[0].Causes)
	}
	if impl := item.Rounds[0].Implementation; impl == nil || impl.Outcome != "complete" || len(impl.Remaining) != 0 {
		t.Fatalf("implementation = %+v, want finished work with nothing remaining", impl)
	}
	obs := readyConflictObservation(item, "clean", "target")
	got, e, err := AdvanceFactory(item, obs, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v, state %s), want a review and no implementer", e, got.Decision, got.State)
	}
}

func TestReleaseRewrittenAsksAndKeepsBranch(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	ev := &factoryCompletionEvidence{HoldRelease: &factoryHoldReleaseEvidence{
		PR:         &FactoryPR{Number: 7, NodeID: "node-7", HeadRef: "marshal/factory/item-1", BaseRef: "main", HeadSHA: "bbbb", BaseSHA: "base", State: "open"},
		RemoteHead: "bbbb", Proof: factoryBaseDiverged,
	}}
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if item.Hold != nil {
		t.Fatalf("a rewritten branch kept the hold: %+v", item.Hold)
	}
	if item.Decision == nil || item.Decision.Kind != "conflict" {
		t.Fatalf("decision = %+v, want a conflict question", item.Decision)
	}
	if !strings.Contains(item.Decision.Reason, "The branch was rewritten while alice held it") {
		t.Fatalf("decision reason = %q, want both heads named", item.Decision.Reason)
	}
	if got := item.PRs[0].HeadSHA; got != "aaaa" {
		t.Fatalf("a rewritten branch moved the recorded head to %q", got)
	}
	if factoryHistoryHas(item, "pr_head_adopted") {
		t.Fatalf("a rewritten branch was adopted: %+v", item.History)
	}
}

func TestReleaseUnreadableBranchKeepsHold(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := statusItem(t, store, "hold-release-unreadable", func(dst *FactoryItem) error {
		fixture := releaseTestItemNoT(t, "aaaa", now)
		fixture.ID = dst.ID
		fixture.Version = dst.Version
		fixture.Draft = dst.Draft
		*dst = fixture
		return nil
	})
	controller := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	p := &factoryPrincipal{ClientID: "client-1", Action: "factory.operate", Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	cmd := releaseCommand(contract.FactoryReleaseContinue)
	cmd.RequestID = "release-1"
	cmd.ExpectedVersion = item.Version
	if _, err := controller.command(context.Background(), item.ID, cmd, p); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "the branch could not be read, so the hold stays") {
		t.Fatalf("unreadable release = %v, want the hold to stay", err)
	}
	got, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hold == nil || got.Hold.ID != "hold-1" {
		t.Fatalf("an unreadable release removed the hold: %+v", got.Hold)
	}
}

func releaseTestItemNoT(t *testing.T, head string, now time.Time) FactoryItem {
	t.Helper()
	item, _ := releaseTestItem(t, head)
	return item
}

func TestWorkerBuildsOnHeldCommits(t *testing.T) {
	ctx := context.Background()
	g, item, worker, work, bare := factoryGitFixture(t)
	head, _, err := g.Seed(ctx, item, worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.Publish(ctx, item, worker, ""); err != nil {
		t.Fatal(err)
	}
	heldHead := head
	// The owner pushes two commits of their own outside the factory.
	other := filepath.Join(t.TempDir(), "other")
	gitText(t, "", "clone", "--branch", item.Branch, bare, other)
	gitText(t, other, "config", "user.email", "test@example.com")
	gitText(t, other, "config", "user.name", "Test")
	commitTestFile(t, other, "a.txt", "a\n")
	commitTestFile(t, other, "b.txt", "b\n")
	gitText(t, other, "push", "origin", "HEAD:refs/heads/"+item.Branch)
	adopted := gitText(t, other, "rev-parse", "HEAD")

	item.PRs = []FactoryPR{{Number: 1, NodeID: "node-1", HeadRef: item.Branch, BaseRef: "main", HeadSHA: heldHead, BaseSHA: item.BaseSHA, State: "open"}}
	item.Approvals = []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"), Config: FactoryConfig{RepoID: item.RepoID, TargetBranch: "main", Native: true, NoRequiredCIAcknowledged: true, MaxRounds: 5}}}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item.State = "checking"
	item.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: item.BaseSHA, HeadSHA: heldHead, ImplementEffectID: "implement-1"}}
	item.Effects = []FactoryEffect{{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedHead: heldHead}}
	item.Hold = &contract.FactoryItemHold{ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}, Reason: "doing it by hand", Since: now, Head: heldHead}

	pr := item.PRs[0]
	ev := &factoryCompletionEvidence{HoldRelease: &factoryHoldReleaseEvidence{
		PR:         &pr,
		RemoteHead: adopted,
		Proof:      g.HeadDescent(ctx, item, heldHead, adopted),
	}}
	ev.HoldRelease.CommitCount, ev.HoldRelease.Commits = g.holdCommits(ctx, item, heldHead, adopted)
	if ev.HoldRelease.Proof != factoryBaseDescends {
		t.Fatalf("proof = %d, want the held commits to be an ancestor of the push", ev.HoldRelease.Proof)
	}
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if ev.HoldRelease.CommitCount != 2 {
		t.Fatalf("commit count = %d, want 2", ev.HoldRelease.CommitCount)
	}
	obs := readyConflictObservation(item, "clean", "target")
	got, e, err := AdvanceFactory(item, obs, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v, want the reviewer on the adopted head", e)
	}
	if e.ExpectedHead != adopted {
		t.Fatalf("next step expected head = %q, want the adopted head %q", e.ExpectedHead, adopted)
	}
	if got.PRs[0].HeadSHA != adopted {
		t.Fatalf("pull request head = %q, want the adopted head", got.PRs[0].HeadSHA)
	}
	_ = work
}

func TestClientPersonBecomesHoldFor(t *testing.T) {
	grant := operateGrant(factoryAuthorityUserDirected)
	fx := newFactoryMCPFixture(t, grant)
	g := grant
	g.ProjectID = fx.projectID
	id, token := testAddClient(t, fx.srv, MCPClient{
		ID: "c-person", Name: "laptop", Person: "sam",
		FactoryGrants: []MCPFactoryProjectGrant{g},
	})
	f := &mcpFactoryToolFixture{factoryMCPFixture: fx, clientID: id, token: token}
	item := f.seedItem(t, "holdable", nil)
	args := actArgs(fx.projectID, "hold-person-1", "hold", actItem(item.ID, item.Version, nil))
	args["reason"] = "fixing the UI by hand"
	out := factoryToolOK(t, fx.srv, token, factoryToolAct, args)
	saved, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Hold == nil {
		t.Fatalf("the hold was not recorded: %+v", saved)
	}
	if saved.Hold.For != "sam" {
		t.Fatalf("hold for = %q, want the client's person sam", saved.Hold.For)
	}
	if saved.Hold.Owner.Kind != contract.ActorClient || saved.Hold.Owner.Name != "c-person" {
		t.Fatalf("hold owner = %+v, want the client", saved.Hold.Owner)
	}
	items, _ := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("factory_act answered %v", out)
	}
	entry, _ := items[0].(map[string]any)
	handover, _ := entry["handover"].(map[string]any)
	if handover == nil {
		t.Fatalf("hold answered no handover: %v", entry)
	}
	if handover["branch"] != item.Branch || handover["checkout"] == "" {
		t.Fatalf("handover = %v, want the branch and checkout line", handover)
	}
	// An existing client without a person works as before.
	if plain := (MCPClient{ID: "c-plain", Name: "shared-token"}); plain.Person != "" {
		t.Fatal("an existing client has a person")
	}
}

func callFactoryToolVerified(t *testing.T, s *Server, token, tool string, args any, verified string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":` +
		strconv.Quote(tool) + `,"arguments":` + string(raw) + `}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if verified != "" {
		req = req.WithContext(WithActor(req.Context(), Actor{Kind: ActorPerson, Name: verified}))
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var out rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: decode rpc response: %v (%s)", tool, err, rec.Body)
	}
	if out.Error != nil {
		t.Fatalf("%s: rpc error %d: %s", tool, out.Error.Code, out.Error.Message)
	}
	result, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var reply factoryToolReply
	if err := json.Unmarshal(result, &reply); err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(reply.Content[0].Text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestVerifiedPersonBeatsClientPerson(t *testing.T) {
	grant := operateGrant(factoryAuthorityUserDirected)
	fx := newFactoryMCPFixture(t, grant)
	g := grant
	g.ProjectID = fx.projectID
	id, token := testAddClient(t, fx.srv, MCPClient{
		ID: "c-person", Name: "laptop", Person: "sam",
		FactoryGrants: []MCPFactoryProjectGrant{g},
	})
	f := &mcpFactoryToolFixture{factoryMCPFixture: fx, clientID: id, token: token}

	// Both present: the person the proxy verified wins.
	item := f.seedItem(t, "verified-hold", nil)
	args := actArgs(fx.projectID, "hold-verified-1", "hold", actItem(item.ID, item.Version, nil))
	args["reason"] = "fixing the UI by hand"
	callFactoryToolVerified(t, fx.srv, token, factoryToolAct, args, "verified")
	saved, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Hold == nil || saved.Hold.For != "verified" {
		t.Fatalf("hold for = %+v, want the verified person", saved.Hold)
	}

	// Only the client's person: it is the hold's For.
	second := f.seedItem(t, "client-hold", nil)
	args = actArgs(fx.projectID, "hold-verified-2", "hold", actItem(second.ID, second.Version, nil))
	args["reason"] = "fixing the UI by hand"
	callFactoryToolVerified(t, fx.srv, token, factoryToolAct, args, "")
	saved, err = fx.store.Get(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Hold == nil || saved.Hold.For != "sam" {
		t.Fatalf("hold for = %+v, want the client's person sam", saved.Hold)
	}
}

func TestMarshalCannotTakeOver(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}, Reason: "fixing the UI",
	}}
	takeOver := FactoryCommand{Kind: "take_over", Reason: "taking over", Hold: &FactoryHoldCommand{HoldID: "hold-1"}}
	if marshalMayActAlone(item, takeOver, "session-1", nil, now) {
		t.Fatal("Marshal took a person's hold over on its own")
	}
	if !marshalMayActAlone(FactoryItem{ID: "i"}, FactoryCommand{Kind: "hold", Reason: "working on it"}, "session-1", nil, now) {
		t.Fatal("Marshal could not hold an unheld item")
	}
	own := item
	own.Hold = &contract.FactoryItemHold{ID: "hold-2", State: contract.FactoryHoldInForce,
		Owner: contract.Actor{Kind: contract.ActorAgent, Name: "session-1"}, Reason: "working on it"}
	release := FactoryCommand{Kind: "release_hold", Reason: "done", Hold: &FactoryHoldCommand{HoldID: "hold-2", Mode: contract.FactoryReleaseContinue}}
	if !marshalMayActAlone(own, release, "session-1", nil, now) {
		t.Fatal("Marshal could not release its own hold")
	}
	release.Hold.HoldID = "hold-1"
	if marshalMayActAlone(item, release, "session-1", nil, now) {
		t.Fatal("Marshal released another person's hold")
	}
}

func TestMarshalReleasesOnlyItsOwnHold(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	release := FactoryCommand{Kind: "release_hold", Reason: "done", Hold: &FactoryHoldCommand{HoldID: "hold-1", Mode: contract.FactoryReleaseContinue}}
	newHeld := func(owner contract.Actor) FactoryItem {
		return FactoryItem{ID: "i", Hold: &contract.FactoryItemHold{
			ID: "hold-1", State: contract.FactoryHoldInForce, Owner: owner, Reason: "working on it",
		}}
	}
	if !marshalMayActAlone(newHeld(contract.Actor{Kind: contract.ActorAgent, Name: "session-1"}), release, "session-1", nil, now) {
		t.Fatal("Marshal could not release its own session's hold")
	}
	refused := []struct {
		name  string
		owner contract.Actor
	}{
		{"another session", contract.Actor{Kind: contract.ActorAgent, Name: "session-2"}},
		{"the daemon owner", contract.Actor{Kind: contract.ActorOwner}},
		{"the factory", contract.Actor{Kind: contract.ActorFactory}},
		{"a person", contract.Actor{Kind: contract.ActorPerson, Name: "alice"}},
	}
	for _, tc := range refused {
		if marshalMayActAlone(newHeld(tc.owner), release, "session-1", nil, now) {
			t.Errorf("Marshal released %s's hold on its own", tc.name)
		}
	}
	if marshalMayActAlone(newHeld(contract.Actor{Kind: contract.ActorAgent, Name: "session-1"}), release, "", nil, now) {
		t.Error("Marshal released a hold with an empty session")
	}
}

func TestReleaseForwardWithoutPullRequest(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	item.PRs = nil
	item.Effects = []FactoryEffect{{
		ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer",
		Round: 1, ApprovalRevision: 1, ExpectedHead: "aaaa",
	}, {
		ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer",
		Round: 1, ApprovalRevision: 1, ExpectedHead: "aaaa",
		Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true},
	}}
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	ev := &factoryCompletionEvidence{HoldRelease: &factoryHoldReleaseEvidence{
		RemoteHead: "bbbb", Proof: factoryBaseDescends,
		Commits: []string{"first push", "second push"}, CommitCount: 2,
	}}
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if item.Hold != nil {
		t.Fatalf("release kept the hold: %+v", item.Hold)
	}
	if got := item.Rounds[0].HeadSHA; got != "bbbb" {
		t.Fatalf("round head = %q, want the adopted head", got)
	}
	obs := FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: "bbbb", RemoteHead: "bbbb", BaseSHA: "base", TargetHead: "target",
	}
	got, e, err := AdvanceFactory(item, obs, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "create_pr" {
		t.Fatalf("derived %+v (state %s, decision %+v), want create_pr", e, got.State, got.Decision)
	}
}

func TestReleaseFinishedWithoutPullRequest(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	item.PRs = nil
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	ev := &factoryCompletionEvidence{HoldRelease: &factoryHoldReleaseEvidence{
		RemoteHead: "bbbb", Proof: factoryBaseDescends, Commits: []string{"pushed by hand"}, CommitCount: 1,
	}}
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseFinished), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if item.Hold != nil {
		t.Fatalf("release kept the hold: %+v", item.Hold)
	}
	if got := item.Rounds[0].HeadSHA; got != "bbbb" {
		t.Fatalf("round head = %q, want the adopted head", got)
	}
	if item.State != "checking" {
		t.Fatalf("state = %q, want checking", item.State)
	}
	if !factoryHistoryHas(item, "held_work_finished") {
		t.Fatalf("history %+v, want held_work_finished", item.History)
	}
}

func TestHoldOverdueAsksOnceAndStays(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	until := now.Add(-time.Hour)
	item := statusItem(t, store, "hold-overdue", func(dst *FactoryItem) error {
		fixture := releaseTestItemNoT(t, "aaaa", now)
		fixture.ID = dst.ID
		fixture.Version = dst.Version
		fixture.Draft = dst.Draft
		fixture.Hold.Until = &until
		*dst = fixture
		return nil
	})
	controller := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	if err := controller.scheduleHeldItem(context.Background(), item); err != nil {
		t.Fatalf("held pass: %v", err)
	}
	got, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hold == nil {
		t.Fatal("an overdue hold was removed")
	}
	if got.Hold.AskedAt == nil || !got.Hold.AskedAt.Equal(now) {
		t.Fatalf("asked at = %v, want %v", got.Hold.AskedAt, now)
	}
	overdue := 0
	for _, ev := range got.History {
		if ev.Kind == "hold_overdue" {
			overdue++
		}
	}
	if overdue != 1 {
		t.Fatalf("hold_overdue events = %d, want one", overdue)
	}
	if err := controller.scheduleHeldItem(context.Background(), got); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	again, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Hold == nil || again.Hold.AskedAt == nil || !again.Hold.AskedAt.Equal(now) {
		t.Fatalf("second pass changed the question: %+v", again.Hold)
	}
	overdue = 0
	for _, ev := range again.History {
		if ev.Kind == "hold_overdue" {
			overdue++
		}
	}
	if overdue != 1 {
		t.Fatalf("hold_overdue events after a second pass = %d, want one", overdue)
	}
}

func TestOverdueSkipsAHoldJustExtended(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	until := now.Add(-time.Hour)
	stored := statusItem(t, store, "hold-overdue-extended", func(dst *FactoryItem) error {
		fixture := releaseTestItemNoT(t, "aaaa", now)
		fixture.ID = dst.ID
		fixture.Version = dst.Version
		fixture.Draft = dst.Draft
		fixture.Hold.Until = &until
		*dst = fixture
		return nil
	})
	// The stale read the held pass started from sees an overdue hold.
	stale := stored
	// The owner extends it before the overdue write lands.
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	newUntil := now.Add(time.Hour)
	cmd := FactoryCommand{Kind: "extend_hold", Reason: "still working", Hold: &FactoryHoldCommand{HoldID: "hold-1", Until: &newUntil}}
	extended := stale
	if err := factoryApplyCommandFrom(&extended, cmd, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("extend: %v", err)
	}
	if _, err := store.Update(stored.ID, "extended", stored.Version, json.RawMessage(`{"extended":true}`), func(dst *FactoryItem) error {
		extended.ID, extended.Version, extended.Draft = dst.ID, dst.Version, dst.Draft
		*dst = extended
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	controller := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	if err := controller.scheduleHeldItem(context.Background(), stale); err != nil {
		t.Fatalf("held pass: %v", err)
	}
	got, err := store.Get(stored.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hold == nil || got.Hold.AskedAt != nil {
		t.Fatalf("the extended hold was asked about: %+v", got.Hold)
	}
	for _, ev := range got.History {
		if ev.Kind == "hold_overdue" {
			t.Fatalf("a hold_overdue entry was written: %+v", got.History)
		}
	}
}

func TestQuietHoldAsksAfterThreeDays(t *testing.T) {
	since := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i", Title: "Quiet hold", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
		Reason: "waiting for design", Since: since,
	}}
	if factoryHoldOverdue(item, since.Add(72*time.Hour-time.Second)) {
		t.Fatal("a quiet hold asked before three days passed")
	}
	if !factoryHoldOverdue(item, since.Add(72*time.Hour)) {
		t.Fatal("a quiet hold never asked after three days")
	}
	// An agent's hold always has an end time, so one with none is not quiet.
	item.Hold.Owner = contract.Actor{Kind: contract.ActorAgent, Name: "session-1"}
	if factoryHoldOverdue(item, since.Add(96*time.Hour)) {
		t.Fatal("an agent's hold with no end time asked on the quiet clock")
	}
}

func TestPushResetsQuietClock(t *testing.T) {
	since := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	pushed := since.Add(48 * time.Hour)
	item := FactoryItem{ID: "i", Title: "Quiet hold", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
		Reason: "waiting for design", Since: since, PushedAt: &pushed,
	}}
	if factoryHoldOverdue(item, since.Add(96*time.Hour)) {
		t.Fatal("a push did not reset the quiet clock")
	}
	if !factoryHoldOverdue(item, pushed.Add(72*time.Hour)) {
		t.Fatal("the quiet clock did not ask three days after the push")
	}
}

func TestForgottenHoldReleasableByAnyone(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	asked := now.Add(-23 * time.Hour)
	item := FactoryItem{ID: "i", Title: "Forgotten hold", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
		Reason: "fixing the UI", Since: asked, AskedAt: &asked,
	}}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	cmd := releaseCommand(contract.FactoryReleaseContinue)
	if err := factoryHoldAdmits(item, cmd, p, now); err == nil {
		t.Fatal("another person released a hold before a day passed")
	}
	if err := factoryHoldAdmits(item, cmd, p, asked.Add(24*time.Hour+time.Second)); err != nil {
		t.Fatalf("a forgotten hold was not releasable by anyone: %v", err)
	}
}

func TestTakeOverNotifiesPreviousOwner(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	now := rig.f.now()
	item := statusItem(t, store, "hold-taken-over", func(dst *FactoryItem) error {
		fixture := releaseTestItemNoT(t, "aaaa", now)
		fixture.ID = dst.ID
		fixture.Version = dst.Version
		fixture.Draft = dst.Draft
		fixture.Title = "Finishing the UI by hand"
		fixture.Hold.Since = now
		*dst = fixture
		return nil
	})
	applied := item
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&applied, FactoryCommand{Kind: "hold", Reason: "fixing it by hand"}, alice, true, nil, nil, nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("holding an already-held item = %v, want the refusal", err)
	}
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	cmd := FactoryCommand{Kind: "take_over", Reason: "taking the UI over", Hold: &FactoryHoldCommand{HoldID: item.Hold.ID}}
	if err := factoryApplyCommandFrom(&applied, cmd, bob, true, nil, nil, nil, now); err != nil {
		t.Fatalf("take over: %v", err)
	}
	if _, err := store.Update(item.ID, "taken-over", item.Version, json.RawMessage(`{"taken":true}`), func(dst *FactoryItem) error {
		applied.ID, applied.Version, applied.Draft = dst.ID, dst.Version, dst.Draft
		*dst = applied
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	read := rig.s.occurrences.localRead(now)
	found := false
	for _, ask := range read.Asks {
		if ask.Thread != item.ID {
			continue
		}
		for _, want := range []string{"alice", "bob", "taking the UI over", "Finishing the UI by hand"} {
			if strings.Contains(ask.Ask, want) {
				found = true
			} else {
				found = false
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		t.Fatalf("asks = %+v, want a notice to alice that bob took the hold over", read.Asks)
	}
}

// releaseHeldItemForTest stores a held item and applies one release to it,
// returning the saved item.
func releaseHeldItemForTest(t *testing.T, store *FactoryStore, requestID string, now time.Time, owner contract.Actor, askedAt *time.Time, p *factoryPrincipal, when time.Time) FactoryItem {
	t.Helper()
	item := statusItem(t, store, requestID, func(dst *FactoryItem) error {
		fixture := releaseTestItemNoT(t, "aaaa", now)
		fixture.ID = dst.ID
		fixture.Version = dst.Version
		fixture.Draft = dst.Draft
		fixture.Title = "Finishing the UI by hand"
		fixture.Hold.Owner = owner
		fixture.Hold.AskedAt = askedAt
		*dst = fixture
		return nil
	})
	applied := item
	if err := factoryApplyCommandFrom(&applied, releaseCommand(contract.FactoryReleaseContinue), p, true, releaseEvidence("aaaa"), nil, nil, when); err != nil {
		t.Fatalf("release: %v", err)
	}
	saved, err := store.Update(item.ID, requestID+"-release", item.Version, json.RawMessage(`{"release":true}`), func(dst *FactoryItem) error {
		applied.ID, applied.Version, applied.Draft = dst.ID, dst.Version, dst.Draft
		*dst = applied
		return nil
	}, when)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// unnamedReleaseEffects answers the branch read a release_hold makes: the
// branch is still at the head the hold recorded.
type unnamedReleaseEffects struct {
	*loopEffects
	head string
}

func (f *unnamedReleaseEffects) holdReleaseRead(_ context.Context, _ FactoryItem) (*factoryHoldReleaseEvidence, error) {
	return &factoryHoldReleaseEvidence{RemoteHead: f.head}, nil
}

func TestUnnamedHoldIsReleasedEndToEnd(t *testing.T) {
	ctx := context.Background()
	store := actionStore(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := statusItem(t, store, "hold-unnamed-e2e", func(dst *FactoryItem) error {
		fixture := releaseTestItemNoT(t, "aaaa", now)
		fixture.ID = dst.ID
		fixture.Version = dst.Version
		fixture.Draft = dst.Draft
		fixture.Hold = nil
		*dst = fixture
		return nil
	})
	effects := &unnamedReleaseEffects{loopEffects: &loopEffects{store: store}, head: "aaaa"}
	controller := NewFactoryController(store, effects, func() time.Time { return now })
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorUnidentified}}
	held, err := controller.command(ctx, item.ID, FactoryCommand{
		RequestID: "hold-unnamed-e2e-cmd", Kind: "hold", ExpectedVersion: item.Version, Reason: "fixing the UI by hand",
	}, p)
	if err != nil {
		t.Fatalf("hold: %v", err)
	}
	if held.Hold == nil || held.Hold.Owner.Kind != contract.ActorUnidentified {
		t.Fatalf("hold = %+v, want an unidentified owner", held.Hold)
	}
	api := &factoryAPI{store: store}
	status, ok := api.Statuses(ctx).Statuses[item.ID]
	if !ok {
		t.Fatal("the status route serves no status for the held item")
	}
	listed := false
	for _, kind := range status.OwnerActions {
		if kind == "release_hold" {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("owner actions = %v, want release_hold listed", status.OwnerActions)
	}
	released, err := controller.command(ctx, item.ID, FactoryCommand{
		RequestID: "release-unnamed-e2e", Kind: "release_hold", ExpectedVersion: held.Version, Reason: "done",
		Hold: &contract.FactoryHoldCommand{HoldID: held.Hold.ID, Mode: contract.FactoryReleaseContinue},
	}, p)
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if released.Hold != nil {
		t.Fatalf("release kept the hold: %+v", released.Hold)
	}
	if released.State != "checking" {
		t.Fatalf("state = %q, want the item to go on from checking", released.State)
	}
	var message string
	for _, ev := range released.History {
		if ev.Kind == "hold_released" {
			message = ev.Message
		}
	}
	if !strings.HasPrefix(message, "released the hold held by ") {
		t.Fatalf("hold_released = %q, want the owner's own wording", message)
	}
}

func TestUnnamedReleaseIsNotSomeoneElse(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	now := rig.f.now()
	asked := now.Add(-25 * time.Hour)
	unnamed := contract.Actor{Kind: contract.ActorUnidentified}
	p := &factoryPrincipal{Actor: unnamed}
	releaseHeldItemForTest(t, store, "hold-unnamed", now, unnamed, &asked, p, now)
	read := rig.s.occurrences.localRead(now)
	for _, ask := range factoryAsks(read) {
		if strings.Contains(ask.Ask, "released the hold held by ") {
			t.Fatalf("an unnamed release raised a someone-else ask: %+v", ask)
		}
	}
}

func TestNamedReleaseByAnotherStillTells(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	now := rig.f.now()
	asked := now.Add(-25 * time.Hour)
	alice := contract.Actor{Kind: contract.ActorPerson, Name: "alice"}
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	releaseHeldItemForTest(t, store, "hold-named", now, alice, &asked, bob, now)
	read := rig.s.occurrences.localRead(now)
	found := false
	for _, ask := range factoryAsks(read) {
		if strings.Contains(ask.Ask, "bob released the hold held by alice") {
			found = true
		}
	}
	if !found {
		t.Fatalf("a named stranger's release raised no ask: %+v", factoryAsks(read))
	}
}

func TestTwoReleasesAreTwoOccurrences(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	now := rig.f.now()
	asked := now.Add(-25 * time.Hour)
	alice := contract.Actor{Kind: contract.ActorPerson, Name: "alice"}
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	item := releaseHeldItemForTest(t, store, "hold-two-releases", now, alice, &asked, bob, now)
	first := releaseAskID(t, rig, item.ID, now)
	later := now.Add(time.Minute)
	if _, err := store.Update(item.ID, "second-release", item.Version, json.RawMessage(`{"second":true}`), func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{At: later, Kind: "hold_released", Message: "bob released the hold held by alice: done"})
		return nil
	}, later); err != nil {
		t.Fatal(err)
	}
	second := releaseAskID(t, rig, item.ID, later)
	if first == second {
		t.Fatalf("two releases a minute apart share the id %q", first)
	}
}

func releaseAskID(t *testing.T, rig *occurrenceRig, thread string, now time.Time) string {
	t.Helper()
	read := rig.s.occurrences.localRead(now)
	for _, ask := range factoryAsks(read) {
		if ask.Thread == thread && strings.Contains(ask.Ref.ID, ":hold_released:") {
			return ask.Ref.ID
		}
	}
	t.Fatalf("no release ask for %s at %v: %+v", thread, now, factoryAsks(read))
	return ""
}

func TestTakeOverKeepsItsIDAfterRelease(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	now := rig.f.now()
	item := statusItem(t, store, "hold-takeover-id", func(dst *FactoryItem) error {
		fixture := releaseTestItemNoT(t, "aaaa", now)
		fixture.ID = dst.ID
		fixture.Version = dst.Version
		fixture.Draft = dst.Draft
		fixture.Title = "Finishing the UI by hand"
		fixture.Hold.Since = now
		*dst = fixture
		return nil
	})
	applied := item
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	takeOver := FactoryCommand{Kind: "take_over", Reason: "taking the UI over", Hold: &FactoryHoldCommand{HoldID: item.Hold.ID}}
	if err := factoryApplyCommandFrom(&applied, takeOver, bob, true, nil, nil, nil, now); err != nil {
		t.Fatalf("take over: %v", err)
	}
	stored, err := store.Update(item.ID, "take-over", item.Version, json.RawMessage(`{"taken":true}`), func(dst *FactoryItem) error {
		applied.ID, applied.Version, applied.Draft = dst.ID, dst.Version, dst.Draft
		*dst = applied
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	takeOverID := func(readAt time.Time) string {
		read := rig.s.occurrences.localRead(readAt)
		for _, ask := range factoryAsks(read) {
			if ask.Thread == item.ID && strings.Contains(ask.Ref.ID, ":hold_taken_over:") {
				return ask.Ref.ID
			}
		}
		t.Fatalf("no take-over ask at %v: %+v", readAt, factoryAsks(read))
		return ""
	}
	before := takeOverID(now)
	released := stored
	if err := factoryApplyCommandFrom(&released, releaseCommand(contract.FactoryReleaseContinue), bob, true, releaseEvidence("aaaa"), nil, nil, now.Add(time.Minute)); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := store.Update(stored.ID, "released-after-takeover", stored.Version, json.RawMessage(`{"released":true}`), func(dst *FactoryItem) error {
		released.ID, released.Version, released.Draft = dst.ID, dst.Version, dst.Draft
		*dst = released
		return nil
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	after := takeOverID(now.Add(time.Minute))
	if before != after {
		t.Fatalf("take-over ask id changed after release: %q -> %q", before, after)
	}
}

func TestExtendClearsQuestion(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	asked := now
	item := FactoryItem{ID: "i", Title: "Extended hold", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
		Reason: "fixing the UI", Since: asked, AskedAt: &asked,
	}}
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	until := now.Add(time.Hour)
	cmd := FactoryCommand{Kind: "extend_hold", Reason: "still working", Hold: &FactoryHoldCommand{HoldID: "hold-1", Until: &until}}
	if err := factoryApplyCommandFrom(&item, cmd, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("extend: %v", err)
	}
	if item.Hold == nil || item.Hold.AskedAt != nil {
		t.Fatalf("extend did not clear the question: %+v", item.Hold)
	}
	if item.Hold.Until == nil || !item.Hold.Until.Equal(until) {
		t.Fatalf("until = %v, want %v", item.Hold.Until, until)
	}
	if !factoryHistoryHas(item, "hold_extended") {
		t.Fatalf("history = %+v, want hold_extended", item.History)
	}
}

func TestHoldAnswersHandover(t *testing.T) {
	item, _ := releaseTestItem(t, "aaaa")
	h := factoryHoldHandover(item)
	if h == nil {
		t.Fatal("a held item answered no handover")
	}
	if !h.Ready || h.Wait != "" {
		t.Fatalf("handover = %+v, want it ready with no wait", h)
	}
	if h.Branch != item.Branch || h.Head != "aaaa" || h.Base != "base" {
		t.Fatalf("handover = %+v, want the branch, its head and base", h)
	}
	if h.PRNumber != 7 || h.PRURL != "" {
		t.Fatalf("handover pull request = %d %q, want #7", h.PRNumber, h.PRURL)
	}
	if want := "git fetch origin " + item.Branch + " && git checkout -B " + item.Branch + " origin/" + item.Branch; h.Checkout != want {
		t.Fatalf("checkout = %q, want %q", h.Checkout, want)
	}
	if factoryHoldHandover(FactoryItem{ID: "i"}) != nil {
		t.Fatal("an unheld item answered a handover")
	}
}

func TestHandoverNotReadyWhileTaking(t *testing.T) {
	item, _ := releaseTestItem(t, "aaaa")
	item.Hold.State = contract.FactoryHoldTaking
	h := factoryHoldHandover(item)
	if h == nil {
		t.Fatal("a taking hold answered no handover")
	}
	if h.Ready {
		t.Fatalf("handover = %+v, want not ready while the step runs", h)
	}
	if h.Wait != "Wait for the running step to end before you push" {
		t.Fatalf("wait = %q, want the running-step wait", h.Wait)
	}
}

func TestReleaseContinuePromptNamesCommits(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	ev := releaseEvidence("bbbb", "fix the UI by hand", "tidy the tests")
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	effect := FactoryEffect{ID: "implement-2", Kind: "implement", Status: "prepared", Round: 1, WorkerRole: "implementer"}
	prompt, err := buildFactoryPrompt(item, effect, nil, nil, false, "")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for _, want := range []string{"alice", "finishing the UI by hand", "fix the UI by hand", "tidy the tests"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt does not name %q:\n%s", want, prompt)
		}
	}
}

func TestReleaseGoneBranchAsksConflict(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	ev := &factoryCompletionEvidence{HoldRelease: &factoryHoldReleaseEvidence{
		PR:         &FactoryPR{Number: 7, NodeID: "node-7", HeadRef: "marshal/factory/item-1", BaseRef: "main", HeadSHA: "aaaa", BaseSHA: "base", State: "closed"},
		RemoteHead: "", Gone: true,
	}}
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	if item.Hold != nil {
		t.Fatalf("a gone branch kept the hold: %+v", item.Hold)
	}
	if item.Decision == nil || item.Decision.Kind != "conflict" {
		t.Fatalf("decision = %+v, want a conflict question for a deleted branch", item.Decision)
	}
	if !strings.Contains(item.Decision.Reason, "The branch was rewritten while alice held it") {
		t.Fatalf("decision reason = %q, want the owner and the old head named", item.Decision.Reason)
	}
	if factoryHistoryHas(item, "hold_head_adopted") {
		t.Fatalf("a gone branch was adopted: %+v", item.History)
	}
}

func TestReleaseFinishedRefusedWithoutRounds(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	item.Rounds = nil
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseFinished), alice, true, releaseEvidence("aaaa"), nil, nil, now)
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "no published round") {
		t.Fatalf("finished release without rounds = %v, want the refusal", err)
	}
	if item.Hold == nil {
		t.Fatalf("a refused finished release removed the hold")
	}
	if item.State != "checking" {
		t.Fatalf("state = %q, want the item left as it was", item.State)
	}
}

func TestContinuePromptSurvivesInterveningEvent(t *testing.T) {
	item, now := releaseTestItem(t, "aaaa")
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	ev := releaseEvidence("bbbb", "fix the UI by hand")
	if err := factoryApplyCommandFrom(&item, releaseCommand(contract.FactoryReleaseContinue), alice, true, ev, nil, nil, now); err != nil {
		t.Fatalf("release: %v", err)
	}
	item.History = append(item.History, FactoryEvent{At: now.Add(time.Minute), Kind: "effect_completed", Message: "the reviewer finished"})
	effect := FactoryEffect{ID: "implement-3", Kind: "implement", Status: "prepared", Round: 1, WorkerRole: "implementer"}
	prompt, err := buildFactoryPrompt(item, effect, nil, nil, false, "")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if !strings.Contains(prompt, "fix the UI by hand") {
		t.Fatalf("prompt lost the held commits after an intervening event:\n%s", prompt)
	}
}

func TestUnnamedHoldAsksAfterThreeDays(t *testing.T) {
	since := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i", Title: "Quiet hold", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner:  contract.Actor{Kind: contract.ActorUnidentified},
		Reason: "fixing it by hand", Since: since,
	}}
	if factoryHoldOverdue(item, since.Add(72*time.Hour-time.Second)) {
		t.Fatal("an unnamed hold asked before three days passed")
	}
	if !factoryHoldOverdue(item, since.Add(72*time.Hour)) {
		t.Fatal("an unnamed hold never asked after three days")
	}
	// The daemon's socket owner is a person too (design D15).
	item.Hold.Owner = contract.Actor{Kind: contract.ActorOwner}
	if factoryHoldOverdue(item, since.Add(72*time.Hour-time.Second)) {
		t.Fatal("an owner-actor hold asked before three days passed")
	}
	if !factoryHoldOverdue(item, since.Add(72*time.Hour)) {
		t.Fatal("an owner-actor hold never asked after three days")
	}
}
