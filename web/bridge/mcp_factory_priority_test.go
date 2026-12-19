package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// priorityArgs is a factory_set_priority argument object for this fixture's
// project: one tier for the whole call and the items it moves, each at the
// version the caller read it at.
func (f *mcpFactoryToolFixture) priorityArgs(requestID, priority string, items ...map[string]any) map[string]any {
	return map[string]any{
		"projectId": f.projectID, "requestId": requestID,
		"priority": priority, "items": items,
	}
}

// versionedItem is one item of a batch call and the version the caller read it
// at.
func versionedItem(itemID string, version uint64) map[string]any {
	return map[string]any{"itemId": itemID, "expectedVersion": version}
}

// priorityOfItem answers one item of a factory_set_priority answer by id.
func priorityItemView(t *testing.T, value map[string]any, itemID string) map[string]any {
	t.Helper()
	raw, _ := value["items"].([]any)
	for _, entry := range raw {
		item, _ := entry.(map[string]any)
		if item["itemId"] == itemID {
			return item
		}
	}
	t.Fatalf("the answer names no item %s: %v", itemID, value)
	return nil
}

// TestMCPSetPriorityMovesSingleAndBatch: one item and a whole selection move
// into one tier with one call, and a group of items keeps its relative queue
// order (queue priority design D5, D7).
func TestMCPSetPriorityMovesSingleAndBatch(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	first, firstVersion := f.queuedItem(t, "priority-one")
	second, secondVersion := f.queuedItem(t, "priority-two")
	third, thirdVersion := f.queuedItem(t, "priority-three")

	single := factoryToolOK(t, f.srv, f.token, factoryToolSetPriority,
		f.priorityArgs("priority-single", "high", versionedItem(first, firstVersion)))
	if single["projectId"] != f.projectID || single["priority"] != "high" {
		t.Fatalf("the move answered %v", single)
	}
	items, ok := single["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("the move answered %d items, want one: %v", len(items), single)
	}
	item := items[0].(map[string]any)
	if item["itemId"] != first || item["priority"] != "high" || item["effectivePriority"] != "high" {
		t.Fatalf("the moved item = %v, want %s at high", item, first)
	}
	if item["state"] != "queued" {
		t.Fatalf("the moved item's state = %v, want queued", item["state"])
	}
	if value, ok := item["inheritedFrom"]; ok {
		t.Fatalf("an item with no dependent reported inheritedFrom %v", value)
	}
	stored, err := f.store.Get(first)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Priority != "high" {
		t.Fatalf("the stored item carries priority %q, want high", stored.Priority)
	}

	// A batch names its items in any order and keeps their relative queue
	// order: the second was ahead of the third, so it stays ahead.
	batch := factoryToolOK(t, f.srv, f.token, factoryToolSetPriority,
		f.priorityArgs("priority-batch", "low", versionedItem(third, thirdVersion), versionedItem(second, secondVersion)))
	if batch["priority"] != "low" {
		t.Fatalf("the batch answered tier %v, want low", batch["priority"])
	}
	if items, _ := batch["items"].([]any); len(items) != 2 {
		t.Fatalf("the batch answered %d items, want two: %v", len(items), batch)
	}
	for at, want := range []string{third, second} {
		moved, _ := batch["items"].([]any)[at].(map[string]any)
		if moved["itemId"] != want || moved["priority"] != "low" || moved["effectivePriority"] != "low" {
			t.Fatalf("batch item %d = %v, want %s at low", at, moved, want)
		}
	}
	rankedSecond, err := f.store.Get(second)
	if err != nil {
		t.Fatal(err)
	}
	rankedThird, err := f.store.Get(third)
	if err != nil {
		t.Fatal(err)
	}
	if rankedSecond.Priority != "low" || rankedThird.Priority != "low" {
		t.Fatalf("the batch left %q and %q, want low", rankedSecond.Priority, rankedThird.Priority)
	}
	if !factoryRankLess(rankedSecond, rankedThird) {
		t.Fatalf("the batch reversed the items' order: %q is no longer before %q", rankedSecond.Rank, rankedThird.Rank)
	}
	// The item that moved alone kept its tier through the batch.
	kept, err := f.store.Get(first)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Priority != "high" {
		t.Fatalf("the batch changed the item it did not name to %q", kept.Priority)
	}
}

// TestMCPSetPriorityRequiresEditDraft: the tool needs editDraft, on every
// repository the items name, and a built-in Marshal session follows the access
// its project defaults and session override resolve to (queue priority design
// D7).
func TestMCPSetPriorityRequiresEditDraft(t *testing.T) {
	t.Run("external client without editDraft", func(t *testing.T) {
		f := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{
			Read: true, CreateDraft: true, ApproveAndQueue: true,
			ApprovalAuthority: factoryAuthorityUserDirected,
		})
		id, version := f.queuedItem(t, "priority-denied")
		before, err := f.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolSetPriority,
			f.priorityArgs("priority-denied-move", "high", versionedItem(id, version))); code != factoryCodeNotFound {
			t.Fatalf("factory_set_priority without editDraft = %q, want %q", code, factoryCodeNotFound)
		}
		untouched, err := f.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if untouched.Priority != "" || untouched.Version != before.Version {
			t.Fatalf("a denied move wrote priority %q at version %d", untouched.Priority, untouched.Version)
		}
	})

	t.Run("built-in Marshal session", func(t *testing.T) {
		yes, no := true, false
		access := func(editDraft *bool) MarshalFactoryAccess {
			return MarshalFactoryAccess{
				Read: &yes, CreateDraft: &yes, EditDraft: editDraft,
				ApproveAndQueue: &yes, ApprovalAuthority: authority(factoryAuthorityUserDirected),
			}
		}
		fx := newMarshalUserDirectionFixture(t, access(&no))
		enrollBuiltin(t, fx)
		draft := fx.createMarshalDraft(t, "priority-builtin")
		args := map[string]any{
			"projectId": fx.projectID, "requestId": "priority-builtin-move",
			"priority": "high", "items": []map[string]any{versionedItem(draft.ID, draft.Version)},
		}
		reply, value := fx.callBuiltin(t, "", factoryToolSetPriority, args)
		if !reply.IsError {
			t.Fatalf("a built-in session without editDraft moved priority: %v", value)
		}
		if value["code"] != factoryCodeDenied {
			t.Fatalf("a refused built-in move = %v, want %q", value["code"], factoryCodeDenied)
		}
		untouched, err := fx.store.Get(draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		if untouched.Priority != "" || untouched.Version != draft.Version {
			t.Fatalf("a denied built-in move wrote priority %q at version %d", untouched.Priority, untouched.Version)
		}

		// The project default grants editDraft: the same call now succeeds
		// and journals the session's provenance.
		fx.setProjectAccess(t, access(&yes))
		out, moved := fx.callBuiltin(t, "", factoryToolSetPriority, args)
		if out.IsError {
			t.Fatalf("a built-in session with editDraft was refused: %v", moved)
		}
		stored, err := fx.store.Get(draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Priority != "high" {
			t.Fatalf("the built-in move stored priority %q, want high", stored.Priority)
		}
		last := stored.History[len(stored.History)-1]
		if last.Kind != "priority_changed" || last.Provenance == nil {
			t.Fatalf("the built-in move's entry is %+v", last)
		}
		if p := *last.Provenance; p.SessionID != fx.binding.SessionID || p.InstanceID != fx.binding.InstanceID {
			t.Fatalf("the built-in move's provenance = %+v", p)
		}
	})
}

// authority is the approval authority one built-in access names.
func authority(a string) *string { return &a }

// TestMCPSetPriorityRefusesAnotherProjectItem: another project's item answers
// not_found, never revealing that it exists, and the whole batch it names is
// refused with it (queue priority design D7).
func TestMCPSetPriorityRefusesAnotherProjectItem(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	otherRoot := t.TempDir()
	if err := f.fleet.ws.AddProject(otherRoot); err != nil {
		t.Fatal(err)
	}
	foreign, err := f.store.Create(FactoryCreate{
		RequestID: "priority-other-project", Title: "other project work", Plan: "plan", Spec: "spec",
		Config: FactoryConfig{RepoID: "repo-1", ProjectRoot: otherRoot, TargetBranch: "main", Native: true},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	mine, version := f.queuedItem(t, "priority-mine")
	before, err := f.store.Get(mine)
	if err != nil {
		t.Fatal(err)
	}

	// One call naming this project's item and another project's item is
	// refused whole: neither moves.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolSetPriority,
		f.priorityArgs("priority-foreign-batch", "urgent",
			versionedItem(mine, version), versionedItem(foreign.ID, foreign.Version))); code != factoryCodeNotFound {
		t.Fatalf("a priority move naming another project's item = %q, want %q", code, factoryCodeNotFound)
	}
	after, err := f.store.Get(mine)
	if err != nil {
		t.Fatal(err)
	}
	if after.Priority != before.Priority || after.Version != before.Version {
		t.Fatalf("a refused batch changed this project's item: priority %q at version %d", after.Priority, after.Version)
	}
	untouched, err := f.store.Get(foreign.ID)
	if err != nil {
		t.Fatal(err)
	}
	if untouched.Priority != "" || untouched.Version != foreign.Version {
		t.Fatalf("a refused batch wrote to another project's item: priority %q at version %d", untouched.Priority, untouched.Version)
	}
}

// TestMCPSetPriorityRefusesStaleVersionAtomically: a stale expectedVersion
// refuses the whole batch before any item moves, and nothing is written (queue
// priority design D5).
func TestMCPSetPriorityRefusesStaleVersionAtomically(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	moved, movedVersion := f.queuedItem(t, "priority-stale-one")
	stale, staleVersion := f.queuedItem(t, "priority-stale-two")
	if staleVersion < 2 {
		t.Fatalf("a queued item is at version %d, want at least 2", staleVersion)
	}
	before, err := f.store.Get(moved)
	if err != nil {
		t.Fatal(err)
	}
	lines := f.journalLines(t)

	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolSetPriority,
		f.priorityArgs("priority-stale", "urgent",
			versionedItem(moved, movedVersion), versionedItem(stale, staleVersion-1))); code != factoryCodeConflict {
		t.Fatalf("a stale expectedVersion in a priority batch = %q, want %q", code, factoryCodeConflict)
	}
	if f.journalLines(t) != lines {
		t.Fatal("a refused priority batch appended to the journal")
	}
	after, err := f.store.Get(moved)
	if err != nil {
		t.Fatal(err)
	}
	if after.Priority != before.Priority || after.Version != before.Version {
		t.Fatalf("a refused batch changed the item before the stale one: priority %q at version %d", after.Priority, after.Version)
	}
	untouched, err := f.store.Get(stale)
	if err != nil {
		t.Fatal(err)
	}
	if untouched.Priority != "" || untouched.Version != staleVersion {
		t.Fatalf("a refused batch changed the stale item: priority %q at version %d", untouched.Priority, untouched.Version)
	}
}

// TestMCPSetPriorityReplaysRepeatedRequest: the call's requestId identifies
// the whole batch, so a repeat after a lost response answers the items the
// first call moved and writes nothing more (queue priority design D5, D7).
func TestMCPSetPriorityReplaysRepeatedRequest(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	id, version := f.queuedItem(t, "priority-replay")
	args := f.priorityArgs("priority-replay-move", "urgent", versionedItem(id, version))

	first := factoryToolOK(t, f.srv, f.token, factoryToolSetPriority, args)
	lines := f.journalLines(t)
	second := factoryToolOK(t, f.srv, f.token, factoryToolSetPriority, args)
	if f.journalLines(t) != lines {
		t.Fatal("a repeated priority request appended to the journal")
	}
	firstItem := priorityItemView(t, first, id)
	secondItem := priorityItemView(t, second, id)
	if firstItem["version"] != secondItem["version"] || firstItem["priority"] != secondItem["priority"] {
		t.Fatalf("a repeat answered %v, want the item the first call moved: %v", secondItem, firstItem)
	}
	stored, err := f.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, event := range stored.History {
		if event.Kind == "priority_changed" {
			changed++
		}
	}
	if changed != 1 {
		t.Fatalf("the item carries %d priority_changed entries, want one", changed)
	}
	if stored.Priority != "urgent" {
		t.Fatalf("the repeated call left priority %q, want urgent", stored.Priority)
	}
}

// TestMCPSetPriorityRefusesTerminalItems: an item in an ending state holds no
// place in the queue for a priority decision, so setting one is refused with a
// conflict and nothing is written (queue priority design D5, D7).
func TestMCPSetPriorityRefusesTerminalItems(t *testing.T) {
	for _, state := range []string{"stopped", "closed", "discarded"} {
		t.Run(state, func(t *testing.T) {
			f := newMCPFactoryToolFixture(t, fullGrant())
			created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("priority-"+state))
			id, _ := created["itemId"].(string)
			item, err := f.store.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.Update(id, "seed-"+state, item.Version,
				json.RawMessage(`{"seed":"`+state+`"}`), func(dst *FactoryItem) error {
					dst.State = state
					return nil
				}, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			seeded, err := f.store.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			lines := f.journalLines(t)

			reply, value := runFactoryTool(t, f.srv, f.token, factoryToolSetPriority,
				f.priorityArgs("priority-"+state+"-move", "high", versionedItem(id, seeded.Version)))
			if !reply.IsError {
				t.Fatalf("a %s item took a new priority: %v", state, value)
			}
			if code, _ := value["code"].(string); code != factoryCodeInvalidInput {
				t.Fatalf("a %s item's priority move = %q, want %q", state, code, factoryCodeInvalidInput)
			}
			message, _ := value["message"].(string)
			if !strings.Contains(message, state) {
				t.Fatalf("the refusal answered %q, want the state it names", message)
			}
			if f.journalLines(t) != lines {
				t.Fatal("a refused priority move appended to the journal")
			}
			untouched, err := f.store.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if untouched.Priority != "" || untouched.Version != seeded.Version {
				t.Fatalf("a refused move changed the %s item: priority %q at version %d", state, untouched.Priority, untouched.Version)
			}
		})
	}
}

// TestMCPSetPriorityReportsInheritedEffectivePriority: lowering an item's own
// tier below the floor a dependent gives it succeeds — the item records its own
// tier — and the answer reports the higher effective tier and the root donor
// that raises it (queue priority design D2, D4, D7).
func TestMCPSetPriorityReportsInheritedEffectivePriority(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	// The needed item sits at normal until a dependent wants it sooner.
	needed := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("priority-needed"))
	neededID, _ := needed["itemId"].(string)
	factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue,
		f.approve(neededID, "priority-needed-approve", 1, factoryAuthorityUserDirected))

	dependentArgs := f.proposal("priority-dependent")
	dependentArgs["priority"] = "urgent"
	dependentArgs["needs"] = []string{neededID}
	dependent := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, dependentArgs)
	dependentID, _ := dependent["itemId"].(string)
	factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue,
		f.approve(dependentID, "priority-dependent-approve", 1, factoryAuthorityUserDirected))

	neededNow, err := f.store.Get(neededID)
	if err != nil {
		t.Fatal(err)
	}
	moved := factoryToolOK(t, f.srv, f.token, factoryToolSetPriority,
		f.priorityArgs("priority-inherited-lower", "low", versionedItem(neededID, neededNow.Version)))
	if moved["priority"] != "low" {
		t.Fatalf("the move answered tier %v, want low", moved["priority"])
	}
	item := priorityItemView(t, moved, neededID)
	if item["priority"] != "low" {
		t.Fatalf("the item's own priority = %v, want low", item["priority"])
	}
	if item["effectivePriority"] != "urgent" {
		t.Fatalf("the item's effective priority = %v, want urgent from the dependent that needs it", item["effectivePriority"])
	}
	if item["inheritedFrom"] != dependentID {
		t.Fatalf("the item's inheritedFrom = %v, want %s", item["inheritedFrom"], dependentID)
	}
	stored, err := f.store.Get(neededID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Priority != "low" {
		t.Fatalf("the lowered item's own tier is %q, want low", stored.Priority)
	}
}

// TestMCPQueueResponsesReportPriority: every read and queue edit reports an
// item's own tier, the effective tier the scheduler uses and the root donor
// that raises it — the queue, the status, the list, the item, and the rank and
// set_edges answers all agree (queue priority design D2, D4, D7).
func TestMCPQueueResponsesReportPriority(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	// The needed item sits at normal until an urgent dependent wants it sooner.
	needed := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("reads-needed"))
	neededID, _ := needed["itemId"].(string)
	factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue,
		f.approve(neededID, "reads-needed-approve", 1, factoryAuthorityUserDirected))

	urgentArgs := f.proposal("reads-urgent")
	urgentArgs["priority"] = "urgent"
	urgentArgs["needs"] = []string{neededID}
	urgent := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, urgentArgs)
	urgentID, _ := urgent["itemId"].(string)
	factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue,
		f.approve(urgentID, "reads-urgent-approve", 1, factoryAuthorityUserDirected))

	lowArgs := f.proposal("reads-low")
	lowArgs["priority"] = "low"
	low := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, lowArgs)
	lowID, _ := low["itemId"].(string)
	factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue,
		f.approve(lowID, "reads-low-approve", 1, factoryAuthorityUserDirected))

	checkPriority := func(source string, item map[string]any, wantPriority, wantEffective, wantDonor string) {
		t.Helper()
		if item["priority"] != wantPriority || item["effectivePriority"] != wantEffective {
			t.Fatalf("%s: priority %v and effectivePriority %v, want %s and %s",
				source, item["priority"], item["effectivePriority"], wantPriority, wantEffective)
		}
		if wantDonor == "" {
			if value, ok := item["inheritedFrom"]; ok {
				t.Fatalf("%s: inheritedFrom = %v, want it absent", source, value)
			}
		} else if item["inheritedFrom"] != wantDonor {
			t.Fatalf("%s: inheritedFrom = %v, want %s", source, item["inheritedFrom"], wantDonor)
		}
	}

	// The queue orders by the effective tier and names the donor.
	queue := f.readQueue(t)
	checkPriority("factory_queue needed", queueEntry(t, queue, neededID), "normal", "urgent", urgentID)
	checkPriority("factory_queue urgent", queueEntry(t, queue, urgentID), "urgent", "urgent", "")
	checkPriority("factory_queue low", queueEntry(t, queue, lowID), "low", "low", "")

	// The status answers the same facts from the item's served status.
	status := factoryToolOK(t, f.srv, f.token, factoryToolStatus, map[string]any{"projectId": f.projectID, "itemId": neededID})
	statuses, _ := status["items"].([]any)
	if len(statuses) != 1 {
		t.Fatalf("factory_status answered %v, want one item", status)
	}
	checkPriority("factory_status", statuses[0].(map[string]any), "normal", "urgent", urgentID)

	// The list reports them on the summary rows.
	list := factoryToolOK(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": f.projectID})
	summaries := factoryToolSummaries(t, list)
	checkPriority("factory_list needed", summaries[neededID], "normal", "urgent", urgentID)
	checkPriority("factory_list urgent", summaries[urgentID], "urgent", "urgent", "")
	checkPriority("factory_list low", summaries[lowID], "low", "low", "")

	// The item's detail reports them too.
	detail := factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": neededID})
	checkPriority("factory_get", detail, "normal", "urgent", urgentID)

	// Dragging an item below its inherited floor is refused and names the
	// donor, so the drag never stores a tier the scheduler overrides.
	neededNow, err := f.store.Get(neededID)
	if err != nil {
		t.Fatal(err)
	}
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolRank, map[string]any{
		"projectId": f.projectID, "itemId": neededID, "requestId": "reads-rank-floor",
		"expectedVersion": neededNow.Version, "before": lowID,
	})
	if !reply.IsError {
		t.Fatalf("a drag below the inherited floor was accepted: %v", value)
	}
	message, _ := value["message"].(string)
	if !strings.Contains(message, "inherits urgent priority from "+urgentID) {
		t.Fatalf("a refused drag answered %q, want the root donor named", message)
	}
	untouched, err := f.store.Get(neededID)
	if err != nil {
		t.Fatal(err)
	}
	if untouched.Priority != "" || untouched.Version != neededNow.Version {
		t.Fatalf("a refused drag changed the item: priority %q at version %d", untouched.Priority, untouched.Version)
	}

	// A drag across tiers adopts the neighbour's tier, and the rank answer
	// reports the tier it moved to.
	lowNow, err := f.store.Get(lowID)
	if err != nil {
		t.Fatal(err)
	}
	ranked := factoryToolOK(t, f.srv, f.token, factoryToolRank, map[string]any{
		"projectId": f.projectID, "itemId": lowID, "requestId": "reads-rank-tier",
		"expectedVersion": lowNow.Version, "before": urgentID,
	})
	checkPriority("factory_rank cross-tier", ranked, "urgent", "urgent", "")
	storedLow, err := f.store.Get(lowID)
	if err != nil {
		t.Fatal(err)
	}
	if storedLow.Priority != "urgent" {
		t.Fatalf("a cross-tier drag stored priority %q, want urgent", storedLow.Priority)
	}

	// set_edges on an item a dependent still holds up reports the tier the
	// scheduler uses and the donor, computed from the journal the edit
	// committed rather than echoed from the item it touched.
	neededNow, err = f.store.Get(neededID)
	if err != nil {
		t.Fatal(err)
	}
	edges := factoryToolOK(t, f.srv, f.token, factoryToolSetEdges, map[string]any{
		"projectId": f.projectID, "itemId": neededID, "requestId": "reads-edges-inherited",
		"expectedVersion": neededNow.Version, "notAlongside": []string{lowID},
	})
	checkPriority("factory_set_edges on an inherited item", edges, "normal", "urgent", urgentID)
}

// factoryToolSummaries reads a factory_list answer's rows by item id.
func factoryToolSummaries(t *testing.T, value map[string]any) map[string]map[string]any {
	t.Helper()
	raw, ok := value["items"].([]any)
	if !ok {
		t.Fatalf("factory_list answered no items: %v", value)
	}
	out := make(map[string]map[string]any, len(raw))
	for _, entry := range raw {
		summary, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("a list summary is not an object: %v", entry)
		}
		id, _ := summary["itemId"].(string)
		if id == "" {
			t.Fatalf("a list summary carries no itemId: %v", summary)
		}
		out[id] = summary
	}
	return out
}
