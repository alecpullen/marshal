package daemon

import (
	"testing"
	"time"

	"marshal/web/bridge/drainstate"
)

// TestLauncherStartsTheRunningGenerationWhileADrainWaits holds the launcher to
// the design's rule that a staged pair is a target, not an admission
// (docs/daemon/durable-restart-drain.md, "Durability and failed activation"): a
// service-manager restart in the middle of a drain runs the generation that was
// running, and the drain goes on waiting for its own.
//
// On a real host the launcher instead started the staged pair, because the
// catalog named no active pair and fell back to the pair staged before the
// latest one, which a second staging of identical bytes had made the target
// itself.
func TestLauncherStartsTheRunningGenerationWhileADrainWaits(t *testing.T) {
	waiting := []string{
		drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseTargetChanged,
		drainstate.PhaseWithdrawing, drainstate.PhaseWithdrawn,
	}

	t.Run("the catalog's active pair is what runs", func(t *testing.T) {
		for _, phase := range waiting {
			f := newLaunchFixture(t, DefaultInstance)
			running := f.candidate
			if err := drainstate.SetActive(f.paths.StateDir, running.Pair); err != nil {
				t.Fatalf("SetActive: %v", err)
			}
			target := f.stage(t.TempDir(), "dev-target")
			f.saveRecord(phase, false, target.Pair, "drain-1")

			decision, err := PrepareGeneration(f.entry())
			if err != nil {
				t.Fatalf("%s: PrepareGeneration: %v", phase, err)
			}
			if decision.Recovery || decision.Pair.ID != running.ID {
				t.Fatalf("%s: the launcher selected %q (recovery %v), want the running %q, not the staged %q",
					phase, decision.Pair.ID, decision.Recovery, running.ID, target.ID)
			}
		}
	})

	t.Run("the pair the operation replaces is the running one when the catalog names none", func(t *testing.T) {
		f := newLaunchFixture(t, DefaultInstance)
		running := f.candidate
		// Another pair was staged in between, so the order pairs were staged in
		// no longer says which one is running.
		f.stage(t.TempDir(), "dev-in-between")
		target := f.stage(t.TempDir(), "dev-target")

		now := time.Now().UTC()
		rec := drainstate.Record{
			Phase: drainstate.PhaseDraining, RequestID: "drain-2", Target: target.Pair,
			Previous: running.Pair, RequestedAt: now, UpdatedAt: now,
		}
		if err := f.store.CompareAndSave(0, rec); err != nil {
			t.Fatalf("save the record: %v", err)
		}
		decision, err := PrepareGeneration(f.entry())
		if err != nil {
			t.Fatalf("PrepareGeneration: %v", err)
		}
		if decision.Pair.ID != running.ID {
			t.Fatalf("the launcher selected %q, want the pair the operation records as running, %q", decision.Pair.ID, running.ID)
		}
	})
}

// TestAdoptionAndRecoveryRecordTheRunningGeneration: the catalog's active pair
// is written where a generation is known to be running, so retention and the
// launcher have a fact to read rather than an order to infer.
func TestAdoptionAndRecoveryRecordTheRunningGeneration(t *testing.T) {
	f := newLaunchFixture(t, DefaultInstance)
	legacy := UnitSpec{Webbridge: "/opt/install/webbridge", Marshal: "/opt/install/marshal", Paths: f.paths}
	adopted, err := AdoptGeneration(f.paths, legacy, nil)
	if err != nil {
		t.Fatalf("AdoptGeneration: %v", err)
	}
	catalog, err := drainstate.LoadCatalog(f.paths.StateDir)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if catalog.Active.ID != adopted.Pair.ID || catalog.Active.Digest == "" || catalog.Active.HostDigest == "" {
		t.Fatalf("the adopted catalog's active pair = %+v, want the seeded %q with its digests", catalog.Active, adopted.Pair.ID)
	}

	// A failed activation, then the operator selects another verified pair.
	failed := f.stage(t.TempDir(), "dev-unready")
	chosen := f.stage(t.TempDir(), "dev-chosen")
	f.saveRecord(drainstate.PhaseActivating, true, failed.Pair, "drain-9")
	if _, err := RecoverGeneration(f.entry(), "drain-9", chosen.ID); err != nil {
		t.Fatalf("RecoverGeneration: %v", err)
	}
	catalog, err = drainstate.LoadCatalog(f.paths.StateDir)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if catalog.Active.ID != chosen.ID {
		t.Fatalf("the catalog's active pair after recovery = %q, want the selected %q", catalog.Active.ID, chosen.ID)
	}
}
