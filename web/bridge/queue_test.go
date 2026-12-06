package bridge

import (
	"context"
	"testing"
	"time"
)

func TestSlotsBlockPastLimit(t *testing.T) {
	s := newSlots(2)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := s.acquire(ctx); err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
	}

	running, waiting := s.stats()
	if running != 2 || waiting != 0 {
		t.Fatalf("stats = (%d, %d), want (2, 0)", running, waiting)
	}

	third := make(chan error, 1)
	go func() { third <- s.acquire(ctx) }()

	// The third acquire must block until a slot frees.
	select {
	case err := <-third:
		t.Fatalf("third acquire returned %v immediately, want blocking", err)
	case <-time.After(100 * time.Millisecond):
	}

	s.release()
	select {
	case err := <-third:
		if err != nil {
			t.Fatalf("third acquire after release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("third acquire did not proceed after release")
	}
}

func TestSlotsRespectContextCancellation(t *testing.T) {
	s := newSlots(1)
	if err := s.acquire(context.Background()); err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.acquire(ctx) }()
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled acquire returned nil, want ctx error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled acquire did not return")
	}

	// A cancelled waiter must not leave a phantom in the waiting count.
	if _, waiting := s.stats(); waiting != 0 {
		t.Fatalf("waiting = %d after cancellation, want 0", waiting)
	}
}

func TestSlotsZeroLimitMeansUnbounded(t *testing.T) {
	s := newSlots(0)
	for i := 0; i < 50; i++ {
		if err := s.acquire(context.Background()); err != nil {
			t.Fatalf("acquire %d under unbounded limit: %v", i, err)
		}
	}
}

// tryAcquire is what start-up recovery uses so a record beyond capacity is
// reported waiting rather than blocking the daemon before it serves.
func TestSlotsTryAcquireRespectsLimit(t *testing.T) {
	s := newSlots(1)
	if !s.tryAcquire() {
		t.Fatal("the first tryAcquire found no room in an empty pool")
	}
	if s.tryAcquire() {
		t.Fatal("tryAcquire took a second slot from a pool of one")
	}
	if running, _ := s.stats(); running != 1 {
		t.Fatalf("running = %d after a refused tryAcquire, want 1", running)
	}
	s.release()
	if !s.tryAcquire() {
		t.Fatal("tryAcquire found no room after a release")
	}
}

// adoptRunning reconciles workers that are already running against capacity
// before a new start is admitted, and never lowers the count: a release that
// lands mid-count must not be forgotten.
func TestSlotsAdoptRunningReconcilesWithoutLowering(t *testing.T) {
	s := newSlots(3)
	s.adoptRunning(2)
	if running, _ := s.stats(); running != 2 {
		t.Fatalf("running = %d after adopting two workers, want 2", running)
	}
	if !s.tryAcquire() {
		t.Fatal("a pool of three refused a third worker after adopting two")
	}
	if s.tryAcquire() {
		t.Fatal("the pool admitted a fourth worker against a limit of three")
	}

	// A release between counting and adopting must survive the reconcile.
	s.release()
	s.adoptRunning(1)
	if running, _ := s.stats(); running != 2 {
		t.Fatalf("running = %d after a release and a stale adopt, want 2", running)
	}
}

// A release that frees a slot wakes whatever start-up recovery has queued. A
// release with nothing running frees nothing, so it must not wake a queued
// record into a slot that was never taken.
func TestSlotsReleaseWakesRecoveryOnlyWhenItFreesASlot(t *testing.T) {
	s := newSlots(1)
	var notified int
	s.setOnRelease(func() { notified++ })

	s.release()
	if notified != 0 {
		t.Fatalf("a release with nothing running notified recovery %d times, want 0", notified)
	}

	if !s.tryAcquire() {
		t.Fatal("tryAcquire found no room")
	}
	s.release()
	if notified != 1 {
		t.Fatalf("a release that freed a slot notified recovery %d times, want 1", notified)
	}
}
