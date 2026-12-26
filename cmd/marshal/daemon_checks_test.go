package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/credentials/signins"
	"marshal/internal/daemon"
	"marshal/internal/llm/provider"
	"marshal/web/bridge/contract/checks"
)

// The server setup check (plan 6 task 2). Every test drives the whole command
// through the seams: a scripted service manager, a scripted socket, a scripted
// listener probe, fake endpoints and an in-memory credential store. Nothing
// here starts a service, dials a real daemon, reaches a network or opens an
// OS keyring.

// checkManagerAnswer is one scripted service-manager answer: the output and the
// error the command produced.
type checkManagerAnswer struct {
	out string
	err error
}

// checkManagerOutput is the answer a scripted service manager gives a command
// that succeeds.
func checkManagerOutput(out string) checkManagerAnswer {
	return checkManagerAnswer{out: out}
}

// checkManagerFailure is the answer a scripted service manager gives a command
// that refuses, with output the manager's own recognition reads. A refusal whose
// output says "not found" is how a missing loginctl or unit reads.
func checkManagerFailure(out string, err error) checkManagerAnswer {
	return checkManagerAnswer{out: out, err: err}
}

// checkTestServiceManagerAnswers is a Linux service manager whose answers a test
// scripts by command prefix. Nothing is executed.
func checkTestServiceManagerAnswers(t *testing.T, answers map[string]checkManagerAnswer) {
	t.Helper()
	fakeDaemonManagerOS(t, "linux", func(ctx context.Context, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		for prefix, answer := range answers {
			if strings.HasPrefix(joined, prefix) {
				return []byte(answer.out), answer.err
			}
		}
		return nil, nil
	})
}

// checkTestServiceManager is a Linux service manager whose answers a test
// scripts by command prefix, each a successful answer.
func checkTestServiceManager(t *testing.T, answers map[string]string) {
	t.Helper()
	converted := make(map[string]checkManagerAnswer, len(answers))
	for prefix, out := range answers {
		converted[prefix] = checkManagerOutput(out)
	}
	checkTestServiceManagerAnswers(t, converted)
}

// checkTestDaemon scripts the socket: the daemon's own report, or a refusal.
func checkTestDaemon(t *testing.T, info daemon.Info, err error) {
	t.Helper()
	fakeDaemonSocket(t, fakeDaemonClient{info: info, err: err})
}

// checkTestProbe scripts the host's listener answers.
func checkTestProbe(t *testing.T, probe ListenerProbe) {
	t.Helper()
	old := daemonCheckProbeListener
	t.Cleanup(func() { daemonCheckProbeListener = old })
	daemonCheckProbeListener = func(string, string) ListenerProbe { return probe }
}

// checkTestStat scripts the web socket's file facts.
func checkTestStat(t *testing.T, facts *checks.SocketFacts) {
	t.Helper()
	old := daemonCheckStat
	t.Cleanup(func() { daemonCheckStat = old })
	daemonCheckStat = func(string) *checks.SocketFacts { return facts }
}

// checkTestRun runs `marshal daemon check` through the dispatch, as a user does.
func checkTestRun(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := runDaemon(context.Background(), append([]string{"check"}, args...),
		strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

// checkTestDecode is the JSON document the command wrote.
func checkTestDecode(t *testing.T, stdout string) daemon.CheckReport {
	t.Helper()
	var report daemon.CheckReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("decode the report: %v\n%s", err, stdout)
	}
	return report
}

// checkByID finds one check in a report.
func checkByID(t *testing.T, report daemon.CheckReport, id string) checks.Check {
	t.Helper()
	for _, c := range report.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("the report has no %q check: %+v", id, report.Checks)
	return checks.Check{}
}

// TestDaemonCheckReportsEveryCheckSeparately is the first half of bullet 1: the
// service, listener, origin, proxy login, stream, preview, SSH and provider
// facts are eight separate checks, each with a status and a next step, and the
// report is one document a client can read.
func TestDaemonCheckReportsEveryCheckSeparately(t *testing.T) {
	home := daemonTestEnv(t)
	daemonWriteUserConfig(t, home, strings.Join([]string{
		"[daemon]",
		`web_listen = "unix"`,
		`web_url = "https://marshal.example.com"`,
		`preview_listen = "127.0.0.1:7790"`,
		`preview_url = "https://preview.example.com"`,
		"",
		"[providers.local]",
		`type = "ollama"`,
		`base_url = "http://127.0.0.1:11434"`,
		"",
	}, "\n"))
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=4242\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{
		WebListen: "unix:" + filepath.Join(home, ".local/share/marshal/daemon/web.sock"),
		Hosts: []daemon.HostInfo{
			{Name: "box", SSH: "you@box", State: "live"},
		},
	}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, &checks.SocketFacts{Mode: 0o600, UID: os.Getuid()})
	oldEndpoint := daemonCheckProbeEndpoint
	t.Cleanup(func() { daemonCheckProbeEndpoint = oldEndpoint })
	daemonCheckProbeEndpoint = func(context.Context, string) error { return nil }

	stdout, stderr, err := checkTestRun(t, "--json")
	if err != nil {
		t.Fatalf("daemon check: %v\nstderr: %s", err, stderr)
	}
	report := checkTestDecode(t, stdout)
	if report.SchemaVersion != daemon.CheckSchema {
		t.Errorf("schema = %d, want %d", report.SchemaVersion, daemon.CheckSchema)
	}
	want := []string{
		checks.CheckIDService, checks.CheckIDListener, checks.CheckIDOrigin,
		checks.CheckIDProxyLogin, checks.CheckIDStream, checks.CheckIDPreview,
		checks.CheckIDSSH, checks.CheckIDProvider,
	}
	// Every check is present exactly once, in runbook order, and each says
	// what it is.
	if len(report.Checks) != len(want) {
		t.Fatalf("report has %d checks, want %d: %+v", len(report.Checks), len(want), report.Checks)
	}
	for i, id := range want {
		got := report.Checks[i]
		if got.ID != id {
			t.Errorf("check %d = %q, want %q", i, got.ID, id)
		}
		if got.Label == "" || got.Label == got.ID {
			t.Errorf("check %q has no label", got.ID)
		}
		if got.Status == "" {
			t.Errorf("check %q has no status", got.ID)
		}
	}
	// The overall state is the worst of them, so one line can carry it.
	if report.Overall != report.Checks.Worst() {
		t.Errorf("overall = %q, want the worst of the checks", report.Overall)
	}
	// The one check a browser has to prove says so.
	if !checkByID(t, report, checks.CheckIDProxyLogin).Browser {
		t.Error("proxy login is not marked as needing a browser")
	}
	if !checkByID(t, report, checks.CheckIDStream).Browser {
		t.Error("the stream is not marked as needing a browser")
	}
}

// TestDaemonCheckStudioOriginNamesAMismatchedHost is the origin half of bullet
// 1: a listener that refuses the published Host is a failure with the setting
// to fix, found on the host without a browser.
func TestDaemonCheckStudioOriginNamesAMismatchedHost(t *testing.T) {
	home := daemonTestEnv(t)
	daemonWriteUserConfig(t, home, "[daemon]\nweb_listen = \"unix\"\nweb_url = \"https://marshal.example.com\"\n")
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{WebListen: "unix:/tmp/web.sock"}, nil)
	checkTestProbe(t, ListenerProbe{Origin: checks.OriginProbe{
		Host:    "marshal.example.com",
		Refusal: "this daemon does not answer to host marshal.example.com",
	}})
	checkTestStat(t, nil)
	oldEndpoint := daemonCheckProbeEndpoint
	t.Cleanup(func() { daemonCheckProbeEndpoint = oldEndpoint })
	daemonCheckProbeEndpoint = func(context.Context, string) error { return nil }

	stdout, _, err := checkTestRun(t, "--json")
	if err == nil {
		t.Fatal("a refused origin exited zero, want a failing check")
	}
	origin := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDOrigin)
	if origin.Status != checks.CheckFail {
		t.Fatalf("origin = %q, want %q (%s)", origin.Status, checks.CheckFail, origin.Detail)
	}
	if !strings.Contains(origin.Remedy, "daemon.web_url") {
		t.Fatalf("origin remedy = %q, want the setting to fix", origin.Remedy)
	}
}

// TestDaemonCheckLingerIsReadFromTheServiceContext is bullet 3's Linux half: the
// linger bit is read through the service manager's own seam, a failed read is
// reported as unknown rather than as a boot guarantee, and linger off fails.
func TestDaemonCheckLingerIsReadFromTheServiceContext(t *testing.T) {
	cases := []struct {
		name      string
		linger    checkManagerAnswer
		want      string
		wantWords string
	}{
		{
			name:      "linger on is unverified until a cold boot",
			linger:    checkManagerOutput("Linger=yes\n"),
			want:      checks.CheckUnverified,
			wantWords: "reboot",
		},
		{
			name:      "linger off fails",
			linger:    checkManagerOutput("Linger=no\n"),
			want:      checks.CheckFail,
			wantWords: "linger is off",
		},
		{
			// A machine with no loginctl, or none answering for this account,
			// has no linger bit to report: that is unknown, never a pass.
			name:      "no logind is unknown",
			linger:    checkManagerFailure("Failed to connect to bus: not found\n", errors.New("exit status 1")),
			want:      checks.CheckUnknown,
			wantWords: "no logind",
		},
		{
			// loginctl answered, but with a failure that is not "no logind": the
			// bit could not be read, which is also unknown.
			name:      "an unreadable linger bit is unknown",
			linger:    checkManagerFailure("", errors.New("loginctl: connection refused")),
			want:      checks.CheckUnknown,
			wantWords: "the linger bit could not be read",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			daemonTestEnv(t)
			checkTestServiceManagerAnswers(t, map[string]checkManagerAnswer{
				"systemctl --user show": checkManagerOutput("LoadState=loaded\nActiveState=active\nMainPID=1\n"),
				"loginctl show-user":    tc.linger,
			})
			checkTestDaemon(t, daemon.Info{}, errors.New("dial unix: no such file"))
			checkTestProbe(t, ListenerProbe{
				Origin:    checks.OriginProbe{Err: errors.New("no web listener is configured")},
				StreamErr: errors.New("no web listener is configured"),
			})
			checkTestStat(t, nil)
			oldEndpoint := daemonCheckProbeEndpoint
			t.Cleanup(func() { daemonCheckProbeEndpoint = oldEndpoint })
			daemonCheckProbeEndpoint = func(context.Context, string) error { return nil }

			stdout, _, _ := checkTestRun(t, "--json")
			service := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDService)
			if service.Status != tc.want {
				t.Fatalf("service = %q, want %q (%s)", service.Status, tc.want, service.Detail)
			}
			if !strings.Contains(service.Detail+service.Remedy, tc.wantWords) {
				t.Fatalf("service report = %q / %q, want it to mention %q",
					service.Detail, service.Remedy, tc.wantWords)
			}
		})
	}
}

// TestDaemonCheckPreviewNeedsAnOriginOfItsOwn is the preview half of bullet 1:
// previews that share the Studio's origin are a failure, and loopback-only
// previews are a warning that names what a phone would open instead.
func TestDaemonCheckPreviewNeedsAnOriginOfItsOwn(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		want     string
		wantWord string
	}{
		{
			name: "an origin of its own is fine",
			body: "[daemon]\npreview_listen = \"127.0.0.1:7790\"\n" +
				"preview_url = \"https://preview.example.com\"\nweb_url = \"https://marshal.example.com\"\n",
			want: checks.CheckOK,
		},
		{
			name: "sharing the Studio's origin fails",
			body: "[daemon]\npreview_listen = \"127.0.0.1:7790\"\n" +
				"preview_url = \"https://marshal.example.com\"\nweb_url = \"https://marshal.example.com\"\n",
			want:     checks.CheckFail,
			wantWord: "share the Studio's origin",
		},
		{
			name:     "a loopback port alone is a warning",
			body:     "[daemon]\npreview_listen = \"127.0.0.1:7790\"\n",
			want:     checks.CheckWarn,
			wantWord: "this machine only",
		},
		{
			name:     "previews off is a warning",
			body:     "[daemon]\nweb_url = \"https://marshal.example.com\"\npreview_listen = \"off\"\n",
			want:     checks.CheckWarn,
			wantWord: "previews are off",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := daemonTestEnv(t)
			daemonWriteUserConfig(t, home, tc.body)
			checkTestServiceManager(t, map[string]string{
				"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
				"loginctl show-user":    "Linger=yes\n",
			})
			// The daemon reports the listener it bound, so a config that turns
			// previews off reports none.
			previewAddr := "127.0.0.1:7790"
			if strings.Contains(tc.body, `preview_listen = "off"`) {
				previewAddr = ""
			}
			checkTestDaemon(t, daemon.Info{PreviewAddr: previewAddr}, nil)
			checkTestProbe(t, ListenerProbe{})
			checkTestStat(t, nil)
			oldEndpoint := daemonCheckProbeEndpoint
			t.Cleanup(func() { daemonCheckProbeEndpoint = oldEndpoint })
			daemonCheckProbeEndpoint = func(context.Context, string) error { return nil }

			stdout, _, _ := checkTestRun(t, "--json")
			preview := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDPreview)
			if preview.Status != tc.want {
				t.Fatalf("preview = %q, want %q (%s)", preview.Status, tc.want, preview.Detail)
			}
			if tc.wantWord != "" && !strings.Contains(preview.Detail+preview.Remedy, tc.wantWord) {
				t.Fatalf("preview report = %q / %q, want it to mention %q", preview.Detail, preview.Remedy, tc.wantWord)
			}
		})
	}
}

// TestDaemonCheckExercisesLocalAndAPIKeyProvidersWithFakeEndpoints is bullet 4's
// first half: a local endpoint and an API-key endpoint are each probed with a
// fake server, the key's presence is read from config, and no credential is
// sent to the endpoint.
func TestDaemonCheckExercisesLocalAndAPIKeyProvidersWithFakeEndpoints(t *testing.T) {
	var sawAuthorization []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			sawAuthorization = append(sawAuthorization, got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	})
	endpoint := httptest.NewServer(mux)
	defer endpoint.Close()

	home := daemonTestEnv(t)
	t.Setenv("CHECK_TEST_API_KEY", "sk-test-fixture-not-a-real-key")
	daemonWriteUserConfig(t, home, strings.Join([]string{
		"[providers.local]",
		`type = "openai_compatible"`,
		fmt.Sprintf("base_url = %q", endpoint.URL),
		"",
		"[providers.remote]",
		`type = "openai_compatible"`,
		fmt.Sprintf("base_url = %q", endpoint.URL),
		`api_key_env = "CHECK_TEST_API_KEY"`,
		"",
	}, "\n"))
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)

	stdout, stderr, err := checkTestRun(t, "--json")
	if err != nil {
		t.Fatalf("daemon check: %v\nstderr: %s", err, stderr)
	}
	providerCheck := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider)
	if providerCheck.Status != checks.CheckOK {
		t.Fatalf("provider readiness = %q, want %q (%s)", providerCheck.Status, checks.CheckOK, providerCheck.Detail)
	}
	for _, want := range []string{"local (local)", "remote (api key)"} {
		if !strings.Contains(providerCheck.Detail, want) {
			t.Errorf("provider detail = %q, want it to name %q", providerCheck.Detail, want)
		}
	}
	// The probe sends no credential: a readiness check must not be a place a
	// key travels.
	if len(sawAuthorization) != 0 {
		t.Errorf("the endpoint was sent %v, want no credential at all", sawAuthorization)
	}
}

// TestDaemonCheckFailsAProviderWhoseEndpointIsDown: an unreachable local
// endpoint is a failure naming the address, because that provider cannot serve
// an agent at all.
func TestDaemonCheckFailsAProviderWhoseEndpointIsDown(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := endpoint.URL
	endpoint.Close() // nothing is listening on it any more

	home := daemonTestEnv(t)
	daemonWriteUserConfig(t, home, strings.Join([]string{
		"[providers.local]",
		`type = "ollama"`,
		fmt.Sprintf("base_url = %q", deadURL),
		"",
	}, "\n"))
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)

	stdout, _, err := checkTestRun(t, "--json")
	if err == nil {
		t.Fatal("a dead local endpoint exited zero, want a failing check")
	}
	providerCheck := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider)
	if providerCheck.Status != checks.CheckFail {
		t.Fatalf("provider = %q, want %q (%s)", providerCheck.Status, checks.CheckFail, providerCheck.Detail)
	}
	if !strings.Contains(providerCheck.Detail, deadURL) {
		t.Errorf("provider detail = %q, want it to name %q", providerCheck.Detail, deadURL)
	}
	if !strings.Contains(providerCheck.Remedy, "start the local endpoint") {
		t.Errorf("provider remedy = %q, want the fix", providerCheck.Remedy)
	}
}

// checkMemStore is an in-memory credential store: a codex subscription's token
// lives here, and no OS keyring is opened by any test.
type checkMemStore struct{ entries map[string][]byte }

func newCheckMemStore() *checkMemStore {
	return &checkMemStore{entries: map[string][]byte{}}
}

func (s *checkMemStore) Get(key string) ([]byte, error) {
	value, ok := s.entries[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", credentials.ErrNotFound, key)
	}
	return value, nil
}

func (s *checkMemStore) Set(key string, value []byte) error {
	s.entries[key] = value
	return nil
}

func (s *checkMemStore) Delete(key string) error {
	delete(s.entries, key)
	return nil
}

// checkSubscriptionAuth is the credential-store seam: one in-memory store, or an
// open that fails the way an account with no keyring does.
func checkSubscriptionAuth(t *testing.T, open func(string) (credentials.Store, error)) {
	t.Helper()
	resolver, err := provider.NewAuthResolver(open)
	if err != nil {
		t.Fatalf("build the resolver: %v", err)
	}
	old := daemonCheckAuth
	t.Cleanup(func() { daemonCheckAuth = old })
	daemonCheckAuth = func() provider.AuthResolver { return resolver }
}

// checkStoreOpener is a store opener backed by store.
func checkStoreOpener(store *checkMemStore) func(string) (credentials.Store, error) {
	return func(string) (credentials.Store, error) { return store, nil }
}

// TestDaemonCheckSubscriptionLoginNeedsAStoreAndAToken is bullet 4's second
// half: a Codex subscription is ready only when the daemon's account can open a
// store that already holds a token, and an inaccessible keyring is explained
// rather than left as "not signed in".
func TestDaemonCheckSubscriptionLoginNeedsAStoreAndAToken(t *testing.T) {
	subscriptionConfig := strings.Join([]string{
		"[providers.codex]",
		`type = "openai_codex"`,
		`auth = "oauth"`,
		`base_url = "https://chatgpt.example/backend-api"`,
		"",
	}, "\n")

	t.Run("a stored token is ready", func(t *testing.T) {
		home := daemonTestEnv(t)
		daemonWriteUserConfig(t, home, subscriptionConfig)
		checkTestServiceManager(t, map[string]string{
			"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
			"loginctl show-user":    "Linger=yes\n",
		})
		checkTestDaemon(t, daemon.Info{}, nil)
		checkTestProbe(t, ListenerProbe{})
		checkTestStat(t, nil)

		store := newCheckMemStore()
		// The engine's own key and token shape: a stored set means "signed in".
		store.entries["marshal:provider:codex"] = []byte(
			`{"access_token":"fixture-access","refresh_token":"fixture-refresh","token_type":"Bearer"}`)
		checkSubscriptionAuth(t, checkStoreOpener(store))

		stdout, stderr, err := checkTestRun(t, "--json")
		if err != nil {
			t.Fatalf("daemon check: %v\nstderr: %s", err, stderr)
		}
		if got := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider); got.Status != checks.CheckOK {
			t.Fatalf("subscription = %q, want %q (%s)", got.Status, checks.CheckOK, got.Detail)
		}
	})

	t.Run("no token is a failure that names the sign-in", func(t *testing.T) {
		home := daemonTestEnv(t)
		daemonWriteUserConfig(t, home, subscriptionConfig)
		checkTestServiceManager(t, map[string]string{
			"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
			"loginctl show-user":    "Linger=yes\n",
		})
		checkTestDaemon(t, daemon.Info{}, nil)
		checkTestProbe(t, ListenerProbe{})
		checkTestStat(t, nil)
		checkSubscriptionAuth(t, checkStoreOpener(newCheckMemStore()))

		stdout, _, err := checkTestRun(t, "--json")
		if err == nil {
			t.Fatal("a subscription with no token exited zero, want a failing check")
		}
		got := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider)
		if got.Status != checks.CheckFail {
			t.Fatalf("subscription = %q, want %q (%s)", got.Status, checks.CheckFail, got.Detail)
		}
		if !strings.Contains(got.Remedy, "sign in") {
			t.Errorf("remedy = %q, want the sign-in step", got.Remedy)
		}
	})

	t.Run("an inaccessible keyring is explained", func(t *testing.T) {
		home := daemonTestEnv(t)
		daemonWriteUserConfig(t, home, subscriptionConfig)
		checkTestServiceManager(t, map[string]string{
			"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
			"loginctl show-user":    "Linger=yes\n",
		})
		checkTestDaemon(t, daemon.Info{}, nil)
		checkTestProbe(t, ListenerProbe{})
		checkTestStat(t, nil)
		// A store factory that fails the way a headless account's does: the
		// keyring cannot be opened at all, so no token can even be read.
		checkSubscriptionAuth(t, func(string) (credentials.Store, error) {
			return nil, credentials.ErrKeyringUnavailable
		})

		stdout, _, err := checkTestRun(t, "--json")
		if err == nil {
			t.Fatal("an inaccessible keyring exited zero, want a failing check")
		}
		got := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider)
		if got.Status != checks.CheckFail {
			t.Fatalf("keyring = %q, want %q (%s)", got.Status, checks.CheckFail, got.Detail)
		}
		for _, want := range []string{"SSH", "API key"} {
			if !strings.Contains(got.Remedy, want) {
				t.Errorf("remedy = %q, want it to mention %q", got.Remedy, want)
			}
		}
	})
}

// TestDaemonCheckWritesNoCredentialMaterial is bullet 4's last rule: token
// material stays off status reports. A configured key and a stored subscription
// token must not appear anywhere in either output form.
func TestDaemonCheckWritesNoCredentialMaterial(t *testing.T) {
	const key = "sk-should-never-be-printed"
	const token = "access-token-should-never-be-printed"

	home := daemonTestEnv(t)
	t.Setenv("CHECK_TEST_SECRET", key)
	daemonWriteUserConfig(t, home, strings.Join([]string{
		"[providers.remote]",
		`type = "openai_compatible"`,
		`base_url = "https://provider.example/v1"`,
		`api_key_env = "CHECK_TEST_SECRET"`,
		"",
		"[providers.codex]",
		`type = "openai_codex"`,
		`auth = "oauth"`,
		`base_url = "https://chatgpt.example/backend-api"`,
		"",
	}, "\n"))
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)
	oldEndpoint := daemonCheckProbeEndpoint
	t.Cleanup(func() { daemonCheckProbeEndpoint = oldEndpoint })
	daemonCheckProbeEndpoint = func(context.Context, string) error { return nil }

	store := newCheckMemStore()
	store.entries["marshal:provider:codex"] = []byte(
		fmt.Sprintf(`{"access_token":%q,"refresh_token":"%s","token_type":"Bearer"}`, token, token))
	checkSubscriptionAuth(t, checkStoreOpener(store))

	jsonOut, _, _ := checkTestRun(t, "--json")
	textOut, _, _ := checkTestRun(t)
	for name, out := range map[string]string{"--json": jsonOut, "text": textOut} {
		for _, secret := range []string{key, token} {
			if strings.Contains(out, secret) {
				t.Errorf("%s output carries credential material %q:\n%s", name, secret, out)
			}
		}
	}
	// Presence is still reported: the operator learns the key and token are
	// there without learning what they are.
	if !strings.Contains(jsonOut, "ready for the daemon") {
		t.Errorf("the report does not say the providers are ready:\n%s", jsonOut)
	}
}

// TestDaemonCheckTextIsAReadableRunbook pins the human form: every check's label
// with its status, the fact beneath it, and the next step where there is one.
func TestDaemonCheckTextIsAReadableRunbook(t *testing.T) {
	home := daemonTestEnv(t)
	daemonWriteUserConfig(t, home, "[daemon]\nweb_listen = \"unix\"\nweb_url = \"https://marshal.example.com\"\n")
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=no\n",
	})
	checkTestDaemon(t, daemon.Info{WebListen: "unix:/tmp/web.sock"}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)
	oldEndpoint := daemonCheckProbeEndpoint
	t.Cleanup(func() { daemonCheckProbeEndpoint = oldEndpoint })
	daemonCheckProbeEndpoint = func(context.Context, string) error { return nil }

	stdout, _, err := checkTestRun(t)
	if err == nil {
		t.Fatal("linger off exited zero, want a failing check")
	}
	for _, want := range []string{
		"checks: fail",
		"Service identity and boot policy: fail",
		"Web listener and socket ownership: ok",
		"Proxy login: unverified (proved by a browser on another device)",
		"  next: ",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("text output = %q, want it to contain %q", stdout, want)
		}
	}
}

// TestDaemonCheckNamesTheNamedInstance keeps plan 6.3 composed: a named
// instance's check report says which daemon it is about, so two instances on one
// machine do not read as the same service.
func TestDaemonCheckNamesTheNamedInstance(t *testing.T) {
	daemonTestEnv(t)
	inst, err := daemon.ParseInstance("staging")
	if err != nil {
		t.Fatalf("parse instance: %v", err)
	}
	oldManager := daemonManagerForInstance
	t.Cleanup(func() { daemonManagerForInstance = oldManager })
	daemonManagerForInstance = func(h string, got daemon.Instance) (*daemon.Manager, error) {
		if got != inst {
			t.Fatalf("manager asked for %q, want %q", got, inst)
		}
		return &daemon.Manager{
			GOOS: "linux", Home: h, UID: 501, Instance: got,
			UnitDir: filepath.Join(h, ".config", "systemd", "user"),
			Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				joined := name + " " + strings.Join(args, " ")
				switch {
				case strings.HasPrefix(joined, "systemctl --user show"):
					return []byte("LoadState=loaded\nActiveState=active\nMainPID=1\n"), nil
				case strings.HasPrefix(joined, "loginctl show-user"):
					return []byte("Linger=yes\n"), nil
				}
				return nil, nil
			},
		}, nil
	}
	checkTestDaemon(t, daemon.Info{}, errors.New("dial unix: no such file"))
	// A listener that answers both questions, so the report's overall state is
	// the service's own and the command succeeds: this test is about which
	// daemon the report names.
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)
	oldEndpoint := daemonCheckProbeEndpoint
	t.Cleanup(func() { daemonCheckProbeEndpoint = oldEndpoint })
	daemonCheckProbeEndpoint = func(context.Context, string) error { return nil }

	var stdout, stderr bytes.Buffer
	if err := runDaemon(context.Background(), []string{"check", "--instance", "staging", "--json"},
		strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("daemon check --instance staging: %v\nstderr: %s", err, stderr.String())
	}
	report := checkTestDecode(t, stdout.String())
	if report.Instance != "staging" {
		t.Errorf("instance = %q, want staging", report.Instance)
	}
	service := checkByID(t, report, checks.CheckIDService)
	if !strings.Contains(service.Detail, `instance "staging"`) {
		t.Errorf("service detail = %q, want it to name the instance", service.Detail)
	}
	if !strings.Contains(service.Detail, inst.Unit()) {
		t.Errorf("service detail = %q, want the instance's own unit %q", service.Detail, inst.Unit())
	}
	if report.Checks[0].ID != checks.CheckIDService {
		t.Errorf("first check = %q, want the service", report.Checks[0].ID)
	}
}

// TestDaemonStatusChecksAddsTheSetupReport keeps `status --json --checks` a
// composition of the two documents rather than a second implementation: the
// status document carries the checks, and without the flag it does not.
func TestDaemonStatusChecksAddsTheSetupReport(t *testing.T) {
	daemonTestEnv(t)
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)

	run := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if err := runDaemon(context.Background(), append([]string{"status"}, args...),
			strings.NewReader(""), &stdout, &stderr); err != nil {
			t.Fatalf("daemon status %v: %v\nstderr: %s", args, err, stderr.String())
		}
		return stdout.String()
	}

	var plain daemon.Status
	if err := json.Unmarshal([]byte(run("--json")), &plain); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if len(plain.Checks) != 0 {
		t.Errorf("status --json carries %d checks, want none without --checks", len(plain.Checks))
	}

	var withChecks daemon.Status
	if err := json.Unmarshal([]byte(run("--json", "--checks")), &withChecks); err != nil {
		t.Fatalf("decode status with checks: %v", err)
	}
	if len(withChecks.Checks) != 8 {
		t.Fatalf("status --checks has %d checks, want 8", len(withChecks.Checks))
	}
	if withChecks.Checks[0].ID != checks.CheckIDService {
		t.Errorf("first check = %q, want the service", withChecks.Checks[0].ID)
	}
}

// TestDaemonCheckKeepsGoingWhenTheConfigIsUnreadable: the command answers even
// when the user config cannot be read, because the service check is still the
// reader's first question.
func TestDaemonCheckKeepsGoingWhenTheConfigIsUnreadable(t *testing.T) {
	home := daemonTestEnv(t)
	path := filepath.Join(home, ".config", "marshal", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// A config TOML refuses: the command still has to report.
	if err := os.WriteFile(path, []byte("this is not toml {{{\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)

	stdout, stderr, err := checkTestRun(t, "--json")
	if err != nil {
		t.Fatalf("daemon check with an unreadable config: %v\nstderr: %s", err, stderr)
	}
	report := checkTestDecode(t, stdout)
	if got := checkByID(t, report, checks.CheckIDService); got.Status != checks.CheckUnverified {
		t.Fatalf("service = %q, want %q: the service check does not depend on the config",
			got.Status, checks.CheckUnverified)
	}
	// With no config, no provider is configured, and the check says so.
	if got := checkByID(t, report, checks.CheckIDProvider); got.Status != checks.CheckWarn {
		t.Fatalf("provider = %q, want %q", got.Status, checks.CheckWarn)
	}
}

// TestDaemonCheckRejectsAnArgument keeps the command's surface honest.
func TestDaemonCheckRejectsAnArgument(t *testing.T) {
	daemonTestEnv(t)
	if _, _, err := checkTestRun(t, "now"); err == nil {
		t.Fatal("daemon check accepted an argument, want a refusal")
	}
	// The subcommand is dispatched and named in the usage hint.
	if err := runDaemon(context.Background(), nil, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err == nil ||
		!strings.Contains(err.Error(), "check") {
		t.Fatalf("usage hint = %v, want it to name check", err)
	}
}

// TestDaemonCheckSocketFactsComeFromTheFileSystem: the check reads the web
// socket's mode and owner from the file, and a missing file is reported as the
// path alone rather than guessed at.
func TestDaemonCheckSocketFactsComeFromTheFileSystem(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "web.sock")
	if err := os.WriteFile(path, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	facts := statSocket(path)
	if facts == nil {
		t.Fatal("statSocket answered nil for a file that exists")
	}
	if facts.Mode.Perm() != 0o600 {
		t.Errorf("mode = %04o, want 0600", facts.Mode.Perm())
	}
	if facts.UID != os.Getuid() {
		t.Errorf("uid = %d, want %d", facts.UID, os.Getuid())
	}
	if gone := statSocket(filepath.Join(dir, "absent.sock")); gone != nil {
		t.Errorf("statSocket = %+v for a missing file, want nil", gone)
	}

	// A loopback listener has no socket file, so there are no facts to read.
	if facts := socketFactsFor("127.0.0.1:7700"); facts != nil {
		t.Errorf("socketFactsFor(loopback) = %+v, want nil", facts)
	}
}

// keep config imported for the fixtures above, which write one through the
// production loader's own path.
var _ = config.UserConfigPath

// subscriptionCheckSetup writes the subscription config and scripts the
// service, daemon, listener and socket facts every provider check reads.
func subscriptionCheckSetup(t *testing.T) string {
	t.Helper()
	home := daemonTestEnv(t)
	daemonWriteUserConfig(t, home, strings.Join([]string{
		"[providers.codex]",
		`type = "openai_codex"`,
		`auth = "oauth"`,
		`base_url = "https://chatgpt.example/backend-api"`,
		"",
	}, "\n"))
	checkTestServiceManager(t, map[string]string{
		"systemctl --user show": "LoadState=loaded\nActiveState=active\nMainPID=1\n",
		"loginctl show-user":    "Linger=yes\n",
	})
	checkTestDaemon(t, daemon.Info{}, nil)
	checkTestProbe(t, ListenerProbe{})
	checkTestStat(t, nil)
	return home
}

// TestDaemonCheckNamesWhereASignInIsKept: a ready subscription says whether
// its token is in the keyring or in a private file.
func TestDaemonCheckNamesWhereASignInIsKept(t *testing.T) {
	const tokenJSON = `{"access_token":"fixture-access","refresh_token":"fixture-refresh","token_type":"Bearer"}`

	t.Run("a private file", func(t *testing.T) {
		subscriptionCheckSetup(t)
		store := signins.Open(signins.Options{
			Mode: "file",
			Dir:  filepath.Join(t.TempDir(), "sign-ins"),
		})
		if err := store.Set("marshal:provider:codex", []byte(tokenJSON)); err != nil {
			t.Fatalf("seed the sign-in: %v", err)
		}
		checkSubscriptionAuth(t, func(string) (credentials.Store, error) { return store, nil })

		stdout, stderr, err := checkTestRun(t, "--json")
		if err != nil {
			t.Fatalf("daemon check: %v\nstderr: %s", err, stderr)
		}
		got := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider)
		if got.Status != checks.CheckOK {
			t.Fatalf("subscription = %q, want %q (%s)", got.Status, checks.CheckOK, got.Detail)
		}
		if !strings.Contains(got.Detail, "signed in, kept in a private file") {
			t.Fatalf("detail = %q, want it to name the private file", got.Detail)
		}
	})

	t.Run("the keyring", func(t *testing.T) {
		subscriptionCheckSetup(t)
		mem := credentials.NewMemStore()
		store := signins.Open(signins.Options{
			Mode: "auto",
			Dir:  filepath.Join(t.TempDir(), "sign-ins"),
			Keyring: func() (credentials.Store, error) {
				return mem, nil
			},
			Wait:         time.Second,
			FileFallback: true,
		})
		if err := store.Set("marshal:provider:codex", []byte(tokenJSON)); err != nil {
			t.Fatalf("seed the sign-in: %v", err)
		}
		checkSubscriptionAuth(t, func(string) (credentials.Store, error) { return store, nil })

		stdout, stderr, err := checkTestRun(t, "--json")
		if err != nil {
			t.Fatalf("daemon check: %v\nstderr: %s", err, stderr)
		}
		got := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider)
		if got.Status != checks.CheckOK {
			t.Fatalf("subscription = %q, want %q (%s)", got.Status, checks.CheckOK, got.Detail)
		}
		if !strings.Contains(got.Detail, "signed in, kept in the keyring") {
			t.Fatalf("detail = %q, want it to name the keyring", got.Detail)
		}
	})
}

// TestDaemonCheckNamesTheSettingWhenNothingTakesIt: where no place would take
// a sign-in, the check names the setting that lets a private file take it.
func TestDaemonCheckNamesTheSettingWhenNothingTakesIt(t *testing.T) {
	subscriptionCheckSetup(t)
	checkSubscriptionAuth(t, func(string) (credentials.Store, error) {
		return nil, credentials.ErrKeyringUnavailable
	})

	stdout, _, err := checkTestRun(t, "--json")
	if err == nil {
		t.Fatal("an inaccessible keyring exited zero, want a failing check")
	}
	got := checkByID(t, checkTestDecode(t, stdout), checks.CheckIDProvider)
	if got.Status != checks.CheckFail {
		t.Fatalf("provider = %q, want %q (%s)", got.Status, checks.CheckFail, got.Detail)
	}
	if want := `Set sign_ins = "file" under [credentials] to keep it in a private file.`; !strings.Contains(got.Detail, want) {
		t.Fatalf("detail = %q, want it to say %q", got.Detail, want)
	}
}
