package app

import (
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/rollover"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// recordingGenerationStore records which generations were ended.
type recordingGenerationStore struct {
	ended []string
}

func (s *recordingGenerationStore) BeginGeneration(db.Generation) error { return nil }
func (s *recordingGenerationStore) EndGeneration(id string, _ time.Time, _ string) error {
	s.ended = append(s.ended, id)
	return nil
}

func (s *recordingGenerationStore) ArchiveTurns(string, []db.ArchivedTurn, int, time.Time) error {
	return nil
}

func candidateTestRunner(t *testing.T, store *recordingGenerationStore, genID string) *agent.Runner {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	r := agent.NewRunner(nil, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "model")
	ctrl := &rollover.Controller{SessionID: "s", Store: store, Now: time.Now}
	ctrl.Resume(genID, 0, "", 0, 0)
	r.SetRollover(&agent.Rollover{Controller: ctrl, State: state})
	return r
}

// TestCloseCandidateRunnerSparesTheLiveGeneration pins the reload rollback
// guard: a candidate build that resumed the live runner's generation must not
// end that row when composeConversation fails. Only a generation nobody holds
// is closed.
func TestCloseCandidateRunnerSparesTheLiveGeneration(t *testing.T) {
	store := &recordingGenerationStore{}
	live := candidateTestRunner(t, store, "gen-live")
	candidate := candidateTestRunner(t, store, "gen-live")

	if err := closeCandidateRunner(candidate, live, nil, nil, nil); err != nil {
		t.Fatalf("closeCandidateRunner: %v", err)
	}
	if len(store.ended) != 0 {
		t.Fatalf("ended live generations %v, want none", store.ended)
	}

	own := candidateTestRunner(t, store, "gen-own")
	if err := closeCandidateRunner(own, live, nil, nil, nil); err != nil {
		t.Fatalf("closeCandidateRunner own generation: %v", err)
	}
	if len(store.ended) != 1 || store.ended[0] != "gen-own" {
		t.Fatalf("ended %v, want [gen-own]", store.ended)
	}
}
