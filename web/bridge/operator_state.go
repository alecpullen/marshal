package bridge

// operator_state.go is the operator's own durable state on this daemon: the
// ordinary composer drafts a person was typing, the asks they dismissed, and
// where they were working last.
//
// It exists because a Studio opened in a second browser used to know nothing
// about the first: a reply typed on a phone was invisible on a laptop, a pull
// request dismissed on one device came back on the other, and a fresh device
// offered no way back into the work that was in hand (remote Studio F04). The
// store is the daemon's copy of those three things, so every device reaching
// the same daemon sees the same text and the same dismissals.
//
// Three rules shape it:
//
//   - Revisioned, not last-writer-wins. Every save and delete names the
//     revision it read, and a save against a draft that moved is refused with
//     the stored copy, so two devices editing one reply produce a visible
//     conflict and an explicit choice instead of one silently losing the other.
//   - Sent text is not kept twice. Once a send has a durable receipt the agent
//     owns that text; a save naming the sent request ID stores no prompt text
//     at all, and the local edit is reduced to a tombstone.
//   - Never a secret. A field marked secret is refused rather than stored, so a
//     password box wired here by mistake cannot start a copy of it.
//
// The store is private to the operator: the directory is 0700 and the document
// 0600, because what it holds is exactly the unsent words a person typed.
//
// It is deliberately not the factory working-draft journal
// (working_draft_store.go): that is a reviewable plan a conversion turns into
// factory work, with its own journal and ownership lock. Keeping them apart
// means a corrupt factory journal cannot make a half-typed reply unreadable and
// a composer keystroke can never touch factory state.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// operatorStateSubpath is where the store lives, under the daemon's private
	// state directory: a sibling of the send receipts and the factory journal.
	operatorStateSubpath = "operator/v1"
	// operatorStateName is the single JSON document the store keeps. Every
	// mutation rewrites it, which is cheap at this size and leaves no partial
	// record behind.
	operatorStateName = "state.json"
	// operatorStateVersion is the document's format. A document written by a
	// newer build is refused rather than guessed at.
	operatorStateVersion = 1
	// The store is private operator data: the directory is owner-only and the
	// document owner-read/write.
	operatorDirectoryMode os.FileMode = 0o700
	operatorFileMode      os.FileMode = 0o600

	// The store is bounded so a long-lived daemon cannot grow a document a
	// fresh device must download before it can offer anything.
	operatorDraftLimit       = 256
	operatorDismissalLimit   = 512
	operatorDestinationLimit = 8
	operatorRequestLimit     = 512

	// operatorTextLimit bounds one draft's text. It is far above any reply a
	// person types by hand and far below the bridge's request limit, so a
	// paste of the wrong thing is refused rather than stored.
	operatorTextLimit = 128 << 10
	// operatorKeyLimit bounds the identity fields, which name work rather than
	// carry it.
	operatorKeyLimit = 512
)

// The errors the operator-state routes map onto statuses.
var (
	// errOperatorConflict is a save or delete naming a revision that is not the
	// stored one: another device wrote here, and the caller must look.
	errOperatorConflict = errors.New("operator state revision conflict")
	// errOperatorUnavailable is a store that cannot be read or written.
	errOperatorUnavailable = errors.New("operator state store unavailable")
	// errOperatorInvalid is a request the store refuses before touching state.
	errOperatorInvalid = errors.New("invalid operator state request")
	// errOperatorSecret is a field whose value must never be kept.
	errOperatorSecret = errors.New("a secret field is never stored as operator state")
)

// operatorRequest is one accepted mutation's replay identity: the digest of
// what was asked, and the answer the caller originally received. A retried
// request ID resolves the same answer, so a lost reply is never mistaken for a
// refusal.
type operatorRequest struct {
	Digest       string
	Draft        *contract.OperatorDraft
	Dismissal    *contract.OperatorDismissal
	Destinations []contract.OperatorDestination
}

// operatorDocument is the file the store keeps.
type operatorDocument struct {
	Version      int                            `json:"version"`
	Drafts       []contract.OperatorDraft       `json:"drafts"`
	Dismissals   []contract.OperatorDismissal   `json:"dismissals"`
	Destinations []contract.OperatorDestination `json:"destinations"`
}

// operatorStateStore is one daemon's operator state. All access is serialized:
// a save is a conditional write, and reading the revision and writing the next
// one have to be one step or two devices could both "win".
type operatorStateStore struct {
	mu   sync.Mutex
	dir  string
	path string
	now  func() time.Time

	drafts         map[string]contract.OperatorDraft
	draftOrder     []string
	dismissals     map[string]contract.OperatorDismissal
	dismissalOrder []string
	destinations   map[string]contract.OperatorDestination
	requests       map[string]operatorRequest
	requestOrder   []string

	// unavailable is a document that could not be read or a write that failed.
	// Nothing is reported as saved after it is set.
	unavailable bool
	// closed is a store whose server shut down.
	closed bool
}

// operatorDraftKey is a draft's identity: which daemon's work, which kind of
// work, and which id. All three matter — one browser reaches several daemons,
// and an id that matches another host's work must not be the same draft.
func operatorDraftKey(daemon, kind, id string) string {
	return daemon + "\x00" + kind + "\x00" + id
}

// operatorRecordKey is a per-daemon record's identity (a dismissal, a
// destination): which daemon, and what.
func operatorRecordKey(daemon, what string) string {
	return daemon + "\x00" + what
}

// openOperatorStateStore opens or creates the store in dir. A missing
// directory is created private to the user; a missing document is an empty
// store. A document that cannot be read is reported as unavailable rather than
// replaced, because replacing it would silently delete the operator's unsent
// words.
func openOperatorStateStore(dir string, now func() time.Time) (*operatorStateStore, error) {
	if dir == "" {
		return nil, fmt.Errorf("%w: no state directory", errOperatorUnavailable)
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	s := &operatorStateStore{
		dir:          dir,
		path:         filepath.Join(dir, operatorStateName),
		now:          now,
		drafts:       map[string]contract.OperatorDraft{},
		dismissals:   map[string]contract.OperatorDismissal{},
		destinations: map[string]contract.OperatorDestination{},
		requests:     map[string]operatorRequest{},
	}
	if err := ensurePrivateDir(dir); err != nil {
		return nil, fmt.Errorf("%w: %v", errOperatorUnavailable, err)
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// ensurePrivateDir makes dir exist with owner-only mode, and tightens a
// directory that already exists with wider permissions. The stored text is the
// operator's own unsent words, so another local account must not read it.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, operatorDirectoryMode); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return os.Chmod(dir, operatorDirectoryMode)
	}
	return nil
}

// load reads the document if there is one. An unreadable document is an
// unavailable store, never an empty one.
func (s *operatorStateStore) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("%w: %v", errOperatorUnavailable, err)
	}
	// Tighten a document another account could read before using it.
	if info, statErr := os.Stat(s.path); statErr == nil && info.Mode().Perm()&0o077 != 0 {
		if chmodErr := os.Chmod(s.path, operatorFileMode); chmodErr != nil {
			return fmt.Errorf("%w: %v", errOperatorUnavailable, chmodErr)
		}
	}
	var doc operatorDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: %v", errOperatorUnavailable, err)
	}
	if doc.Version != operatorStateVersion {
		return fmt.Errorf("%w: document version %d", errOperatorUnavailable, doc.Version)
	}
	for _, d := range doc.Drafts {
		key := operatorDraftKey(d.Daemon, d.WorkKind, d.WorkID)
		if _, seen := s.drafts[key]; seen {
			return fmt.Errorf("%w: duplicate draft %q", errOperatorUnavailable, key)
		}
		s.drafts[key] = d
		s.draftOrder = append(s.draftOrder, key)
	}
	for _, d := range doc.Dismissals {
		key := operatorRecordKey(d.Daemon, d.Occurrence)
		if _, seen := s.dismissals[key]; seen {
			return fmt.Errorf("%w: duplicate dismissal %q", errOperatorUnavailable, key)
		}
		s.dismissals[key] = d
		s.dismissalOrder = append(s.dismissalOrder, key)
	}
	for _, d := range doc.Destinations {
		key := operatorRecordKey(d.Daemon, d.Kind+"\x00"+d.ID)
		if _, seen := s.destinations[key]; seen {
			return fmt.Errorf("%w: duplicate destination %q", errOperatorUnavailable, key)
		}
		s.destinations[key] = d
	}
	// Requests are not persisted: a retry after a restart is a new request, and
	// the revision it names is what keeps it honest.
	return nil
}

// document is the store as it would be written now.
func (s *operatorStateStore) document() operatorDocument {
	doc := operatorDocument{Version: operatorStateVersion}
	for _, key := range s.draftOrder {
		doc.Drafts = append(doc.Drafts, s.drafts[key])
	}
	for _, key := range s.dismissalOrder {
		doc.Dismissals = append(doc.Dismissals, s.dismissals[key])
	}
	for _, d := range s.destinations {
		doc.Destinations = append(doc.Destinations, d)
	}
	sort.Slice(doc.Destinations, func(a, b int) bool {
		if !doc.Destinations[a].At.Equal(doc.Destinations[b].At) {
			return doc.Destinations[a].At.After(doc.Destinations[b].At)
		}
		if doc.Destinations[a].Daemon != doc.Destinations[b].Daemon {
			return doc.Destinations[a].Daemon < doc.Destinations[b].Daemon
		}
		return doc.Destinations[a].ID < doc.Destinations[b].ID
	})
	return doc
}

// writeOperatorError maps a store error onto the statuses the Studio
// distinguishes: a conflict carries the stored copy, which is what a screen
// needs to show both texts and ask which to keep.
func writeOperatorError(w http.ResponseWriter, err error, draft *contract.OperatorDraft, dismissal *contract.OperatorDismissal) {
	status, code := http.StatusBadRequest, "invalid_input"
	switch {
	case errors.Is(err, errOperatorConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, errOperatorSecret):
		code = "secret_refused"
	case errors.Is(err, errOperatorUnavailable):
		status, code = http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, errOperatorInvalid):
		// the default status and code already say so
	}
	body := map[string]any{"error": err.Error(), "code": code}
	if draft != nil {
		body["draft"] = *draft
	}
	if dismissal != nil {
		body["dismissal"] = *dismissal
	}
	writeJSON(w, status, body)
}

// writable refuses a mutation on a store that failed a read or a write: a
// caller is never told a draft was saved when it was not.
func (s *operatorStateStore) writable() error {
	if s.closed || s.unavailable {
		return errOperatorUnavailable
	}
	return nil
}

// snapshot is everything this store holds for one daemon, tombstones included:
// a device holding text learns the draft was cleared rather than saving it
// back.
func (s *operatorStateStore) snapshot(daemon string) contract.OperatorState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return contract.OperatorState{Daemon: daemon}
	}
	state := contract.OperatorState{
		Daemon:       daemon,
		Drafts:       []contract.OperatorDraft{},
		Dismissals:   []contract.OperatorDismissal{},
		Destinations: []contract.OperatorDestination{},
	}
	if daemon == "" {
		return state
	}
	for _, d := range s.drafts {
		if d.Daemon == daemon {
			state.Drafts = append(state.Drafts, d)
		}
	}
	sort.Slice(state.Drafts, func(a, b int) bool {
		if state.Drafts[a].WorkKind != state.Drafts[b].WorkKind {
			return state.Drafts[a].WorkKind < state.Drafts[b].WorkKind
		}
		return state.Drafts[a].WorkID < state.Drafts[b].WorkID
	})
	for _, d := range s.dismissals {
		if d.Daemon == daemon && d.Dismissed {
			state.Dismissals = append(state.Dismissals, d)
		}
	}
	sort.Slice(state.Dismissals, func(a, b int) bool {
		return state.Dismissals[a].Occurrence < state.Dismissals[b].Occurrence
	})
	for _, d := range s.destinations {
		if d.Daemon == daemon {
			state.Destinations = append(state.Destinations, d)
		}
	}
	sort.Slice(state.Destinations, func(a, b int) bool {
		if !state.Destinations[a].At.Equal(state.Destinations[b].At) {
			return state.Destinations[a].At.After(state.Destinations[b].At)
		}
		return state.Destinations[a].ID < state.Destinations[b].ID
	})
	if len(state.Destinations) > operatorDestinationLimit {
		state.Destinations = state.Destinations[:operatorDestinationLimit]
	}
	return state
}

// draft returns one stored draft, tombstone included.
func (s *operatorStateStore) draft(daemon, kind, id string) (contract.OperatorDraft, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.drafts[operatorDraftKey(daemon, kind, id)]
	return d, ok
}

// replay resolves a request ID that was already accepted: the same payload gets
// the original answer, and a different payload under the same ID conflicts.
func (s *operatorStateStore) replay(requestID, digest string) (operatorRequest, bool, error) {
	rec, ok := s.requests[requestID]
	if !ok {
		return operatorRequest{}, false, nil
	}
	if rec.Digest != digest {
		return operatorRequest{}, true, fmt.Errorf("%w: request id reused with a different payload", errOperatorConflict)
	}
	return rec, true, nil
}

// remember records a request's answer, bounded so a long-lived daemon cannot
// grow it without limit.
func (s *operatorStateStore) remember(requestID, digest string, rec operatorRequest) {
	rec.Digest = digest
	s.requests[requestID] = rec
	s.requestOrder = append(s.requestOrder, requestID)
	for len(s.requestOrder) > operatorRequestLimit {
		oldest := s.requestOrder[0]
		s.requestOrder = s.requestOrder[1:]
		delete(s.requests, oldest)
	}
}

// apply runs one mutation: validate, change, persist. A persist failure puts
// the previous state back and marks the store unavailable, so memory never
// disagrees with the file about what was saved.
func (s *operatorStateStore) apply(mutate func() error) error {
	before := s.clone()
	if err := mutate(); err != nil {
		s.restore(before)
		return err
	}
	if err := s.persist(); err != nil {
		s.restore(before)
		s.unavailable = true
		return fmt.Errorf("%w: %v", errOperatorUnavailable, err)
	}
	return nil
}

// clone copies the bounded state so a failed write can be undone.
func (s *operatorStateStore) clone() *operatorStateStore {
	out := &operatorStateStore{
		drafts:         make(map[string]contract.OperatorDraft, len(s.drafts)),
		draftOrder:     append([]string(nil), s.draftOrder...),
		dismissals:     make(map[string]contract.OperatorDismissal, len(s.dismissals)),
		dismissalOrder: append([]string(nil), s.dismissalOrder...),
		destinations:   make(map[string]contract.OperatorDestination, len(s.destinations)),
		requests:       make(map[string]operatorRequest, len(s.requests)),
		requestOrder:   append([]string(nil), s.requestOrder...),
	}
	for k, v := range s.drafts {
		out.drafts[k] = v
	}
	for k, v := range s.dismissals {
		out.dismissals[k] = v
	}
	for k, v := range s.destinations {
		out.destinations[k] = v
	}
	for k, v := range s.requests {
		out.requests[k] = v
	}
	return out
}

// restore puts a clone's records back, leaving the store's own paths and clock
// alone.
func (s *operatorStateStore) restore(from *operatorStateStore) {
	s.drafts = from.drafts
	s.draftOrder = from.draftOrder
	s.dismissals = from.dismissals
	s.dismissalOrder = from.dismissalOrder
	s.destinations = from.destinations
	s.requests = from.requests
	s.requestOrder = from.requestOrder
}

// persist writes the whole document atomically: a private temp file, synced,
// renamed over the old one, and the directory synced, so a crash leaves either
// the previous document or the next one and never a half-written mixture.
func (s *operatorStateStore) persist() error {
	doc := s.document()
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	// A unique temp file per write: one fixed "<path>.tmp" is shared by every
	// writer, so two concurrent saves — or a save racing a crash's leftover —
	// would interleave into the same file and rename a mixture over the
	// document.
	tmp, err := os.CreateTemp(s.dir, ".operator-state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	f := tmp
	if err = f.Chmod(operatorFileMode); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	if err = os.Rename(name, s.path); err != nil {
		_ = os.Remove(name)
		return err
	}
	d, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// saveDraft writes one draft's text, conditionally on the revision the editor
// read.
//
// A text saved under a request ID the bridge already holds a receipt for is not
// stored: the agent has it, and a second durable copy of a sent prompt is what
// this store must not keep. The record becomes a tombstone instead, so the
// device that still shows the text learns it is the agent's now.
func (s *operatorStateStore) saveDraft(req contract.OperatorDraftSaveRequest, sent bool) (contract.OperatorDraft, error) {
	if err := validateOperatorKeys(req.Daemon, req.WorkKind, req.WorkID, req.RequestID); err != nil {
		return contract.OperatorDraft{}, err
	}
	if req.Secret {
		return contract.OperatorDraft{}, fmt.Errorf("%w: %s", errOperatorSecret, "this field is a secret")
	}
	if len(req.Text) > operatorTextLimit {
		return contract.OperatorDraft{}, fmt.Errorf("%w: text exceeds %d bytes", errOperatorInvalid, operatorTextLimit)
	}
	digest := operatorDigest("save", req, sent)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return contract.OperatorDraft{}, err
	}
	key := operatorDraftKey(req.Daemon, req.WorkKind, req.WorkID)
	if rec, ok, err := s.replay(req.RequestID, digest); ok {
		if err != nil {
			return s.drafts[key], err
		}
		if rec.Draft != nil {
			return *rec.Draft, nil
		}
	}
	old, exists := s.drafts[key]
	oldRevision := uint64(0)
	if exists {
		oldRevision = old.Revision
	}
	if oldRevision != req.ExpectedRevision {
		return old, fmt.Errorf("%w: stored revision %d, expected %d", errOperatorConflict, oldRevision, req.ExpectedRevision)
	}
	text := req.Text
	deleted := false
	if sent || req.Text == "" {
		// Sent text belongs to the agent now, and an empty box is a clear: both
		// leave a tombstone carrying the new revision, not the words.
		text, deleted = "", true
	}
	next := contract.OperatorDraft{
		Daemon:    req.Daemon,
		WorkKind:  req.WorkKind,
		WorkID:    req.WorkID,
		Text:      text,
		Revision:  oldRevision + 1,
		Deleted:   deleted,
		UpdatedAt: s.now().UTC(),
	}
	if err := s.apply(func() error {
		s.drafts[key] = next
		if !exists {
			s.draftOrder = append(s.draftOrder, key)
			s.evictDraftsLocked()
		}
		s.remember(req.RequestID, digest, operatorRequest{Draft: &next})
		return nil
	}); err != nil {
		return old, err
	}
	return next, nil
}

// deleteDraft records a tombstone for one draft, conditionally on its revision.
// The history of what was typed is not kept: the tombstone carries the next
// revision and no text.
func (s *operatorStateStore) deleteDraft(req contract.OperatorDraftDeleteRequest) (contract.OperatorDraft, error) {
	if err := validateOperatorKeys(req.Daemon, req.WorkKind, req.WorkID, req.RequestID); err != nil {
		return contract.OperatorDraft{}, err
	}
	digest := operatorDigest("delete", req, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return contract.OperatorDraft{}, err
	}
	key := operatorDraftKey(req.Daemon, req.WorkKind, req.WorkID)
	if rec, ok, err := s.replay(req.RequestID, digest); ok {
		if err != nil {
			return s.drafts[key], err
		}
		if rec.Draft != nil {
			return *rec.Draft, nil
		}
	}
	old, exists := s.drafts[key]
	if !exists {
		return contract.OperatorDraft{}, fmt.Errorf("%w: no draft for this work", errOperatorInvalid)
	}
	if old.Revision != req.ExpectedRevision {
		return old, fmt.Errorf("%w: stored revision %d, expected %d", errOperatorConflict, old.Revision, req.ExpectedRevision)
	}
	next := contract.OperatorDraft{
		Daemon:    old.Daemon,
		WorkKind:  old.WorkKind,
		WorkID:    old.WorkID,
		Revision:  old.Revision + 1,
		Deleted:   true,
		UpdatedAt: s.now().UTC(),
	}
	if err := s.apply(func() error {
		s.drafts[key] = next
		s.remember(req.RequestID, digest, operatorRequest{Draft: &next})
		return nil
	}); err != nil {
		return old, err
	}
	return next, nil
}

// dismiss records that the operator closed one ask occurrence, conditionally on
// the revision the client read. Dismissed false is an undo: the record stays,
// so a device that still hides the ask learns it is back.
func (s *operatorStateStore) dismiss(req contract.OperatorDismissalSaveRequest) (contract.OperatorDismissal, error) {
	if err := validateOperatorKeys(req.Daemon, req.Occurrence, "", req.RequestID); err != nil {
		return contract.OperatorDismissal{}, err
	}
	digest := operatorDigest("dismiss", req, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return contract.OperatorDismissal{}, err
	}
	key := operatorRecordKey(req.Daemon, req.Occurrence)
	if rec, ok, err := s.replay(req.RequestID, digest); ok {
		if err != nil {
			return s.dismissals[key], err
		}
		if rec.Dismissal != nil {
			return *rec.Dismissal, nil
		}
	}
	old, exists := s.dismissals[key]
	oldRevision := uint64(0)
	if exists {
		oldRevision = old.Revision
	}
	if oldRevision != req.ExpectedRevision {
		return old, fmt.Errorf("%w: stored revision %d, expected %d", errOperatorConflict, oldRevision, req.ExpectedRevision)
	}
	next := contract.OperatorDismissal{
		Daemon:     req.Daemon,
		Occurrence: req.Occurrence,
		Dismissed:  req.Dismissed,
		Revision:   oldRevision + 1,
		UpdatedAt:  s.now().UTC(),
	}
	if err := s.apply(func() error {
		s.dismissals[key] = next
		if !exists {
			s.dismissalOrder = append(s.dismissalOrder, key)
			s.evictDismissalsLocked()
		}
		s.remember(req.RequestID, digest, operatorRequest{Dismissal: &next})
		return nil
	}); err != nil {
		return old, err
	}
	return next, nil
}

// rememberDestination records where the operator just opened work, and answers
// the bounded list that daemon now holds, the destination the write replaced
// and whether it wrote at all. It is not revisioned: "the last place I was" is
// a fact about this moment rather than an edit two devices could conflict
// over, and the newest write is the true one.
//
// The replaced destination is read under the same lock as the write, so a
// record names the fields this write changed (who-did-what D8). A replayed
// request writes nothing and reports wrote false: a retry that changed nothing
// must not claim it changed fields.
func (s *operatorStateStore) rememberDestination(req contract.OperatorDestinationSaveRequest, requestID string) ([]contract.OperatorDestination, contract.OperatorDestination, bool, error) {
	if err := validateOperatorKeys(req.Daemon, req.Kind, req.ID, requestID); err != nil {
		return nil, contract.OperatorDestination{}, false, err
	}
	if len(req.Project) > operatorKeyLimit || len(req.Title) > operatorKeyLimit {
		return nil, contract.OperatorDestination{}, false, fmt.Errorf("%w: a destination names a place, not its content", errOperatorInvalid)
	}
	digest := operatorDigest("destination", req, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return nil, contract.OperatorDestination{}, false, err
	}
	if rec, ok, err := s.replay(requestID, digest); ok {
		if err != nil {
			return nil, contract.OperatorDestination{}, false, err
		}
		if rec.Destinations != nil {
			return rec.Destinations, contract.OperatorDestination{}, false, nil
		}
	}
	next := contract.OperatorDestination{
		Daemon:  req.Daemon,
		Kind:    req.Kind,
		ID:      req.ID,
		Project: req.Project,
		Title:   req.Title,
		At:      s.now().UTC(),
	}
	key := operatorRecordKey(req.Daemon, req.Kind+"\x00"+req.ID)
	previous := s.destinations[key]
	if err := s.apply(func() error {
		s.destinations[key] = next
		s.evictDestinationsLocked()
		s.remember(requestID, digest, operatorRequest{Destinations: s.listDestinationsLocked(req.Daemon)})
		return nil
	}); err != nil {
		return nil, contract.OperatorDestination{}, false, err
	}
	return s.listDestinationsLocked(req.Daemon), previous, true, nil
}

// listDestinationsLocked is one daemon's recent places, newest first.
func (s *operatorStateStore) listDestinationsLocked(daemon string) []contract.OperatorDestination {
	out := make([]contract.OperatorDestination, 0, operatorDestinationLimit)
	for _, d := range s.destinations {
		if d.Daemon == daemon {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].At.Equal(out[b].At) {
			return out[a].At.After(out[b].At)
		}
		return out[a].ID < out[b].ID
	})
	if len(out) > operatorDestinationLimit {
		out = out[:operatorDestinationLimit]
	}
	return out
}

// evictDraftsLocked drops the oldest drafts once the bound is reached. A
// tombstone is dropped first: it has already told every device that was asking.
func (s *operatorStateStore) evictDraftsLocked() {
	for len(s.draftOrder) > operatorDraftLimit {
		victim := -1
		for i, key := range s.draftOrder {
			if s.drafts[key].Deleted {
				victim = i
				break
			}
		}
		if victim < 0 {
			victim = 0
		}
		key := s.draftOrder[victim]
		s.draftOrder = append(s.draftOrder[:victim], s.draftOrder[victim+1:]...)
		delete(s.drafts, key)
	}
}

// evictDismissalsLocked drops the oldest dismissals once the bound is reached,
// preferring the ones already undone.
func (s *operatorStateStore) evictDismissalsLocked() {
	for len(s.dismissalOrder) > operatorDismissalLimit {
		victim := -1
		for i, key := range s.dismissalOrder {
			if !s.dismissals[key].Dismissed {
				victim = i
				break
			}
		}
		if victim < 0 {
			victim = 0
		}
		key := s.dismissalOrder[victim]
		s.dismissalOrder = append(s.dismissalOrder[:victim], s.dismissalOrder[victim+1:]...)
		delete(s.dismissals, key)
	}
}

// evictDestinationsLocked keeps the bounded newest list.
func (s *operatorStateStore) evictDestinationsLocked() {
	type row struct {
		key string
		at  time.Time
	}
	rows := make([]row, 0, len(s.destinations))
	for key, d := range s.destinations {
		rows = append(rows, row{key: key, at: d.At})
	}
	if len(rows) <= operatorDestinationLimit*4 {
		// Only a runaway list is trimmed; the per-daemon answer is already
		// bounded, and trimming by daemon would need the daemon's own count.
		return
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].at.Before(rows[b].at) })
	for _, r := range rows[:len(rows)-operatorDestinationLimit*4] {
		delete(s.destinations, r.key)
	}
}

// close marks the store shut. Nothing is written again.
func (s *operatorStateStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

// validateOperatorKeys refuses a request whose identity is missing or too long:
// the key fields name work, they never carry it.
func validateOperatorKeys(daemon, kind, id, requestID string) error {
	if requestID == "" {
		return fmt.Errorf("%w: requestId required", errOperatorInvalid)
	}
	if daemon == "" {
		return fmt.Errorf("%w: daemon required", errOperatorInvalid)
	}
	if kind == "" {
		return fmt.Errorf("%w: what was dismissed or saved is required", errOperatorInvalid)
	}
	for _, s := range []string{daemon, kind, id, requestID} {
		if len(s) > operatorKeyLimit {
			return fmt.Errorf("%w: an identity field is too long", errOperatorInvalid)
		}
	}
	return nil
}

// operatorDigest is the canonical identity of one mutation: what it changes and
// the exact payload, so a request ID reused for something else conflicts rather
// than replaying an answer that describes different work.
func operatorDigest(kind string, body any, sent bool) string {
	raw, err := json.Marshal(struct {
		Kind string `json:"kind"`
		Sent bool   `json:"sent"`
		Body any    `json:"body"`
	}{kind, sent, body})
	if err != nil {
		return ""
	}
	return factoryDigest(raw)
}
