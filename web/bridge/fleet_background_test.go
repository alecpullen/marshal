package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFleetCloseWaitsForAPass(t *testing.T) {
	f := testFleet(t)
	started := make(chan struct{})
	release := make(chan struct{})
	f.goBackground(func(ctx context.Context) {
		close(started)
		<-release
	})
	<-started

	returned := make(chan struct{})
	go func() {
		f.Close()
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("Close returned while a background loop was still running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return after the loop ended")
	}
}

func TestFleetCloseCancelsThePass(t *testing.T) {
	f := testFleet(t)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	f.goBackground(func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		close(cancelled)
	})
	<-started

	f.Close()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the pass's context was not cancelled by Close")
	}
}

func TestFleetCloseWaitsForADelivery(t *testing.T) {
	f := testFleet(t)
	arrived := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	f.notify.enqueue(Webhook{ID: "w1", URL: srv.URL, Events: []string{NotifyNeedsYou}}, notification{
		Event: NotifyNeedsYou, At: 1, Title: "held",
	})
	<-arrived

	returned := make(chan struct{})
	go func() {
		f.Close()
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("Close returned while a delivery was still in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return after the delivery ended")
	}
}

func TestWaitBackgroundGivesUp(t *testing.T) {
	f := &Fleet{}
	started := make(chan struct{})
	block := make(chan struct{})
	defer close(block)
	f.goBackground(func(ctx context.Context) {
		close(started)
		<-block
	})
	<-started

	if f.waitBackground(50 * time.Millisecond) {
		t.Fatal("waitBackground answered true while a loop was still running")
	}
}

func TestGoBackgroundAfterClose(t *testing.T) {
	f := &Fleet{}
	if !f.waitBackground(0) {
		t.Fatal("waitBackground on a fleet with no loops answered false")
	}
	ran := make(chan struct{})
	f.goBackground(func(ctx context.Context) { close(ran) })
	select {
	case <-ran:
		t.Fatal("goBackground ran a loop after Close")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestFleetCloseLeavesNoWriter(t *testing.T) {
	for i := 0; i < 200; i++ {
		root := t.TempDir()
		stateDir := filepath.Join(root, "state")
		wsPath := filepath.Join(root, "fleet.json")
		ws := NewWorkspace(wsPath)
		if _, err := ws.Load(); err != nil {
			t.Fatalf("iteration %d: load workspace: %v", i, err)
		}
		f := NewFleet(ws, "unused", nil, stateDir, Limits{}, "")
		s := NewServer(f)
		s.StartOccurrences()
		f.Close()
		if err := os.RemoveAll(stateDir); err != nil {
			t.Fatalf("iteration %d: remove state directory: %v", i, err)
		}
	}
}
