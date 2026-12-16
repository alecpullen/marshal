package bridge

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The socket transport (fast restart, R1) runs a host agent or a project child
// the way a container's agent already runs: `marshal acp --listen
// unix://<socket>`, dialled rather than piped. The daemon keeps one private
// record per agent, so a re-executed daemon reconnects to the processes that
// are still running instead of starting new ones.
const (
	// agentSocketDir is the state subdirectory the agents' control sockets
	// live in.
	agentSocketDir = "c"
	// agentRecordDir is the state subdirectory the records live in.
	agentRecordDir = "agents"
)

// agentOrphanAfter is how long a socket-served agent lives on with no
// connection and no work (R1 decision 8). It is passed to the agent as
// --orphan-after, so an agent whose record was lost does not run forever. A test
// that needs a short window passes the flag to the agent it starts; nothing in
// this process shortens it for every agent.
const agentOrphanAfter = 10 * time.Minute

// sweepAgentRecords removes the records and sockets of agents whose process is
// gone, so the records of keys this image never opens do not lie around for
// good (fast restart, R1: "At start-up, a record whose process is gone is
// removed, with its socket").
//
// A record whose process is alive is never touched: that agent is one the new
// daemon reattaches to when it opens that key. An unreadable record names no
// process to keep and is removed where it stands; `Open` would have replaced it
// at its own key's expense, which a key nothing opens never reaches.
func sweepAgentRecords(stateDir string) {
	if stateDir == "" {
		return
	}
	dir := filepath.Join(stateDir, agentRecordDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		// No records yet is the ordinary case for a state directory that has
		// never run a socket-served agent.
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		rec, err := readAgentRecord(path)
		if err != nil {
			// The socket's path is unknown, so only the record can go. Its
			// socket, if one is left, the agent's own orphan window ends.
			_ = os.Remove(path)
			continue
		}
		if processAlive(rec.PID) {
			continue
		}
		if rec.Socket != "" {
			_ = os.Remove(rec.Socket)
		}
		_ = os.Remove(path)
	}
}

// agentRecord is one running socket-served agent, as the daemon remembers it.
// It is the only route back to a process the daemon did not itself start after
// a re-exec: the process ID names the process, the token proves the process is
// the one that record was written for, and the socket is where it answers.
type agentRecord struct {
	// Key names what the agent serves: an agent ID, or a project root.
	Key string `json:"key"`
	// PID is the process that serves the socket.
	PID int `json:"pid"`
	// Token is the secret this process was started with. Only the process
	// holding it answers agent/identity with it.
	Token string `json:"token"`
	// Socket is the control socket's path on the host.
	Socket string `json:"socket"`
	// Marshal is the binary the process runs, and Version is the build that
	// binary reported when it was started.
	Marshal string `json:"marshal"`
	Version string `json:"version"`
	// MarshalDigest is the digest of the marshal binary this process was
	// started from, taken when it started (fast restart, R4 decision 1): a pair
	// names its marshal by digest, so the digest — not the path a deployment
	// may have replaced under it — is what says an agent is still on an older
	// build than the daemon's. It is empty on a record written before the field
	// existed, and the version is what decides then.
	MarshalDigest string `json:"marshalDigest,omitempty"`
	// ControlLevel is the daemon–agent control protocol level the process's
	// build speaks (fast restart, R3): the level the daemon that started it
	// recorded, refreshed from agent/identity whenever the process is
	// reattached. Zero is a build that names none — one started before the
	// levels existed — and the hand-over decision reads zero as "cannot be shown
	// to be drivable", which is the full drain.
	ControlLevel int `json:"controlLevel,omitempty"`
	// StartedAt is when the process was started, for an operator reading the
	// record and for the daemon's own diagnostics.
	StartedAt time.Time `json:"started_at"`
}

// agentSocketPath is <stateDir>/c/<first 16 hex digits of sha256(key)>.sock.
//
// The name is a digest rather than the key's own text for the same reason the
// viewer sockets are: a unix socket path is capped at 104 bytes on macOS
// (sun_path) and a project root is easily longer.
func agentSocketPath(stateDir, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(stateDir, agentSocketDir, hex.EncodeToString(sum[:8])+".sock")
}

// agentRecordPath is <stateDir>/agents/<first 16 hex digits of sha256(key)>.json.
func agentRecordPath(stateDir, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(stateDir, agentRecordDir, hex.EncodeToString(sum[:8])+".json")
}

// socketTransport runs one agent on its own control socket, in its own process
// group, and reconnects to it instead of restarting it when the daemon comes
// back.
type socketTransport struct {
	bin  string
	dir  string
	args []string // the whole argument vector, "acp" first, as processTransport takes it
	env  []string

	// stateDir is the bridge's state root: the socket goes under it, and so
	// does the record.
	stateDir string
	// key names what this agent serves — an agent ID or a project root.
	key string
	// version is the build the agent runs, written into the record.
	version string

	mu  sync.Mutex
	cmd *exec.Cmd
	// conn is the live control connection, nil between generations.
	conn net.Conn
	// lost is closed when this generation's read half observes the agent hang
	// up, so Wait can treat a hangup as a generation boundary while the process
	// keeps running. Replaced on every Open.
	lost chan struct{}
	// record is what this generation wrote, nil before the first Open.
	record *agentRecord
	// reused reports whether this generation reattached to a recorded process
	// rather than starting one, so a caller that must not confuse the two can
	// ask after Open what actually happened.
	reused bool
	// controlLevel is the daemon–agent control protocol level the agent's build
	// speaks (fast restart, R3), recorded with the process at start and refreshed
	// from the process's own agent/identity answer on every reattach.
	controlLevel int

	// dialTimeout overrides how long Open waits for a freshly started agent to
	// bind its socket, and reattachWait overrides the shorter wait for one it
	// reattaches to. Zero means the defaults. Tests inject both.
	dialTimeout  time.Duration
	reattachWait time.Duration
}

// newSocketTransport builds a transport for one agent or project child.
func newSocketTransport(bin, dir string, args, env []string, opts SocketServeOptions) *socketTransport {
	if bin == "" {
		bin = "marshal"
	}
	return &socketTransport{
		bin: bin, dir: dir, args: args, env: env,
		stateDir: opts.StateDir, key: opts.Key, version: opts.Version,
		controlLevel: opts.ControlLevel,
	}
}

// SocketServeOptions is what a Child needs to run its agent on a socket of its
// own (fast restart, R1). It is set on Child rather than passed as a transport
// so the Child's own environment — resolved after it is built — reaches the
// process the transport starts.
type SocketServeOptions struct {
	// StateDir is the bridge's state root.
	StateDir string
	// Key names what the agent serves: its agent ID, or its project root.
	Key string
	// Version is the build the agent runs.
	Version string
	// ControlLevel is the daemon–agent control protocol level the marshal binary
	// this agent is started from speaks (fast restart, R3). The daemon records it
	// with the process, so a *later* daemon deciding a hand-over can tell what it
	// is reattaching to without running that build again; a reattach refreshes it
	// from the process's own agent/identity answer.
	//
	// It is the daemon's own level because a pair's marshal and webbridge are one
	// build. An agent a daemon did not start here — a container image's — has no
	// record, and reports none rather than inheriting this.
	ControlLevel int
}

// socketPath is the control socket's host-side path.
func (s *socketTransport) socketPath() string {
	return agentSocketPath(s.stateDir, s.key)
}

// recordPath is the record's path.
func (s *socketTransport) recordPath() string {
	return agentRecordPath(s.stateDir, s.key)
}

// dialWait is how long Open waits for a freshly started agent to bind.
func (s *socketTransport) dialWait() time.Duration {
	if s.dialTimeout > 0 {
		return s.dialTimeout
	}
	return defaultDialTimeout
}

// reattachDialWait is how long Open waits for an agent it is reattaching to. It
// is shorter than the fresh-start wait because an agent that is still running
// has already bound its socket: a slow dial means it is gone, not still
// starting.
func (s *socketTransport) reattachDialWait() time.Duration {
	if s.reattachWait > 0 {
		return s.reattachWait
	}
	return reattachDialTimeout
}

// Open reconnects to the agent the record names when it is still running and
// still answers with the recorded token, and otherwise starts a new one.
func (s *socketTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	conn, buffered, rec, err := s.reattach()
	if err != nil {
		return nil, nil, nil, err
	}
	if conn != nil {
		return s.streams(conn, buffered, rec, nil)
	}
	return s.start()
}

// streams wires one live connection into the three streams Child reads and
// writes, recording which generation it is. buffered, when non-nil, is where
// frames are read from: a reattach handshake's reader, which yields every frame
// the handshake read past — including an ask the agent re-sent (fast restart, R2
// decision 1).
func (s *socketTransport) streams(conn net.Conn, buffered io.Reader, rec *agentRecord, cmd *exec.Cmd) (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	lost := make(chan struct{})
	s.mu.Lock()
	s.cmd, s.conn, s.lost, s.record, s.reused = cmd, conn, lost, rec, cmd == nil
	s.mu.Unlock()
	var src io.Reader
	if buffered != nil {
		src = buffered
	}
	return writeHalf{conn}, &readHalf{c: conn, src: src, lost: lost}, io.NopCloser(emptyReader{}), nil
}

// reusedProcess reports whether this generation reattached to a recorded
// process instead of starting one. It is how a caller that must not claim an
// outcome for a killed turn tells "the agent answered" from "a fresh process now
// stands in for it", which the record alone cannot: a process ID answers alive
// for an unreaped zombie.
func (s *socketTransport) reusedProcess() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reused
}

// signalTarget reports whether a record still names the process a stop may
// signal: it is alive, and it is still its own process group leader, which is
// what makes -PID the group that stop must reach. A PID reused after the agent
// died answers one of those false, so a stop never signals a stranger's group.
func signalTarget(rec agentRecord) bool {
	if !processAlive(rec.PID) {
		return false
	}
	return processGroupOf(rec.PID) == rec.PID
}

// reattach returns the connection to a still-running recorded agent, or nil
// when there is none to trust. The record's process must be alive, the socket's
// peer must be that process, and agent/identity must answer with its token; any
// disagreement removes the record and its socket and reports nil, so Open
// starts a fresh process instead of driving the wrong one.
//
// A live process that does not answer is different from a record that is wrong:
// it proves nothing about the record, so its socket is left alone and the error
// is returned. Unlinking it would strand an agent that may still answer, and
// starting a second one on the same path would give the daemon two. A recorded
// process that is alive while nothing listens on its path is the other case: the
// id was reused, so the record is stale like any other.
func (s *socketTransport) reattach() (net.Conn, io.Reader, *agentRecord, error) {
	rec, err := readAgentRecord(s.recordPath())
	if err != nil {
		return nil, nil, nil, nil
	}
	if !processAlive(rec.PID) {
		s.removeRecord(rec)
		return nil, nil, nil, nil
	}
	conn, err := dialAgentSocket(rec.Socket, s.reattachDialWait())
	if err != nil && !notListening(err) {
		// A running agent has already bound its socket, so the short reattach
		// wait is normally enough. A dial that did not answer may be an agent
		// busy with another client: give it the fresh-start wait once before
		// concluding anything.
		conn, err = dialAgentSocket(rec.Socket, s.dialWait())
	}
	if err != nil {
		if notListening(err) {
			// Nothing is listening on the recorded path: the socket is gone, or
			// it is there and refuses every connection because the process that
			// bound it has gone and its id was reused. Either way there is
			// nothing to reattach to, so the record is stale. Replacing it is
			// what keeps a killed agent that unlinked nothing from stalling
			// every later start on that path.
			s.removeRecord(rec)
			return nil, nil, nil, nil
		}
		return nil, nil, nil, fmt.Errorf("bridge: dial agent socket %s: %w", rec.Socket, err)
	}
	// The kernel's answer, not the record's: a socket another process bound
	// after the recorded one died names a different peer.
	pid, err := peerPID(conn)
	if err != nil || pid != rec.PID {
		_ = conn.Close()
		s.removeRecord(rec)
		return nil, nil, nil, nil
	}
	// The token is the second half of the same proof: only the process that
	// was started with it answers with it. The control level the process reports
	// is the third thing this handshake is for (fast restart, R3): it is the
	// running build's own claim, which is what a later hand-over decision has to
	// compare, and it is written back to the record so the answer survives this
	// connection.
	//
	// buffered is where the connection's frames must be read from: it is the
	// handshake's own reader, which holds every frame the handshake read past —
	// including the ask a reattached agent re-sent on this connection (fast
	// restart, R2 decision 1).
	token, _, level, buffered, err := askAgentIdentity(conn, rec.PID)
	if err != nil {
		// The peer is the recorded process, so the record is not wrong; the
		// agent did not answer in time. Leave the record where it is.
		_ = conn.Close()
		return nil, nil, nil, fmt.Errorf("bridge: agent/identity over %s: %w", rec.Socket, err)
	}
	if token != rec.Token {
		_ = conn.Close()
		s.removeRecord(rec)
		return nil, nil, nil, nil
	}
	if level != rec.ControlLevel {
		// The process is the one recorded and it says it speaks another level:
		// the record's is stale (a build replaced under it, or one written by a
		// daemon that could not ask). The process's own answer wins.
		rec.ControlLevel = level
		if err := writeAgentRecord(s.recordPath(), rec); err != nil {
			// An unwritten record is a record that misdescribes a live agent, so
			// it is refused rather than driven: the next attempt reattaches and
			// tries again.
			_ = conn.Close()
			return nil, nil, nil, fmt.Errorf("bridge: record the agent's control level: %w", err)
		}
	}
	return conn, buffered, &rec, nil
}

// start launches a fresh agent in its own process group, records it, and dials
// its socket.
func (s *socketTransport) start() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	socket := s.socketPath()
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return nil, nil, nil, fmt.Errorf("bridge: create agent socket dir: %w", err)
	}
	// A socket left by a previous generation would be dialled instead of the
	// new process's.
	_ = os.Remove(socket)

	token, err := newAgentToken()
	if err != nil {
		return nil, nil, nil, err
	}

	args := append([]string(nil), s.args...)
	args = append(args,
		"--listen", "unix://"+socket,
		"--orphan-after", agentOrphanAfter.String(),
	)
	cmd := exec.Command(s.bin, args...)
	if s.dir != "" {
		cmd.Dir = s.dir
	}
	env := s.env
	if env == nil {
		env = os.Environ()
	}
	// The token is this process's only proof of identity, and the variable is
	// read once and removed by the agent before any runner starts, so nothing
	// it spawns inherits it.
	cmd.Env = append(append([]string(nil), env...), agentTokenEnv+"="+token)
	// Stderr is inherited rather than piped: a pipe is held by the daemon and
	// dies with a re-exec, and a write to a broken pipe on fd 2 kills the
	// process. Inherited, the agent's diagnostics land in the daemon's own log
	// and survive the swap.
	cmd.Stderr = os.Stderr
	setProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		return nil, nil, nil, fmt.Errorf("bridge: start agent: %w", err)
	}

	rec := agentRecord{
		Key:          s.key,
		PID:          cmd.Process.Pid,
		Token:        token,
		Socket:       socket,
		Marshal:      s.bin,
		Version:      s.version,
		ControlLevel: s.controlLevel,
		// What says this agent is on an older build than the daemon's once a
		// deployment replaces the path it was started from (fast restart, R4
		// decision 1). A digest that cannot be taken is left empty, and the
		// version is what decides the roll then.
		MarshalDigest: digestOrEmpty(s.bin),
		StartedAt:     time.Now(),
	}
	if err := writeAgentRecord(s.recordPath(), rec); err != nil {
		// The agent is running and unrecorded; it must not be left behind.
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return nil, nil, nil, err
	}

	conn, err := dialAgentSocket(socket, s.dialWait())
	if err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		s.removeRecord(rec)
		return nil, nil, nil, err
	}
	return s.streams(conn, nil, &rec, cmd)
}

// Wait blocks until this generation's process exits or the agent hangs up on
// the control connection.
//
// A hangup is a generation boundary even though the process lives on — the
// agent closes an idle connection, exactly as a container's does — so returning
// here lets Child.supervise reattach to the still-running agent rather than
// waiting forever on a process nothing is talking to.
//
// A process this daemon image started is its child, and a re-exec keeps the
// process ID, so an agent started by an earlier image is still waited on by
// process ID. An agent another daemon process started (after a service-manager
// restart) is not a child of ours: wait4 answers ECHILD and it is polled
// instead.
func (s *socketTransport) Wait() error {
	s.mu.Lock()
	cmd, rec, lost := s.cmd, s.record, s.lost
	s.mu.Unlock()

	if cmd == nil && lost == nil {
		return nil
	}

	exited := make(chan error, 1)
	go func() {
		if cmd != nil {
			exited <- cmd.Wait()
			return
		}
		pid := 0
		if rec != nil {
			pid = rec.PID
		}
		exited <- waitForProcess(pid)
	}()

	if lost == nil {
		err := <-exited
		s.reapRecord(rec)
		return err
	}
	select {
	case err := <-exited:
		s.reapRecord(rec)
		return err
	case <-lost:
		return errLostConn
	}
}

// reapRecord removes the record and socket of a generation whose process has
// exited, so a later Open starts a fresh agent rather than chasing a stale
// path.
func (s *socketTransport) reapRecord(rec *agentRecord) {
	if rec == nil {
		return
	}
	s.mu.Lock()
	current := s.record == rec
	s.mu.Unlock()
	if current {
		s.removeRecord(*rec)
	}
}

// Signal delivers sig to the agent's whole process group, so a stop reaches
// anything the agent itself started, then drops the control connection and
// removes the record.
//
// Every caller of Signal is ending this generation — Stop, a confirmed stop, a
// Recycle — so the record must not outlive it: a record naming a process nothing
// meant to keep is exactly what a later Open would chase. Detach is the one
// release that keeps it (fast restart, R1 decision 5).
func (s *socketTransport) Signal(sig os.Signal) error {
	s.mu.Lock()
	rec, conn := s.record, s.conn
	s.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	if rec == nil {
		return nil
	}
	if !signalTarget(*rec) {
		// The process behind the record is gone, or its id now names something
		// that never was the agent's group. Nothing to signal; the record goes
		// as any other stop removes it.
		s.removeRecord(*rec)
		return nil
	}
	err := signalProcessGroup(rec.PID, sig)
	s.removeRecord(*rec)
	return err
}

// Kill force-terminates the agent's process group and removes the record and
// socket (R1 decisions 4 and 5).
func (s *socketTransport) Kill() error {
	s.mu.Lock()
	rec := s.record
	s.mu.Unlock()
	if rec == nil {
		return nil
	}
	if !signalTarget(*rec) {
		s.removeRecord(*rec)
		return nil
	}
	err := killProcessGroup(rec.PID)
	s.removeRecord(*rec)
	return err
}

// Detach drops the control connection and leaves the process and its record
// where they are, so a re-executed daemon reattaches instead of starting a
// duplicate (R1 decision 5).
func (s *socketTransport) Detach() error {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}

// removeRecord deletes the record and its socket, best-effort: neither is
// worth failing a stop over, and a leftover path is cleaned up by the next
// start.
func (s *socketTransport) removeRecord(rec agentRecord) {
	if rec.Socket != "" {
		_ = os.Remove(rec.Socket)
	}
	_ = os.Remove(s.recordPath())
}

// agentTokenEnv names the variable the token travels in. It is a literal
// because everything under web/ is standard-library only and so may not import
// the agent's package that declares it; the agent-side test pins the name.
const agentTokenEnv = "MARSHAL_AGENT_TOKEN"

// agentIdentityResult is what agent/identity answers with.
type agentIdentityResult struct {
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// identityCallID is the JSON-RPC id the reattach handshake uses. Nothing else
// is in flight on this connection when it is sent: the bridge has not started
// its own reader yet.
const identityCallID = 1

// askAgentIdentity sends agent/identity over conn and returns the token it
// answered with. The process's own PID is returned beside it so a caller can
// check both halves of the proof.
//
// Frames the agent emits unprompted — a running turn's session/update
// notifications, or the approval or question it held — are not this call's
// answer, so it reads past them. They are *kept*, not dropped: a reattached
// agent re-sends its held ask the moment the connection attaches, which can be
// before this request is answered, and an ask that is swallowed here is never
// repeated. They are replayed to the read loop ahead of the rest of the
// connection, so an ask held across a hand-over is still offered on the new
// process (fast restart, R2 decision 1 and R3).
//
// The reader is returned rather than discarded for the same reason: a scanner
// throws its read-ahead away with itself.
func askAgentIdentity(conn net.Conn, wantPID int) (token string, pid int, controlLevel int, rest io.Reader, err error) {
	if err := conn.SetDeadline(time.Now().Add(reattachDialTimeout)); err != nil {
		return "", 0, 0, nil, err
	}
	defer func() { _ = conn.SetDeadline(time.Time{}) }()

	request := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"agent/identity"}`, identityCallID)
	if _, err := io.WriteString(conn, request+"\n"); err != nil {
		return "", 0, 0, nil, err
	}
	br := bufio.NewReaderSize(conn, 64<<10)
	// kept is every frame read here that was not this call's answer, in the
	// order it arrived. It is handed back ahead of the connection, so a held
	// ask the agent re-sent on this connection reaches the read loop that
	// brokers it instead of being swallowed by the handshake.
	var kept bytes.Buffer
	for {
		line, readErr := br.ReadBytes('\n')
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return "", 0, 0, nil, errors.New("bridge: the agent hung up before answering agent/identity")
			}
			return "", 0, 0, nil, readErr
		}
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result *struct {
				Token        string `json:"token"`
				PID          int    `json:"pid"`
				ControlLevel int    `json:"controlLevel"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &frame); err != nil {
			kept.Write(line)
			continue
		}
		if frame.Method != "" || len(frame.ID) == 0 {
			// A notification or a child-initiated request: not our answer, but
			// it belongs to the connection, so it is replayed rather than
			// dropped. The held question or approval a reattached agent
			// re-sends arrives exactly here.
			kept.Write(line)
			continue
		}
		if string(frame.ID) != fmt.Sprintf("%d", identityCallID) {
			kept.Write(line)
			continue
		}
		if frame.Error != nil {
			return "", 0, 0, nil, errors.New(frame.Error.Message)
		}
		if frame.Result == nil {
			return "", 0, 0, nil, errors.New("bridge: agent/identity answered without a result")
		}
		if wantPID != 0 && frame.Result.PID != wantPID {
			return "", frame.Result.PID, 0, nil, fmt.Errorf("bridge: agent/identity names process %d, want %d", frame.Result.PID, wantPID)
		}
		return frame.Result.Token, frame.Result.PID, frame.Result.ControlLevel, keptThen(br, &kept), nil
	}
}

// keptThen returns a reader that yields the frames the identity handshake read
// past and kept, then the rest of the connection. Reading the kept frames first
// preserves arrival order, which is what makes a replayed request answerable:
// its id is the one the agent is waiting on, and the read loop writes the answer
// back under it.
func keptThen(br *bufio.Reader, kept *bytes.Buffer) io.Reader {
	if kept.Len() == 0 {
		return br
	}
	return io.MultiReader(bytes.NewReader(kept.Bytes()), br)
}

// dialAgentSocket polls until the agent binds its socket or the timeout
// expires. A freshly started agent has not yet listened.
func dialAgentSocket(path string, wait time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(wait)
	for {
		conn, err := net.Dial("unix", path)
		if err == nil {
			return conn, nil
		}
		// A missing socket may yet appear, because the agent is still binding
		// it. One that refuses every connection will not, so waiting on it only
		// stalls the caller.
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("bridge: dial agent socket %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("bridge: dial agent socket %s: %w", path, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// newAgentToken returns a fresh identity token: 32 hex characters of
// cryptographic randomness.
func newAgentToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("bridge: generate agent token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// readAgentRecord reads one agent's record. A missing or unreadable record is
// reported as an error, which callers treat as "no agent to reattach to".
func readAgentRecord(path string) (agentRecord, error) {
	var rec agentRecord
	data, err := os.ReadFile(path)
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, fmt.Errorf("bridge: decode agent record %s: %w", path, err)
	}
	if rec.PID <= 0 || rec.Socket == "" {
		return rec, fmt.Errorf("bridge: agent record %s names no process", path)
	}
	return rec, nil
}

// writeAgentRecord writes one record atomically, 0600 in a 0700 directory, so
// a reader never sees a half-written file and no one else may read the token.
func writeAgentRecord(path string, rec agentRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("bridge: encode agent record: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("bridge: create agent record dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".record-*")
	if err != nil {
		return fmt.Errorf("bridge: create agent record: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("bridge: restrict agent record: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("bridge: write agent record: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("bridge: write agent record: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("bridge: install agent record: %w", err)
	}
	return nil
}
