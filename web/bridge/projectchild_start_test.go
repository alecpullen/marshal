package bridge

// This file pins the project child's start lifecycle: one start at a time, a
// failed child's process gone before a replacement binds the same viewer socket,
// and no linger armed while the handshake is still running.

import (
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestProjectChildLingerDoesNotReapDuringHandshake: the linger timer is armed
// only once the handshake has finished. An armed timer running down during a
// slow handshake would reap the very child the caller is waiting for, so the
// caller would attach to a child that is already on its way out.
func TestProjectChildLingerDoesNotReapDuringHandshake(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	f, _ := projectFleetWith(t, func(fake *fakeProjectChild) {
		fake.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
			if method != "initialize" {
				return nil, nil, false
			}
			once.Do(func() { close(started) })
			<-release
			return nil, nil, false
		}
	})
	shortenLinger(t, f)
	timers := captureTimers(f)
	ctx := ctlContext(t)
	root := t.TempDir()

	done := make(chan error, 1)
	go func() {
		_, err := f.projectChildFor(ctx, root)
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the handshake never started")
	}
	if n := timers.count(); n != 0 {
		t.Fatalf("armed timers = %d during the handshake, want none: a running timer would reap the child being attached", n)
	}

	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("projectChildFor: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the start never finished")
	}
	if n := timers.count(); n != 1 {
		t.Fatalf("armed timers = %d after the start, want 1", n)
	}
}

// TestProjectChildConcurrentAttachAfterFailedHandshake: concurrent attaches
// share one child, and a failed handshake's process is gone before a replacement
// binds the same viewer socket. Without the cleanup inside the start's own
// critical section the replacement fails to listen, and the second caller is
// left with a bind error instead of a child.
func TestProjectChildConcurrentAttachAfterFailedHandshake(t *testing.T) {
	var mu sync.Mutex
	built := 0
	f, _ := projectFleetWith(t, func(fake *fakeProjectChild) {
		mu.Lock()
		built++
		first := built == 1
		mu.Unlock()
		if !first {
			return
		}
		// The first child the fleet builds refuses its handshake, so the
		// callers that share the start race the cleanup.
		fake.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
			if method == "initialize" {
				return nil, &rpcError{Code: -32000, Message: "handshake refused"}, true
			}
			return nil, nil, false
		}
	})
	ctx := ctlContext(t)
	root := t.TempDir()

	const callers = 4
	var wg sync.WaitGroup
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.projectChildFor(ctx, root)
		}(i)
	}
	wg.Wait()

	// A caller may lose the start it shared and report the handshake failure;
	// none may report a socket it could not bind.
	for i, err := range errs {
		if err == nil {
			continue
		}
		if strings.Contains(err.Error(), "listen") || strings.Contains(err.Error(), "address already in use") {
			t.Fatalf("caller %d raced the failed child's socket: %v", i, err)
		}
		if !strings.Contains(err.Error(), "handshake refused") {
			t.Fatalf("caller %d failed for an unexpected reason: %v", i, err)
		}
	}

	pc, ok := projectEntry(f, root)
	if !ok {
		t.Fatal("no caller brought the project child up")
	}
	if pc.child == nil || !pc.ready {
		t.Fatal("the surviving child is not ready")
	}
	// The survivor owns the viewer socket: it can be dialled, which it could
	// not be if the failed process still held the path.
	conn, err := net.Dial("unix", pc.socket)
	if err != nil {
		t.Fatalf("the surviving child's viewer socket is not bound: %v", err)
	}
	_ = conn.Close()
}

// TestProjectChildStartIsSerialized: two attaches that arrive together start
// one child and share it, so the second never builds a second transport.
func TestProjectChildStartIsSerialized(t *testing.T) {
	f, fakeFor := projectFleet(t)
	ctx := ctlContext(t)
	root := t.TempDir()

	const callers = 4
	var wg sync.WaitGroup
	pcs := make([]*projectChild, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pc, err := f.projectChildFor(ctx, root)
			if err != nil {
				t.Errorf("caller %d: %v", i, err)
				return
			}
			pcs[i] = pc
		}(i)
	}
	wg.Wait()

	var first *projectChild
	for i, pc := range pcs {
		if pc == nil {
			t.Fatalf("caller %d got no child", i)
		}
		if first == nil {
			first = pc
			continue
		}
		if pc != first {
			t.Fatalf("caller %d got a different child", i)
		}
	}
	if fake := fakeFor(first.root); fake == nil || fake.generations() != 1 {
		t.Fatalf("the shared start built more than one transport: %+v", fake)
	}
}
