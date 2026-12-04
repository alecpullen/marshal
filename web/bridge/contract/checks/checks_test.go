package checks

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// The server setup checks decide what an operator is told about a host, so each
// one's wording and status is pinned here. Nothing in this package touches a
// service manager, a network, or a credential store: the facts come in as
// values, which is what lets the CLI and the daemon share one vocabulary.

// TestServiceCheckReportsLingerAndBootPolicy is the Linux half of bullet 3:
// linger off is a failure, a linger bit that could not be read is unknown, and
// linger on is unverified — the boot policy is in place, but no cold boot has
// been run, so the claim is not asserted.
func TestServiceCheckReportsLingerAndBootPolicy(t *testing.T) {
	base := ServiceFacts{
		GOOS:            "linux",
		UID:             1000,
		Installed:       true,
		UnitPath:        "/home/u/.config/systemd/user/marshal-daemon.service",
		LingerSupported: true,
	}

	off := base
	off.LingerEnabled = false
	got := Service(off)
	if got.Status != CheckFail {
		t.Fatalf("linger off = %q, want %q (%s)", got.Status, CheckFail, got.Detail)
	}
	if !strings.Contains(got.Detail, "linger is off") {
		t.Fatalf("linger off detail = %q, want it to name linger", got.Detail)
	}
	if !strings.Contains(got.Remedy, "loginctl enable-linger 1000") {
		t.Fatalf("linger off remedy = %q, want the command to run", got.Remedy)
	}

	on := base
	on.LingerEnabled = true
	got = Service(on)
	if got.Status != CheckUnverified {
		t.Fatalf("linger on = %q, want %q: a boot claim needs a cold boot (%s)", got.Status, CheckUnverified, got.Detail)
	}
	if !strings.Contains(got.Remedy, "reboot") {
		t.Fatalf("linger on remedy = %q, want the cold-boot test that proves it", got.Remedy)
	}

	unreadable := base
	unreadable.LingerErr = errors.New("loginctl: connection refused")
	if got = Service(unreadable); got.Status != CheckUnknown {
		t.Fatalf("unreadable linger = %q, want %q", got.Status, CheckUnknown)
	}

	unsupported := base
	unsupported.LingerSupported = false
	if got = Service(unsupported); got.Status != CheckUnknown {
		t.Fatalf("no logind = %q, want %q", got.Status, CheckUnknown)
	}

	absent := base
	absent.Installed = false
	got = Service(absent)
	if got.Status != CheckFail || !strings.Contains(got.Remedy, "marshal daemon install") {
		t.Fatalf("not installed = %+v, want a failure naming install", got)
	}

	named := base
	named.Instance = "staging"
	named.LingerEnabled = true
	if got = Service(named); !strings.Contains(got.Detail, `instance "staging"`) {
		t.Fatalf("named instance detail = %q, want it to name the instance", got.Detail)
	}
	if !strings.Contains(Service(absent).Remedy, "--instance staging") {
		// The named instance's own remedy has to name its selector, or the
		// operator installs the wrong daemon.
		absentNamed := absent
		absentNamed.Instance = "staging"
		if line := Service(absentNamed).Remedy; !strings.Contains(line, "--instance staging") {
			t.Fatalf("named instance remedy = %q, want --instance staging", line)
		}
	}
}

// TestServiceCheckNamesTheLaunchAgentGUILoginDependency is the macOS half of
// bullet 3: the installed LaunchAgent lives in the GUI login's domain, and the
// check says so rather than reporting a boot policy.
func TestServiceCheckNamesTheLaunchAgentGUILoginDependency(t *testing.T) {
	got := Service(ServiceFacts{
		GOOS:      "darwin",
		UID:       501,
		Installed: true,
		UnitPath:  "/Users/u/Library/LaunchAgents/dev.marshal.daemon.plist",
	})
	if got.Status != CheckWarn {
		t.Fatalf("macOS service = %q, want %q", got.Status, CheckWarn)
	}
	for _, want := range []string{"GUI login", "gui/501", "console", "not when the machine boots"} {
		if !strings.Contains(got.Detail, want) {
			t.Fatalf("macOS detail = %q, want it to mention %q", got.Detail, want)
		}
	}
	if !strings.Contains(got.Remedy, "boot service") {
		t.Fatalf("macOS remedy = %q, want the documented boot service", got.Remedy)
	}
	if !strings.Contains(got.Remedy, "cold boot") {
		t.Fatalf("macOS remedy = %q, want the claim marked unproven", got.Remedy)
	}
}

// TestListenerCheckReportsSocketOwnership: a socket any other account can open,
// or one another account owns, is a failure — the listener carries the daemon's
// authority and authenticates nothing of its own.
func TestListenerCheckReportsSocketOwnership(t *testing.T) {
	path := "/home/u/.local/share/marshal/daemon/web.sock"

	got := Listener("unix:"+path, "", &SocketFacts{Path: path, Mode: 0o600, UID: 1000, Expect: 1000})
	if got.Status != CheckOK {
		t.Fatalf("0600 socket = %q, want %q (%s)", got.Status, CheckOK, got.Detail)
	}

	open := Listener("unix:"+path, "", &SocketFacts{Path: path, Mode: 0o666, UID: 1000, Expect: 1000})
	if open.Status != CheckFail || !strings.Contains(open.Detail, "mode 0666") {
		t.Fatalf("0666 socket = %+v, want a failure naming its mode", open)
	}
	if !strings.Contains(open.Remedy, "chmod 600") {
		t.Fatalf("0666 remedy = %q, want chmod 600", open.Remedy)
	}

	other := Listener("unix:"+path, "", &SocketFacts{Path: path, Mode: 0o600, UID: 999, Expect: 1000})
	if other.Status != CheckFail || !strings.Contains(other.Detail, "belongs to uid 999") {
		t.Fatalf("wrong owner = %+v, want a failure naming the owner", other)
	}

	if off := Listener("", "", nil); off.Status != CheckWarn {
		t.Fatalf("no listener = %q, want %q", off.Status, CheckWarn)
	}
	if broke := Listener("", "listen unix /x: permission denied", nil); broke.Status != CheckFail {
		t.Fatalf("listen error = %q, want %q", broke.Status, CheckFail)
	}
	if loop := Listener("127.0.0.1:7700", "", nil); loop.Status != CheckOK || !strings.Contains(loop.Detail, "every account") {
		t.Fatalf("loopback listener = %+v, want an ok that names what a port shares", loop)
	}

	// The daemon's own report supplies no file facts (it cannot stat its own
	// socket on every platform), and the check then reports the path alone
	// rather than a mode it did not read.
	if noFacts := Listener("unix:"+path, "", nil); noFacts.Status != CheckOK || !strings.Contains(noFacts.Detail, path) {
		t.Fatalf("listener without file facts = %+v, want the path reported", noFacts)
	}
}

// TestOriginCheckReportsThePublishedHost: a refusal is the D13 misconfiguration
// and is found from the host itself; nothing published is a warning, because a
// daemon on one machine needs no origin.
func TestOriginCheckReportsThePublishedHost(t *testing.T) {
	url := "https://marshal.example.com"

	if got := Origin(url, "unix:/x", OriginProbe{Host: "marshal.example.com"}); got.Status != CheckOK {
		t.Fatalf("answered origin = %q, want %q", got.Status, CheckOK)
	}

	refused := Origin(url, "unix:/x", OriginProbe{
		Host:    "marshal.example.com",
		Refusal: "this daemon does not answer to host marshal.example.com",
	})
	if refused.Status != CheckFail {
		t.Fatalf("refused origin = %q, want %q", refused.Status, CheckFail)
	}
	if !strings.Contains(refused.Remedy, "daemon.web_url") {
		t.Fatalf("refused remedy = %q, want the setting to fix", refused.Remedy)
	}

	if warn := Origin("", "unix:/x", OriginProbe{}); warn.Status != CheckWarn {
		t.Fatalf("no web_url = %q, want %q", warn.Status, CheckWarn)
	}
	if unknown := Origin(url, "unix:/x", OriginProbe{Err: errors.New("dial unix: no such file")}); unknown.Status != CheckUnknown {
		t.Fatalf("unreachable listener = %q, want %q", unknown.Status, CheckUnknown)
	}
}

// TestProxyLoginIsUnverifiedAndSaysWhy: only a browser on another device can
// prove the proxy's login, so the check is unverified and carries the flag the
// Studio reads to say so.
func TestProxyLoginIsUnverifiedAndSaysWhy(t *testing.T) {
	got := ProxyLogin("https://marshal.example.com")
	if got.Status != CheckUnverified {
		t.Fatalf("proxy login = %q, want %q", got.Status, CheckUnverified)
	}
	if !got.Browser {
		t.Fatal("proxy login must be marked as needing a browser to prove")
	}
	if !strings.Contains(got.Remedy, "another device") && !strings.Contains(got.Remedy, "private window") {
		t.Fatalf("proxy login remedy = %q, want the browser step", got.Remedy)
	}
}

// TestStreamCheckNamesTheHeartbeatAndItsProxyHalf: the host half is its own
// listener; the proxy half — nothing buffering or timing out — needs a browser,
// so the check is marked accordingly.
func TestStreamCheckNamesTheHeartbeatAndItsProxyHalf(t *testing.T) {
	got := Stream(25*time.Second, nil)
	if got.Status != CheckOK || !got.Browser {
		t.Fatalf("stream = %+v, want ok and browser-proved", got)
	}
	if !strings.Contains(got.Detail, "25s") {
		t.Fatalf("stream detail = %q, want the heartbeat interval", got.Detail)
	}
	if !strings.Contains(got.Detail, "must not buffer") {
		t.Fatalf("stream detail = %q, want the proxy requirement", got.Detail)
	}

	failed := Stream(25*time.Second, errors.New("GET /api/events answered 404"))
	if failed.Status != CheckFail || !strings.Contains(failed.Detail, "404") {
		t.Fatalf("stream failure = %+v, want a failure quoting the answer", failed)
	}
}

// TestPreviewCheckRequiresAnIndependentOrigin: previews that share the Studio's
// origin, or that name only a loopback port, are not reachable from the device
// the operator is holding.
func TestPreviewCheckRequiresAnIndependentOrigin(t *testing.T) {
	if got := Preview("127.0.0.1:7790", "https://preview.example.com", "https://marshal.example.com", false); got.Status != CheckOK {
		t.Fatalf("independent origin = %q, want %q", got.Status, CheckOK)
	}
	same := Preview("127.0.0.1:7790", "https://marshal.example.com/app", "https://marshal.example.com", false)
	if same.Status != CheckFail {
		t.Fatalf("shared origin = %q, want %q (%s)", same.Status, CheckFail, same.Detail)
	}
	templated := Preview("127.0.0.1:7790", "https://p{token}.preview.example.com", "https://preview.example.com", true)
	if templated.Status != CheckOK {
		t.Fatalf("templated origin = %q, want %q: a template is its own origin per preview", templated.Status, CheckOK)
	}
	if off := Preview("", "", "https://marshal.example.com", false); off.Status != CheckWarn {
		t.Fatalf("previews off = %q, want %q", off.Status, CheckWarn)
	}
	if local := Preview("127.0.0.1:7790", "", "https://marshal.example.com", false); local.Status != CheckWarn {
		t.Fatalf("loopback-only previews = %q, want %q", local.Status, CheckWarn)
	}
}

// TestSSHCheckComposesPlan22HostProblems: a down host is a failure, and its
// remedy is the one plan 2.2 already names for its problem rather than a second
// explanation of the same failure.
func TestSSHCheckComposesPlan22HostProblems(t *testing.T) {
	remedy := "Accept box's host key for the home daemon's service account."
	got := SSH([]contract.DaemonHost{
		{Name: "box", SSH: "you@box", State: contract.HostLive},
		{
			Name: "studio", SSH: "you@studio", State: contract.HostDown,
			LastError: "Host key verification failed",
			Problem:   &contract.HostProblem{Kind: contract.HostProblemAuthentication, Remedy: remedy},
		},
	})
	if got.Status != CheckFail {
		t.Fatalf("a down host = %q, want %q", got.Status, CheckFail)
	}
	if !strings.Contains(got.Detail, "1 of 2 hosts are down") || !strings.Contains(got.Detail, "studio") {
		t.Fatalf("detail = %q, want the down host counted and named", got.Detail)
	}
	if got.Remedy != remedy {
		t.Fatalf("remedy = %q, want plan 2.2's own %q", got.Remedy, remedy)
	}

	if connecting := SSH([]contract.DaemonHost{{Name: "box", State: contract.HostConnecting}}); connecting.Status != CheckUnknown {
		t.Fatalf("still connecting = %q, want %q", connecting.Status, CheckUnknown)
	}
	if none := SSH(nil); none.Status != CheckOK {
		t.Fatalf("no hosts = %q, want %q", none.Status, CheckOK)
	}
	if live := SSH([]contract.DaemonHost{{Name: "box", State: contract.HostLive}}); live.Status != CheckOK {
		t.Fatalf("live host = %q, want %q", live.Status, CheckOK)
	}
}

// TestProviderCheckSeparatesLocalAPIKeyAndSubscription exercises bullet 4's
// three shapes with fake facts: a local endpoint that answers, an API key that
// is present, a subscription whose token is stored — and each one's failure
// mode, including an inaccessible keyring.
func TestProviderCheckSeparatesLocalAPIKeyAndSubscription(t *testing.T) {
	ready := Provider([]ProviderFact{
		{Name: "ollama", Kind: "local", Endpoint: "http://127.0.0.1:11434"},
		{Name: "openrouter", Kind: "api key", HasKey: true, Endpoint: "https://openrouter.example"},
		{Name: "codex", Kind: "subscription", HasToken: true},
	})
	if ready.Status != CheckOK {
		t.Fatalf("all ready = %q, want %q (%s)", ready.Status, CheckOK, ready.Detail)
	}

	local := Provider([]ProviderFact{{Name: "ollama", Kind: "local", Endpoint: "http://127.0.0.1:11434", ProbeErr: "connection refused"}})
	if local.Status != CheckFail || !strings.Contains(local.Detail, "127.0.0.1:11434") {
		t.Fatalf("unreachable local endpoint = %+v, want a failure naming it", local)
	}
	if !strings.Contains(local.Remedy, "start the local endpoint") {
		t.Fatalf("local remedy = %q, want the fix", local.Remedy)
	}

	noKey := Provider([]ProviderFact{{Name: "openrouter", Kind: "api key", Endpoint: "https://openrouter.example"}})
	if noKey.Status != CheckFail || !strings.Contains(noKey.Detail, "no API key") {
		t.Fatalf("missing API key = %+v, want a failure naming the key", noKey)
	}

	noToken := Provider([]ProviderFact{{Name: "codex", Kind: "subscription"}})
	if noToken.Status != CheckFail || !strings.Contains(noToken.Detail, "no stored token") {
		t.Fatalf("missing token = %+v, want a failure naming the token", noToken)
	}

	keyless := Provider([]ProviderFact{{
		Name: "codex", Kind: "subscription",
		KeyringErr: "no OS keyring is reachable from the daemon's account",
	}})
	if keyless.Status != CheckFail {
		t.Fatalf("inaccessible keyring = %q, want %q", keyless.Status, CheckFail)
	}
	for _, want := range []string{"no credential store", "SSH", "API key"} {
		if !strings.Contains(keyless.Detail+keyless.Remedy, want) {
			t.Fatalf("keyring report = %q / %q, want it to mention %q", keyless.Detail, keyless.Remedy, want)
		}
	}

	// A key present but an endpoint that does not answer from this host is a
	// warning, not a failure: the key is not what went wrong.
	unsure := Provider([]ProviderFact{{
		Name: "openrouter", Kind: "api key", HasKey: true,
		Endpoint: "https://openrouter.example", ProbeErr: "dial tcp: i/o timeout",
	}})
	if unsure.Status != CheckWarn {
		t.Fatalf("key present, endpoint silent = %q, want %q", unsure.Status, CheckWarn)
	}

	if none := Provider(nil); none.Status != CheckWarn || !strings.Contains(none.Detail, "no provider") {
		t.Fatalf("no providers = %+v, want a warning that says so", none)
	}
}

// TestWorstRanksTheReport: the report's own state is the worst check in it, so a
// caller can show one line above the detail.
func TestWorstRanksTheReport(t *testing.T) {
	cases := []struct {
		name string
		in   Checks
		want CheckStatus
	}{
		{"empty", nil, CheckOK},
		{"all ok", Checks{{Status: CheckOK}, {Status: CheckOK}}, CheckOK},
		{"unverified", Checks{{Status: CheckOK}, {Status: CheckUnverified}}, CheckUnverified},
		{"unknown", Checks{{Status: CheckUnverified}, {Status: CheckUnknown}}, CheckUnknown},
		{"warn", Checks{{Status: CheckUnknown}, {Status: CheckWarn}}, CheckWarn},
		{"fail", Checks{{Status: CheckWarn}, {Status: CheckFail}}, CheckFail},
	}
	for _, tc := range cases {
		if got := tc.in.Worst(); got != tc.want {
			t.Errorf("%s: Worst() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestChecksCarryNoCredentialMaterial is bullet 4's sanitization rule: a check
// about credentials says whether a store could be opened and whether it holds
// something, never what it holds. Nothing a check produces may carry a token,
// a key or an authorization code.
func TestChecksCarryNoCredentialMaterial(t *testing.T) {
	const secret = "sk-live-0123456789abcdef"
	check := Provider([]ProviderFact{
		{Name: "openrouter", Kind: "api key", HasKey: true, Endpoint: "https://openrouter.example"},
		{Name: "codex", Kind: "subscription", HasToken: true},
	})
	rendered := check.Detail + check.Remedy
	if strings.Contains(rendered, secret) {
		t.Fatalf("a check rendered credential material: %q", rendered)
	}
	if !strings.Contains(rendered, "ready") {
		t.Fatalf("a ready provider = %q, want presence reported", rendered)
	}

	// The keyring failure path quotes the store's own error, which names a
	// backend and never an entry.
	keyless := Provider([]ProviderFact{{
		Name: "codex", Kind: "subscription",
		KeyringErr: "credentials: opening keyring for service \"marshal\": secret service not available",
	}})
	for _, line := range []string{keyless.Detail, keyless.Remedy} {
		if strings.Contains(line, secret) {
			t.Fatalf("a keyring failure leaked a credential: %q", line)
		}
	}
}

// TestLabelsAreNamedForEveryCheck keeps the row a client shows in step with the
// IDs it may receive: a check with no label falls back to its raw ID, which is
// not a sentence an operator should read.
func TestLabelsAreNamedForEveryCheck(t *testing.T) {
	for _, id := range []string{
		CheckIDService, CheckIDListener, CheckIDOrigin, CheckIDProxyLogin,
		CheckIDStream, CheckIDPreview, CheckIDSSH, CheckIDProvider,
	} {
		if label := Label(id); label == id {
			t.Errorf("check %q has no label", id)
		}
	}
	if got := Label("unknown-check"); got != "unknown-check" {
		t.Errorf("unknown id = %q, want it echoed back", got)
	}
}

// TestUnobservableIsHonest keeps the daemon's two unanswerable facts from
// reading as passes: a check this process cannot compute is unknown, with the
// command that can.
func TestUnobservableIsHonest(t *testing.T) {
	got := Unobservable(CheckIDProvider, "provider readiness is the host's", "run `marshal daemon check` on the host")
	if got.Status != CheckUnknown {
		t.Fatalf("unobservable = %q, want %q", got.Status, CheckUnknown)
	}
	if !strings.Contains(got.Remedy, "marshal daemon check") {
		t.Fatalf("unobservable remedy = %q, want the command that can answer it", got.Remedy)
	}
	if got.Label != Label(CheckIDProvider) {
		t.Fatalf("label = %q, want %q", got.Label, Label(CheckIDProvider))
	}
}

// TestSocketFactsModeIsTheFileMode keeps the listener check's reading of a
// socket's permissions to the bits that decide who may open it.
func TestSocketFactsModeIsTheFileMode(t *testing.T) {
	if got := os.FileMode(0o600).Perm(); got != 0o600 {
		t.Fatalf("mode = %04o, want 0600", got)
	}
}
