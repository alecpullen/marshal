package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"marshal/internal/acp"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/buildinfo"
	"marshal/internal/daemon"
	"marshal/internal/launch"
	"marshal/internal/llm/provider"
	"marshal/internal/trust"
	"marshal/web/bridge/contract"
)

// TestRecordPermanentTrustAnchorsAtRepoRoot pins the --trust fix: the
// record must be keyed on the canonical repository root, not the launch
// subdirectory, so the next root-anchored launch finds it. The stored
// config hash must be taken at the root too — a subdirectory hash is
// always empty (no .marshal/config.toml there), which would force a
// re-prompt on the next launch even with the right key.
func TestRecordPermanentTrustAnchorsAtRepoRoot(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "internal", "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// A .git entry makes root a repository for repo.Root.
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A project config at the root gives the record a real hash.
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte("[agent]\nplan_first = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	t.Setenv("MARSHAL_DATA_DIR", dataDir)

	if err := recordPermanentTrustIn(sub); err != nil {
		t.Fatalf("recordPermanentTrustIn: %v", err)
	}

	records, err := trust.NewStore(dataDir).Load()
	if err != nil {
		t.Fatalf("load trust store: %v", err)
	}
	wantKey := trust.Canonicalize(root)
	rec, ok := records[wantKey]
	if !ok {
		keys := make([]string, 0, len(records))
		for k := range records {
			keys = append(keys, k)
		}
		t.Fatalf("no trust record for repo root %q; records: %v", wantKey, keys)
	}
	if !rec.Trusted {
		t.Error("record is not trusted")
	}
	wantHash, err := trust.ConfigHashFor(root)
	if err != nil {
		t.Fatalf("ConfigHashFor(root): %v", err)
	}
	if rec.ConfigHash != wantHash {
		t.Errorf("config hash = %q, want the root config hash %q", rec.ConfigHash, wantHash)
	}
}

// TestRecordPermanentTrustNonGitDirUsesLaunchDir pins the non-git
// fallback: outside a repository the record keys on the launch directory,
// exactly as before.
func TestRecordPermanentTrustNonGitDirUsesLaunchDir(t *testing.T) {
	dir := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("MARSHAL_DATA_DIR", dataDir)

	if err := recordPermanentTrustIn(dir); err != nil {
		t.Fatalf("recordPermanentTrustIn: %v", err)
	}

	records, err := trust.NewStore(dataDir).Load()
	if err != nil {
		t.Fatalf("load trust store: %v", err)
	}
	if _, ok := records[trust.Canonicalize(dir)]; !ok {
		t.Fatalf("no trust record for the launch directory %q", trust.Canonicalize(dir))
	}
}

func TestRunDispatchesACPSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	called := false
	oldACP := acpRunner
	defer func() { acpRunner = oldACP }()
	acpRunner = func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, opts acp.RunOptions) error {
		called = true
		return nil
	}
	if err := run(context.Background(), []string{"acp"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !called {
		t.Fatal("acpRunner was not called")
	}
}

func TestACPListenFlagRoutesToListener(t *testing.T) {
	var gotNetwork, gotAddr string
	orig := acpListener
	acpListener = func(ctx context.Context, network, addr string, opts acp.ListenOptions, stderr io.Writer) error {
		gotNetwork, gotAddr = network, addr
		return nil
	}
	t.Cleanup(func() { acpListener = orig })

	args := []string{"acp", "--listen", "unix:///run/marshal/agent.sock"}
	if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatalf("run: %v", err)
	}
	if gotNetwork != "unix" || gotAddr != "/run/marshal/agent.sock" {
		t.Fatalf("got (%q, %q), want (unix, /run/marshal/agent.sock)", gotNetwork, gotAddr)
	}
}

// TestACPViewersFlagRoutesToTheViewersRunner pins P4 plan 3's dispatch: both
// --viewers forms reach the viewers runner with the socket path, and every
// other form is refused before it runs.
func TestACPViewersFlagRoutesToTheViewersRunner(t *testing.T) {
	var gotPath string
	orig := acpViewersRunner
	acpViewersRunner = func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, path string, opts acp.RunOptions) error {
		gotPath = path
		return nil
	}
	t.Cleanup(func() { acpViewersRunner = orig })

	for _, args := range [][]string{
		{"acp", "--viewers", "unix:///x/v.sock"},
		{"acp", "--viewers=unix:///x/v.sock"},
	} {
		gotPath = ""
		if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
			t.Fatalf("%v: run: %v", args, err)
		}
		if gotPath != "/x/v.sock" {
			t.Fatalf("%v: path = %q, want /x/v.sock", args, gotPath)
		}
	}

	refused := [][]string{
		{"acp", "--viewers", "tcp://127.0.0.1:1"},
		{"acp", "--viewers"},
		{"acp", "--viewers", "unix:///x/v.sock", "--viewers=unix:///y/w.sock"},
	}
	for _, args := range refused {
		gotPath = ""
		if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err == nil {
			t.Errorf("%v: run succeeded, want a refusal", args)
		}
		if gotPath != "" {
			t.Errorf("%v: the viewers runner ran with %q, want a refusal first", args, gotPath)
		}
	}
}

// acpRouted records which runner the acp branch chose, and with what, so a
// test can assert the dispatch without binding a socket or serving anything.
type acpRouted struct {
	stdio        int    // acpRunner (stdio) calls
	listen       int    // acpListener calls
	network      string // the listener's network
	addr         string // the listener's address
	viewers      int    // acpListenerWithViewers calls
	viewerAt     string // the viewer socket either listener was given
	standalone   int    // acpViewersRunner calls
	standaloneAt string // the socket --viewers alone was given
	opts         acp.ListenOptions
	runOpts      acp.RunOptions
}

// recordACPRouting replaces every runner the acp branch can reach with a
// recorder, in the pattern of TestACPListenFlagRoutesToListener.
func recordACPRouting(t *testing.T) *acpRouted {
	t.Helper()
	r := &acpRouted{}
	origRunner, origListener, origListenerWithViewers, origViewers := acpRunner, acpListener, acpListenerWithViewers, acpViewersRunner
	acpRunner = func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, opts acp.RunOptions) error {
		r.stdio++
		r.runOpts = opts
		return nil
	}
	acpListener = func(ctx context.Context, network, addr string, opts acp.ListenOptions, stderr io.Writer) error {
		r.listen++
		r.network, r.addr = network, addr
		r.opts = opts
		return nil
	}
	acpListenerWithViewers = func(ctx context.Context, network, addr, viewers string, opts acp.ListenOptions, stderr io.Writer) error {
		r.viewers++
		r.network, r.addr, r.viewerAt = network, addr, viewers
		r.opts = opts
		return nil
	}
	acpViewersRunner = func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, path string, opts acp.RunOptions) error {
		r.standalone++
		r.standaloneAt = path
		r.runOpts = opts
		return nil
	}
	t.Cleanup(func() {
		acpRunner, acpListener, acpListenerWithViewers, acpViewersRunner = origRunner, origListener, origListenerWithViewers, origViewers
	})
	return r
}

// TestACPListenWithViewersRoutesToTheRestrictedListener pins F6's spelled-out
// form: --listen with a viewer socket runs the restricted listener, whose
// host socket and viewer socket both arrive intact in either flag spelling.
func TestACPListenWithViewersRoutesToTheRestrictedListener(t *testing.T) {
	for _, args := range [][]string{
		{"acp", "--listen", "unix:///y/a.sock", "--viewers", "unix:///x/v.sock"},
		{"acp", "--listen", "unix:///y/a.sock", "--viewers=unix:///x/v.sock"},
		{"acp", "--listen=unix:///y/a.sock", "--viewers", "unix:///x/v.sock"},
		{"acp", "--listen=unix:///y/a.sock", "--viewers=unix:///x/v.sock"},
	} {
		r := recordACPRouting(t)
		if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
			t.Fatalf("%v: run: %v", args, err)
		}
		if r.viewers != 1 {
			t.Fatalf("%v: restricted listener calls = %d, want 1", args, r.viewers)
		}
		if r.network != "unix" || r.addr != "/y/a.sock" {
			t.Errorf("%v: host socket = (%q, %q), want (unix, /y/a.sock)", args, r.network, r.addr)
		}
		if r.viewerAt != "/x/v.sock" {
			t.Errorf("%v: viewer socket = %q, want /x/v.sock", args, r.viewerAt)
		}
		if r.listen != 0 || r.standalone != 0 || r.stdio != 0 {
			t.Errorf("%v: other runners ran (listen %d, viewers %d, stdio %d)", args, r.listen, r.standalone, r.stdio)
		}
	}
}

// TestACPListenReadsTheViewersVariable pins decision 3: the bridge names the
// container's viewer socket in the environment, which --listen reads when no
// --viewers flag is given.
func TestACPListenReadsTheViewersVariable(t *testing.T) {
	t.Setenv(acp.ViewersEnv, "unix:///x/v.sock")
	r := recordACPRouting(t)

	if err := run(context.Background(), []string{"acp", "--listen", "unix:///y/a.sock"}, strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatalf("run: %v", err)
	}
	if r.viewers != 1 {
		t.Fatalf("restricted listener calls = %d, want 1", r.viewers)
	}
	if r.network != "unix" || r.addr != "/y/a.sock" {
		t.Errorf("host socket = (%q, %q), want (unix, /y/a.sock)", r.network, r.addr)
	}
	if r.viewerAt != "/x/v.sock" {
		t.Errorf("viewer socket = %q, want /x/v.sock", r.viewerAt)
	}
}

// TestTheViewersVariableIsRemoved pins decision 3's second half: whatever mode
// runs, --listen drops the variable from its own environment before any
// runner starts, so nothing the agent spawns inherits it.
func TestTheViewersVariableIsRemoved(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "stdio", args: []string{"acp"}},
		{name: "listen", args: []string{"acp", "--listen", "unix:///y/a.sock"}},
		{name: "viewers alone", args: []string{"acp", "--viewers", "unix:///x/v.sock"}},
		{name: "listen with viewers", args: []string{"acp", "--listen", "unix:///y/a.sock", "--viewers", "unix:///x/v.sock"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(acp.ViewersEnv, "unix:///x/v.sock")
			recordACPRouting(t)
			if err := run(context.Background(), tc.args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
				t.Fatalf("run: %v", err)
			}
			if got := os.Getenv(acp.ViewersEnv); got != "" {
				t.Fatalf("after %v, %s = %q, want it removed", tc.args, acp.ViewersEnv, got)
			}
		})
	}
}

// TestTheViewersFlagBeatsTheVariable pins the precedence decision 3 states: an
// explicit --viewers wins over what the bridge put in the environment.
func TestTheViewersFlagBeatsTheVariable(t *testing.T) {
	t.Setenv(acp.ViewersEnv, "unix:///env/v.sock")
	r := recordACPRouting(t)

	args := []string{"acp", "--listen", "unix:///y/a.sock", "--viewers", "unix:///flag/v.sock"}
	if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatalf("run: %v", err)
	}
	if r.viewers != 1 {
		t.Fatalf("restricted listener calls = %d, want 1", r.viewers)
	}
	if r.viewerAt != "/flag/v.sock" {
		t.Errorf("viewer socket = %q, want the flag's /flag/v.sock", r.viewerAt)
	}
}

// TestTokenVariableIsNotInheritedByTools pins R1's second half: the identity
// token arrives in the environment, is read once, and is removed from this
// process before any runner starts, so no tool an agent runs inherits the
// secret a reattach is checked against.
func TestTokenVariableIsNotInheritedByTools(t *testing.T) {
	const token = "token-from-the-record"
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "stdio", args: []string{"acp"}},
		{name: "listen", args: []string{"acp", "--listen", "unix:///y/a.sock"}},
		{name: "viewers alone", args: []string{"acp", "--viewers", "unix:///x/v.sock"}},
		{name: "listen with viewers", args: []string{"acp", "--listen", "unix:///y/a.sock", "--viewers", "unix:///x/v.sock"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(acp.AgentTokenEnv, token)
			r := recordACPRouting(t)
			if err := run(context.Background(), tc.args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
				t.Fatalf("run: %v", err)
			}
			if got := os.Getenv(acp.AgentTokenEnv); got != "" {
				t.Fatalf("after %v, %s = %q, want it removed", tc.args, acp.AgentTokenEnv, got)
			}
			// A listening agent is told the token it must answer with; a
			// process with no --listen has no record to match and is told
			// none.
			if r.listen+r.viewers > 0 && r.opts.Token != token {
				t.Fatalf("after %v, the listener was told token %q, want %q", tc.args, r.opts.Token, token)
			}
			if r.listen+r.viewers == 0 && r.opts.Token != "" {
				t.Fatalf("after %v, a non-listening mode carried token %q", tc.args, r.opts.Token)
			}
		})
	}
}

// TestACPOrphanAfterFlagReachesTheListener pins R1's flag: both spellings
// parse, and the duration reaches the listener that serves --listen.
func TestACPOrphanAfterFlagReachesTheListener(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want time.Duration
	}{
		{args: []string{"acp", "--listen", "unix:///y/a.sock", "--orphan-after", "90s"}, want: 90 * time.Second},
		{args: []string{"acp", "--listen", "unix:///y/a.sock", "--orphan-after=2m"}, want: 2 * time.Minute},
		{args: []string{"acp", "--listen", "unix:///y/a.sock"}, want: 0},
	} {
		r := recordACPRouting(t)
		if err := run(context.Background(), tc.args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
			t.Fatalf("%v: run: %v", tc.args, err)
		}
		if r.opts.OrphanAfter != tc.want {
			t.Fatalf("%v: orphan window = %v, want %v", tc.args, r.opts.OrphanAfter, tc.want)
		}
	}

	for _, args := range [][]string{
		{"acp", "--listen", "unix:///y/a.sock", "--orphan-after"},
		{"acp", "--listen", "unix:///y/a.sock", "--orphan-after", "soon"},
		{"acp", "--listen", "unix:///y/a.sock", "--orphan-after=-1s"},
	} {
		r := recordACPRouting(t)
		if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err == nil {
			t.Errorf("%v: run succeeded, want a refusal", args)
		}
		if r.listen != 0 {
			t.Errorf("%v: the listener ran, want a refusal first", args)
		}
	}
}

// TestACPCoordinatorFlag pins that --coordinator reaches every runner the acp
// branch can choose, and is absent by default. A non-boolean value is refused
// before any runner starts.
func TestACPCoordinatorFlag(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "stdio", args: []string{"acp", "--coordinator"}},
		{name: "viewers alone", args: []string{"acp", "--viewers", "unix:///x/v.sock", "--coordinator"}},
		{name: "listen", args: []string{"acp", "--listen", "unix:///y/a.sock", "--coordinator"}},
		{name: "listen with viewers", args: []string{"acp", "--listen", "unix:///y/a.sock", "--viewers", "unix:///x/v.sock", "--coordinator=true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := recordACPRouting(t)
			if err := run(context.Background(), tc.args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
				t.Fatalf("run: %v", err)
			}
			if r.stdio+r.listen+r.viewers+r.standalone != 1 {
				t.Fatalf("runner calls = stdio %d listen %d viewers %d standalone %d, want one", r.stdio, r.listen, r.viewers, r.standalone)
			}
			got := r.runOpts.Coordinator
			if r.listen+r.viewers > 0 {
				got = r.opts.Coordinator
			}
			if !got {
				t.Fatal("the runner was not told --coordinator")
			}
		})
	}
	for _, args := range [][]string{
		{"acp", "--coordinator=maybe"},
		{"acp", "--coordinator="},
	} {
		r := recordACPRouting(t)
		if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err == nil {
			t.Errorf("%v: run succeeded, want a refusal", args)
		}
		if r.stdio+r.listen+r.viewers+r.standalone != 0 {
			t.Errorf("%v: a runner ran, want a refusal first", args)
		}
	}
	// An absent flag stays off, so every existing invocation keeps its shape.
	r := recordACPRouting(t)
	if err := run(context.Background(), []string{"acp"}, strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatalf("run: %v", err)
	}
	if r.stdio != 1 || r.runOpts.Coordinator {
		t.Fatalf("stdio calls = %d coordinator = %v, want 1 and false", r.stdio, r.runOpts.Coordinator)
	}
}

// TestACPViewersAloneIgnoresTheVariable pins that --viewers alone, and stdio
// with neither flag, never consult the environment: the variable belongs to
// --listen.
func TestACPViewersAloneIgnoresTheVariable(t *testing.T) {
	t.Setenv(acp.ViewersEnv, "unix:///env/v.sock")

	t.Run("viewers alone", func(t *testing.T) {
		r := recordACPRouting(t)
		args := []string{"acp", "--viewers", "unix:///flag/v.sock"}
		if err := run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
			t.Fatalf("run: %v", err)
		}
		if r.standalone != 1 || r.standaloneAt != "/flag/v.sock" {
			t.Fatalf("viewers runner calls = %d with %q, want 1 with /flag/v.sock", r.standalone, r.standaloneAt)
		}
		if r.viewers != 0 || r.listen != 0 || r.stdio != 0 {
			t.Errorf("other runners ran (listen %d, restricted %d, stdio %d)", r.listen, r.viewers, r.stdio)
		}
	})

	t.Run("no viewers flag", func(t *testing.T) {
		r := recordACPRouting(t)
		if err := run(context.Background(), []string{"acp"}, strings.NewReader(""), io.Discard, io.Discard); err != nil {
			t.Fatalf("run: %v", err)
		}
		if r.stdio != 1 {
			t.Fatalf("stdio calls = %d, want 1", r.stdio)
		}
		if r.viewers != 0 || r.listen != 0 || r.standalone != 0 {
			t.Errorf("other runners ran (listen %d, restricted %d, viewers %d)", r.listen, r.viewers, r.standalone)
		}
	})
}

// TestACPListenWithATCPViewerIsRefused pins the unix-socket requirement for
// the flag and for the variable's value alike: a viewer socket is a path on
// the host either way, so --listen refuses it before any listener runs.
func TestACPListenWithATCPViewerIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		env     string
		wantErr string
	}{
		{
			name:    "flag",
			args:    []string{"acp", "--listen", "unix:///y/a.sock", "--viewers", "tcp://127.0.0.1:9"},
			wantErr: "--viewers takes a unix socket",
		},
		{
			name:    "variable",
			args:    []string{"acp", "--listen", "unix:///y/a.sock"},
			env:     "tcp://127.0.0.1:9",
			wantErr: acp.ViewersEnv + " takes a unix socket",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(acp.ViewersEnv, tc.env)
			r := recordACPRouting(t)
			err := run(context.Background(), tc.args, strings.NewReader(""), io.Discard, io.Discard)
			if err == nil {
				t.Fatalf("run succeeded, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want it to name %q", err, tc.wantErr)
			}
			if r.viewers != 0 || r.listen != 0 || r.standalone != 0 || r.stdio != 0 {
				t.Errorf("a runner ran for a refused invocation (listen %d, restricted %d, viewers %d, stdio %d)",
					r.listen, r.viewers, r.standalone, r.stdio)
			}
		})
	}
}

// TestRunDispatchesSnapshotsSubcommand pins the dispatch anchor: `marshal
// snapshots` must reach the snapshots runner with its remaining arguments and
// all three streams, exactly like `plugin`. It is asserted through the
// package-level seam so the test never opens the real store.
func TestRunDispatchesSnapshotsSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	called := false
	oldSnapshots := snapshotsRunner
	defer func() { snapshotsRunner = oldSnapshots }()
	snapshotsRunner = func(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
		called = true
		if len(args) != 1 || args[0] != "status" {
			t.Errorf("args = %v, want [status]", args)
		}
		fmt.Fprintln(stdout, "snapshots ran")
		return nil
	}
	if err := run(context.Background(), []string{"snapshots", "status"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !called {
		t.Fatal("snapshotsRunner was not called")
	}
	if !strings.Contains(stdout.String(), "snapshots ran") {
		t.Errorf("stdout = %q, want the subcommand's output", stdout.String())
	}
}

// TestDaemonDispatches pins the dispatch anchor: `marshal daemon` must reach
// the daemon runner with its remaining arguments and all three streams,
// exactly like `snapshots`. It is asserted through the package-level seam so
// the test never opens a socket or touches a service manager.
func TestDaemonDispatches(t *testing.T) {
	var stdout, stderr bytes.Buffer
	called := false
	oldDaemon := daemonRunner
	defer func() { daemonRunner = oldDaemon }()
	daemonRunner = func(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
		called = true
		if len(args) != 1 || args[0] != "status" {
			t.Errorf("args = %v, want [status]", args)
		}
		fmt.Fprintln(stdout, "daemon ran")
		return nil
	}
	if err := run(context.Background(), []string{"daemon", "status"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !called {
		t.Fatal("daemonRunner was not called")
	}
	if !strings.Contains(stdout.String(), "daemon ran") {
		t.Errorf("stdout = %q, want the subcommand's output", stdout.String())
	}
}

func TestRunPrintsVersionAndSkipsApp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	called := false
	oldApp := appRunner
	defer func() { appRunner = oldApp }()
	appRunner = func(ctx context.Context, out io.Writer, opts ...launch.Option) error {
		called = true
		return nil
	}

	oldVersion, oldCommit, oldDate := version, commit, date
	defer func() { version, commit, date = oldVersion, oldCommit, oldDate }()
	version, commit, date = "0.0.1-alpha", "abc1234", "2026-08-26T00:00:00Z"

	if err := run(context.Background(), []string{"--version"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if called {
		t.Fatal("appRunner was called; --version must not start the TUI")
	}
	out := stdout.String()
	for _, want := range []string{"marshal", "0.0.1-alpha", "abc1234", "2026-08-26T00:00:00Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout = %q, want it to contain %q", out, want)
		}
	}
}

func TestVersionStringFallsBackToDev(t *testing.T) {
	oldVersion, oldCommit, oldDate := version, commit, date
	defer func() { version, commit, date = oldVersion, oldCommit, oldDate }()
	version, commit, date = "", "", ""

	got := versionString()
	if !strings.Contains(got, "dev") {
		t.Errorf("versionString() = %q, want it to mention %q", got, "dev")
	}
}

// TestVersionReportsTheControlLevel pins fast restart R3's half of the banner:
// an agent's --version names the daemon–agent control level it speaks, on a line
// of its own, so a staging or a daemon deciding whether it can drive this build
// can read it — and so the version word stays the banner's second word, where
// every existing reader finds it.
func TestVersionReportsTheControlLevel(t *testing.T) {
	oldVersion, oldCommit, oldDate := version, commit, date
	defer func() { version, commit, date = oldVersion, oldCommit, oldDate }()
	version, commit, date = "1.0.0", "abc1234", "2026-12-12T00:00:00Z"

	lines := strings.Split(versionString(), "\n")
	if len(lines) != 2 {
		t.Fatalf("versionString() = %q, want two lines: the banner and the control level", versionString())
	}
	if want := "marshal 1.0.0"; !strings.HasPrefix(lines[0], want) {
		t.Fatalf("first line = %q, want it to start %q: the version word must not move", lines[0], want)
	}
	if got, want := lines[1], acpwire.ControlVersionLine(); got != want {
		t.Fatalf("control line = %q, want %q", got, want)
	}
}

// TestEveryModeSetsTheAgentVersion pins decision 2's second half: run computes
// the version once and stamps it into acp.AgentVersion before dispatching, so
// every mode's TUI has this build's version — not only `marshal acp`.
func TestEveryModeSetsTheAgentVersion(t *testing.T) {
	const stamped = "1.2.3-test"
	oldVersion, oldAgent, oldUserAgent := version, acp.AgentVersion, provider.UserAgent
	t.Cleanup(func() {
		version, acp.AgentVersion, provider.UserAgent = oldVersion, oldAgent, oldUserAgent
	})

	oldApp, oldAttach, oldFleet := appRunner, attachRunner, fleetRunner
	t.Cleanup(func() { appRunner, attachRunner, fleetRunner = oldApp, oldAttach, oldFleet })
	appRunner = func(ctx context.Context, out io.Writer, opts ...launch.Option) error {
		return nil
	}
	attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
		return nil
	}
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		return nil
	}

	version = stamped

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "the app", args: nil},
		{name: "attach", args: []string{"attach"}},
		{name: "fleet", args: []string{"fleet"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateHome(t)
			// Cleared first, so a mode that never sets it cannot pass by
			// inheriting the value another mode left behind.
			acp.AgentVersion = ""
			if err := run(context.Background(), tc.args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
				t.Fatalf("run(%v): %v", tc.args, err)
			}
			if acp.AgentVersion != stamped {
				t.Fatalf("run(%v): acp.AgentVersion = %q, want the stamped %q", tc.args, acp.AgentVersion, stamped)
			}
		})
	}
}

// TestTheUserAgentCarriesTheVersion pins decision 2's User-Agent half: it
// always names this build and its version, so a source build names its commit
// there too instead of the package's marshal/dev default. The expected values
// are literals, not buildinfo.Version's answer, so a regression in the rule
// fails here as well as in its own package.
func TestTheUserAgentCarriesTheVersion(t *testing.T) {
	oldVersion, oldAgent, oldUserAgent := version, acp.AgentVersion, provider.UserAgent
	oldRead := buildinfo.ReadBuildInfo
	t.Cleanup(func() {
		version, acp.AgentVersion, provider.UserAgent = oldVersion, oldAgent, oldUserAgent
		buildinfo.ReadBuildInfo = oldRead
	})

	for _, tc := range []struct {
		name      string
		stamp     string
		read      func() (*debug.BuildInfo, bool)
		wantUA    string
		wantAgent string
	}{
		{
			name:      "stamped",
			stamp:     "1.2.3-alpha",
			wantUA:    "marshal/1.2.3-alpha",
			wantAgent: "1.2.3-alpha",
		},
		{
			name:  "a source build names its commit",
			stamp: "",
			read: func() (*debug.BuildInfo, bool) {
				return &debug.BuildInfo{Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
				}}, true
			},
			wantUA:    "marshal/dev+0123456789ab",
			wantAgent: "dev+0123456789ab",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version = tc.stamp
			if tc.read != nil {
				buildinfo.ReadBuildInfo = tc.read
			} else {
				buildinfo.ReadBuildInfo = oldRead
			}
			// Values run must overwrite, so a run that never set them fails.
			provider.UserAgent = "sentinel"
			acp.AgentVersion = ""
			if err := run(context.Background(), []string{"--version"}, strings.NewReader(""), io.Discard, io.Discard); err != nil {
				t.Fatalf("run(--version): %v", err)
			}
			if provider.UserAgent != tc.wantUA {
				t.Fatalf("UserAgent = %q, want %q", provider.UserAgent, tc.wantUA)
			}
			if acp.AgentVersion != tc.wantAgent {
				t.Fatalf("acp.AgentVersion = %q, want %q", acp.AgentVersion, tc.wantAgent)
			}
		})
	}
}

// TestDaemonVersionResolvesASourceBuild pins task 2's daemonVersion step: it
// is buildinfo.Version(version), so `marshal daemon status` names the commit
// this marshal was built from rather than falling back to plain dev while the
// daemon it talks to reports dev+<commit>.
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

// isolateHome points HOME, the data dir and XDG's data dir at a fresh
// directory, so the daemon socket a launch asks for is under the test's home
// and never the developer's.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	// The fleet file is read from the config dir, so the developer's must not
	// answer: an ambient XDG_CONFIG_HOME would point the tests at it.
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	return home
}

// shortDaemonSocket points the data dir — and so the daemon's directory, which
// is what the command under test reads — at a short directory the test creates
// and removes, and answers the socket path under it. The test's home is under
// TMPDIR, and on macOS that path plus the daemon's own directory is longer than
// sun_path's 104 bytes, so the bind fails with "invalid argument" before the
// test tests anything. The other socket tests in the repository keep their
// paths short the same way; MARSHAL_DATA_DIR is the override the command
// already accepts.
func shortDaemonSocket(t *testing.T, home string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "marshal-sock-")
	if err != nil {
		t.Fatalf("create the socket's directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("MARSHAL_DATA_DIR", dir)
	return config.DaemonSocketPath(home)
}

// isolateFleetConfig isolates the environment, then points the config dir — and
// so fleet.toml — at a fresh directory of its own.
func isolateFleetConfig(t *testing.T) (home, dir string) {
	t.Helper()
	home = isolateHome(t)
	dir = t.TempDir()
	t.Setenv("MARSHAL_CONFIG_DIR", dir)
	return home, dir
}

// writeFleetFile writes fleet.toml with body into dir at mode 0600, and
// answers its path.
func writeFleetFile(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "fleet.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write fleet.toml: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod fleet.toml: %v", err)
	}
	return path
}

// recordHost replaces hostOption so a test reads the host name a runner was
// handed: launch's options are unexported.
func recordHost(t *testing.T) *[]string {
	t.Helper()
	names := []string{}
	old := hostOption
	hostOption = func(name string) launch.Option {
		names = append(names, name)
		return old(name)
	}
	t.Cleanup(func() { hostOption = old })
	return &names
}

// recordNotify replaces notifyOption so a test reads the flag a runner was
// handed: launch's options are unexported.
func recordNotify(t *testing.T) *bool {
	t.Helper()
	on := true
	old := notifyOption
	notifyOption = func(notify bool) launch.Option {
		on = notify
		return old(notify)
	}
	t.Cleanup(func() { notifyOption = old })
	return &on
}

// TestPlainMarshalTriesTheDaemon pins P4 D5's default: a plain launch offers
// the daemon socket to launch.Run, which decides between daemon and embedded,
// and notifications from the fleet file (decision 9).
func TestPlainMarshalTriesTheDaemon(t *testing.T) {
	var stdout, stderr bytes.Buffer
	isolateHome(t)
	on := recordNotify(t)
	got := -1
	oldApp := appRunner
	defer func() { appRunner = oldApp }()
	appRunner = func(ctx context.Context, out io.Writer, opts ...launch.Option) error {
		got = len(opts)
		return nil
	}

	if err := run(context.Background(), nil, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if got != 2 {
		t.Fatalf("appRunner got %d options, want 2 (the daemon socket and notify)", got)
	}
	if !*on {
		t.Error("run() turned notifications off with no fleet file, want them on")
	}
}

// TestEmbeddedSkipsTheDaemon pins --embedded: the daemon option is never
// offered, so the session stays in this process. The fleet file's notify
// still is.
func TestEmbeddedSkipsTheDaemon(t *testing.T) {
	var stdout, stderr bytes.Buffer
	isolateHome(t)
	recordNotify(t)
	got := -1
	oldApp := appRunner
	defer func() { appRunner = oldApp }()
	appRunner = func(ctx context.Context, out io.Writer, opts ...launch.Option) error {
		got = len(opts)
		return nil
	}

	if err := run(context.Background(), []string{"--embedded"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if got != 1 {
		t.Fatalf("appRunner got %d options, want 1 (notify alone) with --embedded", got)
	}
}

// uiCommandExamples is the table the Studio's formatter carries too
// (app/test/model/tui_command_test.dart): the exact text each copy action
// produces, the agent it names, and the daemon that owns that agent. Dart and
// Go cannot share a literal, so the two tables are kept in step by hand.
var uiCommandExamples = []struct {
	name    string
	command string   // exactly what the Studio copies
	args    []string // the same command, as this program receives it
	agentID string
	// host is the fleet.toml profile the command names, and "" for the home
	// daemon. It is never the browser's page hostname: a page's address is no
	// profile on any machine, so the command for its daemon carries no --host.
	host string
}{
	{
		name:    "an agent on the home daemon",
		command: "marshal attach ag-home",
		args:    []string{"attach", "ag-home"},
		agentID: "ag-home",
	},
	{
		name:    "a named remote host",
		command: "marshal attach ag-box --host studio-box",
		args:    []string{"attach", "ag-box", "--host", "studio-box"},
		agentID: "ag-box",
		host:    "studio-box",
	},
	{
		name:    "a browser hostname with no matching local profile",
		command: "marshal attach ag-web",
		args:    []string{"attach", "ag-web"},
		agentID: "ag-web",
	},
}

// TestTheStudioCommandsAttachWhereTheySay pins the shared table against the
// parser: every command the Studio's formatter produces is one this program
// accepts, the ID resolves to a fleet agent on the daemon that owns it, and
// that daemon is the one asked — the home socket, or the tunnel the named
// profile's host keeps (F11).
func TestTheStudioCommandsAttachWhereTheySay(t *testing.T) {
	for _, tc := range uiCommandExamples {
		t.Run(tc.name, func(t *testing.T) {
			home, dir := isolateFleetConfig(t)
			wantSocket := config.DaemonSocketPath(home)
			if tc.host != "" {
				writeFleetFile(t, dir, fmt.Sprintf("[hosts.%s]\nssh = \"me@%s\"\n", tc.host, tc.host))
				wantSocket = filepath.Join(dir, "hosts", tc.host+".sock")
				fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{Hosts: []daemon.HostInfo{{
					Name:   tc.host,
					SSH:    "me@" + tc.host,
					State:  contract.HostLive,
					Socket: wantSocket,
				}}}})
			}

			// The daemon at the command's socket runs the agent; no other
			// daemon does. Answering only for that socket is what verifies the
			// owning daemon before an exact attachment is claimed.
			var askedSocket, askedID string
			oldAgentFor := fleetAgentFor
			fleetAgentFor = func(ctx context.Context, socket, id string) (daemon.AgentStatus, bool) {
				askedSocket, askedID = socket, id
				if socket != wantSocket || id != tc.agentID {
					return daemon.AgentStatus{}, false
				}
				return daemon.AgentStatus{ID: tc.agentID, Name: "Implementer"}, true
			}
			t.Cleanup(func() { fleetAgentFor = oldAgentFor })

			var stdout, stderr bytes.Buffer
			called := false
			var gotSocket, gotAgent string
			oldAttachAgent := attachAgentRunner
			attachAgentRunner = func(ctx context.Context, out io.Writer, socket, agentID, agentName string, opts ...launch.Option) error {
				called = true
				gotSocket, gotAgent = socket, agentID
				return nil
			}
			t.Cleanup(func() { attachAgentRunner = oldAttachAgent })

			oldAttach := attachRunner
			attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
				t.Fatalf("run(%q) attached %q as a session, want the fleet agent", tc.command, sessionID)
				return nil
			}
			t.Cleanup(func() { attachRunner = oldAttach })

			if err := run(context.Background(), tc.args, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
				t.Fatalf("run(%q) error = %v, want the command accepted", tc.command, err)
			}
			if !called {
				t.Fatalf("run(%q) did not reach the agent attach runner", tc.command)
			}
			if gotAgent != tc.agentID {
				t.Errorf("run(%q) agent = %q, want %q", tc.command, gotAgent, tc.agentID)
			}
			if gotSocket != wantSocket {
				t.Errorf("run(%q) socket = %q, want the owning daemon's %q", tc.command, gotSocket, wantSocket)
			}
			if askedID != tc.agentID || askedSocket != wantSocket {
				t.Errorf("run(%q) resolved %q on %q, want %q on %q", tc.command, askedID, askedSocket, tc.agentID, wantSocket)
			}
		})
	}
}

// TestAPageHostnameIsNeverInferredAsAProfile pins the other half of the table:
// the browser's own address is no fleet.toml profile, so `--host` with it is
// refused naming the file — the CLI never guesses a profile from the page.
func TestAPageHostnameIsNeverInferredAsAProfile(t *testing.T) {
	_, dir := isolateFleetConfig(t)
	path := writeFleetFile(t, dir, "[hosts.studio-box]\nssh = \"me@studio-box\"\n")

	oldAttach := attachRunner
	attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
		t.Fatal("the attach runner was called for an unknown host")
		return nil
	}
	oldAttachAgent := attachAgentRunner
	attachAgentRunner = func(ctx context.Context, out io.Writer, socket, agentID, agentName string, opts ...launch.Option) error {
		t.Fatal("the agent attach runner was called for an unknown host")
		return nil
	}
	t.Cleanup(func() { attachRunner, attachAgentRunner = oldAttach, oldAttachAgent })

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"attach", "ag-web", "--host", "studio.example.com"}, bytes.NewBuffer(nil), &stdout, &stderr)
	if err == nil {
		t.Fatal("run() accepted a page hostname as a fleet profile")
	}
	for _, want := range []string{path, "studio.example.com"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("run() error = %q, want it to name %q", err, want)
		}
	}
}

// TestAttachKeepsASessionASession pins the preserved path: an ID the daemon
// does not name in its fleet is the session `marshal attach` has always
// opened, through the same runner and the same socket (F11).
func TestAttachKeepsASessionASession(t *testing.T) {
	home := isolateHome(t)

	oldAgentFor := fleetAgentFor
	fleetAgentFor = func(ctx context.Context, socket, id string) (daemon.AgentStatus, bool) {
		return daemon.AgentStatus{}, false
	}
	t.Cleanup(func() { fleetAgentFor = oldAgentFor })

	oldAttachAgent := attachAgentRunner
	attachAgentRunner = func(ctx context.Context, out io.Writer, socket, agentID, agentName string, opts ...launch.Option) error {
		t.Fatalf("session %q attached as the fleet agent %q", "sess-1", agentID)
		return nil
	}
	t.Cleanup(func() { attachAgentRunner = oldAttachAgent })

	var stdout, stderr bytes.Buffer
	var gotSocket, gotID string
	oldAttach := attachRunner
	attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
		gotSocket, gotID = socket, sessionID
		return nil
	}
	t.Cleanup(func() { attachRunner = oldAttach })

	if err := run(context.Background(), []string{"attach", "sess-1"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if gotID != "sess-1" {
		t.Errorf("session ID = %q, want %q", gotID, "sess-1")
	}
	if want := config.DaemonSocketPath(home); gotSocket != want {
		t.Errorf("socket = %q, want %q", gotSocket, want)
	}
}

// TestTheCommandResolvesOverARealSocket exercises the generated command end to
// end: this program dials a daemon that actually answers GET /api/agents on its
// socket, so the ID kind is the owning daemon's own answer rather than a stub's
// (F11). Task 1's SSH fixture lives in internal/tunnels, which another agent
// owns this wave; this is the same handshake on the near end of that tunnel.
func TestTheCommandResolvesOverARealSocket(t *testing.T) {
	home := isolateHome(t)
	socket := shortDaemonSocket(t, home)
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		t.Fatalf("make the daemon's directory: %v", err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen on %s: %v", socket, err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agents" {
			t.Errorf("asked for %q, want /api/agents", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"id":"ag-home","project":"/work/root","name":"Implementer",`+
			`"status":"running","updatedAt":"2026-11-17T12:00:00Z"}]`)
	})}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })

	oldAttach := attachRunner
	attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
		t.Fatalf("run() attached %q as a session, want the fleet agent", sessionID)
		return nil
	}
	oldAttachAgent := attachAgentRunner
	attachAgentRunner = func(ctx context.Context, out io.Writer, socket, agentID, agentName string, opts ...launch.Option) error {
		if agentID != "ag-home" {
			t.Errorf("agent = %q, want ag-home", agentID)
		}
		if agentName != "Implementer" {
			t.Errorf("agent name = %q, want the fleet's own name", agentName)
		}
		return nil
	}
	t.Cleanup(func() { attachRunner, attachAgentRunner = oldAttach, oldAttachAgent })

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"attach", "ag-home"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
}

// TestAttachRoutesToTheAttachRunner pins `marshal attach [session-id]`: no ID
// means the project's most recently active session, and the socket is the
// daemon's under this home.
func TestAttachRoutesToTheAttachRunner(t *testing.T) {
	home := isolateHome(t)
	wantSocket := config.DaemonSocketPath(home)

	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"attach"}, want: ""},
		{args: []string{"attach", "abc"}, want: "abc"},
	} {
		var stdout, stderr bytes.Buffer
		called := false
		var gotSocket, gotID string
		oldAttach := attachRunner
		attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
			called = true
			gotSocket, gotID = socket, sessionID
			return nil
		}

		err := run(context.Background(), tc.args, bytes.NewBuffer(nil), &stdout, &stderr)
		attachRunner = oldAttach
		if err != nil {
			t.Fatalf("run(%v) error = %v", tc.args, err)
		}
		if !called {
			t.Fatalf("run(%v) did not reach the attach runner", tc.args)
		}
		if gotID != tc.want {
			t.Errorf("run(%v) session ID = %q, want %q", tc.args, gotID, tc.want)
		}
		if gotSocket != wantSocket {
			t.Errorf("run(%v) socket = %q, want %q", tc.args, gotSocket, wantSocket)
		}
		if !strings.HasPrefix(gotSocket, home) {
			t.Errorf("run(%v) socket = %q, want it under the test's home %q", tc.args, gotSocket, home)
		}
	}
}

// TestFleetRoutesToTheFleetRunner pins `marshal fleet`: the screen reaches the
// fleet runner with the daemon's socket under this home.
func TestFleetRoutesToTheFleetRunner(t *testing.T) {
	home := isolateHome(t)
	wantSocket := config.DaemonSocketPath(home)

	var stdout, stderr bytes.Buffer
	called := false
	var gotSocket string
	oldFleet := fleetRunner
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		called = true
		gotSocket = socket
		return nil
	}
	defer func() { fleetRunner = oldFleet }()

	if err := run(context.Background(), []string{"fleet"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !called {
		t.Fatal("run() did not reach the fleet runner")
	}
	if gotSocket != wantSocket {
		t.Errorf("run() socket = %q, want %q", gotSocket, wantSocket)
	}
	if !strings.HasPrefix(gotSocket, home) {
		t.Errorf("run() socket = %q, want it under the test's home %q", gotSocket, home)
	}
}

// TestFleetRefusesArgumentsAndEmbedded pins the refusals: --embedded is
// refused wherever it appears, and every fleet form the parser does not know is
// named rather than ignored.
func TestFleetRefusesArgumentsAndEmbedded(t *testing.T) {
	isolateFleetConfig(t)
	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		t.Fatal("the fleet runner was called for a refused invocation")
		return nil
	}

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--embedded", "fleet"}, "--embedded cannot be combined with fleet"},
		{[]string{"fleet", "--embedded"}, "--embedded cannot be combined with fleet"},
		{[]string{"fleet", "--embedded=1"}, "--embedded cannot be combined with fleet"},
		{[]string{"fleet", "login", "--embedded"}, "--embedded cannot be combined with fleet"},
		{[]string{"fleet", "stray"}, "unexpected argument"},
		{[]string{"fleet", "--host"}, "requires a host name"},
		{[]string{"fleet", "--host="}, "requires a host name"},
		{[]string{"fleet", "--host", ""}, "requires a host name"},
		{[]string{"fleet", "--host", "a", "--host", "b"}, "given more than once"},
		{[]string{"fleet", "--frobnicate"}, "unexpected flag"},
		{[]string{"fleet", "--json"}, "unexpected flag"},
		{[]string{"fleet", "--host", "a", "add", "b", "c"}, "cannot be combined with add"},
		{[]string{"fleet", "--host", "a", "remove", "b"}, "cannot be combined with remove"},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), tc.args, bytes.NewBuffer(nil), &stdout, &stderr)
		if err == nil {
			t.Fatalf("run(%v) returned no error, want a refusal", tc.args)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("run(%v) error = %q, want it to name %q", tc.args, err, tc.want)
		}
	}
}

// TestAttachRefusesExtraArgumentsAndEmbedded pins the refusals: attach takes at
// most one ID, --embedded is refused wherever it appears, and a flag-shaped ID
// is named as a flag.
func TestAttachRefusesExtraArgumentsAndEmbedded(t *testing.T) {
	isolateHome(t)
	oldAttach := attachRunner
	defer func() { attachRunner = oldAttach }()
	attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
		t.Fatal("attach runner was called for a refused invocation")
		return nil
	}

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"attach", "a", "b"}, "at most one session ID"},
		{[]string{"--embedded", "attach"}, "--embedded cannot be combined"},
		{[]string{"attach", "--embedded"}, "--embedded cannot be combined"},
		{[]string{"attach", "abc", "--embedded"}, "--embedded cannot be combined"},
		{[]string{"attach", "-abc"}, "unexpected flag"},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), tc.args, bytes.NewBuffer(nil), &stdout, &stderr)
		if err == nil {
			t.Fatalf("run(%v) returned no error, want a refusal", tc.args)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("run(%v) error = %q, want it to name %q", tc.args, err, tc.want)
		}
	}
}

// TestFleetHostRunsOnTheTunnelSocket pins `marshal fleet --host NAME`: both
// spellings reach the fleet runner with the socket the local daemon reports for
// the host's tunnel, and the host name reaches the loop (D8).
func TestFleetHostRunsOnTheTunnelSocket(t *testing.T) {
	_, dir := isolateFleetConfig(t)
	writeFleetFile(t, dir, "[hosts.box]\nssh = \"me@box\"\n")
	tunnelSocket := filepath.Join(dir, "hosts", "box.sock")
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{Hosts: []daemon.HostInfo{{
		Name:   "box",
		SSH:    "me@box",
		State:  contract.HostLive,
		Socket: tunnelSocket,
	}}}})
	hosts := recordHost(t)

	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()

	for _, args := range [][]string{
		{"fleet", "--host", "box"},
		{"fleet", "--host=box"},
	} {
		var stdout, stderr bytes.Buffer
		called := false
		var gotSocket string
		fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
			called = true
			gotSocket = socket
			return nil
		}

		if err := run(context.Background(), args, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
			t.Fatalf("run(%v) error = %v", args, err)
		}
		if !called {
			t.Fatalf("run(%v) did not reach the fleet runner", args)
		}
		if gotSocket != tunnelSocket {
			t.Errorf("run(%v) socket = %q, want the tunnel's %q", args, gotSocket, tunnelSocket)
		}
		if want := []string{"box"}; !reflect.DeepEqual(*hosts, want) {
			t.Errorf("run(%v) host option = %v, want %v", args, *hosts, want)
		}
		*hosts = nil
	}
}

// TestAHostThatNamesAnInstanceIsNoLongerRefused closes the gap plan 6.3
// reported: an alias whose table names a non-default daemon on the far machine
// used to be refused, because this machine's tunnel could not carry the
// instance and would have opened the destination's default daemon instead. The
// tunnel now asks the remote marshal for that instance, so both `attach --host`
// and `fleet --host` reach their runner on the alias's own tunnel socket.
func TestAHostThatNamesAnInstanceIsNoLongerRefused(t *testing.T) {
	_, dir := isolateFleetConfig(t)
	writeFleetFile(t, dir, "[hosts.box]\nssh = \"me@box\"\n\n[hosts.box-staging]\nssh = \"me@box\"\ninstance = \"staging\"\n")
	tunnelSocket := filepath.Join(dir, "hosts", "box-staging.sock")
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{Hosts: []daemon.HostInfo{
		{Name: "box", SSH: "me@box", State: contract.HostLive, Socket: filepath.Join(dir, "hosts", "box.sock")},
		{
			Name:     "box-staging",
			SSH:      "me@box",
			Instance: "staging",
			State:    contract.HostLive,
			Socket:   tunnelSocket,
		},
	}}})
	hosts := recordHost(t)

	// attach --host NAME is the agent-and-session path: with no fleet agent by
	// that ID, it is the session attach on the named alias's tunnel.
	oldAgentFor := fleetAgentFor
	fleetAgentFor = func(context.Context, string, string) (daemon.AgentStatus, bool) {
		return daemon.AgentStatus{}, false
	}
	t.Cleanup(func() { fleetAgentFor = oldAgentFor })

	oldAttach := attachRunner
	defer func() { attachRunner = oldAttach }()
	var gotSocket string
	attachRunner = func(ctx context.Context, out io.Writer, socket, sessionID string, opts ...launch.Option) error {
		gotSocket = socket
		return nil
	}

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"attach", "sess-1", "--host", "box-staging"},
		bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run(attach --host box-staging) error = %v, want the instance-naming alias to reach its tunnel", err)
	}
	if gotSocket != tunnelSocket {
		t.Errorf("attach --host box-staging socket = %q, want the alias's tunnel %q", gotSocket, tunnelSocket)
	}

	// fleet --host NAME is the same host selection.
	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	gotSocket = ""
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		gotSocket = socket
		return nil
	}
	if err := run(context.Background(), []string{"fleet", "--host", "box-staging"},
		bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run(fleet --host box-staging) error = %v, want the instance-naming alias to reach its tunnel", err)
	}
	if gotSocket != tunnelSocket {
		t.Errorf("fleet --host box-staging socket = %q, want the alias's tunnel %q", gotSocket, tunnelSocket)
	}
	if want := []string{"box-staging", "box-staging"}; !reflect.DeepEqual(*hosts, want) {
		t.Errorf("host options = %v, want %v", *hosts, want)
	}
}

// TestFleetHostNeedsAKnownName pins decision 9's refusal: a name the file
// lacks fails, and the error names the file and the hosts it has.
func TestFleetHostNeedsAKnownName(t *testing.T) {
	_, dir := isolateFleetConfig(t)
	path := writeFleetFile(t, dir, "[hosts.one]\nssh = \"me@one.example\"\n\n[hosts.two]\nssh = \"me@two.example\"\n")

	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		t.Fatal("the fleet runner was called for an unknown name")
		return nil
	}

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"fleet", "--host", "nope"}, bytes.NewBuffer(nil), &stdout, &stderr)
	if err == nil {
		t.Fatal("run() returned no error for a name the file lacks")
	}
	for _, want := range []string{path, `no host "nope"`, "one, two"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
}

// TestFleetHostWithoutAFileGivesAStarter pins decision 9's other half: no
// fleet.toml at all is not an error, and --host answers a starter table for the
// name.
func TestFleetHostWithoutAFileGivesAStarter(t *testing.T) {
	_, dir := isolateFleetConfig(t)

	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		t.Fatal("the fleet runner was called with no file")
		return nil
	}

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"fleet", "--host", "example"}, bytes.NewBuffer(nil), &stdout, &stderr)
	if err == nil {
		t.Fatal("run() returned no error with no file and an unknown name")
	}
	for _, want := range []string{filepath.Join(dir, "fleet.toml"), "names no hosts", "[hosts.example]", `ssh = "you@machine"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
}

// TestFleetHostRefusesAHostThatIsDown pins D7's states: a host whose tunnel is
// not live is refused with its state, and with the daemon's last error when
// there is one.
func TestFleetHostRefusesAHostThatIsDown(t *testing.T) {
	_, dir := isolateFleetConfig(t)
	writeFleetFile(t, dir, "[hosts.box]\nssh = \"me@box\"\n")
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{Hosts: []daemon.HostInfo{{
		Name:      "box",
		SSH:       "me@box",
		State:     contract.HostDown,
		Socket:    filepath.Join(dir, "hosts", "box.sock"),
		LastError: "ssh: connect to host box port 22: connection refused",
	}}}})

	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		t.Fatal("the fleet runner was called for a host that is down")
		return nil
	}

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"fleet", "--host", "box"}, bytes.NewBuffer(nil), &stdout, &stderr)
	if err == nil {
		t.Fatal("run() returned no error for a host that is down")
	}
	for _, want := range []string{"box is down", "connection refused"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to carry %q", err, want)
		}
	}
}

// TestFleetHostRefusesAHostTheDaemonDoesNotReport pins the stale report: the
// local daemon answers but names no tunnel to the host, so nothing says where
// to dial.
func TestFleetHostRefusesAHostTheDaemonDoesNotReport(t *testing.T) {
	_, dir := isolateFleetConfig(t)
	writeFleetFile(t, dir, "[hosts.box]\nssh = \"me@box\"\n")
	fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{}})

	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		t.Fatal("the fleet runner was called for a host the daemon does not report")
		return nil
	}

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"fleet", "--host", "box"}, bytes.NewBuffer(nil), &stdout, &stderr)
	if err == nil {
		t.Fatal("run() returned no error for a host the daemon does not report")
	}
	for _, want := range []string{"reports no tunnel to box", "marshal daemon install"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to carry %q", err, want)
		}
	}
}

// TestFleetServerIsRetired pins D8's cutover: --server named a bridge, and a
// remote daemon is a host now, so the flag says what replaced it.
func TestFleetServerIsRetired(t *testing.T) {
	isolateFleetConfig(t)

	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		t.Fatal("the fleet runner was called for the retired --server")
		return nil
	}

	for _, args := range [][]string{
		{"fleet", "--server", "example"},
		{"fleet", "--server=example"},
	} {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), args, bytes.NewBuffer(nil), &stdout, &stderr)
		if err == nil {
			t.Fatalf("run(%v) accepted --server", args)
		}
		for _, want := range []string{"--server is retired", "marshal fleet --host NAME", "D8"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("run(%v) error = %q, want it to carry %q", args, err, want)
			}
		}
	}
}

// TestFleetLoginTokenAndServersAreRetired pins the other three retirements: a
// host is reached over SSH and needs no token, and the daemon reports the
// hosts, so nothing is left for them to name.
func TestFleetLoginTokenAndServersAreRetired(t *testing.T) {
	isolateFleetConfig(t)

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"fleet", "login", "example"}, "marshal fleet login: retired; a host is reached over SSH and needs no token"},
		{[]string{"fleet", "token", "example"}, "marshal fleet token: retired; a host is reached over SSH and needs no token"},
		{[]string{"fleet", "servers"}, "marshal fleet servers: retired; marshal daemon status lists the hosts"},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), tc.args, bytes.NewBuffer(nil), &stdout, &stderr)
		if err == nil {
			t.Fatalf("run(%v) returned no error, want a retirement", tc.args)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("run(%v) error = %q, want %q", tc.args, err, tc.want)
		}
	}
}

// TestFleetRefusesAFileItCannotRead pins decision 3 through decision 9: a
// fleet.toml others can read stops the fleet screen with the sentence that
// says how to fix it, for both the daemon's form and --host's. The file is
// checked before a host is looked up, so --host needs no tunnel here.
func TestFleetRefusesAFileItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode check is unix's")
	}
	_, dir := isolateFleetConfig(t)
	path := writeFleetFile(t, dir, "[hosts.example]\nssh = \"me@example\"\n")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod fleet.toml: %v", err)
	}

	oldFleet := fleetRunner
	defer func() { fleetRunner = oldFleet }()
	fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
		t.Fatal("the fleet runner was called for an unreadable file")
		return nil
	}

	for _, args := range [][]string{
		{"fleet"},
		{"fleet", "--host", "example"},
	} {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), args, bytes.NewBuffer(nil), &stdout, &stderr)
		if err == nil {
			t.Fatalf("run(%v) returned no error for mode 0644", args)
		}
		want := fmt.Sprintf("fleet.toml at %s is mode 0644: run chmod 600 %s", path, path)
		if !strings.Contains(err.Error(), want) {
			t.Errorf("run(%v) error = %q, want it to carry %q", args, err, want)
		}
	}
}

// TestFleetPassesTheFilesNotify pins decision 9's notify: the local table's
// notify reaches the daemon runner, and a host's reaches the runner the tunnel
// hands it.
func TestFleetPassesTheFilesNotify(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		_, dir := isolateFleetConfig(t)
		writeFleetFile(t, dir, "[local]\nnotify = false\n")
		on := recordNotify(t)

		oldFleet := fleetRunner
		t.Cleanup(func() { fleetRunner = oldFleet })
		called := false
		fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
			called = true
			return nil
		}

		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{"fleet"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
			t.Fatalf("run() error = %v", err)
		}
		if !called {
			t.Fatal("run() did not reach the fleet runner")
		}
		if *on {
			t.Error("notifications = on, want the file's local.notify = false")
		}
	})

	t.Run("host", func(t *testing.T) {
		_, dir := isolateFleetConfig(t)
		writeFleetFile(t, dir, "[hosts.box]\nssh = \"me@box\"\nnotify = false\n")
		fakeDaemonSocket(t, fakeDaemonClient{info: daemon.Info{Hosts: []daemon.HostInfo{{
			Name:   "box",
			SSH:    "me@box",
			State:  contract.HostLive,
			Socket: filepath.Join(dir, "hosts", "box.sock"),
		}}}})
		on := recordNotify(t)

		oldFleet := fleetRunner
		t.Cleanup(func() { fleetRunner = oldFleet })
		called := false
		fleetRunner = func(ctx context.Context, out io.Writer, socket string, opts ...launch.Option) error {
			called = true
			return nil
		}

		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{"fleet", "--host", "box"}, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
			t.Fatalf("run() error = %v", err)
		}
		if !called {
			t.Fatal("run() did not reach the fleet runner")
		}
		if *on {
			t.Error("notifications = on, want the host's notify = false")
		}
	})
}

// TestPlainMarshalKeepsGoingPastABadFleetFile pins decision 9's asymmetry: a
// fleet file that cannot be loaded does not stop a plain session, which keeps
// notifications on and says on stderr why.
func TestPlainMarshalKeepsGoingPastABadFleetFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode check is unix's")
	}
	_, dir := isolateFleetConfig(t)
	path := writeFleetFile(t, dir, "[local]\nnotify = false\n")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod fleet.toml: %v", err)
	}
	on := recordNotify(t)

	oldApp := appRunner
	defer func() { appRunner = oldApp }()
	called := false
	appRunner = func(ctx context.Context, out io.Writer, opts ...launch.Option) error {
		called = true
		return nil
	}

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), nil, bytes.NewBuffer(nil), &stdout, &stderr); err != nil {
		t.Fatalf("run() error = %v, want the session to start anyway", err)
	}
	if !called {
		t.Fatal("run() did not reach the app runner past a bad fleet file")
	}
	if !*on {
		t.Error("notifications = off, want them kept on when the file cannot be loaded")
	}
	if !strings.Contains(stderr.String(), path) {
		t.Errorf("stderr = %q, want it to name the file %q", stderr.String(), path)
	}
}
