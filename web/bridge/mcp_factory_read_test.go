package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are the factory manager's reads (factory-manager design D3): the
// tools a conversation explains an item from. Each one is a thin view over what
// the Studio's route serves, so the cases here are the two claims that matter —
// the answer is the served answer, and it needs the read capability — plus the
// bounds that keep a local model's context small.

// seedItem creates one draft in the fixture's project and applies mutate to it,
// returning the stored record at the version the seed left it at.
func (f *mcpFactoryToolFixture) seedItem(t *testing.T, requestID string, mutate func(*FactoryItem) error) FactoryItem {
	t.Helper()
	item := f.createDraft(t, f.clientID, f.handoff(requestID))
	if mutate == nil {
		return item
	}
	saved, err := f.store.Update(item.ID, requestID+"-seed", item.Version,
		json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
			return mutate(dst)
		}, time.Now().UTC())
	if err != nil {
		t.Fatalf("seed %s: %v", requestID, err)
	}
	return saved
}

// stoppedReadItem seeds the shape the status route explains: a report it
// rejected, a worker that did the implement, and a decision waiting on the
// person.
func stoppedReadItem(t *testing.T) func(*FactoryItem) error {
	t.Helper()
	return func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{
			ID: "decision-" + dst.ID, Kind: "worker_failed", Reason: "the report was rejected",
			CreatedAt: time.Now().UTC().Add(-time.Hour),
		}
		dst.Effects = []FactoryEffect{{
			ID: "effect-" + dst.ID, Kind: "implement", Status: "completed",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{
				EffectID: "effect-" + dst.ID,
				Error:    ErrFactoryInvalidResult.Error() + ": factory: completed implementer report requires a narration",
			},
		}}
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer", Parked: true}}
		// The allowance the approval carried, as a real journal has it: the
		// round the refused report ended is retried as the same round again.
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		return nil
	}
}

// statusViews pulls the item views out of a factory_status answer.
func statusViews(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["items"].([]any)
	if !ok {
		t.Fatalf("factory_status answered no items array: %v", out)
	}
	views := make([]map[string]any, 0, len(raw))
	for _, entry := range raw {
		view, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("a status entry is not an object: %v", entry)
		}
		views = append(views, view)
	}
	return views
}

func TestFactoryStatusAnswersOneItem(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.seedItem(t, "status-one", stoppedReadItem(t))

	out := factoryToolOK(t, f.srv, f.token, factoryToolStatus, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
	})
	views := statusViews(t, out)
	if len(views) != 1 {
		t.Fatalf("one item answered %d views, want one", len(views))
	}
	view := views[0]
	if view["itemId"] != item.ID || view["title"] != item.Title || view["state"] != "needs_input" {
		t.Fatalf("status view = %v, want the item's own identity and state", view)
	}
	// The cause, the next step and the waiting party are the bridge's answers,
	// not the tool's: they are the status route's own projection of this item.
	served := servedStatus(t, f, item.ID)
	if view["cause"] != served.Cause || view["next"] != served.Next {
		t.Fatalf("status view = %v/%v, want the served %q/%q", view["cause"], view["next"], served.Cause, served.Next)
	}
	if served.Cause != factoryCauseReportRejected {
		t.Fatalf("the fixture's item stopped for %q, want %q", served.Cause, factoryCauseReportRejected)
	}
	if view["waitingOn"] != contract.FactoryWaitingPerson || view["waitingSince"] == nil {
		t.Fatalf("an item stopped on a decision named %v/%v", view["waitingOn"], view["waitingSince"])
	}
	if view["workerRole"] != "implementer" || view["workerState"] != factoryWorkerParked {
		t.Fatalf("worker = %v/%v, want the parked implementer", view["workerRole"], view["workerState"])
	}
	if link, _ := view["link"].(string); !strings.Contains(link, item.ID) {
		t.Fatalf("link = %q, want one that names the item", link)
	}
}

// servedStatus is what the status route serves for one item: the projection the
// status tool must answer, read through the same interface.
func servedStatus(t *testing.T, f *mcpFactoryToolFixture, itemID string) FactoryItemStatus {
	t.Helper()
	reader, ok := f.api.(factoryStatusReader)
	if !ok {
		t.Fatalf("the fixture's factory API is %T, which derives no statuses", f.api)
	}
	status, ok := reader.Statuses(context.Background()).Statuses[itemID]
	if !ok {
		t.Fatalf("the status route serves no status for %s", itemID)
	}
	return status
}

func TestFactoryStatusAnswersTheProject(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	first := f.seedItem(t, "status-project-a", nil)
	second := f.seedItem(t, "status-project-b", stoppedReadItem(t))

	out := factoryToolOK(t, f.srv, f.token, factoryToolStatus, map[string]any{"projectId": f.projectID})
	views := statusViews(t, out)
	if len(views) != 2 {
		t.Fatalf("the project answered %d views, want two: %v", len(views), views)
	}
	seen := map[string]bool{}
	for _, view := range views {
		id, _ := view["itemId"].(string)
		seen[id] = true
	}
	if !seen[first.ID] || !seen[second.ID] {
		t.Fatalf("the project's answer is %v, want both of its items", seen)
	}
	if total, _ := out["total"].(float64); int(total) != 2 {
		t.Fatalf("total = %v, want 2", out["total"])
	}
}

func TestFactoryStatusIsCompactUnlessAskedForDetail(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.seedItem(t, "status-detail", stoppedReadItem(t))

	compact := statusViews(t, factoryToolOK(t, f.srv, f.token, factoryToolStatus, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
	}))[0]
	for _, field := range []string{"detail", "checkoutHead", "unpushed", "mergeable"} {
		if _, ok := compact[field]; ok {
			t.Fatalf("the compact view carries %q: %v", field, compact)
		}
	}

	full := statusViews(t, factoryToolOK(t, f.srv, f.token, factoryToolStatus, map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "detail": true,
	}))[0]
	detail, ok := full["detail"].(map[string]any)
	if !ok {
		t.Fatalf("detail: true answered no served status: %v", full)
	}
	if detail["itemId"] != item.ID || detail["retryNeedsRounds"] != false {
		t.Fatalf("the served status = %v, want the item's own", detail)
	}
	// The compact fields are still there: detail adds, it never replaces.
	if full["cause"] != compact["cause"] || full["link"] != compact["link"] {
		t.Fatalf("detail changed the compact answer: %v", full)
	}
}

func TestFactoryStatusNeedsRead(t *testing.T) {
	f := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{ApprovalAuthority: factoryAuthorityNone})
	code := factoryToolErrorCode(t, f.srv, f.token, factoryToolStatus, map[string]any{"projectId": f.projectID})
	if code != factoryCodeNotFound {
		t.Fatalf("a client without read answered %q, want %q", code, factoryCodeNotFound)
	}
}

func TestFactoryStatusOtherProjectIsNotFound(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	// An item of another project: it is in this journal and is not this
	// project's, which is exactly the answer that must not differ from a
	// missing one.
	other := factoryReq()
	other.RequestID, other.Title = "elsewhere", "Another project's work"
	other.Config.ProjectRoot = t.TempDir()
	stored, err := f.store.Create(other, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	code := factoryToolErrorCode(t, f.srv, f.token, factoryToolStatus, map[string]any{
		"projectId": f.projectID, "itemId": stored.ID,
	})
	if code != factoryCodeNotFound {
		t.Fatalf("another project's item answered %q, want %q", code, factoryCodeNotFound)
	}
}

func TestFactoryHealthAnswers(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	out := factoryToolOK(t, f.srv, f.token, factoryToolHealth, map[string]any{"projectId": f.projectID})
	if out["scheduler"] != factorySchedulerWaiting {
		t.Fatalf("scheduler = %v, want %q for a controller that has not run", out["scheduler"], factorySchedulerWaiting)
	}
	if _, ok := out["unavailable"]; ok {
		t.Fatalf("an available health read answered unavailable: %v", out)
	}
}

func TestFactoryHealthUnavailableIsNotAnError(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	// A service that serves the journal routes and nothing else: the shape an
	// older or narrower transport has.
	f.srv.factory = &statuslessFactoryAPI{}
	reply, out := runFactoryTool(t, f.srv, f.token, factoryToolHealth, map[string]any{"projectId": f.projectID})
	if reply.IsError {
		t.Fatalf("a service without health answered a failure: %v", out)
	}
	if out["unavailable"] != "factory health is not available" {
		t.Fatalf("answer = %v, want the unavailability said plainly", out)
	}
}

// historyItem seeds one item whose journal holds the events a test names, with
// the effects those events point at.
func historyItem(events []FactoryEvent, effects []FactoryEffect) func(*FactoryItem) error {
	return func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.History = events
		dst.Effects = effects
		return nil
	}
}

// activityEntries pulls the entries out of a factory_activity answer.
func activityEntries(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["entries"].([]any)
	if !ok {
		t.Fatalf("factory_activity answered no entries array: %v", out)
	}
	entries := make([]map[string]any, 0, len(raw))
	for _, entry := range raw {
		value, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("an activity entry is not an object: %v", entry)
		}
		entries = append(entries, value)
	}
	return entries
}

func TestFactoryActivityNewestFirst(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	now := time.Now().UTC()
	item := f.seedItem(t, "activity-order", historyItem([]FactoryEvent{
		{At: now.Add(-3 * time.Hour), Kind: "approved", Message: "approved"},
		{At: now.Add(-2 * time.Hour), Kind: "effect_completed", Message: "the implement finished"},
		{At: now.Add(-time.Hour), Kind: "worker_failed", Message: "the report was rejected"},
	}, nil))

	out := factoryToolOK(t, f.srv, f.token, factoryToolActivity, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
	})
	entries := activityEntries(t, out)
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want all three: %v", len(entries), entries)
	}
	if entries[0]["kind"] != "worker_failed" || entries[2]["kind"] != "approved" {
		t.Fatalf("entries are %v, want newest first", entries)
	}
	if total, _ := out["total"].(float64); int(total) != 3 {
		t.Fatalf("total = %v, want the journal's own count", out["total"])
	}
	// A decision-kind entry that names no effect says what the decision was,
	// as a fact rather than a sentence.
	if entries[0]["decisionKind"] != "worker_failed" {
		t.Fatalf("the decision entry = %v, want its kind named", entries[0])
	}
}

func TestFactoryActivityNamesTheEffect(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	now := time.Now().UTC()
	item := f.seedItem(t, "activity-effect", historyItem(
		[]FactoryEvent{
			{At: now.Add(-time.Hour), Kind: "effect_completed", Message: "the review finished", EffectID: "effect-review"},
		},
		[]FactoryEffect{{
			ID: "effect-review", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 1,
		}},
	))

	entries := activityEntries(t, factoryToolOK(t, f.srv, f.token, factoryToolActivity, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
	}))
	if len(entries) != 1 {
		t.Fatalf("entries = %v, want one", entries)
	}
	entry := entries[0]
	if entry["effectKind"] != "review" || entry["effectRole"] != "reviewer" || entry["effectStatus"] != "completed" {
		t.Fatalf("entry = %v, want the effect it names", entry)
	}
	if _, ok := entry["decisionKind"]; ok {
		t.Fatalf("an entry that names an effect claimed a decision: %v", entry)
	}
	if entry["message"] != "the review finished" {
		t.Fatalf("message = %v, want the bridge's own words unchanged", entry["message"])
	}
}

func TestFactoryActivityLimitIsCapped(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	now := time.Now().UTC()
	var events []FactoryEvent
	for n := 0; n < factoryToolActivityLimit+10; n++ {
		events = append(events, FactoryEvent{
			At: now.Add(-time.Duration(n) * time.Minute), Kind: "note", Message: fmt.Sprintf("entry %d", n),
		})
	}
	item := f.seedItem(t, "activity-cap", historyItem(events, nil))

	out := factoryToolOK(t, f.srv, f.token, factoryToolActivity, map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "limit": 500,
	})
	entries := activityEntries(t, out)
	if len(entries) != factoryToolActivityLimit {
		t.Fatalf("entries = %d, want the cap of %d", len(entries), factoryToolActivityLimit)
	}
	if total, _ := out["total"].(float64); int(total) != len(events) {
		t.Fatalf("total = %v, want the journal's own %d", out["total"], len(events))
	}

	// The default is the newest few, not the cap.
	def := activityEntries(t, factoryToolOK(t, f.srv, f.token, factoryToolActivity, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
	}))
	if len(def) != factoryToolActivityDefault {
		t.Fatalf("the default answer held %d entries, want %d", len(def), factoryToolActivityDefault)
	}
}

// tailStack is a stored transcript of the given number of turns, each turn a
// root with one step beneath it.
func tailStack(t *testing.T, sessionID string, turns int) []byte {
	t.Helper()
	stack := contract.StackSnapshot{SessionID: sessionID, Rev: 1}
	for turn := 1; turn <= turns; turn++ {
		root := fmt.Sprintf("turn:%d", turn)
		step := fmt.Sprintf("step:%d", turn)
		stack.Roots = append(stack.Roots, root)
		stack.Nodes = append(stack.Nodes,
			contract.WireNode{ID: root, Kind: "turn", Children: []string{step}},
			contract.WireNode{ID: step, Kind: "step", Parent: root},
		)
	}
	raw, err := json.Marshal(stack)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// withParkedWorker registers a factory worker with a stored session and points
// the fleet's transcript read at the answer a test gives. It returns the worker
// id the item's own record names.
func (f *mcpFactoryToolFixture) withParkedWorker(t *testing.T, itemID, sessionID string, answer []byte) string {
	t.Helper()
	worker := Agent{
		ID: "impl-" + itemID, Project: t.TempDir(), SessionID: sessionID, SourceKind: "local",
		FactoryItemID: itemID, FactoryRole: "implementer", FactoryParked: true,
	}
	if err := f.fleet.ws.PutAgent(worker); err != nil {
		t.Fatal(err)
	}
	f.fleet.readTranscript = func(_ context.Context, _, got string) ([]byte, error) {
		if got != sessionID {
			t.Errorf("read transcript for %q, want the worker's saved session %q", got, sessionID)
		}
		return answer, nil
	}
	return worker.ID
}

// withWorker seeds the item's own worker record so its status derives one.
func withWorker(workerID string) func(*FactoryItem) error {
	return func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{{AgentID: workerID, Role: "implementer", Parked: true}}
		return nil
	}
}

// transcriptStack pulls the tail out of a factory_transcript answer.
func transcriptStack(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	stack, ok := out["stack"].(map[string]any)
	if !ok {
		t.Fatalf("factory_transcript answered no stack: %v", out)
	}
	return stack
}

// assertTranscriptPlaceable holds a tail to the invariant that it carries no
// row a client cannot place: every root names a node in the answer, and every
// parent does too. A cut that leaves a root without its node, or a step whose
// turn is gone, is exactly the failure this catches.
func assertTranscriptPlaceable(t *testing.T, stack map[string]any) {
	t.Helper()
	nodes := stack["nodes"].([]any)
	ids := make(map[string]bool, len(nodes))
	for _, node := range nodes {
		entry := node.(map[string]any)
		id, _ := entry["id"].(string)
		ids[id] = true
	}
	for _, root := range stack["roots"].([]any) {
		id, _ := root.(string)
		if !ids[id] {
			t.Fatalf("root %q names no node in the tail: %v", id, ids)
		}
	}
	for _, node := range nodes {
		entry := node.(map[string]any)
		parent, _ := entry["parent"].(string)
		if parent != "" && !ids[parent] {
			t.Fatalf("node %q names parent %q, which is not in the tail", entry["id"], parent)
		}
	}
}

func TestFactoryTranscriptTail(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.createDraft(t, f.clientID, f.handoff("transcript-tail"))
	sessionID := "sess-" + item.ID
	workerID := f.withParkedWorker(t, item.ID, sessionID, tailStack(t, sessionID, 6))
	item = f.seedItem(t, "transcript-tail-worker", withWorker(workerID))

	out := factoryToolOK(t, f.srv, f.token, factoryToolTranscript, map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "turns": 2,
	})
	if out["state"] != transcriptParked || out["worker"] != workerID {
		t.Fatalf("transcript = %v, want the parked worker's", out)
	}
	stack := transcriptStack(t, out)
	roots := stack["roots"].([]any)
	if len(roots) != 2 || roots[0] != "turn:5" || roots[1] != "turn:6" {
		t.Fatalf("roots = %v, want the last two turns", roots)
	}
	nodes := stack["nodes"].([]any)
	if len(nodes) != 4 {
		t.Fatalf("nodes = %d, want the two turns' four nodes: %v", len(nodes), nodes)
	}
	for _, node := range nodes {
		entry := node.(map[string]any)
		if id, _ := entry["id"].(string); id == "turn:1" || id == "step:1" {
			t.Fatalf("the tail carries a dropped turn: %v", entry)
		}
	}
}

func TestFactoryTranscriptIsBounded(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.createDraft(t, f.clientID, f.handoff("transcript-bound"))
	sessionID := "sess-" + item.ID
	// One long turn: the bound has to cut inside it, and what it keeps has to
	// be the newest end, never half a document.
	stack := contract.StackSnapshot{SessionID: sessionID, Rev: 1, Roots: []string{"turn:1"}}
	stack.Nodes = append(stack.Nodes, contract.WireNode{ID: "turn:1", Kind: "turn"})
	for n := 0; n < 40; n++ {
		stack.Nodes = append(stack.Nodes, contract.WireNode{
			ID: fmt.Sprintf("step:%d", n), Kind: "step", Parent: "turn:1",
			Message: &contract.WireMessage{Content: strings.Repeat("x", 900)},
		})
	}
	raw, err := json.Marshal(stack)
	if err != nil {
		t.Fatal(err)
	}
	workerID := f.withParkedWorker(t, item.ID, sessionID, raw)
	item = f.seedItem(t, "transcript-bound-worker", withWorker(workerID))

	out := factoryToolOK(t, f.srv, f.token, factoryToolTranscript, map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "turns": 20,
	})
	tail, err := json.Marshal(transcriptStack(t, out))
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) > factoryToolTranscriptBytes {
		t.Fatalf("the tail is %d bytes, over the %d byte bound", len(tail), factoryToolTranscriptBytes)
	}
	if len(tail) == 0 {
		t.Fatal("the tail was cut to nothing")
	}
	// What survives is the newest end of the one turn that remains: its root
	// with the newest of its steps, never a step whose turn was dropped.
	got := transcriptStack(t, out)
	assertTranscriptPlaceable(t, got)
	if roots := got["roots"].([]any); len(roots) != 1 || roots[0] != "turn:1" {
		t.Fatalf("roots = %v, want the one turn the bound could not drop", roots)
	}
	nodes := got["nodes"].([]any)
	if len(nodes) < 2 {
		t.Fatalf("nodes = %d, want the root and the newest steps it kept: %v", len(nodes), nodes)
	}
	if last := nodes[len(nodes)-1].(map[string]any); last["id"] != "step:39" {
		t.Fatalf("the tail ends at %v, want the newest step", last["id"])
	}
}

func TestFactoryTranscriptParentsFormKeepsItsSteps(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.createDraft(t, f.clientID, f.handoff("transcript-parents"))
	sessionID := "sess-" + item.ID
	// A stack that names each node's parent and never its children. Dropping
	// the oldest turn must not discard the steps of the turns that stay: they
	// hang from their root, and a walk that follows only children would lose
	// every one of them.
	stack := contract.StackSnapshot{SessionID: sessionID, Rev: 1}
	for turn := 1; turn <= 3; turn++ {
		root := fmt.Sprintf("turn:%d", turn)
		stack.Roots = append(stack.Roots, root)
		stack.Nodes = append(stack.Nodes, contract.WireNode{ID: root, Kind: "turn"})
		for step := 0; step < 2; step++ {
			stack.Nodes = append(stack.Nodes, contract.WireNode{
				ID: fmt.Sprintf("step:%d:%d", turn, step), Kind: "step", Parent: root,
				Message: &contract.WireMessage{Content: strings.Repeat("x", 3000)},
			})
		}
	}
	raw, err := json.Marshal(stack)
	if err != nil {
		t.Fatal(err)
	}
	workerID := f.withParkedWorker(t, item.ID, sessionID, raw)
	item = f.seedItem(t, "transcript-parents-worker", withWorker(workerID))

	out := factoryToolOK(t, f.srv, f.token, factoryToolTranscript, map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "turns": 20,
	})
	tail := transcriptStack(t, out)
	assertTranscriptPlaceable(t, tail)
	// The first turn is over the bound's budget, so it goes whole and the two
	// turns that remain keep both of their steps.
	roots := tail["roots"].([]any)
	if len(roots) != 2 || roots[0] != "turn:2" || roots[1] != "turn:3" {
		t.Fatalf("roots = %v, want the two newest turns", roots)
	}
	if nodes := tail["nodes"].([]any); len(nodes) != 6 {
		t.Fatalf("nodes = %d, want both turns' roots and four steps: %v", len(nodes), nodes)
	}
}

func TestFactoryTranscriptWithoutAWorker(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.seedItem(t, "transcript-none", func(dst *FactoryItem) error {
		dst.State = "draft"
		return nil
	})
	reply, out := runFactoryTool(t, f.srv, f.token, factoryToolTranscript, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
	})
	if reply.IsError {
		t.Fatalf("an item with no worker answered a failure: %v", out)
	}
	if out["note"] != "this item has no worker" {
		t.Fatalf("answer = %v, want the sentence that says there is nothing to read", out)
	}
	if _, ok := out["stack"]; ok {
		t.Fatalf("an item with no worker answered a stack: %v", out)
	}
}

// pinnedReadFixture is the fixture with the factory's clock pinned, so a read
// that derives a window answers the same instant twice.
func pinnedReadFixture(t *testing.T) (*mcpFactoryToolFixture, time.Time) {
	t.Helper()
	f := newMCPFactoryToolFixture(t, fullGrant())
	pinned := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	api, ok := f.api.(*factoryAPI)
	if !ok || api.controller == nil {
		t.Fatalf("the fixture's factory API is %T, want one with a controller", f.api)
	}
	api.controller.now = func() time.Time { return pinned }
	return f, pinned
}

// timelineAnswer asks the tool for one item's timeline and decodes it.
func timelineAnswer(t *testing.T, f *mcpFactoryToolFixture, args map[string]any) contract.FactoryTimeline {
	t.Helper()
	out := factoryToolOK(t, f.srv, f.token, factoryToolTimeline, args)
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var tl contract.FactoryTimeline
	if err := json.Unmarshal(raw, &tl); err != nil {
		t.Fatalf("decode timeline answer: %v\n%s", err, raw)
	}
	return tl
}

func TestFactoryTimelineDefaultsToTwelveHours(t *testing.T) {
	f, pinned := pinnedReadFixture(t)
	item := f.seedItem(t, "timeline-default", func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.ApprovedAt = pinned.Add(-3 * time.Hour)
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "completed", WorkerRole: "implementer",
			Round: 1, CreatedAt: pinned.Add(-2 * time.Hour),
		}}
		dst.History = []FactoryEvent{{At: pinned.Add(-time.Hour), Kind: "effect_completed", Message: "done", EffectID: "effect-implement"}}
		return nil
	})

	tl := timelineAnswer(t, f, map[string]any{"projectId": f.projectID, "itemId": item.ID})
	if !tl.Until.Equal(pinned) {
		t.Fatalf("until = %s, want the controller's own now %s", tl.Until, pinned)
	}
	if !tl.Since.Equal(pinned.Add(-factoryTimelineDefaultWindow)) {
		t.Fatalf("since = %s, want the default window", tl.Since)
	}
	if tl.ItemID != item.ID {
		t.Fatalf("timeline names %q, want the item", tl.ItemID)
	}
}

func TestFactoryTimelineRefusesMoreThanThreeDays(t *testing.T) {
	f, pinned := pinnedReadFixture(t)
	item := f.seedItem(t, "timeline-older", nil)

	// A caller may not read further back than the route serves: the answer is
	// held to the window rather than reaching past it.
	tl := timelineAnswer(t, f, map[string]any{
		"projectId": f.projectID, "itemId": item.ID,
		"since": pinned.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
	})
	if !tl.Since.Equal(pinned.Add(-factoryTimelineMaxWindow)) {
		t.Fatalf("since = %s, want the window held to %s back", tl.Since, factoryTimelineMaxWindow)
	}

	code := factoryToolErrorCode(t, f.srv, f.token, factoryToolTimeline, map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "since": "yesterday",
	})
	if code != factoryCodeInvalidInput {
		t.Fatalf("an unparsable since answered %q, want %q", code, factoryCodeInvalidInput)
	}
}

func TestFactoryTimelineMatchesTheRoute(t *testing.T) {
	f, pinned := pinnedReadFixture(t)
	item := f.seedItem(t, "timeline-route", func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.ApprovedAt = pinned.Add(-4 * time.Hour)
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "completed", WorkerRole: "implementer",
			Round: 1, CreatedAt: pinned.Add(-3 * time.Hour),
		}}
		dst.History = []FactoryEvent{{At: pinned.Add(-2 * time.Hour), Kind: "effect_completed", Message: "done", EffectID: "effect-implement"}}
		return nil
	})
	since := pinned.Add(-6 * time.Hour).Format(time.RFC3339)

	resp := doReq(t, f.srv, "GET", "/api/factory/items/"+item.ID+"/timeline?since="+since, nil, nil)
	if resp.Code != 200 {
		t.Fatalf("timeline route answered %d %s", resp.Code, resp.Body.String())
	}
	var served contract.FactoryTimeline
	if err := json.Unmarshal(resp.Body.Bytes(), &served); err != nil {
		t.Fatalf("decode the route's timeline: %v", err)
	}
	answer := timelineAnswer(t, f, map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "since": since,
	})
	if !reflect.DeepEqual(served, answer) {
		t.Fatalf("the tool answered %+v, the route %+v", answer, served)
	}
}
