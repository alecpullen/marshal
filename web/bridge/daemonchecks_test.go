package bridge

import (
	"net"
	"net/http"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/contract/checks"
)

// The daemon's own server setup report (plan 6 task 2): GET /api/daemon answers
// the checks this process can prove about itself, and is honest about the two it
// cannot. The wording lives in contract/checks, which the CLI reports through
// too, so these tests pin what the daemon feeds it.

// setupChecksByID finds one check in a daemon report.
func setupChecksByID(t *testing.T, info DaemonInfo, id string) contract.DaemonCheck {
	t.Helper()
	for _, c := range info.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("the daemon reported no %q check: %+v", id, info.Checks)
	return contract.DaemonCheck{}
}

// TestTheDaemonReportsItsSetupChecks: the socket route carries one check per
// runbook line, and advertises the capability that says a client may show them.
func TestTheDaemonReportsItsSetupChecks(t *testing.T) {
	s := daemonTestServer(t)
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		t.Fatalf("socket /api/daemon status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got DaemonInfo
	decodeBody(t, rec, &got)

	want := []string{
		checks.CheckIDService, checks.CheckIDListener, checks.CheckIDOrigin,
		checks.CheckIDProxyLogin, checks.CheckIDStream, checks.CheckIDPreview,
		checks.CheckIDSSH, checks.CheckIDProvider,
	}
	if len(got.Checks) != len(want) {
		t.Fatalf("checks = %d, want %d: %+v", len(got.Checks), len(want), got.Checks)
	}
	for i, id := range want {
		if got.Checks[i].ID != id {
			t.Errorf("check %d = %q, want %q", i, got.Checks[i].ID, id)
		}
		if got.Checks[i].Label == "" || got.Checks[i].Status == "" {
			t.Errorf("check %q is missing its label or status: %+v", id, got.Checks[i])
		}
	}
	found := false
	for _, cap := range got.Capabilities {
		if cap == contract.CapabilityServerChecks {
			found = true
		}
	}
	// The capability rides on the instance identity, as every other one does: a
	// daemon that cannot name itself advertises nothing.
	if got.InstanceID != "" && !found {
		t.Errorf("capabilities = %v, want %q", got.Capabilities, contract.CapabilityServerChecks)
	}
}

// TestTheDaemonIsHonestAboutWhatItCannotObserve: the installed service's boot
// policy and the host's provider/credential readiness are not this process's to
// read, so both are unknown with the command that does read them — never a pass
// it has not seen.
func TestTheDaemonIsHonestAboutWhatItCannotObserve(t *testing.T) {
	s := daemonTestServer(t)
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	var got DaemonInfo
	decodeBody(t, rec, &got)

	for _, id := range []string{checks.CheckIDService, checks.CheckIDProvider} {
		one := setupChecksByID(t, got, id)
		if one.Status != checks.CheckUnknown {
			t.Errorf("%s = %q, want %q: the daemon cannot see it", id, one.Status, checks.CheckUnknown)
		}
		if !strings.Contains(one.Remedy, "marshal daemon check") {
			t.Errorf("%s remedy = %q, want the command that can answer it", id, one.Remedy)
		}
	}
}

// TestTheDaemonReportsItsOwnListenerAndPreview: what the process does know, it
// answers exactly — the listener it bound, whether it answers the published
// host, the heartbeat its streams send, and whether previews have an origin of
// their own.
func TestTheDaemonReportsItsOwnListenerAndPreview(t *testing.T) {
	s := daemonTestServer(t)
	s.SetDaemonInfo(DaemonInfo{
		Version:   "v1",
		Profile:   "local",
		WebListen: "127.0.0.1:7700",
	})
	s.SetPreviewAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 54400})

	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	var got DaemonInfo
	decodeBody(t, rec, &got)

	listener := setupChecksByID(t, got, checks.CheckIDListener)
	if listener.Status != checks.CheckOK {
		t.Fatalf("listener = %q, want %q (%s)", listener.Status, checks.CheckOK, listener.Detail)
	}
	if !strings.Contains(listener.Detail, "127.0.0.1:7700") {
		t.Errorf("listener detail = %q, want the bound address", listener.Detail)
	}

	stream := setupChecksByID(t, got, checks.CheckIDStream)
	if stream.Status != checks.CheckOK || !stream.Browser {
		t.Fatalf("stream = %+v, want ok and browser-proved", stream)
	}
	if !strings.Contains(stream.Detail, "25s") {
		t.Errorf("stream detail = %q, want the heartbeat interval", stream.Detail)
	}

	// With no published preview origin, the daemon says previews are on this
	// machine only rather than handing out a link no phone can open.
	preview := setupChecksByID(t, got, checks.CheckIDPreview)
	if preview.Status != checks.CheckWarn {
		t.Fatalf("preview = %q, want %q (%s)", preview.Status, checks.CheckWarn, preview.Detail)
	}
	if !strings.Contains(preview.Detail, "this machine only") {
		t.Errorf("preview detail = %q, want it to name the limit", preview.Detail)
	}

	// Nothing is published, so the origin check is a warning, not a failure.
	if origin := setupChecksByID(t, got, checks.CheckIDOrigin); origin.Status != checks.CheckWarn {
		t.Errorf("origin = %q, want %q when web_url is unset", origin.Status, checks.CheckWarn)
	}

	// The proxy login needs a browser, so the daemon says so.
	if login := setupChecksByID(t, got, checks.CheckIDProxyLogin); !login.Browser {
		t.Error("proxy login is not marked as needing a browser")
	}
}

// TestTheDaemonReportsADownHostWithPlan22sRemedy: the SSH check composes the
// host problems plan 2.2 already reports, rather than describing the same
// failure a second way.
func TestTheDaemonReportsADownHostWithPlan22sRemedy(t *testing.T) {
	s := daemonTestServer(t)
	// The report is transport only: this daemon reads the problem from the
	// tunnel's own words (plan 2.2), which is what the check then repeats.
	reportHosts(t, s, contract.DaemonHost{
		Name: "box", SSH: "you@box", State: contract.HostDown,
		Socket: "/tmp/box.sock", LastError: "Host key verification failed",
	})
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	var got DaemonInfo
	decodeBody(t, rec, &got)

	ssh := setupChecksByID(t, got, checks.CheckIDSSH)
	if ssh.Status != checks.CheckFail {
		t.Fatalf("ssh = %q, want %q (%s)", ssh.Status, checks.CheckFail, ssh.Detail)
	}
	if !strings.Contains(ssh.Detail, "box") {
		t.Errorf("ssh detail = %q, want it to name the host", ssh.Detail)
	}
	// The remedy is plan 2.2's own sentence, which names the account that has to
	// act on it.
	if !strings.Contains(ssh.Remedy, "host key") && !strings.Contains(ssh.Remedy, "service account") {
		t.Errorf("ssh remedy = %q, want plan 2.2's own remedy", ssh.Remedy)
	}
}

// TestTheDaemonReportsNoCredentialsInItsChecks is bullet 4's rule at the wire:
// nothing a check reports may carry token material.
func TestTheDaemonReportsNoCredentialsInItsChecks(t *testing.T) {
	s := daemonTestServer(t)
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	body := rec.Body.String()
	for _, secret := range []string{"access_token", "refresh_token", "Bearer ", "sk-"} {
		if strings.Contains(body, secret) {
			t.Errorf("the daemon's answer carries %q:\n%s", secret, body)
		}
	}
}
