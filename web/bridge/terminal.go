package bridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// maxTerminalsPerOwner caps concurrent terminals per agent.
	maxTerminalsPerOwner = 2
	// maxTerminalInput is the largest single input body, decoded.
	maxTerminalInput = 64 << 10
	// terminalChunk is the largest output chunk streamed in one event.
	terminalChunk = 32 << 10
	// terminalIdleRelease is how long a held agent waits without input
	// before the terminal hands it back.
	terminalIdleRelease = 2 * time.Minute
	// terminalIdleTick is how often idle terminals are checked.
	terminalIdleTick = 15 * time.Second
	// terminalHoldTimeout bounds one hold call to the agent.
	terminalHoldTimeout = 10 * time.Second
	// terminalHoldBackoff is how long typing waits before trying a failed
	// hold again.
	terminalHoldBackoff = 30 * time.Second
)

// defaultReleaseRetryDelays are the waits before each further attempt to hand an
// agent back after the final release failed, so an agent that was briefly
// unreachable is not left held.
var defaultReleaseRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}

// ErrTooManyTerminals is returned when an owner already has the maximum
// number of open terminals. It maps to 429.
var ErrTooManyTerminals = errors.New("bridge: too many terminals open for this agent")

// ErrUnknownTerminal is returned for a terminal id that is not open.
var ErrUnknownTerminal = errors.New("bridge: unknown terminal")

// errTerminalInput is a malformed input or resize body.
var errTerminalInput = errors.New("bridge: invalid terminal input")

// terminalKeyPrefix namespaces terminal output in the terminal event log.
const terminalKeyPrefix = "term:"

// terminal is one open shell: a streaming runtime process, its recording,
// and the hold it keeps on its agent while someone types.
type terminal struct {
	id string
	// owner is the agent id, or "workspace:<name>" for a test shell.
	owner string
	// agentID is set only for agent terminals. A test shell has no agent
	// to hold.
	agentID string
	// drainOwner is the drain work owner this terminal's agent belongs to: its
	// project's shared child, or its own. It is recorded when the terminal
	// opens, because the runtime may be gone by the time the terminal closes.
	drainOwner string
	key        string
	proc       streamProc
	done       chan struct{}

	// resize applies a size to the shell's PTY from outside the stream.
	resize func(rows, cols int) error

	// holdMu serializes session/hold calls for this terminal so on and off
	// reach the agent in the order they were wanted.
	holdMu sync.Mutex

	mu  sync.Mutex
	log *os.File
	// want is the hold state the terminal is after; held is what the agent
	// last acknowledged. syncHold drives held toward want.
	want, held bool
	// holdUnsupported is set once the agent answers hold with 501; holdRetryAt
	// backs off after any other failure.
	holdUnsupported bool
	holdRetryAt     time.Time
	lastInput       time.Time
	bytesIn         int64
	bytesOut        int64
	once            sync.Once
	// closed is set once finishTerminal has closed the recording and dropped
	// the terminal's key from the event log. The output pump reads it under mu
	// so a chunk arriving after killTerminal's timeout cannot write to a closed
	// file or re-create a TerminalLog entry nothing will ever read.
	closed bool
	// rmTTY removes the PTY record file the wrapper left behind. It is
	// nil for a test shell, whose container is thrown away.
	rmTTY func()
	// cleanup runs once after the process ends, for a test shell's
	// container and egress registration.
	cleanup func()
}

// terminalState is the fleet's terminal registry, created on first use.
type terminalState struct {
	mu   sync.Mutex
	byID map[string][]*terminal // owner -> open terminals
	// unreleased holds agents whose last terminal closed without the agent
	// acknowledging the hand-back, so the agent is still held.
	unreleased map[string]bool
	// holds is each agent's hold as the bridge holds it: the person's own
	// want beside every terminal's (agent control, decision 6).
	holds map[string]*agentHold
	log   *EventLog
}

// agentHold is one agent's hold state: the person's want, the terminals that
// want one, and what the agent last acknowledged.
//
// The combined want is the person's hold or any terminal's, and session/hold
// is sent only when that combined answer changes — so a terminal that stops
// typing does not release a hold a person made, and a person who resumes does
// not release one a terminal is still typing under (agent control, decision
// 6, which is finding 7's bug).
type agentHold struct {
	// callMu serialises this agent's session/hold calls, so one is in flight
	// at a time and a call wanted meanwhile is made after it. It is separate
	// from mu because mu is never held across a call: a keystroke takes mu for
	// its own bookkeeping, and a slow or hung agent must not delay it.
	callMu sync.Mutex
	mu     sync.Mutex
	// person is the hold the Studio's route sets.
	person bool
	// terminals names, per terminal id, whether it wants the agent held.
	terminals map[string]bool
	// sent is what the agent last acknowledged.
	sent bool
	// sentBy is the holder set the last hold delta reported, so a holder
	// joining or leaving under an unchanged hold — a person holding while a
	// terminal types — still tells the Studio who holds it.
	sentBy string
	// unsupported is set once the agent answers hold with 501; retryAt backs
	// off after any other failure.
	unsupported bool
	retryAt     time.Time
	// lastBy names who last changed their want, which is what a release's
	// delta says: who let go.
	lastBy string
	// dead is set by forgetHold, which runs when the agent's child restarts: a
	// call already in flight must not record what the old process
	// acknowledged, or the replacement would be reported held.
	dead bool
}

// wantedLocked is the combined want, and who holds it.
func (h *agentHold) wantedLocked() (on bool, by string) {
	terminal := false
	for _, wants := range h.terminals {
		if wants {
			terminal = true
			break
		}
	}
	switch {
	case h.person && terminal:
		return true, "person,terminal"
	case h.person:
		return true, "person"
	case terminal:
		return true, "terminal"
	default:
		return false, h.lastBy
	}
}

func (f *Fleet) terminals() *terminalState {
	f.termOnce.Do(func() {
		f.term = &terminalState{
			byID:       make(map[string][]*terminal),
			unreleased: make(map[string]bool),
			holds:      make(map[string]*agentHold),
			log:        NewEventLog(),
		}
		if f.done != nil {
			go f.idleTerminalLoop()
		}
	})
	return f.term
}

// holdFor is one agent's hold state, created on first use.
func (f *Fleet) holdFor(agentID string) *agentHold {
	st := f.terminals()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.holdLocked(agentID)
}

func (st *terminalState) holdLocked(agentID string) *agentHold {
	h, ok := st.holds[agentID]
	if !ok {
		h = &agentHold{terminals: make(map[string]bool)}
		st.holds[agentID] = h
	}
	return h
}

// forgetHold drops everything the bridge remembers about one agent's hold: the
// person's want, every terminal's, what the agent last acknowledged, and a
// hand-back that had not gone through.
//
// A hold lives in the agent's own process (session/hold), so a child that
// restarted is unheld. Keeping the record would report a hold the new process
// never took — the fleet's Held, and the Studio's last delta — and a person
// pressing Hold again would send nothing, because the want matched what the
// old child acknowledged (agent control, decision 6).
//
// The Studio is told the hold ended. Without a delta it would keep the last
// one it saw: its thread would still say "Held by you" and offer a Resume that
// sends nothing, because a fresh record already wants what the old process
// acknowledged.
func (f *Fleet) forgetHold(agentID string) {
	if agentID == "" {
		return
	}
	st := f.terminals()
	st.mu.Lock()
	h := st.holds[agentID]
	unreleased := st.unreleased[agentID]
	delete(st.holds, agentID)
	delete(st.unreleased, agentID)
	terminals := append([]*terminal(nil), st.byID[agentID]...)
	st.mu.Unlock()

	// Clear the record itself, not just the map entry: a sync already holding
	// the pointer must find nothing to send, or it would hand the new process
	// a want nobody has.
	wasHeld := unreleased
	if h != nil {
		h.mu.Lock()
		wasHeld = wasHeld || h.sent || h.person
		for id, wants := range h.terminals {
			wasHeld = wasHeld || wants
			h.terminals[id] = false
		}
		h.person, h.sent, h.sentBy, h.lastBy = false, false, "", ""
		h.dead = true
		h.mu.Unlock()
	}
	// An open terminal believed it held the old process. Reset its own want so
	// the next keystroke takes a fresh hold on the replacement rather than
	// typing into an agent it believes is already held.
	for _, t := range terminals {
		t.mu.Lock()
		t.want, t.held = false, false
		t.mu.Unlock()
	}
	if wasHeld {
		held := false
		f.emit(fleetDelta{FleetDelta: contract.FleetDelta{
			Kind: "hold", SessionID: agentID, AgentID: agentID, Held: &held,
		}})
	}
}

// TerminalLog is the event log carrying terminal output, keyed
// "term:<terminalId>".
func (f *Fleet) TerminalLog() *EventLog { return f.terminals().log }

func (f *Fleet) idleTerminalLoop() {
	tick := time.NewTicker(terminalIdleTick)
	defer tick.Stop()
	for {
		select {
		case <-f.done:
			return
		case <-tick.C:
			f.releaseIdleTerminals(f.now())
		}
	}
}

// releaseIdleTerminals hands back every held agent whose terminal has had
// no input for terminalIdleRelease.
func (f *Fleet) releaseIdleTerminals(now time.Time) {
	st := f.terminals()
	st.mu.Lock()
	var idle []*terminal
	for _, ts := range st.byID {
		for _, t := range ts {
			t.mu.Lock()
			if t.want && now.Sub(t.lastInput) >= terminalIdleRelease {
				idle = append(idle, t)
			}
			t.mu.Unlock()
		}
	}
	st.mu.Unlock()
	for _, t := range idle {
		f.releaseTerminalHold(t)
	}
}

func newTerminalID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func clampTerm(v, def int) int {
	if v <= 0 {
		return def
	}
	if v > 500 {
		return 500
	}
	return v
}

// terminalScript is the shell command `script` runs inside the PTY it
// allocates. cols and rows are integers, so nothing here is injectable.
func terminalScript(cols, rows int, shell, tid string) string {
	return fmt.Sprintf("tty > %s; stty rows %d cols %d; exec %s", ttyFile(tid), rows, cols, shell)
}

// ttyFile is where the shell's wrapper records its PTY device, so a resize
// can address the PTY from a separate process.
func ttyFile(tid string) string { return "/tmp/.marshal-tty-" + tid }

// resizeCommand is the shell command that sets the PTY's size. stty on the
// device changes the kernel's window size, which signals the foreground
// process group (SIGWINCH) instead of typing into it.
func resizeCommand(tid string, rows, cols int) string {
	return fmt.Sprintf(`stty -F "$(cat %s)" rows %d cols %d`, ttyFile(tid), rows, cols)
}

// resizeRetryDelay is how long to wait between resize attempts while the
// shell's wrapper has not yet recorded its tty.
const resizeRetryDelay = 50 * time.Millisecond

// resizeRetries bounds the attempts. The wrapper writes the tty file as
// its first act, so a few tens of milliseconds is ample; the bound exists
// so a terminal whose wrapper never started fails rather than hanging.
const resizeRetries = 20

// resizePTY runs the resize command, retrying while the tty file is not
// there yet. A resize can arrive before the shell has recorded its tty —
// the terminal is addressable from the moment it is opened — and the stty
// then fails with "exit status 1". The client resizes on every layout
// change, so that must not surface as an error.
func (f *Fleet) resizePTY(run func() error) error {
	var err error
	for i := 0; i < resizeRetries; i++ {
		if err = run(); err == nil {
			return nil
		}
		time.Sleep(resizeRetryDelay)
	}
	return err
}

// runStream runs a short command to completion through the streamer.
func (f *Fleet) runStream(dir, bin string, args ...string) error {
	p, err := f.startStream(dir, bin, args...)
	if err != nil {
		return err
	}
	_ = p.Stdin().Close()
	done := make(chan error, 1)
	go func() {
		_, _ = io.Copy(io.Discard, p.Stdout())
		done <- p.Wait()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		p.Kill()
		return errors.New("bridge: terminal resize timed out")
	}
}

// reserve claims a terminal slot for owner and registers t. It fails with
// ErrTooManyTerminals before anything is started.
func (st *terminalState) reserve(owner string, t *terminal) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.byID[owner]) >= maxTerminalsPerOwner {
		return ErrTooManyTerminals
	}
	st.byID[owner] = append(st.byID[owner], t)
	return nil
}

func (st *terminalState) remove(t *terminal) {
	st.mu.Lock()
	defer st.mu.Unlock()
	ts := st.byID[t.owner]
	for i, x := range ts {
		if x == t {
			ts = append(ts[:i:i], ts[i+1:]...)
			break
		}
	}
	if len(ts) == 0 {
		delete(st.byID, t.owner)
	} else {
		st.byID[t.owner] = ts
	}
}

func (st *terminalState) get(owner, tid string) (*terminal, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, t := range st.byID[owner] {
		if t.id == tid {
			return t, nil
		}
	}
	return nil, ErrUnknownTerminal
}

// openLog creates the recording file <state>/terminal/<owner>/<unix>.log
// with mode 0600.
func (f *Fleet) openTerminalLog(owner string) (*os.File, error) {
	dir := filepath.Join(f.stateDir, "terminal", strings.ReplaceAll(owner, ":", "_"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create terminal dir: %w", err)
	}
	unix := f.now().Unix()
	for n := 0; n < 100; n++ {
		name := fmt.Sprintf("%d.log", unix)
		if n > 0 {
			name = fmt.Sprintf("%d-%d.log", unix, n)
		}
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("create terminal log: %w", err)
		}
	}
	return nil, errors.New("bridge: could not create a terminal log")
}

// OpenTerminal opens a shell in an agent's container (or, in process
// mode, in its active root) and returns the terminal id.
func (f *Fleet) OpenTerminal(ctx context.Context, agentID string, cols, rows int) (string, error) {
	rt, err := f.runtimeForAgent(agentID)
	if err != nil {
		return "", err
	}
	cols, rows = clampTerm(cols, 80), clampTerm(rows, 24)
	t := &terminal{id: newTerminalID(), owner: agentID, agentID: agentID, done: make(chan struct{}),
		drainOwner: f.drainOwnerForAgent(agentID)}
	t.key = terminalKeyPrefix + t.id
	script := terminalScript(cols, rows, "${SHELL:-sh}", t.id)

	var dir, bin string
	var args []string
	if rt.child != nil && rt.child.Containerized {
		path, _, ok := f.runtimeInfo()
		if !ok {
			return "", f.needsRuntime()
		}
		name := containerNameFor(agentID)
		if a, ok := f.ws.Agent(agentID); ok && a.ContainerName != "" {
			name = a.ContainerName
		}
		bin = path
		args = []string{"exec", "-i", "-w", "/work", "-e", "TERM=xterm-256color", name, "script", "-qfc", script, "/dev/null"}
		t.resize = func(rows, cols int) error {
			return f.runStream("", path, "exec", name, "sh", "-c", resizeCommand(t.id, rows, cols))
		}
		t.rmTTY = func() { _ = f.runStream("", path, "exec", name, "rm", "-f", ttyFile(t.id)) }
	} else {
		root, err := f.agentActiveRoot(ctx, agentID)
		if err != nil {
			return "", err
		}
		bin, dir = "script", root
		args = []string{"-qfc", script, "/dev/null"}
		t.resize = func(rows, cols int) error {
			return f.runStream(root, "sh", "-c", resizeCommand(t.id, rows, cols))
		}
		t.rmTTY = func() { _ = os.Remove(ttyFile(t.id)) }
	}
	st := f.terminals()
	if err := st.reserve(agentID, t); err != nil {
		return "", err
	}
	if err := f.startTerminal(t, dir, bin, args); err != nil {
		st.remove(t)
		return "", err
	}
	// An open terminal is the fleet's own work on its owner, outside the child's
	// session membership, so it is counted from the moment the shell is up until
	// the terminal closes.
	f.drainOwners().terminalOpened(t.drainOwner, t.id)
	f.auditf(AuditEvent{Event: AuditTerminalOpened, AgentID: agentID, Detail: t.id})
	return t.id, nil
}

// agentActiveRoot is the root `session/files` reports for an empty path.
func (f *Fleet) agentActiveRoot(ctx context.Context, agentID string) (string, error) {
	raw, err := f.Files(ctx, agentID, "")
	if err != nil {
		return "", err
	}
	var out struct {
		Root string `json:"root"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Root == "" {
		return "", errors.New("bridge: the agent did not report its root")
	}
	return out.Root, nil
}

// startTerminal starts the process, opens the recording and begins
// streaming output.
func (f *Fleet) startTerminal(t *terminal, dir, bin string, args []string) error {
	logFile, err := f.openTerminalLog(t.owner)
	if err != nil {
		return err
	}
	proc, err := f.startStream(dir, bin, args...)
	if err != nil {
		logFile.Close()
		return fmt.Errorf("start terminal: %w", err)
	}
	t.proc, t.log = proc, logFile
	t.lastInput = f.now()
	go f.pumpTerminal(t)
	return nil
}

// pumpTerminal streams the process's output to the event log and the
// recording, then reports the exit and tears the terminal down.
func (f *Fleet) pumpTerminal(t *terminal) {
	defer close(t.done)
	log := f.terminals().log
	buf := make([]byte, terminalChunk)
	var first bytes.Buffer
	for {
		n, err := t.proc.Stdout().Read(buf)
		if n > 0 {
			chunk := buf[:n]
			t.mu.Lock()
			t.bytesOut += int64(n)
			// A terminal finished by killTerminal's timeout has already closed
			// its recording and dropped its key from the event log. Writing
			// past that point is a write to a closed file and a fresh entry
			// nothing will ever read.
			closed := t.closed
			if !closed && t.log != nil {
				_, _ = t.log.Write(chunk)
			}
			t.mu.Unlock()
			if first.Len() < 512 {
				first.Write(chunk)
			}
			if !closed {
				_, _ = log.Append(t.key, contract.TerminalChunk{Data: base64.StdEncoding.EncodeToString(chunk)})
			}
		}
		if err != nil {
			break
		}
	}
	code := exitCodeOf(t.proc.Wait())
	ev := contract.TerminalChunk{Exit: &code}
	if t.bytesOutLoad() < 512 {
		if msg := scriptMissing(first.String()); msg != "" {
			ev.Error = msg
		}
	}
	t.mu.Lock()
	closed := t.closed
	t.mu.Unlock()
	if !closed {
		_, _ = log.Append(t.key, ev)
	}
	f.finishTerminal(t)
}

func (t *terminal) bytesOutLoad() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bytesOut
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// scriptMissing recognises the shell's complaint when the image has no
// `script` binary.
func scriptMissing(out string) string {
	l := strings.ToLower(out)
	if strings.Contains(l, "script") && (strings.Contains(l, "not found") || strings.Contains(l, "no such file")) {
		return "script not found in image"
	}
	return ""
}

// finishTerminal runs once per terminal: it hands the agent back, closes
// the recording, drops the terminal and audits the close.
func (f *Fleet) finishTerminal(t *terminal) {
	t.once.Do(func() {
		f.releaseTerminalHold(t)
		if in := t.proc.Stdin(); in != nil {
			_ = in.Close()
		}
		t.proc.Kill()
		if t.rmTTY != nil {
			go t.rmTTY() // off the close path: a hung exec must not stall it
		}
		t.mu.Lock()
		if t.log != nil {
			_ = t.log.Close()
			// The file is gone, so nothing may write to it again: a pump chunk
			// that arrives after killTerminal's timeout would write to a closed
			// file. closed is what it checks.
			t.log = nil
		}
		t.closed = true
		in, out := t.bytesIn, t.bytesOut
		t.mu.Unlock()
		st := f.terminals()
		st.remove(t)
		st.log.Forget(t.key)
		// The terminal's hold on its owner ends with it: the fleet no longer has
		// work open there, whatever the owner's process last reported.
		f.drainOwners().terminalClosed(t.drainOwner, t.id)
		if t.cleanup != nil {
			t.cleanup()
		}
		f.auditf(AuditEvent{Event: AuditTerminalClosed, AgentID: t.agentID, Detail: fmt.Sprintf("in=%d out=%d", in, out)})
	})
}

// closeTerminals ends every terminal an owner has open.
func (f *Fleet) closeTerminals(owner string) {
	st := f.terminals()
	st.mu.Lock()
	ts := append([]*terminal(nil), st.byID[owner]...)
	st.mu.Unlock()
	for _, t := range ts {
		f.killTerminal(t)
	}
}

// killTerminal closes stdin, kills the process and waits briefly for the
// output pump to report the exit.
func (f *Fleet) killTerminal(t *terminal) {
	if in := t.proc.Stdin(); in != nil {
		_ = in.Close()
	}
	t.proc.Kill()
	select {
	case <-t.done:
	case <-time.After(3 * time.Second):
		f.finishTerminal(t)
	}
}

// callHold sends one session/hold. unsupported is true when the agent has no
// such method.
func (f *Fleet) callHold(agentID string, on bool) (ok, unsupported bool) {
	ctx, cancel := context.WithTimeout(context.Background(), terminalHoldTimeout)
	defer cancel()
	var err error
	if f.holdCall != nil {
		err = f.holdCall(ctx, agentID, on)
	} else {
		_, err = f.agentCall(ctx, agentID, "session/hold", "hold", map[string]any{"on": on})
	}
	if err != nil {
		var un ErrUnsupported
		unsupported = errors.As(err, &un)
		if !unsupported {
			slog.Default().Warn("webbridge: agent hold failed", "agent", agentID, "on", on, "err", err)
		}
		return false, unsupported
	}
	return true, false
}

// syncAgentHold drives one agent toward the combined want of its person and
// its terminals, one call at a time, and reports whether the agent is where
// they want it.
//
// A call wanted while another is in flight is made after it, and a stale one
// is skipped because the want is re-read each round. Only a change of the
// combined answer is sent: a terminal that stops typing under a person's hold
// sends nothing, and neither does a person resuming under a terminal's
// (agent control, decision 6 — finding 7's bug). Who holds it is announced
// even when the answer does not change, because the Studio's thread reads the
// holder set from the last delta, not from the route's answer.
//
// mu is never held across the call: a keystroke takes it for its own
// bookkeeping, and a slow or hung agent must not delay that.
func (f *Fleet) syncAgentHold(agentID string) bool {
	if agentID == "" {
		return false
	}
	h := f.holdFor(agentID)
	h.callMu.Lock()
	defer h.callMu.Unlock()
	for {
		h.mu.Lock()
		if h.dead {
			h.mu.Unlock()
			return false
		}
		want, by := h.wantedLocked()
		if want == h.sent {
			// Where they want it, but who holds it may have changed — a
			// person holding while a terminal types, or a terminal letting go
			// under a person's hold. Announce it, send nothing.
			announce := by != h.sentBy
			h.sentBy = by
			h.mu.Unlock()
			if announce {
				f.emitHold(agentID, want, by)
			}
			return true
		}
		if want && (h.unsupported || f.now().Before(h.retryAt)) {
			h.mu.Unlock()
			return false
		}
		h.mu.Unlock()

		ok, unsupported := f.callHold(agentID, want)

		h.mu.Lock()
		if h.dead {
			// The child restarted while the call was in flight: what the old
			// process acknowledged is not the replacement's state, so it is
			// not recorded as sent. A fresh Hold sends again.
			h.mu.Unlock()
			return false
		}
		if !ok {
			if unsupported {
				h.unsupported = true
			}
			h.retryAt = f.now().Add(terminalHoldBackoff)
			h.mu.Unlock()
			return false
		}
		h.sent = want
		h.sentBy = by
		h.mu.Unlock()
		if !want {
			// A release the bridge asked for landed, whichever loop was
			// waiting on it: a closed terminal's hand-back or a person's
			// resume. The marker only says a hand-back has not gone through
			// yet, so it has nothing left to say — and agentHeld reports it
			// first, so left standing it outlived the hold and the fleet kept
			// saying Held while every delta said released (decision 6).
			f.clearUnreleased(agentID)
		}
		f.emitHold(agentID, want, by)
	}
}

// emitHold reports what the bridge holds and who holds it, and mirrors it onto
// every terminal for that agent: a terminal's own "held" is the agent's, since
// the hold is the agent's.
func (f *Fleet) emitHold(agentID string, held bool, by string) {
	st := f.terminals()
	st.mu.Lock()
	ts := append([]*terminal(nil), st.byID[agentID]...)
	st.mu.Unlock()
	for _, t := range ts {
		t.mu.Lock()
		t.held = held
		t.mu.Unlock()
	}
	f.emit(fleetDelta{FleetDelta: contract.FleetDelta{
		Kind: "hold", SessionID: agentID, AgentID: agentID, Held: &held, By: by,
	}})
}

// holdWanted reports whether any holder — the person or a terminal — wants the
// agent held now.
func (f *Fleet) holdWanted(agentID string) bool {
	h := f.holdFor(agentID)
	h.mu.Lock()
	defer h.mu.Unlock()
	on, _ := h.wantedLocked()
	return on
}

// SetPersonHold sets a person's hold on one agent and answers what the bridge
// now holds and who holds it (agent control, decision 6).
//
// The hold is the person's own: it lasts until they resume it or the agent's
// child restarts, and nothing else releases it — a terminal that stops typing
// releases only its own want, and a person who resumes releases only theirs.
// An agent whose session has no session/hold answers ErrUnsupported, which the
// route reports as "This agent cannot be held."
func (f *Fleet) SetPersonHold(agentID string, on bool) (held bool, by string, err error) {
	if agentID == "" {
		return false, "", ErrUnknownAgent
	}
	h := f.holdFor(agentID)
	h.mu.Lock()
	if h.unsupported {
		h.mu.Unlock()
		return false, "", ErrUnsupported{Feature: "hold"}
	}
	h.person = on
	h.lastBy = "person"
	h.mu.Unlock()

	ok := f.syncAgentHold(agentID)

	// A resume the agent did not acknowledge is retried in the background, as
	// a closed terminal's failed hand-back is. The person's want is already
	// cleared, so no later sync has a reason to send: without this the agent
	// would stay held until they pressed Resume again.
	retry := false
	h.mu.Lock()
	switch {
	case h.unsupported:
		// The agent has no hold to give: the person's want does not stand, or
		// a later terminal keystroke would try to send it again.
		h.person = false
		h.mu.Unlock()
		return false, "", ErrUnsupported{Feature: "hold"}
	case on && !ok && !h.sent:
		// A hold the agent did not take clears the person's want, as a failed
		// terminal hold clears that terminal's: left standing, a later
		// keystroke's sync would send a hold the person never saw succeed.
		h.person = false
		h.mu.Unlock()
		return false, "", errors.New("bridge: the agent could not be held")
	case !on && !ok && h.sent:
		retry = true
	}
	_, by = h.wantedLocked()
	held = h.sent
	h.mu.Unlock()
	if retry {
		go f.retryPersonRelease(agentID)
	}
	return held, by, nil
}

// retryPersonRelease keeps trying to hand the agent back after a person's
// resume was not acknowledged, on the same growing waits a closed terminal's
// hand-back uses.
//
// It stops when the agent is released, is gone, or has a holder again — the
// agent is held because it is wanted, not because a hand-back failed — or when
// the fleet closes. Its marker is what keeps the fleet reporting the agent
// held while the release is still outstanding.
func (f *Fleet) retryPersonRelease(agentID string) {
	delays := f.releaseRetry
	if delays == nil {
		delays = defaultReleaseRetryDelays
	}
	st := f.terminals()
	st.mu.Lock()
	st.unreleased[agentID] = true
	st.mu.Unlock()
	for _, d := range delays {
		select {
		case <-time.After(d):
		case <-f.done:
			return
		}
		if _, err := f.runtimeForAgent(agentID); err != nil {
			f.clearUnreleased(agentID)
			return
		}
		if f.holdWanted(agentID) {
			f.clearUnreleased(agentID)
			return
		}
		f.syncAgentHold(agentID)
		if !f.holdActive(agentID) {
			f.clearUnreleased(agentID)
			return
		}
	}
	slog.Default().Warn("webbridge: could not release the agent after a person resumed", "agent", agentID)
}

// syncHold drives the agent's hold after a terminal's own want changed, one
// call at a time for that terminal.
//
// A hold the agent did not take clears this terminal's want, so the next
// keystroke after the backoff tries again: a want left standing would never
// retry.
func (f *Fleet) syncHold(t *terminal) {
	if t.agentID == "" {
		return
	}
	t.holdMu.Lock()
	defer t.holdMu.Unlock()
	if f.syncAgentHold(t.agentID) {
		return
	}
	h := f.holdFor(t.agentID)
	h.mu.Lock()
	h.terminals[t.id] = false
	h.mu.Unlock()
	t.mu.Lock()
	t.want = false
	t.mu.Unlock()
}

// releaseTerminalHold hands the terminal's want back and waits for the agent
// to acknowledge it.
//
// With another holder left — a person, or another terminal — nothing is sent,
// and nothing is marked unreleased: the agent is held because it is still
// wanted, not because a hand-back failed.
func (f *Fleet) releaseTerminalHold(t *terminal) {
	if t.agentID == "" {
		return
	}
	h := f.holdFor(t.agentID)
	h.mu.Lock()
	h.terminals[t.id] = false
	h.lastBy = "terminal"
	h.mu.Unlock()
	t.mu.Lock()
	t.want = false
	t.mu.Unlock()
	if f.syncAgentHold(t.agentID) {
		return
	}
	if f.agentHeld(t.agentID) {
		st := f.terminals()
		st.mu.Lock()
		st.unreleased[t.agentID] = true
		st.mu.Unlock()
		go f.retryRelease(t)
	}
}

// agentHeld reports whether the bridge is holding the agent: what the agent
// last acknowledged, or a closed terminal's hand-back that has not gone
// through yet.
func (f *Fleet) agentHeld(agentID string) bool {
	st := f.terminals()
	st.mu.Lock()
	unreleased := st.unreleased[agentID]
	h := st.holds[agentID]
	st.mu.Unlock()
	if unreleased {
		return true
	}
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sent
}

// holdActive reports whether the bridge is holding the agent now, ignoring a
// hand-back that has not gone through yet. retryRelease asks this: the marker
// it is trying to clear would otherwise answer "still held" for ever.
func (f *Fleet) holdActive(agentID string) bool {
	st := f.terminals()
	st.mu.Lock()
	h := st.holds[agentID]
	st.mu.Unlock()
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sent
}

func (f *Fleet) clearUnreleased(agentID string) {
	st := f.terminals()
	st.mu.Lock()
	delete(st.unreleased, agentID)
	st.mu.Unlock()
}

// retryRelease keeps trying to hand the agent back after a failed release,
// with growing waits. It stops when the agent is handed back, is gone, or
// has another terminal open (that terminal inherits the hold and hands it
// back), or when the fleet closes.
func (f *Fleet) retryRelease(t *terminal) {
	delays := f.releaseRetry
	if delays == nil {
		delays = defaultReleaseRetryDelays
	}
	for _, d := range delays {
		select {
		case <-time.After(d):
		case <-f.done:
			return
		}
		if _, err := f.runtimeForAgent(t.agentID); err != nil {
			f.clearUnreleased(t.agentID)
			return
		}
		st := f.terminals()
		st.mu.Lock()
		others := append([]*terminal(nil), st.byID[t.agentID]...)
		st.mu.Unlock()
		if len(others) > 0 {
			// The agent is still held. Hand that hold to the open
			// terminals, so release, close or the idle timer sends the
			// hand-back even if nobody types again.
			h := f.holdFor(t.agentID)
			h.mu.Lock()
			for _, o := range others {
				h.terminals[o.id] = true
				o.mu.Lock()
				o.want, o.held = true, true
				o.mu.Unlock()
			}
			h.lastBy = "terminal"
			h.mu.Unlock()
			f.clearUnreleased(t.agentID)
			return
		}
		if f.holdWanted(t.agentID) {
			// Someone else wants it held — the person, while this terminal's
			// hand-back failed. The agent is held because it is wanted, not
			// because the release did not land, so the marker has nothing left
			// to say. Left set, it would outlive the hold: agentHeld reports it
			// first, so the fleet would keep saying Held long after the person
			// resumed and the deltas said otherwise.
			f.clearUnreleased(t.agentID)
			return
		}
		f.syncHold(t)
		if !f.holdActive(t.agentID) {
			f.clearUnreleased(t.agentID)
			return
		}
	}
	slog.Default().Warn("webbridge: could not hand the agent back after a terminal closed", "agent", t.agentID)
}

func (f *Fleet) terminalFor(owner, tid string) (*terminal, error) {
	return f.terminals().get(owner, tid)
}

// TerminalInput writes decoded keystrokes to the terminal. The first byte
// after a release holds the agent.
func (f *Fleet) TerminalInput(owner, tid string, data []byte) error {
	if len(data) > maxTerminalInput {
		return fmt.Errorf("%w: input over %d bytes", errTerminalInput, maxTerminalInput)
	}
	t, err := f.terminalFor(owner, tid)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	// The first byte after a hand back holds the agent, in the background:
	// a slow or hung agent must not delay the keystroke.
	t.mu.Lock()
	startHold := t.agentID != "" && !t.want
	t.mu.Unlock()
	if startHold {
		h := f.holdFor(t.agentID)
		h.mu.Lock()
		startHold = !h.unsupported && !f.now().Before(h.retryAt)
		if startHold {
			h.terminals[t.id] = true
			h.lastBy = "terminal"
			t.mu.Lock()
			t.want = true
			t.mu.Unlock()
		}
		h.mu.Unlock()
	}
	if startHold {
		go f.syncHold(t)
	}
	// The stream's stdin can be gone: a killed process, or a container whose
	// attach has not been set up. Writing to a nil writer panics, so a terminal
	// whose input is closed answers an error the caller can report instead.
	in := t.proc.Stdin()
	if in == nil {
		return fmt.Errorf("%w: terminal stdin unavailable", errTerminalInput)
	}
	if _, err := in.Write(data); err != nil {
		return err
	}
	t.mu.Lock()
	t.lastInput = f.now()
	t.bytesIn += int64(len(data))
	if t.log != nil {
		_, _ = t.log.Write(data)
	}
	t.mu.Unlock()
	return nil
}

// ResizeTerminal sets the PTY's size with stty run against the PTY device
// from a separate process, so the foreground program gets SIGWINCH and
// nothing is typed into it.
func (f *Fleet) ResizeTerminal(owner, tid string, cols, rows int) error {
	if cols < 1 || cols > 500 || rows < 1 || rows > 500 {
		return fmt.Errorf("%w: size out of range", errTerminalInput)
	}
	t, err := f.terminalFor(owner, tid)
	if err != nil {
		return err
	}
	if t.resize == nil {
		return errors.New("bridge: this terminal cannot be resized")
	}
	return f.resizePTY(func() error { return t.resize(rows, cols) })
}

// ReleaseTerminal hands the agent back without closing the shell.
func (f *Fleet) ReleaseTerminal(owner, tid string) error {
	t, err := f.terminalFor(owner, tid)
	if err != nil {
		return err
	}
	f.releaseTerminalHold(t)
	return nil
}

// CloseTerminal ends one terminal.
func (f *Fleet) CloseTerminal(owner, tid string) error {
	t, err := f.terminalFor(owner, tid)
	if err != nil {
		return err
	}
	f.killTerminal(t)
	return nil
}

// ---- HTTP ----

func (s *Server) terminalOpen(w http.ResponseWriter, r *http.Request) {
	var req contract.TerminalResize
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	tid, err := s.fleet.OpenTerminal(r.Context(), r.PathValue("id"), req.Cols, req.Rows)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.TerminalOpened{TerminalID: tid})
}

func (s *Server) terminalEvents(w http.ResponseWriter, r *http.Request) {
	owner := r.PathValue("id")
	r, cleanup := s.streamRequest(r)
	defer cleanup()
	s.serveTerminalEvents(w, r, owner)
}

func (s *Server) serveTerminalEvents(w http.ResponseWriter, r *http.Request, owner string) {
	tid := r.PathValue("tid")
	if _, err := s.fleet.terminalFor(owner, tid); err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.TerminalLog().ServeSSEKey(w, r, terminalKeyPrefix+tid)
}

func (s *Server) terminalInput(w http.ResponseWriter, r *http.Request) {
	s.terminalInputFor(w, r, r.PathValue("id"))
}

func (s *Server) terminalInputFor(w http.ResponseWriter, r *http.Request, owner string) {
	var req contract.TerminalInput
	body := r.Body
	defer body.Close()
	// base64 expands by a third; leave room for the JSON envelope.
	r.Body = http.MaxBytesReader(w, body, int64(maxTerminalInput)*4/3+1024)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
				"error": "terminal input exceeds the bridge's limit",
				"code":  "too_large",
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	// One JSON value: a second one means the caller and this route disagree
	// about the body, and reading only the first would silently drop it.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must contain a single JSON value"})
		return
	}
	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "data must be base64"})
		return
	}
	if err := s.fleet.TerminalInput(owner, r.PathValue("tid"), data); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) terminalResize(w http.ResponseWriter, r *http.Request) {
	s.terminalResizeFor(w, r, r.PathValue("id"))
}

func (s *Server) terminalResizeFor(w http.ResponseWriter, r *http.Request, owner string) {
	var req contract.TerminalResize
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.fleet.ResizeTerminal(owner, r.PathValue("tid"), req.Cols, req.Rows); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) terminalRelease(w http.ResponseWriter, r *http.Request) {
	if err := s.fleet.ReleaseTerminal(r.PathValue("id"), r.PathValue("tid")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) terminalClose(w http.ResponseWriter, r *http.Request) {
	s.terminalCloseFor(w, r, r.PathValue("id"))
}

func (s *Server) terminalCloseFor(w http.ResponseWriter, r *http.Request, owner string) {
	if err := s.fleet.CloseTerminal(owner, r.PathValue("tid")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// closeAllTerminals ends every open terminal as the bridge shuts down.
func (f *Fleet) closeAllTerminals() {
	st := f.terminals()
	st.mu.Lock()
	var all []*terminal
	for _, ts := range st.byID {
		all = append(all, ts...)
	}
	st.mu.Unlock()
	for _, t := range all {
		f.killTerminal(t)
	}
}

// ---- Workspace test shell ----

const shellContainerPrefix = "marshal-shell-"

// workspaceOwner is the terminal owner of a workspace's test shell.
func workspaceOwner(name string) string { return "workspace:" + name }

// OpenWorkspaceShell starts a throwaway container of a built Studio
// template's image, with its mounts and environment, and attaches a
// terminal to it. There is no agent, so nothing is held. The container is
// removed when the shell ends.
func (f *Fleet) OpenWorkspaceShell(ctx context.Context, name string, cols, rows int) (string, error) {
	ref, err := ParseWSRef(name)
	if err != nil {
		return "", err
	}
	if ref.Source != "studio" {
		return "", fmt.Errorf("%w: a test shell needs a Studio template", ErrWorkspaceNotBuilt)
	}
	res, err := f.ResolveWorkspace(ctx, ref, "")
	if err != nil {
		return "", err
	}
	image, err := f.builtImage(res)
	if err != nil {
		return "", err
	}
	rtPath, rtName, ok := f.runtimeInfo()
	if !ok {
		return "", f.needsRuntime()
	}
	cols, rows = clampTerm(cols, 80), clampTerm(rows, 24)
	t := &terminal{id: newTerminalID(), owner: workspaceOwner(res.Name), done: make(chan struct{})}
	t.key = terminalKeyPrefix + t.id

	rnd := newTerminalID()
	shellID := "shell-" + rnd
	container := shellContainerPrefix + rnd
	pseudo := Agent{
		ID: shellID, Profile: DefaultRuntimeProfile(),
		Workspace: &AgentWorkspace{Name: res.Name, Version: res.Version, Source: contract.WorkspaceSource(res.Source)},
	}
	extras, err := f.buildWorkspaceExtras(ctx, pseudo, res.Doc, res.ImageName)
	if err != nil {
		return "", err
	}
	wiring, proxied, err := f.egressPrepare(ctx, pseudo)
	if err != nil {
		return "", err
	}
	unregister := func() {
		if proxied && f.egress != nil {
			f.egress.remove(shellID)
		}
	}

	// A derived workspace image inherits the agent image's ENTRYPOINT
	// (["marshal"]), so naming `script` as the command would run
	// `marshal script …` and the shell would die at once. Override the
	// entrypoint: this container is a throwaway test shell, not an agent.
	args := []string{"run", "--rm", "-i", "--entrypoint", "script", "--name", container}
	if wiring.Network != "" {
		args = append(args, "--network", wiring.Network)
	}
	args = append(args, extras.mounts...)
	for _, v := range wiring.Volumes {
		args = append(args, stateMount(f.stateDir, v.Target, v.Subpath, v.ReadOnly)...)
	}
	env := map[string]string{"TERM": "xterm-256color"}
	for k, v := range extras.env {
		env[k] = v
	}
	for k, v := range wiring.Env {
		env[k] = v
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+env[k])
	}
	args = append(args, image, "-qfc", terminalScript(cols, rows, "sh", t.id), "/dev/null")

	owner := t.owner
	t.resize = func(rows, cols int) error {
		return f.runStream("", rtPath, "exec", container, "sh", "-c", resizeCommand(t.id, rows, cols))
	}
	t.cleanup = func() {
		unregister()
		// Closing stdin ends the shell and --rm removes the container; this
		// is the backstop for a client killed before the shell saw EOF.
		_, _ = f.runRuntime(rtName, "rm", "-f", container)
	}
	st := f.terminals()
	if err := st.reserve(owner, t); err != nil {
		unregister()
		return "", err
	}
	if err := f.startTerminal(t, "", rtPath, args); err != nil {
		st.remove(t)
		unregister()
		return "", err
	}
	// The shell runs under the same policy as an agent of this workspace:
	// pin its egress IP the way every other container spawn does, so the
	// proxy's allowlist and credential injection see the shell by its
	// container rather than as an unknown peer.
	if proxied && f.egress != nil {
		f.egressAttachedAs(shellID, container)
	}
	f.auditf(AuditEvent{Event: AuditTerminalOpened, Detail: "workspace:" + res.Name + " " + t.id})
	return t.id, nil
}

func (s *Server) workspaceShellOpen(w http.ResponseWriter, r *http.Request) {
	var req contract.TerminalResize
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	tid, err := s.fleet.OpenWorkspaceShell(r.Context(), r.PathValue("name"), req.Cols, req.Rows)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.TerminalOpened{TerminalID: tid})
}

func (s *Server) workspaceShellEvents(w http.ResponseWriter, r *http.Request) {
	owner := workspaceOwner(r.PathValue("name"))
	r, cleanup := s.streamRequest(r)
	defer cleanup()
	s.serveTerminalEvents(w, r, owner)
}

func (s *Server) workspaceShellInput(w http.ResponseWriter, r *http.Request) {
	s.terminalInputFor(w, r, workspaceOwner(r.PathValue("name")))
}

func (s *Server) workspaceShellResize(w http.ResponseWriter, r *http.Request) {
	s.terminalResizeFor(w, r, workspaceOwner(r.PathValue("name")))
}

func (s *Server) workspaceShellClose(w http.ResponseWriter, r *http.Request) {
	s.terminalCloseFor(w, r, workspaceOwner(r.PathValue("name")))
}
