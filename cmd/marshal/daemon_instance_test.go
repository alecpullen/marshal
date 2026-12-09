package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/daemon"
	"marshal/internal/fleetprofile"
)

// fakeDaemonManagers replaces both service-manager seams for one platform, so
// a test drives the default instance and a named one through the same fake and
// neither reaches a real launchctl or systemctl.
func fakeDaemonManagers(t *testing.T, goos string, run daemon.Runner) {
	t.Helper()
	oldDefault, oldInstance := daemonManagerFor, daemonManagerForInstance
	t.Cleanup(func() {
		daemonManagerFor, daemonManagerForInstance = oldDefault, oldInstance
	})
	mk := func(home string, inst daemon.Instance) *daemon.Manager {
		m := &daemon.Manager{GOOS: goos, Home: home, UID: 501, Instance: inst, Run: run}
		if goos == "darwin" {
			m.UnitDir = filepath.Join(home, "Library", "LaunchAgents")
		} else {
			m.UnitDir = filepath.Join(home, ".config", "systemd", "user")
		}
		return m
	}
	daemonManagerFor = func(home string) (*daemon.Manager, error) {
		return mk(home, daemon.DefaultInstance), nil
	}
	daemonManagerForInstance = func(home string, inst daemon.Instance) (*daemon.Manager, error) {
		return mk(home, inst), nil
	}
}

// runDaemonIn runs one daemon command and answers its stdout, failing the test
// on an error it did not expect.
func runDaemonIn(t *testing.T, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := runDaemon(context.Background(), args, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("runDaemon %v: %v\nstdout: %s\nstderr: %s", args, err, out.String(), errOut.String())
	}
	return out.String()
}

// snapshotFiles reads every named file, recording "<missing>" for one that is
// not there, so a comparison can tell "unchanged" from "recreated empty".
func snapshotFiles(t *testing.T, paths ...string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				out[path] = "<missing>"
				continue
			}
			t.Fatalf("read %s: %v", path, err)
		}
		out[path] = string(data)
	}
	return out
}

func compareSnapshots(t *testing.T, before map[string]string) {
	t.Helper()
	for path, want := range before {
		data, err := os.ReadFile(path)
		got := "<missing>"
		if err == nil {
			got = string(data)
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read %s: %v", path, err)
		}
		if got != want {
			t.Errorf("%s changed while another instance was installed and removed\nbefore: %q\nafter:  %q", path, want, got)
		}
	}
}

// TestTwoInstancesShareOneHomeWithoutSharingState is the plan's two-instance
// journey: install a default and a named daemon under one fixture home, then
// uninstall the named one and compare the sibling's state, trust store,
// provider setup, socket and checkout.
func TestTwoInstancesShareOneHomeWithoutSharingState(t *testing.T) {
	home := daemonTestEnv(t)
	t.Setenv("PATH", "/usr/bin:/bin")

	var commands []string
	fakeDaemonManagers(t, "linux", func(_ context.Context, name string, args ...string) ([]byte, error) {
		commands = append(commands, name+" "+strings.Join(args, " "))
		return nil, nil
	})
	fakeDaemonSocket(t, fakeDaemonClient{err: errors.New("dial unix: no such file or directory")})

	webbridge := daemonTestWebbridge(t)
	defaultPaths := daemon.PathsFor(home)
	staging, err := daemon.ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	stagingPaths := daemon.PathsForInstance(home, staging)

	// The default instance's operator state, written before anything is
	// installed: a provider setup, a trust record, a socket, and a checkout
	// the daemon serves.
	daemonWriteUserConfig(t, home, "[providers.local]\nbase_url = \"http://127.0.0.1:1\"\n")
	if err := os.MkdirAll(config.DataDir(home), 0o700); err != nil {
		t.Fatalf("make data dir: %v", err)
	}
	trustFile := filepath.Join(config.DataDir(home), "trust.json")
	if err := os.WriteFile(trustFile, []byte(`{"projects":{"`+home+`":{"trusted":true}}}`), 0o600); err != nil {
		t.Fatalf("write trust store: %v", err)
	}
	defaultConfig := config.UserConfigPath(home)
	checkout := filepath.Join(home, "projects", "repo", "main.go")
	if err := os.MkdirAll(filepath.Dir(checkout), 0o755); err != nil {
		t.Fatalf("make checkout: %v", err)
	}
	if err := os.WriteFile(checkout, []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("write checkout: %v", err)
	}

	// Install the default instance.
	runDaemonIn(t, "install", "--webbridge", webbridge)
	defaultUnit := filepath.Join(home, ".config", "systemd", "user", daemon.Unit)
	if _, err := os.Stat(defaultUnit); err != nil {
		t.Fatalf("the default unit was not written: %v", err)
	}

	// A marker for the default daemon's stable identity: the named instance
	// must mint its own rather than inheriting this one.
	const idFile = "instance-id"
	const defaultID = "0123456789abcdef0123456789abcdef"
	if err := os.MkdirAll(defaultPaths.StateDir, 0o700); err != nil {
		t.Fatalf("make default state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(defaultPaths.StateDir, idFile), []byte(defaultID+"\n"), 0o600); err != nil {
		t.Fatalf("write default identity: %v", err)
	}
	// A placeholder for the default daemon's control socket, so its survival
	// is observable without starting a daemon.
	if err := os.MkdirAll(defaultPaths.Dir, 0o700); err != nil {
		t.Fatalf("make default daemon dir: %v", err)
	}
	if err := os.WriteFile(defaultPaths.Socket, []byte("default socket\n"), 0o600); err != nil {
		t.Fatalf("write default socket: %v", err)
	}

	// Everything the named instance must leave alone.
	before := snapshotFiles(t, defaultUnit, defaultConfig, trustFile, defaultPaths.SecretsKey, defaultPaths.Socket, checkout, filepath.Join(defaultPaths.StateDir, idFile))
	beforeDefaultUnit := before[defaultUnit]

	// Install the named instance, importing the default config explicitly.
	// Only the commands the named operations run matter below, so the
	// default install's are dropped first.
	commands = nil
	out := runDaemonIn(t, "install", "--instance", "staging", "--import-config", "--webbridge", webbridge)
	if !strings.Contains(out, "instance: staging") {
		t.Errorf("install output does not name the instance:\n%s", out)
	}

	stagingUnit := filepath.Join(home, ".config", "systemd", "user", "marshal-daemon-staging.service")
	unit, err := os.ReadFile(stagingUnit)
	if err != nil {
		t.Fatalf("the named unit was not written: %v", err)
	}
	for _, want := range []string{
		`"--socket" ` + systemdQuoted(stagingPaths.Socket),
		`"--projects-dir" ` + systemdQuoted(filepath.Join(home, "projects", "staging")),
		"Environment=" + systemdQuoted("MARSHAL_CONFIG_DIR="+staging.ConfigDir(home)),
		"Environment=" + systemdQuoted("MARSHAL_DATA_DIR="+staging.DataDir(home)),
		"Description=Marshal daemon (staging)",
	} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("the named unit does not carry %q:\n%s", want, unit)
		}
	}
	if strings.Contains(string(unit), defaultPaths.Socket) {
		t.Errorf("the named unit names the default socket %q:\n%s", defaultPaths.Socket, unit)
	}
	// The default unit is untouched by the named install.
	if got, _ := os.ReadFile(defaultUnit); string(got) != beforeDefaultUnit {
		t.Errorf("the named install rewrote the default unit:\nbefore:\n%s\nafter:\n%s", beforeDefaultUnit, got)
	}

	// The named instance's own state: a config imported by explicit request,
	// its own secrets key, a socket of its own, and no copied trust record or
	// instance identity.
	if got, err := os.ReadFile(staging.ConfigPath(home)); err != nil {
		t.Fatalf("the imported config is missing: %v", err)
	} else if got, want := string(got), before[defaultConfig]; got != want {
		t.Errorf("imported config = %q, want the default's %q", got, want)
	}
	if !strings.Contains(before[defaultConfig], "[providers.local]") {
		t.Fatalf("the fixture config has no provider setup: %q", before[defaultConfig])
	}
	stagingKey, err := os.ReadFile(stagingPaths.SecretsKey)
	if err != nil {
		t.Fatalf("the named secrets key is missing: %v", err)
	}
	if len(stagingKey) != secretsKeyBytes {
		t.Errorf("named secrets key holds %d bytes, want %d", len(stagingKey), secretsKeyBytes)
	}
	if string(stagingKey) == before[defaultPaths.SecretsKey] {
		t.Error("the named instance reuses the default secrets key")
	}
	if stagingPaths.Socket == defaultPaths.Socket {
		t.Errorf("the two instances share the socket %q", stagingPaths.Socket)
	}
	if _, err := os.Stat(filepath.Join(staging.DataDir(home), "trust.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a trust record was copied into the named instance (stat error %v)", err)
	}
	if _, err := os.Stat(filepath.Join(stagingPaths.StateDir, idFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an instance identity was copied into the named instance (stat error %v)", err)
	}
	if _, err := os.Stat(filepath.Join(defaultPaths.StateDir, idFile)); err != nil {
		t.Errorf("the default identity is gone: %v", err)
	}

	// The default's checkout is not the named instance's projects directory.
	if _, err := os.Stat(filepath.Join(home, "projects", "staging", "repo")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the named projects directory holds the default checkout (stat error %v)", err)
	}

	// Remove the named instance. Its unit goes, its data stays, and the
	// sibling is exactly as it was.
	runDaemonIn(t, "uninstall", "--instance", "staging")
	if _, err := os.Stat(stagingUnit); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("uninstall left the named unit behind (stat error %v)", err)
	}
	if _, err := os.Stat(stagingPaths.Dir); err != nil {
		t.Errorf("uninstall removed the named data directory: %v", err)
	}
	if _, err := os.Stat(defaultUnit); err != nil {
		t.Errorf("uninstall removed the default unit: %v", err)
	}
	compareSnapshots(t, before)

	// No command the named operations ran touched the default unit.
	for _, command := range commands {
		if strings.Contains(command, " "+daemon.Unit) {
			t.Errorf("a named-instance operation touched the default unit: %q", command)
		}
	}
}

// systemdQuoted is how internal/daemon renders one argument in ExecStart, for
// assertions on the unit text.
func systemdQuoted(value string) string {
	return `"` + strings.ReplaceAll(value, "%", "%%") + `"`
}

// TestConfigIsCopiedOnlyByExplicitImport: a named instance starts with no
// config unless the operator asks for the default's, and an import never
// overwrites.
func TestConfigIsCopiedOnlyByExplicitImport(t *testing.T) {
	home := daemonTestEnv(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	fakeDaemonManagers(t, "linux", func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
	fakeDaemonSocket(t, fakeDaemonClient{err: errors.New("dial unix: no such file or directory")})
	webbridge := daemonTestWebbridge(t)

	// The default instance's config, at the path a default install writes.
	defaultConfig := daemon.DefaultInstance.ConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(defaultConfig), 0o700); err != nil {
		t.Fatalf("make config dir: %v", err)
	}
	if err := os.WriteFile(defaultConfig, []byte("[providers.local]\nbase_url = \"http://127.0.0.1:1\"\n"), 0o600); err != nil {
		t.Fatalf("write default config: %v", err)
	}

	staging, err := daemon.ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	stagingConfig := staging.ConfigPath(home)

	// No import: the named instance has its own (absent) config and the
	// default's provider setup does not reach it.
	runDaemonIn(t, "install", "--instance", "staging", "--webbridge", webbridge)
	if _, err := os.Stat(stagingConfig); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("install copied the default config without --import-config (stat error %v)", err)
	}

	// An explicit import copies it.
	runDaemonIn(t, "install", "--instance", "staging", "--import-config", "--webbridge", webbridge)
	got, err := os.ReadFile(stagingConfig)
	if err != nil {
		t.Fatalf("the imported config is missing: %v", err)
	}
	if !strings.Contains(string(got), "[providers.local]") {
		t.Errorf("imported config = %q, want the provider setup", got)
	}

	// A second import refuses rather than overwriting.
	var out, errOut bytes.Buffer
	err = runDaemon(context.Background(), []string{"install", "--instance", "staging", "--import-config", "--webbridge", webbridge}, strings.NewReader(""), &out, &errOut)
	if err == nil {
		t.Fatal("a second --import-config overwrote the instance's config")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error = %q, want it to say the config already exists", err)
	}

	// Importing into the default instance is meaningless: it is the source.
	err = runDaemon(context.Background(), []string{"install", "--import-config", "--webbridge", webbridge}, strings.NewReader(""), &out, &errOut)
	if err == nil {
		t.Fatal("--import-config was accepted for the default instance")
	}
}

// TestInstallingANamedInstanceRefusesACollision: a port the default instance
// already publishes is refused before the named unit is written.
func TestInstallingANamedInstanceRefusesACollision(t *testing.T) {
	home := daemonTestEnv(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	fakeDaemonManagers(t, "linux", func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
	fakeDaemonSocket(t, fakeDaemonClient{err: errors.New("dial unix: no such file or directory")})
	webbridge := daemonTestWebbridge(t)

	// The default instance listens on 7700.
	daemonWriteUserConfig(t, home, "daemon.web_listen = \"127.0.0.1:7700\"\n")
	runDaemonIn(t, "install", "--webbridge", webbridge)

	// Importing that config gives the named instance the same port, which the
	// plan requires be detected before the unit is written.
	var out, errOut bytes.Buffer
	err := runDaemon(context.Background(), []string{"install", "--instance", "staging", "--import-config", "--webbridge", webbridge}, strings.NewReader(""), &out, &errOut)
	if err == nil {
		t.Fatal("install accepted a second daemon on the same port")
	}
	if !strings.Contains(err.Error(), "already publishes port 7700") {
		t.Errorf("error = %q, want it to name the shared port", err)
	}
	stagingUnit := filepath.Join(home, ".config", "systemd", "user", "marshal-daemon-staging.service")
	if _, statErr := os.Stat(stagingUnit); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the refused install wrote a unit anyway (stat error %v)", statErr)
	}
}

// TestTheSelectorIsReadBeforeEverySubcommand: --instance is one flag, taken by
// every daemon command, and a refused selector names the command it was given
// to.
func TestTheSelectorIsReadBeforeEverySubcommand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		args    []string
		want    daemon.Instance
		rest    []string
		wantErr string
	}{
		{name: "default", command: "daemon", args: []string{"status"}, want: daemon.DefaultInstance, rest: []string{"status"}},
		{name: "separate", command: "daemon", args: []string{"status", "--instance", "staging"}, want: daemon.Instance("staging"), rest: []string{"status"}},
		{name: "equals", command: "daemon", args: []string{"--instance=staging", "status"}, want: daemon.Instance("staging"), rest: []string{"status"}},
		{name: "missing value", command: "daemon", args: []string{"status", "--instance"}, wantErr: "requires a name"},
		{name: "empty equals", command: "daemon", args: []string{"status", "--instance="}, wantErr: "requires a name"},
		{name: "twice", command: "daemon", args: []string{"status", "--instance", "a", "--instance", "b"}, wantErr: "more than once"},
		{name: "reserved", command: "daemon", args: []string{"status", "--instance", "default"}, wantErr: "reserved"},
		{name: "invalid", command: "attach", args: []string{"--instance", "a/b"}, wantErr: "marshal attach"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, rest, err := instanceSelector(tc.command, tc.args)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("instanceSelector accepted %v", tc.args)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error = %q, want it to mention %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("instanceSelector(%v): %v", tc.args, err)
			}
			if got != tc.want {
				t.Errorf("instance = %q, want %q", got, tc.want)
			}
			if strings.Join(rest, " ") != strings.Join(tc.rest, " ") {
				t.Errorf("rest = %v, want %v", rest, tc.rest)
			}
		})
	}
}

// TestStatusNamesTheInstance: the JSON document says which daemon it is about
// for a named instance, and is byte-for-byte the document it was for the
// default.
func TestStatusNamesTheInstance(t *testing.T) {
	daemonTestEnv(t)
	fakeDaemonManagers(t, "linux", func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{Version: "test"}})

	var out, errOut bytes.Buffer
	if err := runDaemon(context.Background(), []string{"status", "--json", "--instance", "staging"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("status --json: %v\nstderr: %s", err, errOut.String())
	}
	if !strings.Contains(out.String(), `"instance":"staging"`) {
		t.Errorf("status document does not name the instance:\n%s", out.String())
	}

	out.Reset()
	errOut.Reset()
	if err := runDaemon(context.Background(), []string{"status", "--json"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("status --json: %v\nstderr: %s", err, errOut.String())
	}
	if strings.Contains(out.String(), `"instance"`) {
		t.Errorf("the default instance's document carries an instance field:\n%s", out.String())
	}
}

// TestAttachRefusesALocalInstanceWithARemoteHost keeps the two selectors from
// being confused: --instance names this machine's daemon, --host a remote one.
func TestAttachRefusesALocalInstanceWithARemoteHost(t *testing.T) {
	daemonTestEnv(t)
	err := runAttach(context.Background(), []string{"--instance", "staging", "--host", "box"}, &bytes.Buffer{}, &bytes.Buffer{}, false)
	if err == nil {
		t.Fatal("attach accepted --instance with --host")
	}
	if !strings.Contains(err.Error(), "--instance selects this machine's daemon") {
		t.Errorf("error = %q, want it to explain the two selectors", err)
	}
}

// TestFleetAddWritesTheRemoteInstance: `fleet add --instance NAME` names the
// daemon on the far machine, and a second alias for one destination without
// one is refused.
func TestFleetAddWritesTheRemoteInstance(t *testing.T) {
	home := daemonTestEnv(t)
	oldWait := fleetHostWait
	fleetHostWait = 0
	t.Cleanup(func() { fleetHostWait = oldWait })
	fakeDaemonSocket(t, fakeDaemonClient{err: errors.New("dial unix: no such file or directory")})

	var out, errOut bytes.Buffer
	if err := runFleet(context.Background(), []string{"add", "box", "you@box", "--instance", "staging"}, strings.NewReader(""), &out, &errOut, false); err != nil {
		t.Fatalf("fleet add: %v\nstderr: %s", err, errOut.String())
	}
	file, err := fleetprofile.Load(fleetprofile.Path(home))
	if err != nil {
		t.Fatalf("load fleet.toml: %v", err)
	}
	if got := file.Hosts["box"].Instance; got != "staging" {
		t.Errorf("box.Instance = %q, want staging", got)
	}

	// A second alias for the same destination may name a different daemon:
	// box reaches staging, and box2 reaches that machine's default.
	if err := runFleet(context.Background(), []string{"add", "box2", "you@box"}, strings.NewReader(""), &out, &errOut, false); err != nil {
		t.Fatalf("fleet add(default on the same destination): %v\nstderr: %s", err, errOut.String())
	}
	// A third alias naming the same daemon as one already there is refused.
	err = runFleet(context.Background(), []string{"add", "box3", "you@box"}, strings.NewReader(""), &out, &errOut, false)
	if err == nil {
		t.Fatal("fleet add accepted two aliases for one daemon")
	}
	if !strings.Contains(err.Error(), "--instance") {
		t.Errorf("error = %q, want it to name the flag", err)
	}
}
