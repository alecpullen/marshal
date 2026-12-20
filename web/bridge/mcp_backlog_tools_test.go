package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// backlogGrant is fullGrant() with the backlog capability on: the grant an
// operator writes once the Studio's access editor offers it (plan 5), and the
// one these tests drive the backlog tools with.
func backlogGrant() MCPFactoryProjectGrant {
	g := fullGrant()
	g.Backlog = true
	return g
}

// backlogAddBody is one factory_backlog_add argument object for this fixture.
func backlogAddBody(projectID, requestID, title string) map[string]any {
	return map[string]any{
		"projectId": projectID, "requestId": requestID,
		"title": title, "notes": "notes for " + title,
		"tags":  []string{"queue"},
		"links": []map[string]any{{"kind": backlogLinkIssue, "ref": "#12", "title": "the issue"}},
	}
}

// backlogEntryID reads the entry id a backlog tool answered with.
func backlogEntryID(t *testing.T, value map[string]any) string {
	t.Helper()
	entry, ok := value["entry"].(map[string]any)
	if !ok {
		t.Fatalf("the result carries no entry: %v", value)
	}
	id, _ := entry["entryId"].(string)
	if id == "" {
		t.Fatalf("the entry carries no id: %v", entry)
	}
	return id
}

// TestMCPBacklogNeedsItsCapability: the backlog capability is its own, so a
// client holding every other capability is told nothing about the project's
// entries — and granting it is what changes that answer.
func TestMCPBacklogNeedsItsCapability(t *testing.T) {
	// fullGrant holds read, createDraft, editDraft, answerQuestion and
	// approveAndQueue, and no backlog.
	f := newMCPFactoryToolFixture(t, fullGrant())

	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{factoryToolBacklogList, map[string]any{"projectId": f.projectID}},
		{factoryToolBacklogAdd, backlogAddBody(f.projectID, "cap-add-1", "Ship it")},
		{factoryToolBacklogUpdate, map[string]any{
			"projectId": f.projectID, "entryId": "not-an-entry",
			"requestId": "cap-update-1", "expectedVersion": 1,
		}},
	} {
		if code := factoryToolErrorCode(t, f.srv, f.token, call.tool, call.args); code != factoryCodeNotFound {
			t.Fatalf("%s without the backlog capability = %q, want %q", call.tool, code, factoryCodeNotFound)
		}
	}
	// A refusal writes nothing: the store still holds no entries.
	store := f.fleet.backlogStore()
	if store == nil {
		t.Fatal("the fixture's bridge opened no backlog store")
	}
	if entries, err := store.List(f.root); err != nil || len(entries) != 0 {
		t.Fatalf("a refused backlog write left %d entries (err %v)", len(entries), err)
	}

	// The very same calls are answered once the grant carries backlog.
	if err := f.restoreGrant(backlogGrant()); err != nil {
		t.Fatalf("grant backlog: %v", err)
	}
	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "cap-add-2", "Ship it"))
	if id := backlogEntryID(t, added); id == "" {
		t.Fatal("the granted add answered no entry")
	}
	listed := factoryToolOK(t, f.srv, f.token, factoryToolBacklogList, map[string]any{"projectId": f.projectID})
	if entries, _ := listed["entries"].([]any); len(entries) != 1 {
		t.Fatalf("the granted list answered %d entries, want the one just added", len(entries))
	}
}

// TestMCPBacklogAddRecordsTheClient: an entry says who asked for the work, and
// the source is the authenticated client — never an argument, and never a
// host path the client is not meant to see.
func TestMCPBacklogAddRecordsTheClient(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	value := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "source-1", "Ship it"))
	id := backlogEntryID(t, value)

	stored, err := f.fleet.backlogStore().Get(id)
	if err != nil {
		t.Fatalf("read the stored entry: %v", err)
	}
	if stored.Source.Kind != backlogSourceClient || stored.Source.ClientID != f.clientID {
		t.Fatalf("entry source = %+v, want the calling client %q", stored.Source, f.clientID)
	}
	// The client's view names no project root: that is a host path, and the
	// tools report none of them.
	entry := value["entry"].(map[string]any)
	if _, ok := entry["projectRoot"]; ok {
		t.Fatalf("the tool result disclosed the project root: %v", entry)
	}
	if entry["source"].(map[string]any)["clientId"] != f.clientID {
		t.Fatalf("the result attributes the entry to %v, want %q", entry["source"], f.clientID)
	}
}

// TestMCPBacklogCannotDelete: there is no delete tool, the state a client may
// set is open or dropped, and a refused edit leaves the entry as it was.
func TestMCPBacklogCannotDelete(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	// No backlog tool deletes, and the surface is what a client compiles
	// against: it names no delete of any kind.
	for _, definition := range factoryMCPToolDefinitions() {
		name, _ := definition["name"].(string)
		if bytes.Contains([]byte(name), []byte("backlog")) && bytes.Contains([]byte(name), []byte("delete")) {
			t.Fatalf("the tool surface offers %q", name)
		}
	}
	// An unknown tool name is a protocol error, not a domain answer.
	if _, _, err := callFactoryTool(f.srv, f.token, "factory_backlog_delete",
		map[string]any{"projectId": f.projectID, "entryId": "anything"}); err == nil {
		t.Fatal("factory_backlog_delete was served")
	}

	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "nodelete-1", "Keep me"))
	id := backlogEntryID(t, added)
	before, err := f.fleet.backlogStore().Get(id)
	if err != nil {
		t.Fatal(err)
	}

	// A state that would be a deletion, a start or a completion is refused:
	// update moves an entry between open and dropped and nothing else.
	for _, state := range []string{backlogDeleted, backlogStarted, backlogDone} {
		code := factoryToolErrorCode(t, f.srv, f.token, factoryToolBacklogUpdate, map[string]any{
			"projectId": f.projectID, "entryId": id, "requestId": "nodelete-" + state,
			"expectedVersion": before.Version, "state": state,
		})
		if code != factoryCodeInvalidInput {
			t.Fatalf("update to %q = %q, want %q", state, code, factoryCodeInvalidInput)
		}
	}
	after, err := f.fleet.backlogStore().Get(id)
	if err != nil {
		t.Fatalf("read the entry after the refused edits: %v", err)
	}
	if after.State != backlogOpen || after.Version != before.Version || after.Title != before.Title {
		t.Fatalf("a refused delete changed the entry: before %+v, after %+v", before, after)
	}

	// Dropping and reopening are the two states the tool does set.
	dropped := factoryToolOK(t, f.srv, f.token, factoryToolBacklogUpdate, map[string]any{
		"projectId": f.projectID, "entryId": id, "requestId": "nodelete-drop",
		"expectedVersion": before.Version, "state": backlogDropped,
	})
	if dropped["entry"].(map[string]any)["state"] != backlogDropped {
		t.Fatalf("drop answered %v, want %q", dropped["entry"], backlogDropped)
	}
}

// TestMCPCreateDraftStartsAnEntry: a draft created from an entry marks the
// entry started with the item it became, and the item carries the entry it
// came from, in one request.
func TestMCPCreateDraftStartsAnEntry(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "start-1", "Ship it"))
	entryID := backlogEntryID(t, added)

	args := f.proposal("start-draft-1")
	args["backlogEntryId"] = entryID
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, args)
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("the create answered no item: %v", created)
	}

	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatalf("read the created item: %v", err)
	}
	if item.BacklogEntryID != entryID {
		t.Fatalf("item backlog entry = %q, want %q", item.BacklogEntryID, entryID)
	}
	entry, err := f.fleet.backlogStore().Get(entryID)
	if err != nil {
		t.Fatalf("read the started entry: %v", err)
	}
	if entry.State != backlogStarted {
		t.Fatalf("entry state = %q, want %q", entry.State, backlogStarted)
	}
	if entry.Started == nil || entry.Started.ItemID != itemID {
		t.Fatalf("entry start record = %+v, want the item %q", entry.Started, itemID)
	}
}

// TestMCPCreateDraftStartsAnEntryWithoutTheBacklogCapability is the plan's
// deliberate rule: a client that may create a draft may start an entry, because
// the entry is only reachable through the project the draft belongs to. The
// backlog capability gates reading and editing entries, not starting one.
func TestMCPCreateDraftStartsAnEntryWithoutTheBacklogCapability(t *testing.T) {
	// fullGrant holds read, createDraft, editDraft, answerQuestion and
	// approveAndQueue, and no backlog.
	f := newMCPFactoryToolFixture(t, fullGrant())
	store := f.fleet.backlogStore()
	if store == nil {
		t.Fatal("the fixture's bridge opened no backlog store")
	}
	// The entry exists regardless of who may read entries: the person's own
	// (the Studio's) source, so this client's capability is not what made it.
	entry, err := store.Create(BacklogEntryCreate{
		RequestID: "cap-create-1", ProjectRoot: f.root, Title: "Ship it", Notes: "notes",
	}, backlogTestPerson)
	if err != nil {
		t.Fatalf("create the entry: %v", err)
	}

	args := f.proposal("cap-start-draft-1")
	args["backlogEntryId"] = entry.ID
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, args)
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("the create answered no item: %v", created)
	}
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatalf("read the created item: %v", err)
	}
	if item.BacklogEntryID != entry.ID {
		t.Fatalf("item backlog entry = %q, want %q", item.BacklogEntryID, entry.ID)
	}
	started, err := store.Get(entry.ID)
	if err != nil {
		t.Fatalf("read the started entry: %v", err)
	}
	if started.State != backlogStarted || started.Started == nil || started.Started.ItemID != itemID {
		t.Fatalf("entry = %s with start %+v, want it started by %s", started.State, started.Started, itemID)
	}
	// The capability is still absent: the client may not read the list.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolBacklogList,
		map[string]any{"projectId": f.projectID}); code != factoryCodeNotFound {
		t.Fatalf("backlog_list without the capability = %q, want %q", code, factoryCodeNotFound)
	}
}

// TestMCPUpdateDraftStartsAnEntry: an update accepts backlogEntryId, exactly as
// a create does (§7.2), and starts that entry with the item it replaced.
func TestMCPUpdateDraftStartsAnEntry(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "update-start-1", "Ship it"))
	entryID := backlogEntryID(t, added)
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("update-start-2"))
	itemID := created["itemId"].(string)

	args := f.update(itemID, "update-start-3", 1, "Add the thing, revised")
	args["backlogEntryId"] = entryID
	updated := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, args)
	if updated["itemId"] != itemID || updated["version"] != float64(2) {
		t.Fatalf("the update answered %v, want item %s at version 2", updated, itemID)
	}
	entry, err := f.fleet.backlogStore().Get(entryID)
	if err != nil {
		t.Fatalf("read the started entry: %v", err)
	}
	if entry.State != backlogStarted || entry.Started == nil || entry.Started.ItemID != itemID {
		t.Fatalf("entry = %s with start %+v, want it started by %s", entry.State, entry.Started, itemID)
	}

	// A repeat of the replacement replays both: the draft it wrote and the
	// start it recorded.
	again := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, args)
	if again["version"] != float64(2) {
		t.Fatalf("a repeat answered version %v, want the stored 2", again["version"])
	}
	replayed, err := f.fleet.backlogStore().Get(entryID)
	if err != nil {
		t.Fatal(err)
	}
	if replayed.Version != entry.Version {
		t.Fatalf("a repeat moved the entry from version %d to %d", entry.Version, replayed.Version)
	}
}

// TestMCPCreateDraftRefusesAStartedEntry: only an open entry starts a draft, so
// a started — or missing — entry refuses the request before the draft is made.
func TestMCPCreateDraftRefusesAStartedEntry(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "refuse-1", "Ship it"))
	entryID := backlogEntryID(t, added)
	entry, err := f.fleet.backlogStore().Get(entryID)
	if err != nil {
		t.Fatal(err)
	}
	// Start it the way the Studio's route does: with a working draft id.
	if _, err := f.fleet.backlogStore().Start(entryID, "studio-start-1", entry.Version,
		BacklogStart{DraftID: "draft-1"}); err != nil {
		t.Fatalf("start the entry: %v", err)
	}

	before := len(f.store.List())
	args := f.proposal("refuse-draft-1")
	args["backlogEntryId"] = entryID
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, args); code != factoryCodeConflict {
		t.Fatalf("a started entry = %q, want %q", code, factoryCodeConflict)
	}
	if after := len(f.store.List()); after != before {
		t.Fatalf("a refused create journalled %d items, want the %d it started with", after, before)
	}

	// A missing entry is the same refusal, and it also leaves nothing behind.
	missing := f.proposal("refuse-draft-2")
	missing["backlogEntryId"] = "not-an-entry"
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, missing); code != factoryCodeNotFound {
		t.Fatalf("a missing entry = %q, want %q", code, factoryCodeNotFound)
	}
	if after := len(f.store.List()); after != before {
		t.Fatalf("a refused create journalled %d items, want the %d it started with", after, before)
	}
}

// TestFactoryGrantWithoutBacklogRoundTrips: the capability is optional, so a
// grant written before the backlog existed is stored, versioned and read back
// with exactly the bytes it always had.
func TestFactoryGrantWithoutBacklogRoundTrips(t *testing.T) {
	fx := newFactoryAuthFixture(t)
	fx.addClient("c1", MCPClient{Name: "claude"})
	version := fx.readGrant("c1").Version

	// The body an editor that knows nothing of backlog sends.
	body := map[string]any{"grant": map[string]any{
		"projectId": fx.projectID, "read": true, "createDraft": true,
		"editDraft": false, "answerQuestion": false, "approveAndQueue": false,
		"approvalAuthority": factoryAuthorityNone,
	}, "version": version}
	rec := doReq(t, fx.s, http.MethodPut, fx.grantPath("c1"), body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT grant: %d %s", rec.Code, rec.Body)
	}
	state := fx.readGrant("c1")
	if state.Version != factoryGrantVersion(state.Grant) {
		t.Fatalf("the stored version names another grant: %q", state.Version)
	}
	if state.Grant.Backlog {
		t.Fatal("a grant written without backlog gained it")
	}
	raw, err := json.Marshal(state.Grant)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("backlog")) {
		t.Fatalf("a grant holding no backlog marshalled the field anyway: %s", raw)
	}
	// Absent is none: the capability a legacy grant carries is still refused.
	if err := fx.s.factoryAuth.AuthorizeBacklog("c1", fx.projectID); err == nil {
		t.Fatal("a grant without backlog authorized the backlog")
	}

	// A grant that does carry it round trips with it, and is admitted.
	granted := backlogGrant()
	granted.ProjectID = fx.projectID
	state = fx.setGrant("c1", granted)
	if !state.Grant.Backlog {
		t.Fatal("a grant written with backlog lost it")
	}
	if raw, err := json.Marshal(state.Grant); err != nil || !bytes.Contains(raw, []byte(`"backlog":true`)) {
		t.Fatalf("the stored grant does not name the capability: %s (%v)", raw, err)
	}
	if err := fx.s.factoryAuth.AuthorizeBacklog("c1", fx.projectID); err != nil {
		t.Fatalf("a grant carrying backlog was refused: %v", err)
	}
}

func TestMCPBacklogListDescribesReviewEntries(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	out := callMCPRaw(t, f.srv, f.token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if out.Error != nil {
		t.Fatalf("tools/list: %s", out.Error.Message)
	}
	raw, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Name != factoryToolBacklogList {
			continue
		}
		for _, want := range []string{"review", "finding", "factory"} {
			if !strings.Contains(tool.Description, want) {
				t.Fatalf("%s description %q does not say %q", tool.Name, tool.Description, want)
			}
		}
		return
	}
	t.Fatalf("tools/list is missing %s", factoryToolBacklogList)
}

// TestMCPBacklogCarriesPriority: the MCP backlog tools accept and return an
// entry's priority with the queue's vocabulary, normal omitted, and refuse an
// unknown value naming the field.
func TestMCPBacklogCarriesPriority(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	body := backlogAddBody(f.projectID, "priority-add-1", "Ship it")
	body["priority"] = backlogPriorityHigh
	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, body)
	id := backlogEntryID(t, added)
	entry := added["entry"].(map[string]any)
	if entry["priority"] != backlogPriorityHigh {
		t.Fatalf("added priority = %v, want high", entry["priority"])
	}
	stored, err := f.fleet.backlogStore().Get(id)
	if err != nil || stored.Priority != backlogPriorityHigh {
		t.Fatalf("stored entry = %+v (err %v)", stored, err)
	}
	// The list answers it too.
	listed := factoryToolOK(t, f.srv, f.token, factoryToolBacklogList, map[string]any{"projectId": f.projectID})
	entries := listed["entries"].([]any)
	first := entries[0].(map[string]any)
	if first["priority"] != backlogPriorityHigh {
		t.Fatalf("listed priority = %v, want high", first["priority"])
	}

	// An update sets it, and one back to normal answers no priority field.
	low := backlogPriorityLow
	updated := factoryToolOK(t, f.srv, f.token, factoryToolBacklogUpdate, map[string]any{
		"projectId": f.projectID, "entryId": id,
		"requestId": "priority-update-1", "expectedVersion": stored.Version,
		"priority": low,
	})
	if updated["entry"].(map[string]any)["priority"] != backlogPriorityLow {
		t.Fatalf("updated priority = %v, want low", updated["entry"])
	}
	stored, err = f.fleet.backlogStore().Get(id)
	if err != nil {
		t.Fatal(err)
	}
	normal := backlogPriorityNormal
	cleared := factoryToolOK(t, f.srv, f.token, factoryToolBacklogUpdate, map[string]any{
		"projectId": f.projectID, "entryId": id,
		"requestId": "priority-update-2", "expectedVersion": stored.Version,
		"priority": normal,
	})
	if _, ok := cleared["entry"].(map[string]any)["priority"]; ok {
		t.Fatalf("a normal entry answered with a priority: %v", cleared["entry"])
	}

	// An unknown value is refused naming the field.
	bad := map[string]any{
		"projectId": f.projectID, "entryId": id,
		"requestId": "priority-update-3", "expectedVersion": stored.Version + 1,
		"priority": "whenever",
	}
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolBacklogUpdate, bad)
	if !reply.IsError || value["code"] != factoryCodeInvalidInput {
		t.Fatalf("an unknown priority = %v, want invalid_input: %v", reply, value)
	}
	if message, _ := value["message"].(string); !strings.Contains(message, "priority") {
		t.Fatalf("the refusal %q does not name priority", message)
	}
}
