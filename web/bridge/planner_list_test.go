package bridge

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// The recent-work listing (plan 3.1): a bounded, project-scoped page of the
// planners and plan runs a bridge holds, paged from a stable cursor. These
// tests drive the real route and the real store over the planner test env's
// fake backend, so nothing here spawns an adapter or reads a developer's
// daemon.

// listWork reads one page through the route, exactly as a client does.
func (e *plannerTestEnv) listWork(query string) PlannerList {
	e.t.Helper()
	path := "/api/planners"
	if query != "" {
		path += "?" + query
	}
	w := e.do(http.MethodGet, path, "")
	if w.Code != http.StatusOK {
		e.t.Fatalf("list planners: status %d, body %s", w.Code, w.Body.String())
	}
	var list PlannerList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		e.t.Fatalf("decode planner list: %v (body %s)", err, w.Body.String())
	}
	return list
}

// listIDs is the ids one page returned, in the order it returned them.
func listIDs(list PlannerList) []string {
	out := make([]string, 0, len(list.Work))
	for _, entry := range list.Work {
		out = append(out, entry.ID)
	}
	return out
}

// otherProject writes a planner record belonging to a project this env does
// not serve, so a listing's scope is tested against a real record rather than
// a filter that has nothing to exclude.
func (e *plannerTestEnv) otherProject(root string) PlannerRecord {
	e.t.Helper()
	rec := PlannerRecord{
		ID:            "0123456789abcdef0123456789abcdef",
		ProjectRoot:   root,
		RepoID:        e.repo.ID,
		BackendID:     "b-other",
		WorkspaceID:   "fedcba9876543210fedcba9876543210",
		RequestedMode: plannerModePermissive,
		State:         plannerStateEnded,
		CreatedAt:     time.Now().UTC().Add(-time.Hour),
		UpdatedAt:     time.Now().UTC().Add(-time.Hour),
	}
	if err := e.svc.store.write(rec); err != nil {
		e.t.Fatalf("write other project's record: %v", err)
	}
	return rec
}

// TestPlannerListIsProjectScoped: a page names one project's work, and a page
// that names no project is the whole bridge.
func TestPlannerListIsProjectScoped(t *testing.T) {
	env := newPlannerTestEnv(t)
	mine := env.mustCreate(nil)
	other := env.otherProject("/home/u/other")

	scoped := env.listWork("project=" + env.root)
	if got := listIDs(scoped); len(got) != 1 || got[0] != mine.ID {
		t.Fatalf("project scope listed %v, want [%s]", got, mine.ID)
	}
	if scoped.ProjectRoot != env.root {
		t.Fatalf("page echoes project %q, want %q", scoped.ProjectRoot, env.root)
	}
	if scoped.Work[0].Kind != plannerWorkPlanner || scoped.Work[0].State != plannerStateActive {
		t.Fatalf("entry = %+v", scoped.Work[0])
	}
	if scoped.Work[0].ProjectRoot != env.root {
		t.Fatalf("entry names project %q, want %q", scoped.Work[0].ProjectRoot, env.root)
	}
	if !scoped.Work[0].Live {
		t.Fatal("a planner this bridge drives was listed as not live")
	}
	if scoped.Work[0].UpdatedAt.IsZero() {
		t.Fatal("entry carries no update time")
	}

	// A project this bridge holds nothing for is an empty page, never an error:
	// a fresh window asks about projects it has only heard of.
	empty := env.listWork("project=/home/u/nothing")
	if len(empty.Work) != 0 || empty.NextCursor != "" {
		t.Fatalf("unknown project listed %+v", empty)
	}

	all := env.listWork("")
	if len(all.Work) != 2 {
		t.Fatalf("unscoped page holds %v, want both entries", listIDs(all))
	}
	found := false
	for _, entry := range all.Work {
		if entry.ID == other.ID {
			found = true
			if entry.State != plannerStateEnded || entry.Live {
				t.Fatalf("other project's entry = %+v", entry)
			}
		}
	}
	if !found {
		t.Fatalf("unscoped page omitted %s", other.ID)
	}
}

// TestPlannerListPagesFromStableCursor: a page boundary names a position, so
// work created while a person pages appears at the top and never shifts,
// duplicates or skips the page they had not read.
func TestPlannerListPagesFromStableCursor(t *testing.T) {
	env := newPlannerTestEnv(t)
	first := env.mustCreate(nil)
	second := env.mustCreate(nil)

	page := env.listWork("limit=1")
	if got := listIDs(page); len(got) != 1 || got[0] != second.ID {
		t.Fatalf("first page = %v, want the newest planner %s", got, second.ID)
	}
	if page.NextCursor == "" {
		t.Fatal("a page with more work behind it answered no cursor")
	}

	// A window that starts work while the reader is on page one. It is newer
	// than the cursor, so it belongs above the pages already read.
	newest := env.mustCreate(nil)

	next := env.listWork("limit=1&cursor=" + page.NextCursor)
	if got := listIDs(next); len(got) != 1 || got[0] != first.ID {
		t.Fatalf("second page = %v, want %s; the entry created between pages must not shift it", got, first.ID)
	}
	if next.NextCursor != "" {
		t.Fatalf("last page answered cursor %q", next.NextCursor)
	}

	// The new work is at the top of the listing, where a fresh read starts.
	top := env.listWork("limit=1")
	if got := listIDs(top); len(got) != 1 || got[0] != newest.ID {
		t.Fatalf("a fresh page = %v, want the newest planner %s", got, newest.ID)
	}

	// Walking the whole listing once sees every entry exactly once.
	seen := map[string]int{}
	cursor := ""
	for i := 0; i < 10; i++ {
		query := "limit=1"
		if cursor != "" {
			query += "&cursor=" + cursor
		}
		list := env.listWork(query)
		for _, id := range listIDs(list) {
			seen[id]++
		}
		if cursor = list.NextCursor; cursor == "" {
			break
		}
	}
	for _, id := range []string{first.ID, second.ID, newest.ID} {
		if seen[id] != 1 {
			t.Fatalf("planner %s was listed %d times, want once", id, seen[id])
		}
	}
}

// TestPlannerListReportsOwnershipHonestly: a record whose bridge generation is
// gone is unknown, never active, so a fresh window does not open on a session
// nothing is driving.
func TestPlannerListReportsOwnershipHonestly(t *testing.T) {
	env := newPlannerTestEnv(t)
	ended := env.mustCreate(nil)
	if w := env.do(http.MethodDelete, "/api/planners/"+ended.ID, ""); w.Code != http.StatusOK {
		t.Fatalf("end planner: %d %s", w.Code, w.Body.String())
	}

	// A record this process did not write, as a restart would leave behind:
	// active on disk, owned by nobody.
	orphan := PlannerRecord{
		ID:            "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ProjectRoot:   env.root,
		RepoID:        env.repo.ID,
		BackendID:     "b-old",
		WorkspaceID:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		RequestedMode: plannerModePermissive,
		State:         plannerStateActive,
		PID:           1,
		Heartbeat:     time.Now().UTC().Add(-time.Hour),
		CreatedAt:     time.Now().UTC().Add(-2 * time.Hour),
		UpdatedAt:     time.Now().UTC().Add(-2 * time.Hour),
	}
	if err := env.svc.store.write(orphan); err != nil {
		t.Fatalf("write orphan record: %v", err)
	}

	states := map[string]PlannerSummary{}
	for _, entry := range env.listWork("project=" + env.root).Work {
		states[entry.ID] = entry
	}
	if got := states[ended.ID].State; got != plannerStateEnded {
		t.Fatalf("ended planner reports state %q", got)
	}
	if states[ended.ID].Live {
		t.Fatal("an ended planner was listed as live")
	}
	if got := states[orphan.ID].State; got != plannerStateUnknown {
		t.Fatalf("an unowned active record reports state %q, want %q", got, plannerStateUnknown)
	}
	if states[orphan.ID].Live {
		t.Fatal("a record this generation does not drive was listed as live")
	}
}

// TestPlannerListIncludesRuns: a plan run is work a person started and can
// reopen, so it is listed beside the planners, from the digest the fleet
// already holds.
func TestPlannerListIncludesRuns(t *testing.T) {
	env := newPlannerTestEnv(t)
	planner := env.mustCreate(nil)

	agent := Agent{ID: "a-1", Project: env.root, Name: "Fix the login bug", CreatedAt: time.Now().UTC()}
	if err := env.ws.PutAgent(agent); err != nil {
		t.Fatalf("put agent: %v", err)
	}
	env.fleet.live.apply(runDelta("a-1", `{"phase":"implement","active":true}`))

	list := env.listWork("project=" + env.root)
	kinds := map[PlannerWorkKind]PlannerSummary{}
	for _, entry := range list.Work {
		kinds[entry.Kind] = entry
	}
	run, ok := kinds[plannerWorkRun]
	if !ok {
		t.Fatalf("listing holds %v, want the planner and the run", listIDs(list))
	}
	if run.ID != "a-1" || run.Title != "Fix the login bug" || run.ProjectRoot != env.root {
		t.Fatalf("run entry = %+v", run)
	}
	if run.State != "implement" || !run.Live {
		t.Fatalf("run entry state = %q live = %v, want the digest's phase", run.State, run.Live)
	}
	if run.UpdatedAt.IsZero() {
		t.Fatal("run entry carries no update time")
	}
	if _, ok := kinds[plannerWorkPlanner]; !ok || kinds[plannerWorkPlanner].ID != planner.ID {
		t.Fatalf("listing omitted the planner: %+v", list.Work)
	}
}

// TestPlannerListRejectsUnknownCursor: a token this build did not write is the
// caller's mistake. Answering an empty page would report work as absent.
func TestPlannerListRejectsUnknownCursor(t *testing.T) {
	env := newPlannerTestEnv(t)
	env.mustCreate(nil)
	for _, query := range []string{
		"cursor=not-a-cursor",
		"cursor=" + base64Of("1763354400000|wrongkind|p-1"),
		"cursor=" + base64Of("not-a-number|planner|p-1"),
		"cursor=" + base64Of("1763354400000|planner"),
		"limit=lots",
		"limit=-1",
	} {
		w := env.do(http.MethodGet, "/api/planners?"+query, "")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s answered %d, want 400 (%s)", query, w.Code, w.Body.String())
		}
	}
}

// TestPlannerListBoundsOnePage: a caller gets a screenful when it asks for
// nothing, and the maximum when it asks for more than one page may hold.
func TestPlannerListBoundsOnePage(t *testing.T) {
	if got := plannerListClamp(0); got != plannerListDefaultLimit {
		t.Fatalf("default limit = %d, want %d", got, plannerListDefaultLimit)
	}
	if got := plannerListClamp(-5); got != plannerListDefaultLimit {
		t.Fatalf("negative limit = %d, want the default", got)
	}
	if got := plannerListClamp(plannerListMaxLimit + 100); got != plannerListMaxLimit {
		t.Fatalf("limit above the maximum = %d, want %d", got, plannerListMaxLimit)
	}
	if got := plannerListClamp(7); got != 7 {
		t.Fatalf("a limit inside the bound = %d, want 7", got)
	}

	// The page itself never returns more than it was asked for, and answers a
	// cursor only while there is more work behind it.
	items := make([]PlannerSummary, 0, 5)
	base := time.Now().UTC()
	for i := 0; i < 5; i++ {
		items = append(items, PlannerSummary{
			Kind:      plannerWorkPlanner,
			ID:        string(rune('a' + i)),
			UpdatedAt: base.Add(time.Duration(-i) * time.Minute),
		})
	}
	page, next := plannerListPage(items, nil, 2)
	if len(page) != 2 || next == "" {
		t.Fatalf("page = %v, cursor %q", page, next)
	}
	cursor, err := parsePlannerListCursor(next)
	if err != nil {
		t.Fatalf("parse own cursor: %v", err)
	}
	rest, after := plannerListPage(items, &cursor, 2)
	if len(rest) != 2 || after == "" {
		t.Fatalf("second page = %v, cursor %q", rest, after)
	}
	lastPage, lastNext := plannerListPage(items, ptrCursor(cursorOf(t, after)), 2)
	if len(lastPage) != 1 || lastNext != "" {
		t.Fatalf("last page = %v, cursor %q", lastPage, lastNext)
	}
}

// ptrCursor names a position for a page call, which takes a pointer so that
// "no cursor" and "the zero position" stay distinguishable.
func ptrCursor(cursor plannerListCursor) *plannerListCursor { return &cursor }

// cursorOf parses a cursor a page answered with, failing the test if this
// build cannot read its own token back.
func cursorOf(t *testing.T, raw string) plannerListCursor {
	t.Helper()
	cursor, err := parsePlannerListCursor(raw)
	if err != nil {
		t.Fatalf("parse cursor %q: %v", raw, err)
	}
	return cursor
}

// base64Of encodes a cursor-shaped token a test writes by hand, so a token
// this build did not write has a plausible shape.
func base64Of(raw string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// runDelta is the fleet delta an agent's run_progress becomes, which is what
// the listing reads a run's phase and liveness from.
func runDelta(agentID, digest string) fleetDelta {
	return fleetDelta{FleetDelta: contract.FleetDelta{
		Kind:      contract.DeltaRun,
		SessionID: agentID,
		Run:       json.RawMessage(digest),
	}}
}

// TestPlannerListPageOrder is the listing's order itself: newest update first,
// and a total order when two entries share an update time, so a cursor always
// names one position.
func TestPlannerListPageOrder(t *testing.T) {
	at := time.Date(2026, 11, 17, 4, 0, 0, 0, time.UTC)
	items := []PlannerSummary{
		{Kind: plannerWorkRun, ID: "b", UpdatedAt: at},
		{Kind: plannerWorkPlanner, ID: "z", UpdatedAt: at},
		{Kind: plannerWorkPlanner, ID: "a", UpdatedAt: at},
		{Kind: plannerWorkPlanner, ID: "older", UpdatedAt: at.Add(-time.Minute)},
		{Kind: plannerWorkRun, ID: "newer", UpdatedAt: at.Add(time.Minute)},
	}
	page, next := plannerListPage(items, nil, len(items))
	want := []string{"newer", "a", "z", "b", "older"}
	if got := listIDs(PlannerList{Work: page}); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if next != "" {
		t.Fatalf("a page holding everything answered cursor %q", next)
	}
	if !plannerListKeepsProject(PlannerSummary{ProjectRoot: "/a"}, "") {
		t.Fatal("an unscoped listing dropped an entry")
	}
	if plannerListKeepsProject(PlannerSummary{ProjectRoot: "/a"}, "/b") {
		t.Fatal("a scoped listing kept another project's entry")
	}
}
