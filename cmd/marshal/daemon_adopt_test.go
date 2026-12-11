package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/daemon"
	"marshal/web/bridge/drainstate"
)

// TestDaemonInstallAdoptsGenerationCarryingArgumentsAndStudio drives the
// operator's own commands on a Linux unit written by an earlier release: the
// flag only that unit carries survives adoption, the Studio beside the
// installed webbridge is named to the managed one, and a later plain install
// keeps both.
func TestDaemonInstallAdoptsGenerationCarryingArgumentsAndStudio(t *testing.T) {
	home := daemonTestEnv(t)
	paths := daemon.PathsFor(home)
	if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.StateDir, "instance-id"), []byte(strings.Repeat("ab", 16)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The candidate pair, staged from a scratch directory that holds no Studio.
	src := t.TempDir()
	for name, body := range map[string]string{
		"marshal":   "#!/bin/sh\necho marshal dev-adopt\n",
		"webbridge": "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo webbridge dev-adopt; exit 0; fi\n",
	} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := drainstate.StagePair(paths.StateDir, src); err != nil {
		t.Fatalf("stage the candidate: %v", err)
	}

	// The installed checkout: webbridge with its Studio beside it.
	prefix, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	studio := filepath.Join(prefix, "share", "marshal", "studio")
	if err := os.MkdirAll(studio, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(studio, "index.html"), []byte("studio\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	webbridge := filepath.Join(prefix, "webbridge")
	if err := os.WriteFile(webbridge, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	fakeDaemonManagerOS(t, "linux", func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return nil, nil
	})
	fakeDaemonSocket(t, fakeDaemonClient{err: errors.New("dial unix: no such file or directory")})

	unitPath := filepath.Join(home, ".config", "systemd", "user", daemon.Unit)
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := []string{
		webbridge,
		"--socket", paths.Socket, "--state-dir", paths.StateDir, "--workspace", paths.Registry,
		"--marshal-bin", filepath.Join(prefix, "marshal"),
		"--idle-session-timeout", "30m0s",
		"--max-concurrent", "8",
		"--egress", "off",
		"--secrets", "local", "--secrets-key-file", paths.SecretsKey,
		"--oauth-refresh", "--tunnels",
	}
	quoted := make([]string, len(legacy))
	for i, arg := range legacy {
		quoted[i] = `"` + arg + `"`
	}
	if err := os.WriteFile(unitPath, []byte("[Service]\nExecStart="+strings.Join(quoted, " ")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	execStart := func() string {
		t.Helper()
		data, err := os.ReadFile(unitPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "ExecStart=") {
				return line
			}
		}
		t.Fatalf("no ExecStart in %s", data)
		return ""
	}
	check := func(t *testing.T, line string) {
		t.Helper()
		if !strings.Contains(line, `"--max-concurrent" "8"`) {
			t.Errorf("the unit dropped --max-concurrent: %s", line)
		}
		if want := `"--studio-dir" "` + studio + `"`; strings.Count(line, want) != 1 || strings.Count(line, "--studio-dir") != 1 {
			t.Errorf("the unit does not name the Studio %q exactly once: %s", studio, line)
		}
	}

	var out, errOut bytes.Buffer
	if err := runDaemon(context.Background(), []string{"install", "--adopt-generation", "--no-linger"},
		strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("install --adopt-generation: %v\nstderr: %s", err, errOut.String())
	}
	if !strings.Contains(out.String(), "studio: "+studio+"\n") {
		t.Errorf("adoption did not report the Studio %q:\n%s", studio, out.String())
	}
	line := execStart()
	if !strings.Contains(line, daemon.LauncherPath(paths.Dir)) || !strings.Contains(line, `"launch-generation"`) {
		t.Errorf("the adopted unit does not start the launcher: %s", line)
	}
	check(t, line)

	// A later plain install is a re-render of a managed unit: the operator's
	// flag and the Studio are read back from it first.
	out.Reset()
	if err := runDaemon(context.Background(), []string{"install", "--webbridge", webbridge, "--no-linger"},
		strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("reinstall: %v\nstderr: %s", err, errOut.String())
	}
	line = execStart()
	if !strings.Contains(line, `"launch-generation"`) {
		t.Errorf("the reinstalled unit is no longer managed: %s", line)
	}
	check(t, line)
}
