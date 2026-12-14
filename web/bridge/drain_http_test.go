package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// drainSocketBoot is the process generation the socket fixture's coordinator
// records its transitions under.
const drainSocketBoot = "boot-drain-socket"

// drainSocketFixture is a daemon that can serve a durable restart: a fleet with
// the instance's coordinator installed, a drain store it can read, the managed
// launcher a committed activation hands over to, and one staged pair.
type drainSocketFixture struct {
	t        *testing.T
	f        *Fleet
	c        *drainCoordinator
	srv      *Server
	dir      string // the instance's private directory
	stateDir string
	instance string
	pair     drainstate.Target
}

func newDrainSocketFixture(t *testing.T) *drainSocketFixture {
	t.Helper()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	ws := NewWorkspace(filepath.Join(dir, "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	f := NewFleet(ws, "unused", nil, stateDir, Limits{}, "v0.0.0-test")
	t.Cleanup(f.Close)

	srv := NewServer(f)
	srv.SetDaemonInfo(DaemonInfo{Version: "v0.0.0-test", Profile: "local", PID: 4242, StartedAt: 1700000000000})
	instance := srv.instanceIdentity()
	if instance == "" {
		t.Fatalf("the daemon minted no instance identity: %v", srv.instanceErr)
	}
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    drainstate.New(stateDir, instance),
		InstanceID: instance,
		BootID:     drainSocketBoot,
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:      drainTestIDs(),
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	f.SetDrainCoordinator(c)

	// The managed launcher lives beside the state directory, not in it
	// (internal/daemon.PathsForInstance): a committed activation hands the next
	// generation to it.
	if err := os.MkdirAll(filepath.Join(dir, "launcher"), 0o700); err != nil {
		t.Fatalf("make the launcher directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "launcher", "marshal"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write the launcher: %v", err)
	}

	pair, err := drainstate.StagePair(stateDir, drainSocketBuild(t, "0.9.2"))
	if err != nil {
		t.Fatalf("stage a pair: %v", err)
	}
	return &drainSocketFixture{t: t, f: f, c: c, srv: srv, dir: dir, stateDir: stateDir, instance: instance, pair: pair}
}

// drainSocketBuild is one build directory: the two artifacts a pair is made
// of, both reporting version. Nothing here is executed except its --version.
func drainSocketBuild(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{drainstate.ArtifactMarshal, drainstate.ArtifactWebbridge} {
		body := "#!/bin/sh\necho \"" + name + " " + version + "\"\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

// stage stages another build and makes it the catalog's selection.
func (x *drainSocketFixture) stage(version string) drainstate.Target {
	x.t.Helper()
	pair, err := drainstate.StagePair(x.stateDir, drainSocketBuild(x.t, version))
	if err != nil {
		x.t.Fatalf("stage %s: %v", version, err)
	}
	return pair
}

// daemon reads GET /api/daemon through the socket handler.
func (x *drainSocketFixture) daemon() DaemonInfo {
	x.t.Helper()
	rec := viaHandler(x.t, x.srv.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		x.t.Fatalf("GET /api/daemon = %d, body = %s", rec.Code, rec.Body.String())
	}
	var info DaemonInfo
	decodeBody(x.t, rec, &info)
	return info
}

// drainRequest issues one drain mutation through the socket handler.
func (x *drainSocketFixture) drainRequest(path string, body any, ifMatch string) *httptest.ResponseRecorder {
	x.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		x.t.Fatalf("marshal %s: %v", path, err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	rec := httptest.NewRecorder()
	x.srv.SocketHandler().ServeHTTP(rec, req)
	return rec
}

// start asks for a durable restart of target at observed.
func (x *drainSocketFixture) start(target string, observed uint64) *httptest.ResponseRecorder {
	x.t.Helper()
	return x.drainRequest(daemonDrainStartPath,
		map[string]string{"instanceId": x.instance, "targetId": target}, formatObservation(observed))
}

// withdraw withdraws drainID.
func (x *drainSocketFixture) withdraw(drainID string) *httptest.ResponseRecorder {
	x.t.Helper()
	return x.drainRequest(daemonDrainWithdrawPath,
		map[string]string{"instanceId": x.instance, "drainId": drainID}, "")
}

// formatObservation renders the journal revision a caller observed as the
// If-Match value the compare-and-start compares against.
func formatObservation(revision uint64) string {
	return strconv.FormatUint(revision, 10)
}

// decodeDrainAnswer decodes one mutation's answer.
func decodeDrainAnswer(t *testing.T, rec *httptest.ResponseRecorder) drainAnswer {
	t.Helper()
	var answer drainAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the drain answer %q: %v", rec.Body.String(), err)
	}
	return answer
}

// TestDrainSocket holds the durable restart's own routes to what the CLI and
// the Studio use them for: the status a caller reads, the start that records
// the intent, the withdrawal that takes it back, and the three surfaces that
// must not serve either mutation.
func TestDrainSocket(t *testing.T) {
	t.Run("status reports the staged pair and the capability", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		info := x.daemon()
		if !slices.Contains(info.Capabilities, CapabilityDurableRestartDrain) {
			t.Fatalf("capabilities = %v, want %q: a daemon with a coordinator, a store and a launcher serves durable restarts",
				info.Capabilities, CapabilityDurableRestartDrain)
		}
		if info.Drain == nil {
			t.Fatal("GET /api/daemon reported no drain on a daemon that staged a pair")
		}
		if info.Drain.Staged == nil || info.Drain.Staged.ID != x.pair.ID {
			t.Fatalf("drain.staged = %+v, want pair %q", info.Drain.Staged, x.pair.ID)
		}
		if info.Drain.Phase != "" || info.Drain.OperationID != "" {
			t.Fatalf("drain = %+v, want no operation recorded: staging is not a request", *info.Drain)
		}

		// The read is an ordinary /api/ route: the web listener serves it too, so
		// a Studio screen can show what holds a restart without the socket.
		rec := doReq(t, x.srv, http.MethodGet, "/api/daemon", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("web /api/daemon = %d, body = %s", rec.Code, rec.Body.String())
		}
		var served DaemonInfo
		decodeBody(t, rec, &served)
		if served.Drain == nil || served.Drain.Staged == nil || served.Drain.Staged.ID != x.pair.ID {
			t.Fatalf("web drain = %+v, want the staged pair %q", served.Drain, x.pair.ID)
		}
	})

	t.Run("a start is accepted and repeated", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		rec := x.start(x.pair.ID, 0)
		if rec.Code != http.StatusOK {
			t.Fatalf("start = %d, body = %s", rec.Code, rec.Body.String())
		}
		first := decodeDrainAnswer(t, rec)
		if first.Error != "" {
			t.Fatalf("start refused: %s", first.Error)
		}
		if first.Drain.OperationID == "" {
			t.Fatal("start recorded no operation")
		}
		if first.Drain.Phase != contract.DrainPhaseInstalling && first.Drain.Phase != contract.DrainPhaseDraining {
			t.Fatalf("phase = %q, want the request recorded and closing admission", first.Drain.Phase)
		}
		if first.Drain.Target == nil || first.Drain.Target.ID != x.pair.ID {
			t.Fatalf("target = %+v, want pair %q", first.Drain.Target, x.pair.ID)
		}

		// A caller that lost the first answer repeats it: the same request is the
		// same operation, never a second one.
		again := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
		if again.Error != "" {
			t.Fatalf("repeated start refused: %s", again.Error)
		}
		if again.Drain.OperationID != first.Drain.OperationID {
			t.Fatalf("repeated start recorded %q, want the operation already in flight %q",
				again.Drain.OperationID, first.Drain.OperationID)
		}

		// The status now reports that operation, with the pair it is for.
		info := x.daemon()
		if info.Drain == nil || info.Drain.OperationID != first.Drain.OperationID {
			t.Fatalf("status drain = %+v, want operation %q", info.Drain, first.Drain.OperationID)
		}
		if info.Drain.Target == nil || info.Drain.Target.ID != x.pair.ID {
			t.Fatalf("status target = %+v, want pair %q", info.Drain.Target, x.pair.ID)
		}
	})

	t.Run("a start without the observed revision is refused", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		rec := x.drainRequest(daemonDrainStartPath,
			map[string]string{"instanceId": x.instance, "targetId": x.pair.ID}, "")
		if rec.Code != http.StatusPreconditionRequired {
			t.Fatalf("start without If-Match = %d, body = %s, want 428", rec.Code, rec.Body.String())
		}
		if answer := decodeDrainAnswer(t, rec); answer.Error == "" {
			t.Fatal("a start without the observed revision reported no error")
		}
		if info := x.daemon(); info.Drain == nil || info.Drain.OperationID != "" {
			t.Fatalf("a refused start recorded %+v, want no operation", info.Drain)
		}
	})

	t.Run("a competing target is refused with the operation", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		first := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
		if first.Error != "" {
			t.Fatalf("start refused: %s", first.Error)
		}
		// A second build is staged under the waiting operation, and the operator
		// asks for it: one instance activates one build at a time.
		second := x.stage("0.9.3")
		rec := x.start(second.ID, 0)
		if rec.Code != http.StatusConflict {
			t.Fatalf("start for a competing target = %d, body = %s, want 409", rec.Code, rec.Body.String())
		}
		answer := decodeDrainAnswer(t, rec)
		if answer.Error == "" {
			t.Fatal("a competing target was refused without a reason")
		}
		if answer.Drain.OperationID != first.Drain.OperationID {
			t.Fatalf("refusal reported operation %q, want the one in flight %q",
				answer.Drain.OperationID, first.Drain.OperationID)
		}
		if answer.Drain.Target == nil || answer.Drain.Target.ID != x.pair.ID {
			t.Fatalf("refusal reported target %+v, want the pair the operation recorded %q",
				answer.Drain.Target, x.pair.ID)
		}
	})

	t.Run("a withdrawal settles and repeats", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		started := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
		if started.Error != "" {
			t.Fatalf("start refused: %s", started.Error)
		}
		rec := x.withdraw(started.Drain.OperationID)
		if rec.Code != http.StatusOK {
			t.Fatalf("withdraw = %d, body = %s", rec.Code, rec.Body.String())
		}
		withdrawn := decodeDrainAnswer(t, rec)
		if withdrawn.Error != "" {
			t.Fatalf("withdraw refused: %s", withdrawn.Error)
		}
		if withdrawn.Drain.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("phase = %q, want %q: no owner was registered to thaw", withdrawn.Drain.Phase, contract.DrainPhaseWithdrawn)
		}

		// A caller that lost the answer repeats the withdrawal: it reports the
		// state the first one reached rather than acting twice.
		again := decodeDrainAnswer(t, x.withdraw(started.Drain.OperationID))
		if again.Error != "" {
			t.Fatalf("repeated withdraw refused: %s", again.Error)
		}
		if again.Drain.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("repeated withdraw phase = %q, want %q", again.Drain.Phase, contract.DrainPhaseWithdrawn)
		}
	})

	t.Run("a withdrawal during activation is refused", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		started := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
		if started.Error != "" {
			t.Fatalf("start refused: %s", started.Error)
		}
		// Nothing is registered, so the owner set is complete once the caller
		// says it is; the activation then commits as the CLI would drive it.
		if _, err := x.c.SealOwners(x.instance); err != nil {
			t.Fatalf("SealOwners: %v", err)
		}
		active, err := x.c.TryActivate(x.instance, started.Drain.OperationID, x.pair.ID)
		if err != nil {
			t.Fatalf("TryActivate: %v", err)
		}
		if active.Phase != contract.DrainPhaseActivating {
			t.Fatalf("phase = %q, want %q", active.Phase, contract.DrainPhaseActivating)
		}

		rec := x.withdraw(started.Drain.OperationID)
		if rec.Code != http.StatusConflict {
			t.Fatalf("withdraw during activation = %d, body = %s, want 409", rec.Code, rec.Body.String())
		}
		answer := decodeDrainAnswer(t, rec)
		if answer.Error == "" {
			t.Fatal("a withdrawal during activation reported no reason")
		}
		if !strings.Contains(strings.ToLower(answer.Error), "activat") {
			t.Fatalf("error = %q, want it to name activation", answer.Error)
		}
		if answer.Drain.Phase != contract.DrainPhaseActivating {
			t.Fatalf("refusal reported phase %q, want %q", answer.Drain.Phase, contract.DrainPhaseActivating)
		}
	})

	t.Run("an explicit retry after a refusal is a new operation", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		started := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
		if started.Error != "" {
			t.Fatalf("start refused: %s", started.Error)
		}
		withdrawn := decodeDrainAnswer(t, x.withdraw(started.Drain.OperationID))
		if withdrawn.Error != "" {
			t.Fatalf("withdraw refused: %s", withdrawn.Error)
		}

		// The operator asks again from the revision the withdrawal settled at:
		// that is a new request linked to the outcome it retries, never a reuse
		// of the withdrawn operation's identity.
		retried := x.start(x.pair.ID, withdrawn.Drain.Revision)
		if retried.Code != http.StatusOK {
			t.Fatalf("explicit retry = %d, body = %s", retried.Code, retried.Body.String())
		}
		answer := decodeDrainAnswer(t, retried)
		if answer.Error != "" {
			t.Fatalf("explicit retry refused: %s", answer.Error)
		}
		if answer.Drain.OperationID == started.Drain.OperationID {
			t.Fatalf("explicit retry reused operation %q", answer.Drain.OperationID)
		}
		if answer.Drain.Phase == contract.DrainPhaseWithdrawn {
			t.Fatalf("explicit retry settled as %q, want a live request", answer.Drain.Phase)
		}

		// A delayed copy of the same request, still naming the live operation's
		// target, is the identical retry: it answers that operation rather than
		// adding a third one. Only a request after the operation settled is a
		// new operation.
		delayed := x.start(x.pair.ID, 0)
		if delayed.Code != http.StatusOK {
			t.Fatalf("delayed identical start = %d, body = %s", delayed.Code, delayed.Body.String())
		}
		if again := decodeDrainAnswer(t, delayed); again.Drain.OperationID != answer.Drain.OperationID {
			t.Fatalf("delayed identical start recorded %q, want the operation already in flight %q",
				again.Drain.OperationID, answer.Drain.OperationID)
		}
	})

	t.Run("a status read never activates a generation", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		started := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
		if started.Error != "" {
			t.Fatalf("start refused: %s", started.Error)
		}
		// Everything an activation needs is in place: the owner set is complete
		// and nothing is reserved. Only an explicit request may commit it.
		if _, err := x.c.SealOwners(x.instance); err != nil {
			t.Fatalf("SealOwners: %v", err)
		}
		for i := 0; i < 3; i++ {
			info := x.daemon()
			if info.Drain == nil {
				t.Fatal("the drain disappeared")
			}
			if info.Drain.Phase == contract.DrainPhaseActivating || info.Drain.Phase == contract.DrainPhaseActive {
				t.Fatalf("read %d reported phase %q: a status read activated the generation", i+1, info.Drain.Phase)
			}
		}
		select {
		case sr := <-x.f.SelfRestarts():
			t.Fatalf("a status read fired a self restart: %+v", sr)
		default:
		}
	})

	t.Run("both mutations stay the socket's own", func(t *testing.T) {
		x := newDrainSocketFixture(t)
		for _, path := range []string{daemonDrainStartPath, daemonDrainWithdrawPath} {
			if !socketOnly(path) {
				t.Errorf("socketOnly(%q) = false: a host forward would carry it", path)
			}
			rec := doReq(t, x.srv, http.MethodPost, path, map[string]string{"instanceId": x.instance}, nil)
			if rec.Code != http.StatusNotFound {
				t.Errorf("web %s = %d, want 404: the network listener never drains a daemon", path, rec.Code)
			}
		}

		// A host forward is not the owner either: it answers as an unknown route,
		// and the host's tunnel never sees the request.
		tunnel := newFakeTunnel(t, http.NotFoundHandler())
		reportHosts(t, x.srv, contract.DaemonHost{Name: "alpha", SSH: "alpha.example.com", State: contract.HostLive, Socket: tunnel.socket})
		for _, path := range []string{daemonDrainStartPath, daemonDrainWithdrawPath} {
			req := httptest.NewRequest(http.MethodPost, "/api/hosts/alpha"+path, strings.NewReader(`{"instanceId":"x"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			x.srv.SocketHandler().ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Errorf("forwarded %s = %d, want 404", path, rec.Code)
			}
		}
		select {
		case seen := <-tunnel.seen:
			t.Fatalf("the host's tunnel saw %s %s, want no forwarded drain", seen.method, seen.path)
		default:
		}
	})

	t.Run("a daemon without a coordinator serves no drain", func(t *testing.T) {
		// The legacy shape: a server whose fleet has no coordinator installed.
		// It reports no drain and no capability, and both mutations are refused
		// rather than answered with a fallback restart.
		s := daemonTestServer(t)
		info := func() DaemonInfo {
			rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
			var got DaemonInfo
			decodeBody(t, rec, &got)
			return got
		}()
		if info.Drain != nil {
			t.Fatalf("a daemon with no coordinator reported drain %+v", *info.Drain)
		}
		if slices.Contains(info.Capabilities, CapabilityDurableRestartDrain) {
			t.Fatalf("capabilities = %v, want no %q", info.Capabilities, CapabilityDurableRestartDrain)
		}
		for _, path := range []string{daemonDrainStartPath, daemonDrainWithdrawPath, daemonDrainSupersedePath} {
			body, err := json.Marshal(map[string]string{"instanceId": info.InstanceID, "targetId": "pair-1", "drainId": "op-1"})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.SocketHandler().ServeHTTP(rec, req)
			if rec.Code != http.StatusNotImplemented {
				t.Errorf("%s = %d, body = %s, want 501", path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("a waiting drain is superseded at the staged pair", func(t *testing.T) {
		x := newDrainSocketFixture(t)

		started := decodeDrainAnswer(t, x.start(x.pair.ID, 0))
		if started.Error != "" {
			t.Fatalf("start refused: %s", started.Error)
		}
		// A newer build is staged while the operation waits, and the operator
		// retargets it rather than withdrawing and asking again.
		second := x.stage("0.9.3")
		rec := x.drainRequest(daemonDrainSupersedePath, map[string]string{
			"instanceId": x.instance,
			"drainId":    started.Drain.OperationID,
			"targetId":   second.ID,
		}, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("supersede = %d, body = %s", rec.Code, rec.Body.String())
		}
		answer := decodeDrainAnswer(t, rec)
		if answer.Error != "" {
			t.Fatalf("supersede refused: %s", answer.Error)
		}
		if answer.Drain.OperationID != started.Drain.OperationID {
			t.Fatalf("supersede recorded operation %q, want the waiting one %q",
				answer.Drain.OperationID, started.Drain.OperationID)
		}
		if answer.Drain.Target == nil || answer.Drain.Target.ID != second.ID {
			t.Fatalf("target = %+v, want the staged pair %q", answer.Drain.Target, second.ID)
		}
		if answer.Drain.Phase != contract.DrainPhaseInstalling && answer.Drain.Phase != contract.DrainPhaseDraining {
			t.Fatalf("phase = %q, want the operation still waiting", answer.Drain.Phase)
		}

		// A pair this daemon did not stage is refused, and the record keeps the
		// pair it has.
		refused := x.drainRequest(daemonDrainSupersedePath, map[string]string{
			"instanceId": x.instance,
			"drainId":    started.Drain.OperationID,
			"targetId":   "pair-not-staged",
		}, "")
		if refused.Code != http.StatusConflict {
			t.Fatalf("supersede to an unstaged pair = %d, body = %s, want 409", refused.Code, refused.Body.String())
		}
		if got := decodeDrainAnswer(t, refused).Drain.Target; got == nil || got.ID != second.ID {
			t.Fatalf("a refused supersede changed the target to %+v", got)
		}

		// The route is the socket's own: the network listener answers 404, for
		// the same reason the other two mutations are not served there.
		if web := doReq(t, x.srv, http.MethodPost, daemonDrainSupersedePath,
			map[string]string{"instanceId": x.instance, "drainId": started.Drain.OperationID, "targetId": second.ID}, nil); web.Code != http.StatusNotFound {
			t.Fatalf("web %s = %d, want 404: a drain is the daemon owner's decision", daemonDrainSupersedePath, web.Code)
		}
	})
}
