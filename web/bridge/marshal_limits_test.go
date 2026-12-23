package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are MA-2 task 3: what Marshal may do to the factory alone, what
// still owes a person's direction, and the bridge recording what it applied.

// withEffects gives the fixture a controller with a real effects adapter, so an
// item can be reconciled: reconcile observes the item's runtime, which the
// default fixture's controller (built with none) cannot.
func (fx *marshalWatchFixture) withEffects(t *testing.T) {
	t.Helper()
	controller := NewFactoryController(fx.store, NewFactoryEffects(fx.fleet), time.Now)
	fx.api = NewFactoryAPI(fx.store, controller, fx.fleet)
	fx.srv.factory = fx.api
}

// stopped creates one more item of this project, stopped on a worker-failed
// decision with its worker parked: the state the factory retries, reconciles
// and stops from.
func (fx *marshalWatchFixture) stopped(t *testing.T, requestID string) FactoryItem {
	t.Helper()
	req := factoryReqNamed(requestID, "Restack the CLI "+requestID)
	req.Config.RepoID = "repo-1"
	req.Config.ProjectRoot = fx.root
	item, err := fx.store.Create(req, time.Now().UTC())
	if err != nil {
		t.Fatalf("create %s: %v", requestID, err)
	}
	saved, err := fx.store.Update(item.ID, item.ID+"-seed", item.Version, []byte(`{"seed":true}`), stoppedReadItem(t), time.Now().UTC())
	if err != nil {
		t.Fatalf("seed %s: %v", item.ID, err)
	}
	return saved
}

// bindings returns the enrolled primary conversation's binding.
func (fx *marshalWatchFixture) binding(t *testing.T) MarshalSessionBinding {
	t.Helper()
	principal, ok := fx.principal(fx.token)
	if !ok || !principal.Builtin {
		t.Fatalf("the primary credential did not authenticate as built-in: %+v", principal)
	}
	return principal.Binding
}

// seedRetries records n retries of one item at the given time in the watch
// store, which is where the limits count them.
func (fx *marshalWatchFixture) seedRetries(t *testing.T, itemID string, at time.Time, n int) {
	t.Helper()
	store, err := fx.srv.marshalWatchAvailable()
	if err != nil {
		t.Fatalf("watch store: %v", err)
	}
	for i := 0; i < n; i++ {
		if err := store.RecordAction(contract.MarshalAction{
			ID:     "seed/" + itemID + "/" + string(rune('a'+i)),
			At:     at,
			Kind:   "retry",
			ItemID: itemID,
			Title:  "Restack the CLI",
			Reason: "seeded by a test",
		}); err != nil {
			t.Fatalf("seed retry %d: %v", i, err)
		}
	}
}

// TestMarshalReconcilesAlone pins that checking an item again is the one thing
// Marshal does with no person behind it: admitted with no receipt, journalled
// under the limits' own origin, and recorded as an action where it happened.
func TestMarshalReconcilesAlone(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	fx.withEffects(t)
	item := fx.stopped(t, "reconcile-1")

	args := actArgs(fx.projectID, "reconcile-alone", "reconcile", actItem(item.ID, item.Version, nil))
	args["reason"] = "the worker is parked and the item has not moved"
	out, value := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args)
	if out.IsError {
		t.Fatalf("Marshal could not reconcile an item on its own: %v", value)
	}
	// No receipt was minted, because none was owed.
	if n := fx.srv.factoryAuth.pendingUserDirections(); n != 0 {
		t.Fatalf("a reconcile the limits admit minted %d receipts, want none", n)
	}
	// The admission itself carries what the plan names: the bridge's standing
	// authority, under the limits' own origin, and no receipt asked for.
	binding := fx.binding(t)
	admitted := false
	if _, err := fx.srv.factoryAuth.WithAuthorizedMarshalLimitsList(binding, factoryCapabilityOperate, func(p factoryPrincipal) ([]FactoryItem, error) {
		admitted = p.Authority == factoryAuthorityStanding && p.AuthorityOrigin == factoryAuthorityOriginMarshalLimits
		return nil, nil
	}); err != nil {
		t.Fatalf("the limits admission was refused: %v", err)
	}
	if !admitted {
		t.Errorf("the limits admission did not journalled the bridge's standing authority under %q", factoryAuthorityOriginMarshalLimits)
	}
	// The action is the bridge's record of it, not the model's word.
	watch := fx.watch(t)
	if len(watch.Actions) != 1 {
		t.Fatalf("the watch holds %d actions after one reconcile, want one: %+v", len(watch.Actions), watch.Actions)
	}
	action := watch.Actions[0]
	if action.Kind != "reconcile" || action.ItemID != item.ID || action.Title == "" {
		t.Errorf("the recorded action = %+v, want a reconcile of %s", action, item.ID)
	}
	if action.Reason != "the worker is parked and the item has not moved" {
		t.Errorf("the recorded action's reason = %q, want the one the call gave", action.Reason)
	}
}

// TestMarshalRetriesTwiceThenAsks pins the daily allowance: two retries of one
// item a day Marshal makes alone, and the third is a question for the person —
// refused by the bridge with the receipt a confirmation presents, whatever the
// prompt says.
func TestMarshalRetriesTwiceThenAsks(t *testing.T) {
	now := time.Now().UTC()

	// One retry behind it: Marshal retries again, alone.
	once := newMarshalWatchFixture(t)
	first := once.stopped(t, "retry-once")
	once.seedRetries(t, first.ID, now.Add(-time.Hour), 1)
	args := actArgs(once.projectID, "retry-once", "retry", actItem(first.ID, first.Version, nil))
	if out, value := runFactoryTool(t, once.s, once.token, factoryToolAct, args); out.IsError {
		t.Fatalf("a first retry of the day owed a confirmation: %v", value)
	}

	// Two behind it: the third asks.
	twice := newMarshalWatchFixture(t)
	second := twice.stopped(t, "retry-twice")
	twice.seedRetries(t, second.ID, now.Add(-time.Hour), marshalRetryLimit)
	args = actArgs(twice.projectID, "retry-twice", "retry", actItem(second.ID, second.Version, nil))
	reply, failure := runFactoryTool(t, twice.s, twice.token, factoryToolAct, args)
	receipt := challenge(t, reply, failure)
	if saved, err := twice.store.Get(second.ID); err != nil || saved.Decision == nil {
		t.Fatalf("a third retry of the day ran without the person: %+v (%v)", saved, err)
	}
	// The challenge is the person's turn: presenting its receipt runs the retry.
	if out, value := twice.callWithReceipt(t, factoryToolAct, args, receipt); out.IsError {
		t.Fatalf("the confirmed third retry failed: %v", value)
	}

	// Two retries, but a day old: the allowance renewed.
	aged := newMarshalWatchFixture(t)
	third := aged.stopped(t, "retry-aged")
	aged.seedRetries(t, third.ID, now.Add(-25*time.Hour), marshalRetryLimit)
	args = actArgs(aged.projectID, "retry-aged", "retry", actItem(third.ID, third.Version, nil))
	if out, value := runFactoryTool(t, aged.s, aged.token, factoryToolAct, args); out.IsError {
		t.Fatalf("a retry after the window renewed owed a confirmation: %v", value)
	}
}

// callWithReceipt calls one tool presenting a receipt the way the trusted
// transport does: in the header, beside the arguments and never inside them.
func (fx *marshalWatchFixture) callWithReceipt(t *testing.T, tool string, args any, receipt string) (factoryToolReply, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":` +
		strconv.Quote(tool) + `,"arguments":` + string(raw) + `}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+fx.token)
	if receipt != "" {
		req.Header.Set(MarshalUserDirectionHeader, receipt)
	}
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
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
	return reply, value
}

// TestMarshalRetryWithRoundsAsks pins that a retry which grants more work is
// outside the limits: it is a decision about how much to spend, so it takes the
// ordinary path and gets a challenge.
func TestMarshalRetryWithRoundsAsks(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	item := fx.stopped(t, "retry-rounds")
	args := actArgs(fx.projectID, "retry-rounds", "retry", actItem(item.ID, item.Version, map[string]any{"rounds": 1}))
	reply, failure := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args)
	challenge(t, reply, failure)
	if saved, err := fx.store.Get(item.ID); err != nil || saved.Decision == nil {
		t.Fatalf("a retry granting extra rounds ran without the person: %+v (%v)", saved, err)
	}
	// The rule itself, with nothing between it and the caller.
	cmd := FactoryCommand{Kind: "retry", AdditionalRounds: 1}
	if marshalMayActAlone(item, cmd, "", nil, time.Now().UTC()) {
		t.Error("marshalMayActAlone admitted a retry granting extra rounds")
	}
	cmd = FactoryCommand{Kind: "retry", AdditionalMerges: 1}
	if marshalMayActAlone(item, cmd, "", nil, time.Now().UTC()) {
		t.Error("marshalMayActAlone admitted a retry granting extra merges")
	}
	cmd = FactoryCommand{Kind: "retry", ReviewerRouting: []byte(`{"model":"x"}`)}
	if marshalMayActAlone(item, cmd, "", nil, time.Now().UTC()) {
		t.Error("marshalMayActAlone admitted a retry that moves the route")
	}
}

// TestMarshalStopNeedsDirection pins that stopping an item is the person's, not
// Marshal's: the call is challenged and the item is left exactly as it was.
func TestMarshalStopNeedsDirection(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	item := fx.stopped(t, "stop-1")
	args := actArgs(fx.projectID, "stop-alone", "stop", actItem(item.ID, item.Version, nil))
	reply, failure := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args)
	challenge(t, reply, failure)
	if saved, err := fx.store.Get(item.ID); err != nil || saved.State != "needs_input" || saved.Decision == nil {
		t.Fatalf("a stop ran without the person: state %q decision %+v (%v)", saved.State, saved.Decision, err)
	}
	// And nothing was recorded, because nothing was applied.
	if watch := fx.watch(t); len(watch.Actions) != 0 {
		t.Fatalf("a refused stop was recorded as an action: %+v", watch.Actions)
	}
}

// TestMarshalNeverMerges pins that a merge is only ever the person's: the
// primary conversation's base access names no merge authority at all, whatever a
// project grants.
func TestMarshalNeverMerges(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	binding := fx.binding(t)
	status, err := fx.s.factoryAuth.marshalStatus(binding)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if marshalAccessAllows(status.Access, factoryCapabilityMerge) {
		t.Fatal("the primary conversation's base access allows a merge")
	}
	if status.Access.Merge != nil && *status.Access.Merge {
		t.Fatal("the primary conversation carries a merge bit at all")
	}
	// The capability it does carry: read, draft, operate and approve, the last
	// two under a person's direction.
	for _, capability := range []string{factoryCapabilityRead, factoryCapabilityCreateDraft, factoryCapabilityOperate, factoryCapabilityApproveAndQueue} {
		if !marshalAccessAllows(status.Access, capability) {
			t.Errorf("the primary conversation lacks %s: %+v", capability, status.Access)
		}
	}
	if status.Access.OperateAuthority == nil || *status.Access.OperateAuthority != factoryAuthorityUserDirected {
		t.Errorf("operate authority = %v, want user_directed", status.Access.OperateAuthority)
	}
	if status.Access.ApprovalAuthority == nil || *status.Access.ApprovalAuthority != factoryAuthorityUserDirected {
		t.Errorf("approval authority = %v, want user_directed", status.Access.ApprovalAuthority)
	}
	// Calling factory_merge is refused before the journal is reached.
	item := fx.stopped(t, "merge-1")
	reply, value := runFactoryTool(t, fx.s, fx.token, factoryToolMerge, map[string]any{
		"projectId": fx.projectID, "itemId": item.ID, "expectedVersion": item.Version,
		"requestId": "merge-alone", "strategy": "squash",
		"pullRequests": []map[string]any{{
			"repoId": "repo", "number": 12, "nodeId": "node-12", "headSha": "head", "baseRef": "main",
		}},
	})
	if !reply.IsError {
		t.Fatalf("Marshal merged a pull request on its own: %v", value)
	}
	if code, _ := value["code"].(string); code == factoryCodeUserDirectionRequired {
		t.Fatalf("a merge was offered a receipt, want it refused outright: %v", value)
	}
}

// TestProjectDenialBeatsMarshalDefault pins that the wider base is a base: a
// project that denies Marshal keeps denying it, and the wider base cannot be
// read as overriding the project's own layer.
func TestProjectDenialBeatsMarshalDefault(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	binding := fx.binding(t)
	// The denial is written against the item's own project — the project the
	// call below acts in — and the binding is resolved in it, so neither half of
	// the check depends on which scoped project a coordinator binding happens to
	// name first.
	denied := fx.projectID
	resolved, ok := fx.srv.marshalBindingIn(binding, denied)
	if !ok {
		t.Fatalf("the primary conversation does not reach the item's project %s", denied)
	}
	version := func() string {
		if state, ok := fx.fleet.ws.marshalAccessDefault(denied); ok {
			return state.Version
		}
		return marshalAccessState(denied, "", "", MarshalFactoryAccess{}).Version
	}
	wrote, _, err := fx.srv.factoryAuth.putMarshalAccessDefault(denied, MarshalFactoryAccess{Operate: boolPtr(false)}, version())
	if err != nil || !wrote {
		t.Fatalf("deny operate on the project: wrote %v, err %v", wrote, err)
	}
	status, err := fx.s.factoryAuth.marshalStatus(resolved)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if marshalAccessAllows(status.Access, factoryCapabilityOperate) {
		t.Fatalf("a project's explicit denial of operate did not win: %+v", status.Access)
	}
	if !marshalAccessAllows(status.Access, factoryCapabilityRead) {
		t.Errorf("a project that denied operate also lost read: %+v", status.Access)
	}
	item := fx.stopped(t, "denied-1")
	args := actArgs(denied, "denied-act", "reconcile", actItem(item.ID, item.Version, nil))
	reply, value := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args)
	if !reply.IsError {
		t.Fatalf("a project that denies operate let the reconcile run: %v", value)
	}
	if code, _ := value["code"].(string); code != factoryCodeDenied {
		t.Fatalf("the refusal code = %q, want %q (%v)", code, factoryCodeDenied, value)
	}
}

// TestOrdinarySessionLimitsUnchanged pins that every other built-in session
// keeps today's read-only default: the wider base belongs to the host's one
// Marshal conversation and to no other binding.
func TestOrdinarySessionLimitsUnchanged(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	ordinary := MarshalSessionBinding{
		InstanceID: "instance-1",
		ProjectID:  fx.projectID,
		SessionID:  "s-ordinary",
		Generation: "gen-1",
	}
	status, err := fx.s.factoryAuth.marshalStatus(ordinary)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !marshalAccessAllows(status.Access, factoryCapabilityRead) || !marshalAccessAllows(status.Access, factoryCapabilityCreateDraft) {
		t.Errorf("an ordinary session lost read or createDraft: %+v", status.Access)
	}
	for _, capability := range []string{factoryCapabilityOperate, factoryCapabilityApproveAndQueue, factoryCapabilityMerge, factoryCapabilityEditDraft} {
		if marshalAccessAllows(status.Access, capability) {
			t.Errorf("an ordinary session gained %s: %+v", capability, status.Access)
		}
	}

	// A binding naming a coordinator task that is not primary keeps the same
	// default: only the primary conversation has the wider base.
	other := fx.task("req-not-primary", fx.projectID)
	notPrimary := ordinary
	notPrimary.CoordinatorTaskID = other.ID
	status, err = fx.s.factoryAuth.marshalStatus(notPrimary)
	if err != nil {
		t.Fatalf("status of a non-primary task: %v", err)
	}
	for _, capability := range []string{factoryCapabilityOperate, factoryCapabilityApproveAndQueue, factoryCapabilityMerge} {
		if marshalAccessAllows(status.Access, capability) {
			t.Errorf("a task that is not primary gained %s: %+v", capability, status.Access)
		}
	}
}

// TestActionRecordedOnce pins D11: the bridge writes the action where the
// journal accepted it, once per request id — a replay of the same call records
// nothing a second time — and a draft Marshal made for itself is one too.
func TestActionRecordedOnce(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	item := fx.stopped(t, "record-1")
	args := actArgs(fx.projectID, "record-once", "retry", actItem(item.ID, item.Version, nil))
	if out, value := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args); out.IsError {
		t.Fatalf("Marshal could not retry on its own: %v", value)
	}
	// The same call again is answered by the journal as the operation it
	// already was, and it records nothing more.
	if out, value := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args); out.IsError {
		t.Fatalf("the replayed retry failed: %v", value)
	}
	watch := fx.watch(t)
	retries := 0
	for _, action := range watch.Actions {
		if action.Kind == "retry" && action.ItemID == item.ID {
			retries++
		}
	}
	if retries != 1 {
		t.Fatalf("one retry and its replay recorded %d actions, want one: %+v", retries, watch.Actions)
	}

	// A draft the primary conversation creates is recorded once too, however
	// often the create is replayed.
	createArgs := map[string]any{
		"projectId": fx.projectID, "requestId": "marshal-draft-1",
		"title": "Marshal's own fix", "plan": "fix it", "spec": "the spec",
		"config": map[string]any{
			"repoId": "repo-1", "targetBranch": "main", "native": true,
			"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
			"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
			"noRequiredCiAcknowledged": true,
		},
	}
	for attempt := 0; attempt < 2; attempt++ {
		if out, value := runFactoryTool(t, fx.s, fx.token, factoryToolCreateDraft, createArgs); out.IsError {
			t.Fatalf("create draft attempt %d: %v", attempt, value)
		}
	}
	watch = fx.watch(t)
	drafts := 0
	for _, action := range watch.Actions {
		if action.Kind == "create_draft" && action.Title == "Marshal's own fix" {
			drafts++
		}
	}
	if drafts != 1 {
		t.Fatalf("one draft and its replay recorded %d actions, want one: %+v", drafts, watch.Actions)
	}
}

// TestMarshalAloneRetryRecordsItsOwnReason pins that a retry the limits
// admitted with no person behind it and no reason of the caller's own is not
// recorded under *Did on its own* as one "the person directed": the journal
// needs a reason, but the record the person reads must say what the limits
// admitted.
func TestMarshalAloneRetryRecordsItsOwnReason(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	item := fx.stopped(t, "retry-reason")
	args := actArgs(fx.projectID, "retry-reason", "retry", actItem(item.ID, item.Version, nil))
	if out, value := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args); out.IsError {
		t.Fatalf("a first retry of the day was refused: %v", value)
	}
	watch := fx.watch(t)
	if len(watch.Actions) != 1 {
		t.Fatalf("the watch holds %d actions after one retry, want one: %+v", len(watch.Actions), watch.Actions)
	}
	reason := watch.Actions[0].Reason
	if reason == "" || strings.Contains(reason, "the person directed") {
		t.Fatalf("an unattended retry recorded %q, want the limits' own words", reason)
	}
	if reason != marshalAloneReason("retry") {
		t.Fatalf("an unattended retry recorded %q, want %q", reason, marshalAloneReason("retry"))
	}
}

// TestMarshalAloneReconcileRecordsItsOwnReason pins the other arm of the same
// rule: a reconcile's command carries no reason of its own (the journal does
// not demand one), so an unattended reconcile with no reason of the caller's
// own is recorded with the limits' words rather than a blank card.
func TestMarshalAloneReconcileRecordsItsOwnReason(t *testing.T) {
	fx := newMarshalWatchFixture(t)
	fx.withEffects(t)
	item := fx.stopped(t, "reconcile-reason")
	args := actArgs(fx.projectID, "reconcile-no-reason", "reconcile", actItem(item.ID, item.Version, nil))
	if out, value := runFactoryTool(t, fx.s, fx.token, factoryToolAct, args); out.IsError {
		t.Fatalf("a reconcile of the day was refused: %v", value)
	}
	watch := fx.watch(t)
	if len(watch.Actions) != 1 {
		t.Fatalf("the watch holds %d actions after one reconcile, want one: %+v", len(watch.Actions), watch.Actions)
	}
	if got, want := watch.Actions[0].Reason, marshalAloneReason("reconcile"); got != want {
		t.Fatalf("an unattended reconcile recorded %q, want %q", got, want)
	}
}

// TestMarshalJournalIdentityNamesLimitsOrigin pins that the origin the limits
// admission stamps is durable in the journal: the replay identity the store
// keeps for a command distinguishes a retry the bridge's limits admitted from
// one a project configured in advance, even though both carry standing
// authority.
func TestMarshalJournalIdentityNamesLimitsOrigin(t *testing.T) {
	cmd := FactoryCommand{Kind: "retry", RequestID: "retry-journal-1", ExpectedVersion: 2, Reason: "retried within the one-day allowance"}
	configured := &factoryPrincipal{
		InstanceID: "4242:1700000000000", ProjectID: "project-1", SessionID: "s-1",
		Action: factoryCapabilityOperate, Authority: factoryAuthorityStanding,
		AuthorityOrigin: factoryAuthorityOriginStanding,
	}
	alone := *configured
	alone.AuthorityOrigin = factoryAuthorityOriginMarshalLimits
	plain, err := factoryCommandJournal(cmd, configured)
	if err != nil {
		t.Fatal(err)
	}
	limited, err := factoryCommandJournal(cmd, &alone)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) == string(limited) {
		t.Fatalf("the journal identity does not name the origin: %s", limited)
	}
	if !strings.Contains(string(limited), factoryAuthorityOriginMarshalLimits) {
		t.Fatalf("the limits admission journalled without its origin: %s", limited)
	}
}
