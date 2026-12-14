package bridge

// This file pins the runtime lookups' read of a runtime's spawn error against a
// concurrent failed recovery. The error is written under f.mu and read under
// f.mu, so -race must stay clean while a lookup answers.

import (
	"errors"
	"sync"
	"testing"
)

// TestRuntimeLookupSpawnErrNoRace drives every runtime lookup while a failed
// recovery keeps re-marking one runtime's spawn error. The lookups must read the
// error in the same critical section as the map lookup; reading it after the
// unlock is a data race and can report a failed start as healthy.
func TestRuntimeLookupSpawnErrNoRace(t *testing.T) {
	f := testFleet(t)
	rt := &agentRuntime{id: "a1", root: "/p/a1"}
	f.mu.Lock()
	f.runtimes["a1"] = rt
	f.sessionAgent["sess_1"] = "a1"
	f.mu.Unlock()

	cause := errors.New("the failed attempt's runtime will not confirm its exit")

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// The writer: a recovery that cannot prove its runtime gone keeps the
	// runtime and marks it, exactly as abandonRecovery does.
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(stop)
		for i := 0; i < 500; i++ {
			if err := f.retainFailedRecovery("a1", rt, cause); err == nil {
				t.Error("retainFailedRecovery reported no error")
				return
			}
		}
	}()

	// The readers: every lookup that answers a published runtime's state.
	readers := []func(){
		func() { _, _ = f.runtimeForAgent("a1") },
		func() { _, _, _ = f.attachTargetFor("a1") },
		func() { _, _ = f.runtimeForRoot("/p/a1") },
		func() { _, _ = f.liveRuntimeForSession("sess_1") },
	}
	for _, read := range readers {
		wg.Add(1)
		go func(read func()) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					read()
				}
			}
		}(read)
	}
	wg.Wait()

	// With the writes settled the lookups report the marked failure rather
	// than the runtime, so nothing reads a failed start as live.
	if _, err := f.runtimeForAgent("a1"); !errors.Is(err, cause) {
		t.Fatalf("runtimeForAgent = %v, want the retained spawn error", err)
	}
	if _, _, err := f.attachTargetFor("a1"); !errors.Is(err, cause) {
		t.Fatalf("attachTargetFor = %v, want the retained spawn error", err)
	}
	if _, err := f.runtimeForRoot("/p/a1"); !errors.Is(err, cause) {
		t.Fatalf("runtimeForRoot = %v, want the retained spawn error", err)
	}
	if _, err := f.liveRuntimeForSession("sess_1"); !errors.Is(err, cause) {
		t.Fatalf("liveRuntimeForSession = %v, want the retained spawn error", err)
	}
}
