package bridge

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

// The watch store is the durable half of always-on Marshal's stage 1: what
// Marshal is watching (commitments), what it asks (decisions) and what the
// bridge did on its own (actions), kept beside the coordinator conversation's
// own state (docs/marshal-always-on, D11, D12).
//
// It has the coordinator store's shape on purpose. It is one JSON document in a
// private directory, written atomically through a fsynced temp file renamed
// into place, and published in memory only after the write: a bridge that dies
// mid-write leaves the previous document intact, and a change that could not be
// made durable is never observable in memory. A document written by a newer
// build is refused rather than treated as empty — an empty watch would say
// Marshal is watching nothing.
const (
	// marshalWatchName is the store's one document, under the coordinator
	// directory.
	marshalWatchName = "watch.json"
	// marshalWatchVersion is the document's format. A document written by a
	// newer build is refused rather than guessed at.
	marshalWatchVersion = 1
	// marshalWatchDocumentLimit bounds the document this build will read or
	// write, so a corrupt or hostile file cannot allocate without limit and a
	// full store keeps serving what it has.
	marshalWatchDocumentLimit = 1 << 20
	marshalWatchFileMode      = 0o600
	marshalWatchDirMode       = 0o700
)

// The bounds the watch keeps. Every one of them is a bound on a document this
// build rewrites whole on each change: one unbounded list would make each write
// cost whatever the caller chose to send.
const (
	// marshalWatchOpenCommitmentLimit is how many commitments Marshal may watch
	// at once. A settled one does not count: watching fifty things is a full
	// plate, watching fifty and finishing them is a record.
	marshalWatchOpenCommitmentLimit = 50
	// marshalWatchOpenDecisionLimit is how many questions may wait for the
	// person at once. More than a handful is not a question, it is a wall.
	marshalWatchOpenDecisionLimit = 5
	// marshalWatchActionLimit is how many recorded actions the document keeps,
	// newest first; the oldest is dropped past it.
	marshalWatchActionLimit = 200
	// marshalWatchSettledLimit is how many settled commitments — and, apart
	// from them, settled decisions — the document keeps, newest first.
	marshalWatchSettledLimit = 100
	// marshalWatchSnapshotActionLimit is how many actions the read returns.
	marshalWatchSnapshotActionLimit = 50
	// marshalWatchSnapshotUpdateLimit is how many updates the watch state
	// carries, newest first.
	marshalWatchSnapshotUpdateLimit = 100
)

// The per-field bounds the contract states. They are checked here, at the one
// write path, so a value no client could draw is never stored.
const (
	marshalWatchTitleLimit      = 80
	marshalWatchGoalLimit       = 500
	marshalWatchWaitingLimit    = 160
	marshalWatchQuestionLimit   = 120
	marshalWatchWhyLimit        = 400
	marshalWatchLabelLimit      = 32
	marshalWatchItemLimit       = 30
	marshalWatchBasisLimit      = 30
	marshalWatchOptionMin       = 2
	marshalWatchOptionMax       = 3
	marshalWatchActionTextLimit = 500
)

// The command kinds a decision option may run. They are the factory's own
// kinds, and one outside this list is a caller bug rather than a new
// capability.
var marshalWatchCommandKinds = map[string]bool{
	"approve":   true,
	"retry":     true,
	"reconcile": true,
	"stop":      true,
	"merge_pr":  true,
}

// Marshal watch store errors.
var (
	// errMarshalWatchUnavailable is a store this bridge cannot read or write:
	// a document it cannot decode, one a newer build wrote, or a disk that
	// refused the write. It is never reported as an empty watch.
	errMarshalWatchUnavailable = errors.New("bridge: marshal watch store unavailable")
	// errMarshalWatchNotFound is a commitment or decision id the store does not
	// hold.
	errMarshalWatchNotFound = errors.New("bridge: unknown marshal commitment or decision")
	// errMarshalWatchInput is a value this store refuses before it writes: a
	// missing title, an option that sets two of its three fields, a commitment
	// that names too many items.
	errMarshalWatchInput = errors.New("bridge: invalid marshal watch value")
	// errMarshalWatchDecisionsFull is the sixth open decision. It is said in the
	// person's words rather than the bridge's, because a model reads it.
	errMarshalWatchDecisionsFull = errors.New("five decisions are already waiting; settle one first")
	// errMarshalWatchSettled is a different answer to a decision that is
	// already settled.
	errMarshalWatchSettled = errors.New("bridge: marshal decision is already settled")
	// errMarshalWatchDuplicateDecision is a second open decision offering the
	// same command on the same item as one already waiting.
	errMarshalWatchDuplicateDecision = errors.New("bridge: an open decision already offers this command on this item")
)

// marshalWatchDocument is the store's file.
type marshalWatchDocument struct {
	Version     int                          `json:"version"`
	Commitments []contract.MarshalCommitment `json:"commitments,omitempty"`
	Decisions   []contract.MarshalDecision   `json:"decisions,omitempty"`
	Actions     []contract.MarshalAction     `json:"actions,omitempty"`
	// Watching is the state of the watch itself. It is the zero value until
	// the watcher's first pass; MA-3 keeps the visible half here and the
	// durable half in Watcher.
	Watching contract.MarshalWatching `json:"watching"`
	// Watcher is the watcher's durable half (MA-3): the cursor it reads the
	// factory from, the last state it read for each item, and the changes it
	// holds until an update tells them. Absent in a document MA-2 wrote.
	Watcher marshalWatcherState `json:"watcher,omitempty"`
}

// marshalWatcherState is the watcher's durable half. One watcher pass is one
// of these in one write beside the visible half, so a bridge that restarts
// holds what it held, and the two kinds of state are never half a pass apart.
type marshalWatcherState struct {
	// Cursor is the opaque factory cursor the next pass reads from. Empty
	// until the first ever pass, which records the current state of
	// everything and tells nothing.
	Cursor string `json:"cursor,omitempty"`
	// States is the state the last pass read for each item, the value the
	// next pass's notables are judged against.
	States map[string]string `json:"states,omitempty"`
	// Held is the changes waiting to be told, oldest first.
	Held []marshalNotable `json:"held,omitempty"`
	// FirstHeldAt is when the oldest held change was held. It is what the
	// gather is read against, and it does not move while any hold stands.
	FirstHeldAt time.Time `json:"firstHeldAt,omitempty"`
	// LastUpdateAt is when an update last went out, and LastUpdateID its id.
	LastUpdateAt time.Time `json:"lastUpdateAt,omitempty"`
	LastUpdateID string    `json:"lastUpdateId,omitempty"`
	// LastPersonAt is when the person last sent their own word to the
	// conversation (D7). A prompt or steer from anyone else does not set it.
	LastPersonAt time.Time `json:"lastPersonAt,omitempty"`
	// SchedulerSaid is what the watcher last told Marshal about the
	// scheduler's machinery, held until the health read says it has cleared.
	SchedulerSaid string `json:"schedulerSaid,omitempty"`
	// PendingUpdateID is the update the bridge reserved a send identity for
	// and has not yet admitted. A bridge that died between the reservation
	// and the admission sends the same request the next time, so the turn is
	// one and the receipts answer it again.
	PendingUpdateID string `json:"pendingUpdateId,omitempty"`
	// FirstPassDone says the watcher has taken its first ever pass, whatever
	// the factory held then. It is not the cursor: a first pass on an empty
	// factory encodes a cursor this store keeps empty, and the flag is what
	// keeps the next pass from reading the whole first pass over again and
	// telling nothing, then and later, about the items that appear from an
	// empty journal.
	FirstPassDone bool `json:"firstPassDone,omitempty"`
	// RoutineHeldAt is when the oldest held routine change was held, zero
	// when none is (W3).
	RoutineHeldAt time.Time `json:"routineHeldAt,omitempty"`
}

// marshalWatchStore owns the watch on disk. Every mutation is serialized under
// one mutex and is durable before it is observable in memory.
type marshalWatchStore struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
	// onChange is called after a change is written and published, with no lock
	// held, so the server can announce it on the fleet stream. It is installed
	// once, before the store is served.
	onChange func()
	closed   bool

	commitments map[string]contract.MarshalCommitment
	decisions   map[string]contract.MarshalDecision
	// actions is newest first.
	actions  []contract.MarshalAction
	watching contract.MarshalWatching
	// watcher is the durable half of the watch the MA-3 pass keeps, read back
	// whole on open so a restart holds what it held.
	watcher marshalWatcherState
}

// openMarshalWatchStore opens or creates the watch store in dir. A missing
// directory and a missing document are an empty watch; a document this build
// cannot read is unavailable at every later call, never silently replaced.
func openMarshalWatchStore(dir string, now func() time.Time) (*marshalWatchStore, error) {
	if now == nil {
		now = time.Now
	}
	s := &marshalWatchStore{
		path:        filepath.Join(dir, marshalWatchName),
		now:         now,
		commitments: map[string]contract.MarshalCommitment{},
		decisions:   map[string]contract.MarshalDecision{},
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read marshal watch: %v", errMarshalWatchUnavailable, err)
	}
	if len(data) > marshalWatchDocumentLimit {
		return nil, fmt.Errorf("%w: marshal watch document exceeds %d bytes", errMarshalWatchUnavailable, marshalWatchDocumentLimit)
	}
	var doc marshalWatchDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: decode marshal watch: %v", errMarshalWatchUnavailable, err)
	}
	// A document a newer build wrote is refused rather than guessed at, and
	// never read as an empty watch: "Marshal is watching nothing" is a claim
	// this build has no evidence for.
	if doc.Version > marshalWatchVersion {
		return nil, fmt.Errorf("%w: marshal watch document version %d is newer than %d", errMarshalWatchUnavailable, doc.Version, marshalWatchVersion)
	}
	// A document with no version is one written before it carried one: it holds
	// nothing this build can act on, so it loads empty, as the coordinator
	// store's does.
	if doc.Version < 1 {
		return s, nil
	}
	for _, commitment := range doc.Commitments {
		if commitment.ID == "" {
			return nil, fmt.Errorf("%w: marshal commitment with no id", errMarshalWatchUnavailable)
		}
		if _, dup := s.commitments[commitment.ID]; dup {
			return nil, fmt.Errorf("%w: marshal commitment %s appears twice", errMarshalWatchUnavailable, commitment.ID)
		}
		s.commitments[commitment.ID] = commitment
	}
	for _, decision := range doc.Decisions {
		if decision.ID == "" {
			return nil, fmt.Errorf("%w: marshal decision with no id", errMarshalWatchUnavailable)
		}
		if _, dup := s.decisions[decision.ID]; dup {
			return nil, fmt.Errorf("%w: marshal decision %s appears twice", errMarshalWatchUnavailable, decision.ID)
		}
		s.decisions[decision.ID] = decision
	}
	s.actions = append([]contract.MarshalAction(nil), doc.Actions...)
	s.watching = doc.Watching
	s.watcher = doc.Watcher
	return s, nil
}

// Close makes the store unreadable. It is idempotent; everything already
// written stays on disk.
func (s *marshalWatchStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

// notify announces one change outside the lock. A store built in a test with no
// server behind it is silent.
func (s *marshalWatchStore) notify() {
	if s != nil && s.onChange != nil {
		s.onChange()
	}
}

// Snapshot returns the watch as GET /api/marshal/watch answers it: commitments
// and decisions with the open ones first, actions newest first, and the state
// of the watch itself.
func (s *marshalWatchStore) Snapshot() contract.MarshalWatch {
	out := contract.MarshalWatch{
		Commitments: []contract.MarshalCommitment{},
		Decisions:   []contract.MarshalDecision{},
		Actions:     []contract.MarshalAction{},
	}
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return out
	}
	for _, commitment := range s.commitments {
		out.Commitments = append(out.Commitments, commitment)
	}
	sort.Slice(out.Commitments, func(i, j int) bool {
		a, b := out.Commitments[i], out.Commitments[j]
		aOpen := a.Status == contract.MarshalCommitmentWatching
		bOpen := b.Status == contract.MarshalCommitmentWatching
		if aOpen != bOpen {
			return aOpen
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	for _, decision := range s.decisions {
		out.Decisions = append(out.Decisions, decision)
	}
	sort.Slice(out.Decisions, func(i, j int) bool {
		a, b := out.Decisions[i], out.Decisions[j]
		aOpen := a.Status == contract.MarshalDecisionOpen
		bOpen := b.Status == contract.MarshalDecisionOpen
		if aOpen != bOpen {
			return aOpen
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	for n, action := range s.actions {
		if n >= marshalWatchSnapshotActionLimit {
			break
		}
		out.Actions = append(out.Actions, action)
	}
	out.Watching = s.watching
	if s.watching.Reply != nil {
		reply := *s.watching.Reply
		out.Watching.Reply = &reply
	}
	// The held count is the durable half's: the visible state never carries a
	// number of its own for the reader to disagree with.
	out.Watching.Held = marshalLoud(s.watcher.Held)
	if len(out.Watching.Updates) > marshalWatchSnapshotUpdateLimit {
		out.Watching.Updates = append([]contract.MarshalUpdate(nil), out.Watching.Updates[:marshalWatchSnapshotUpdateLimit]...)
	}
	return out
}

// OpenDecisions returns the decisions still waiting for the person, oldest
// first. It is what the occurrence ledger asks so a new question is one ask.
func (s *marshalWatchStore) OpenDecisions() []contract.MarshalDecision {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	out := make([]contract.MarshalDecision, 0, len(s.decisions))
	for _, decision := range s.decisions {
		if decision.Status == contract.MarshalDecisionOpen {
			out = append(out, decision)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// RecentActions returns every action the store keeps, newest first.
//
// It is what the limits read to count Marshal's own retries inside the window
// (marshal_limits.go). The bounded read the Studio draws returns fewer — fifty
// of two hundred — and a count taken from it would undercount the retries the
// moment Marshal had done anything else.
func (s *marshalWatchStore) RecentActions() []contract.MarshalAction {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return append([]contract.MarshalAction(nil), s.actions...)
}

// Decision returns one decision by its id, or false when the store does not hold
// it. It is what the answer route reads under the decision's lock before it runs
// anything.
func (s *marshalWatchStore) Decision(id string) (contract.MarshalDecision, bool) {
	if s == nil {
		return contract.MarshalDecision{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return contract.MarshalDecision{}, false
	}
	rec, ok := s.decisions[strings.TrimSpace(id)]
	return rec, ok
}

// PutCommitment creates or updates one commitment and reports the record the
// store now holds.
//
// A commitment with no ID is a new one: the store mints its identity, stamps
// CreatedAt and UpdatedAt, and refuses it when Marshal is already watching its
// fill. One that names an ID it already holds is an update, and keeps the
// CreatedAt it was created with. Every check runs before anything is written.
func (s *marshalWatchStore) PutCommitment(c contract.MarshalCommitment) (contract.MarshalCommitment, error) {
	if s == nil {
		return contract.MarshalCommitment{}, errMarshalWatchUnavailable
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return contract.MarshalCommitment{}, errMarshalWatchUnavailable
	}
	now := s.now().UTC()
	id := strings.TrimSpace(c.ID)
	existing, held := s.commitments[id]
	if !held && id == "" {
		minted, err := marshalWatchNewID("com-")
		if err != nil {
			s.mu.Unlock()
			return contract.MarshalCommitment{}, err
		}
		id = minted
	}
	c.ID = id
	if held {
		c.CreatedAt = existing.CreatedAt
	} else {
		c.CreatedAt = now
	}
	if c.Status == "" {
		c.Status = contract.MarshalCommitmentWatching
	}
	c.UpdatedAt = now
	if err := marshalWatchValidateCommitment(&c); err != nil {
		s.mu.Unlock()
		return contract.MarshalCommitment{}, err
	}
	if c.Status == contract.MarshalCommitmentWatching {
		open := 0
		for otherID, other := range s.commitments {
			if otherID == c.ID {
				continue
			}
			if other.Status == contract.MarshalCommitmentWatching {
				open++
			}
		}
		if open >= marshalWatchOpenCommitmentLimit {
			s.mu.Unlock()
			return contract.MarshalCommitment{}, fmt.Errorf("%w: Marshal is already watching %d commitments; finish or stop one first", errMarshalWatchInput, marshalWatchOpenCommitmentLimit)
		}
	}
	next := s.documentLocked()
	replaced := false
	for n := range next.Commitments {
		if next.Commitments[n].ID == c.ID {
			next.Commitments[n] = c
			replaced = true
			break
		}
	}
	if !replaced {
		next.Commitments = append(next.Commitments, c)
	}
	next.Commitments = trimSettledCommitments(next.Commitments)
	// Write first, then publish: a commitment that could not be made durable is
	// never reported as one Marshal is watching.
	if err := s.writeLocked(next); err != nil {
		s.mu.Unlock()
		return contract.MarshalCommitment{}, err
	}
	s.publishLocked(next)
	s.mu.Unlock()
	s.notify()
	return c, nil
}

// PutDecision creates or updates one decision and reports the record the store
// now holds.
//
// Every question it refuses is refused before anything is written: a missing
// question, more than three options or fewer than two, an option that sets
// none or more than one of its three fields, a command kind outside the list,
// a recommendation naming an option that is not there, and a second question
// offering a command an open question already offers on the same item.
func (s *marshalWatchStore) PutDecision(d contract.MarshalDecision) (contract.MarshalDecision, error) {
	if s == nil {
		return contract.MarshalDecision{}, errMarshalWatchUnavailable
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return contract.MarshalDecision{}, errMarshalWatchUnavailable
	}
	now := s.now().UTC()
	id := strings.TrimSpace(d.ID)
	existing, held := s.decisions[id]
	if !held && id == "" {
		minted, err := marshalWatchNewID("dec-")
		if err != nil {
			s.mu.Unlock()
			return contract.MarshalDecision{}, err
		}
		id = minted
	}
	d.ID = id
	if held {
		// An update keeps what the person's answer settled: a question that is
		// answered stays answered.
		d.CreatedAt = existing.CreatedAt
		d.Status = existing.Status
		d.Answer = existing.Answer
		d.Detail = existing.Detail
		d.SettledAt = existing.SettledAt
	} else {
		d.CreatedAt = now
		d.Status = contract.MarshalDecisionOpen
	}
	if err := marshalWatchValidateDecision(&d); err != nil {
		s.mu.Unlock()
		return contract.MarshalDecision{}, err
	}
	if d.Status == contract.MarshalDecisionOpen {
		open := 0
		for otherID, other := range s.decisions {
			if otherID == d.ID || other.Status != contract.MarshalDecisionOpen {
				continue
			}
			open++
			if marshalWatchOffersSameCommand(other, d) {
				s.mu.Unlock()
				return contract.MarshalDecision{}, errMarshalWatchDuplicateDecision
			}
		}
		if !held && open >= marshalWatchOpenDecisionLimit {
			s.mu.Unlock()
			return contract.MarshalDecision{}, errMarshalWatchDecisionsFull
		}
	}
	next := s.documentLocked()
	replaced := false
	for n := range next.Decisions {
		if next.Decisions[n].ID == d.ID {
			next.Decisions[n] = d
			replaced = true
			break
		}
	}
	if !replaced {
		next.Decisions = append(next.Decisions, d)
	}
	next.Decisions = trimSettledDecisions(next.Decisions)
	if err := s.writeLocked(next); err != nil {
		s.mu.Unlock()
		return contract.MarshalDecision{}, err
	}
	s.publishLocked(next)
	s.mu.Unlock()
	s.notify()
	return d, nil
}

// DropCommitment settles one commitment as dropped and reports the record the
// store now holds.
//
// It is the person's own act — POST /api/marshal/commitments/{id}/drop — and a
// repeat answers the same record rather than settling it twice. A commitment
// that has already reached an outcome keeps it: dropping is stopping a watch,
// not rewriting what happened.
func (s *marshalWatchStore) DropCommitment(id string) (contract.MarshalCommitment, error) {
	if s == nil {
		return contract.MarshalCommitment{}, errMarshalWatchUnavailable
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return contract.MarshalCommitment{}, errMarshalWatchUnavailable
	}
	rec, ok := s.commitments[strings.TrimSpace(id)]
	if !ok {
		s.mu.Unlock()
		return contract.MarshalCommitment{}, errMarshalWatchNotFound
	}
	if rec.Status != contract.MarshalCommitmentWatching {
		s.mu.Unlock()
		return rec, nil
	}
	rec.Status = contract.MarshalCommitmentDropped
	rec.Outcome = marshalWatchDroppedOutcome
	rec.UpdatedAt = s.now().UTC()
	next := s.documentLocked()
	for n := range next.Commitments {
		if next.Commitments[n].ID == rec.ID {
			next.Commitments[n] = rec
			break
		}
	}
	next.Commitments = trimSettledCommitments(next.Commitments)
	// Write first, then publish: a stop that could not be made durable leaves
	// the commitment being watched rather than stopped in memory alone.
	if err := s.writeLocked(next); err != nil {
		s.mu.Unlock()
		return contract.MarshalCommitment{}, err
	}
	s.publishLocked(next)
	s.mu.Unlock()
	s.notify()
	return rec, nil
}

// marshalWatchDroppedOutcome is the outcome a stopped watch records, in the
// person's own terms rather than the bridge's.
const marshalWatchDroppedOutcome = "Stopped watching at the person's request."

// SettleDecision settles one decision and reports the record the store now
// holds and whether this call changed it.
//
// A repeat of the settlement it already carries answers the same record and
// reports changed=false, so a second press is the same answer rather than a
// second write; a different settlement is a conflict, because an answered
// question is not one to answer again.
func (s *marshalWatchStore) SettleDecision(id string, st contract.MarshalDecisionStatus, answer, detail string) (contract.MarshalDecision, bool, error) {
	if s == nil {
		return contract.MarshalDecision{}, false, errMarshalWatchUnavailable
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return contract.MarshalDecision{}, false, errMarshalWatchUnavailable
	}
	rec, ok := s.decisions[strings.TrimSpace(id)]
	if !ok {
		s.mu.Unlock()
		return contract.MarshalDecision{}, false, errMarshalWatchNotFound
	}
	if rec.Status != contract.MarshalDecisionOpen {
		s.mu.Unlock()
		if rec.Status == st && rec.Answer == answer && rec.Detail == detail {
			return rec, false, nil
		}
		return rec, false, errMarshalWatchSettled
	}
	now := s.now().UTC()
	rec.Status = st
	rec.Answer = answer
	rec.Detail = marshalWatchClip(detail, marshalWatchWhyLimit)
	rec.SettledAt = &now
	next := s.documentLocked()
	for n := range next.Decisions {
		if next.Decisions[n].ID == rec.ID {
			next.Decisions[n] = rec
			break
		}
	}
	next.Decisions = trimSettledDecisions(next.Decisions)
	// Write first, then publish: a settlement that could not be made durable
	// leaves the question open rather than answering it in memory alone.
	if err := s.writeLocked(next); err != nil {
		s.mu.Unlock()
		return contract.MarshalDecision{}, false, err
	}
	s.publishLocked(next)
	s.mu.Unlock()
	s.notify()
	return rec, true, nil
}

// RecordAction appends one thing the bridge did without being asked, newest
// first, dropping the oldest past the bound.
//
// It is idempotent by action id: the same id written twice is one action, so a
// replayed request records nothing a second time. A text too long for the
// document is clipped rather than refused — the action already happened, and
// the record is what says so.
func (s *marshalWatchStore) RecordAction(a contract.MarshalAction) error {
	if s == nil {
		return errMarshalWatchUnavailable
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errMarshalWatchUnavailable
	}
	if strings.TrimSpace(a.ID) == "" {
		minted, err := marshalWatchNewID("act-")
		if err != nil {
			s.mu.Unlock()
			return err
		}
		a.ID = minted
	}
	if a.At.IsZero() {
		a.At = s.now().UTC()
	} else {
		a.At = a.At.UTC()
	}
	a.Title = marshalWatchClip(a.Title, marshalWatchTitleLimit)
	a.Reason = marshalWatchClip(a.Reason, marshalWatchActionTextLimit)
	for _, recorded := range s.actions {
		if recorded.ID == a.ID {
			s.mu.Unlock()
			return nil
		}
	}
	next := s.documentLocked()
	next.Actions = append([]contract.MarshalAction{a}, next.Actions...)
	if len(next.Actions) > marshalWatchActionLimit {
		next.Actions = next.Actions[:marshalWatchActionLimit]
	}
	if err := s.writeLocked(next); err != nil {
		s.mu.Unlock()
		return err
	}
	s.publishLocked(next)
	s.mu.Unlock()
	s.notify()
	return nil
}

// documentLocked is the store as a document, ready to be mutated and written.
// The caller holds the mutex.
func (s *marshalWatchStore) documentLocked() marshalWatchDocument {
	doc := marshalWatchDocument{
		Version:     marshalWatchVersion,
		Commitments: make([]contract.MarshalCommitment, 0, len(s.commitments)),
		Decisions:   make([]contract.MarshalDecision, 0, len(s.decisions)),
		Actions:     append([]contract.MarshalAction(nil), s.actions...),
		Watching:    s.watching,
		Watcher:     s.watcher,
	}
	for _, commitment := range s.commitments {
		doc.Commitments = append(doc.Commitments, commitment)
	}
	sort.Slice(doc.Commitments, func(i, j int) bool { return doc.Commitments[i].ID < doc.Commitments[j].ID })
	for _, decision := range s.decisions {
		doc.Decisions = append(doc.Decisions, decision)
	}
	sort.Slice(doc.Decisions, func(i, j int) bool { return doc.Decisions[i].ID < doc.Decisions[j].ID })
	return doc
}

// publishLocked makes next the store's state. It is only ever called after the
// document it holds has been written, so memory never holds what the file does
// not. The caller holds the mutex.
func (s *marshalWatchStore) publishLocked(next marshalWatchDocument) {
	commitments := make(map[string]contract.MarshalCommitment, len(next.Commitments))
	for _, commitment := range next.Commitments {
		commitments[commitment.ID] = commitment
	}
	decisions := make(map[string]contract.MarshalDecision, len(next.Decisions))
	for _, decision := range next.Decisions {
		decisions[decision.ID] = decision
	}
	s.commitments = commitments
	s.decisions = decisions
	s.actions = append([]contract.MarshalAction(nil), next.Actions...)
	s.watching = next.Watching
	s.watcher = next.Watcher
}

// writeLocked writes the document atomically. The caller holds the mutex.
func (s *marshalWatchStore) writeLocked(doc marshalWatchDocument) error {
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("%w: encode marshal watch: %v", errMarshalWatchUnavailable, err)
	}
	if len(data) > marshalWatchDocumentLimit {
		// Refuse the mutation rather than write a document this build could no
		// longer read: the store keeps serving what it has.
		return fmt.Errorf("%w: marshal watch document would exceed %d bytes", errMarshalWatchUnavailable, marshalWatchDocumentLimit)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), marshalWatchDirMode); err != nil {
		return fmt.Errorf("%w: create marshal watch directory: %v", errMarshalWatchUnavailable, err)
	}
	return marshalWatchWriteAtomic(s.path, data)
}

// marshalWatchWriteAtomic writes data to path through a fsynced temp file in
// the same directory, then renames it and fsyncs the directory. A failure
// removes the temp file and leaves whatever was there before untouched.
func marshalWatchWriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".marshal-watch-*")
	if err != nil {
		return fmt.Errorf("%w: create temp file: %v", errMarshalWatchUnavailable, err)
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("%w: %v", errMarshalWatchUnavailable, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(marshalWatchFileMode); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: %v", errMarshalWatchUnavailable, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: replace %s: %v", errMarshalWatchUnavailable, filepath.Base(path), err)
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// marshalWatchNewID mints one record's identity: 16 random bytes in lowercase
// hex, never derived from a caller's input.
func marshalWatchNewID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("%w: generate id: %v", errMarshalWatchUnavailable, err)
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

// marshalWatchValidateCommitment checks one commitment against the contract's
// bounds and trims it in place.
func marshalWatchValidateCommitment(c *contract.MarshalCommitment) error {
	c.Title = strings.TrimSpace(c.Title)
	c.Goal = strings.TrimSpace(c.Goal)
	c.WaitingOn = strings.TrimSpace(c.WaitingOn)
	c.Next = strings.TrimSpace(c.Next)
	c.Outcome = strings.TrimSpace(c.Outcome)
	switch c.Status {
	case contract.MarshalCommitmentWatching, contract.MarshalCommitmentDone, contract.MarshalCommitmentDropped:
	default:
		return fmt.Errorf("%w: a commitment's status is watching, done or dropped", errMarshalWatchInput)
	}
	for _, field := range []struct {
		name  string
		value string
		limit int
	}{
		{"title", c.Title, marshalWatchTitleLimit},
		{"goal", c.Goal, marshalWatchGoalLimit},
		{"waitingOn", c.WaitingOn, marshalWatchWaitingLimit},
		{"next", c.Next, marshalWatchWaitingLimit},
		{"outcome", c.Outcome, marshalWatchGoalLimit},
	} {
		if utf8.RuneCountInString(field.value) > field.limit {
			return fmt.Errorf("%w: a commitment's %s is longer than %d characters", errMarshalWatchInput, field.name, field.limit)
		}
	}
	if c.Title == "" {
		return fmt.Errorf("%w: a commitment names a title", errMarshalWatchInput)
	}
	if len(c.ItemIDs) > marshalWatchItemLimit {
		return fmt.Errorf("%w: a commitment names at most %d items", errMarshalWatchInput, marshalWatchItemLimit)
	}
	seen := make(map[string]bool, len(c.ItemIDs))
	items := make([]string, 0, len(c.ItemIDs))
	for _, id := range c.ItemIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, id)
	}
	c.ItemIDs = items
	return nil
}

// marshalWatchValidateDecision checks one decision against the contract's
// bounds and trims it in place.
func marshalWatchValidateDecision(d *contract.MarshalDecision) error {
	d.Question = strings.TrimSpace(d.Question)
	d.Why = strings.TrimSpace(d.Why)
	if utf8.RuneCountInString(d.Question) > marshalWatchQuestionLimit {
		return fmt.Errorf("%w: a decision's question is longer than %d characters", errMarshalWatchInput, marshalWatchQuestionLimit)
	}
	if utf8.RuneCountInString(d.Why) > marshalWatchWhyLimit {
		return fmt.Errorf("%w: a decision's why is longer than %d characters", errMarshalWatchInput, marshalWatchWhyLimit)
	}
	if d.Question == "" {
		return fmt.Errorf("%w: a decision asks a question", errMarshalWatchInput)
	}
	if len(d.Options) < marshalWatchOptionMin || len(d.Options) > marshalWatchOptionMax {
		return fmt.Errorf("%w: a decision offers %d or %d options", errMarshalWatchInput, marshalWatchOptionMin, marshalWatchOptionMax)
	}
	ids := make(map[string]bool, len(d.Options))
	for n, option := range d.Options {
		option.ID = strings.TrimSpace(option.ID)
		option.Label = strings.TrimSpace(option.Label)
		option.OpenItem = strings.TrimSpace(option.OpenItem)
		option.Reply = strings.TrimSpace(option.Reply)
		if option.ID == "" {
			return fmt.Errorf("%w: options[%d] names an id", errMarshalWatchInput, n)
		}
		if ids[option.ID] {
			return fmt.Errorf("%w: two options share the id %s", errMarshalWatchInput, option.ID)
		}
		ids[option.ID] = true
		if option.Label == "" {
			return fmt.Errorf("%w: options[%d] names a label", errMarshalWatchInput, n)
		}
		if utf8.RuneCountInString(option.Label) > marshalWatchLabelLimit {
			return fmt.Errorf("%w: options[%d]'s label is longer than %d characters", errMarshalWatchInput, n, marshalWatchLabelLimit)
		}
		if utf8.RuneCountInString(option.Reply) > marshalWatchWhyLimit {
			return fmt.Errorf("%w: options[%d]'s reply is longer than %d characters", errMarshalWatchInput, n, marshalWatchWhyLimit)
		}
		set := 0
		if option.Command != nil {
			set++
		}
		if option.OpenItem != "" {
			set++
		}
		if option.Reply != "" {
			set++
		}
		if set != 1 {
			return fmt.Errorf("%w: options[%d] sets exactly one of command, openItem and reply", errMarshalWatchInput, n)
		}
		if option.Command != nil {
			cmd := *option.Command
			cmd.Kind = strings.TrimSpace(cmd.Kind)
			cmd.ItemID = strings.TrimSpace(cmd.ItemID)
			cmd.Reason = strings.TrimSpace(cmd.Reason)
			if !marshalWatchCommandKinds[cmd.Kind] {
				return fmt.Errorf("%w: %q is not a command a decision runs", errMarshalWatchInput, cmd.Kind)
			}
			if cmd.ItemID == "" {
				return fmt.Errorf("%w: options[%d]'s command names an item", errMarshalWatchInput, n)
			}
			if utf8.RuneCountInString(cmd.Reason) > marshalWatchWhyLimit {
				return fmt.Errorf("%w: options[%d]'s reason is longer than %d characters", errMarshalWatchInput, n, marshalWatchWhyLimit)
			}
			option.Command = &cmd
		}
		d.Options[n] = option
	}
	if !ids[strings.TrimSpace(d.Recommended)] {
		return fmt.Errorf("%w: the recommended option is one of the options", errMarshalWatchInput)
	}
	d.Recommended = strings.TrimSpace(d.Recommended)
	if len(d.Basis) > marshalWatchBasisLimit {
		return fmt.Errorf("%w: a decision rests on at most %d items", errMarshalWatchInput, marshalWatchBasisLimit)
	}
	basis := make([]contract.MarshalDecisionBasis, 0, len(d.Basis))
	seenBasis := make(map[string]bool, len(d.Basis))
	for _, entry := range d.Basis {
		entry.ItemID = strings.TrimSpace(entry.ItemID)
		entry.State = strings.TrimSpace(entry.State)
		if entry.ItemID == "" || seenBasis[entry.ItemID] {
			continue
		}
		seenBasis[entry.ItemID] = true
		basis = append(basis, entry)
	}
	d.Basis = basis
	return nil
}

// marshalWatchOffersSameCommand reports whether two decisions offer the same
// factory command on the same item: a second card asking the person the same
// thing is not a second question.
func marshalWatchOffersSameCommand(a, b contract.MarshalDecision) bool {
	for _, one := range a.Options {
		if one.Command == nil {
			continue
		}
		for _, two := range b.Options {
			if two.Command == nil {
				continue
			}
			if one.Command.Kind == two.Command.Kind && one.Command.ItemID == two.Command.ItemID {
				return true
			}
		}
	}
	return false
}

// trimSettledCommitments keeps the newest settled commitments up to the bound,
// dropping the oldest. Open ones are never dropped.
func trimSettledCommitments(list []contract.MarshalCommitment) []contract.MarshalCommitment {
	settled := make([]int, 0, len(list))
	for n, commitment := range list {
		if commitment.Status != contract.MarshalCommitmentWatching {
			settled = append(settled, n)
		}
	}
	if len(settled) <= marshalWatchSettledLimit {
		return list
	}
	sort.SliceStable(settled, func(i, j int) bool {
		a, b := list[settled[i]], list[settled[j]]
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.UpdatedAt.After(b.UpdatedAt)
		}
		return a.ID < b.ID
	})
	drop := make(map[int]bool, len(settled)-marshalWatchSettledLimit)
	for _, at := range settled[marshalWatchSettledLimit:] {
		drop[at] = true
	}
	out := make([]contract.MarshalCommitment, 0, len(list)-len(drop))
	for n, commitment := range list {
		if !drop[n] {
			out = append(out, commitment)
		}
	}
	return out
}

// trimSettledDecisions keeps the newest settled decisions up to the bound,
// dropping the oldest. Open ones are never dropped.
func trimSettledDecisions(list []contract.MarshalDecision) []contract.MarshalDecision {
	settled := make([]int, 0, len(list))
	for n, decision := range list {
		if decision.Status != contract.MarshalDecisionOpen {
			settled = append(settled, n)
		}
	}
	if len(settled) <= marshalWatchSettledLimit {
		return list
	}
	at := func(decision contract.MarshalDecision) time.Time {
		if decision.SettledAt != nil {
			return *decision.SettledAt
		}
		return decision.CreatedAt
	}
	sort.SliceStable(settled, func(i, j int) bool {
		a, b := list[settled[i]], list[settled[j]]
		if !at(a).Equal(at(b)) {
			return at(a).After(at(b))
		}
		return a.ID < b.ID
	})
	drop := make(map[int]bool, len(settled)-marshalWatchSettledLimit)
	for _, index := range settled[marshalWatchSettledLimit:] {
		drop[index] = true
	}
	out := make([]contract.MarshalDecision, 0, len(list)-len(drop))
	for n, decision := range list {
		if !drop[n] {
			out = append(out, decision)
		}
	}
	return out
}

// marshalWatchClip shortens a stored text to its limit, on rune boundaries so
// the document stays valid UTF-8.
func marshalWatchClip(s string, limit int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	runes := []rune(s)
	return string(runes[:limit])
}

// marshalWatcherEdit is what one watcher mutation may touch, under the store's
// mutex: its durable half, and the visible state a client reads. The caller
// says whether the visible state changed.
type marshalWatcherEdit struct {
	Watcher  *marshalWatcherState
	Watching *contract.MarshalWatching
}

// WatcherRead answers the watch's two halves as they stand: the durable state
// the pass reads and advances, and the visible state the client sees. The
// visible held count is the durable half's, as the snapshot serves it.
func (s *marshalWatchStore) WatcherRead() (marshalWatcherState, contract.MarshalWatching) {
	if s == nil {
		return marshalWatcherState{}, contract.MarshalWatching{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return marshalWatcherState{}, contract.MarshalWatching{}
	}
	state := copyWatcherState(s.watcher)
	visible := s.watching
	if s.watching.Reply != nil {
		reply := *s.watching.Reply
		visible.Reply = &reply
	}
	visible.Held = marshalLoud(state.Held)
	return state, visible
}

// WatcherApply runs fn under the store's mutex and writes the document when fn
// says it wrote. The second boolean is what announces a delta: only a change
// in the visible state does, never a cursor that moved alone.
//
// It is the one mutation path the watch itself has, so the pass, the pause and
// the update that was sent are serialised against each other and land in one
// durable write each.
func (s *marshalWatchStore) WatcherApply(fn func(w *marshalWatcherEdit) (wrote, visible bool)) (bool, error) {
	if s == nil {
		return false, errMarshalWatchUnavailable
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false, errMarshalWatchUnavailable
	}
	edit := marshalWatcherEdit{Watcher: &s.watcher, Watching: &s.watching}
	prevWatcher := copyWatcherState(s.watcher)
	prevWatching := s.watching
	prevWatching.Updates = append([]contract.MarshalUpdate(nil), s.watching.Updates...)
	if s.watching.Reply != nil {
		reply := *s.watching.Reply
		prevWatching.Reply = &reply
	}
	wrote, visible := fn(&edit)
	if !wrote {
		s.mu.Unlock()
		return false, nil
	}
	if err := s.writeLocked(s.documentLocked()); err != nil {
		// The write did not land, so the document on disk still holds what was
		// there before: memory must not keep the state the pass computed, or
		// the next pass would see no change and never write it.
		s.watcher = prevWatcher
		s.watching = prevWatching
		s.mu.Unlock()
		return false, err
	}
	announce := visible
	s.mu.Unlock()
	if announce {
		s.notify()
	}
	return visible, nil
}

// WatcherPause is the person's pause or resume of the watch (D9). It records
// it and leaves everything else as it stands: paused watching still records
// changes, and holds them for the resume.
func (s *marshalWatchStore) WatcherPause(paused bool) error {
	_, err := s.WatcherApply(func(w *marshalWatcherEdit) (wrote, visible bool) {
		if w.Watching.Paused == paused {
			return false, false
		}
		w.Watching.Paused = paused
		return true, true
	})
	return err
}

// openCommitmentItems is every work item an open commitment names, the set the
// notables read as "committed" (D5). A settled one is not watched any more.
func (s *marshalWatchStore) openCommitmentItems() map[string]bool {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.openCommitmentItemsLocked()
}

// openCommitmentItemsLocked is openCommitmentItems for a caller already under
// the store's mutex — the watch pass inside its own WatcherApply — which
// cannot lock again and must not race the commitments it reads.
func (s *marshalWatchStore) openCommitmentItemsLocked() map[string]bool {
	if s == nil || s.closed {
		return nil
	}
	out := map[string]bool{}
	for _, commitment := range s.commitments {
		if commitment.Status != contract.MarshalCommitmentWatching {
			continue
		}
		for _, id := range commitment.ItemIDs {
			id = strings.TrimSpace(id)
			if id != "" {
				out[id] = true
			}
		}
	}
	return out
}

// openCommitmentItemListsLocked is each open commitment's items. The caller holds mu.
func (s *marshalWatchStore) openCommitmentItemListsLocked() [][]string {
	if s == nil || s.closed {
		return nil
	}
	out := make([][]string, 0, len(s.commitments))
	for _, commitment := range s.commitments {
		if commitment.Status != contract.MarshalCommitmentWatching {
			continue
		}
		items := make([]string, 0, len(commitment.ItemIDs))
		for _, id := range commitment.ItemIDs {
			if id = strings.TrimSpace(id); id != "" {
				items = append(items, id)
			}
		}
		out = append(out, items)
	}
	return out
}

// copyWatcherState answers the state whole: a pass edits on a copy and writes
// it back, so a refused write leaves what was there.
func copyWatcherState(state marshalWatcherState) marshalWatcherState {
	out := state
	if state.States != nil {
		out.States = make(map[string]string, len(state.States))
		for id, st := range state.States {
			out.States[id] = st
		}
	}
	if state.Held != nil {
		out.Held = append([]marshalNotable(nil), state.Held...)
	}
	return out
}
