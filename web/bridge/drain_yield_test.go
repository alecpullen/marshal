package bridge

// Asking a drain to yield running Factory worker turns (R5).
//
// A yield is the operator's explicit request and never the default. It is
// recorded on the operation before anything is asked of a worker turn, it
// survives a daemon restart because it is in the durable record, and it cannot
// be unset: withdrawing the drain is the way back.

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"marshal/web/bridge/drainstate"
)

// startYield asks for a durable restart of target at observed, with the
// operator's yield request.
func (x *drainSocketFixture) startYield(target string, observed uint64, yield bool) *httptest.ResponseRecorder {
	x.t.Helper()
	return x.drainRequest(daemonDrainStartPath, map[string]any{
		"instanceId": x.instance,
		"targetId":   target,
		"yield":      yield,
	}, formatObservation(observed))
}

// yield asks the drain the fixture holds to yield, through the socket route.
func (x *drainSocketFixture) yield(drainID string) *httptest.ResponseRecorder {
	x.t.Helper()
	return x.drainRequest(daemonDrainYieldPath,
		map[string]string{"instanceId": x.instance, "drainId": drainID}, "")
}

// record reads the instance's durable record back from disk, so a test proves
// the yield is in the record and not only in this process's status.
func (x *drainSocketFixture) record() drainstate.Record {
	x.t.Helper()
	rec, err := drainstate.New(x.stateDir, x.instance).Load()
	if err != nil {
		x.t.Fatalf("read the drain record: %v", err)
	}
	return rec
}

// TestDrainRecordsAYieldAtStart: `--drain --yield` records the operator's
// request on the new operation, in the durable record and in the status.
func TestDrainRecordsAYieldAtStart(t *testing.T) {
	x := newDrainSocketFixture(t)

	rec := x.startYield(x.pair.ID, 0, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("start with a yield = %d, body = %s", rec.Code, rec.Body.String())
	}
	answer := decodeDrainAnswer(t, rec)
	if answer.Error != "" {
		t.Fatalf("start with a yield refused: %s", answer.Error)
	}
	if !answer.Drain.Yield {
		t.Fatalf("status = %+v, want yield recorded on the operation", answer.Drain)
	}
	if stored := x.record(); !stored.Yield {
		t.Fatalf("record = %+v, want yield on the durable operation", stored)
	}
	if info := x.daemon(); info.Drain == nil || !info.Drain.Yield {
		t.Fatalf("daemon drain = %+v, want the yield in the status a screen reads", info.Drain)
	}

	// A drain that did not ask records no yield: it is never the default.
	y := newDrainSocketFixture(t)
	plain := decodeDrainAnswer(t, y.start(y.pair.ID, 0))
	if plain.Error != "" {
		t.Fatalf("plain start refused: %s", plain.Error)
	}
	if plain.Drain.Yield {
		t.Fatalf("status = %+v, want no yield on a drain that did not ask", plain.Drain)
	}
	if stored := y.record(); stored.Yield {
		t.Fatalf("record = %+v, want no yield on a drain that did not ask", stored)
	}
}

// TestYieldCanBeSetOnAWaitingDrain: a drain already waiting takes the request
// afterwards, in one durable commit naming the operation.
func TestYieldCanBeSetOnAWaitingDrain(t *testing.T) {
	x := newDrainSocketFixture(t)

	started := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
	if started.Drain.OperationID == "" {
		t.Fatal("start recorded no operation")
	}
	if started.Drain.Yield {
		t.Fatalf("status = %+v, want no yield before it is asked for", started.Drain)
	}
	before := started.Drain.Revision

	rec := x.yield(started.Drain.OperationID)
	if rec.Code != http.StatusOK {
		t.Fatalf("yield = %d, body = %s", rec.Code, rec.Body.String())
	}
	set := decodeDrainAnswer(t, rec)
	if set.Error != "" {
		t.Fatalf("yield refused: %s", set.Error)
	}
	if !set.Drain.Yield {
		t.Fatalf("status = %+v, want the yield recorded", set.Drain)
	}
	if set.Drain.OperationID != started.Drain.OperationID {
		t.Fatalf("operation = %q, want the same one %q", set.Drain.OperationID, started.Drain.OperationID)
	}
	if set.Drain.Revision == before {
		t.Fatalf("revision = %d, want a new revision for the new fact", set.Drain.Revision)
	}
	if stored := x.record(); !stored.Yield || stored.RequestID != started.Drain.OperationID {
		t.Fatalf("record = %+v, want the yield on operation %q", stored, started.Drain.OperationID)
	}

	// Repeating it is the same request: the operation is reported, not written
	// again.
	again := decodeDrainAnswer(t, x.yield(started.Drain.OperationID))
	if again.Error != "" {
		t.Fatalf("repeated yield refused: %s", again.Error)
	}
	if again.Drain.Revision != set.Drain.Revision {
		t.Fatalf("repeated yield revision = %d, want %d: a repeat is not a new fact",
			again.Drain.Revision, set.Drain.Revision)
	}
}

// TestYieldCannotBeUnset: there is no body that clears a yield, and the request
// does not clear it either. Withdrawing the drain is the way back.
func TestYieldCannotBeUnset(t *testing.T) {
	x := newDrainSocketFixture(t)

	started := decodeDrainAnswer(t, x.startYield(x.pair.ID, 0, true))
	if !started.Drain.Yield {
		t.Fatalf("status = %+v, want the yield recorded", started.Drain)
	}

	// The same request arriving again without the yield is a repeat of the
	// operation, not a request to clear it.
	repeated := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
	if repeated.Error != "" {
		t.Fatalf("repeated start refused: %s", repeated.Error)
	}
	if !repeated.Drain.Yield {
		t.Fatalf("status = %+v, want the yield kept: it cannot be unset", repeated.Drain)
	}

	// A supersede retargets the operation and keeps the request with it: the
	// operator asked for a yield on this operation, not on one pair.
	next := x.stage("0.9.3")
	sup := x.drainRequest(daemonDrainSupersedePath, map[string]string{
		"instanceId": x.instance,
		"drainId":    started.Drain.OperationID,
		"targetId":   next.ID,
	}, "")
	if sup.Code != http.StatusOK {
		t.Fatalf("supersede = %d, body = %s", sup.Code, sup.Body.String())
	}
	superseded := decodeDrainAnswer(t, sup)
	if superseded.Error != "" {
		t.Fatalf("supersede refused: %s", superseded.Error)
	}
	if !superseded.Drain.Yield {
		t.Fatalf("status = %+v, want the yield kept across a retarget", superseded.Drain)
	}
	if stored := x.record(); !stored.Yield {
		t.Fatalf("record = %+v, want the yield kept in the record", stored)
	}
}

// TestStudioYieldNeedsTheHostOptIn: a browser reaches the yield only where the
// destination itself opted in to the Studio's durable-restart actions, and the
// socket keeps serving it either way.
func TestStudioYieldNeedsTheHostOptIn(t *testing.T) {
	x := newDrainSocketFixture(t)
	started := decodeDrainAnswer(t, x.start(x.pair.ID, 0))

	// No opt-in: the route is not there for a browser, and it says which setting
	// puts it there.
	off := doReq(t, x.srv, http.MethodPost, daemonUpdateYieldPath,
		map[string]string{"instanceId": x.instance, "drainId": started.Drain.OperationID}, nil)
	if off.Code != http.StatusNotFound {
		t.Fatalf("Studio yield without opt-in = %d, body = %s, want 404", off.Code, off.Body.String())
	}
	if info := x.daemon(); info.Drain == nil || info.Drain.Yield {
		t.Fatalf("drain = %+v, want no yield recorded by a refused action", info.Drain)
	}

	// The socket still serves it: the setting is the browser's, not the owner's.
	if rec := x.yield(started.Drain.OperationID); rec.Code != http.StatusOK {
		t.Fatalf("socket yield = %d, body = %s, want 200 with the opt-in off",
			rec.Code, rec.Body.String())
	}

	// The host-level opt-in is the whole of it.
	y := newDrainSocketDestination(t)
	held := decodeDrainAnswer(t, y.start(y.pair.ID, 0))
	on := doReq(t, y.srv, http.MethodPost, daemonUpdateYieldPath,
		map[string]string{"instanceId": y.instance, "drainId": held.Drain.OperationID}, nil)
	if on.Code != http.StatusOK {
		t.Fatalf("Studio yield = %d, body = %s", on.Code, on.Body.String())
	}
	answer := decodeDrainAnswer(t, on)
	if answer.Error != "" {
		t.Fatalf("Studio yield refused: %s", answer.Error)
	}
	if !answer.Drain.Yield {
		t.Fatalf("status = %+v, want the yield recorded", answer.Drain)
	}

	// A body carrying a field the route does not document is refused: a browser
	// cannot smuggle a pair, a path or a force option into a yield.
	smuggled := doReq(t, y.srv, http.MethodPost, daemonUpdateYieldPath,
		map[string]any{"instanceId": y.instance, "drainId": held.Drain.OperationID, "force": true}, nil)
	if smuggled.Code != http.StatusBadRequest {
		t.Fatalf("Studio yield with an unknown field = %d, body = %s, want 400",
			smuggled.Code, smuggled.Body.String())
	}
}

// newDrainSocketDestination is a fixture whose daemon has opted in to the
// Studio's durable-restart actions.
func newDrainSocketDestination(t *testing.T) *drainSocketFixture {
	t.Helper()
	x := newDrainSocketFixture(t)
	x.srv.SetStudioDrainControl(true)
	return x
}
