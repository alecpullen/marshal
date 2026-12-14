package bridge

import (
	"marshal/web/bridge/drainstate"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func approvalOn(session, id string) contract.PendingRequest {
	return contract.PendingRequest{Kind: contract.PendingApproval, ID: id, SessionID: session}
}

// A turn and a subagent whose session is parked on an approval are waiting on a
// person, not running; a watch on the same session is not blocked by it.
func TestDrainWaitingOnPersonClassifiesParkedSessions(t *testing.T) {
	members := []drainMemberSession{
		{Kind: "a turn", SessionID: "sess_a"},
		{Kind: "a subagent", SessionID: "sess_a"},
		{Kind: "a watch", SessionID: "sess_a"},
		{Kind: "a turn", SessionID: "sess_b"},
	}
	parked := []contract.PendingRequest{
		approvalOn("sess_a", "skillgate-review"),
		{Kind: contract.PendingQuestion, ID: "call_0", SessionID: "sess_c"},
	}
	n, detail, work := drainWaitingOnPerson(members, parked, "inst-1")
	if n != 2 {
		t.Fatalf("waiting on a person = %d, want the turn and the subagent of sess_a", n)
	}
	if !strings.HasPrefix(detail, "waiting on a person: an approval (skillgate-review) in sess_a") {
		t.Errorf("detail = %q, want it to name the approval and its session", detail)
	}
	if strings.Contains(detail, "sess_b") || strings.Contains(detail, "call_0") {
		t.Errorf("detail = %q names a request that holds none of the members", detail)
	}
	if work == nil || work.Kind != contract.WorkKindSession || work.ID != "sess_a" || work.InstanceID != "inst-1" {
		t.Errorf("work = %+v, want sess_a's session", work)
	}

	// Nothing parked, or nothing the members are on: nothing is waiting.
	if n, _, _ := drainWaitingOnPerson(members, nil, "inst-1"); n != 0 {
		t.Errorf("with nothing parked, %d waiting", n)
	}
	if n, _, _ := drainWaitingOnPerson(members, []contract.PendingRequest{approvalOn("sess_z", "x")}, "inst-1"); n != 0 {
		t.Errorf("a request on another session counted %d", n)
	}
}

func TestDrainWaitingOnPersonNamesAFewAndCountsTheRest(t *testing.T) {
	members := []drainMemberSession{{Kind: "a turn", SessionID: "s1"}}
	var parked []contract.PendingRequest
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		parked = append(parked, approvalOn("s1", id))
	}
	_, detail, _ := drainWaitingOnPerson(members, parked, "i")
	if !strings.Contains(detail, "and 2 more") || strings.Contains(detail, "(d)") {
		t.Errorf("detail = %q, want three named and two counted", detail)
	}
}

func TestDrainPersonActionSaysAnAnswerIsNeededAndWhere(t *testing.T) {
	st := contract.DrainStatus{Phase: contract.DrainPhaseDraining, Blockers: []contract.DrainBlocker{
		{Owner: "agent:1", Name: "reviewer one", Waiting: 1, NeedsPerson: 1},
		{Owner: "agent:2", Name: "builder", Running: 1},
	}}
	got := drainPersonAction(st)
	for _, want := range []string{"Answer the approval or question", "reviewer one", "Studio", "marshal fleet"} {
		if !strings.Contains(got, want) {
			t.Errorf("action %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "builder") {
		t.Errorf("action %q names an owner that needs no person", got)
	}
	st.Blockers = st.Blockers[1:]
	if got := drainPersonAction(st); got != "" {
		t.Errorf("action = %q with nothing waiting on a person, want none", got)
	}
}

// The agent's drain report is classified against the registry: a turn parked
// on an approval shows as waiting, names the request, and the status's next
// step asks for an answer; once answered it is running again.
func TestDrainReportCountsAParkedTurnAsWaitingOnAPerson(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "reviewer", Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatal(err)
	}
	parkPermission(t, rt.reg, rt.sessionID, "skillgate-review")

	d := newFleetDrain(nil, "inst-1", "boot-1")
	d.parked = f.parkedRequestsFor
	owner := f.drainOwnerForAgent(id)
	report := []byte(`{"drainId":"op","epoch":1,"gate":"draining","members":[` +
		`{"kind":"a turn","sessionId":"` + rt.sessionID + `"},` +
		`{"kind":"a subagent","sessionId":"` + rt.sessionID + `"},` +
		`{"kind":"a watch","sessionId":"other"}],` +
		`"blockers":["a turn in ` + rt.sessionID + `"]}`)
	d.record(owner, report)

	m := d.owners[owner]
	if m == nil {
		t.Fatalf("no member recorded for %s", owner)
	}
	if m.running != 1 || m.waiting != 2 || m.needsPerson != 2 {
		t.Fatalf("running/waiting/needsPerson = %d/%d/%d, want 1/2/2", m.running, m.waiting, m.needsPerson)
	}
	if !strings.Contains(m.detail, "waiting on a person: an approval (skillgate-review) in "+rt.sessionID) ||
		!strings.Contains(m.detail, "1 still running") {
		t.Errorf("detail = %q", m.detail)
	}
	if m.work == nil || m.work.ID != rt.sessionID {
		t.Errorf("work = %+v, want the parked session", m.work)
	}

	// Answered: nothing is parked, so the same report counts as running.
	if err := f.ResolvePermission(rt.sessionID, "skillgate-review", Decision{Approved: true}); err != nil {
		t.Fatal(err)
	}
	d.record(owner, report)
	if m.running != 3 || m.waiting != 0 || m.needsPerson != 0 || m.work != nil {
		t.Fatalf("after the answer: running/waiting/needsPerson = %d/%d/%d work %+v, want 3/0/0 nil",
			m.running, m.waiting, m.needsPerson, m.work)
	}
}

// A drain held by work parked on a person says so in its status: the blocker
// counts it as waiting, and the next step asks for an answer instead of telling
// the operator to let the work finish.
func TestDrainStatusAsksForAnAnswerWhenAPersonHoldsIt(t *testing.T) {
	x := newDrainSocketFixture(t)
	d := x.f.drainOwners()
	start, err := d.c.Start(x.instance, x.pair.Pair, drainstate.Pair{}, 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	gen, _, err := d.c.RegisterOwner(x.instance, "agent:75ed", "reviewer 75ed", "boot/e1")
	if err != nil {
		t.Fatalf("RegisterOwner: %v", err)
	}
	if _, err := d.c.AcknowledgeOwner(x.instance, drainOwnerAck{
		DrainID: start.OperationID, Owner: "agent:75ed", Generation: gen, Process: "boot/e1",
		Gate: drainGateWaiting, Running: 0, Waiting: 3, NeedsPerson: 3,
		Detail: "waiting on a person: an approval (skillgate-review) in sess_1",
	}); err != nil {
		t.Fatalf("AcknowledgeOwner: %v", err)
	}

	got := x.srv.drainStatusOf(d)
	if len(got.Blockers) != 1 {
		t.Fatalf("blockers = %+v, want the one owner", got.Blockers)
	}
	b := got.Blockers[0]
	if b.Running != 0 || b.Waiting != 3 || b.NeedsPerson != 3 || !strings.Contains(b.Detail, "waiting on a person") {
		t.Errorf("blocker = %+v, want 0 running, 3 waiting, all 3 needing a person, and the detail saying so", b)
	}
	if !strings.Contains(got.Action, "Answer the approval or question") || !strings.Contains(got.Action, "reviewer 75ed") {
		t.Errorf("action = %q, want a request for an answer naming the agent", got.Action)
	}
	if strings.Contains(got.Action, "Finish or stop the work") {
		t.Errorf("action = %q still tells the operator to wait for the work", got.Action)
	}
	lines := drainWaitingLines(got)
	if len(lines) != 1 || !strings.Contains(lines[0], "waiting on a person") {
		t.Errorf("waiting lines = %q, want the person named", lines)
	}
}
