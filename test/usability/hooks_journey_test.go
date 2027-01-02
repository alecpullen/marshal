package usability

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/daemon"
	"marshal/internal/trust"
	"marshal/test/usability/harness"
	"marshal/test/usability/screen"
	"marshal/web/bridge"
)

func waitForHooksScreen(t *testing.T, sess *harness.Session, what string, substrings ...string) {
	t.Helper()
	waitForViewport(t, sess, 60*time.Second, what, func(scr screen.Screen) bool {
		for _, want := range substrings {
			if !strings.Contains(scr.Content, want) {
				return false
			}
		}
		return true
	})
}

// focusedHooksRow returns the hooks panel row the list cursor is drawn on.
// The transcript can carry its own "▸" lines, so the row must also carry a
// hook identity (source:ID) to count.
func focusedHooksRow(scr screen.Screen) string {
	for _, line := range scr.Lines {
		if !strings.Contains(line, "▸ ") {
			continue
		}
		if strings.Contains(line, "builtin:") || strings.Contains(line, "global:") ||
			strings.Contains(line, "project:") || strings.Contains(line, "(unavailable)") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// focusHooksRow moves the hooks panel's list cursor onto the row carrying
// label, reading the focused row before every press so the number of visible
// rows at 80x24 never matters.
func focusHooksRow(t *testing.T, sess *harness.Session, label, what string) {
	t.Helper()
	waitForViewport(t, sess, 30*time.Second, what+" list loaded", func(scr screen.Screen) bool {
		return focusedHooksRow(scr) != ""
	})
	const maxMoves = 30
	// Return to the top first: a refresh can keep a lower row selected while a
	// needs-review item appears above it.
	for moves := 0; moves < maxMoves; moves++ {
		before := focusedHooksRow(snapshotScreen(t, sess))
		if err := sess.SendKey("up"); err != nil {
			t.Fatalf("%s: SendKey(up): %v", what, err)
		}
		if !waitUntil(t, sess, 5*time.Second, func(scr screen.Screen) bool {
			return focusedHooksRow(scr) != before
		}) {
			break
		}
	}
	for moves := 0; moves <= maxMoves; moves++ {
		before := focusedHooksRow(snapshotScreen(t, sess))
		if strings.Contains(before, label) {
			return
		}
		if err := sess.SendKey("down"); err != nil {
			t.Fatalf("%s: SendKey(down): %v", what, err)
		}
		if !waitUntil(t, sess, 5*time.Second, func(scr screen.Screen) bool {
			return focusedHooksRow(scr) != before
		}) {
			t.Fatalf("%s: no row labelled %q (focused row: %q)", what, label, before)
		}
	}
	t.Fatalf("%s: no row labelled %q within %d cursor moves", what, label, maxMoves)
}

func writeHookJourneyProject(t *testing.T, workDir string, scripts map[string]string, entries []string) {
	t.Helper()
	hooksDir := filepath.Join(workDir, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(hooksDir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	config := "[tools.shell.sandbox]\nbackend = \"passthrough\"\nunsafe_passthrough = true\n\n" + strings.Join(entries, "\n")
	if err := os.WriteFile(filepath.Join(workDir, ".marshal", "config.toml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
}

func markerScript(marker string, label string) string {
	return "import json, os, sys\n" +
		"event = json.load(sys.stdin)\n" +
		"work = event.get('work_dir') or os.getcwd()\n" +
		"with open(os.path.join(work, " + jsonQuote(marker) + "), 'a', encoding='utf-8') as fh:\n" +
		"    fh.write(" + jsonQuote(label+"\n") + ")\n" +
		"print('{}')\n"
}

func markerCount(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// initHookGitRepo makes dir a git repository with one commit, so the daemon's
// project child serves a repository root as it does in production. It runs
// with the developer's ambient git configuration disabled so a signing hook,
// custom init template or hooksPath cannot change or stall the fixture.
func initHookGitRepo(t *testing.T, dir string) {
	t.Helper()
	env := append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	)
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.email=test@example.com", "-c", "user.name=Test",
			"-c", "commit.gpgsign=false",
			"commit", "-q", "--allow-empty", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
}

// hookDaemon is one local-profile daemon inside the test process: a real
// bridge on the isolated home's daemon socket, with the real marshal binary as
// its project child. A plain `marshal` TUI launched through the harness
// attaches to it, so the same session the TUI drives is served by the project
// child's ACP viewer and can be read through a second viewer connection.
type hookDaemon struct {
	t       *testing.T
	workDir string
	client  *daemon.Client
}

func startHookDaemon(t *testing.T, bin, workDir string, env childEnv) *hookDaemon {
	t.Helper()
	dataDir := filepath.Join(env.HomeDir, ".local", "share", "marshal")
	daemonDir := filepath.Join(dataDir, "daemon")
	stateDir := filepath.Join(daemonDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatalf("create daemon state dir: %v", err)
	}
	ws := bridge.NewWorkspace(filepath.Join(daemonDir, "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load daemon workspace: %v", err)
	}
	if err := ws.AddProject(workDir); err != nil {
		t.Fatalf("register project %s: %v", workDir, err)
	}
	fleet := bridge.NewFleet(ws, bin, nil, stateDir, bridge.Limits{}, "test")
	// The project child gets the isolated home, config and test-owned provider
	// the TUI runs with, never the developer's environment.
	fleet.SetProjectEnv(&bridge.ProjectEnv{Base: env.Env, Home: env.HomeDir})
	store, err := bridge.OpenFactoryStore(filepath.Join(stateDir, "factory"))
	if err != nil {
		fleet.Close()
		t.Fatalf("open factory store: %v", err)
	}
	factoryAPI := bridge.NewFactoryAPI(store, bridge.NewFactoryController(store, nil, nil), fleet)
	api := bridge.NewServer(fleet, factoryAPI)
	socket := filepath.Join(daemonDir, "marshal.sock")
	api.SetDaemonInfo(bridge.DaemonInfo{
		Version:   "test",
		Profile:   "local",
		PID:       os.Getpid(),
		StartedAt: time.Now().UnixMilli(),
		Socket:    socket,
	})
	ln, err := bridge.ListenLocal(socket)
	if err != nil {
		fleet.Close()
		t.Fatalf("listen on daemon socket %s: %v", socket, err)
	}
	srv := &http.Server{Handler: api.SocketHandler()}
	go func() {
		_ = srv.Serve(bridge.PeerChecked(ln, os.Getuid(), slog.New(slog.NewTextHandler(io.Discard, nil))))
	}()
	d := &hookDaemon{
		t:       t,
		workDir: workDir,
		client:  daemon.NewClient(socket),
	}
	t.Cleanup(func() {
		_ = srv.Close()
		fleet.Close()
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, err := d.client.Info(ctx)
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon did not answer on %s: %v", socket, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	return d
}

// sessionID waits for the daemon to list a session of workDir's project child
// and returns its ID: the session the TUI attached to. exclude names session
// IDs to skip, so a caller can wait for the new session a fresh launch made
// rather than one left over from an earlier launch.
func (d *hookDaemon) sessionID(exclude ...string) string {
	d.t.Helper()
	skip := map[string]bool{}
	for _, id := range exclude {
		skip[id] = true
	}
	deadline := time.Now().Add(30 * time.Second)
	var lastErr error
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		info, err := d.client.Info(ctx)
		cancel()
		lastErr = err
		if err == nil {
			for _, child := range info.Children {
				if child.Root != d.workDir {
					continue
				}
				for _, session := range child.Sessions {
					if session.ID != "" && !skip[session.ID] {
						return session.ID
					}
				}
			}
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("no daemon session for %s (last error: %v)", d.workDir, lastErr)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// hookDaemonViewer is a viewer connection into a daemon session, read for wire
// evidence rather than screen prose.
type hookDaemonViewer struct {
	conn io.ReadWriteCloser
	host *rpc.Host
	sess *rpc.Session
}

func (d *hookDaemon) attachViewer(t *testing.T, sessionID string) *hookDaemonViewer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	att, err := d.client.Attach(ctx, d.workDir, sessionID)
	if err != nil {
		t.Fatalf("attach a viewer to session %s: %v", sessionID, err)
	}
	host, err := rpc.Dial(ctx, rpc.NewStream(att.Conn, att.Conn, rpc.MaxFrameBytes), rpc.DialOptions{})
	if err != nil {
		_ = att.Conn.Close()
		t.Fatalf("dial the attached viewer: %v", err)
	}
	sess, err := host.Attach(ctx, att.SessionID)
	if err != nil {
		_ = host.Close()
		t.Fatalf("attach session %s on the viewer: %v", att.SessionID, err)
	}
	v := &hookDaemonViewer{conn: att.Conn, host: host, sess: sess}
	t.Cleanup(v.close)
	return v
}

func (v *hookDaemonViewer) close() {
	if v.host != nil {
		_ = v.host.Close()
		v.host = nil
	}
	if v.conn != nil {
		_ = v.conn.Close()
		v.conn = nil
	}
}

func (v *hookDaemonViewer) snapshot(t *testing.T) acpwire.StackSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := v.sess.Sync(ctx); err != nil {
		t.Fatalf("viewer sync: %v", err)
	}
	return v.sess.Stack(0, false)
}

// wireCarriesFinal reports whether the session's viewer stack carries text as
// an accepted final message.
func wireCarriesFinal(snap acpwire.StackSnapshot, text string) bool {
	for _, node := range snap.Nodes {
		if node.Message != nil && node.Message.Final && node.Message.Content == text {
			return true
		}
	}
	return false
}

// wireHookActivity counts the recorded evaluations of hook id on the viewer's
// wire.
func wireHookActivity(snap acpwire.StackSnapshot, id string) int {
	count := 0
	for _, node := range snap.Nodes {
		for _, activity := range node.HookActivity {
			if activity.ID == id {
				count++
			}
		}
	}
	return count
}

// TestScriptedHooksConsent drives folder trust and /hooks at 80x24 with the
// real binary: the initial hook choice is unchecked, one hook is approved and
// its sibling declined, the decisions survive a restart, changing the approved
// script pauses it behind one grouped review without executing it, and
// reapproval lets it run on a later turn.
func TestScriptedHooksConsent(t *testing.T) {
	bin := requireBinary(t)

	workDir := t.TempDir()
	p := newFixtureProvider(t, []scriptedReply{
		{ToolName: "file.write", ToolArgs: mustJSON(t, map[string]string{"path": "a.go", "content": "package a\n"})},
		{Text: "first turn done"},
		{ToolName: "file.write", ToolArgs: mustJSON(t, map[string]string{"path": "b.go", "content": "package b\n"})},
		{Text: "second turn done"},
		{ToolName: "file.write", ToolArgs: mustJSON(t, map[string]string{"path": "c.go", "content": "package c\n"})},
		{Text: "third turn done"},
	})
	env := isolatedAgentEnv(t, p.URL())
	// Silence the default completion built-ins so each scripted turn is one
	// tool call and one final answer; this journey tests hook consent.
	disableBuiltinCompletionHooks(t, env.HomeDir)

	writeHookJourneyProject(t, workDir,
		map[string]string{
			"one.py": markerScript("hook-one.log", "one"),
			"two.py": markerScript("hook-two.log", "two"),
		},
		[]string{
			"[[hooks.entries]]\nid = \"mark-one\"\nname = \"Mark one\"\nevent = \"post_tool_use\"\nmatcher = \"file.write\"\ncommand = \"python3 .marshal/hooks/one.py\"\ntimeout_ms = 3000\ndata_access = \"summary\"\non_error = \"warn\"\n",
			"[[hooks.entries]]\nid = \"mark-two\"\nname = \"Mark two\"\nevent = \"post_tool_use\"\nmatcher = \"file.write\"\ncommand = \"python3 .marshal/hooks/two.py\"\ntimeout_ms = 3000\ndata_access = \"summary\"\non_error = \"warn\"\n",
		})
	initHookGitRepo(t, workDir)
	daemonServer := startHookDaemon(t, bin, workDir, env)

	// First launch: folder trust lists the two executable hooks with the
	// master choice initially unchecked.
	sess, err := harness.New(harness.Config{
		BinaryPath: bin, Width: 80, Height: 24, WorkDir: workDir, Env: env.Env,
	})
	if err != nil {
		t.Fatalf("harness.New: %v", err)
	}
	defer sess.Close()

	waitForHooksScreen(t, sess, "trust prompt",
		"Trust this project?", "[ ] Enable this project's executable hooks")

	// Open the inline hook details, focus the hook rows, and select only the
	// first hook: a permanent subset approval.
	if err := sess.SendKey("tab"); err != nil {
		t.Fatal(err)
	}
	if err := sess.SendKey("tab"); err != nil {
		t.Fatal(err)
	}
	if err := sess.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sess, "hook details", "[ ] project:mark-one")
	if err := sess.SendKey("tab"); err != nil {
		t.Fatal(err)
	}
	if err := sess.Send(" "); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sess, "subset selected", "[x] project:mark-one")
	if err := sess.SendKey("down"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sess, "sibling unchecked", "[ ] project:mark-two")

	// Trust permanently (key 1). The runtime reinitialises with the project
	// config in force, leaving the trust panel behind.
	if err := sess.Send("1"); err != nil {
		t.Fatal(err)
	}
	waitForViewport(t, sess, 30*time.Second, "trusted session after decision", func(scr screen.Screen) bool {
		return !strings.Contains(scr.Content, "Trust this project?") &&
			strings.Contains(scr.Content, "❯") &&
			!strings.Contains(scr.Content, "untrusted")
	})
	// The session is the daemon's; its ID is only needed to tell the restart's
	// new session apart from this one below.
	firstSessionID := daemonServer.sessionID()
	_ = sess.Close()

	// The permanent decisions are on disk: one approved, sibling declined.
	dataDir := filepath.Join(env.HomeDir, ".local", "share", "marshal")
	records, err := trust.NewStore(dataDir).Hooks(trust.Canonicalize(workDir))
	if err != nil {
		t.Fatalf("read hook decisions: %v", err)
	}
	decided := map[string]bool{}
	for _, rec := range records {
		if rec.Key.Source == "project" && rec.Review != nil {
			decided[rec.Key.ID] = rec.Review.Approved
		}
	}
	if approved, ok := decided["mark-one"]; !ok || !approved {
		t.Fatalf("mark-one decision = %v (present %v), want approved: %+v", approved, ok, records)
	}
	if approved, ok := decided["mark-two"]; !ok || approved {
		t.Fatalf("mark-two decision = %v (present %v), want declined: %+v", approved, ok, records)
	}
	oneLog := filepath.Join(workDir, "hook-one.log")
	twoLog := filepath.Join(workDir, "hook-two.log")
	if markerCount(t, oneLog) != 0 || markerCount(t, twoLog) != 0 {
		t.Fatal("trusting the project launched a hook before any turn")
	}

	// Restart: a fresh `marshal` opens a new session on the daemon, so the
	// permanent decisions must be reloaded from the user's host store rather
	// than inherited from the previous session in memory. A second viewer
	// connection reads the new session's wire state. The approved script is
	// unchanged and still runs, then change its content and check the grouped
	// review pauses it.
	sess2, err := harness.New(harness.Config{
		BinaryPath: bin, Width: 80, Height: 24, WorkDir: workDir, Env: env.Env,
	})
	if err != nil {
		t.Fatalf("harness.New second session: %v", err)
	}
	defer sess2.Close()

	waitForHooksScreen(t, sess2, "idle composer after restart", "❯")
	sessionID := daemonServer.sessionID(firstSessionID)
	viewer := daemonServer.attachViewer(t, sessionID)
	if err := sess2.Send("/hooks"); err != nil {
		t.Fatal(err)
	}
	if err := sess2.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sess2, "hooks panel", "Hooks", "Search:")
	if err := sess2.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	focusHooksRow(t, sess2, "project:mark-one", "hooks list")
	waitForHooksScreen(t, sess2, "hooks list", "project:mark-one", "approval: approved")
	focusHooksRow(t, sess2, "project:mark-two", "hooks list")
	waitForHooksScreen(t, sess2, "declined sibling", "project:mark-two", "approval: declined")
	if err := sess2.SendKey("esc"); err != nil {
		t.Fatal(err)
	}
	waitForViewport(t, sess2, 30*time.Second, "hooks panel closed after reattach", func(scr screen.Screen) bool {
		return !strings.Contains(scr.Content, "╭─ Hooks")
	})

	// First turn: the unchanged approval still runs after the restart.
	if err := sess2.Send("first turn"); err != nil {
		t.Fatal(err)
	}
	if err := sess2.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sess2, "first turn settled", "first turn done")
	hooksWaitFor(t, 15*time.Second, "unchanged approved hook marker", func() bool {
		return markerCount(t, oneLog) == 1
	})
	if markerCount(t, twoLog) != 0 {
		t.Fatal("declined sibling ran on the unchanged restart")
	}
	// The same session read through its ACP viewer carries the accepted final
	// and the recorded hook evaluation: wire evidence, not screen prose.
	hooksWaitFor(t, 15*time.Second, "first turn and hook evaluation on the ACP viewer wire", func() bool {
		snap := viewer.snapshot(t)
		return wireCarriesFinal(snap, "first turn done") && wireHookActivity(snap, "mark-one") >= 1
	})

	// Reattach to that same daemon session through `marshal attach`, then
	// continue on the restored screen; the viewer stays attached to it.
	_ = sess2.Close()
	sessRe, err := harness.New(harness.Config{
		BinaryPath: bin, Width: 80, Height: 24, WorkDir: workDir, Env: env.Env,
		Args: []string{"attach", sessionID},
	})
	if err != nil {
		t.Fatalf("harness.New attach: %v", err)
	}
	defer sessRe.Close()
	waitForHooksScreen(t, sessRe, "reattached session", "❯", "first turn done")

	// Change the approved script bytes while the panel is open and refresh.
	if err := sessRe.Send("/hooks"); err != nil {
		t.Fatal(err)
	}
	if err := sessRe.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sessRe, "hooks panel for change", "Hooks", "Search:")
	if err := sessRe.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	focusHooksRow(t, sessRe, "project:mark-one", "hooks list for change")
	changed := markerScript("hook-one.log", "one-changed")
	if err := os.WriteFile(filepath.Join(workDir, ".marshal", "hooks", "one.py"), []byte(changed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sessRe.SendKey("ctrl+r"); err != nil {
		t.Fatal(err)
	}
	// The refreshed list puts the changed definition behind review; the
	// grouped notice itself is a transcript note that the open panel hides, so
	// it is asserted after the panel closes below.
	focusHooksRow(t, sessRe, "project:mark-one", "changed hook review")
	waitForHooksScreen(t, sessRe, "changed hook paused pending approval", "project:mark-one", "changed pending approval")
	if err := sessRe.SendKey("esc"); err != nil {
		t.Fatal(err)
	}
	waitForViewport(t, sessRe, 30*time.Second, "hooks panel closed", func(scr screen.Screen) bool {
		return !strings.Contains(scr.Content, "╭─ Hooks")
	})
	waitForViewport(t, sessRe, 30*time.Second, "grouped review notice", func(scr screen.Screen) bool {
		return strings.Contains(scr.Content, "Hooks need review (1)") &&
			strings.Contains(scr.Content, "project:mark-one")
	})

	// Second turn: the changed script is paused and the declined sibling stays
	// off, so neither launches.
	if err := sessRe.Send("second turn"); err != nil {
		t.Fatal(err)
	}
	if err := sessRe.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sessRe, "second turn settled", "second turn done")
	if markerCount(t, oneLog) != 1 {
		t.Fatal("changed script executed under its old approval")
	}
	if markerCount(t, twoLog) != 0 {
		t.Fatal("declined sibling executed")
	}

	// Reapprove the changed hook from the /hooks review page.
	if err := sessRe.Send("/hooks"); err != nil {
		t.Fatal(err)
	}
	if err := sessRe.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sessRe, "hooks panel again", "Hooks", "Search:")
	if err := sessRe.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	focusHooksRow(t, sessRe, "project:mark-one", "hooks list again")
	if err := sessRe.Send("r"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sessRe, "review page", "Hooks · review", "Review executable hooks", "project:mark-one")
	if err := sessRe.Send("a"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sessRe, "reapproved", "Review recorded.")
	if err := sessRe.SendKey("esc"); err != nil {
		t.Fatal(err)
	}
	waitForViewport(t, sessRe, 30*time.Second, "hooks panel closed after review", func(scr screen.Screen) bool {
		return !strings.Contains(scr.Content, "╭─ Hooks")
	})

	// Third turn: the reapproved hook runs exactly once more; the declined
	// sibling still never runs.
	if err := sessRe.Send("third turn"); err != nil {
		t.Fatal(err)
	}
	if err := sessRe.SendKey("enter"); err != nil {
		t.Fatal(err)
	}
	waitForHooksScreen(t, sessRe, "third turn settled", "third turn done")
	hooksWaitFor(t, 15*time.Second, "reapproved hook marker", func() bool {
		return markerCount(t, oneLog) == 2
	})
	if markerCount(t, twoLog) != 0 {
		t.Fatal("declined sibling ran after another turn")
	}
	hooksWaitFor(t, 15*time.Second, "third turn and reapproved hook on the ACP viewer wire", func() bool {
		snap := viewer.snapshot(t)
		return wireCarriesFinal(snap, "third turn done") && wireHookActivity(snap, "mark-one") >= 2
	})
	p.AssertNoUnexpectedRequests(t)
}

// hooksJourneyClient is a minimal ACP driver over stdio plus a separate
// viewer connection over the child's viewer socket.
type hooksJourneyClient struct {
	conn       *rpc.Conn
	viewer     *rpc.Host
	viewerS    *rpc.Session
	viewerSock string
	viewerConn net.Conn
	session    string
	stderr     bytes.Buffer
}

func startHooksACPChild(t *testing.T, bin, workDir string, env []string, viewerSock string) *hooksJourneyClient {
	t.Helper()
	cmd := exec.Command(bin, "acp", "--viewers", "unix://"+viewerSock)
	cmd.Dir = workDir
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	c := &hooksJourneyClient{viewerSock: viewerSock}
	cmd.Stderr = &c.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start acp child: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	c.conn = rpc.NewConn(rpc.NewStream(stdout, stdin, rpc.MaxFrameBytes), rpc.Handlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var init acpwire.InitializeResult
	if err := c.conn.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"marshal": map[string]any{"protocolVersion": acpwire.MarshalProtocolVersion},
		},
	}, &init); err != nil {
		t.Fatalf("initialize: %v\n%s", err, c.stderr.String())
	}
	var created acpwire.NewSessionResult
	if err := c.conn.Call(ctx, "session/new", map[string]any{
		"name": "recovery", "cwd": workDir, "mcpServers": []any{},
	}, &created); err != nil {
		t.Fatalf("session/new: %v\n%s", err, c.stderr.String())
	}
	if created.SessionID == "" {
		t.Fatal("session/new returned no session id")
	}
	c.session = created.SessionID

	// Attach a separate viewer over the viewer socket and read the same
	// session through it.
	deadline := time.Now().Add(10 * time.Second)
	var netConn net.Conn
	for {
		netConn, err = net.Dial("unix", viewerSock)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial viewer socket %s: %v\n%s", viewerSock, err, c.stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	viewerHost, err := rpc.Dial(ctx, rpc.NewStream(netConn, netConn, rpc.MaxFrameBytes), rpc.DialOptions{})
	if err != nil {
		_ = netConn.Close()
		t.Fatalf("dial viewer rpc: %v", err)
	}
	viewerSession, err := viewerHost.Attach(ctx, c.session)
	if err != nil {
		_ = viewerHost.Close()
		_ = netConn.Close()
		t.Fatalf("viewer attach %s: %v", c.session, err)
	}
	c.viewer = viewerHost
	c.viewerS = viewerSession
	c.viewerConn = netConn
	return c
}

// reconnectViewer drops the existing viewer connection and attaches a fresh
// one to the same session, exercising the reconnect path that restores turn
// state from the session rather than the old client.
func (c *hooksJourneyClient) reconnectViewer(t *testing.T) {
	t.Helper()
	if c.viewer != nil {
		_ = c.viewer.Close()
	}
	if c.viewerConn != nil {
		_ = c.viewerConn.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	deadline := time.Now().Add(10 * time.Second)
	var netConn net.Conn
	for {
		var err error
		netConn, err = net.Dial("unix", c.viewerSock)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial viewer socket %s: %v\n%s", c.viewerSock, err, c.stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	host, err := rpc.Dial(ctx, rpc.NewStream(netConn, netConn, rpc.MaxFrameBytes), rpc.DialOptions{})
	if err != nil {
		_ = netConn.Close()
		t.Fatalf("dial viewer rpc: %v", err)
	}
	sess, err := host.Attach(ctx, c.session)
	if err != nil {
		_ = host.Close()
		_ = netConn.Close()
		t.Fatalf("viewer reattach %s: %v", c.session, err)
	}
	c.viewer = host
	c.viewerS = sess
	c.viewerConn = netConn
}

func (c *hooksJourneyClient) closeViewer() {
	if c.viewer != nil {
		_ = c.viewer.Close()
		c.viewer = nil
	}
	if c.viewerConn != nil {
		_ = c.viewerConn.Close()
		c.viewerConn = nil
	}
}

func (c *hooksJourneyClient) prompt(ctx context.Context, text string) error {
	params := acpwire.PromptCallParams{
		SessionID: c.session,
		Prompt:    []acpwire.TextBlock{{Type: "text", Text: text}},
	}
	var result acpwire.PromptResult
	return c.conn.Call(ctx, acpwire.MethodPrompt, params, &result)
}

func (c *hooksJourneyClient) hooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	var reply acpwire.HooksReply
	err := c.conn.Call(ctx, acpwire.MethodHooks, acpwire.HooksParams{SessionID: c.session, Request: req}, &reply)
	return reply, err
}

func (c *hooksJourneyClient) viewerStackSnapshot(t *testing.T) acpwire.StackSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.viewerS.Sync(ctx); err != nil {
		t.Fatalf("viewer sync: %v", err)
	}
	return c.viewerS.Stack(0, false)
}

func hooksWaitFor(t *testing.T, timeout time.Duration, what string, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if pred() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestScriptedHooksRecovery proves a required completion check that fails
// leaves the draft unpublished, and that after fixing only the external
// fixture condition an explicit retry accepts the same draft with zero extra
// model calls, observed through the session's ACP viewer wire evidence.
func TestScriptedHooksRecovery(t *testing.T) {
	bin := requireBinary(t)
	workDir := t.TempDir()
	outsideDir := t.TempDir()
	fixturePath := filepath.Join(outsideDir, "external.ok")
	invocations := filepath.Join(outsideDir, "invocations.log")

	p := newFixtureProvider(t, []scriptedReply{{Text: "Draft answer from the model."}})
	env := isolatedAgentEnv(t, p.URL())

	script := "import json, os, sys\n" +
		"json.load(sys.stdin)\n" +
		"with open(" + jsonQuote(invocations) + ", 'a', encoding='utf-8') as fh:\n" +
		"    fh.write('run\\n')\n" +
		"fixture = " + jsonQuote(fixturePath) + "\n" +
		"if not os.path.isfile(fixture):\n" +
		"    sys.stderr.write('required check fixture is missing\\n')\n" +
		"    sys.exit(2)\n" +
		"print('{}')\n"
	writeHookJourneyProject(t, workDir,
		map[string]string{"required_check.py": script},
		[]string{
			"[[hooks.entries]]\nid = \"required-check\"\nevent = \"turn_end\"\ncommand = \"python3 .marshal/hooks/required_check.py\"\ntimeout_ms = 3000\ndata_access = \"summary\"\non_error = \"block\"\n",
		})

	// Seed folder trust and explicit hook approval in the child's own store.
	t.Setenv("HOME", env.HomeDir)
	t.Setenv("USERPROFILE", env.HomeDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(env.HomeDir, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(env.HomeDir, ".local", "share"))
	t.Setenv("MARSHAL_CONFIG_DIR", filepath.Join(env.HomeDir, ".config", "marshal"))
	t.Setenv("MARSHAL_DATA_DIR", filepath.Join(env.HomeDir, ".local", "share", "marshal"))
	dataDir := filepath.Join(env.HomeDir, ".local", "share", "marshal")
	status, err := app.ProjectHookTrustAt(workDir, dataDir)
	if err != nil {
		t.Fatalf("ProjectHookTrustAt: %v", err)
	}
	var selections []acpwire.HookSelection
	for _, item := range status.Hooks {
		if item.Source == "project" && item.ID == "required-check" {
			selections = append(selections, acpwire.HookSelection{
				Source: item.Source, ID: item.ID, Fingerprint: item.Fingerprint, Decision: "approve",
			})
		}
	}
	if len(selections) != 1 {
		t.Fatalf("required-check not listed for approval: %+v", status.Hooks)
	}
	if _, err := app.AcceptProjectHookTrustAt(workDir, dataDir, status.Fingerprint, trust.DecisionTrustPermanent, selections); err != nil {
		t.Fatalf("AcceptProjectHookTrustAt: %v", err)
	}

	sock := filepath.Join(t.TempDir(), "v.sock")
	c := startHooksACPChild(t, bin, workDir, env.Env, sock)
	t.Cleanup(c.closeViewer)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	draft := "Draft answer from the model."
	promptErr := c.prompt(ctx, "finish the task")
	if promptErr == nil {
		t.Fatal("blocked completion returned a successful prompt result")
	}
	if n := p.CompletionCount(); n != 1 {
		t.Fatalf("model completion requests = %d, want 1", n)
	}

	// The viewer's wire evidence shows the blocked turn, its preserved draft
	// and the failed hook, and no accepted final message with the draft.
	var blocked *acpwire.BlockedCompletion
	hooksWaitFor(t, 20*time.Second, "blocked completion on the viewer wire", func() bool {
		snap := c.viewerStackSnapshot(t)
		for i := range snap.Nodes {
			node := snap.Nodes[i]
			if node.BlockedCompletion != nil {
				blocked = node.BlockedCompletion
				return true
			}
		}
		return false
	})
	if blocked.Draft != draft {
		t.Fatalf("blocked draft = %q, want %q", blocked.Draft, draft)
	}
	if !blocked.CanRetry {
		t.Fatalf("blocked completion is not retryable: %+v", blocked)
	}
	if len(blocked.Failed) == 0 || blocked.Failed[0].Source != "project" || blocked.Failed[0].ID != "required-check" {
		t.Fatalf("blocked failed hooks = %+v", blocked.Failed)
	}
	if blocked.TurnID == "" {
		t.Fatal("blocked completion carries no turn id")
	}
	snap := c.viewerStackSnapshot(t)
	for _, node := range snap.Nodes {
		if node.Message != nil && node.Message.Final && strings.Contains(node.Message.Content, draft) {
			t.Fatalf("blocked draft was published as an accepted final: %+v", node.Message)
		}
		if node.Message != nil && strings.Contains(node.Message.Content, "Turn failed:") {
			t.Fatalf("blocked completion wrote a failed-turn note: %+v", node.Message)
		}
	}
	if got := markerCount(t, invocations); got != 1 {
		t.Fatalf("required-check invocations after block = %d, want 1", got)
	}

	// A retry before the external condition is fixed stays blocked, re-runs
	// only the failed check and spends no model call.
	failedRetry, err := c.hooks(ctx, acpwire.HooksRequest{Action: "retry", TurnID: blocked.TurnID})
	if err != nil {
		t.Fatalf("retry before fix: %v", err)
	}
	if failedRetry.ErrorCode != "execution" {
		t.Fatalf("retry before fix = %+v, want execution error", failedRetry)
	}
	if failedRetry.BlockedCompletion == nil || !failedRetry.BlockedCompletion.CanRetry {
		t.Fatalf("failed retry lost the blocked completion: %+v", failedRetry.BlockedCompletion)
	}
	if got := markerCount(t, invocations); got != 2 {
		t.Fatalf("required-check invocations after failed retry = %d, want 2 (re-run)", got)
	}
	if n := p.CompletionCount(); n != 1 {
		t.Fatalf("failed retry spent %d additional model calls, want 0", n-1)
	}

	// Fix only the external fixture condition, reconnect a fresh viewer (the
	// restored session still carries the blocked draft), then retry. No model
	// call is spent and the same draft becomes the one final answer.
	if err := os.WriteFile(fixturePath, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.reconnectViewer(t)
	reconnected := c.viewerStackSnapshot(t)
	var restored *acpwire.BlockedCompletion
	for i := range reconnected.Nodes {
		if reconnected.Nodes[i].BlockedCompletion != nil {
			restored = reconnected.Nodes[i].BlockedCompletion
		}
	}
	if restored == nil || restored.Draft != draft || !restored.CanRetry {
		t.Fatalf("reconnected viewer did not restore the blocked draft: %+v", restored)
	}
	reply, err := c.hooks(ctx, acpwire.HooksRequest{Action: "retry", TurnID: blocked.TurnID})
	if err != nil {
		t.Fatalf("retry after fix: %v", err)
	}
	if reply.ErrorCode != "" {
		t.Fatalf("retry after fix failed: %+v", reply)
	}
	if got := markerCount(t, invocations); got != 3 {
		t.Fatalf("required-check invocations after retry = %d, want 3 (re-run)", got)
	}
	if n := p.CompletionCount(); n != 1 {
		t.Fatalf("retry spent %d additional model calls, want 0", n-1)
	}

	snap = c.viewerStackSnapshot(t)
	finalCount := 0
	for _, node := range snap.Nodes {
		if node.BlockedCompletion != nil {
			t.Fatalf("blocked completion remained after an accepted retry: %+v", node.BlockedCompletion)
		}
		if node.Message != nil && node.Message.Final && node.Message.Content == draft {
			finalCount++
		}
	}
	if finalCount != 1 {
		t.Fatalf("accepted final messages for the draft = %d, want 1", finalCount)
	}
	p.AssertNoUnexpectedRequests(t)
}
