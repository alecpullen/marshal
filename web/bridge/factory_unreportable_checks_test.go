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
