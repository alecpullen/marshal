package app

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// TestCloseWhenLandedRetiresOnlyAfterTheInstall pins the ordering that keeps a
// turn in flight on working MCP servers.
//
// A reload hands its rebuilt configuration to the live runner, which adopts it at
// the turn boundary; until then the turn keeps reading the registry the reload
// replaced, and that registry's MCP handlers dial the manager the reload is
// holding. Closing the manager at reload time therefore poisons every MCP call the
// turn makes for the rest of it, so the retirement waits for the install.
func TestCloseWhenLandedRetiresOnlyAfterTheInstall(t *testing.T) {
	var closes int32
	retired := make(chan struct{})

	landed := make(chan struct{})
	if err := closeWhenLanded("MCP manager", landed, func() error {
		atomic.AddInt32(&closes, 1)
		close(retired)
		return nil
	}); err != nil {
		t.Fatalf("closeWhenLanded: %v", err)
	}
	select {
	case <-retired:
		t.Fatal("the manager was retired while the install was still waiting for the turn")
	default:
	}
	if n := atomic.LoadInt32(&closes); n != 0 {
		t.Fatalf("retirements before the install landed = %d, want 0", n)
	}

	// The turn ends, the install lands there, and the retirement follows it.
	close(landed)
	select {
	case <-retired:
	case <-time.After(5 * time.Second):
		t.Fatal("the manager was never retired after the install landed")
	}

	// No install pending at all (no live runner to hand one to): the close happens
	// before this returns, and its error is the caller's to report.
	atomic.StoreInt32(&closes, 0)
	if err := closeWhenLanded("no live runner", nil, func() error {
		atomic.AddInt32(&closes, 1)
		return nil
	}); err != nil {
		t.Fatalf("closeWhenLanded with no install: %v", err)
	}
	wantErr := errors.New("close failed")
	if err := closeWhenLanded("synchronous failure", nil, func() error { return wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("closeWhenLanded error = %v, want %v", err, wantErr)
	}

	// An install that landed before the reload finished (an idle reload) closes
	// before returning too: there is nothing left to wait for.
	alreadyLanded := make(chan struct{})
	close(alreadyLanded)
	if err := closeWhenLanded("already landed", alreadyLanded, func() error {
		atomic.AddInt32(&closes, 1)
		return nil
	}); err != nil {
		t.Fatalf("closeWhenLanded on a landed install: %v", err)
	}

	if got := atomic.LoadInt32(&closes); got != 2 {
		t.Fatalf("synchronous retirements = %d, want 2", got)
	}
}

// TestChannelClosedDoesNotBlock covers the probe the synchronous path uses: it
// must answer for both a closed and an open channel without waiting.
func TestChannelClosedDoesNotBlock(t *testing.T) {
	open := make(chan struct{})
	if channelClosed(open) {
		t.Fatal("an open channel was reported closed")
	}
	closed := make(chan struct{})
	close(closed)
	if !channelClosed(closed) {
		t.Fatal("a closed channel was reported open")
	}
}
