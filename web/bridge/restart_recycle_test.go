package bridge

// This file pins the project child's recycle path: a restart that does not come
// back must not hold shutdown open, and one whose new generation never answered
// its handshake must be dropped rather than reported healthy.

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// TestRecycleProjectChildUnblocksOnFleetClose: a restart waiting on a generation
// that never comes back must not hold the sweep (and therefore shutdown) for the
// whole recycleTimeout once the fleet is closing.
func TestRecycleProjectChildUnblocksOnFleetClose(t *testing.T) {
	prev := recycleTimeout
	recycleTimeout = time.Minute
	t.Cleanup(func() { recycleTimeout = prev })

	f, fake, pc, _ := restartFleet(t)
	// A context of the test's own, so the only thing that can end the wait is
	// the fleet's close.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fakeResult(fake, "project/state", staleState())
	// The replacement generation cannot start, so the restart's marker never
	// closes: nothing brings a new generation up.
	fake.mu.Lock()
	fake.openFailFrom = 2
	fake.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		f.recycleProjectChild(ctx, pc, projectState{Stale: []string{"a new marshal build"}, Version: "v1"}, "v2")
	}()

	waitFor(t, 5*time.Second, "the recycle marker", func() bool {
		pc.mu.Lock()
		defer pc.mu.Unlock()
		return pc.recycling != nil
	})

	f.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the recycle waited out its full timeout instead of ending on the fleet's close")
	}
}

// TestRecycleProjectChildDropsUnreadyOnFailedReinit: the marker closing is not
// proof the restart worked. When the new generation's initialize fails, the
// child is unusable, and reporting it healthy would leave a child every attach
// then fails on.
func TestRecycleProjectChildDropsUnreadyOnFailedReinit(t *testing.T) {
	f, fake, _, root := restartFleet(t)
	ctx := ctlContext(t)
	fakeResult(fake, "project/state", staleState())
	f.checkBuild = func(ctx context.Context, bin string) (string, error) { return "v2", nil }

	// The restart reuses the same child, so the new generation's handshake
	// reaches this same handler: every initialize it sees is the restarted
	// one, and it refuses.
	var mu sync.Mutex
	inits := 0
	fake.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method != "initialize" {
			return nil, nil, false
		}
		mu.Lock()
		inits++
		mu.Unlock()
		return nil, &rpcError{Code: -32000, Message: "restart handshake refused"}, true
	}

	f.SweepRestarts(ctx, time.Now())

	mu.Lock()
	seen := inits
	mu.Unlock()
	if seen == 0 {
		t.Fatal("the restarted generation was never handshaken: the test proved nothing")
	}
	if entry, ok := projectEntry(f, root); ok {
		t.Fatalf("a child whose restart handshake failed was kept as healthy: %+v", entry)
	}
	fake.waitStopped(t, 5*time.Second)
}
