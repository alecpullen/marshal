package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// publishRecordingHost is a factoryHost that records ProduceResult and hands
// back a stated result. The embedded nil interface makes any other host call
// panic, which is what proves a publish is only produce-then-push.
type publishRecordingHost struct {
	factoryHost
	produced factoryHostResult
	err      error
	calls    *[]string
}

func (h *publishRecordingHost) ProduceResult(context.Context, FactoryItem, FactoryWorker, string) (factoryHostResult, error) {
	*h.calls = append(*h.calls, "produce")
	if h.err != nil {
		return factoryHostResult{}, h.err
	}
	return h.produced, nil
}

// MirrorTips and ReceiveBundle answer the local host's way: nothing travels to
// it (design H3, decision 3). A test that wants a bundle answers its own.
func (h *publishRecordingHost) MirrorTips(context.Context, FactoryItem) (factoryMirrorTips, error) {
	return factoryMirrorTips{Refs: map[string]string{}}, nil
}

func (h *publishRecordingHost) ReceiveBundle(context.Context, FactoryItem, factoryBundleResult) error {
	return nil
}

// TestPublishProducesThenPushes pins the publish split of design H2 decision 2:
// the host produces the result, and the home pushes it. The two steps are
// observed in order and the home receives exactly the host's head and tree.
func TestPublishProducesThenPushes(t *testing.T) {
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn-1"}
	item := FactoryItem{
		ID:      "item-1",
		Branch:  "marshal/factory/item-1",
		Workers: []FactoryWorker{worker},
	}
	effect := FactoryEffect{ID: "publish-1", Kind: "publish", WorkerRole: "implementer", Worker: &worker}

	t.Run("the home pushes the host's result", func(t *testing.T) {
		var order []string
		var pushedHead, pushedTree, pushedExpected string
		var pushedLease bool
		host := &publishRecordingHost{
			produced: factoryHostResult{HeadSHA: "produced-head", TreeSHA: "produced-tree"},
			calls:    &order,
		}
		fx := &factoryEffects{
			fleet: &Fleet{},
			hosts: map[string]factoryHost{factoryHostLocal: host},
			publishResult: func(_ context.Context, _ FactoryItem, w FactoryWorker, head, tree, expected string, lease bool) (string, string, error) {
				order = append(order, "push")
				if w.AgentID != worker.AgentID {
					t.Errorf("push worker = %q, want %q", w.AgentID, worker.AgentID)
				}
				pushedHead, pushedTree, pushedExpected, pushedLease = head, tree, expected, lease
				return head, tree, nil
			},
		}
		out, err := fx.Execute(context.Background(), item, effect)
		if err != nil {
			t.Fatalf("publish: %v", err)
		}
		if len(order) != 2 || order[0] != "produce" || order[1] != "push" {
			t.Fatalf("order = %v, want produce then push", order)
		}
		if pushedHead != "produced-head" || pushedTree != "produced-tree" {
			t.Fatalf("home pushed %q/%q, want the host's produced result", pushedHead, pushedTree)
		}
		if pushedExpected != "" || pushedLease {
			t.Fatalf("first publish pushed expected=%q lease=%v, want none", pushedExpected, pushedLease)
		}
		if !out.Confirmed || out.HeadSHA != "produced-head" || out.TreeSHA != "produced-tree" {
			t.Fatalf("outcome = %+v, want the produced result confirmed", out)
		}
	})

	t.Run("a host that cannot produce pushes nothing", func(t *testing.T) {
		var order []string
		host := &publishRecordingHost{
			err:   errors.New("checkout is dirty"),
			calls: &order,
		}
		fx := &factoryEffects{
			fleet: &Fleet{},
			hosts: map[string]factoryHost{factoryHostLocal: host},
			publishResult: func(context.Context, FactoryItem, FactoryWorker, string, string, string, bool) (string, string, error) {
				order = append(order, "push")
				return "", "", nil
			},
		}
		_, err := fx.Execute(context.Background(), item, effect)
		if err == nil || !errors.Is(err, ErrFactoryUncertain) || !strings.Contains(err.Error(), "checkout is dirty") {
			t.Fatalf("publish err = %v, want an uncertain produce failure", err)
		}
		if len(order) != 1 || order[0] != "produce" {
			t.Fatalf("calls = %v, want only produce", order)
		}
	})
}
