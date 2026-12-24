package bridge

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// seedStudioReadyThreads starts one thread for each thing the live suite does
// with a card: press start, press drafts, and keep talking. Each is started
// through the route a person uses, and its documents and card are written with
// the thread's own tools. Its credential is left in the seeds, so a test can
// rewrite a document the way the thread's agent would.
func seedStudioReadyThreads(t *testing.T, f *factoryDefaultsFixture, extra map[string]string) {
	t.Helper()
	// A project of their own: a card freezes its project's settings, and other
	// tests in the suite write the seeded project's while these run.
	root := t.TempDir()
	initStudioCheckout(t, root)
	// A child of its own too: the scripted project agent speaks on whichever
	// pipe was opened last, which the fleet's tests listen on.
	own, others := studioThreadAgent(t), f.fleet.newProjectChild
	f.fleet.newProjectChild = func(at, socket string) (*Child, error) {
		if AgentPath(at) == AgentPath(root) {
			return &Child{Transport: own}, nil
		}
		return others(at, socket)
	}
	if err := f.fleet.ws.AddProject(root); err != nil {
		t.Fatalf("add the card threads' project: %v", err)
	}
	f.putSettings(t, root, ProjectSettings{Intake: ProjectIntake{RepoID: "alpha"}})
	projectID, ok := f.fleet.ws.ProjectID(root)
	if !ok {
		t.Fatal("the card threads' project has no id")
	}
	fx := &threadAccessFixture{factoryDefaultsFixture: f, t: t, projectID: projectID}
	for _, name := range []string{"start", "drafts", "talk"} {
		rec := doReq(t, f.srv, http.MethodPost, "/api/threads", contract.ThreadCreateRequest{
			ProjectID: projectID,
			Message:   contract.PromptRequest{RequestID: "live-ready-" + name, Text: "Plan the " + name + " work"},
		}, f.headers())
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("create the %s thread: %d %s", name, rec.Code, rec.Body)
		}
		var thread contract.Thread
		if err := json.Unmarshal(rec.Body.Bytes(), &thread); err != nil {
			t.Fatalf("decode the %s thread: %v", name, err)
		}
		var stored threadRecord
		waitFor(t, 10*time.Second, "the "+name+" thread's first turn", func() bool {
			got := doReq(t, f.srv, http.MethodGet, "/api/threads/"+thread.ID, nil, f.headers())
			var now contract.Thread
			if json.Unmarshal(got.Body.Bytes(), &now) != nil || now.State != contract.ThreadIdle {
				return false
			}
			var err error
			stored, err = fx.threads().store.Get(thread.ID)
			return err == nil && stored.SessionID != ""
		})
		token := fx.enroll(t, stored)
		spec := fx.saveReadyDoc(t, token, "spec", "Spec", "## Decisions\n\nThe "+name+" work.", 0)
		first := fx.saveReadyDoc(t, token, "plan", "Accounts", "## Steps\n\nStore the accounts.", 1)
		second := fx.saveReadyDoc(t, token, "plan", "Sign-in", "## Steps\n\nAsk which account.", 2)
		// A second version of the first plan, for reading the earlier one.
		fx.saveDocument(t, token, map[string]any{
			"document": first, "kind": "plan", "title": "Accounts", "order": 1, "expected": 1,
			"text": "## Steps\n\nStore each account under its own name.",
		})
		config := threadReadyPlanConfig()
		config["repoId"] = "alpha"
		fx.makeReadyCard(t, token, "The "+name+" work",
			readyPlan(first, name+"-one", map[string]any{"config": config}),
			readyPlan(second, name+"-two", map[string]any{"config": config, "needs": []string{"key:" + name + "-one"}}),
		)
		extra[name+"Thread"] = thread.ID
		extra[name+"Token"] = token
		extra[name+"Spec"] = spec
		extra[name+"Plan"] = first
	}
}
