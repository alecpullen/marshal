package bridge

import (
	"context"
	"testing"
	"time"
)

// restartBootEffects is a scripted adapter that names the daemon boot it
// dispatches under, which is the half of the restart proof a scripted adapter
// otherwise cannot supply. An adapter that names no boot — every other test
// double — leaves every effect bootless, and the person still decides.
type restartBootEffects struct{ boot string }

func (f *restartBootEffects) FactoryBootID() string { return f.boot }

func (f *restartBootEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}

func (f *restartBootEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, nil
}

// casualtyItem is an item whose newest effect was dispatched by the boot named
// and is now uncertain, with the worker the effect ran on.
func casualtyItem(boot, kind string) FactoryItem {
	w := FactoryWorker{AgentID: "implementer", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
	return FactoryItem{
		ID: "item", State: "recovering",
		Workers: []FactoryWorker{w},
		Effects: []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: kind + "-1", Kind: kind, Status: "uncertain", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w,
				ExpectedBase: "base", ExpectedHead: "head", BootID: boot, CreatedAt: time.Now()},
		},
		Decision: &FactoryDecision{ID: "decision-1", Kind: "recovery", CreatedAt: time.Now()},
	}
}

// TestFactoryRestartProofNeedsBothHalves is the proof (design D1): an effect is
// the factory's to recover only when the boot that dispatched it is gone and the
// fleet positively accounts for its worker with no runtime behind it. Every
// other case keeps the question it raised, because nothing in the journal says
// the restart is what left the effect in flight.
func TestFactoryRestartProofNeedsBothHalves(t *testing.T) {
	for _, tc := range []struct {
		name        string
		effectBoot  string
		adapterBoot string
		observation FactoryObservation
		want        bool
	}{
		{
			name:       "earlier boot, worker absent",
			effectBoot: "boot-1", adapterBoot: "boot-2",
			observation: FactoryObservation{AbsentWorkers: []string{"implementer"}},
			want:        true,
		},
		{
			name:       "same boot",
			effectBoot: "boot-2", adapterBoot: "boot-2",
			observation: FactoryObservation{AbsentWorkers: []string{"implementer"}},
			want:        false,
		},
		{
			name:       "no boot recorded",
			effectBoot: "", adapterBoot: "boot-2",
			observation: FactoryObservation{AbsentWorkers: []string{"implementer"}},
			want:        false,
		},
		{
			name:       "no boot to compare with",
			effectBoot: "boot-1", adapterBoot: "",
			observation: FactoryObservation{AbsentWorkers: []string{"implementer"}},
			want:        false,
		},
		{
			name:       "runtime unknown",
			effectBoot: "boot-1", adapterBoot: "boot-2",
			observation: FactoryObservation{Error: "runtime read failed"},
			want:        false,
		},
		{
			name:       "worker present",
			effectBoot: "boot-1", adapterBoot: "boot-2",
			observation: FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
			want:        false,
		},
		{
			name:       "an effect that is not in flight",
			effectBoot: "boot-1", adapterBoot: "boot-2",
			observation: FactoryObservation{AbsentWorkers: []string{"implementer"}},
			want:        false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := casualtyItem(tc.effectBoot, "review")
			if tc.name == "an effect that is not in flight" {
				item.Effects[len(item.Effects)-1].Status = "prepared"
			}
			c := NewFactoryController(nil, &restartBootEffects{boot: tc.adapterBoot}, time.Now)
			boot, ok := c.factoryRestartCasualty(item, item.Effects[len(item.Effects)-1], tc.observation)
			if ok != tc.want {
				t.Fatalf("proved=%v, want %v (boot %q)", ok, tc.want, boot)
			}
			if ok && boot != tc.adapterBoot {
				t.Fatalf("the proof named boot %q, want the running %q", boot, tc.adapterBoot)
			}
		})
	}
}

// TestFactoryRestartProofStopsAfterOneRecovery is the proof's bound (design D1):
// an effect the factory already recovered once, and that is uncertain again, is
// the person's. A recovery that does not stick cannot loop.
func TestFactoryRestartProofStopsAfterOneRecovery(t *testing.T) {
	for _, kind := range []string{factoryAttestationKind, factoryRestartRecoveryKind} {
		t.Run(kind, func(t *testing.T) {
			item := casualtyItem("boot-1", "review")
			item.History = append(item.History, FactoryEvent{At: time.Now(), Kind: kind, EffectID: "review-1",
				Message: "a restart left the review in flight (boot boot-2)"})
			c := NewFactoryController(nil, &restartBootEffects{boot: "boot-2"}, time.Now)
			if _, ok := c.factoryRestartCasualty(item, item.Effects[len(item.Effects)-1],
				FactoryObservation{AbsentWorkers: []string{"implementer"}}); ok {
				t.Fatal("an effect the factory already recovered was proved recoverable a second time")
			}
		})
	}
}

// TestFactoryRestartProofReadsTheItemsWorker: an effect the bridge runs itself
// names no worker, so the proof reads the item's newest worker — the one whose
// checkout and session the step used.
func TestFactoryRestartProofReadsTheItemsWorker(t *testing.T) {
	item := casualtyItem("boot-1", "publish")
	item.Effects[len(item.Effects)-1].Worker = nil
	c := NewFactoryController(nil, &restartBootEffects{boot: "boot-2"}, time.Now)
	if _, ok := c.factoryRestartCasualty(item, item.Effects[len(item.Effects)-1],
		FactoryObservation{AbsentWorkers: []string{"implementer"}}); !ok {
		t.Fatal("a forge effect with no worker of its own was not proved recoverable through the item's worker")
	}
}
