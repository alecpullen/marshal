package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"marshal/web/bridge/contract"
)

// hostAnsweringID is a host whose daemon answers GET /api/daemon with id, and
// every other request with a plain ok, so a test never has to care which of
// the two a probe or a forward reached.
func hostAnsweringID(t *testing.T, id string) *fakeTunnel {
	t.Helper()
	return newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/daemon" {
			writeJSON(w, http.StatusOK, contract.DaemonInfo{
				InstanceID:   id,
				Capabilities: []string{contract.CapabilityInstanceIdentity, contract.CapabilityWorkRefs},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
}

// daemonServerWithState is a daemon over stateDir, so a test can restart one
// on the same private state and see what survived.
func daemonServerWithState(t *testing.T, stateDir string) *Server {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	f := NewFleet(ws, "unused", nil, stateDir, Limits{}, "test")
	t.Cleanup(f.Close)
	s := NewServer(f)
	s.SetDaemonInfo(DaemonInfo{Version: "test", Profile: "local", PID: 1, StartedAt: 1, Socket: "/tmp/daemon.sock"})
	return s
}

// daemonInfoOf reads GET /api/daemon on the socket.
func daemonInfoOf(t *testing.T, s *Server) DaemonInfo {
	t.Helper()
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		t.Fatalf("socket /api/daemon = %d, body = %s", rec.Code, rec.Body.String())
	}
	var info DaemonInfo
	decodeBody(t, rec, &info)
	return info
}

// resolveRef resolves one work reference through the route a client uses.
func resolveRef(t *testing.T, s *Server, ref contract.WorkRef) contract.WorkTarget {
	t.Helper()
	rec := doReq(t, s, http.MethodPost, workResolvePath, ref, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST %s = %d, body = %s", workResolvePath, rec.Code, rec.Body.String())
	}
	var target contract.WorkTarget
	if err := json.Unmarshal(rec.Body.Bytes(), &target); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return target
}

// hostsOf reads GET /api/hosts: the hosts and the instances behind them.
func hostsOf(t *testing.T, s *Server) contract.HostList {
	t.Helper()
	rec := doReq(t, s, http.MethodGet, hostsPath, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, body = %s", hostsPath, rec.Code, rec.Body.String())
	}
	var list contract.HostList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return list
}

// hostNamed is one host from a host list.
func hostNamed(t *testing.T, list contract.HostList, name string) contract.DaemonHost {
	t.Helper()
	for _, host := range list.Hosts {
		if host.Name == name {
			return host
		}
	}
	t.Fatalf("the host list names no %s: %+v", name, list.Hosts)
	return contract.DaemonHost{}
}

// TestTheDaemonMintsOneInstanceIdentity: a daemon names itself with an opaque
// ID it keeps in private state, and advertises the two capabilities that
// depend on one (federation plan 4, task 1).
func TestTheDaemonMintsOneInstanceIdentity(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))

	first := daemonInfoOf(t, s)
	if len(first.InstanceID) != 2*instanceIDBytes {
		t.Fatalf("instanceId = %q, want %d hex characters", first.InstanceID, 2*instanceIDBytes)
	}
	if again := daemonInfoOf(t, s); again.InstanceID != first.InstanceID {
		t.Fatalf("instanceId = %q then %q, want one identity per daemon", first.InstanceID, again.InstanceID)
	}
	want := []string{
		contract.CapabilitySendReceipts,
		// The operator's explicit pause and resume over a retained record
		// (plan 1.3's closing gap): a property of the daemon's routes rather
		// than of its identity, so it is listed before them.
		contract.CapabilityRecoveryControl,
		contract.CapabilityInstanceIdentity,
		contract.CapabilityWorkRefs,
		// The server setup report (plan 6 task 2) rides on the instance
		// identity, as every capability after the first does.
		contract.CapabilityServerChecks,
	}
	if strings.Join(first.Capabilities, ",") != strings.Join(want, ",") {
		t.Fatalf("capabilities = %v, want %v", first.Capabilities, want)
	}
}

// TestTheDaemonIdentitySurvivesARestart: the identity is private state, so the
// same state directory is the same daemon across a restart, and another
// directory is another daemon — a socket that moved, a URL that changed and a
// relabeled alias are none of them a new identity.
func TestTheDaemonIdentitySurvivesARestart(t *testing.T) {
	dir := shortStateDir(t)
	first := daemonInfoOf(t, daemonServerWithState(t, dir)).InstanceID
	if first == "" {
		t.Fatal("the first daemon names no identity")
	}

	// A restart: a new server, a new fleet, no shared memory, one state dir.
	restarted := daemonServerWithState(t, dir)
	if got := daemonInfoOf(t, restarted).InstanceID; got != first {
		t.Fatalf("instanceId after a restart = %q, want %q", got, first)
	}

	// Another state directory is another daemon.
	other := daemonInfoOf(t, daemonServerWithState(t, shortStateDir(t))).InstanceID
	if other == first {
		t.Fatalf("two state directories share the instance id %q", first)
	}
}

// TestTheDaemonIdentityIsMintedAtomically: two processes starting at once
// agree on one identity instead of each minting its own, because the create is
// a link that only one of them can win.
func TestTheDaemonIdentityIsMintedAtomically(t *testing.T) {
	dir := shortStateDir(t)

	const racers = 8
	ids := make([]string, racers)
	errs := make([]error, racers)
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ids[i], errs[i] = loadOrCreateInstanceID(dir)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("racer %d: %v", i, err)
		}
	}
	for i, id := range ids {
		if id != ids[0] {
			t.Fatalf("racer %d minted %q where racer 0 minted %q", i, id, ids[0])
		}
	}
	if got, err := loadOrCreateInstanceID(dir); err != nil || got != ids[0] {
		t.Fatalf("the identity on disk is %q (err %v), want %q", got, err, ids[0])
	}
}

// TestTheDaemonWithoutStateNamesNoIdentity: a bridge with no private state
// cannot keep an identity, so it names none and advertises no capability that
// depends on one — the additive wire, unchanged for a caller that predates it.
func TestTheDaemonWithoutStateNamesNoIdentity(t *testing.T) {
	s := NewServer(&Registry{})
	s.SetDaemonInfo(DaemonInfo{Version: "test", Profile: "server"})

	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		t.Fatalf("socket /api/daemon = %d, body = %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "instanceId") || strings.Contains(body, "capabilities") {
		t.Fatalf("a bridge with no state names an identity: %s", body)
	}
}

// TestTheDaemonDoesNotReplaceAnUnreadableIdentity: a malformed identity file
// is a fault to report, not a reason to mint a second ID over the first —
// everything the first one named would be orphaned silently.
func TestTheDaemonDoesNotReplaceAnUnreadableIdentity(t *testing.T) {
	dir := shortStateDir(t)
	path := filepath.Join(dir, instanceIDSubpath)
	if err := os.WriteFile(path, []byte("not-an-id\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	if _, err := loadOrCreateInstanceID(dir); err == nil {
		t.Fatal("an unreadable identity was replaced instead of reported")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if strings.TrimSpace(string(data)) != "not-an-id" {
		t.Fatalf("%s holds %q, want the file left alone", path, data)
	}
}

// TestHostsWithTheSameProjectStayDistinct: two hosts holding the same project
// path and the same project ID are still two owners, because a work reference
// names the instance and not the path (F06).
func TestHostsWithTheSameProjectStayDistinct(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	alpha := hostAnsweringID(t, "11111111111111111111111111111111")
	beta := hostAnsweringID(t, "22222222222222222222222222222222")
	reportHosts(t, s, liveHost("alpha", alpha.socket), liveHost("beta", beta.socket))

	// One project path, one opaque project ID, two owners.
	const projectID = "0123456789abcdef0123456789abcdef"
	for instance, want := range map[string]string{
		"11111111111111111111111111111111": "alpha",
		"22222222222222222222222222222222": "beta",
	} {
		got := resolveRef(t, s, contract.WorkRef{InstanceID: instance, ProjectID: projectID, Kind: contract.WorkKindAgent, ID: "a1"})
		if got.State != contract.WorkTargetEnrolled {
			t.Fatalf("the reference to %s resolved %q: %+v", instance, got.State, got)
		}
		if got.Host != want {
			t.Fatalf("the reference to %s resolved to %q, want %q", instance, got.Host, want)
		}
		if got.Path != "/api/agents" || got.ProjectID != projectID {
			t.Fatalf("the target = %+v, want the agents route and the project it named", got)
		}
	}

	list := hostsOf(t, s)
	if len(list.Instances) != 2 {
		t.Fatalf("instances = %+v, want the two distinct owners", list.Instances)
	}
}

// TestHostsReachingOneInstanceCountOnce: two aliases to one daemon are one
// owner in a total, and the second is marked a duplicate so a screen can say
// so (F06).
func TestHostsReachingOneInstanceCountOnce(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	box := hostAnsweringID(t, "11111111111111111111111111111111")
	// Two ways in to one daemon: a second SSH route, or an alias that was not
	// removed when the first was added.
	reportHosts(t, s, liveHost("box", box.socket), liveHost("workshop", box.socket))

	list := hostsOf(t, s)
	if len(list.Instances) != 1 {
		t.Fatalf("instances = %+v, want one entry for one daemon", list.Instances)
	}
	if got := list.Instances[0].Aliases; strings.Join(got, ",") != "box,workshop" {
		t.Fatalf("the instance's aliases = %v, want both", got)
	}
	if got := hostNamed(t, list, "box").Identity; got != contract.HostIdentityPinned {
		t.Fatalf("box's identity = %q, want pinned", got)
	}
	if got := hostNamed(t, list, "workshop").Identity; got != contract.HostIdentityDuplicate {
		t.Fatalf("workshop's identity = %q, want duplicate", got)
	}

	// A reference to the instance resolves through the alias that counts.
	got := resolveRef(t, s, contract.WorkRef{InstanceID: "11111111111111111111111111111111", Kind: contract.WorkKindAgent, ID: "a1"})
	if got.State != contract.WorkTargetEnrolled || got.Host != "box" {
		t.Fatalf("resolution = %+v, want one hop through box", got)
	}
}

// TestHostsKeepALinkAcrossAnAliasRename: relabeling an alias, moving its
// socket or changing the URL a caller reaches the daemon by keeps the link,
// because the reference names the instance and resolution happens per request.
func TestHostsKeepALinkAcrossAnAliasRename(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	reference := contract.WorkRef{InstanceID: "11111111111111111111111111111111", Kind: contract.WorkKindSession, ID: "s1"}

	first := hostAnsweringID(t, reference.InstanceID)
	reportHosts(t, s, liveHost("box", first.socket))
	if got := resolveRef(t, s, reference); got.Host != "box" {
		t.Fatalf("before the rename the reference resolved to %q, want box", got.Host)
	}

	// The alias is renamed and the tunnel moves: same daemon, new transport.
	renamed := hostAnsweringID(t, reference.InstanceID)
	reportHosts(t, s, liveHost("workshop", renamed.socket))
	got := resolveRef(t, s, reference)
	if got.State != contract.WorkTargetEnrolled || got.Host != "workshop" {
		t.Fatalf("after the rename the reference resolved %+v, want workshop", got)
	}
}

// TestHostsThatChangedDaemonNeedRebinding: an alias answering a different
// instance is a replacement daemon. It carries nothing — not for the instance
// it used to be, and not for the one it now is — until an operator rebinds it
// explicitly (federation plan 4, task 1).
func TestHostsThatChangedDaemonNeedRebinding(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	const pinned, replacement = "11111111111111111111111111111111", "22222222222222222222222222222222"

	box := hostAnsweringID(t, pinned)
	reportHosts(t, s, liveHost("box", box.socket))
	if got := resolveRef(t, s, contract.WorkRef{InstanceID: pinned, Kind: contract.WorkKindAgent, ID: "a1"}); got.State != contract.WorkTargetEnrolled {
		t.Fatalf("before the replacement = %+v, want enrolled", got)
	}

	// The alias now reaches a different daemon.
	swapped := hostAnsweringID(t, replacement)
	reportHosts(t, s, liveHost("box", swapped.socket))

	for _, instance := range []string{pinned, replacement} {
		got := resolveRef(t, s, contract.WorkRef{InstanceID: instance, Kind: contract.WorkKindAgent, ID: "a1"})
		if got.State != contract.WorkTargetChanged {
			t.Fatalf("the reference to %s resolved %q, want changed: %+v", instance, got.State, got)
		}
		if !strings.Contains(got.Reason, "rebind") {
			t.Fatalf("the refusal = %q, want it to name rebinding", got.Reason)
		}
	}
	if got := hostNamed(t, hostsOf(t, s), "box").Identity; got != contract.HostIdentityChanged {
		t.Fatalf("box's identity = %q, want changed", got)
	}

	// Explicit rebinding, naming the identity the alias answers now.
	rec := doReq(t, s, http.MethodPost, hostsPath+"/box/rebind",
		contract.HostRebind{InstanceID: replacement}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rebind = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	var list contract.HostList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if got := hostNamed(t, list, "box").Identity; got != contract.HostIdentityPinned {
		t.Fatalf("after rebinding, box's identity = %q, want pinned", got)
	}

	if got := resolveRef(t, s, contract.WorkRef{InstanceID: replacement, Kind: contract.WorkKindAgent, ID: "a1"}); got.State != contract.WorkTargetEnrolled {
		t.Fatalf("after rebinding the replacement = %+v, want enrolled", got)
	}
	if got := resolveRef(t, s, contract.WorkRef{InstanceID: pinned, Kind: contract.WorkKindAgent, ID: "a1"}); got.State != contract.WorkTargetUnknown {
		t.Fatalf("the replaced instance = %+v, want unknown: nothing answers it now", got)
	}
}

// TestHostsRebindRefusesAMismatchedInstance: a rebind names one identity, and
// an answer that is not it moves nothing — otherwise "rebind" would mean
// "trust whatever answers".
func TestHostsRebindRefusesAMismatchedInstance(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	const pinned, replacement = "11111111111111111111111111111111", "22222222222222222222222222222222"
	reportHosts(t, s, liveHost("box", hostAnsweringID(t, pinned).socket))

	rec := doReq(t, s, http.MethodPost, hostsPath+"/box/rebind",
		contract.HostRebind{InstanceID: replacement}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("a rebind naming another instance = %d, body = %s, want 409", rec.Code, rec.Body.String())
	}
	if got := hostNamed(t, hostsOf(t, s), "box").Identity; got != contract.HostIdentityPinned {
		t.Fatalf("a refused rebind moved the pin: identity = %q", got)
	}

	// An empty identity is refused before anything is asked: a rebind accepts
	// a named identity, never an implicit one.
	if rec := doReq(t, s, http.MethodPost, hostsPath+"/box/rebind", contract.HostRebind{}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("an unnamed rebind = %d, body = %s, want 400", rec.Code, rec.Body.String())
	}
	// A host this daemon does not report is not a host it can rebind.
	if rec := doReq(t, s, http.MethodPost, hostsPath+"/gamma/rebind", contract.HostRebind{InstanceID: pinned}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("a rebind of an unknown host = %d, body = %s, want 404", rec.Code, rec.Body.String())
	}
}

// TestHostsThatAnswerNoIdentityKeepScopedOperations: a daemon older than the
// field answers no identity. A reference that names another instance cannot be
// verified there, so it resolves unverified, and the caller keeps the scoped
// local operations it always had (additive rule).
func TestHostsThatAnswerNoIdentityKeepScopedOperations(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	old := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A daemon of the previous release: /api/daemon, no identity.
		writeJSON(w, http.StatusOK, contract.DaemonInfo{Version: "old", Profile: "local"})
	}))
	reportHosts(t, s, liveHost("box", old.socket))

	got := resolveRef(t, s, contract.WorkRef{InstanceID: "11111111111111111111111111111111", Kind: contract.WorkKindAgent, ID: "a1"})
	if got.State != contract.WorkTargetUnverified {
		t.Fatalf("a reference to an unversioned host = %+v, want unverified", got)
	}
	if got.Host != "box" || got.Path != "/api/agents" {
		t.Fatalf("the unverified target = %+v, want box and the agents route", got)
	}
	if got := hostNamed(t, hostsOf(t, s), "box"); got.InstanceID != "" || got.Identity != "" {
		t.Fatalf("the host = %+v, want no identity asserted for it", got)
	}
}

// TestHostsThatDidNotAnswerKeepTheirPin: an unreachable peer is not evidence
// that it was replaced, so a probe failure leaves the pin exactly where it was
// and nothing resolves as changed.
func TestHostsThatDidNotAnswerKeepTheirPin(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	const pinned = "11111111111111111111111111111111"
	reportHosts(t, s, liveHost("box", hostAnsweringID(t, pinned).socket))
	if got := resolveRef(t, s, contract.WorkRef{InstanceID: pinned, Kind: contract.WorkKindAgent, ID: "a1"}); got.State != contract.WorkTargetEnrolled {
		t.Fatalf("before the failure = %+v, want enrolled", got)
	}

	// The tunnel is live, but its daemon stops describing itself.
	silent := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	reportHosts(t, s, liveHost("box", silent.socket))

	if got := hostNamed(t, hostsOf(t, s), "box").Identity; got != contract.HostIdentityPinned {
		t.Fatalf("a probe failure moved the pin: identity = %q", got)
	}
	if got := resolveRef(t, s, contract.WorkRef{InstanceID: pinned, Kind: contract.WorkKindAgent, ID: "a1"}); got.State != contract.WorkTargetEnrolled {
		t.Fatalf("a probe failure resolved %+v, want the pinned owner", got)
	}
}

// TestHostsReportCannotAssertAnIdentity: the tunnel helper reports transport,
// and an identity in its report is dropped — an alias is confirmed by asking
// the daemon behind it, never by a report claiming to be it.
func TestHostsReportCannotAssertAnIdentity(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	asserted := liveHost("box", "/tmp/box.sock")
	asserted.InstanceID = "11111111111111111111111111111111"
	asserted.Identity = contract.HostIdentityPinned
	reportHosts(t, s, asserted)

	got := hostNamed(t, hostsOf(t, s), "box")
	if got.InstanceID != "" || got.Identity != "" {
		t.Fatalf("the report asserted an identity the daemon did not confirm: %+v", got)
	}
}

// TestHostsResolveTheDaemonsOwnWorkLocally: a reference to this daemon, or one
// that names no instance at all, is local — the legacy reading of a scope,
// which keeps a caller that predates identities working unchanged.
func TestHostsResolveTheDaemonsOwnWorkLocally(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	local := daemonInfoOf(t, s).InstanceID

	for _, ref := range []contract.WorkRef{
		{Kind: contract.WorkKindProject, ID: "p1"},
		{InstanceID: local, Kind: contract.WorkKindProject, ID: "p1"},
	} {
		got := resolveRef(t, s, ref)
		if got.State != contract.WorkTargetLocal {
			t.Fatalf("the reference %+v resolved %q, want local", ref, got.State)
		}
		if got.Path != "/api/projects" || got.Host != "" {
			t.Fatalf("the local target = %+v, want the projects route and no host", got)
		}
	}
}

// TestHostsResolveRefusesAnUnknownKindOrNoResource: a reference this build
// cannot route is reported as unknown rather than guessed at.
func TestHostsResolveRefusesAnUnknownKindOrNoResource(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	for _, ref := range []contract.WorkRef{
		{Kind: contract.WorkKind("moon"), ID: "x"},
		{Kind: contract.WorkKindAgent},
	} {
		got := resolveRef(t, s, ref)
		if got.State != contract.WorkTargetUnknown || got.Reason == "" {
			t.Fatalf("the reference %+v resolved %+v, want unknown with a reason", ref, got)
		}
	}
}

// TestHostsResolveOverTheSocketAndTheWebListener: resolution is a read with no
// authority of its own, so both listeners serve it; the reference, not the
// listener, decides what it reaches.
func TestHostsResolveOverTheSocketAndTheWebListener(t *testing.T) {
	s := daemonServerWithState(t, shortStateDir(t))
	ref := contract.WorkRef{InstanceID: s.instanceIdentity(), Kind: contract.WorkKindAgent, ID: "a1"}

	// The web listener through the request a proxied browser makes, and the
	// socket through the one an owner makes: same answer either way.
	recorded := doReq(t, s, http.MethodPost, workResolvePath, ref, nil)
	onSocket := hostsRequest(t, s.SocketHandler(), http.MethodPost, workResolvePath, ref)

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"web listener": recorded,
		"socket":       onSocket,
	} {
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: POST %s = %d, body = %s", name, workResolvePath, rec.Code, rec.Body.String())
		}
		var target contract.WorkTarget
		if err := json.Unmarshal(rec.Body.Bytes(), &target); err != nil {
			t.Fatalf("%s: decode %q: %v", name, rec.Body.String(), err)
		}
		if target.State != contract.WorkTargetLocal {
			t.Fatalf("%s: resolution = %+v, want local", name, target)
		}
	}
}

// TestTheDaemonIdentityIsNotAPathOrASocket: the identity is opaque and carries
// no transport, so moving the socket cannot change it and two daemons on one
// machine cannot share it.
func TestTheDaemonIdentityIsNotAPathOrASocket(t *testing.T) {
	dir := shortStateDir(t)
	first := daemonServerWithState(t, dir)
	id := first.instanceIdentity()
	if id == "" {
		t.Fatal("the daemon names no identity")
	}
	if strings.Contains(id, dir) || strings.Contains(id, "daemon") {
		t.Fatalf("instanceId %q describes a path or a name, want an opaque id", id)
	}
	if _, err := newInstanceID(); err != nil {
		t.Fatalf("a fresh identity cannot be minted: %v", err)
	}
}
