package bridge

// thread_store.go is the durable half of a thread: one folder per thread under
// the daemon's private state directory, written atomically so a bridge that dies
// at any point leaves either the whole thread or nothing.
//
// A folder holds thread.json (the record), pending.json (the one message not yet
// handed to the agent), recent.json (the person's last messages, kept for a
// session that has to start again) and work/ (the agent's working directory).
// Create writes all of it under a temporary name and renames the folder into
// place, so a reader never finds a thread without its first message.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

const (
	threadStateSubpath  = "threads/v1"
	threadRecordName    = "thread.json"
	threadPendingName   = "pending.json"
	threadRecentName    = "recent.json"
	threadUnsentName    = "unsent.json"
	threadWorkName      = "work"
	threadVersion       = 1
	threadRecentCount   = 20
	threadRecentLimit   = 4 << 10 // bytes kept of one message
	threadTitleLimit    = 200
	threadFirstTitleLen = 60 // runes of the first line used until a title is generated
)

var (
	errThreadNotFound          = errors.New("bridge: unknown thread")
	errThreadConflict          = errors.New("bridge: thread request id reused with different content")
	errThreadClosed            = errors.New("bridge: the thread is closed")
	errThreadBusy              = errors.New("bridge: the thread already has a message on its way")
	errThreadInput             = errors.New("bridge: invalid thread request")
	errThreadUnknownProject    = errors.New("bridge: thread names an unknown project")
	errThreadUnsupportedRunner = errors.New("bridge: this runner cannot run a thread yet")
	errThreadSubmitted         = errors.New("bridge: the thread has submitted items")
)

// threadRecord is what thread.json holds.
type threadRecord struct {
	Version     int               `json:"version"`
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	TitleByUser bool              `json:"titleByUser,omitempty"`
	ProjectIDs  []string          `json:"projectIds,omitempty"`
	Runner      string            `json:"runner,omitempty"`
	Options     map[string]string `json:"options,omitempty"` // not yet applied to a session
	SessionID   string            `json:"sessionId,omitempty"`
	Closed      bool              `json:"closed,omitempty"`
	Failure     string            `json:"failure,omitempty"` // the last failure's reason
	// ItemIDs are the drafts this thread created, for display.
	ItemIDs     []string   `json:"itemIds,omitempty"`
	RestartedAt *time.Time `json:"restartedAt,omitempty"`
	// NoticeRequestID is the pending request the restart notice was added to.
	// NoticeText is the whole composed text that was first sent, and
	// NoticeSource is sendFingerprint of the person's own message without the
	// notice. All three are written once, before the send, and never rewritten
	// for that request ID, so a resend carries the same body as its receipt
	// rather than rebuilding it from the mutable recent list.
	NoticeRequestID string          `json:"noticeRequestId,omitempty"`
	NoticeText      string          `json:"noticeText,omitempty"`
	NoticeSource    string          `json:"noticeSource,omitempty"`
	StartedBy       *contract.Actor `json:"startedBy,omitempty"`
	// Issue is the issue this thread plans, absent for a thread a person started.
	Issue *contract.FactoryIssueRef `json:"issue,omitempty"`
	// Sources are the folders the thread's session was last opened on, kept so
	// a copy still being read is not removed.
	Sources   []string  `json:"sources,omitempty"`
	RequestID string    `json:"requestId"`
	Digest    string    `json:"digest"` // of the create request
	Revision  uint64    `json:"revision"`
	CreatedAt time.Time `json:"createdAt"`
	ActiveAt  time.Time `json:"activeAt"`
}

// threadStore owns threads on disk. Every mutation is serialized under one
// mutex and is durable before it is observable in memory.
type threadStore struct {
	dir string
	now func() time.Time

	mu       sync.Mutex
	records  map[string]threadRecord
	requests map[string]string // request id -> thread id
}

// openThreadStore reads every thread under stateDir. A folder whose record cannot
// be read is logged and left on disk, and the other threads still load.
func openThreadStore(stateDir string, now func() time.Time) (*threadStore, error) {
	if now == nil {
		now = time.Now
	}
	s := &threadStore{
		dir:      filepath.Join(stateDir, threadStateSubpath),
		now:      now,
		records:  map[string]threadRecord{},
		requests: map[string]string{},
	}
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read threads: %v", ErrCoordinatorUnavailable, err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		// A folder a crash left mid-create is removed, and nothing else: a
		// damaged real thread stays on disk for a person to inspect.
		if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
			_ = os.RemoveAll(filepath.Join(s.dir, name))
			continue
		}
		if strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(s.dir, name, threadRecordName)
		data, err := os.ReadFile(path)
		if err != nil {
			slog.Default().Warn("webbridge: a thread record could not be read, leaving it on disk",
				"thread", name, "err", err)
			continue
		}
		var rec threadRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			slog.Default().Warn("webbridge: a thread record could not be decoded, leaving it on disk",
				"thread", name, "err", err)
			continue
		}
		if rec.Version > threadVersion || rec.ID == "" || rec.ID != name {
			slog.Default().Warn("webbridge: a thread record is not one this build can read, leaving it on disk",
				"thread", name, "version", rec.Version)
			continue
		}
		s.records[rec.ID] = rec
		if rec.RequestID != "" {
			s.requests[rec.RequestID] = rec.ID
		}
	}
	return s, nil
}

// List returns every thread, newest ActiveAt first.
func (s *threadStore) List() []threadRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]threadRecord, 0, len(s.records))
	for _, rec := range s.records {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ActiveAt.Equal(out[j].ActiveAt) {
			return out[i].ActiveAt.After(out[j].ActiveAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns one thread.
func (s *threadStore) Get(id string) (threadRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[id]
	if !ok {
		return threadRecord{}, errThreadNotFound
	}
	return rec, nil
}

// threadCreateDigest is the canonical identity of one create request's content.
func threadCreateDigest(req contract.ThreadCreateRequest) string {
	payload, _ := json.Marshal(req)
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// threadFirstTitle is the first non-blank line of text, trimmed, cut to
// threadFirstTitleLen runes with an ellipsis when it was cut.
func threadFirstTitle(text string) string {
	line := ""
	for _, raw := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			line = trimmed
			break
		}
	}
	runes := []rune(line)
	if len(runes) > threadFirstTitleLen {
		return string(runes[:threadFirstTitleLen]) + "…"
	}
	return line
}

// Create stores the thread and its first message, or answers the thread the same
// request made before (created is false). The folder is written in full under a
// temporary name and renamed into place, so a thread never exists without its message.
func (s *threadStore) Create(req contract.ThreadCreateRequest, by *contract.Actor) (threadRecord, bool, error) {
	return s.create(req, by, nil, "")
}

// CreateForIssue is Create for a thread that plans an issue: it stores the
// reference and the title with the thread.
func (s *threadStore) CreateForIssue(req contract.ThreadCreateRequest, by *contract.Actor, issue FactoryIssueRef, title string) (threadRecord, error) {
	ref := issue
	rec, _, err := s.create(req, by, &ref, title)
	return rec, err
}

func (s *threadStore) create(req contract.ThreadCreateRequest, by *contract.Actor, issue *contract.FactoryIssueRef, title string) (threadRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	requestID := strings.TrimSpace(req.Message.RequestID)
	if !validCoordinatorRequestID(requestID) {
		return threadRecord{}, false, fmt.Errorf("%w: message requestId is required, printable and short", errThreadInput)
	}
	if strings.TrimSpace(req.Message.Text) == "" {
		return threadRecord{}, false, fmt.Errorf("%w: message text is required", errThreadInput)
	}
	req.Message.RequestID = requestID
	digest := threadCreateDigest(req)
	if id, ok := s.requests[requestID]; ok {
		rec, held := s.records[id]
		if !held {
			return threadRecord{}, false, fmt.Errorf("%w: request %s names no stored thread", ErrCoordinatorUnavailable, requestID)
		}
		if rec.Digest != digest {
			return threadRecord{}, false, errThreadConflict
		}
		return rec, false, nil
	}
	id, err := coordinatorRandomID()
	if err != nil {
		return threadRecord{}, false, err
	}
	now := s.now().UTC()
	rec := threadRecord{
		Version:   threadVersion,
		ID:        id,
		Title:     threadFirstTitle(req.Message.Text),
		Runner:    req.Runner,
		Options:   cloneThreadOptions(req.Options),
		StartedBy: by,
		RequestID: requestID,
		Digest:    digest,
		Revision:  1,
		CreatedAt: now,
		ActiveAt:  now,
	}
	if issue != nil {
		ref := *issue
		rec.Issue = &ref
		rec.Title = title
		rec.TitleByUser = true
	}
	if projectID := strings.TrimSpace(req.ProjectID); projectID != "" {
		rec.ProjectIDs = []string{projectID}
	}
	recordData, err := json.Marshal(rec)
	if err != nil {
		return threadRecord{}, false, fmt.Errorf("%w: encode thread: %v", ErrCoordinatorUnavailable, err)
	}
	pendingData, err := json.Marshal(req.Message)
	if err != nil {
		return threadRecord{}, false, fmt.Errorf("%w: encode thread message: %v", ErrCoordinatorUnavailable, err)
	}
	if err := os.MkdirAll(s.dir, coordinatorDirMode); err != nil {
		return threadRecord{}, false, fmt.Errorf("%w: create threads directory: %v", ErrCoordinatorUnavailable, err)
	}
	tmp := filepath.Join(s.dir, "."+id+".tmp")
	final := filepath.Join(s.dir, id)
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(filepath.Join(tmp, threadWorkName), coordinatorDirMode); err != nil {
		return threadRecord{}, false, fmt.Errorf("%w: create thread directory: %v", ErrCoordinatorUnavailable, err)
	}
	fail := func(err error) (threadRecord, bool, error) {
		_ = os.RemoveAll(tmp)
		return threadRecord{}, false, err
	}
	if err := coordinatorWriteAtomic(filepath.Join(tmp, threadRecordName), recordData); err != nil {
		return fail(err)
	}
	if err := coordinatorWriteAtomic(filepath.Join(tmp, threadPendingName), pendingData); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return fail(fmt.Errorf("%w: place thread folder: %v", ErrCoordinatorUnavailable, err))
	}
	if d, err := os.Open(s.dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	s.records[rec.ID] = rec
	s.requests[requestID] = rec.ID
	return rec, true, nil
}

// ByRequest finds the thread a create request made.
func (s *threadStore) ByRequest(requestID string) (threadRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.requests[strings.TrimSpace(requestID)]
	if !ok {
		return threadRecord{}, false
	}
	rec, held := s.records[id]
	return rec, held
}

func cloneThreadOptions(options map[string]string) map[string]string {
	if len(options) == 0 {
		return nil
	}
	out := make(map[string]string, len(options))
	for k, v := range options {
		out[k] = v
	}
	return out
}

// Update applies change to one record and writes it before it is visible. It adds one
// to Revision. change returning false writes nothing.
func (s *threadStore) Update(id string, change func(*threadRecord) bool) (threadRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[id]
	if !ok {
		return threadRecord{}, errThreadNotFound
	}
	next := rec
	next.ProjectIDs = append([]string(nil), rec.ProjectIDs...)
	next.ItemIDs = append([]string(nil), rec.ItemIDs...)
	next.Options = cloneThreadOptions(rec.Options)
	if rec.RestartedAt != nil {
		at := *rec.RestartedAt
		next.RestartedAt = &at
	}
	if rec.StartedBy != nil {
		by := *rec.StartedBy
		next.StartedBy = &by
	}
	if rec.Issue != nil {
		issue := *rec.Issue
		next.Issue = &issue
	}
	if !change(&next) {
		return rec, nil
	}
	next.ID = rec.ID
	next.RequestID = rec.RequestID
	next.Digest = rec.Digest
	next.CreatedAt = rec.CreatedAt
	next.Revision = rec.Revision + 1
	data, err := json.Marshal(next)
	if err != nil {
		return threadRecord{}, fmt.Errorf("%w: encode thread: %v", ErrCoordinatorUnavailable, err)
	}
	if err := coordinatorWriteAtomic(filepath.Join(s.dir, id, threadRecordName), data); err != nil {
		return threadRecord{}, err
	}
	s.records[id] = next
	return next, nil
}

// PutPending stores the one message waiting for the agent. The same request ID again is
// not an error; another one while a message waits is errThreadBusy.
func (s *threadStore) PutPending(id string, msg contract.PromptRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return errThreadNotFound
	}
	requestID := strings.TrimSpace(msg.RequestID)
	if !validCoordinatorRequestID(requestID) {
		return fmt.Errorf("%w: message requestId is required, printable and short", errThreadInput)
	}
	if strings.TrimSpace(msg.Text) == "" {
		return fmt.Errorf("%w: message text is required", errThreadInput)
	}
	msg.RequestID = requestID
	current, ok, err := s.readPendingLocked(id)
	if err != nil {
		return err
	}
	if ok {
		if current.RequestID == requestID {
			if !sameThreadMessage(current, msg) {
				return errThreadConflict
			}
			return nil
		}
		// A person's message replaces one of the daemon's own updates: a person
		// is never told the thread is busy because of an update. The question
		// is not in Told, so a later pass wakes the thread again.
		if !threadIsUpdateID(current.RequestID) || threadIsUpdateID(requestID) {
			return errThreadBusy
		}
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("%w: encode thread message: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(filepath.Join(s.dir, id, threadPendingName), data)
}

// Pending returns the message waiting for the agent, if one is.
func (s *threadStore) Pending(id string) (msg contract.PromptRequest, ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, held := s.records[id]; !held {
		return contract.PromptRequest{}, false, errThreadNotFound
	}
	return s.readPendingLocked(id)
}

func (s *threadStore) readPendingLocked(id string) (contract.PromptRequest, bool, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, id, threadPendingName))
	if errors.Is(err, os.ErrNotExist) {
		return contract.PromptRequest{}, false, nil
	}
	if err != nil {
		return contract.PromptRequest{}, false, fmt.Errorf("%w: read pending message: %v", ErrCoordinatorUnavailable, err)
	}
	var msg contract.PromptRequest
	if err := json.Unmarshal(data, &msg); err != nil {
		return contract.PromptRequest{}, false, fmt.Errorf("%w: decode pending message: %v", ErrCoordinatorUnavailable, err)
	}
	return msg, true, nil
}

// ClearPending removes the waiting message when its request ID is requestID, and adds
// its text to the recent messages.
func (s *threadStore) ClearPending(id, requestID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return errThreadNotFound
	}
	msg, ok, err := s.readPendingLocked(id)
	if err != nil {
		return err
	}
	if !ok || msg.RequestID != requestID {
		return nil
	}
	path := filepath.Join(s.dir, id, threadPendingName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove pending message: %v", ErrCoordinatorUnavailable, err)
	}
	recent, err := s.readRecentLocked(id)
	if err != nil {
		return err
	}
	if threadIsUpdateID(msg.RequestID) {
		// An update is not the person's: the recent messages are theirs alone.
		return nil
	}
	recent = append(recent, truncateThreadText(msg.Text, threadRecentLimit))
	if len(recent) > threadRecentCount {
		recent = recent[len(recent)-threadRecentCount:]
	}
	data, err := json.Marshal(recent)
	if err != nil {
		return fmt.Errorf("%w: encode recent messages: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(filepath.Join(s.dir, id, threadRecentName), data)
}

// sameThreadMessage reports whether two prompt requests carry the same content.
func sameThreadMessage(a, b contract.PromptRequest) bool {
	left, lerr := json.Marshal(a)
	right, rerr := json.Marshal(b)
	return lerr == nil && rerr == nil && string(left) == string(right)
}

// DropPending removes the waiting message when its request ID is requestID,
// without adding its text to the recent messages. It is for a message that was
// refused rather than delivered.
func (s *threadStore) DropPending(id, requestID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return errThreadNotFound
	}
	msg, ok, err := s.readPendingLocked(id)
	if err != nil {
		return err
	}
	if !ok || msg.RequestID != requestID {
		return nil
	}
	path := filepath.Join(s.dir, id, threadPendingName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove pending message: %v", ErrCoordinatorUnavailable, err)
	}
	return nil
}

// PutUnsent keeps msg as the thread's failed message, replacing an earlier one. An update
// the daemon wrote (threadIsUpdateID) is not kept.
func (s *threadStore) PutUnsent(id string, msg contract.PromptRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return errThreadNotFound
	}
	if threadIsUpdateID(msg.RequestID) {
		return nil
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("%w: encode unsent message: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(filepath.Join(s.dir, id, threadUnsentName), data)
}

// Unsent returns the thread's failed message, if one is kept.
func (s *threadStore) Unsent(id string) (msg contract.PromptRequest, ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, held := s.records[id]; !held {
		return contract.PromptRequest{}, false, errThreadNotFound
	}
	return s.readUnsentLocked(id)
}

func (s *threadStore) readUnsentLocked(id string) (contract.PromptRequest, bool, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, id, threadUnsentName))
	if errors.Is(err, os.ErrNotExist) {
		return contract.PromptRequest{}, false, nil
	}
	if err != nil {
		return contract.PromptRequest{}, false, fmt.Errorf("%w: read unsent message: %v", ErrCoordinatorUnavailable, err)
	}
	var msg contract.PromptRequest
	if err := json.Unmarshal(data, &msg); err != nil {
		return contract.PromptRequest{}, false, fmt.Errorf("%w: decode unsent message: %v", ErrCoordinatorUnavailable, err)
	}
	return msg, true, nil
}

// ClearUnsent forgets the failed message. Having none is not an error.
func (s *threadStore) ClearUnsent(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return errThreadNotFound
	}
	path := filepath.Join(s.dir, id, threadUnsentName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove unsent message: %v", ErrCoordinatorUnavailable, err)
	}
	return nil
}

// ResolveDeliveredPending removes the waiting message when its request ID is
// requestID, adding its text to the recent messages unless that text is already
// among them. It is for a message whose delivery a receipt proves and whose
// clear may or may not have run before a crash. It is idempotent.
func (s *threadStore) ResolveDeliveredPending(id, requestID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return errThreadNotFound
	}
	msg, ok, err := s.readPendingLocked(id)
	if err != nil {
		return err
	}
	if !ok || msg.RequestID != requestID {
		return nil
	}
	text := truncateThreadText(msg.Text, threadRecentLimit)
	recent, err := s.readRecentLocked(id)
	if err != nil {
		return err
	}
	if threadIsUpdateID(msg.RequestID) {
		// An update is not the person's: the recent messages are theirs alone.
		path := filepath.Join(s.dir, id, threadPendingName)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: remove pending message: %v", ErrCoordinatorUnavailable, err)
		}
		return nil
	}
	found := false
	for _, prior := range recent {
		if prior == text {
			found = true
			break
		}
	}
	if !found {
		recent = append(recent, text)
		if len(recent) > threadRecentCount {
			recent = recent[len(recent)-threadRecentCount:]
		}
		data, err := json.Marshal(recent)
		if err != nil {
			return fmt.Errorf("%w: encode recent messages: %v", ErrCoordinatorUnavailable, err)
		}
		if err := coordinatorWriteAtomic(filepath.Join(s.dir, id, threadRecentName), data); err != nil {
			return err
		}
	}
	path := filepath.Join(s.dir, id, threadPendingName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove pending message: %v", ErrCoordinatorUnavailable, err)
	}
	return nil
}

// truncateThreadText keeps at most limit bytes of s on a rune boundary.
func truncateThreadText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := s[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// Recent is the person's last messages, oldest first.
func (s *threadStore) Recent(id string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return nil, errThreadNotFound
	}
	return s.readRecentLocked(id)
}

func (s *threadStore) readRecentLocked(id string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, id, threadRecentName))
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read recent messages: %v", ErrCoordinatorUnavailable, err)
	}
	var recent []string
	if err := json.Unmarshal(data, &recent); err != nil {
		return nil, fmt.Errorf("%w: decode recent messages: %v", ErrCoordinatorUnavailable, err)
	}
	if recent == nil {
		recent = []string{}
	}
	return recent, nil
}

// WorkDir returns the thread's working directory.
func (s *threadStore) WorkDir(id string) string {
	return filepath.Join(s.dir, id, threadWorkName)
}

// ByWorkDir finds the thread whose working directory root is.
func (s *threadStore) ByWorkDir(root string) (threadRecord, bool) {
	root = coordinatorCleanPath(root)
	if s == nil || root == "" {
		return threadRecord{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.records {
		if coordinatorCleanPath(s.WorkDir(rec.ID)) == root {
			return rec, true
		}
	}
	return threadRecord{}, false
}

// Delete removes the thread's folder and record.
func (s *threadStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[id]
	if !ok {
		return errThreadNotFound
	}
	if err := os.RemoveAll(filepath.Join(s.dir, id)); err != nil {
		return fmt.Errorf("%w: delete thread folder: %v", ErrCoordinatorUnavailable, err)
	}
	delete(s.records, id)
	if rec.RequestID != "" && s.requests[rec.RequestID] == id {
		delete(s.requests, rec.RequestID)
	}
	return nil
}
