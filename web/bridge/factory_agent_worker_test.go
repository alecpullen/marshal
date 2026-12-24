package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// newAgentWorkerFixture is the worker-spawn world with a control agent that
// answers config/external_agents with answer and per-agent runtimes that
// advertise the externalAgents capability. The fixture's own repository and
// checkouts stay real, so a worker spawn and a fresh resume run as they do on a
// daemon.
func newAgentWorkerFixture(t *testing.T, answer map[string]any) *freshResumeCheckoutFixture {
	t.Helper()
	fx := newFreshResumeCheckoutFixture(t)
	fx.ctl.results["config/external_agents"] = answer
	fx.f.newRuntime = func(a Agent) (*Child, error) {
		tr := &captureTransport{results: map[string]json.RawMessage{
			"initialize":  json.RawMessage(`{"agentCapabilities":{"externalAgents":{}}}`),
			"session/new": json.RawMessage(`{"sessionId":"session-` + a.ID + `"}`),
		}}
		fx.mu.Lock()
		fx.runtimes[a.ID] = tr
		fx.mu.Unlock()
		return &Child{Transport: tr}, nil
	}
	return fx
}

// agentApproval is fx.approval with the implementer route naming an external
// agent, and the implementer subagents enabled so the D7 test can prove the
// snapshot is never bound.
func agentApproval(t *testing.T, fx *factorySubagentWorkerFixture, route string) FactoryApproval {
	t.Helper()
	a := fx.approval(FactorySubagentSettings{Enabled: true, Concurrency: 2}, FactorySubagentSettings{})
	a.Config.ImplementerRouting = json.RawMessage(route)
	return a
}

// sentSessionNewParams returns the params of the first session/new frame one
// worker's runtime was sent.
func sentSessionNewParams(t *testing.T, fx *factorySubagentWorkerFixture, agentID string) map[string]any {
	t.Helper()
	fx.mu.Lock()
	tr := fx.runtimes[agentID]
	fx.mu.Unlock()
	if tr == nil {
		t.Fatalf("no runtime was started for agent %s", agentID)
	}
	tr.mu.Lock()
	frames := append([]capturedFrame(nil), tr.seen...)
	tr.mu.Unlock()
	var params map[string]any
	for _, frame := range frames {
		if frame.method != "session/new" {
			continue
		}
		if err := json.Unmarshal([]byte(frame.params), &params); err != nil {
			t.Fatalf("decode session/new params %s: %v", frame.params, err)
		}
		return params
	}
	t.Fatalf("agent %s was sent no session/new: %+v", agentID, frames)
	return nil
}

func TestAFactoryImplementerStartsOnItsAgent(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	it := fx.item("item-1", agentApproval(t, fx.factorySubagentWorkerFixture,
		`{"agent":"claude","options":{"model":"haiku"}}`))

	worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "implementer", "spawn-1")
	if err != nil {
		t.Fatalf("spawn on an agent route: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	if params["externalAgent"] != "claude" {
		t.Fatalf("session/new externalAgent = %v, want claude", params["externalAgent"])
	}
	options, _ := params["externalAgentOptions"].(map[string]any)
	if options["model"] != "haiku" {
		t.Fatalf("session/new externalAgentOptions = %v, want model haiku", params["externalAgentOptions"])
	}
	if params["externalAgentProject"] != fx.root {
		t.Fatalf("session/new externalAgentProject = %v, want %q", params["externalAgentProject"], fx.root)
	}
	for _, key := range []string{"routing", "subagentSettings"} {
		if _, has := params[key]; has {
			t.Fatalf("session/new carried %s for an external agent: %v", key, params[key])
		}
	}
	a, ok := fx.f.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("agent %s was not recorded", worker.AgentID)
	}
	if a.ExternalAgent != "claude" || a.ExternalAgentTitle != "Claude Code" {
		t.Fatalf("agent record = %q/%q, want claude/Claude Code", a.ExternalAgent, a.ExternalAgentTitle)
	}
	readAgentProjectNote(t, fx.f.stateDir, worker.AgentID, a.Project, fx.root)
}

// readAgentProjectNote asserts that the bridge recorded the pairing of a
// worker's checkout with the project it was cut for, beside the checkout.
func readAgentProjectNote(t *testing.T, stateDir, agentID, checkout, project string) {
	t.Helper()
	body, err := os.ReadFile(agentProjectNotePath(stateDir, agentID))
	if err != nil {
		t.Fatalf("read the agent project record for %s: %v", agentID, err)
	}
	var note agentProjectNote
	if err := json.Unmarshal(body, &note); err != nil {
		t.Fatalf("decode the agent project record for %s: %v", agentID, err)
	}
	if note.Checkout != filepath.Clean(checkout) || note.Project != filepath.Clean(project) {
		t.Fatalf("agent project record = %+v, want checkout %q project %q", note, checkout, project)
	}
}

// TestAWorkerCheckoutIsPairedWithItsProject: the spawn records the checkout it
// cut with the project it was cut for, and removing the checkout forgets the
// pairing so a stale record cannot outlive the tree it describes.
func TestAWorkerCheckoutIsPairedWithItsProject(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	it := fx.item("item-1", agentApproval(t, fx.factorySubagentWorkerFixture, `{"agent":"claude"}`))

	worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "implementer", "spawn-1")
	if err != nil {
		t.Fatalf("spawn on an agent route: %v", err)
	}
	a, ok := fx.f.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("agent %s was not recorded", worker.AgentID)
	}
	readAgentProjectNote(t, fx.f.stateDir, worker.AgentID, a.Project, fx.root)

	if err := fx.f.git.RemoveTree(fx.f.stateDir, worker.AgentID); err != nil {
		t.Fatalf("remove the checkout: %v", err)
	}
	if _, err := os.Stat(agentProjectNotePath(fx.f.stateDir, worker.AgentID)); !os.IsNotExist(err) {
		t.Fatalf("the project record outlived its checkout: stat err = %v", err)
	}
}

func TestAFactoryImplementerOnAModelIsUnchanged(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	approval := fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
	it := fx.item("item-1", approval)

	worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "implementer", "spawn-1")
	if err != nil {
		t.Fatalf("spawn on a model route: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	for _, key := range []string{"externalAgent", "externalAgentOptions", "externalAgentProject"} {
		if _, has := params[key]; has {
			t.Fatalf("session/new carried %s for a model route: %v", key, params[key])
		}
	}
	if params["routing"] == nil {
		t.Fatal("session/new carried no routing for a model route")
	}
}

func TestAFactoryReviewerOfAnAgentsWorkRunsOnItsModel(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	it := fx.item("item-1", agentApproval(t, fx.factorySubagentWorkerFixture, `{"agent":"claude"}`))

	worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "reviewer", "spawn-1")
	if err != nil {
		t.Fatalf("reviewer spawn: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	routing, _ := params["routing"].(map[string]any)
	if routing["model"] != "test/cheap-review" || routing["role"] != "reviewer" {
		t.Fatalf("reviewer routing = %v, want its approved model", params["routing"])
	}
	for _, key := range []string{"externalAgent", "externalAgentOptions", "externalAgentProject"} {
		if _, has := params[key]; has {
			t.Fatalf("reviewer session/new carried %s: %v", key, params[key])
		}
	}
	a, _ := fx.f.ws.Agent(worker.AgentID)
	if a.ExternalAgent != "" {
		t.Fatalf("reviewer record names agent %q, want Marshal's own", a.ExternalAgent)
	}
}

func TestAnAgentWithdrawnBeforeTheStartIsRefused(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(false, map[string]any{"claude": claudeEntry()}))
	it := fx.item("item-1", agentApproval(t, fx.factorySubagentWorkerFixture, `{"agent":"claude"}`))

	_, err := fx.f.SpawnFactoryWorker(context.Background(), it, "implementer", "spawn-1")
	if !errors.Is(err, ErrFactoryUnsupported) {
		t.Fatalf("spawn err = %v, want ErrFactoryUnsupported", err)
	}
	if !strings.Contains(err.Error(), "Claude Code may not run in ") {
		t.Fatalf("spawn err = %q, want the start's own words", err)
	}
	if n, _ := fx.f.slots.stats(); n != 0 {
		t.Fatalf("a refused agent worker took %d slot(s)", n)
	}
	fx.mu.Lock()
	runtimes := len(fx.runtimes)
	fx.mu.Unlock()
	if runtimes != 0 {
		t.Fatalf("a refused agent worker started %d runtime(s)", runtimes)
	}
	if agents := fx.f.ws.Agents(); len(agents) != 0 {
		t.Fatalf("a refused agent worker recorded %d agent(s)", len(agents))
	}
}

func TestARestoredAgentWorkerSendsNoRouting(t *testing.T) {
	fx := newFactorySubagentWorkerFixture(t)
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	req := factoryReq()
	req.Config.ImplementerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
	item, err := store.Create(req, time.Now().UTC())
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	fx.f.factory = NewFactoryController(store, nil, nil)

	a := Agent{ID: "a-implementer", FactoryItemID: item.ID, FactoryRole: "implementer"}
	if route := fx.f.factoryRestoreRoute(a); route != nil {
		t.Fatalf("factoryRestoreRoute = %s, want nil so session/load carries no routing", route)
	}
}

func TestAFreshlyResumedAgentWorkerKeepsItsAgent(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	it := fx.item("i-1", agentApproval(t, fx.factorySubagentWorkerFixture,
		`{"agent":"claude","options":{"model":"haiku"}}`))
	project := fx.clone(t)
	mustGit(t, project, "checkout", "-b", it.Branch)
	previous := fx.recoverableWorkerAt(t, it, "implementer", project, FactoryWorker{})

	worker, err := fx.f.ResumeFactoryWorkerFresh(context.Background(), it, previous)
	if err != nil {
		t.Fatalf("fresh resume: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, previous.AgentID)
	if params["externalAgent"] != "claude" {
		t.Fatalf("session/new externalAgent = %v, want claude", params["externalAgent"])
	}
	options, _ := params["externalAgentOptions"].(map[string]any)
	if options["model"] != "haiku" {
		t.Fatalf("session/new externalAgentOptions = %v, want model haiku", params["externalAgentOptions"])
	}
	if params["externalAgentProject"] != fx.root {
		t.Fatalf("session/new externalAgentProject = %v, want %q", params["externalAgentProject"], fx.root)
	}
	for _, key := range []string{"routing", "subagentSettings"} {
		if _, has := params[key]; has {
			t.Fatalf("session/new carried %s for a resumed agent worker: %v", key, params[key])
		}
	}
	a, ok := fx.f.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("agent %s was not recorded", worker.AgentID)
	}
	if a.ExternalAgent != "claude" || a.ExternalAgentTitle != "Claude Code" {
		t.Fatalf("agent record = %q/%q, want claude/Claude Code", a.ExternalAgent, a.ExternalAgentTitle)
	}
	readAgentProjectNote(t, fx.f.stateDir, worker.AgentID, a.Project, fx.root)
}

func TestAnAgentsPromptHasNoDelegationSection(t *testing.T) {
	i := loopItem()
	i.Approvals[0].ImplementerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 3}
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "Delegation:") {
		t.Fatalf("an agent implementer's prompt carries a delegation section:\n%s", prompt)
	}

	model := loopItem()
	model.Approvals[0].ImplementerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 3}
	modelPrompt, err := BuildFactoryPrompt(model, *factoryNext(&model, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(modelPrompt, "Delegation:") {
		t.Fatalf("a model implementer's prompt lost its delegation section:\n%s", modelPrompt)
	}
}

func TestChangingAnAgentsOptionsStartsANewWorker(t *testing.T) {
	now := time.Now().UTC()
	i := setRouteItem("implementing")
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}
	i.Workers = []FactoryWorker{{AgentID: "impl-1", Role: "implementer", ApprovalRevision: 1, Parked: true}}
	i.Effects = []FactoryEffect{{ID: "resume-1", Kind: "resume", WorkerRole: "implementer", ApprovalRevision: 1, Status: "completed"}}
	if err := factoryApplyCommand(&i, setRouteCommand(nil, json.RawMessage(`{"agent":"claude","options":{"model":"sonnet"}}`)), now); err != nil {
		t.Fatal(err)
	}
	if !factoryImplementerRouteChanged(i) {
		t.Fatal("a change of the agent's options did not read as a changed implementer route")
	}
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "implementer" || e.ApprovalRevision != 2 {
		t.Fatalf("effect = %+v, want a fresh implementer spawn on revision 2", e)
	}
}

func TestAFactoryReviewerStartsOnItsAgent(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
	approval := fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{Enabled: true, Concurrency: 2})
	approval.Config.ReviewerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
	it := fx.item("item-1", approval)

	worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "reviewer", "spawn-1")
	if err != nil {
		t.Fatalf("reviewer spawn on an agent route: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	if params["externalAgent"] != "claude" {
		t.Fatalf("session/new externalAgent = %v, want claude", params["externalAgent"])
	}
	options, _ := params["externalAgentOptions"].(map[string]any)
	if options["model"] != "haiku" {
		t.Fatalf("session/new externalAgentOptions = %v, want model haiku", params["externalAgentOptions"])
	}
	if params["externalAgentProject"] != fx.root {
		t.Fatalf("session/new externalAgentProject = %v, want %q", params["externalAgentProject"], fx.root)
	}
	policy, _ := params["policy"].(map[string]any)
	if policy["mode"] != "ask" || policy["auto"] != false || policy["verify"] != true {
		t.Fatalf("reviewer policy = %v, want ask without Auto and the verify grant", params["policy"])
	}
	for _, key := range []string{"routing", "subagentSettings"} {
		if _, has := params[key]; has {
			t.Fatalf("session/new carried %s for an external reviewer: %v", key, params[key])
		}
	}
	if worker.Agent != "claude (haiku)" {
		t.Fatalf("worker record agent = %q, want claude (haiku)", worker.Agent)
	}
	a, ok := fx.f.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("agent %s was not recorded", worker.AgentID)
	}
	if a.ExternalAgent != "claude" || a.ExternalAgentTitle != "Claude Code" {
		t.Fatalf("agent record = %q/%q, want claude/Claude Code", a.ExternalAgent, a.ExternalAgentTitle)
	}
}

// TestAReviewerWhoseAgentLostItsAskModeIsRefusedAtTheStart pins V2 and V3 at the
// start: an agent whose entry no longer names a mode for asking first is
// refused before the worker starts, rather than letting the engine refuse the
// Ask turn after a slot and a runtime were taken.
func TestAReviewerWhoseAgentLostItsAskModeIsRefusedAtTheStart(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	approval := fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
	approval.Config.ReviewerRouting = json.RawMessage(`{"agent":"claude"}`)
	it := fx.item("item-1", approval)

	_, err := fx.f.SpawnFactoryWorker(context.Background(), it, "reviewer", "spawn-1")
	if !errors.Is(err, ErrFactoryUnsupported) || err == nil ||
		!strings.Contains(err.Error(), "has no mode for asking first, so it cannot review") {
		t.Fatalf("reviewer spawn err = %v, want the ask-mode refusal at the start", err)
	}
	if n, _ := fx.f.slots.stats(); n != 0 {
		t.Fatalf("a refused reviewer took %d slot(s)", n)
	}
	fx.mu.Lock()
	runtimes := len(fx.runtimes)
	fx.mu.Unlock()
	if runtimes != 0 {
		t.Fatalf("a refused reviewer started %d runtime(s)", runtimes)
	}
}

func TestAnExternalReviewerKeepsItsAutomatedReviewBinding(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
	approval := fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
	approval.Config.ReviewerRouting = json.RawMessage(`{"agent":"claude"}`)
	approval.Config.OCR = &FactoryOCRConfig{Mode: factoryOCRModeAssisted, Profile: "default"}
	it := fx.item("item-1", approval)

	worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "reviewer", "spawn-1")
	if err != nil {
		t.Fatalf("reviewer spawn: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	ocr, _ := params["ocrWorker"].(map[string]any)
	if ocr["project"] != fx.root || ocr["worker"] != "reviewer:spawn-1" {
		t.Fatalf("spawn ocrWorker = %v, want project %q and worker reviewer:spawn-1", params["ocrWorker"], fx.root)
	}

	project := fx.clone(t)
	mustGit(t, project, "checkout", "--detach", "HEAD")
	previous := fx.recoverableWorkerAt(t, it, "reviewer", project, FactoryWorker{})

	resumed, err := fx.f.ResumeFactoryWorkerFresh(context.Background(), it, previous)
	if err != nil {
		t.Fatalf("fresh resume: %v", err)
	}
	params = sentSessionNewParams(t, fx.factorySubagentWorkerFixture, previous.AgentID)
	ocr, _ = params["ocrWorker"].(map[string]any)
	if ocr["project"] != fx.root || ocr["worker"] != "reviewer:spawn-1" {
		t.Fatalf("fresh resume ocrWorker = %v, want project %q and worker reviewer:spawn-1", params["ocrWorker"], fx.root)
	}
	if resumed.Agent != "claude" {
		t.Fatalf("resumed reviewer agent = %q, want claude", resumed.Agent)
	}
	if params["externalAgent"] != "claude" {
		t.Fatalf("fresh resume externalAgent = %v, want claude", params["externalAgent"])
	}
}

func TestAFollowUpReviewStartsOnItsOwnRoute(t *testing.T) {
	t.Run("first on an agent, the next on a model", func(t *testing.T) {
		fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
		approval := fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
		approval.Config.ReviewerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
		approval.Config.FollowUpReviewerRouting = json.RawMessage(`{"model":"test/cheap-review"}`)
		it := fx.item("item-1", approval)
		it.Rounds[0].Review = &FactoryReport{Outcome: "complete"}

		worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "reviewer", "spawn-2")
		if err != nil {
			t.Fatalf("follow-up reviewer spawn: %v", err)
		}
		params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
		routing, _ := params["routing"].(map[string]any)
		if routing["model"] != "test/cheap-review" || routing["role"] != "reviewer" {
			t.Fatalf("follow-up reviewer routing = %v, want its model", params["routing"])
		}
		if _, has := params["externalAgent"]; has {
			t.Fatalf("the model follow-up review carried an agent: %v", params["externalAgent"])
		}
		if worker.Agent != "" {
			t.Fatalf("worker record agent = %q, want empty for a model route", worker.Agent)
		}
	})
	t.Run("first on a model, the next on an agent", func(t *testing.T) {
		fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
		approval := fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
		approval.Config.ReviewerRouting = json.RawMessage(`{"model":"test/cheap-review"}`)
		approval.Config.FollowUpReviewerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
		it := fx.item("item-1", approval)
		it.Rounds[0].Review = &FactoryReport{Outcome: "complete"}

		worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "reviewer", "spawn-2")
		if err != nil {
			t.Fatalf("follow-up reviewer spawn: %v", err)
		}
		params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
		if params["externalAgent"] != "claude" {
			t.Fatalf("follow-up reviewer externalAgent = %v, want claude", params["externalAgent"])
		}
		if _, has := params["routing"]; has {
			t.Fatalf("the agent follow-up review carried routing: %v", params["routing"])
		}
		if worker.Agent != "claude (haiku)" {
			t.Fatalf("worker record agent = %q, want claude (haiku)", worker.Agent)
		}
	})
}

// parkedReviewerItem is a reviewing item whose parked reviewer stands on
// agent, with the approval's reviewer route naming the agent in haiku.
func parkedReviewerItem(agent string) FactoryItem {
	i := setRouteItem("reviewing")
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}
	i.Workers = []FactoryWorker{{AgentID: "reviewer-1", Role: "reviewer", ApprovalRevision: 1, Parked: true, Agent: agent}}
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", ApprovalRevision: 1, ResumeTo: "review", Status: "completed"}}
	return i
}

func TestAParkedReviewerOnAnotherAgentIsReplaced(t *testing.T) {
	now := time.Now().UTC()
	i := parkedReviewerItem("claude (sonnet)")
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("effect = %+v, want a fresh reviewer spawn", e)
	}
}

func TestAParkedReviewerOnTheSameAgentIsResumed(t *testing.T) {
	now := time.Now().UTC()
	i := parkedReviewerItem("claude (haiku)")
	_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "reviewer" {
		t.Fatalf("effect = %+v, want the parked reviewer resumed", e)
	}
}

func TestAWorkerRecordWithoutAnAgentKeepsItsBytes(t *testing.T) {
	legacy := contract.FactoryWorker{AgentID: "a-1", SessionID: "s-1", Role: "reviewer", SpawnEffectID: "spawn-1", Parked: true}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"agentId":"a-1","sessionId":"s-1","role":"reviewer","spawnEffectId":"spawn-1","parked":true}`
	if string(raw) != want {
		t.Fatalf("a worker without an agent did not keep its bytes:\n got %s\nwant %s", raw, want)
	}
	withAgent := legacy
	withAgent.Agent = "claude (opus)"
	raw, err = json.Marshal(withAgent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"agent":"claude (opus)"`) {
		t.Fatalf("a worker on an agent did not record it: %s", raw)
	}
}

func TestAnExternalReviewersPrompt(t *testing.T) {
	i := factoryReviewPromptItem()
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"opus"}}`)
	i.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 3}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, factoryExternalReviewerChecksPrompt) {
		t.Fatalf("an external reviewer's prompt lacks the checks text:\n%s", prompt)
	}
	for _, unwanted := range []string{"image.view", "agent.run", "verify grant", "Delegation:"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("an external reviewer's prompt carries %q:\n%s", unwanted, prompt)
		}
	}
}

func TestAModelReviewersPromptIsUnchanged(t *testing.T) {
	i := factoryReviewPromptItem()
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/cheap-review"}`)
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if prompt != factoryReviewerPromptGolden {
		t.Fatalf("a model reviewer's prompt changed:\n got %q\nwant %q", prompt, factoryReviewerPromptGolden)
	}
}

func TestAnExternalReviewThatChangedFilesIsReset(t *testing.T) {
	w, worker, head := reviewerCheckoutFixture(t)
	worker.Agent = "claude (opus)"
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatal("no agent")
	}
	edited := filepath.Join(a.Project, "edited.txt")
	if err := os.WriteFile(edited, []byte("changed by the agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := FactoryOutcome{Report: &FactoryReport{Summary: "looks fine"}}
	if err := w.reviewerCheckoutAfterReview(context.Background(), worker, FactoryEffect{ExpectedHead: head}, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.ReviewerDirtyPaths) != 1 || result.ReviewerDirtyPaths[0] != "edited.txt" {
		t.Fatalf("dirty paths = %v, want [edited.txt]", result.ReviewerDirtyPaths)
	}
	if !strings.Contains(result.Report.Summary, "edited.txt") {
		t.Fatalf("the summary does not name the changed path: %q", result.Report.Summary)
	}
	if _, err := os.Stat(edited); !os.IsNotExist(err) {
		t.Fatalf("the changed file was left in the checkout: %v", err)
	}
}
