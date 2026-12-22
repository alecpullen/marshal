package service

import (
	"context"
	"sync"

	"marshal/internal/preferences"
)

// stubPreferenceLedger is a scripted preferences.Ledger: every method records
// its name and calls the matching callback when one is set.
type stubPreferenceLedger struct {
	mu             sync.Mutex
	calls          []string
	hostID         string
	listFn         func(context.Context) ([]preferences.Record, error)
	activeFn       func(context.Context) ([]preferences.Record, error)
	proposeFn      func(context.Context, preferences.ProposeInput) (preferences.Record, bool, error)
	proposalForFn  func(context.Context, int64, string, string, int) (preferences.Record, bool, error)
	createManualFn func(context.Context, string) (preferences.Record, bool, error)
	editFn         func(context.Context, string, int64, string) (preferences.Record, error)
	approveFn      func(context.Context, preferences.ApproveInput) (preferences.Record, bool, error)
	dismissFn      func(context.Context, string, int64) (preferences.Record, error)
	forgetFn       func(context.Context, string, int64) (preferences.Record, error)
	convertFn      func(context.Context, int64, int64, string) (preferences.Record, bool, error)
}

var _ preferences.Ledger = (*stubPreferenceLedger)(nil)

func (s *stubPreferenceLedger) record(name string) {
	s.mu.Lock()
	s.calls = append(s.calls, name)
	s.mu.Unlock()
}

func (s *stubPreferenceLedger) count(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c == name {
			n++
		}
	}
	return n
}

func (s *stubPreferenceLedger) callNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *stubPreferenceLedger) HostID() string {
	s.record("HostID")
	if s.hostID != "" {
		return s.hostID
	}
	return "host-1"
}

func (s *stubPreferenceLedger) List(ctx context.Context) ([]preferences.Record, error) {
	s.record("List")
	if s.listFn != nil {
		return s.listFn(ctx)
	}
	return nil, nil
}

func (s *stubPreferenceLedger) Active(ctx context.Context) ([]preferences.Record, error) {
	s.record("Active")
	if s.activeFn != nil {
		return s.activeFn(ctx)
	}
	return nil, nil
}

func (s *stubPreferenceLedger) Propose(ctx context.Context, in preferences.ProposeInput) (preferences.Record, bool, error) {
	s.record("Propose")
	if s.proposeFn != nil {
		return s.proposeFn(ctx, in)
	}
	return preferences.Record{}, false, nil
}

func (s *stubPreferenceLedger) ProposalFor(ctx context.Context, projectID int64, sessionID, reflectionID string, candidateIdx int) (preferences.Record, bool, error) {
	s.record("ProposalFor")
	if s.proposalForFn != nil {
		return s.proposalForFn(ctx, projectID, sessionID, reflectionID, candidateIdx)
	}
	return preferences.Record{}, false, nil
}

func (s *stubPreferenceLedger) CreateManual(ctx context.Context, text string) (preferences.Record, bool, error) {
	s.record("CreateManual")
	if s.createManualFn != nil {
		return s.createManualFn(ctx, text)
	}
	return preferences.Record{}, false, nil
}

func (s *stubPreferenceLedger) Edit(ctx context.Context, id string, revision int64, text string) (preferences.Record, error) {
	s.record("Edit")
	if s.editFn != nil {
		return s.editFn(ctx, id, revision, text)
	}
	return preferences.Record{}, nil
}

func (s *stubPreferenceLedger) Approve(ctx context.Context, in preferences.ApproveInput) (preferences.Record, bool, error) {
	s.record("Approve")
	if s.approveFn != nil {
		return s.approveFn(ctx, in)
	}
	return preferences.Record{}, false, nil
}

func (s *stubPreferenceLedger) Dismiss(ctx context.Context, id string, revision int64) (preferences.Record, error) {
	s.record("Dismiss")
	if s.dismissFn != nil {
		return s.dismissFn(ctx, id, revision)
	}
	return preferences.Record{}, nil
}

func (s *stubPreferenceLedger) Forget(ctx context.Context, id string, revision int64) (preferences.Record, error) {
	s.record("Forget")
	if s.forgetFn != nil {
		return s.forgetFn(ctx, id, revision)
	}
	return preferences.Record{}, nil
}

func (s *stubPreferenceLedger) Convert(ctx context.Context, projectID, suggestionID int64, lesson string) (preferences.Record, bool, error) {
	s.record("Convert")
	if s.convertFn != nil {
		return s.convertFn(ctx, projectID, suggestionID, lesson)
	}
	return preferences.Record{}, false, nil
}
