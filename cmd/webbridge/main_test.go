package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/buildinfo"
	"marshal/internal/testenv"
	"marshal/web/bridge"
	"marshal/web/bridge/contract"
)

// TestMain lets this test binary stand in for webbridge: the restart test
// starts a copy of this executable and expects a daemon, not a test run. The
// variable is how the copy knows which it is.
//
// The tests here run a real daemon, so the package default environment is
// isolated first: the developer's own config, data dir and provider keys must
// not reach a daemon the suite starts.
func TestMain(m *testing.M) {
	if os.Getenv(testAsBinaryEnv) == "1" {
		// The copy's arguments are webbridge's, so main serves until it is
		// asked to stop or re-execute itself.
		main()
		os.Exit(0)
	}
	// A daemon the tests start puts factory workers' temp roots under
	// /var/tmp; keep them in a folder of this run's own, so a test run never
	// leaves marshal-<uid>-<hash> folders in the host's /var/tmp. The
	// variable is inherited by the copies this binary starts as a daemon.
	root, err := os.MkdirTemp("", "webbridge-worker-tmp-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "worker temp base:", err)
		os.Exit(1)
	}
	if err := os.Setenv(workerTmpBaseEnv, root); err != nil {
		fmt.Fprintln(os.Stderr, "worker temp base:", err)
		os.Exit(1)
	}
	code := testenv.Run(m)
	_ = os.RemoveAll(root)
	os.Exit(code)
}

// The daemon's workers build under /var/tmp unless workerTmpBaseEnv names
// another folder; this package's TestMain points it at a temp folder of the
// run's own, so a test run leaves no marshal-<uid>-<hash> behind in the host's
// /var/tmp.
func TestWorkerTmpBaseIsOverridable(t *testing.T) {
	t.Setenv(workerTmpBaseEnv, "")
	if got := workerTmpBase(); got != "/var/tmp" {
		t.Fatalf("workerTmpBase() with no override = %q, want /var/tmp", got)
	}
	base := t.TempDir()
	t.Setenv(workerTmpBaseEnv, base)
	if got := workerTmpBase(); got != base {
		t.Fatalf("workerTmpBase() = %q, want %q", got, base)
	}
}

func TestParseConfigDefaults(t *testing.T) {
	// Ensure env vars do not leak host state into the defaults test.
	isolateWebbridgeEnv(t)
	data := t.TempDir()
	t.Setenv("MARSHAL_DATA_DIR", data)

	cfg, err := parseConfig(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	dir := filepath.Join(data, "daemon")
	if want := filepath.Join(dir, "marshal.sock"); cfg.socket != want {
		t.Errorf("socket = %q, want %q", cfg.socket, want)
	}
	if want := filepath.Join(dir, "state"); cfg.stateDir != want {
		t.Errorf("stateDir = %q, want %q", cfg.stateDir, want)
	}
	if want := filepath.Join(dir, "fleet.json"); cfg.workspace != want {
		t.Errorf("workspace = %q, want %q", cfg.workspace, want)
	}
	if cfg.egress != "off" {
		t.Errorf("egress = %q, want off", cfg.egress)
	}
	if cfg.cwdRoot != "" {
		t.Errorf("cwdRoot = %q, want empty: the daemon registers no working-directory project", cfg.cwdRoot)
	}
	if cfg.webListen != "" {
		t.Errorf("webListen = %q, want empty: no web listener by default", cfg.webListen)
	}
	if cfg.webGroup != "" {
		t.Errorf("webGroup = %q, want empty", cfg.webGroup)
	}
	if cfg.marshalBin != "marshal" {
		t.Errorf("marshalBin = %q, want marshal", cfg.marshalBin)
	}
}

func TestParseConfigEnvAndFlags(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("WEBBRIDGE_WEB_LISTEN", "127.0.0.1:9999")
	t.Setenv("WEBBRIDGE_CWD_ROOT", "/env/root")

	// Env applies when flags are absent.
	cfg, err := parseConfig(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if cfg.webListen != "127.0.0.1:9999" || cfg.cwdRoot != "/env/root" {
		t.Errorf("env not applied: %+v", cfg)
	}

	// Flags win over env.
	cfg, err = parseConfig([]string{
		"--web-listen", "127.0.0.1:1234",
		"--marshal-bin", "/bin/custom",
		"--cwd-root", "/flag/root",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if cfg.webListen != "127.0.0.1:1234" || cfg.marshalBin != "/bin/custom" || cfg.cwdRoot != "/flag/root" {
		t.Errorf("cfg = %+v", cfg)
	}
}

// TestParseConfigReadsTheWebListener: --web-listen, --web-group and
// --preview-url reach the config, by flag and by variable; the listener's own
// syntax is the bridge's to check (D3).
func TestParseConfigReadsTheWebListener(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())

	cfg, err := parseConfig([]string{
		"--web-listen", "unix",
		"--preview-url", "https://previews.example",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if cfg.webListen != "unix" {
		t.Errorf("webListen = %q, want unix", cfg.webListen)
	}
	if cfg.previewURL != "https://previews.example" {
		t.Errorf("previewURL = %q, want https://previews.example", cfg.previewURL)
	}

	cfg, err = parseConfig([]string{"--web-listen", "/tmp/web.sock", "--web-group", "wheel"}, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig with a socket path and a group: %v", err)
	}
	if cfg.webListen != "/tmp/web.sock" || cfg.webGroup != "wheel" {
		t.Errorf("got webListen %q, webGroup %q", cfg.webListen, cfg.webGroup)
	}

	t.Setenv("WEBBRIDGE_WEB_LISTEN", "127.0.0.1:7800")
	t.Setenv("WEBBRIDGE_PREVIEW_URL", "http://previews.example:8080")
	cfg, err = parseConfig(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig from the variables: %v", err)
	}
	if cfg.webListen != "127.0.0.1:7800" || cfg.previewURL != "http://previews.example:8080" {
		t.Errorf("variables not applied: %+v", cfg)
	}
}

// studioIndexBody is what writeStudioIndex puts in a Studio's index.html: a
// marker the tests look for in what GET / answers.
const studioIndexBody = "<!doctype html><title>Marshal Studio</title>\n"

// writeStudioIndex makes dir a Studio directory — one holding the index.html
// the daemon serves at / — and answers it.
func writeStudioIndex(t *testing.T, dir string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(studioIndexBody), 0o644); err != nil {
		t.Fatalf("write the Studio's index.html: %v", err)
	}
	return dir
}

// TestParseConfigReadsTheStudioDir: --studio-dir and WEBBRIDGE_STUDIO_DIR
// name the Studio's files, and a directory that holds no index.html is
// refused, naming the path it was given (D12).
func TestParseConfigReadsTheStudioDir(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	studio := writeStudioIndex(t, t.TempDir())

	cfg, err := parseConfig([]string{"--studio-dir", studio}, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig --studio-dir: %v", err)
	}
	if cfg.studioDir != studio {
		t.Errorf("studioDir = %q, want %q", cfg.studioDir, studio)
	}

	t.Setenv("WEBBRIDGE_STUDIO_DIR", studio)
	cfg, err = parseConfig(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig WEBBRIDGE_STUDIO_DIR: %v", err)
	}
	if cfg.studioDir != studio {
		t.Errorf("studioDir = %q from the variable, want %q", cfg.studioDir, studio)
	}

	// A directory with no index.html is not a Studio: it is refused now,
	// naming the path, rather than serving a 503 over later.
	empty := t.TempDir()
	if _, err := parseConfig([]string{"--studio-dir", empty}, io.Discard); err == nil {
		t.Fatalf("--studio-dir %s accepted with no index.html", empty)
	} else if !strings.Contains(err.Error(), empty) || !strings.Contains(err.Error(), "index.html") {
		t.Errorf("error %q does not name %s and the index.html it lacks", err, empty)
	}

	// Nor is one whose index.html is not a regular file: a directory of that
	// name stats fine, and would be served as the Studio's front page.
	notFile := t.TempDir()
	if err := os.Mkdir(filepath.Join(notFile, "index.html"), 0o755); err != nil {
		t.Fatalf("make index.html a directory: %v", err)
	}
	if _, err := parseConfig([]string{"--studio-dir", notFile}, io.Discard); err == nil {
		t.Fatalf("--studio-dir %s accepted with a directory called index.html", notFile)
	} else if !strings.Contains(err.Error(), notFile) || !strings.Contains(err.Error(), "index.html") {
		t.Errorf("error %q does not name %s and the index.html it refuses", err, notFile)
	}
}

// TestTheTokenAndTLSFlagsAreRefused: the token and TLS flags retired with the
// TCP listener are refused, whether the command line or the variable carried
// them, naming --web-listen and the proxy that goes in front of it (D2, D3).
func TestTheTokenAndTLSFlagsAreRefused(t *testing.T) {
	cases := []struct {
		name string
		args []string
		env  map[string]string
	}{
		{"token flag", []string{"--token", "s3cret"}, nil},
		{"token variable", nil, map[string]string{"WEBBRIDGE_TOKEN": "s3cret"}},
		{"tls cert flag", []string{"--tls-cert", "/c.pem"}, nil},
		{"tls cert variable", nil, map[string]string{"WEBBRIDGE_TLS_CERT": "/c.pem"}},
		{"tls key flag", []string{"--tls-key", "/k.pem"}, nil},
		{"tls key variable", nil, map[string]string{"WEBBRIDGE_TLS_KEY": "/k.pem"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateWebbridgeEnv(t)
			t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := parseConfig(tc.args, io.Discard)
			if err == nil {
				t.Fatalf("parseConfig(%v) accepted a retired flag", tc.args)
			}
			if !strings.Contains(err.Error(), "is retired") || !strings.Contains(err.Error(), "--web-listen") {
				t.Errorf("error %q does not retire the flag for --web-listen", err)
			}
		})
	}
}

// TestTheContainerFlagsAreRefused: the container's state volume and project
// mounts retired with it, since the daemon runs on the host and keeps its
// state in --state-dir. A unit or a hand-run container that still carries
// them is refused by name, naming D5, rather than by the parser's "flag
// provided but not defined".
func TestTheContainerFlagsAreRefused(t *testing.T) {
	cases := []struct {
		name string
		args []string
		env  map[string]string
		flag string
	}{
		{"state volume flag", []string{"--state-volume", "marshal-state"}, nil, "--state-volume"},
		{"state volume flag bare", []string{"--state-volume"}, nil, "--state-volume"},
		{"state volume variable", nil, map[string]string{"WEBBRIDGE_STATE_VOLUME": "marshal-state"}, "--state-volume"},
		{"project mount flag", []string{"--project-mount", "/repo=/mnt/repo"}, nil, "--project-mount"},
		{"project mount flag bare", []string{"--project-mount"}, nil, "--project-mount"},
		{"project mounts repeated", []string{"--project-mount", "/a=/x", "--project-mount", "/b=/y"}, nil, "--project-mount"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateWebbridgeEnv(t)
			t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
			// The variable is set by the case that uses it and blanked for
			// the others, so a host that exports it cannot decide this test.
			t.Setenv("WEBBRIDGE_STATE_VOLUME", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := parseConfig(tc.args, io.Discard)
			if err == nil {
				t.Fatalf("parseConfig(%v) accepted a retired container flag", tc.args)
			}
			for _, want := range []string{tc.flag, "is retired", "--state-dir", "D5"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %s", err, want)
				}
			}
		})
	}
}

// TestAPreviewAddrMustBeLoopback: previews are a loopback origin of their
// own, so an address that binds every interface is refused, and a loopback
// one (or "off") is not.
func TestAPreviewAddrMustBeLoopback(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:3000", ":3000", "192.168.1.5:3000"} {
		t.Run(addr, func(t *testing.T) {
			isolateWebbridgeEnv(t)
			t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
			_, err := parseConfig([]string{"--preview-addr", addr}, io.Discard)
			if err == nil {
				t.Fatalf("--preview-addr %s accepted; want a loopback refusal", addr)
			}
			if !strings.Contains(err.Error(), "--preview-addr") {
				t.Errorf("error %q does not name --preview-addr", err)
			}
		})
	}
	for _, addr := range []string{"127.0.0.1:3000", "localhost:3000", "[::1]:3000", "off"} {
		t.Run(addr, func(t *testing.T) {
			isolateWebbridgeEnv(t)
			t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
			if _, err := parseConfig([]string{"--preview-addr", addr}, io.Discard); err != nil {
				t.Errorf("--preview-addr %s refused: %v", addr, err)
			}
		})
	}
}

// TestWebGroupNeedsAWebListener: a group without a listener to share has
// nothing to apply to.
func TestWebGroupNeedsAWebListener(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	_, err := parseConfig([]string{"--web-group", "wheel"}, io.Discard)
	if err == nil {
		t.Fatal("--web-group without --web-listen was accepted")
	}
	if !strings.Contains(err.Error(), "--web-group") {
		t.Errorf("error %q does not name --web-group", err)
	}
}

// TestParseConfigReadsTheTunnelsFlag: --tunnels and WEBBRIDGE_TUNNELS turn
// the tunnels helper on, and a variable that does not parse is an error
// naming it.
func TestParseConfigReadsTheTunnelsFlag(t *testing.T) {
	for _, k := range []string{"WEBBRIDGE_TUNNELS", "WEBBRIDGE_ADDR", "WEBBRIDGE_SOCKET"} {
		t.Setenv(k, "")
	}
	cfg, err := parseConfig(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if cfg.tunnels {
		t.Error("tunnels = true with neither the flag nor the variable; want false")
	}

	cfg, err = parseConfig([]string{"--tunnels"}, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig --tunnels: %v", err)
	}
	if !cfg.tunnels {
		t.Error("tunnels = false with --tunnels; want true")
	}

	t.Setenv("WEBBRIDGE_TUNNELS", "1")
	cfg, err = parseConfig(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig WEBBRIDGE_TUNNELS=1: %v", err)
	}
	if !cfg.tunnels {
		t.Error("tunnels = false with WEBBRIDGE_TUNNELS=1; want true")
	}

	t.Setenv("WEBBRIDGE_TUNNELS", "maybe")
	if _, err := parseConfig(nil, io.Discard); err == nil {
		t.Fatal("WEBBRIDGE_TUNNELS=maybe: expected error, got nil")
	} else if !strings.Contains(err.Error(), "WEBBRIDGE_TUNNELS") {
		t.Errorf("error %q does not name WEBBRIDGE_TUNNELS", err)
	}
}

func TestParseConfigProjects(t *testing.T) {
	cfg, err := parseConfig([]string{"--project", "/tmp/project"}, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if len(cfg.projects) != 1 || cfg.projects[0] != "/tmp/project" {
		t.Fatalf("projects = %#v", cfg.projects)
	}
}

func TestParseConfigRejectsArgs(t *testing.T) {
	if _, err := parseConfig([]string{"bogus"}, io.Discard); err == nil {
		t.Fatal("positional arg: expected error, got nil")
	}
	if _, err := parseConfig([]string{"--nope"}, io.Discard); err == nil {
		t.Fatal("unknown flag: expected error, got nil")
	}
}

func TestAskpassAnswersUsernameAndPassword(t *testing.T) {
	t.Setenv("MARSHAL_ASKPASS_USER", "x-access-token")
	t.Setenv("MARSHAL_ASKPASS_SECRET", "sk-secret")

	if got := askpassResponse("Username for 'https://github.com': "); got != "x-access-token" {
		t.Errorf("username prompt answered %q", got)
	}
	if got := askpassResponse("Password for 'https://github.com': "); got != "sk-secret" {
		t.Errorf("password prompt answered %q", got)
	}
}

func TestAskpassModeShortCircuitsRun(t *testing.T) {
	t.Setenv("MARSHAL_ASKPASS", "1")
	t.Setenv("MARSHAL_ASKPASS_SECRET", "sk-secret")

	var out strings.Builder
	err := run(context.Background(),
		[]string{"Password for 'https://github.com': "},
		&out, io.Discard)
	if err != nil {
		t.Fatalf("run in askpass mode: %v", err)
	}
	if strings.TrimSpace(out.String()) != "sk-secret" {
		t.Fatalf("askpass printed %q, want the secret", out.String())
	}
}

func TestParseConfigLimitFlags(t *testing.T) {
	cfg, err := parseConfig([]string{"--max-concurrent", "9", "--max-disk-mb", "100", "--max-clone-mb", "50"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.maxConcurrent != 9 || cfg.maxDiskMB != 100 || cfg.maxCloneMB != 50 {
		t.Fatalf("got %+v", cfg)
	}
}

func TestWebbridgeReportsItsVersion(t *testing.T) {
	var out strings.Builder
	if err := run(context.Background(), []string{"--version"},
		&out, io.Discard); err != nil {
		t.Fatalf("run --version: %v", err)
	}
	if !strings.Contains(out.String(), "webbridge") {
		t.Fatalf("--version output does not contain 'webbridge': %q", out.String())
	}
}

// TestVersionReportsTheControlLevel pins fast restart R3's half of the banner:
// the daemon's --version names the control level it speaks and the oldest agent
// level it drives, on a line of its own, so a staging records both and the
// hand-over decision has something to compare. The version word stays the
// banner's second word, where every existing reader finds it.
func TestVersionReportsTheControlLevel(t *testing.T) {
	lines := strings.Split(versionString(), "\n")
	if len(lines) != 2 {
		t.Fatalf("versionString() = %q, want two lines: the banner and the control levels", versionString())
	}
	if want := "webbridge "; !strings.HasPrefix(lines[0], want) {
		t.Fatalf("first line = %q, want it to start %q: the version word must not move", lines[0], want)
	}
	if got, want := lines[1], contract.ControlVersionLine(); got != want {
		t.Fatalf("control line = %q, want %q", got, want)
	}
}

// TestDaemonVersionResolvesASourceBuild pins task 3's first step: the
// bridge's own version — which GET /api/daemon reports and the fleet carries
// as its buildVersion — is buildinfo.Version(version), so a source build
// names its commit instead of falling back to plain dev (decision 7).
func TestDaemonVersionResolvesASourceBuild(t *testing.T) {
	oldVersion, oldRead := version, buildinfo.ReadBuildInfo
	t.Cleanup(func() { version, buildinfo.ReadBuildInfo = oldVersion, oldRead })

	version = ""
	buildinfo.ReadBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
		}}, true
	}

	if got, want := daemonVersion(), "dev+0123456789ab"; got != want {
		t.Fatalf("daemonVersion() = %q, want %q", got, want)
	}
}

// TestTheBridgesSourceRuleMatchesBuildinfo pins the copy: web/bridge cannot
// import internal/buildinfo (TestWebIsStdlibOnly), so bridge.SourceBuild
// repeats the rule and this package, which may import both, holds them
// together (decision 3).
func TestTheBridgesSourceRuleMatchesBuildinfo(t *testing.T) {
	for _, tc := range []struct {
		version string
		source  bool
	}{
		{"", false},
		{"dev", true},
		{"dev+abc123def456", true},
		{"dev+abc123def456+dirty", true},
		{"v1.2.3", false},
		{"v1.2.3+dirty", false},
		{"devel", false},
		{"devx", false},
	} {
		if got, want := bridge.SourceBuild(tc.version), buildinfo.IsSource(tc.version); got != want {
			t.Errorf("SourceBuild(%q) = %v, buildinfo.IsSource = %v", tc.version, got, want)
		}
		if got := bridge.SourceBuild(tc.version); got != tc.source {
			t.Errorf("SourceBuild(%q) = %v, want %v", tc.version, got, tc.source)
		}
		if got := buildinfo.IsSource(tc.version); got != tc.source {
			t.Errorf("buildinfo.IsSource(%q) = %v, want %v", tc.version, got, tc.source)
		}
	}
}

func TestParseConfigSecretsBackends(t *testing.T) {
	for _, k := range []string{"WEBBRIDGE_SECRETS", "WEBBRIDGE_SECRETS_KEY_FILE", "WEBBRIDGE_BAO_ADDR", "WEBBRIDGE_BAO_MOUNT"} {
		t.Setenv(k, "")
	}
	cfg, err := parseConfig(nil, io.Discard)
	if err != nil || cfg.secrets != "env" {
		t.Fatalf("default: %v, %q", err, cfg.secrets)
	}
	cfg, err = parseConfig([]string{"--secrets", "local", "--secrets-key-file", "/k"}, io.Discard)
	if err != nil || cfg.secrets != "local" || cfg.secretsKeyFile != "/k" {
		t.Fatalf("local: %v, %+v", err, cfg)
	}
	if _, err := parseConfig([]string{"--secrets", "local"}, io.Discard); err == nil {
		t.Error("local without a key file accepted")
	}
	cfg, err = parseConfig([]string{"--secrets", "openbao", "--bao-addr", "https://b:8200",
		"--bao-role-id-file", "/r", "--bao-secret-id-file", "/s", "--bao-ca-file", "/c"}, io.Discard)
	if err != nil || cfg.baoMount != "secret" || cfg.baoAddr != "https://b:8200" || cfg.baoCAFile != "/c" {
		t.Fatalf("openbao: %v, %+v", err, cfg)
	}
	if _, err := parseConfig([]string{"--secrets", "openbao", "--bao-addr", "x"}, io.Discard); err == nil {
		t.Error("openbao without id files accepted")
	}
	if _, err := parseConfig([]string{"--secrets", "vault"}, io.Discard); err == nil {
		t.Error("unknown backend accepted")
	}
	t.Setenv("WEBBRIDGE_SECRETS", "local")
	t.Setenv("WEBBRIDGE_SECRETS_KEY_FILE", "/envkey")
	cfg, err = parseConfig(nil, io.Discard)
	if err != nil || cfg.secrets != "local" || cfg.secretsKeyFile != "/envkey" {
		t.Fatalf("env fallback: %v, %+v", err, cfg)
	}
}

func TestSecretsInitKeySubcommand(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	var out strings.Builder
	if err := run(context.Background(), []string{"secrets", "init-key", key}, &out, io.Discard); err != nil {
		t.Fatalf("init-key: %v", err)
	}
	info, err := os.Stat(key)
	if err != nil || info.Mode().Perm() != 0o600 || info.Size() != 32 {
		t.Fatalf("key file: %v %v", info, err)
	}
	if err := run(context.Background(), []string{"secrets", "init-key", key}, &out, io.Discard); err == nil {
		t.Error("overwrote existing key")
	}
	if err := run(context.Background(), []string{"secrets", "bogus"}, &out, io.Discard); err == nil {
		t.Error("bad subcommand accepted")
	}
}

func TestBuildSecretProvider(t *testing.T) {
	root := t.TempDir()
	key := filepath.Join(root, "key")
	if err := run(context.Background(), []string{"secrets", "init-key", key}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	p, err := buildSecretProvider(config{secrets: "local", secretsKeyFile: key, stateDir: filepath.Join(root, "state")})
	if err != nil || p.Name() != "local" {
		t.Fatalf("local: %v", err)
	}
	if _, err := buildSecretProvider(config{secrets: "local", secretsKeyFile: key, stateDir: root}); err == nil {
		t.Error("key inside state dir accepted")
	}
	p, err = buildSecretProvider(config{secrets: "env"})
	if err != nil || p.Name() != "env" {
		t.Fatalf("env: %v", err)
	}
}

func TestListenPreviewDefaultsToALoopbackPort(t *testing.T) {
	ln, err := listenPreview("")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr.Port == 0 || !addr.IP.IsLoopback() {
		t.Fatalf("preview address = %v, want a bound loopback port", ln.Addr())
	}
}

// TestPrintEnvWritesTheMarkerAndTheEnvironment: the subcommand prints the
// marker and then the environment, NUL-terminated, and nothing else, so the
// login shell that runs it can parse the lot (P4 D7).
func TestPrintEnvWritesTheMarkerAndTheEnvironment(t *testing.T) {
	t.Setenv("P6_PRINTED", "yes")

	var out strings.Builder
	handled, err := runSubcommand(context.Background(), []string{"print-env"}, &out)
	if err != nil || !handled {
		t.Fatalf("print-env: handled = %v, err = %v", handled, err)
	}
	got := out.String()
	at := strings.Index(got, bridge.EnvMarker)
	if at < 0 {
		t.Fatalf("output = %q, want the environment marker", got)
	}
	want := "P6_PRINTED=yes\x00"
	if rest := got[at+len(bridge.EnvMarker):]; !strings.Contains(rest, want) {
		t.Fatalf("output after the marker holds no %q", want)
	}
	if !strings.HasSuffix(got, "\x00") {
		t.Fatalf("output does not end with a NUL: %q", got)
	}

	if handled, err := runSubcommand(context.Background(), []string{"print-env", "extra"}, io.Discard); !handled || err == nil {
		t.Fatalf("print-env extra: handled = %v, err = %v, want a refusal", handled, err)
	}
}

// TestTheLocalResolverPrintsWithThisBinary: the daemon's resolver runs
// this executable with print-env, so a project child prints the environment
// its own bridge sees.
func TestTheLocalResolverPrintsWithThisBinary(t *testing.T) {
	env, err := localProjectEnv()
	if err != nil {
		t.Fatalf("localProjectEnv: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	want := []string{exe, "print-env"}
	if len(env.PrintEnv) != len(want) || env.PrintEnv[0] != want[0] || env.PrintEnv[1] != want[1] {
		t.Fatalf("PrintEnv = %q, want %q", env.PrintEnv, want)
	}
}

// TestStartupServesWhileARestoreIsBlocked: the daemon answers its status
// routes while a retained agent's restore is still in flight, and shuts down
// cleanly with work still queued. F02's symptom was the opposite — a restore
// that blocked kept the Studio from answering at all, so the operator could
// neither see the fleet nor settle it.
func TestStartupServesWhileARestoreIsBlocked(t *testing.T) {
	isolateWebbridgeEnv(t)
	root := t.TempDir()
	t.Setenv("MARSHAL_DATA_DIR", filepath.Join(root, "data"))
	socket := localSocketPath(t)
	state := filepath.Join(root, "state")
	workspace := filepath.Join(root, "fleet.json")

	// A fake marshal that starts and then never answers. Its handshake is what
	// keeps the first restore blocked; the marker file proves the restore
	// really did start, so the API is not being asked before recovery began.
	marker := filepath.Join(root, "restore-started")
	bin := filepath.Join(root, "blocking-marshal")
	script := "#!/bin/sh\n: > '" + marker + "'\nexec sleep 60\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Two retained ordinary records competing for one slot, plus a record the
	// operator paused. A git-sourced record with no workspace runs on a child of
	// its own, so recovery starts the fake marshal above.
	ws := bridge.NewWorkspace(workspace)
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, id := range []string{"a1", "a2"} {
		if err := ws.PutAgent(bridge.Agent{
			ID: id, Project: root, OwnerID: bridge.DefaultOwnerID, Origin: bridge.OriginUI,
			SourceKind: "git", CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ws.PutAgent(bridge.Agent{
		ID: "p1", Project: root, OwnerID: bridge.DefaultOwnerID, Origin: bridge.OriginUI,
		SourceKind: "git", CreatedAt: now, DesiredLifecycle: bridge.DesiredPaused,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{
			"--socket", socket,
			"--workspace", workspace,
			"--state-dir", state,
			"--marshal-bin", bin,
			"--max-concurrent", "1",
			"--egress", "off",
			"--preview-addr", "off",
		}, io.Discard, io.Discard)
	}()

	// The listener answers first, and the agent list answers with every record
	// while the restore is still blocked.
	client := socketClient(socket)
	waitForDaemon(t, client)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no restore ever started; the test is not exercising a blocked recovery")
		}
		time.Sleep(10 * time.Millisecond)
	}

	resp, err := client.Get("http://daemon/api/agents")
	if err != nil {
		t.Fatalf("the agent list did not answer while a restore was blocked: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/agents = %d while a restore was blocked: %s", resp.StatusCode, body)
	}
	for _, id := range []string{`"id":"a1"`, `"id":"a2"`, `"id":"p1"`} {
		if !strings.Contains(string(body), id) {
			t.Fatalf("status while blocked omits %s: %s", id, body)
		}
	}

	// A clean shutdown with work still queued: the blocked restore and the
	// record behind it must not hold the process open.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after its context was cancelled; want nil", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("run did not return after its context was cancelled with work queued")
	}
}

type streamTestBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *streamTestBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *streamTestBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func streamTestClient(path string) *http.Client {
	client := socketClient(path)
	client.Timeout = 0
	return client
}

func openFleetEventStream(t *testing.T, client *http.Client, url string) (*http.Response, *bufio.Reader) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err != nil {
			t.Fatalf("GET %s: %v", url, err)
		}
		if resp.StatusCode == http.StatusOK {
			return resp, bufio.NewReader(resp.Body)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("GET %s = %d: %s", url, resp.StatusCode, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for the event stream at %s", url)
	return nil, nil
}

type streamLineResult struct {
	line string
	err  error
}

func readFleetConnected(t *testing.T, reader *bufio.Reader) {
	t.Helper()
	lines := make(chan streamLineResult, 1)
	go func() {
		line, err := reader.ReadString('\n')
		lines <- streamLineResult{line: line, err: err}
	}()
	select {
	case got := <-lines:
		if got.err != nil {
			t.Fatalf("read connected comment: %v", got.err)
		}
		if got.line != ": connected\n" {
			t.Fatalf("first SSE line = %q, want %q", got.line, ": connected\n")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the fleet stream's first flush")
	}
}

type streamEndResult struct {
	name string
	err  error
}

func TestShutdownEndsOpenStudioEventStreams(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	socket := localSocketPath(t)
	web := filepath.Join(filepath.Dir(socket), "web.sock")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr streamTestBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{
			"--socket", socket,
			"--web-listen", "unix",
			"--public-url", "http://web",
			"--egress", "off",
			"--preview-addr", "off",
		}, io.Discard, &stderr)
	}()

	waitForDaemonAt(t, socketClient(socket), "daemon")
	waitForDaemonAt(t, socketClient(web), "web")

	controlResp, controlReader := openFleetEventStream(t, streamTestClient(socket), "http://daemon/api/events?stream=fleet")
	defer controlResp.Body.Close()
	webResp, webReader := openFleetEventStream(t, streamTestClient(web), "http://web/api/events?stream=fleet")
	defer webResp.Body.Close()
	readFleetConnected(t, controlReader)
	readFleetConnected(t, webReader)

	ended := make(chan streamEndResult, 3)
	go func() {
		_, err := io.Copy(io.Discard, controlReader)
		ended <- streamEndResult{name: "control SSE", err: err}
	}()
	go func() {
		_, err := io.Copy(io.Discard, webReader)
		ended <- streamEndResult{name: "web SSE", err: err}
	}()
	go func() {
		ended <- streamEndResult{name: "run", err: <-done}
	}()

	cancel()
	budget := time.NewTimer(4 * time.Second)
	defer budget.Stop()
	var controlDone, webDone, runDone bool
	for count := 0; count < 3; count++ {
		select {
		case result := <-ended:
			switch result.name {
			case "control SSE":
				controlDone = true
			case "web SSE":
				webDone = true
			case "run":
				runDone = true
			}
			if result.err != nil && result.err != io.EOF && result.err != io.ErrUnexpectedEOF {
				t.Fatalf("%s ended with %v", result.name, result.err)
			}
		case <-budget.C:
			t.Fatalf("shutdown did not end both streams within 4s: control=%v web=%v run=%v stderr=%q",
				controlDone, webDone, runDone, stderr.String())
		}
	}
	if strings.Contains(stderr.String(), "webbridge: HTTP shutdown") {
		t.Fatalf("graceful HTTP shutdown timed out: %s", stderr.String())
	}
}
