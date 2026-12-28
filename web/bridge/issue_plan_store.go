package bridge

// issue_plan_store.go is what the daemon keeps about one issue it plans:
// which request asked for it, its thread and its attempt count, and the skip
// a person or the agent recorded. Everything else is read from the thread and
// its items.
//
// The records live in issue-plans.json in the daemon's private state
// directory, keyed by project ID and issue number, and every write is atomic.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const issuePlanStoreName = "issue-plans.json"

// issuePlanRecord is what Marshal keeps of one issue. Everything else is read
// from its thread and its items.
type issuePlanRecord struct {
	Ref         FactoryIssueRef `json:"ref"`
	RequestedBy *contract.Actor `json:"requestedBy,omitempty"`
	RequestedAt time.Time       `json:"requestedAt"`
	// Attempt counts the threads started for it, from 1.
	Attempt   int    `json:"attempt"`
	ThreadID  string `json:"threadId,omitempty"`
	SkipKind  string `json:"skipKind,omitempty"`
	SkipWords string `json:"skipWords,omitempty"`
}

func (r issuePlanRecord) clone() issuePlanRecord {
	out := r
	if r.RequestedBy != nil {
		by := *r.RequestedBy
		out.RequestedBy = &by
	}
	return out
}

// issuePlanStore keeps the records in issue-plans.json in the daemon's private
// state directory, by project ID and issue number. Every write is atomic.
type issuePlanStore struct {
	path string
	mu   sync.Mutex
	recs map[string]map[int]issuePlanRecord
}

// openIssuePlanStore reads the file, and answers an empty store when there is
// none. A file it cannot read is an error.
func openIssuePlanStore(stateDir string) (*issuePlanStore, error) {
	store := &issuePlanStore{
		path: filepath.Join(stateDir, issuePlanStoreName),
		recs: map[string]map[int]issuePlanRecord{},
	}
	data, err := os.ReadFile(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read issue plans: %v", ErrCoordinatorUnavailable, err)
	}
	var raw struct {
		Version int                                   `json:"version"`
		Records map[string]map[string]issuePlanRecord `json:"records"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%w: decode issue plans: %v", ErrCoordinatorUnavailable, err)
	}
	if raw.Version != 0 && raw.Version != 1 {
		return nil, fmt.Errorf("%w: issue plans version %d is not one this build can read", ErrCoordinatorUnavailable, raw.Version)
	}
	for projectID, byNumber := range raw.Records {
		project := map[int]issuePlanRecord{}
		for key, rec := range byNumber {
			number, perr := parseIssueNumberKey(key)
			if perr != nil {
				return nil, fmt.Errorf("%w: issue plans: %v", ErrCoordinatorUnavailable, perr)
			}
			project[number] = rec
		}
		store.recs[projectID] = project
	}
	return store, nil
}

func parseIssueNumberKey(key string) (int, error) {
	var number int
	if _, err := fmt.Sscanf(key, "%d", &number); err != nil || number <= 0 {
		return 0, fmt.Errorf("issue number %q is not valid", key)
	}
	if fmt.Sprintf("%d", number) != key {
		return 0, fmt.Errorf("issue number %q is not valid", key)
	}
	return number, nil
}

// Project answers a project's records, by number, as copies.
func (s *issuePlanStore) Project(projectID string) []issuePlanRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	byNumber := s.recs[projectID]
	out := make([]issuePlanRecord, 0, len(byNumber))
	for _, rec := range byNumber {
		out = append(out, rec.clone())
	}
	return out
}

// Update applies change to one record, a new one when there is none. change
// returning an error writes nothing.
func (s *issuePlanStore) Update(projectID string, number int, change func(*issuePlanRecord) error) error {
	if projectID == "" || number <= 0 {
		return fmt.Errorf("%w: issue plan needs a project and a positive number", errThreadInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	project, existed := s.recs[projectID]
	if project == nil {
		project = map[int]issuePlanRecord{}
	}
	rec, hadRec := project[number]
	if !hadRec {
		rec = issuePlanRecord{Ref: FactoryIssueRef{Number: number}}
	}
	next := rec.clone()
	if err := change(&next); err != nil {
		return err
	}
	project[number] = next
	s.recs[projectID] = project
	if err := s.writeLocked(); err != nil {
		if hadRec {
			project[number] = rec
		} else {
			delete(project, number)
		}
		if !existed && len(project) == 0 {
			delete(s.recs, projectID)
		}
		return err
	}
	return nil
}

func (s *issuePlanStore) writeLocked() error {
	raw := struct {
		Version int                                   `json:"version"`
		Records map[string]map[string]issuePlanRecord `json:"records"`
	}{Version: 1, Records: map[string]map[string]issuePlanRecord{}}
	for projectID, byNumber := range s.recs {
		project := map[string]issuePlanRecord{}
		for number, rec := range byNumber {
			project[fmt.Sprintf("%d", number)] = rec
		}
		raw.Records[projectID] = project
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("%w: encode issue plans: %v", ErrCoordinatorUnavailable, err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), coordinatorDirMode); err != nil {
		return fmt.Errorf("%w: create issue plans directory: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(s.path, data)
}
