// Package checks is the vocabulary of the server setup report (remote Studio
// programme, plan 6 task 2): the separate facts an operator has to get right
// before a browser on another device can use a host, and — for each — the one
// thing that is done next.
//
// It lives under web/bridge/contract because both sides of ACP need the same
// wording and may not share Go types: `marshal daemon check` on the host knows
// the service manager, the config and the credential store, the daemon knows
// its listener, its preview origin, its stream and its hosts, and the Studio
// renders what it is sent. One package, standard library only, so the two
// cannot drift into two different explanations of the same failure.
//
// Nothing here reports a secret. A check about credentials says whether a store
// could be opened and whether it holds something, never what it holds, and no
// field ever carries a token, key, password or authorization code.
package checks

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The wire type is the contract's, so the CLI, the daemon and the Studio all
// read one shape.
type (
	// Check is contract.DaemonCheck; see that declaration.
	Check = contract.DaemonCheck
	// CheckStatus is how one check stands: one of the Check* statuses below.
	// Unverified is separate from Unknown on purpose: unknown means this host
	// could not tell, while unverified means only something outside this host
	// — a browser through the proxy, or a cold boot — can prove it, and the
	// check names what would.
	CheckStatus = string
)

const (
	CheckOK         = contract.CheckStatusOK
	CheckWarn       = contract.CheckStatusWarn
	CheckFail       = contract.CheckStatusFail
	CheckUnknown    = contract.CheckStatusUnknown
	CheckUnverified = contract.CheckStatusUnverified
)

// The checks a server reports, one per line of the runbook. The IDs are stable
// so a client can name one; the labels are what the operator reads.
const (
	CheckIDService    = contract.CheckIDService    // service identity and boot policy
	CheckIDListener   = contract.CheckIDListener   // the web listener, and the socket's ownership
	CheckIDOrigin     = contract.CheckIDOrigin     // the public Studio origin the listener answers to
	CheckIDProxyLogin = contract.CheckIDProxyLogin // the proxy's login, proved from another device
	CheckIDStream     = contract.CheckIDStream     // the API's event stream and its heartbeat
	CheckIDPreview    = contract.CheckIDPreview    // an independent preview origin
	CheckIDSSH        = contract.CheckIDSSH        // this daemon's remote SSH readiness
	CheckIDProvider   = contract.CheckIDProvider   // provider readiness, and the credential store
)

// Checks is the ordered report: one Check per CheckID, in runbook order.
type Checks []Check

// StreamHeartbeat is the interval the API's event stream sends a keepalive
// comment on, as web/bridge's ServeSSE sends it. It is named here so a check
// can state the interval a proxy's idle timeout has to exceed.
const StreamHeartbeat = 25 * time.Second

// Label is what the check ID is called in one row.
func Label(id string) string {
	switch id {
	case CheckIDService:
		return "Service identity and boot policy"
	case CheckIDListener:
		return "Web listener and socket ownership"
	case CheckIDOrigin:
		return "Public Studio origin"
	case CheckIDProxyLogin:
		return "Proxy login"
	case CheckIDStream:
		return "API stream heartbeat"
	case CheckIDPreview:
		return "Independent preview origin"
	case CheckIDSSH:
		return "Remote SSH readiness"
	case CheckIDProvider:
		return "Provider readiness"
	}
	return id
}

// check builds one Check with its label filled in.
func check(id string, status CheckStatus, detail, remedy string) Check {
	return Check{ID: id, Label: Label(id), Status: status, Detail: detail, Remedy: remedy}
}

// Worst is the report's overall state: fail if any check failed, else warn,
// else unknown, else unverified, else ok.
func (c Checks) Worst() CheckStatus {
	rank := map[CheckStatus]int{CheckOK: 0, CheckUnverified: 1, CheckUnknown: 2, CheckWarn: 3, CheckFail: 4}
	worst := CheckOK
	for _, one := range c {
		if rank[one.Status] > rank[worst] {
			worst = one.Status
		}
	}
	return worst
}

// ---------------------------------------------------------------------------
// service identity and boot policy
// ---------------------------------------------------------------------------

// ServiceFacts is what the service manager reported about the installed unit.
type ServiceFacts struct {
	// GOOS is "linux" or "darwin".
	GOOS string
	// Instance is the daemon instance's name, "" for the default daemon.
	Instance string
	// UID is the account the daemon runs as, named in a remedy that has to be
	// run as it.
	UID int
	// Installed is whether the unit is there, and UnitPath is the file it is.
	Installed bool
	UnitPath  string
	// LingerSupported is loginctl's answer to whether this account has a
	// linger bit at all, LingerEnabled the bit, and LingerErr why neither
	// could be read. LingerEnabled without LingerSupported is not a boot
	// guarantee.
	LingerSupported bool
	LingerEnabled   bool
	LingerErr       error
}

// Service reports the service's identity and what starts it at boot: the unit
// or agent it is installed as, and — on Linux — the linger bit that decides
// whether it survives a logout.
//
// On macOS the answer is not a boot policy at all: the installed LaunchAgent
// lives in the GUI login's domain, so it starts when that user signs in at the
// console, not when the machine boots. That is stated, never hidden behind a
// "loaded" state.
//
// A cold boot is what proves any boot claim, and this check cannot run one, so
// a boot claim it cannot prove is reported as unverified with the test that
// would prove it.
func Service(f ServiceFacts) Check {
	name := "the default instance's service"
	prefix := ""
	if f.Instance != "" {
		name = fmt.Sprintf("instance %q's service", f.Instance)
		// The detail of an installed unit names which daemon it is about, so a
		// machine with two instances does not report the same sentence twice.
		prefix = fmt.Sprintf("instance %q: ", f.Instance)
	}
	if !f.Installed {
		return check(CheckIDService, CheckFail,
			fmt.Sprintf("%s is not installed%s", name, at(f.UnitPath)),
			"`marshal daemon install`"+instanceFlag(f.Instance)+" writes it, starts it, and — on Linux — turns on linger")
	}
	if f.GOOS == "darwin" {
		return check(CheckIDService, CheckWarn,
			fmt.Sprintf("%sinstalled as %s in the GUI login's domain (gui/%d), so it loads when that account signs in at the console, not when the machine boots", prefix, at(f.UnitPath), f.UID),
			"for a service that starts before anyone logs in, install the documented boot service as an operator action (docs/DEPLOYMENT.md); "+
				"it runs as this unprivileged account with an explicit home and environment. "+
				"No cold boot has been run on this host, so that claim is unverified until one is")
	}
	if f.LingerErr != nil {
		return check(CheckIDService, CheckUnknown,
			fmt.Sprintf("%sinstalled%s; the linger bit could not be read: %v", prefix, at(f.UnitPath), f.LingerErr),
			fmt.Sprintf("`loginctl show-user %d -p Linger` as the daemon's account; a failed or unknown boot check is not a boot guarantee", f.UID))
	}
	if !f.LingerSupported {
		return check(CheckIDService, CheckUnknown,
			fmt.Sprintf("%sinstalled%s; there is no logind to report a linger bit for this account, so whether it starts at boot is unknown", prefix, at(f.UnitPath)),
			"run the check again once logind answers, or use the documented boot service for a pre-login start")
	}
	if !f.LingerEnabled {
		return check(CheckIDService, CheckFail,
			fmt.Sprintf("%sinstalled%s, but linger is off for this account: the daemon stops when the last session logs out, and does not start at boot", prefix, at(f.UnitPath)),
			fmt.Sprintf("`loginctl enable-linger %d` as this account (or re-run `marshal daemon install`), then reboot once to prove it", f.UID))
	}
	// Linger is on, which is what the boot policy needs — but enabling it is
	// not the same as having seen it work. A real cold boot is the only proof,
	// and this host-side check has not seen one.
	return check(CheckIDService, CheckUnverified,
		fmt.Sprintf("%sinstalled%s as this account's user service, with linger on: the boot policy is in place", prefix, at(f.UnitPath)),
		"reboot this machine and run `marshal daemon check` before signing in: that is what proves the boot claim")
}

// at names a unit path as an aside, or nothing when there is none.
func at(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	return " (" + path + ")"
}

// instanceFlag is the selector a remedy's command needs for instance, or ""
// for the default daemon.
func instanceFlag(instance string) string {
	if instance == "" {
		return ""
	}
	return " --instance " + instance
}

// ---------------------------------------------------------------------------
// listener
// ---------------------------------------------------------------------------

// SocketFacts is what the file system says about a listener socket the daemon
// bound: its path and mode, its owner, and the account the daemon runs as. A
// socket another account owns, or one group and other can open, is not the
// private transport the one-daemon design's D3 describes.
type SocketFacts struct {
	Path string
	Mode os.FileMode
	// UID is the file's owner and Expect the account the daemon runs as; the
	// owner is checked only when Expect is non-zero.
	UID    int
	Expect int
	Err    error
}

// Listener reports the web listener and, for a socket, who owns it.
//
// webErr is the daemon's own reason it bound nothing. A daemon with no listener
// at all is a warning rather than a failure: it still serves its socket, and
// the Studio is simply not published.
func Listener(webListen, webErr string, socket *SocketFacts) Check {
	listen := strings.TrimSpace(webListen)
	if why := strings.TrimSpace(webErr); why != "" {
		return check(CheckIDListener, CheckFail,
			"the daemon bound no web listener: "+why,
			"fix daemon.web_listen in the user config, then `marshal daemon install` and `marshal daemon restart --now`")
	}
	if listen == "" {
		return check(CheckIDListener, CheckWarn,
			"web access is off: the Studio and its API are served on no listener",
			"`marshal daemon install --studio` sets web_listen = \"unix\", then point the proxy at that socket")
	}
	if !strings.HasPrefix(listen, "unix:") {
		return check(CheckIDListener, CheckOK,
			fmt.Sprintf("listening on %s; every account on this machine can reach a loopback port", listen),
			"")
	}
	path := strings.TrimPrefix(listen, "unix:")
	if socket == nil {
		return check(CheckIDListener, CheckOK, "listening on "+path, "")
	}
	if socket.Err != nil {
		return check(CheckIDListener, CheckWarn,
			fmt.Sprintf("listening on %s, but its file could not be read: %v", path, socket.Err),
			"check the daemon directory's permissions, then `marshal daemon restart --now`")
	}
	switch {
	case socket.Mode.Perm()&0o077 != 0:
		return check(CheckIDListener, CheckFail,
			fmt.Sprintf("the web socket %s has mode %04o: any account that can reach it can use this daemon's authority", path, socket.Mode.Perm()),
			fmt.Sprintf("chmod 600 %s; a shared group needs daemon.web_group with a socket path of its own, not an open socket", path))
	case socket.Expect != 0 && socket.UID != socket.Expect:
		return check(CheckIDListener, CheckFail,
			fmt.Sprintf("the web socket %s belongs to uid %d, not to the daemon's account (uid %d)", path, socket.UID, socket.Expect),
			"reinstall the daemon as the account that should own it, or remove the stale socket file and restart")
	}
	return check(CheckIDListener, CheckOK,
		fmt.Sprintf("listening on %s, owned by the daemon's account, mode %04o", path, socket.Mode.Perm()), "")
}

// ---------------------------------------------------------------------------
// public Studio origin
// ---------------------------------------------------------------------------

// OriginProbe is what the host's own listener answered when asked for the
// public origin's Host: whether it took the request, and the refusal it gave
// when it did not.
type OriginProbe struct {
	// Host is the host name the probe asked for.
	Host string
	// Err is why the listener could not be reached at all.
	Err error
	// Refusal is the listener's own sentence when it refused the Host.
	Refusal string
}

// Origin reports the public Studio origin: the address the proxy publishes, and
// whether this host's listener answers to it.
//
// It is a warning, not a failure, when nothing is published: a daemon on one
// machine serves its socket and needs no origin. A refusal is a failure,
// because it is exactly the misconfiguration the one-daemon design's D13
// describes, and it can be found from this host without a browser.
func Origin(webURL, webListen string, probe OriginProbe) Check {
	url := strings.TrimSpace(webURL)
	if url == "" {
		if strings.TrimSpace(webListen) == "" {
			return check(CheckIDOrigin, CheckWarn,
				"no public Studio origin: nothing is published, so no other device can open the Studio",
				"publish the listener through a proxy, then `marshal daemon install --studio-url https://marshal.example.com`")
		}
		return check(CheckIDOrigin, CheckWarn,
			"no public Studio origin: the listener is up but web_url is unset, so links name this machine's own address",
			"`marshal daemon install --studio-url https://marshal.example.com` with the address your proxy publishes")
	}
	if probe.Err != nil {
		return check(CheckIDOrigin, CheckUnknown,
			fmt.Sprintf("%s is set, but the listener could not be asked to answer it: %v", url, probe.Err),
			"check that the daemon is running and that web_listen is set, then re-run this check")
	}
	if probe.Refusal != "" {
		return check(CheckIDOrigin, CheckFail,
			fmt.Sprintf("the listener refuses the published host %q: %s", probe.Host, probe.Refusal),
			fmt.Sprintf("set daemon.web_url to exactly the address the proxy publishes (it is %s now), then reinstall and restart", url))
	}
	return check(CheckIDOrigin, CheckOK,
		fmt.Sprintf("the listener answers %s, the address the proxy publishes", url), "")
}

// ---------------------------------------------------------------------------
// proxy login
// ---------------------------------------------------------------------------

// ProxyLogin reports the operator's proxy login. A host cannot prove it: the
// proxy authenticates the browser, so only a request through the proxy from
// another device shows the login page.
func ProxyLogin(webURL string) Check {
	url := strings.TrimSpace(webURL)
	detail := "only a request through the proxy, from a device that is not this host, proves the login this daemon relies on"
	remedy := "open the published address in a private window on another device: the proxy must ask you to sign in, and the Studio must appear after it"
	if url != "" {
		detail = fmt.Sprintf("%s is served behind your proxy's login: only a request through the proxy, from another device, proves it", url)
	}
	c := check(CheckIDProxyLogin, CheckUnverified, detail, remedy)
	c.Browser = true
	return c
}

// ---------------------------------------------------------------------------
// API stream heartbeat
// ---------------------------------------------------------------------------

// Stream reports the API's event stream: whether this host's own listener
// answers it as a stream, and how often it sends a heartbeat.
//
// The proxy half — that nothing buffers or times out the stream — is a browser
// fact, so the check says which half it has.
func Stream(heartbeat time.Duration, err error) Check {
	if err != nil {
		return Check{
			ID: CheckIDStream, Label: Label(CheckIDStream), Status: CheckFail, Browser: true,
			Detail: "the listener did not answer the event stream on this host: " + err.Error(),
			Remedy: "check `marshal daemon status` and the daemon's log, then re-run this check",
		}
	}
	return Check{
		ID: CheckIDStream, Label: Label(CheckIDStream), Status: CheckOK, Browser: true,
		Detail: fmt.Sprintf("the listener answers GET /api/events as an event stream, with a heartbeat every %s; "+
			"your proxy must not buffer /api/ or time out below it, and a browser through the proxy is what proves it arrives unbroken", heartbeat),
	}
}

// ---------------------------------------------------------------------------
// preview origin
// ---------------------------------------------------------------------------

// Preview reports previews: whether a listener serves them, and whether their
// origin is independent of the Studio's (the design's D11).
//
// A preview that shares the Studio's origin, or one that names only a loopback
// port, is not reachable from the device the operator is holding, which is the
// whole point of publishing previews.
func Preview(previewAddr, previewURL, webURL string, templated bool) Check {
	addr := strings.TrimSpace(previewAddr)
	origin := strings.TrimSpace(previewURL)
	if addr == "" && origin == "" {
		return check(CheckIDPreview, CheckWarn,
			"previews are off: no listener is bound and no preview origin is published",
			"set daemon.preview_listen to a loopback address and daemon.preview_url to the origin your proxy publishes, then reinstall")
	}
	if origin == "" {
		return check(CheckIDPreview, CheckWarn,
			fmt.Sprintf("previews answer on %s, on this machine only", addr),
			"publish the preview listener and set daemon.preview_url to its origin; otherwise a phone's preview link opens its own localhost")
	}
	if !templated && sameOrigin(origin, webURL) {
		return check(CheckIDPreview, CheckFail,
			fmt.Sprintf("previews share the Studio's origin %s; the two must not be one origin", origin),
			"give previews a hostname or port of their own and set daemon.preview_url to it")
	}
	shape := "an origin of its own"
	if templated {
		shape = "an origin of its own per preview"
	}
	return check(CheckIDPreview, CheckOK,
		fmt.Sprintf("previews answer on %s (%s), behind the listener at %s", origin, shape, addr), "")
}

// sameOrigin reports whether two origins name the same scheme and host.
func sameOrigin(a, b string) bool {
	na, nb := originHost(a), originHost(b)
	return na != "" && na == nb
}

// originHost is an origin's scheme://host, lower-cased, or "" when it names
// none.
func originHost(base string) string {
	base = strings.TrimSpace(base)
	i := strings.Index(base, "://")
	if i < 0 {
		return ""
	}
	rest := base[i+3:]
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	return strings.ToLower(base[:i+3] + rest)
}

// ---------------------------------------------------------------------------
// remote SSH readiness
// ---------------------------------------------------------------------------

// SSH reports this daemon's remote hosts from the tunnel helper's last report:
// each one's state, and — when it is not carrying traffic — the remedy plan
// 2.2 already names for its problem.
//
// It is the check that says whether work can reach another host, so a host that
// is down is a failure rather than a warning: the operator published a fleet
// and part of it is not answering.
func SSH(hosts []contract.DaemonHost) Check {
	if len(hosts) == 0 {
		return check(CheckIDSSH, CheckOK,
			"this daemon reaches no remote hosts over SSH; hosts are enrolled with `marshal fleet add`", "")
	}
	live, down, connecting := 0, []string{}, []string{}
	remedy := ""
	for _, h := range hosts {
		switch h.State {
		case contract.HostLive:
			live++
		case contract.HostDown:
			line := h.Name
			if h.SSH != "" {
				line += " (" + h.SSH + ")"
			}
			if detail := strings.TrimSpace(h.LastError); detail != "" {
				line += ": " + detail
			}
			down = append(down, line)
			if remedy == "" && h.Problem != nil {
				remedy = h.Problem.Remedy
			}
		default:
			connecting = append(connecting, h.Name)
		}
	}
	sort.Strings(down)
	sort.Strings(connecting)
	switch {
	case len(down) != 0:
		if remedy == "" {
			remedy = "run `marshal daemon status` on this machine and fix the host's last error; the tunnel never prompts"
		}
		return check(CheckIDSSH, CheckFail,
			fmt.Sprintf("%d of %d hosts are down: %s", len(down), len(hosts), strings.Join(down, "; ")),
			remedy)
	case len(connecting) != 0:
		return check(CheckIDSSH, CheckUnknown,
			fmt.Sprintf("%d hosts are still making their first attempt: %s", len(connecting), strings.Join(connecting, ", ")),
			"wait, then re-run this check; a first attempt that never finishes is a tunnel whose readiness probe cannot answer")
	}
	return check(CheckIDSSH, CheckOK,
		fmt.Sprintf("%d hosts are live over SSH", live), "")
}

// ---------------------------------------------------------------------------
// provider readiness
// ---------------------------------------------------------------------------

// ProviderFact is what one configured provider's readiness check found. It
// carries no credential: HasKey and HasToken are presence, and KeyringErr is
// whether the store could be opened at all.
type ProviderFact struct {
	Name string
	// Kind is the provider's type in the operator's words: "local", "api key",
	// or "subscription".
	Kind string
	// HasKey is whether an API key resolved (a literal, an environment
	// variable, or a stored secret).
	HasKey bool
	// HasToken is whether a subscription token is stored for the daemon's
	// account.
	HasToken bool
	// TokenPlace is where that token is kept: "file" for a private file,
	// "keyring" for the OS keyring, empty when unknown or none is stored.
	TokenPlace string
	// KeyringErr is why the credential store could not be opened, empty when
	// it could.
	KeyringErr string
	// Endpoint is the base URL a local or API-key provider was asked for, and
	// ProbeErr why it did not answer.
	Endpoint string
	ProbeErr string
}

// Provider reports provider readiness, one entry per configured provider, and
// the credential store they depend on.
//
// The distinctions it must keep are the ones plan 6 found (F10): a local
// provider needs nothing but its endpoint, an API key needs it present for the
// daemon's account, and a subscription needs a store the service context can
// open — a daemon with no desktop session has no keyring unless one was
// unlocked for it.
func Provider(facts []ProviderFact) Check {
	if len(facts) == 0 {
		return check(CheckIDProvider, CheckWarn,
			"no provider is configured: the daemon can be reached but cannot run an agent",
			"configure a local endpoint or an API key in Settings › Models, or sign in to a subscription from a terminal on this host")
	}
	sorted := append(make([]ProviderFact, 0, len(facts)), facts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	var bad, unsure, good []string
	remedy := ""
	for _, f := range sorted {
		switch {
		case f.KeyringErr != "":
			bad = append(bad, fmt.Sprintf("%s (%s): no credential store: %s", f.Name, f.Kind, f.KeyringErr))
			if remedy == "" {
				remedy = "the daemon's account has no usable OS keyring, so a subscription token cannot be stored or " +
					"refreshed without a desktop session. Either sign in on this host from a terminal as the daemon's " +
					"account with the loopback redirect forwarded over SSH (docs/DEPLOYMENT.md), or configure an API key instead"
			}
		case f.Kind == "subscription" && !f.HasToken:
			bad = append(bad, fmt.Sprintf("%s (%s): no stored token", f.Name, f.Kind))
			if remedy == "" {
				remedy = "sign in from a terminal on this host as the daemon's account, with the loopback redirect " +
					"forwarded over SSH (docs/DEPLOYMENT.md)"
			}
		case f.Kind == "api key" && !f.HasKey:
			bad = append(bad, fmt.Sprintf("%s (%s): no API key for the daemon's account", f.Name, f.Kind))
			if remedy == "" {
				remedy = "store the key for the daemon's account (Settings › Models writes it to the daemon's own store), " +
					"or set api_key_env to a variable in its unit"
			}
		case f.Kind == "local" && f.ProbeErr != "":
			bad = append(bad, fmt.Sprintf("%s (%s): %s did not answer: %s", f.Name, f.Kind, f.Endpoint, f.ProbeErr))
			if remedy == "" {
				remedy = fmt.Sprintf("start the local endpoint at %s, or point the provider's base_url at the one that serves it", f.Endpoint)
			}
		case f.ProbeErr != "":
			unsure = append(unsure, fmt.Sprintf("%s (%s): %s did not answer: %s", f.Name, f.Kind, f.Endpoint, f.ProbeErr))
		case f.Kind == "subscription" && f.TokenPlace != "":
			good = append(good, fmt.Sprintf("%s (%s): signed in, kept in %s", f.Name, f.Kind, tokenPlacePhrase(f.TokenPlace)))
		default:
			good = append(good, f.Name+" ("+f.Kind+")")
		}
	}
	switch {
	case len(bad) != 0:
		parts := append(append([]string{}, bad...), unsure...)
		return check(CheckIDProvider, CheckFail, strings.Join(parts, "; "), remedy)
	case len(unsure) != 0:
		return check(CheckIDProvider, CheckWarn,
			strings.Join(unsure, "; ")+"; its key is present, but the endpoint did not answer from this host",
			"check the endpoint and this machine's route to it; the daemon must reach it as its own account")
	}
	return check(CheckIDProvider, CheckOK,
		strings.Join(good, ", ")+" ready for the daemon's account", "")
}

// tokenPlacePhrase names where a subscription token is kept in the operator's
// words.
func tokenPlacePhrase(place string) string {
	switch place {
	case "file":
		return "a private file"
	case "keyring":
		return "the keyring"
	default:
		return place
	}
}

// ---------------------------------------------------------------------------
// what a host cannot answer about itself
// ---------------------------------------------------------------------------

// Unobservable is a check this process cannot compute, with the command that
// can. The daemon uses it for the two facts only the host's service manager and
// credential store can answer: it is honest about the limit rather than
// reporting a pass it has not seen.
func Unobservable(id, reason, remedy string) Check {
	return check(id, CheckUnknown, reason, remedy)
}
