package bridge

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The surface tables, held to the controller and to the tools (factory-manager
// design D2).
//
// The MCP surface fell behind the Studio because nothing noticed. These tests
// are what notices: a command kind the controller accepts without a surface, a
// table naming a tool nobody defines, and a read route with no record.

// factorySwitchKinds reads the case labels of the switch over c.Kind in
// factoryApplyCommandFrom, which is the controller's own statement of every
// command a factory item takes.
//
// It reads the source with go/ast rather than a hand-kept list because a hand
// list is exactly what fell behind: the switch is the thing that grows, and the
// test has to grow with it.
func factorySwitchKinds(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "factory_controller.go", nil, 0)
	if err != nil {
		t.Fatalf("parse factory_controller.go: %v", err)
	}
	var fn *ast.FuncDecl
	for _, decl := range file.Decls {
		d, ok := decl.(*ast.FuncDecl)
		if ok && d.Name.Name == "factoryApplyCommandFrom" {
			fn = d
			break
		}
	}
	if fn == nil {
		t.Fatal("factoryApplyCommandFrom is gone; this test has to be rewritten against whatever replaced it")
	}
	// The switch this is about tags on c.Kind. Matching the tag rather than
	// taking the first switch keeps a helper's inner switch from being read as
	// the controller's own.
	var kinds []string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		tag, ok := sw.Tag.(*ast.SelectorExpr)
		if !ok || tag.Sel.Name != "Kind" {
			return true
		}
		for _, stmt := range sw.Body.List {
			clause, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, expr := range clause.List {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("unquote %s: %v", lit.Value, err)
				}
				kinds = append(kinds, value)
			}
		}
		// The controller's switch is the one read; a nested switch on the same
		// tag is not a second command set.
		return false
	})
	if len(kinds) == 0 {
		t.Fatal("the controller's switch named no command kinds")
	}
	return kinds
}

// TestEveryCommandKindHasASurface is D2's rule: a kind the controller accepts is
// served by a tool, run through factory_act, or listed as Studio-only with a
// reason.
func TestEveryCommandKindHasASurface(t *testing.T) {
	kinds := factorySwitchKinds(t)
	seen := map[string]bool{}
	for _, kind := range kinds {
		seen[kind] = true
		surface, ok := factoryCommandSurfaces[kind]
		if !ok {
			t.Errorf("%q is a command the controller accepts and the surface table does not name: add its tool or its reason", kind)
			continue
		}
		if (surface.Tool == "") == (surface.StudioOnly == "") {
			t.Errorf("%q: exactly one of Tool and StudioOnly must be set, got %+v", kind, surface)
		}
	}
	// The other direction: a table entry for a kind the controller no longer
	// takes is a stale record of a surface nobody can reach.
	for kind := range factoryCommandSurfaces {
		if !seen[kind] {
			t.Errorf("%q is in the surface table and the controller no longer accepts it", kind)
		}
	}
}

// TestSurfaceToolsExist holds the table to the tools: a surface naming a tool
// nobody defines is a promise the list cannot keep.
func TestSurfaceToolsExist(t *testing.T) {
	defined := map[string]bool{}
	for _, definition := range factoryMCPToolDefinitions() {
		name, _ := definition["name"].(string)
		defined[name] = true
	}
	for kind, surface := range factoryCommandSurfaces {
		if surface.Tool != "" && !defined[surface.Tool] {
			t.Errorf("%q maps to %q, which factoryMCPToolDefinitions does not define", kind, surface.Tool)
		}
	}
	for route, surface := range factoryReadSurfaces {
		if surface.Tool != "" && !defined[surface.Tool] {
			t.Errorf("%s maps to %q, which factoryMCPToolDefinitions does not define", route, surface.Tool)
		}
	}
}

// factoryRegisteredReads collects the factory GET routes this package registers,
// read from the registration calls themselves.
//
// A hand-kept list would be the same kind of record that fell behind, so the
// patterns are taken from s.mux.HandleFunc's own arguments: a read route added
// tomorrow is a route this test sees without anybody remembering to add it.
func factoryRegisteredReads(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var patterns []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HandleFunc" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if strings.HasPrefix(pattern, "GET /api/factory/") {
				patterns = append(patterns, pattern)
			}
			return true
		})
	}
	if len(patterns) == 0 {
		t.Fatal("no factory GET route was found; the registration scan has to be checked before it can hold anything")
	}
	return patterns
}

// TestEveryFactoryReadHasASurface is D2's rule for reads: each factory GET route
// the Studio reads is a tool or a written reason.
func TestEveryFactoryReadHasASurface(t *testing.T) {
	routes := factoryRegisteredReads(t)
	seen := map[string]bool{}
	for _, route := range routes {
		seen[route] = true
		surface, ok := factoryReadSurfaces[route]
		if !ok {
			t.Errorf("%s is a factory read the Studio makes and the surface table does not name: add its tool or its reason", route)
			continue
		}
		if (surface.Tool == "") == (surface.StudioOnly == "") {
			t.Errorf("%s: exactly one of Tool and StudioOnly must be set, got %+v", route, surface)
		}
	}
	for route := range factoryReadSurfaces {
		if !seen[route] {
			t.Errorf("%s is in the read table and this package registers no such GET route", route)
		}
	}
}

// TestRunControlsAreTheActTool holds the run controls to the one tool that runs
// them, so a kind the status offers and the tool refuses (or the reverse)
// cannot happen quietly.
func TestRunControlsAreTheActTool(t *testing.T) {
	for _, kind := range factoryRunControls {
		surface, ok := factoryCommandSurfaces[kind]
		if !ok {
			t.Errorf("%q is a run control with no surface", kind)
			continue
		}
		// A run control is reached by factory_act, or by a dedicated tool that
		// is deliberately wider than it: discard ends a whole set
		// all-or-nothing, which is the authoring tool's path (spec 1 D1).
		if surface.Tool != factoryToolAct && surface.Tool != factoryToolDiscard {
			t.Errorf("%q is a run control and its surface is %q, want %s or %s", kind, surface.Tool, factoryToolAct, factoryToolDiscard)
		}
	}
}

// TestReadOnlyClientSeesReadTools is D8's first case: a client granted read and
// nothing else is offered the reads and no way to change anything.
func TestReadOnlyClientSeesReadTools(t *testing.T) {
	f := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{Read: true})
	listed := factoryListedNames(t, f.srv, f.token)

	for _, name := range []string{
		factoryToolProjects, factoryToolList, factoryToolGet, factoryToolStatus,
		factoryToolHealth, factoryToolActivity, factoryToolTranscript, factoryToolTimeline,
		factoryToolQueue, factoryToolDefaults,
	} {
		if !listed[name] {
			t.Errorf("a read-only client is not offered %s", name)
		}
	}
	for _, name := range []string{
		factoryToolAct, factoryToolApproveAndQueue, factoryToolAccept, factoryToolAnswerQuestion,
		factoryToolCreateDraft, factoryToolSubmitPlans, factoryToolUpdateDraft, factoryToolDiscard,
		factoryToolRank, factoryToolSetEdges,
	} {
		if listed[name] {
			t.Errorf("a read-only client is offered %s", name)
		}
	}
}

// TestOperateShowsFactoryAct is the other side: the run controls' capability is
// what puts factory_act in the list, and approval's does not stand in for it.
func TestOperateShowsFactoryAct(t *testing.T) {
	withOperate := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	if !factoryListedNames(t, withOperate.srv, withOperate.token)[factoryToolAct] {
		t.Fatal("a client holding operate is not offered factory_act")
	}

	// A standing approval grant is the tempting case: it approves without a
	// confirmation, and it still admits no run control (D4).
	standing := fullGrant()
	standing.ApprovalAuthority = factoryAuthorityStanding
	approver := newMCPFactoryToolFixture(t, standing)
	listed := factoryListedNames(t, approver.srv, approver.token)
	if !listed[factoryToolApproveAndQueue] {
		t.Fatal("a client holding approval is not offered factory_approve_and_queue")
	}
	if listed[factoryToolAct] {
		t.Fatal("standing approval alone offered factory_act")
	}
}

// TestSetPriorityIsOfferedWithEditDraft: factory_set_priority is advertised in
// tools/list for a principal holding editDraft and not for one that does not,
// exactly as the other queue edits are (queue priority design D7).
func TestSetPriorityIsOfferedWithEditDraft(t *testing.T) {
	reader := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{Read: true})
	if factoryListedNames(t, reader.srv, reader.token)[factoryToolSetPriority] {
		t.Fatal("a read-only client is offered factory_set_priority")
	}

	without := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{
		Read: true, CreateDraft: true, ApproveAndQueue: true,
		ApprovalAuthority: factoryAuthorityUserDirected,
	})
	if factoryListedNames(t, without.srv, without.token)[factoryToolSetPriority] {
		t.Fatal("a client without editDraft is offered factory_set_priority")
	}

	editor := newMCPFactoryToolFixture(t, fullGrant())
	if !factoryListedNames(t, editor.srv, editor.token)[factoryToolSetPriority] {
		t.Fatal("a client holding editDraft is not offered factory_set_priority")
	}

	// A built-in session is filtered by the access its project resolves to.
	const clientID = "c1"
	yes, no := true, false
	readOnly := newMarshalUserDirectionFixture(t, MarshalFactoryAccess{Read: &yes, CreateDraft: &no})
	listed := factoryListedNamesFor(t, readOnly.srv,
		mcpPrincipal{Client: MCPClient{ID: clientID}, Binding: readOnly.binding, Builtin: true})
	if listed[factoryToolSetPriority] {
		t.Fatal("a read-only built-in session is offered factory_set_priority")
	}

	editing := newMarshalUserDirectionFixture(t, MarshalFactoryAccess{Read: &yes, CreateDraft: &yes, EditDraft: &yes})
	listed = factoryListedNamesFor(t, editing.srv,
		mcpPrincipal{Client: MCPClient{ID: clientID}, Binding: editing.binding, Builtin: true})
	if !listed[factoryToolSetPriority] {
		t.Fatal("a built-in session holding editDraft is not offered factory_set_priority")
	}
}

// TestBuiltinSessionListIsItsAccess proves a built-in session is filtered by the
// access its project resolves to, not by a client grant it does not hold: a
// session with read only sees the reads, and one with operate sees factory_act.
func TestBuiltinSessionListIsItsAccess(t *testing.T) {
	// The built-in path resolves authority from the binding, not from a client
	// record: this id is the fixture's registered client and nothing more.
	const clientID = "c1"
	yes, no := true, false
	// Read-only is an explicit off: the built-in default itself grants draft
	// creation (docs/studio-session-access/design.md §1), so leaving createDraft
	// unset here would inherit it on.
	readOnly := newMarshalUserDirectionFixture(t, MarshalFactoryAccess{Read: &yes, CreateDraft: &no})
	listed := factoryListedNamesFor(t, readOnly.srv,
		mcpPrincipal{Client: MCPClient{ID: clientID}, Binding: readOnly.binding, Builtin: true})
	if !listed[factoryToolList] || !listed[factoryToolStatus] {
		t.Fatalf("a read-only built-in session is not offered the reads: %v", listed)
	}
	if listed[factoryToolAct] || listed[factoryToolCreateDraft] || listed[factoryToolApproveAndQueue] {
		t.Fatalf("a read-only built-in session is offered a write: %v", listed)
	}

	operating := newMarshalUserDirectionFixture(t, operateDirectionAccess(factoryAuthorityStanding))
	listed = factoryListedNamesFor(t, operating.srv,
		mcpPrincipal{Client: MCPClient{ID: clientID}, Binding: operating.binding, Builtin: true})
	if !listed[factoryToolAct] {
		t.Fatal("a built-in session holding operate is not offered factory_act")
	}
	if !listed[factoryToolApproveAndQueue] || !listed[factoryToolCreateDraft] {
		t.Fatalf("a built-in session holding more than operate lost a tool: %v", listed)
	}
}

// TestUnlistedToolIsStillAuthorizedPerCall is D8's decision 5: filtering is
// presentation, and the authorizer still decides every call. A tool a reader was
// not offered is answered as a denial when called, not as an unknown name — and
// is not thereby made to work.
func TestUnlistedToolIsStillAuthorizedPerCall(t *testing.T) {
	// The item is seeded with a client that may write, and the call the test is
	// about is made by a second client that may only read: the seeding is the
	// fixture's, and the refusal has to be the reader's.
	f := newMCPFactoryToolFixture(t, fullGrant())
	item := f.seedItem(t, "read-only", stoppedReadItem(t))

	readerGrant := MCPFactoryProjectGrant{ProjectID: f.projectID, Read: true}
	readerID, readerToken := testAddClient(t, f.srv, MCPClient{
		ID: "reader", Name: "reader", FactoryGrants: []MCPFactoryProjectGrant{readerGrant},
	})
	if factoryListedNames(t, f.srv, readerToken)[factoryToolAct] {
		t.Fatalf("client %s was meant to be read-only", readerID)
	}

	args := actArgs(f.projectID, "unlisted-act", "retry", actItem(item.ID, item.Version, map[string]any{"rounds": 1}))
	if code := factoryToolErrorCode(t, f.srv, readerToken, factoryToolAct, args); code == "" {
		t.Fatal("an unlisted tool call answered without a domain code")
	}
	// The call is refused by authority, and the item is untouched: a refusal
	// that still retried would be the worst of both answers.
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != item.State || saved.Version != item.Version {
		t.Fatalf("a refused unlisted call moved the item: %+v -> %+v", item, saved)
	}
}

// TestToolListCapabilitiesCoverEveryTool fails when a tool is added without
// saying what it needs: a tool missing from the capability table is offered to
// every caller, which is how an unlisted capability becomes an unadvertised one.
func TestToolListCapabilitiesCoverEveryTool(t *testing.T) {
	for _, definition := range factoryMCPToolDefinitions() {
		name, _ := definition["name"].(string)
		if _, ok := factoryToolCapability[name]; ok {
			continue
		}
		if name == factoryToolProjects {
			// The answer to "what may I do" needs no capability: a caller that
			// holds nothing still has to be able to read it.
			continue
		}
		t.Errorf("%s is defined and names no capability in factoryToolCapability, so it is offered to everyone", name)
	}
	for name, capability := range factoryToolCapability {
		known := false
		for _, candidate := range factoryListedCapabilities {
			if candidate == capability {
				known = true
			}
		}
		if !known {
			t.Errorf("%s needs %q, which factoryHeldCapabilities never resolves", name, capability)
		}
	}
}

// managerToolListTokens is the budget TestManagerToolListSize holds the manager
// set to: the size at the time of writing plus ten percent (D8), rounded up.
//
// It was set at 7545 when the set measured 6859 tokens (27436 bytes). The set
// then measured 8142 tokens (32567 bytes): 1283 more, all of it from work other
// than this plan, which adds nothing to the measured set (merge's grant is
// separate, and factory_merge and factory_complete sit outside it). What grew
// is factory_act's arguments and their descriptions — the delivery choice's
// `choice` and `brief` fields and the stop worker's kind. Ten percent over 8142
// is 8956.2, so that budget was 8957, rounded up.
//
// Raised again on 2026-12-14 for set_route (#433), which landed on the needs
// branch: the run control added a sentence to factory_act's description and an
// argument of its own, so the set was 305 tokens (1218 bytes) larger than the
// 8142 then recorded and measured 8447 tokens (33785 bytes), which made the
// budget 9292.
//
// Raised once more when that branch merged main at 8233e6cea. Main had by then
// taken set_route's tool text itself along with merge's grant and the delivery
// and stop-worker wording, and the merged set measures 8824 tokens (35294
// bytes) — 377 more than the set_route figure. Main's own comment still claimed
// 8142 with a budget of 8956 while main itself measured 8824, so the record had
// gone stale a second time before this test was ever red. Ten percent over 8824
// is 9706.4, so the budget is 9707, rounded up.
//
// The 8142 figure came from four changes that were in review beside this plan
// and merged before it — delivery_choice's choice and brief (#416),
// stop_worker (#421), the workers waiting on a person in status (#429), and
// plans and specs by reference (#324) — none of which brought this record with
// them. That growth is not this branch's: the set measures 8142 at c4fa8588f,
// the commit that landed both the surface table and this test, and again on
// main, so the first raise recorded a measurement that went stale before the
// parity test existed. TestEveryCommandKindHasASurface now covers the run
// controls themselves, so a command cannot land without this table.
//
// Raised to 9886 on 2026-12-15 by factory-manager plan 7: it adds one tool,
// factory_changes, whose description says when a conversation should reach for
// it (a catch-up from a cursor the task holds) and whose schema carries the
// project and the opaque cursor. On the merged tree the set reads 8987 tokens
// (35948 bytes), up from the 8824 recorded above. Ten percent over 8987 is
// 9885.7, so the budget is 9886, rounded up, as every raise here is.
//
// Raised to 10961 on 2026-12-12 by factory-queue-priority plan 2: it adds one
// tool, factory_set_priority — a batch move of 1..32 items into one queue
// tier, whose schema carries the closed four-tier enum, an optional reason and
// the versioned item list — and an optional priority enum on the three
// authoring tools (factory_create_draft, factory_update_draft and
// factory_submit_plans, with a per-plan override). On the merged tree the set
// reads 9612 tokens (38445 bytes) before either change and 9964 tokens
// (39855 bytes) after: 352 tokens, 3.7% of the set, and the largest single
// addition here is the one tool the queue needs to be reachable from Marshal.
// Ten percent over 9964 is 10960.4, so the budget is 10961, rounded up, as
// every raise here is.
//
// Raised to 12165 on 2026-12-22 by factory hold plan 2: it adds the hold
// controls to factory_act's description — hold, extend_hold, release_hold and
// take_over, with what each does and that a hold must never be left behind.
// On this tree the set reads 11059 tokens (44233 bytes), 98 tokens past the
// 10961 recorded above. Ten percent over 11059 is 12164.9, so the budget is
// 12165, rounded up, as every raise here is.
//
// Raising it is a deliberate edit, and the commit that raises it says what grew
// and why. The design's rule is that a local model must be able to hold this
// list alongside its work; a budget nobody watches is how a tool list quietly
// becomes the reason a small context cannot manage the factory.
// Raised to 12194 by factory-floor-signals plan 2: it adds one read-only tool,
// factory_review_stats, whose description says it reports how each reviewer
// model's reviews perform over a window, and whose schema carries the project
// and the optional day count. Main's own additions since the last raise grew
// the set too. On the merged tree the set reads 11085 tokens (44337 bytes).
// Ten percent over 11085 is 12193.5, so the budget is 12194, rounded up, as
// every raise here is.
//
// Raised to 13666 by external-agent-reviewer plan 3: set_route's
// reviewerRouting and followUpReviewerRouting descriptions now say an external
// agent may be named there as the implementer route already did, which grew
// factory_act's description and its two arguments. On this tree the set reads
// 12423 tokens (49691 bytes), 229 tokens past the 12194 recorded above. Ten
// percent over 12423 is 13665.3, so the budget is 13666, rounded up, as every
// raise here is.
//
// Raised to 15391 by issue-drafts-3: the authoring tools (create, update,
// submit plans and the thread's card) now carry the draft brief's schema,
// whose description and decisions fields grew the set by 325 tokens to 13991
// tokens (55961 bytes). Ten percent over 13991 is 15390.1, so the budget is
// 15391, rounded up, as every raise here is.
const managerToolListTokens = 15391

// TestManagerToolListSize measures the whole manager set in tokens, estimated as
// bytes over four, and fails when it has grown past the recorded budget.
func TestManagerToolListSize(t *testing.T) {
	// The manager holds every capability a person's conversation needs: the
	// reads, authoring, answering, approving and the run controls. Merge's
	// grant is plan 6's, and the backlog and assessments are the planner's.
	grant := operateGrant(factoryAuthorityUserDirected)
	grant.Backlog = false
	grant.AssessPlanChanges = false
	f := newMCPFactoryToolFixture(t, grant)

	manager := mcpPrincipal{Client: MCPClient{ID: f.clientID}}
	tools := factoryToolsFor(manager, f.srv.factoryAuth)
	if len(tools) == 0 {
		t.Fatal("the manager set is empty")
	}
	if !factoryListedNamesFor(t, f.srv, manager)[factoryToolAct] {
		t.Fatal("the manager set does not carry the run controls")
	}
	raw, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	tokens := (len(raw) + 3) / 4
	if tokens > managerToolListTokens {
		t.Fatalf("the manager tool list is %d tokens (%d bytes), past the %d-token budget by %d: say in the plan what grew and by how much, then raise managerToolListTokens",
			tokens, len(raw), managerToolListTokens, tokens-managerToolListTokens)
	}
	t.Logf("the manager tool list is %d tokens of its %d-token budget (%d bytes)", tokens, managerToolListTokens, len(raw))
}

// factoryListedNames is the tools one client's token is offered, over the real
// tools/list route.
func factoryListedNames(t *testing.T, s *Server, token string) map[string]bool {
	t.Helper()
	out := callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if out.Error != nil {
		t.Fatalf("tools/list: %s", out.Error.Message)
	}
	raw, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	return names
}

// factoryListedNamesFor is the same list, computed for a principal a test
// constructs: a built-in session has no token to call the route with, and its
// filter is the one this exercises.
func factoryListedNamesFor(t *testing.T, s *Server, p mcpPrincipal) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, definition := range factoryToolsFor(p, s.factoryAuth) {
		name, _ := definition["name"].(string)
		names[name] = true
	}
	return names
}
