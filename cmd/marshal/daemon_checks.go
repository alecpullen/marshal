package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/credentials/signins"
	"marshal/internal/daemon"
	"marshal/internal/llm/provider"
	"marshal/internal/oauth"
	"marshal/web/bridge"
	"marshal/web/bridge/contract/checks"
)

// The server setup check (remote Studio programme, plan 6 task 2):
// `marshal daemon check` answers whether a browser on another device can use
// this host, one separately reported fact per thing an operator has to get
// right. The check model and its wording live in
// web/bridge/contract/checks, which the daemon reports through too; this file
// gathers the facts only the host can read.
//
// Every fact comes through a seam below, so a test drives the whole command
// with a scripted service manager, client, config, listener, endpoint and
// credential store: no test starts a service, opens a socket to a real daemon,
// reaches a network endpoint or touches an OS keyring.

// The seams a test replaces. Each default is the real thing.
var (
	// daemonCheckProbeListener asks the host's own listener the two questions
	// a host can answer about itself: whether it accepts the published
	// origin's Host, and whether it answers the API's event stream.
	daemonCheckProbeListener = probeListener
	// daemonCheckProviderFacts reads each configured provider's readiness.
	daemonCheckProviderFacts = providerFacts
	// daemonCheckAuth is the credential-store seam for a subscription
	// provider's stored token.
	daemonCheckAuth = provider.DefaultAuthResolver
	// daemonCheckProbeEndpoint asks a local or API-key provider's endpoint
	// whether it answers, without sending it a credential.
	daemonCheckProbeEndpoint = probeEndpoint
	// daemonCheckStat reads a listener socket's mode and owner.
	daemonCheckStat = statSocket
)

// checkTimeout bounds one network question, so a wedged endpoint or listener
// is a reported check rather than a command that never returns.
const checkTimeout = 4 * time.Second

// runDaemonCheck implements `marshal daemon check [--json]`.
//
// Usage: marshal daemon check [--json]
func runDaemonCheck(ctx context.Context, inst daemon.Instance, home string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "write the report as one JSON document")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon check: unexpected argument %q", rest[0])
	}
	report, checkErr := daemonCheckReport(ctx, inst, home)
	if checkErr != nil {
		return fmt.Errorf("marshal daemon check: %w", checkErr)
	}
	if *asJSON {
		if err := json.NewEncoder(stdout).Encode(report); err != nil {
			return err
		}
	} else {
		for _, line := range daemonCheckLines(report) {
			fmt.Fprintln(stdout, line)
		}
	}
	if report.Overall == checks.CheckFail {
		return errors.New("the server setup has a failing check; the remedy above is what to do next")
	}
	return nil
}

// daemonCheckReport runs every check and returns the report in runbook order.
//
// A fact that cannot be read is a check's status, never a command failure: the
// operator is running this because something is wrong, so "the linger bit
// could not be read" has to be printable alongside everything else.
func daemonCheckReport(ctx context.Context, inst daemon.Instance, home string) (daemon.CheckReport, error) {
	m, err := daemonManagerForInst(home, inst)
	if err != nil {
		return daemon.CheckReport{}, err
	}
	paths := daemon.PathsForInstance(home, inst)

	service, stateErr := m.State(ctx)
	var linger daemon.LingerState
	var lingerErr error
	if m.GOOS == "linux" {
		linger, lingerErr = m.Linger(ctx)
	}

	cfg, cfgErr := daemonLoadConfig(inst, home)
	if cfgErr != nil {
		// A config that cannot be read is not nothing: the listener, origin and
		// provider checks below then report what they can without it, and the
		// service check is still the reader's first question.
		cfg = config.Default()
	}

	infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
	info, infoErr := daemonClientFor(paths.Socket).Info(infoCtx)
	cancel()

	// The listener the checks ask is the one the daemon bound, falling back to
	// the config when nothing answered: a daemon that is down still has a
	// configured listener worth reporting.
	webListen := info.WebListen
	webErr := info.WebError
	if infoErr != nil && webListen == "" && webErr == "" {
		webListen = resolvedWebListen(inst, home, cfg)
	}

	probe := daemonCheckProbeListener(webListen, cfg.Daemon.WebURL)

	instance := ""
	if !inst.IsDefault() {
		instance = inst.Name()
	}
	unitPath := ""
	if stateErr == nil {
		unitPath = m.UnitPath()
	}
	report := daemon.CheckReport{
		SchemaVersion: daemon.CheckSchema,
		Instance:      instance,
		Checks: checks.Checks{
			checks.Service(checks.ServiceFacts{
				GOOS:            m.GOOS,
				Instance:        instance,
				UID:             os.Getuid(),
				Installed:       service.Installed,
				UnitPath:        unitPath,
				LingerSupported: linger.Supported,
				LingerEnabled:   linger.Enabled,
				LingerErr:       lingerErr,
			}),
			checks.Listener(webListen, webErr, socketFactsFor(webListen)),
			checks.Origin(cfg.Daemon.WebURL, webListen, probe.Origin),
			checks.ProxyLogin(cfg.Daemon.WebURL),
			checks.Stream(checks.StreamHeartbeat, probe.StreamErr),
			checks.Preview(info.PreviewAddr, cfg.Daemon.PreviewURL, cfg.Daemon.WebURL, strings.Contains(cfg.Daemon.PreviewURL, "{token}")),
			checks.SSH(info.Hosts),
			checks.Provider(daemonCheckProviderFacts(ctx, cfg)),
		},
	}
	report.Overall = report.Checks.Worst()
	return report, nil
}

// socketFactsFor is the web socket's file facts, when the listener is a unix
// socket and the file is there. A socket that is absent, or a loopback
// listener, is not a fault of its own: the listener check reports the mode and
// owner only where it has them.
func socketFactsFor(webListen string) *checks.SocketFacts {
	trimmed := strings.TrimSpace(webListen)
	path, ok := strings.CutPrefix(trimmed, "unix:")
	if !ok || path == "" {
		return nil
	}
	facts := daemonCheckStat(path)
	if facts == nil {
		return nil
	}
	facts.Expect = os.Getuid()
	return facts
}

// statSocket reads a unix socket's mode and owner. A file that is not there is
// nil: the listener check then reports the path alone.
func statSocket(path string) *checks.SocketFacts {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return &checks.SocketFacts{Path: path, Err: err}
	}
	facts := &checks.SocketFacts{Path: path, Mode: info.Mode()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		facts.UID = int(st.Uid)
	}
	return facts
}

// resolvedWebListen is where the config says the web listener binds, in the
// form the daemon reports it ("unix:<path>" or host:port), or "" when the
// config sets none. It is the fallback for a daemon that is not answering.
func resolvedWebListen(inst daemon.Instance, home string, cfg config.Config) string {
	listen, err := bridge.ParseWebListen(strings.TrimSpace(cfg.Daemon.WebListen),
		strings.TrimSpace(cfg.Daemon.WebGroup), daemon.PathsForInstance(home, inst).Socket)
	if err != nil {
		return ""
	}
	return listen.String()
}

// ListenerProbe is what the host's own listener answered about itself.
type ListenerProbe struct {
	// Origin is the answer to a request addressed to the published origin.
	Origin checks.OriginProbe
	// StreamErr is why GET /api/events did not answer as an event stream, or
	// nil when it did.
	StreamErr error
}

// probeListener asks the daemon's own listener whether it accepts the
// published origin's Host and whether it answers the API's event stream.
//
// It asks over the listener's own transport — the unix socket, or the loopback
// address — because that is what the proxy dials. A request that carries no
// `Sec-Fetch-Site` or `Origin` is not a browser acting for another site, so
// the guard treats it as the operator's own, exactly as it treats curl.
func probeListener(webListen, webURL string) ListenerProbe {
	listen := strings.TrimSpace(webListen)
	if listen == "" {
		reason := errors.New("no web listener is configured")
		return ListenerProbe{Origin: checks.OriginProbe{Err: reason}, StreamErr: reason}
	}
	client, base, err := listenerClient(listen)
	if err != nil {
		return ListenerProbe{Origin: checks.OriginProbe{Err: err}, StreamErr: err}
	}
	probe := ListenerProbe{}
	host, ok := originHost(webURL)
	probe.Origin.Host = host
	if ok {
		switch status, body, err := getStatus(client, base+"/", host); {
		case err != nil:
			probe.Origin.Err = err
		case status == http.StatusForbidden && strings.Contains(body, "does not answer to host"):
			probe.Origin.Refusal = strings.TrimSpace(body)
		}
	}
	if err := streamAnswers(client, base, host); err != nil {
		probe.StreamErr = err
	}
	return probe
}

// listenerClient is an HTTP client that reaches the daemon's listener over the
// transport it bound, and the base URL to address it with.
func listenerClient(webListen string) (*http.Client, string, error) {
	if path, ok := strings.CutPrefix(webListen, "unix:"); ok {
		if path == "" {
			return nil, "", errors.New("the web listener names no socket path")
		}
		transport := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				dialer := &net.Dialer{}
				return dialer.DialContext(ctx, "unix", path)
			},
		}
		return &http.Client{Transport: transport, Timeout: checkTimeout}, "http://unix", nil
	}
	return &http.Client{Timeout: checkTimeout}, "http://" + webListen, nil
}

// originHost is the host a published origin is addressed by, and whether one is
// set at all.
func originHost(webURL string) (string, bool) {
	raw := strings.TrimSpace(webURL)
	i := strings.Index(raw, "://")
	if i < 0 {
		return "", false
	}
	rest := raw[i+3:]
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

// getStatus issues one request with host as its Host header and returns the
// status and a short body.
func getStatus(client *http.Client, url, host string) (int, string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	if host != "" {
		req.Host = host
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return resp.StatusCode, string(body), nil
}

// streamAnswers asks the API's event stream whether it answers, and returns the
// reason it did not. It reads only the response head: the heartbeat is already
// named by checks.StreamHeartbeat, and a check does not sit through one.
func streamAnswers(client *http.Client, base, host string) error {
	req, err := http.NewRequest(http.MethodGet, base+"/api/events?stream=fleet", nil)
	if err != nil {
		return err
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("GET /api/events answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.HasPrefix(contentType, "text/event-stream") {
		return fmt.Errorf("GET /api/events answered %q, not an event stream", contentType)
	}
	return nil
}

// providerFacts reads each configured provider's readiness for the account the
// daemon runs as, and never reads a credential value: a key is "present", a
// subscription is "a token is stored", and a credential store is "it could (or
// could not) be opened".
func providerFacts(ctx context.Context, cfg config.Config) []checks.ProviderFact {
	names := make([]string, 0, len(cfg.Providers))
	for name := range cfg.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	facts := make([]checks.ProviderFact, 0, len(names))
	for _, name := range names {
		pc := cfg.Providers[name]
		fact := checks.ProviderFact{Name: name, Endpoint: strings.TrimSpace(pc.BaseURL)}
		switch {
		case strings.EqualFold(strings.TrimSpace(pc.Auth), "oauth"):
			fact.Kind = "subscription"
			fact.HasToken, fact.TokenPlace, fact.KeyringErr = storedSubscriptionToken(ctx, name)
		case isLocalProvider(pc):
			fact.Kind = "local"
			fact.ProbeErr = probeErrText(daemonCheckProbeEndpoint(ctx, fact.Endpoint))
		default:
			fact.Kind = "api key"
			key, err := provider.ResolveAPIKey(pc)
			fact.HasKey = err == nil && key != ""
			fact.ProbeErr = probeErrText(daemonCheckProbeEndpoint(ctx, fact.Endpoint))
		}
		facts = append(facts, fact)
	}
	return facts
}

// storedSubscriptionToken reports whether a subscription token is stored for
// name, where it is kept, and why the credential store could not be opened when
// it could not.
//
// It reads the stored token set without refreshing it: a check must not perform
// a token rotation as a side effect, and a token that is present but stale is
// the refresh worker's business, not this report's.
func storedSubscriptionToken(ctx context.Context, name string) (bool, string, string) {
	auth := daemonCheckAuth()
	if auth == nil {
		return false, "", keyringReason(credentials.ErrKeyringUnavailable)
	}
	engine, err := auth.CodexOAuthEngine(name)
	if err != nil {
		return false, "", keyringReason(err)
	}
	token, err := engine.LoadToken(ctx)
	if err != nil {
		return false, "", keyringReason(err)
	}
	if token == nil {
		return false, "", ""
	}
	return true, subscriptionTokenPlace(engine), ""
}

// subscriptionTokenPlace asks the engine's store which place answers for its
// key. A store that cannot say leaves the place unstated.
func subscriptionTokenPlace(engine *oauth.Engine) string {
	if engine == nil || engine.Store == nil {
		return ""
	}
	store, ok := engine.Store.(interface {
		Where(string) (signins.Place, error)
	})
	if !ok {
		return ""
	}
	place, err := store.Where(engine.StorageKey)
	if err != nil {
		return ""
	}
	switch place {
	case signins.File:
		return "file"
	case signins.Keychain:
		return "keyring"
	default:
		return ""
	}
}

// keyringReason is a store failure in the operator's terms: a store this
// account cannot reach is the fact worth reporting, and the underlying error
// text is kept because it names the backend that failed. It never holds a
// credential. Where nothing would take a sign-in, it names the setting that
// lets a private file take it.
func keyringReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, credentials.ErrKeyringUnavailable) {
		return "no OS keyring is reachable from the daemon's account, so a subscription token cannot be stored or refreshed there. " +
			`Set sign_ins = "file" under [credentials] to keep it in a private file.`
	}
	return strings.TrimSpace(err.Error())
}

// isLocalProvider reports whether a provider is one on this machine that needs
// no credential: the native Ollama type, or a loopback base URL with neither a
// key nor a stored secret behind it. A loopback endpoint that does require a key
// is an API-key provider whose key has to be present for the daemon's account,
// which is the distinction the operator is being told about.
func isLocalProvider(pc config.ProviderConfig) bool {
	if strings.TrimSpace(pc.APIKey) != "" || strings.TrimSpace(pc.APIKeyEnv) != "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(pc.Type), "ollama") {
		return true
	}
	return isLoopbackURL(pc.BaseURL)
}

// isLoopbackURL reports whether baseURL names a host on this machine.
func isLoopbackURL(baseURL string) bool {
	u := strings.TrimSpace(baseURL)
	i := strings.Index(u, "://")
	if i < 0 {
		return false
	}
	host := u[i+3:]
	if j := strings.IndexAny(host, "/?#"); j >= 0 {
		host = host[:j]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// probeErrText is a failed endpoint probe as a fact, or "" when it answered.
func probeErrText(err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimSpace(err.Error())
}

// probeEndpoint asks a provider's endpoint whether it answers at all.
//
// It sends no credential — no Authorization header, no query parameter, no form
// field — because a readiness check must not be a place a key travels. Any HTTP
// answer, including 401 or 404, means the endpoint is there; only a transport
// failure is a failure to reach it.
func probeEndpoint(ctx context.Context, baseURL string) error {
	endpoint := strings.TrimSpace(baseURL)
	if endpoint == "" {
		return errors.New("the provider sets no base_url")
	}
	probeCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	return nil
}

// daemonCheckLines renders the report as the runbook reads: the overall state,
// then one block per check with its label, its fact, and its next step.
func daemonCheckLines(report daemon.CheckReport) []string {
	lines := make([]string, 0, len(report.Checks)*3+2)
	if report.Instance != "" {
		lines = append(lines, "instance: "+report.Instance)
	}
	lines = append(lines, "checks: "+report.Overall)
	for _, c := range report.Checks {
		label := c.Label
		if label == "" {
			label = c.ID
		}
		line := label + ": " + c.Status
		if c.Browser {
			line += " (proved by a browser on another device)"
		}
		lines = append(lines, line)
		if detail := strings.TrimSpace(c.Detail); detail != "" {
			lines = append(lines, "  "+detail)
		}
		if remedy := strings.TrimSpace(c.Remedy); remedy != "" {
			lines = append(lines, "  next: "+remedy)
		}
	}
	return lines
}
