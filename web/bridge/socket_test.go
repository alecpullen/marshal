package bridge

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The socket transport (fast restart, R1) is tested against a real process: the
// test binary re-executed as the fake agent, serving JSON-RPC over the unix
// socket the transport names.

// helperListenAddr is the --listen address the fake agent was started with, ""
// when it is the stdio helper instead.
func helperListenAddr() string {
	for i := 0; i < len(os.Args); i++ {
		switch {
		case os.Args[i] == "--listen" && i+1 < len(os.Args):
			return os.Args[i+1]
		case strings.HasPrefix(os.Args[i], "--listen="):
			return strings.TrimPrefix(os.Args[i], "--listen=")
		}
	}
	return ""
}

// runHelperListener is the fake socket-served agent: it binds the socket, answers
// agent/identity with the token it was started with, and echoes every other
// request's method the way the stdio helper does. Sessions belong to the process,
// not the connection, so it accepts again after a hangup — which is what a
// reattach dials into.
func runHelperListener(addr string) {
	network, path, err := parseHelperListen(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper listener:", err)
		os.Exit(1)
	}
	ln, err := net.Listen(network, path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper listener:", err)
		os.Exit(1)
	}
	defer ln.Close()
	// The real listening agent restricts its socket to the owner (listenUnix
	// chmods 0600); the fake must match, or a test reading the mode would be
	// testing the helper rather than the transport.
	if network == "unix" {
		if err := os.Chmod(path, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "helper listener:", err)
			os.Exit(1)
		}
	}

	// A grandchild in this process's group, so a test can prove a kill reaches
	// the whole group rather than the agent process alone.
	if file := os.Getenv("HELPER_GRANDCHILD_FILE"); file != "" {
		child := exec.Command("sleep", "300")
		if err := child.Start(); err == nil {
			_ = os.WriteFile(file, []byte(strconv.Itoa(child.Process.Pid)), 0o600)
			go func() { _, _ = child.Process.Wait() }()
		}
	}

	token := os.Getenv(agentTokenEnv)
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		serveHelperSocketConn(conn, token)
		_ = conn.Close()
	}
}

// serveHelperSocketConn serves one control connection until it closes. It is
// sequential, like the real agent's accept loop.
func serveHelperSocketConn(conn net.Conn, token string) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 4096), maxFrameBytes)
	enc := json.NewEncoder(conn)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification
		}
		if req.Method == "agent/identity" {
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"token": token, "pid": os.Getpid()},
			})
			continue
		}
		if req.Method == "initialize" {
			// A well-formed handshake, so a fleet-level test can bring a project
			// child up against the fake agent.
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion":     1,
					"agentInfo":           map[string]any{"name": "marshal", "title": "Marshal", "version": "test"},
					"agentCapabilities":   map[string]any{},
					"sessionCapabilities": map[string]any{},
				},
			})
			continue
		}
		if req.Method == "project/state" {
			// A project child's own answer: current, so a fleet-level test can
			// let the daemon's build check be what decides a restart.
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"version": "test"},
			})
			continue
		}
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  req.Method,
		})
	}
}

// parseHelperListen splits a listen address the way marshal acp does.
func parseHelperListen(addr string) (network, path string, err error) {
	switch {
	case strings.HasPrefix(addr, "unix://"):
		return "unix", strings.TrimPrefix(addr, "unix://"), nil
	case strings.HasPrefix(addr, "tcp://"):
		return "tcp", strings.TrimPrefix(addr, "tcp://"), nil
	}
	return "", "", fmt.Errorf("unsupported listen address %q", addr)
}

// socketAgentEnv is the environment a fake socket-served agent runs with: the
// helper marker, plus the real environment so the process can resolve commands
// it starts.
func socketAgentEnv(t *testing.T, extra ...string) []string {
	t.Helper()
	env := append(os.Environ(), helperEnv+"=1")
	return append(env, extra...)
}

// startSocketAgent builds a transport for a fake agent under dir and opens it.
// The agent and anything it started are killed when the test ends.
func startSocketAgent(t *testing.T, dir, key string, env ...string) *socketTransport {
	t.Helper()
	tr := &socketTransport{
		bin:          os.Args[0],
		args:         []string{"acp"},
		env:          socketAgentEnv(t, env...),
		stateDir:     dir,
		key:          key,
		version:      "test",
		dialTimeout:  5 * time.Second,
		reattachWait: time.Second,
	}
	t.Cleanup(func() {
		if rec, err := readAgentRecord(tr.recordPath()); err == nil {
			_ = killProcessGroup(rec.PID)
			_ = os.Remove(rec.Socket)
			_ = os.Remove(tr.recordPath())
		}
		if tr != nil {
			_ = tr.Kill()
		}
	})
	return tr
}

// echoOver sends one request through a transport's streams and returns the
// result, proving the connection is a working control channel.
func echoOver(t *testing.T, stdin io.WriteCloser, stdout io.ReadCloser, method string) string {
	t.Helper()
	type request struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
	}
	body, err := json.Marshal(request{JSONRPC: "2.0", ID: 1, Method: method})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	if _, err := stdin.Write(append(body, '\n')); err != nil {
		t.Fatalf("write request: %v", err)
	}
	line, err := bufio.NewReader(stdout).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read answer: %v", err)
	}
	var answer struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(line, &answer); err != nil {
		t.Fatalf("decode answer %q: %v", line, err)
	}
	return answer.Result
}

// TestIdentityHandshakeKeepsTheFramesItReadsPast is the fifth defect the
// hand-over rehearsal found, pinned on its own (fast restart, R2 decision 1 and
// R3). A reattached agent re-sends the approval or question it held the moment
// the control connection attaches, so that frame can arrive before the identity
// answer. The handshake reads past it — and used to throw it away, which left the
// turn parked on a question nothing ever asked again. Every frame it reads past
// must reach the caller's reader, in arrival order.
func TestIdentityHandshakeKeepsTheFramesItReadsPast(t *testing.T) {
	client, agent := net.Pipe()
	defer client.Close()
	defer agent.Close()

	const held = `{"jsonrpc":"2.0","id":77,"method":"session/request_question","params":{"sessionId":"s1","questionId":"q1"}}`

	go func() {
		// Answer the identity request only after sending the ask the agent is
		// holding, which is the race this pins: the ask is on the wire first.
		reader := bufio.NewReader(agent)
		if _, err := reader.ReadBytes('\n'); err != nil {
			return
		}
		if _, err := io.WriteString(agent, held+"\n"); err != nil {
			return
		}
		_, _ = fmt.Fprintf(agent,
			`{"jsonrpc":"2.0","id":%d,"result":{"token":"tok","pid":0}}`+"\n", identityCallID)
	}()

	token, _, _, rest, err := askAgentIdentity(client, 0)
	if err != nil {
		t.Fatalf("askAgentIdentity: %v", err)
	}
	if token != "tok" {
		t.Fatalf("token = %q, want tok", token)
	}
	if rest == nil {
		t.Fatal("the handshake returned no reader")
	}
	frame, err := bufio.NewReader(rest).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read the frame the handshake read past: %v", err)
	}
	if got := strings.TrimSuffix(string(frame), "\n"); got != held {
		t.Fatalf("the frame the handshake read past is\n%s\nwant\n%s", got, held)
	}
}

// TestSocketTransportStartsAndServesOverItsSocket pins R1 decision 1: a host
// agent runs `marshal acp --listen unix://…` in its own process group, and the
// daemon talks to it over that socket rather than a pipe. The record is written
// private, and names the process that serves it.
func TestSocketTransportStartsAndServesOverItsSocket(t *testing.T) {
	dir := t.TempDir()
	tr := startSocketAgent(t, dir, "agent-1")

	stdin, stdout, _, err := tr.Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := echoOver(t, stdin, stdout, "test/echo"); got != "test/echo" {
		t.Fatalf("echo = %q, want test/echo", got)
	}

	rec, err := readAgentRecord(tr.recordPath())
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	if rec.Key != "agent-1" || rec.PID <= 0 || rec.Token == "" {
		t.Fatalf("record = %+v, want a key, a process and a token", rec)
	}
	if rec.Socket != tr.socketPath() {
		t.Fatalf("record socket = %q, want %q", rec.Socket, tr.socketPath())
	}
	if !processAlive(rec.PID) {
		t.Fatalf("the recorded process %d is not alive", rec.PID)
	}

	// The record is private: it holds the token a reattach is checked against.
	info, err := os.Stat(tr.recordPath())
	if err != nil {
		t.Fatalf("stat the record: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("record mode = %o, want 600", perm)
	}
	if info, err := os.Stat(tr.socketPath()); err != nil {
		t.Fatalf("stat the socket: %v", err)
	} else if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("socket mode = %o, want only the owner to reach it", perm)
	}

	// Its own process group: a signal to the daemon's group does not reach it.
	if pgid := processGroupOf(rec.PID); pgid != rec.PID {
		t.Fatalf("process group = %d, want its own group %d", pgid, rec.PID)
	}
}

// TestSocketTransportReattachesToARecordedAgent pins R1 decisions 4 and 5: a
// detached agent keeps running and its record stays, and the next Open reconnects
// to that process instead of starting a duplicate.
func TestSocketTransportReattachesToARecordedAgent(t *testing.T) {
	dir := t.TempDir()
	first := startSocketAgent(t, dir, "agent-1")
	_, _, _, err := first.Open()
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	rec, err := readAgentRecord(first.recordPath())
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	if err := first.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}

	// A second transport over the same state and key is a new daemon image
	// finding the agent it left running.
	second := startSocketAgent(t, dir, "agent-1")
	stdin, stdout, _, err := second.Open()
	if err != nil {
		t.Fatalf("reattach: %v", err)
	}
	if got := echoOver(t, stdin, stdout, "test/after-reattach"); got != "test/after-reattach" {
		t.Fatalf("echo after reattach = %q, want test/after-reattach", got)
	}

	// Nothing new was started: the record still names the same process, and that
	// process is the one answering.
	after, err := readAgentRecord(second.recordPath())
	if err != nil {
		t.Fatalf("read the record after reattach: %v", err)
	}
	if after.PID != rec.PID {
		t.Fatalf("reattach started process %d, want the recorded %d", after.PID, rec.PID)
	}
	if after.Token != rec.Token {
		t.Fatalf("reattach rewrote the token; it must reuse the record's")
	}
	if alive := processAlive(rec.PID); !alive {
		t.Fatalf("the recorded process %d is gone after reattach", rec.PID)
	}
}

// TestReattachRefusesAWrongToken pins the second half of R1 decision 4: a socket
// whose agent answers with a different token is not the agent the record names,
// so it is refused and a fresh process is started.
func TestReattachRefusesAWrongToken(t *testing.T) {
	dir := t.TempDir()
	first := startSocketAgent(t, dir, "agent-1")
	_, _, _, err := first.Open()
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	rec, err := readAgentRecord(first.recordPath())
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	if err := first.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}

	// The record survives, but its token no longer matches what the running
	// process answers with.
	wrong := rec
	wrong.Token = "not-the-token-the-agent-was-started-with"
	if err := writeAgentRecord(first.recordPath(), wrong); err != nil {
		t.Fatalf("rewrite the record: %v", err)
	}

	second := startSocketAgent(t, dir, "agent-1")
	if _, _, _, err := second.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	after, err := readAgentRecord(second.recordPath())
	if err != nil {
		t.Fatalf("read the record after the refused reattach: %v", err)
	}
	if after.PID == rec.PID {
		t.Fatalf("the transport reused process %d, want a fresh one on a wrong token", rec.PID)
	}
	if after.Token == wrong.Token {
		t.Fatalf("the fresh process kept the wrong token")
	}
}

// TestReattachRefusesADeadProcess pins the first half of R1 decision 4: a record
// whose process is gone is not reattached to.
func TestReattachRefusesADeadProcess(t *testing.T) {
	dir := t.TempDir()
	tr := startSocketAgent(t, dir, "agent-1")

	// A process that has certainly exited, reaped here so its id is free.
	dead := exec.Command("sleep", "0")
	if err := dead.Run(); err != nil {
		t.Fatalf("run the short-lived process: %v", err)
	}
	deadPID := dead.Process.Pid
	if err := writeAgentRecord(tr.recordPath(), agentRecord{
		Key: "agent-1", PID: deadPID, Token: "t", Socket: tr.socketPath(),
	}); err != nil {
		t.Fatalf("write the dead record: %v", err)
	}

	if conn, _, _, err := tr.reattach(); err != nil || conn != nil {
		t.Fatalf("reattach = %v, %v; want no connection to process %d, which has exited", conn, err, deadPID)
	}

	// Open starts a fresh agent instead, and records that one.
	if _, _, _, err := tr.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	after, err := readAgentRecord(tr.recordPath())
	if err != nil {
		t.Fatalf("read the record after Open: %v", err)
	}
	if after.PID == deadPID || !processAlive(after.PID) {
		t.Fatalf("record PID = %d, want a fresh live process (the dead one was %d)", after.PID, deadPID)
	}
}

// TestRecordWithADeadProcessIsRemovedWithItsSocket pins R1's no-orphans rule: a
// record whose process is gone is cleaned up with its socket, so nothing later
// dials a stale path.
func TestRecordWithADeadProcessIsRemovedWithItsSocket(t *testing.T) {
	dir := t.TempDir()
	tr := startSocketAgent(t, dir, "agent-1")

	// A socket file at the record's path, standing for a leftover binding.
	if err := os.MkdirAll(dir+"/"+agentSocketDir, 0o700); err != nil {
		t.Fatalf("create the socket dir: %v", err)
	}
	if err := os.WriteFile(tr.socketPath(), nil, 0o600); err != nil {
		t.Fatalf("write the stale socket: %v", err)
	}
	dead := exec.Command("sleep", "0")
	if err := dead.Run(); err != nil {
		t.Fatalf("run the short-lived process: %v", err)
	}
	if err := writeAgentRecord(tr.recordPath(), agentRecord{
		Key: "agent-1", PID: dead.Process.Pid, Token: "t", Socket: tr.socketPath(),
	}); err != nil {
		t.Fatalf("write the dead record: %v", err)
	}

	if conn, _, _, err := tr.reattach(); err != nil || conn != nil {
		t.Fatalf("reattach = %v, %v; want no connection to a dead process", conn, err)
	}
	if _, err := os.Stat(tr.recordPath()); !os.IsNotExist(err) {
		t.Fatalf("the record outlived its dead process (stat: %v)", err)
	}
	if _, err := os.Stat(tr.socketPath()); !os.IsNotExist(err) {
		t.Fatalf("the socket outlived its dead process (stat: %v)", err)
	}
}

// TestRecordWithALivePIDAndNothingListeningIsRemoved pins the other half of the
// stale-record rule: a process id can be reused, so a live recorded process
// proves nothing when the path it names refuses every connection. Left in
// place, the record would stall every later start on that path behind a dial
// that can never succeed.
func TestRecordWithALivePIDAndNothingListeningIsRemoved(t *testing.T) {
	dir := t.TempDir()
	tr := startSocketAgent(t, dir, "agent-1")

	// A socket file nothing listens on, the way an agent killed without
	// unlinking its socket leaves one behind.
	if err := os.MkdirAll(dir+"/"+agentSocketDir, 0o700); err != nil {
		t.Fatalf("create the socket dir: %v", err)
	}
	l, err := net.Listen("unix", tr.socketPath())
	if err != nil {
		t.Fatalf("bind the stale socket: %v", err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := l.Close(); err != nil {
		t.Fatalf("close the stale listener: %v", err)
	}

	// A process that is certainly alive — this one — standing in for a process
	// that took over the recorded id.
	if err := writeAgentRecord(tr.recordPath(), agentRecord{
		Key: "agent-1", PID: os.Getpid(), Token: "t", Socket: tr.socketPath(),
	}); err != nil {
		t.Fatalf("write the record: %v", err)
	}

	if conn, _, _, err := tr.reattach(); err != nil || conn != nil {
		t.Fatalf("reattach = %v, %v; want no connection when nothing listens on the path", conn, err)
	}
	if _, err := os.Stat(tr.recordPath()); !os.IsNotExist(err) {
		t.Fatalf("the record outlived the socket nothing listens on (stat: %v)", err)
	}
	if _, err := os.Stat(tr.socketPath()); !os.IsNotExist(err) {
		t.Fatalf("the stale socket was not removed with its record (stat: %v)", err)
	}
}

// TestKillEndsTheProcessGroupAndRemovesTheRecord pins R1 decision 5: a kill ends
// the agent and anything it started, and takes the record and socket with it, so
// nothing reattaches to a process the daemon chose to end.
func TestKillEndsTheProcessGroupAndRemovesTheRecord(t *testing.T) {
	dir := t.TempDir()
	grandchildFile := dir + "/grandchild.pid"
	tr := startSocketAgent(t, dir, "agent-1", "HELPER_GRANDCHILD_FILE="+grandchildFile)
	_, _, _, err := tr.Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rec, err := readAgentRecord(tr.recordPath())
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}

	// The grandchild shares the agent's group, so it is what tells a group kill
	// from a kill of one process.
	var grandchild int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		data, err := os.ReadFile(grandchildFile)
		if err == nil {
			grandchild, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			if grandchild > 0 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if grandchild <= 0 {
		t.Fatalf("the fake agent started no grandchild to prove the group kill")
	}
	if pgid := processGroupOf(grandchild); pgid != rec.PID {
		t.Fatalf("grandchild group = %d, want the agent's %d", pgid, rec.PID)
	}

	// The transport's own waiter reaps the process, as Child.supervise does in
	// production; without it the killed agent stays a zombie and is still
	// "alive" to a kill-0 probe.
	waited := make(chan struct{})
	go func() {
		defer close(waited)
		_ = tr.Wait()
	}()

	if err := tr.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("the transport's Wait did not return after the kill")
	}
	waitNotAlive(t, rec.PID)
	waitNotAlive(t, grandchild)

	if _, err := os.Stat(tr.recordPath()); !os.IsNotExist(err) {
		t.Fatalf("the record outlived the kill (stat: %v)", err)
	}
	if _, err := os.Stat(tr.socketPath()); !os.IsNotExist(err) {
		t.Fatalf("the socket outlived the kill (stat: %v)", err)
	}
}

// TestSocketTransportDetachLeavesTheRecord is the other side of the kill: a
// detach is not an end, so the process and its record both survive it.
func TestSocketTransportDetachLeavesTheRecord(t *testing.T) {
	dir := t.TempDir()
	tr := startSocketAgent(t, dir, "agent-1")
	_, _, _, err := tr.Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rec, err := readAgentRecord(tr.recordPath())
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	if _, err := os.Stat(tr.recordPath()); err != nil {
		t.Fatalf("Detach removed the record: %v", err)
	}
	if !processAlive(rec.PID) {
		t.Fatalf("Detach ended process %d", rec.PID)
	}
}

// waitNotAlive waits for pid to exit, so a signal that is delivered
// asynchronously does not race the assertion.
func waitNotAlive(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !processAlive(pid) {
			return
		}
	}
	t.Fatalf("process %d is still alive", pid)
}
