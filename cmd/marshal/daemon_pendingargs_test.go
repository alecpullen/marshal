package main

// `marshal daemon status` says what the next restart applies (fast-restart R9,
// decision 4): the installed unit's service arguments against the ones the
// running daemon reports it was started with. A flag changed in the unit is
// visible before the restart that applies it; a unit that matches the process
// says nothing.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/daemon"
)

// installLinuxUnit writes a managed systemd unit for home's default instance
// and answers the unit file's path. The manager the status command is given in
// these tests is a Linux one rooted at the same home, so the two name the same
// file.
func installLinuxUnit(t *testing.T, home string, carried ...string) string {
	t.Helper()
	m := &daemon.Manager{GOOS: "linux", Home: home, UID: 501, UnitDir: filepath.Join(home, ".config", "systemd", "user")}
	if err := os.MkdirAll(m.UnitDir, 0o755); err != nil {
		t.Fatalf("make the unit directory: %v", err)
	}
	spec := daemon.UnitSpec{
		Webbridge:          "/opt/install/webbridge",
		Marshal:            "/opt/install/marshal",
		Paths:              daemon.PathsFor(home),
		IdleSessionTimeout: 30 * time.Minute,
		Carried:            carried,
	}.WithLauncher()
	if err := os.WriteFile(m.UnitPath(), daemon.SystemdUnit(spec), 0o644); err != nil {
		t.Fatalf("write the unit: %v", err)
	}
	return m.UnitPath()
}

// runningArgs is the installed unit's service arguments with --max-concurrent
// set to concurrent, plus the two flags the restart machinery writes itself: a
// verified pair's host marshal, and the Studio the daemon resolved. Neither is
// a difference status reports.
func runningArgs(t *testing.T, home, concurrent string) []string {
	t.Helper()
	installed, err := daemon.InstalledServiceArgs("linux", home, daemon.PathsFor(home).Dir)
	if err != nil {
		t.Fatalf("read the installed unit: %v", err)
	}
	running := append([]string(nil), installed[1:]...)
	for i := 0; i+1 < len(running); i++ {
		if running[i] == "--max-concurrent" {
			running[i+1] = concurrent
		}
	}
	return append(running, "--studio-dir", "/srv/marshal/studio")
}

// TestStatusNamesArgumentsTheNextRestartApplies: raising --max-concurrent in the
// unit is visible in status before anything restarts, in the text and in the
// JSON document.
func TestStatusNamesArgumentsTheNextRestartApplies(t *testing.T) {
	home := daemonTestEnv(t)
	fakeDaemonManagerOS(t, "linux", func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte("LoadState=loaded\nActiveState=active\nMainPID=4242\n"), nil
	})
	installLinuxUnit(t, home, "--max-concurrent", "16")
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{
		Version:     "1.4.0",
		Profile:     "local",
		PID:         4242,
		ServiceArgs: runningArgs(t, home, "8"),
	}})

	var stdout, stderr bytes.Buffer
	if err := runDaemon(context.Background(), []string{"status"},
		strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("status: %v\nstderr: %s", err, stderr.String())
	}
	const want = "the next restart applies: --max-concurrent 16"
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("status does not say %q:\n%s", want, stdout.String())
	}
	// The flags the restart writes itself are not reported as pending.
	for _, owned := range []string{"--marshal-bin", "--studio-dir"} {
		if strings.Contains(stdout.String(), "the next restart applies") &&
			strings.Contains(stdout.String(), "the next restart applies: "+owned) {
			t.Errorf("status reports the restart-owned %s as pending:\n%s", owned, stdout.String())
		}
	}

	// --json carries the same, as pendingArgs.
	stdout.Reset()
	if err := runDaemon(context.Background(), []string{"status", "--json"},
		strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("status --json: %v\nstderr: %s", err, stderr.String())
	}
	var status daemon.Status
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("decode the status document: %v\n%s", err, stdout.String())
	}
	if len(status.PendingArgs) != 1 {
		t.Fatalf("pendingArgs = %+v, want just --max-concurrent", status.PendingArgs)
	}
	if got := status.PendingArgs[0]; got.Flag != "--max-concurrent" || got.Running != "8" || got.Installed != "16" {
		t.Errorf("pendingArgs[0] = %+v, want the unit's 16 against the running 8", got)
	}
}

// TestStatusIsQuietWhenTheUnitMatches: a unit that asks for what is running
// prints no pending line, and its document carries no pendingArgs — including
// when the running daemon's own --marshal-bin and --studio-dir differ, which
// they always do on a managed daemon.
func TestStatusIsQuietWhenTheUnitMatches(t *testing.T) {
	home := daemonTestEnv(t)
	fakeDaemonManagerOS(t, "linux", func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte("LoadState=loaded\nActiveState=active\nMainPID=4242\n"), nil
	})
	installLinuxUnit(t, home, "--max-concurrent", "16")
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{
		Version:     "1.4.0",
		Profile:     "local",
		PID:         4242,
		ServiceArgs: runningArgs(t, home, "16"),
	}})

	var stdout, stderr bytes.Buffer
	if err := runDaemon(context.Background(), []string{"status"},
		strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("status: %v\nstderr: %s", err, stderr.String())
	}
	if strings.Contains(stdout.String(), "the next restart applies") {
		t.Errorf("status reports a pending change against a matching unit:\n%s", stdout.String())
	}

	stdout.Reset()
	if err := runDaemon(context.Background(), []string{"status", "--json"},
		strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("status --json: %v\nstderr: %s", err, stderr.String())
	}
	var status daemon.Status
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("decode the status document: %v\n%s", err, stdout.String())
	}
	if len(status.PendingArgs) != 0 {
		t.Errorf("pendingArgs = %+v, want none against a matching unit", status.PendingArgs)
	}
}

// TestStatusIsQuietForADaemonThatReportsNoServiceArgs: a daemon older than
// DaemonInfo.ServiceArgs decodes the field as absent, and status then says
// nothing at all. Comparing a unit against that silence would name every flag
// the unit carries a value for, with an empty running side — the "something
// wrong" the silent case exists to avoid.
func TestStatusIsQuietForADaemonThatReportsNoServiceArgs(t *testing.T) {
	home := daemonTestEnv(t)
	fakeDaemonManagerOS(t, "linux", func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte("LoadState=loaded\nActiveState=active\nMainPID=4242\n"), nil
	})
	installLinuxUnit(t, home, "--max-concurrent", "16")
	// No ServiceArgs: exactly what an older daemon's answer decodes to.
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{
		Version: "1.4.0",
		Profile: "local",
		PID:     4242,
	}})

	var stdout, stderr bytes.Buffer
	if err := runDaemon(context.Background(), []string{"status"},
		strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("status: %v\nstderr: %s", err, stderr.String())
	}
	if strings.Contains(stdout.String(), "the next restart applies") {
		t.Errorf("status says what a restart applies against a daemon that reports no arguments:\n%s", stdout.String())
	}

	stdout.Reset()
	if err := runDaemon(context.Background(), []string{"status", "--json"},
		strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("status --json: %v\nstderr: %s", err, stderr.String())
	}
	var status daemon.Status
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("decode the status document: %v\n%s", err, stdout.String())
	}
	if len(status.PendingArgs) != 0 {
		t.Errorf("pendingArgs = %+v, want none against a daemon that reports no serviceArgs", status.PendingArgs)
	}
}

// TestPendingArgsLineNamesBareAndDroppedFlags: a bare flag the unit adds and
// one it drops have the same two empty sides, and the line must still tell the
// operator which one the next restart does.
func TestPendingArgsLineNamesBareAndDroppedFlags(t *testing.T) {
	cases := []struct {
		name    string
		pending []daemon.PendingArg
		want    string
	}{
		{
			name:    "a value the unit changes",
			pending: []daemon.PendingArg{{Flag: "--max-concurrent", Running: "8", Installed: "16"}},
			want:    "the next restart applies: --max-concurrent 16",
		},
		{
			name:    "a bare flag the unit adds",
			pending: []daemon.PendingArg{{Flag: "--tunnels"}},
			want:    "the next restart applies: --tunnels",
		},
		{
			name:    "a flag the unit drops",
			pending: []daemon.PendingArg{{Flag: "--tunnels", Running: "true", Dropped: true}},
			want:    "the next restart applies: --tunnels (dropped)",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := daemonPendingArgsLine(c.pending); got != c.want {
				t.Errorf("line = %q, want %q", got, c.want)
			}
		})
	}
}
