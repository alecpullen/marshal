package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// studioSeeds is what the live suite may expect to find: the ids the fixture
// created, written to a JSON file the Dart side reads.
//
// A live test asserts against these rather than against a value it made up, so
// a read that decodes but answers a different project than the one seeded —
// the PR 216 fault, grants listed for projects the bridge no longer held —
// fails instead of passing.
type studioSeeds struct {
	Project string `json:"project"`
	Repo    string `json:"repo"`
	// Credential is the PAT credential the fixture registered, on the RFC 2606
	// reserved example.invalid host.
	Credential string `json:"credential"`
	// Agent, Session and FactoryItem name what the fleet, factory and
	// inspector tasks seed. They are empty where the fixture has none.
	Agent       string `json:"agent"`
	Session     string `json:"session"`
	FactoryItem string `json:"factoryItem"`
	// Extra holds per-area ids, named by the area's own task.
	Extra map[string]string `json:"extra"`
}

// studioSeedsName is the file beside the socket the seeds are written to.
const studioSeedsName = "seeds.json"

// serveStudioFixture builds a seeded server and serves it on a unix socket
// under a short temporary directory, answering the socket path and the seeds.
// It stops the server and removes the directory when the test ends.
//
// The socket lives in os.MkdirTemp("", …) rather than t.TempDir() because a
// unix socket path is capped at 103 bytes on macOS and t.TempDir()'s name is
// long enough to overflow it. Everything behind the bridge is the same
// in-process fake the offline tests use: only the agent is scripted, and the
// client under test is the app's own BridgeClient over its own unix transport.
func serveStudioFixture(t *testing.T) (socket string, seeds studioSeeds) {
	t.Helper()
	f := studioFactoryFixture(t)
	seeds = studioSeeds{
		Project:    f.root,
		Repo:       "alpha",
		Credential: "test-pat",
		Extra:      map[string]string{},
	}

	// The daemon's project list offers only git checkouts (isGitProjectRoot),
	// so the seeded project is one: a project the bridge holds but never
	// lists is exactly what a naive seed gets wrong.
	initStudioCheckout(t, f.root)

	dir, err := os.MkdirTemp("", "msl")
	if err != nil {
		t.Fatalf("make the live fixture's directory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	socket = filepath.Join(dir, "studio.sock")
	// A bridge NewServer did not build answers 404 for GET /api/daemon
	// ("not a daemon"). What this test needs is a server that says what it is,
	// so the daemon route is answered the way webbridge answers it.
	f.srv.SetDaemonInfo(DaemonInfo{
		Version:   "0.0.0-live",
		Profile:   "local",
		PID:       os.Getpid(),
		StartedAt: time.Now().UnixMilli(),
		Socket:    socket,
	})

	writeStudioSeeds(t, filepath.Join(dir, studioSeedsName), seeds)

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen on %s: %v", socket, err)
	}
	server := &http.Server{Handler: f.srv}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Close() })
	return socket, seeds
}

// initStudioCheckout makes root the top of a git checkout, which is the only
// shape the daemon offers as a project.
func initStudioCheckout(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("the live fixture seeds a git checkout; install git and put it on PATH: %v", err)
	}
	cmd := exec.Command("git", "-C", root, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", root, err, out)
	}
}

// writeStudioSeeds writes the seeds where the Dart side reads them.
func writeStudioSeeds(t *testing.T, path string, seeds studioSeeds) {
	t.Helper()
	raw, err := json.Marshal(seeds)
	if err != nil {
		t.Fatalf("encode the live fixture's seeds: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write the live fixture's seeds: %v", err)
	}
}

// TestStudioAgainstTheBridge runs the Studio's live client suite against a
// seeded bridge this test owns.
//
// It is opt-in locally (MARSHAL_STUDIO_LIVE=1) and required in CI, where the
// app job sets it. Without the variable it skips rather than failing, so a
// plain `go test ./...` on a machine with no Flutter stays green.
func TestStudioAgainstTheBridge(t *testing.T) {
	if os.Getenv("MARSHAL_STUDIO_LIVE") != "1" {
		t.Skip("set MARSHAL_STUDIO_LIVE=1 to run the Studio's client against a real bridge")
	}
	flutter, err := exec.LookPath("flutter")
	if err != nil {
		t.Fatalf("the live Studio suite runs `flutter test`; install Flutter and put it on PATH: %v", err)
	}

	socket, _ := serveStudioFixture(t)
	seedsPath := filepath.Join(filepath.Dir(socket), studioSeedsName)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, flutter, "test", "test/live",
		"--dart-define=MARSHAL_LIVE_SOCKET="+socket,
		"--dart-define=MARSHAL_LIVE_SEEDS="+seedsPath,
	)
	cmd.Dir = filepath.Join("..", "..", "app")
	out := &studioOutput{t: t}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("the Studio's live suite failed (%s):\n%s", exit.String(), out.String())
		}
		t.Fatalf("run the Studio's live suite: %v\n%s", err, out.String())
	}
}

// studioOutput streams the Dart suite's output into the Go test's log, so a
// failing live test reads like any other failing test rather than as one
// opaque exit code.
type studioOutput struct {
	t      *testing.T
	mu     sync.Mutex
	closed bool
	buf    strings.Builder
}

func (o *studioOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return len(p), nil
	}
	o.buf.Write(p)
	return len(p), nil
}

// String returns everything the suite printed.
func (o *studioOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	return o.buf.String()
}
