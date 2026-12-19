package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestFactorySpawnWithATagAndNoSessionSettlesAsNotRun pins that a spawn whose
// ownership tag was persisted but that never got a session (a failed
// startRuntime or session/new, which leaves the tagged agent record behind with
// an empty SessionID) settles as a definite failure instead of staying
// uncertain forever, so the retry is admitted.
func TestFactorySpawnWithATagAndNoSessionSettlesAsNotRun(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.Update(i.ID, "prepare-tagged-spawn", i.Version, json.RawMessage(`{"kind":"prepare"}`), func(dst *FactoryItem) error {
		dst.State = "preparing"
		dst.BaseSHA = "base"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.Effects = []FactoryEffect{{ID: "spawn-id", Kind: "spawn", Status: "uncertain", WorkerRole: "implementer"}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The tag exists as an agent record, but the spawn never gave it a
	// session: that is what fleet.go leaves behind for a failed startRuntime
	// or session/new.
	obs := FactoryObservation{Workers: []FactoryWorker{{
		AgentID: "a", Role: "implementer", SpawnEffectID: "spawn-id",
	}}}
	c := NewFactoryController(s, &recoveryEffects{observation: obs}, time.Now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Effects[0].Status != "completed" || got.Effects[0].Outcome == nil || !strings.Contains(got.Effects[0].Outcome.Error, "spawn did not run") {
		t.Fatalf("a tagged agent with no session did not settle as not run: %+v", got.Effects[0])
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("the spawn failure is not actionable: %+v", got.Decision)
	}
	actions := factoryAdmittedActions(got, nil, nil, time.Now())
	if !factoryActionOffered(actions, "retry") {
		t.Fatalf("the retry was not admitted after the spawn settled: %+v", actions)
	}
}
