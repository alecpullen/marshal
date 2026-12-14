package bridge

// This file pins the terminal's close path: a recording closed by the kill
// timeout is not written to again, and a terminal with no stdin answers an error
// instead of panicking on a nil writer.

import (
	"errors"
	"io"
	"testing"
	"time"
)

// lateOutputProc is a streamProc whose output keeps arriving after the terminal
// has been finished: Kill does nothing, so the pump stays blocked on the pipe
// exactly as it does when killTerminal gives up waiting for the exit.
type lateOutputProc struct {
	stdin io.WriteCloser
	out   *io.PipeReader
	outW  *io.PipeWriter
	done  chan struct{}
}

func (p *lateOutputProc) Stdin() io.WriteCloser { return p.stdin }
func (p *lateOutputProc) Stdout() io.Reader     { return p.out }
func (p *lateOutputProc) Kill()                 { /* the pump keeps running */ }

// Wait is reached only after the output pipe has closed, so the process has
// exited as far as the pump can tell.
func (p *lateOutputProc) Wait() error { return nil }

// openTerminalForTest registers a terminal built on proc, with a real recording
// file, and starts its output pump.
func openTerminalForTest(t *testing.T, e *termEnv, id string, proc streamProc) *terminal {
	t.Helper()
	tm := &terminal{id: id, owner: e.id, key: terminalKeyPrefix + id, proc: proc, done: make(chan struct{})}
	logFile, err := e.f.openTerminalLog(tm.owner)
	if err != nil {
		t.Fatalf("open the recording: %v", err)
	}
	tm.log = logFile
	st := e.f.terminals()
	st.mu.Lock()
	st.byID[tm.owner] = append(st.byID[tm.owner], tm)
	st.mu.Unlock()
	go e.f.pumpTerminal(tm)
	return tm
}

// TestKillTerminalTimeoutDoesNotWriteClosedLogOrLeakKey: a pump still running
// when the kill timeout finishes the terminal must not write to the closed
// recording, and must not re-create the TerminalLog entry the close dropped.
func TestKillTerminalTimeoutDoesNotWriteClosedLogOrLeakKey(t *testing.T) {
	e := newTermEnv(t, false)
	pr, pw := io.Pipe()
	tm := openTerminalForTest(t, e, "t1", &lateOutputProc{out: pr, outW: pw, done: make(chan struct{})})
	key := tm.key

	// The pump has not reported its exit, so the close path finishes the
	// terminal itself — what killTerminal does after its 3s wait.
	e.f.finishTerminal(tm)
	if tm.log != nil {
		t.Fatal("finishTerminal left the recording open for the pump to write to")
	}

	// A chunk arriving after that close.
	if _, err := pw.Write([]byte("output after the close\n")); err != nil {
		t.Fatalf("write a late chunk: %v", err)
	}
	_ = pw.Close()
	select {
	case <-tm.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the pump never stopped after its output closed")
	}

	if evs := e.f.TerminalLog().Tail(key); len(evs) != 0 {
		t.Fatalf("the pump wrote %d event(s) for a finished terminal: %v", len(evs), evs)
	}
}

// TestTerminalInputNilStdinReturnsError: a terminal whose stdin is gone answers
// an input error rather than dereferencing a nil writer.
func TestTerminalInputNilStdinReturnsError(t *testing.T) {
	e := newTermEnv(t, false)
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	tm := openTerminalForTest(t, e, "t1", &lateOutputProc{out: pr, outW: pw, done: make(chan struct{})})

	err := e.f.TerminalInput(tm.owner, tm.id, []byte("ls\n"))
	if !errors.Is(err, errTerminalInput) {
		t.Fatalf("TerminalInput with no stdin = %v, want errTerminalInput", err)
	}
}
