package bridge

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// studioDrainDestination is a daemon that lets the Studio ask for and withdraw
// a durable restart: its own [daemon] studio_drain_control is on, and its
// durable restart is installed (a coordinator, a readable drain store and the
// managed launcher).
func newStudioDrainDestination(t *testing.T) *drainSocketFixture {
	t.Helper()
	x := newDrainSocketFixture(t)
	x.srv.SetStudioDrainControl(true)
	return x
}

// studioStart asks the Studio's route for a durable restart of target at
// observed, through the web listener.
func studioStart(t *testing.T, s *Server, instance, target string, observed uint64) *httptest.ResponseRecorder {
	t.Helper()
	return doReq(t, s, http.MethodPost, daemonUpdateStartPath,
		map[string]string{"instanceId": instance, "targetId": target},
		map[string]string{"If-Match": formatObservation(observed)})
}

// TestStudioDrainRoutes holds the Studio's durable-restart actions to the
// settlement the socket's own routes have, and to the one thing those routes do
// not: a browser reaches them only where the destination itself opted in, and
// only through a body that carries nothing but the identity it acts for and the
// target or the operation it names.
//
// The policy is the destination's own configuration — never a project's, never
// a forwarded header — so the same request is accepted or refused by the
// daemon that would have to do the work, whether a browser reached it directly
// or a peer carried the request over its tunnel.
func TestStudioDrainRoutes(t *testing.T) {
	t.Run("the destination opts in before either action is offered", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		info := x.daemon()
		if slices.Contains(info.Capabilities, CapabilityStudioDrainControl) {
			t.Fatalf("capabilities = %v, want no %q on a daemon that has not opted in",
				info.Capabilities, CapabilityStudioDrainControl)
		}

		rec := studioStart(t, x.srv, x.instance, x.pair.ID, 0)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("start without opt-in = %d, body = %s, want 404: the action is not there", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "studio_drain_control") {
			t.Fatalf("body = %s, want it to name the setting that offers the action", rec.Body.String())
		}
		withdraw := doReq(t, x.srv, http.MethodPost, daemonUpdateWithdrawPath,
			map[string]string{"instanceId": x.instance, "drainId": "d1"}, nil)
		if withdraw.Code != http.StatusNotFound {
			t.Fatalf("withdraw without opt-in = %d, body = %s, want 404", withdraw.Code, withdraw.Body.String())
		}
		// Refusing is not recording: the daemon did what neither action asked.
		if info := x.daemon(); info.Drain == nil || info.Drain.OperationID != "" {
			t.Fatalf("drain = %+v, want no operation recorded", info.Drain)
		}

		// The operator's own setting is the whole of the opt-in.
		x.srv.SetStudioDrainControl(true)
		if info := x.daemon(); !slices.Contains(info.Capabilities, CapabilityStudioDrainControl) {
			t.Fatalf("capabilities = %v, want %q once the destination opted in and durable support is active",
				info.Capabilities, CapabilityStudioDrainControl)
		}
	})

	t.Run("the read and the peer-only routes stay as they were", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		// A Studio screen still reads what holds a restart without the actions.
		rec := doReq(t, x.srv, http.MethodGet, "/api/daemon", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/daemon = %d, body = %s", rec.Code, rec.Body.String())
		}
		var served DaemonInfo
		decodeBody(t, rec, &served)
		if served.Drain == nil || served.Drain.Staged == nil || served.Drain.Staged.ID != x.pair.ID {
			t.Fatalf("web drain = %+v, want the staged pair %q", served.Drain, x.pair.ID)
		}

		// The peer-only mutation is not a browser route: the web listener has no
		// such route, and a forward refuses it before the host is asked.
		drain := doReq(t, x.srv, http.MethodPost, daemonDrainStartPath,
			map[string]string{"instanceId": x.instance, "targetId": x.pair.ID},
			map[string]string{"If-Match": formatObservation(0)})
		if drain.Code != http.StatusNotFound {
			t.Fatalf("the web listener served %s = %d, body = %s, want 404",
				daemonDrainStartPath, drain.Code, drain.Body.String())
		}

		// The CLI keeps the socket routes with the opt-in off: the setting is
		// the browser's, and it changes nothing for the owner at the socket.
		if rec := x.start(x.pair.ID, 0); rec.Code != http.StatusOK {
			t.Fatalf("the socket drain start = %d, body = %s, want 200 with the opt-in off",
				rec.Code, rec.Body.String())
		}
	})

	t.Run("a start, its receipt and its withdrawal", func(t *testing.T) {
		x := newStudioDrainDestination(t)

		rec := studioStart(t, x.srv, x.instance, x.pair.ID, 0)
		if rec.Code != http.StatusOK {
			t.Fatalf("start = %d, body = %s", rec.Code, rec.Body.String())
		}
		started := decodeDrainAnswer(t, rec)
		if started.Error != "" {
			t.Fatalf("start refused: %s", started.Error)
		}
		if started.Drain.OperationID == "" || started.Drain.Target == nil || started.Drain.Target.ID != x.pair.ID {
			t.Fatalf("drain = %+v, want an operation for pair %q", started.Drain, x.pair.ID)
		}

		// A retry for the still-active same target is the receipt of the
		// operation already in flight, never a second one.
		again := decodeDrainAnswer(t, studioStart(t, x.srv, x.instance, x.pair.ID, 0))
		if gain := again.Drain.OperationID; gain != started.Drain.OperationID {
			t.Fatalf("retry recorded %q, want the operation in flight %q", gain, started.Drain.OperationID)
		}

		withdrawn := doReq(t, x.srv, http.MethodPost, daemonUpdateWithdrawPath,
			map[string]string{"instanceId": x.instance, "drainId": started.Drain.OperationID}, nil)
		if withdrawn.Code != http.StatusOK {
			t.Fatalf("withdraw = %d, body = %s", withdrawn.Code, withdrawn.Body.String())
		}
		settled := decodeDrainAnswer(t, withdrawn)
		if settled.Error != "" {
			t.Fatalf("withdraw refused: %s", settled.Error)
		}
		if settled.Drain.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("phase = %q, want %q", settled.Drain.Phase, contract.DrainPhaseWithdrawn)
		}

		// A late retry that still names the revision it saw before the
		// withdrawal is stale: it may not reopen what the operator took back.
		late := studioStart(t, x.srv, x.instance, x.pair.ID, 0)
		if late.Code != http.StatusConflict {
			t.Fatalf("a late retry = %d, body = %s, want 409 with the refreshed status",
				late.Code, late.Body.String())
		}
		if answer := decodeDrainAnswer(t, late); answer.Drain.Revision != settled.Drain.Revision {
			t.Fatalf("the conflict reported revision %d, want the refreshed %d",
				answer.Drain.Revision, settled.Drain.Revision)
		}

		// The explicit submit from the refreshed revision is a new operation.
		fresh := decodeDrainAnswer(t, studioStart(t, x.srv, x.instance, x.pair.ID, settled.Drain.Revision))
		if fresh.Error != "" {
			t.Fatalf("submit from the refreshed revision refused: %s", fresh.Error)
		}
		if fresh.Drain.OperationID == settled.Drain.OperationID || fresh.Drain.Phase == contract.DrainPhaseWithdrawn {
			t.Fatalf("submit from the refreshed revision = %+v, want a live new operation", fresh.Drain)
		}

		// A start with no observed revision cannot be told from a deliberate new
		// one, so it is refused rather than guessed at.
		bare := doReq(t, x.srv, http.MethodPost, daemonUpdateStartPath,
			map[string]string{"instanceId": x.instance, "targetId": x.pair.ID}, nil)
		if bare.Code != http.StatusPreconditionRequired {
			t.Fatalf("start without If-Match = %d, body = %s, want 428", bare.Code, bare.Body.String())
		}
	})

	t.Run("the body carries identity and its subject only", func(t *testing.T) {
		x := newStudioDrainDestination(t)

		// A field the route does not document is refused, so no browser can
		// supply a path, a force option or a binary to the mutation.
		for _, body := range []map[string]any{
			{"instanceId": x.instance, "targetId": x.pair.ID, "force": true},
			{"instanceId": x.instance, "targetId": x.pair.ID, "path": "/bin/sh"},
			{"instanceId": x.instance, "targetId": x.pair.ID, "pair": map[string]string{"id": "x"}},
		} {
			rec := doReq(t, x.srv, http.MethodPost, daemonUpdateStartPath, body,
				map[string]string{"If-Match": formatObservation(0)})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("start with %v = %d, body = %s, want 400", body, rec.Code, rec.Body.String())
			}
		}
		if info := x.daemon(); info.Drain == nil || info.Drain.OperationID != "" {
			t.Fatalf("a refused body recorded %+v, want no operation", info.Drain)
		}

		// The web listener's own guard still answers first: another site's page
		// and a body that is not JSON never reach the route.
		crossSite := doReq(t, x.srv, http.MethodPost, daemonUpdateStartPath,
			map[string]string{"instanceId": x.instance, "targetId": x.pair.ID},
			map[string]string{"Origin": "https://another.example", "If-Match": formatObservation(0)})
		if crossSite.Code != http.StatusForbidden {
			t.Fatalf("a cross-site start = %d, body = %s, want 403", crossSite.Code, crossSite.Body.String())
		}
		form := doReq(t, x.srv, http.MethodPost, daemonUpdateStartPath,
			map[string]string{"instanceId": x.instance, "targetId": x.pair.ID},
			map[string]string{"Content-Type": "application/x-www-form-urlencoded", "If-Match": formatObservation(0)})
		if form.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("a non-JSON start = %d, body = %s, want 415", form.Code, form.Body.String())
		}

		// Nothing a browser can reach stages, forces or recovers a generation.
		for _, path := range []string{
			"/api/daemon/stage",
			"/api/daemon/recover",
			"/api/daemon/drain/force",
			"/api/daemon/restart",
		} {
			rec := doReq(t, x.srv, http.MethodPost, path, map[string]string{}, nil)
			if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("POST %s = %d, body = %s, want no browser route", path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("a stale instance, a changed target and a stale drain", func(t *testing.T) {
		x := newStudioDrainDestination(t)

		foreign := studioStart(t, x.srv, "01f0a1b2c3d4e5f60718293a4b5c6d7e", x.pair.ID, 0)
		if foreign.Code != http.StatusConflict {
			t.Fatalf("start for another instance = %d, body = %s, want 409", foreign.Code, foreign.Body.String())
		}

		// A second build is staged under the operator's nose: the pair it names
		// is not the one this destination would activate, and the conflict says
		// which one is.
		second := x.stage("0.9.3")
		changed := studioStart(t, x.srv, x.instance, x.pair.ID, 0)
		if changed.Code != http.StatusConflict {
			t.Fatalf("start for a superseded pair = %d, body = %s, want 409", changed.Code, changed.Body.String())
		}
		answer := decodeDrainAnswer(t, changed)
		if !strings.Contains(answer.Error, second.ID) {
			t.Fatalf("error = %q, want it to name the staged pair %q", answer.Error, second.ID)
		}
		if answer.Drain.Staged == nil || answer.Drain.Staged.ID != second.ID {
			t.Fatalf("conflict drain = %+v, want the fresh status naming %q", answer.Drain, second.ID)
		}

		// An operation that settled is not withdrawn again: the late withdrawal
		// names nothing this destination holds.
		started := decodeDrainAnswer(t, studioStart(t, x.srv, x.instance, second.ID, 0))
		if started.Error != "" {
			t.Fatalf("start refused: %s", started.Error)
		}
		withdrawn := doReq(t, x.srv, http.MethodPost, daemonUpdateWithdrawPath,
			map[string]string{"instanceId": x.instance, "drainId": started.Drain.OperationID}, nil)
		if withdrawn.Code != http.StatusOK {
			t.Fatalf("withdraw = %d, body = %s", withdrawn.Code, withdrawn.Body.String())
		}
		settled := decodeDrainAnswer(t, withdrawn)
		fresh := decodeDrainAnswer(t, studioStart(t, x.srv, x.instance, second.ID, settled.Drain.Revision))
		if fresh.Error != "" {
			t.Fatalf("start after the withdrawal refused: %s", fresh.Error)
		}
		stale := doReq(t, x.srv, http.MethodPost, daemonUpdateWithdrawPath,
			map[string]string{"instanceId": x.instance, "drainId": started.Drain.OperationID}, nil)
		if stale.Code != http.StatusNotFound {
			t.Fatalf("withdraw of the settled operation = %d, body = %s, want 404", stale.Code, stale.Body.String())
		}
	})

	t.Run("a forwarded request is decided by its destination", func(t *testing.T) {
		dest := newStudioDrainDestination(t)
		tunnel := newFakeTunnel(t, dest.srv.SocketHandler())
		origin := NewServer(testFleet(t))
		origin.SetDaemonInfo(DaemonInfo{Version: "v0.0.0-test", Profile: "local", PID: 4243, StartedAt: 1700000000000})
		reportHosts(t, origin, liveHost("box", tunnel.socket))

		ifMatch := map[string]string{"If-Match": formatObservation(0)}
		rec := doReq(t, origin, http.MethodPost, hostForwardPrefix+"box"+daemonUpdateStartPath,
			map[string]string{"instanceId": dest.instance, "targetId": dest.pair.ID}, ifMatch)
		if rec.Code != http.StatusOK {
			t.Fatalf("the forwarded start = %d, body = %s, want the destination's own 200", rec.Code, rec.Body.String())
		}
		if answer := decodeDrainAnswer(t, rec); answer.Drain.OperationID == "" {
			t.Fatalf("the forwarded start recorded nothing: %+v", answer.Drain)
		}
		// The origin's own state is untouched: the operation is the destination's.
		info := doReq(t, origin, http.MethodGet, "/api/daemon", nil, nil)
		if info.Code != http.StatusOK {
			t.Fatalf("GET /api/daemon = %d, body = %s", info.Code, info.Body.String())
		}
		var carried DaemonInfo
		decodeBody(t, info, &carried)
		if carried.Drain != nil && carried.Drain.OperationID != "" {
			t.Fatalf("the origin recorded %+v, want the operation only at the destination", carried.Drain)
		}

		// A destination that has not opted in refuses the forwarded request, and
		// the origin's own setting cannot lend it the authority.
		closed := newDrainSocketFixture(t)
		closedTunnel := newFakeTunnel(t, closed.srv.SocketHandler())
		reportHosts(t, origin, liveHost("closed", closedTunnel.socket))
		refused := doReq(t, origin, http.MethodPost, hostForwardPrefix+"closed"+daemonUpdateStartPath,
			map[string]string{"instanceId": closed.instance, "targetId": closed.pair.ID}, ifMatch)
		if refused.Code != http.StatusNotFound {
			t.Fatalf("a forwarded start to a destination that did not opt in = %d, body = %s, want 404",
				refused.Code, refused.Body.String())
		}
		if info := closed.daemon(); info.Drain == nil || info.Drain.OperationID != "" {
			t.Fatalf("the closed destination recorded %+v, want no operation", info.Drain)
		}

		// The peer-only mutation stays the socket's, through a tunnel as through
		// the network: the destination is never asked.
		peerOnly := doReq(t, origin, http.MethodPost, hostForwardPrefix+"box"+daemonDrainStartPath,
			map[string]string{"instanceId": dest.instance, "targetId": dest.pair.ID}, ifMatch)
		if peerOnly.Code != http.StatusNotFound {
			t.Fatalf("a forward to %s = %d, body = %s, want 404", daemonDrainStartPath, peerOnly.Code, peerOnly.Body.String())
		}
	})

	t.Run("a replaced host alias is another instance", func(t *testing.T) {
		first := newStudioDrainDestination(t)
		second := newStudioDrainDestination(t)
		firstTunnel := newFakeTunnel(t, first.srv.SocketHandler())
		secondTunnel := newFakeTunnel(t, second.srv.SocketHandler())

		origin := NewServer(testFleet(t))
		reportHosts(t, origin, liveHost("box", firstTunnel.socket))
		ifMatch := map[string]string{"If-Match": formatObservation(0)}
		if rec := doReq(t, origin, http.MethodPost, hostForwardPrefix+"box"+daemonUpdateStartPath,
			map[string]string{"instanceId": first.instance, "targetId": first.pair.ID}, ifMatch); rec.Code != http.StatusOK {
			t.Fatalf("the forwarded start = %d, body = %s", rec.Code, rec.Body.String())
		}

		// The alias is replaced while a Studio screen still holds the instance it
		// was talking to. The new destination is not that instance, and the
		// request that names the old one cannot be applied to it.
		reportHosts(t, origin, liveHost("box", secondTunnel.socket))
		replaced := doReq(t, origin, http.MethodPost, hostForwardPrefix+"box"+daemonUpdateStartPath,
			map[string]string{"instanceId": first.instance, "targetId": first.pair.ID}, ifMatch)
		if replaced.Code != http.StatusConflict {
			t.Fatalf("a start naming the replaced instance = %d, body = %s, want 409",
				replaced.Code, replaced.Body.String())
		}
		if info := second.daemon(); info.Drain == nil || info.Drain.OperationID != "" {
			t.Fatalf("the replacement destination recorded %+v, want no operation", info.Drain)
		}

		// The screen that re-read the alias names the instance it found, and that
		// request is the new destination's own.
		accepted := doReq(t, origin, http.MethodPost, hostForwardPrefix+"box"+daemonUpdateStartPath,
			map[string]string{"instanceId": second.instance, "targetId": second.pair.ID}, ifMatch)
		if accepted.Code != http.StatusOK {
			t.Fatalf("a start naming the destination found at the alias = %d, body = %s",
				accepted.Code, accepted.Body.String())
		}
	})
}

// TestASettledActivationNamesThePairItRuns holds the status an operator reads
// after activation to the pair the daemon is actually serving. The record that
// committed `active` names it; the catalog's active pair may not have been
// written yet, and a status that omitted Running would tell a person the update
// is active while claiming nothing is running.
func TestASettledActivationNamesThePairItRuns(t *testing.T) {
	x := newDrainSocketFixture(t)

	if rec := x.start(x.pair.ID, 0); rec.Code != http.StatusOK {
		t.Fatalf("start = %d, body = %s", rec.Code, rec.Body.String())
	}
	started := x.daemon().Drain
	if started == nil || started.OperationID == "" {
		t.Fatalf("drain = %+v, want a recorded operation", started)
	}
	if started.Running != nil {
		t.Fatalf("running = %+v before activation, want none", started.Running)
	}

	sealOwners(t, x.c, x.instance)
	if _, err := x.c.TryActivate(x.instance, started.OperationID, x.pair.ID); err != nil {
		t.Fatalf("TryActivate: %v", err)
	}

	// Readiness is the daemon's own write of `active` once the requested pair is
	// serving, and the coordinator then adopts the record it now holds. Without
	// that write the operation is still `activating`, so this is the step that
	// makes "the update is active" and "this pair runs" the same statement.
	store := drainstate.New(x.stateDir, x.instance)
	rec, err := store.Load()
	if err != nil {
		t.Fatalf("load the drain record: %v", err)
	}
	next := rec
	next.Phase = drainstate.PhaseActive
	next.SourceBootID = drainSocketBoot
	if err := store.CompareAndSave(rec.Revision, next); err != nil {
		t.Fatalf("record the activation as active: %v", err)
	}
	if err := x.c.adoptRecord(); err != nil {
		t.Fatalf("adopt the readiness report: %v", err)
	}

	settled := x.daemon().Drain
	if settled == nil || settled.Phase != contract.DrainPhaseActive {
		t.Fatalf("drain = %+v, want phase %q", settled, contract.DrainPhaseActive)
	}
	if settled.Target == nil || settled.Target.ID != x.pair.ID {
		t.Fatalf("target = %+v, want the requested pair %s", settled.Target, x.pair.ID)
	}
	if settled.Running == nil || settled.Running.ID != x.pair.ID {
		t.Fatalf("running = %+v, want the activated pair %s", settled.Running, x.pair.ID)
	}
}
