package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestForgeCheckKinds(t *testing.T) {
	if got := factoryForgeCheckKinds("forgejo"); len(got) != 1 || got[0] != "commit_status" {
		t.Fatalf("forgejo kinds = %v, want [commit_status]", got)
	}
	if got := factoryForgeCheckKinds("gitea"); len(got) != 1 || got[0] != "commit_status" {
		t.Fatalf("gitea kinds = %v, want [commit_status]", got)
	}
	if got := factoryForgeCheckKinds("github"); got != nil {
		t.Fatalf("github kinds = %v, want nil (every kind)", got)
	}
	if got := factoryForgeCheckKinds("unknown-forge"); got != nil {
		t.Fatalf("unknown forge kinds = %v, want nil (every kind)", got)
	}
}

func TestUnreportableChecksAndRequiredChecks(t *testing.T) {
	checkRun := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	status := FactoryCheckKey{Kind: "commit_status", Name: "gate"}
	if got := factoryUnreportableChecks([]FactoryCheckKey{checkRun, status}, nil); len(got) != 0 {
		t.Fatalf("nil kinds reported %v as unreportable", got)
	}
	bad := factoryUnreportableChecks([]FactoryCheckKey{checkRun, status}, []string{"commit_status"})
	if len(bad) != 1 || bad[0] != checkRun {
		t.Fatalf("unreportable = %v, want only the check run", bad)
	}

	item := FactoryItem{Approvals: []FactoryApproval{{Config: FactoryConfig{ExpectedChecks: []FactoryCheckKey{checkRun, status}}}}}
	if expected, ack := factoryRequiredChecks(item); len(expected) != 2 || ack {
		t.Fatalf("required = %v acknowledged=%v, want both checks not acknowledged", expected, ack)
	}
	item.ChecksWaived = []FactoryCheckKey{checkRun}
	if expected, ack := factoryRequiredChecks(item); len(expected) != 1 || expected[0] != status || ack {
		t.Fatalf("partly waived required = %v acknowledged=%v, want only the status", expected, ack)
	}
	item.ChecksWaived = []FactoryCheckKey{checkRun, status}
	if expected, ack := factoryRequiredChecks(item); len(expected) != 0 || !ack {
		t.Fatalf("fully waived required = %v acknowledged=%v, want none acknowledged", expected, ack)
	}
}

func TestApprovalRefusesAChecksKindTheForgeLacks(t *testing.T) {
	// A Forgejo repository refuses a check run at approval.
	f := newMCPFactoryToolFixture(t, fullGrant())
	repo, ok := f.fleet.ws.Repo("repo-1")
	if !ok {
		t.Fatal("the fixture's repository is missing")
	}
	repo.Forge = "forgejo"
	repo.APIBase = "http://127.0.0.1:1/api/v1"
	if err := f.fleet.ws.PutRepo(repo); err != nil {
		t.Fatal(err)
	}
	req := f.handoff("unreportable-draft")
	req.Config.NoRequiredCIAcknowledged = false
	req.Config.ExpectedChecks = []FactoryCheckKey{{Kind: "check_run", Name: "build", AppID: 7}}
	draft := f.created(t, req)

	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+draft.ID+"/commands",
		FactoryCommand{RequestID: "unreportable/approve", Kind: "approve", ExpectedVersion: draft.Version}, f.headers())
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("the HTTP approval: status %d, body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"check_run build", "commit_status", "noRequiredCIAcknowledged", "config.expectedChecks"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the refusal %s does not name %q", body, want)
		}
	}
	stored, err := f.store.Get(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "draft" || len(stored.Approvals) != 0 {
		t.Fatalf("a refused approval changed the item: %s with %d approvals", stored.State, len(stored.Approvals))
	}

	// The same draft on GitHub is approved.
	g := newMCPFactoryToolFixture(t, fullGrant())
	greq := g.handoff("github-draft")
	greq.Config.NoRequiredCIAcknowledged = false
	greq.Config.ExpectedChecks = []FactoryCheckKey{{Kind: "check_run", Name: "build", AppID: 7}}
	gdraft := g.created(t, greq)
	grec := doReq(t, g.srv, http.MethodPost, "/api/factory/items/"+gdraft.ID+"/commands",
		FactoryCommand{RequestID: "github/approve", Kind: "approve", ExpectedVersion: gdraft.Version}, g.headers())
	if grec.Code != http.StatusOK {
		t.Fatalf("the GitHub approval: status %d, body %s", grec.Code, grec.Body.String())
	}
}

func TestDryRunReportsUnreportableChecks(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	repo, ok := f.fleet.ws.Repo("repo-1")
	if !ok {
		t.Fatal("the fixture's repository is missing")
	}
	repo.Forge = "forgejo"
	repo.APIBase = "http://127.0.0.1:1/api/v1"
	if err := f.fleet.ws.PutRepo(repo); err != nil {
		t.Fatal(err)
	}
	args := f.proposal("unreportable-dry")
	cfg, _ := args["config"].(map[string]any)
	cfg["noRequiredCiAcknowledged"] = false
	cfg["expectedChecks"] = []any{map[string]any{"kind": "check_run", "name": "build", "appId": 7}}
	args["dryRun"] = true
	value := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, args)
	item := dryRunItem(t, value)
	view, _ := item["approvalRefusal"].(map[string]any)
	if view == nil {
		t.Fatalf("dry run item has no approvalRefusal: %v", item)
	}
	reason, _ := view["reason"].(string)
	if !strings.Contains(reason, "check_run build") || !strings.Contains(reason, "commit_status") {
		t.Fatalf("approval refusal reason = %q", reason)
	}
}

func TestThreadReadyReportsUnreportableChecks(t *testing.T) {
	fx := newThreadReadyFixture(t)
	repo, ok := fx.fleet.ws.Repo("repo-1")
	if !ok {
		t.Fatal("the fixture's repository is missing")
	}
	repo.Forge = "forgejo"
	repo.APIBase = "http://127.0.0.1:1/api/v1"
	if err := fx.fleet.ws.PutRepo(repo); err != nil {
		t.Fatal(err)
	}
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan := fx.saveReadyDoc(t, token, "plan", "Plan", "do the thing", 1)
	config := threadReadyPlanConfig()
	config["noRequiredCIAcknowledged"] = false
	config["expectedChecks"] = json.RawMessage(`[{"kind":"check_run","name":"build","appId":7}]`)
	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Bad",
		"plans": []map[string]any{{"document": plan, "key": "one", "config": config}},
	})
	if !strings.Contains(failure, "check_run build") || !strings.Contains(failure, "commit_status") {
		t.Fatalf("refusal = %q, want the unreportable checks named", failure)
	}
}

// unreportableItem is an approved item waiting on checks with one published
// round, whose approval requires checks named by expected.
func unreportableItem(expected ...FactoryCheckKey) FactoryItem {
	i := loopItem()
	i.State = "checking"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1"}}
	i.Approvals[0].Config.ExpectedChecks = expected
	i.Approvals[0].Config.NoRequiredCIAcknowledged = false
	return i
}

func commitStatusCI(head string, checks ...FactoryCheck) *FactoryCI {
	return &FactoryCI{HeadSHA: head, Complete: true, Kinds: []string{"commit_status"}, Checks: checks}
}

func TestItemAsksWhenItsForgeCannotReportACheck(t *testing.T) {
	checkRun := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	i := unreportableItem(checkRun)
	ci := commitStatusCI("head-1")
	got, e, err := AdvanceFactory(i, FactoryObservation{CI: ci}, factoryConvergenceNow)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision == nil || got.Decision.Kind != factoryUnreportableKind {
		t.Fatalf("effect=%+v decision=%+v err=%v, want checks_cannot_report", e, got.Decision, err)
	}
	if got.State != "needs_input" {
		t.Fatalf("state = %q, want needs_input", got.State)
	}
	if !got.Decision.PersonOnly {
		t.Fatal("the decision is not person-only")
	}
	if !strings.Contains(got.Decision.Reason, "check_run build") {
		t.Fatalf("reason = %q, want the check named", got.Decision.Reason)
	}
	choices := got.Decision.Choices
	if len(choices) != 2 || choices[0].Label != factoryUnreportableGoOn || choices[1].Label != factoryUnreportableStop {
		t.Fatalf("choices = %+v, want go on then stop", choices)
	}
	if !choices[0].Recommended || choices[0].Detail != "Every other check still has to pass" {
		t.Fatalf("go-on choice = %+v, want recommended with its detail", choices[0])
	}
}

func TestItemDoesNotAskFromAnOldRecord(t *testing.T) {
	checkRun := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	i := unreportableItem(checkRun)
	i.Rounds[0].CI = commitStatusCI("head-1")
	got, _, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil && got.Decision.Kind == factoryUnreportableKind {
		t.Fatalf("an old record raised %+v, want no unreportable-checks decision", got.Decision)
	}
}

func TestItemDoesNotAskOnGitHub(t *testing.T) {
	checkRun := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	i := unreportableItem(checkRun)
	ci := &FactoryCI{HeadSHA: "head-1", Complete: true, Checks: []FactoryCheck{{Key: checkRun, SHA: "head-1", Status: "pending"}}}
	got, _, err := AdvanceFactory(i, FactoryObservation{CI: ci}, factoryConvergenceNow)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil && got.Decision.Kind == factoryUnreportableKind {
		t.Fatalf("GitHub raised %+v, want no unreportable-checks decision", got.Decision)
	}
}

func TestGoingOnWaivesOnlyTheseChecks(t *testing.T) {
	checkRun := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	status := FactoryCheckKey{Kind: "commit_status", Name: "gate"}
	i := unreportableItem(checkRun, status)
	got, _, err := AdvanceFactory(i, FactoryObservation{CI: commitStatusCI("head-1")}, factoryConvergenceNow)
	if err != nil || got.Decision == nil {
		t.Fatalf("decision=%+v err=%v", got.Decision, err)
	}
	cmd := FactoryCommand{Kind: "answer", DecisionID: got.Decision.ID, Answer: factoryUnreportableGoOn}
	if err := factoryApplyCommand(&got, cmd, factoryConvergenceNow); err != nil {
		t.Fatal(err)
	}
	if len(got.ChecksWaived) != 1 || got.ChecksWaived[0] != checkRun {
		t.Fatalf("checks waived = %v, want only the check run", got.ChecksWaived)
	}
	if got.Decision != nil || got.State != "checking" {
		t.Fatalf("after answering: decision=%+v state=%q, want none in checking", got.Decision, got.State)
	}
	named := false
	for _, ev := range got.History {
		if ev.Kind == factoryAnswerKind && strings.Contains(ev.Message, "check_run build") {
			named = true
		}
	}
	if !named {
		t.Fatal("the answer entry does not name the waived checks")
	}
}

func TestStopFromUnreportableChecks(t *testing.T) {
	i := unreportableItem(FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7})
	got, _, err := AdvanceFactory(i, FactoryObservation{CI: commitStatusCI("head-1")}, factoryConvergenceNow)
	if err != nil || got.Decision == nil {
		t.Fatalf("decision=%+v err=%v", got.Decision, err)
	}
	cmd := FactoryCommand{Kind: "answer", DecisionID: got.Decision.ID, Answer: factoryUnreportableStop}
	if err := factoryApplyCommand(&got, cmd, factoryConvergenceNow); err != nil {
		t.Fatal(err)
	}
	if got.State != "stopping" || got.Decision != nil {
		t.Fatalf("stop left state=%q decision=%+v, want stopping with no decision", got.State, got.Decision)
	}
}

func TestAgentCannotWaiveChecks(t *testing.T) {
	i := unreportableItem(FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7})
	got, _, err := AdvanceFactory(i, FactoryObservation{CI: commitStatusCI("head-1")}, factoryConvergenceNow)
	if err != nil || got.Decision == nil {
		t.Fatalf("decision=%+v err=%v", got.Decision, err)
	}
	cmd := FactoryCommand{Kind: "answer", DecisionID: got.Decision.ID, Answer: factoryUnreportableGoOn}
	p := &factoryPrincipal{ClientID: "c1"}
	if err := factoryApplyCommandFrom(&got, cmd, p, true, nil, nil, nil, factoryConvergenceNow); err == nil {
		t.Fatal("an MCP client waived the checks")
	}
	if len(got.ChecksWaived) != 0 {
		t.Fatalf("a refused answer changed the waived checks: %v", got.ChecksWaived)
	}
}

func TestPolicyNeverWaivesChecks(t *testing.T) {
	i := unreportableItem(FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7})
	got, _, err := AdvanceFactory(i, FactoryObservation{CI: commitStatusCI("head-1")}, factoryConvergenceNow)
	if err != nil || got.Decision == nil {
		t.Fatalf("decision=%+v err=%v", got.Decision, err)
	}
	c := &FactoryController{}
	answered, err := c.answerRecommendedQuestion(got)
	if err != nil || answered {
		t.Fatalf("policy answered=%v err=%v, want it to leave the decision to a person", answered, err)
	}
	if got.State != "needs_input" || len(got.ChecksWaived) != 0 {
		t.Fatalf("policy changed the item: state=%q waived=%v", got.State, got.ChecksWaived)
	}
}

func TestWaivedItemStillFailsOnAFailedStatus(t *testing.T) {
	checkRun := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	i := unreportableItem(checkRun)
	i.ChecksWaived = []FactoryCheckKey{checkRun}
	expected, ack := factoryRequiredChecks(i)
	if len(expected) != 0 || !ack {
		t.Fatalf("required=%v acknowledged=%v, want none acknowledged", expected, ack)
	}
	failed := commitStatusCI("head-1", FactoryCheck{
		Key: FactoryCheckKey{Kind: "commit_status", Name: "gate"}, SHA: "head-1",
		Status: "completed", Conclusion: "failure",
	})
	if state, _ := EvaluateFactoryCI(*failed, expected, ack); state != "failed" {
		t.Fatalf("state = %q, want failed", state)
	}
}

func TestPartlyWaivedItemStillWaits(t *testing.T) {
	checkRun := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	status := FactoryCheckKey{Kind: "commit_status", Name: "gate"}
	i := unreportableItem(checkRun, status)
	i.ChecksWaived = []FactoryCheckKey{checkRun}
	expected, ack := factoryRequiredChecks(i)
	if len(expected) != 1 || expected[0] != status || ack {
		t.Fatalf("required=%v acknowledged=%v, want the status not acknowledged", expected, ack)
	}
	empty := commitStatusCI("head-1")
	if state, _ := EvaluateFactoryCI(*empty, expected, ack); state != "waiting" {
		t.Fatalf("state = %q, want waiting for the missing status", state)
	}
}
