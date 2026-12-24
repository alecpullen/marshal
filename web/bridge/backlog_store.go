package bridge

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

// The backlog store is a project's ranked list of work that is not a plan yet
// (queue specification §6). It is deliberately independent of the factory store
// and of the working drafts: its own directory, its own journal and its own
// ownership lock, so a corrupt or unavailable backlog cannot make drafts or
// items unreadable, and a backlog write can never touch factory state.
//
// The record format, the request-id replay, the conditional version and the
// fsync rules are WorkingDraftStore's; entries are smaller than items and carry
// none of an item's history.

// The wire shapes are contract/backlog.go's, aliased here so the store speaks
// the same names the HTTP and MCP layers will.
type (
	// BacklogEntry is one ranked item of work that is not yet planned.
	BacklogEntry = contract.BacklogEntry
	// BacklogLink is one reference an entry carries.
	BacklogLink = contract.BacklogLink
	// BacklogSource is who asked for an entry.
	BacklogSource = contract.BacklogSource
	// BacklogStart is what a started entry became.
	BacklogStart = contract.BacklogStart
	// BacklogEntryCreate is the body that adds one entry.
	BacklogEntryCreate = contract.BacklogEntryCreate
	// BacklogEntryUpdate is one conditional edit of an entry.
	BacklogEntryUpdate = contract.BacklogEntryUpdate
)

const (
	backlogJournalName   = "journal.jsonl"
	backlogLockName      = "owner.lock"
	backlogJournalSchema = 1
)

// Journal operation kinds. The kind is part of every operation's digest, so a
// request ID reused for a different operation conflicts instead of replaying.
const (
	backlogOpCreate = "create"
	backlogOpUpdate = "update"
	backlogOpDelete = "delete"
	backlogOpStart  = "start"
	// backlogOpSettle is the reconciler's correction of a started entry.
	backlogOpSettle = "settle"
	// backlogOpCheck is the background check's answer about a review note.
	backlogOpCheck = "check"
)

// Entry states (spec §6.1). Only open entries can be started, and Update moves
// an entry only between open and dropped. deleted is the tombstone Delete
// writes: Get returns it, List leaves it out, and no mutation resurrects it.
const (
	backlogOpen    = "open"
	backlogStarted = "started"
	backlogDone    = "done"
	backlogDropped = "dropped"
	backlogDeleted = "deleted"
)

// The priority tiers an entry may carry are the queue's own (factory queue
// priority D1): an entry reuses the vocabulary and normalisation rather than
// keeping a second copy of them.
const (
	backlogPriorityUrgent = contract.FactoryPriorityUrgent
	backlogPriorityHigh   = contract.FactoryPriorityHigh
	backlogPriorityNormal = contract.FactoryPriorityNormal
	backlogPriorityLow    = contract.FactoryPriorityLow
)

// Entry sources (spec §6.1): the person, an MCP client by its id, or the
// bridge filing a review finding it will not act on.
const (
	backlogSourcePerson = "person"
	backlogSourceClient = "client"
	// backlogSourceFactory is the bridge filing a review finding it will not
	// act on (docs/factory-backlog/design.md).
	backlogSourceFactory = "factory"
)

// The link kinds an entry may carry (spec §6.1). A url's reference must be
// https, because a backlog link is opened by the person's browser.
const (
	backlogLinkIssue   = "issue"
	backlogLinkPR      = "pr"
	backlogLinkItem    = "item"
	backlogLinkFinding = "finding"
	backlogLinkEntry   = "entry"
	backlogLinkURL     = "url"
)

// The entry limits of spec §6.1. Notes are measured in bytes and everything
// else in runes, so a limit means what it says in the UI that shows it.
const (
	backlogTitleRunes = 200
	backlogNotesBytes = 64 << 10
	backlogTagCount   = 16
	backlogTagRunes   = 40
	backlogLinkCount  = 32
	backlogRefRunes   = 512
	// backlogNoteRunes bounds the reason a dropped entry carries, in runes so
	// the limit means what it says in the Studio that shows it.
	backlogNoteRunes = 500
)

// errBacklogCorrupt is a journal that cannot be trusted: a bad checksum, schema
// version or record transition. It is always reported wrapped in
// ErrFactoryUnavailable, and the journal is never rebuilt or replaced.
var errBacklogCorrupt = errors.New("backlog journal corrupt")

// backlogRequestRecord is the replay identity of one accepted mutation: the
// canonical digest of (operation, entry, request ID, payload) plus the result
// the caller originally received.
type backlogRequestRecord struct {
	EntryID string
	Digest  string
	Entry   BacklogEntry
}

// backlogPayload is one journal record's content. Records are versioned by the
// enclosing backlogRecord.Schema and carry everything needed to rebuild the
// store exactly, including replay identities.
type backlogPayload struct {
	Sequence  uint64       `json:"sequence"`
	Operation string       `json:"operation"`
	RequestID string       `json:"requestId"`
	Digest    string       `json:"digest"`
	Entry     BacklogEntry `json:"entry"`
}

type backlogRecord struct {
	Schema   uint64          `json:"schema"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// BacklogStore owns single-writer storage of one project's backlog entries.
// Every mutation is serialized under one mutex and appended to the journal with
// a synced write before it is observable in memory.
type BacklogStore struct {
	mu          sync.Mutex
	file        *os.File
	lock        *os.File
	lockPath    string
	entries     map[string]BacklogEntry
	requests    map[string]backlogRequestRecord
	seq         uint64
	now         func() time.Time
	unavailable bool
	closed      bool
}

// backlogDigest is the canonical operation identity: a length-prefixed digest
// of the operation kind, entry ID, request ID and exact payload bytes. The
// expected version is not part of it on purpose: an identical retry must replay
// its original result even after later versions exist.
func backlogDigest(operation, id, requestID string, payload []byte) string {
	var b bytes.Buffer
	for _, s := range []string{operation, id, requestID} {
		_ = binary.Write(&b, binary.BigEndian, uint64(len(s)))
		b.WriteString(s)
	}
	_ = binary.Write(&b, binary.BigEndian, uint64(len(payload)))
	b.Write(payload)
	return factoryDigest(b.Bytes())
}

// backlogContentBytes validates one entry's editable content and returns its
// canonical encoding.
func backlogContentBytes(title, notes string, tags []string, links []BacklogLink) ([]byte, error) {
	if err := backlogCheckContent(title, notes, tags, links); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(struct {
		Title string        `json:"title"`
		Notes string        `json:"notes"`
		Tags  []string      `json:"tags"`
		Links []BacklogLink `json:"links"`
	}{title, notes, tags, links})
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// backlogCheckContent holds one entry's editable fields to spec §6.1's limits.
// A refusal here means the entry is not writable at all, so every writer and
// the replay of every record apply the same rule.
func backlogCheckContent(title, notes string, tags []string, links []BacklogLink) error {
	if strings.TrimSpace(title) == "" {
		return fmt.Errorf("backlog entry title required")
	}
	if n := utf8.RuneCountInString(title); n > backlogTitleRunes {
		return fmt.Errorf("backlog entry title is %d runes, at most %d allowed", n, backlogTitleRunes)
	}
	if len(notes) > backlogNotesBytes {
		return fmt.Errorf("backlog entry notes are %d bytes, at most %d allowed", len(notes), backlogNotesBytes)
	}
	if len(tags) > backlogTagCount {
		return fmt.Errorf("backlog entry has %d tags, at most %d allowed", len(tags), backlogTagCount)
	}
	for _, tag := range tags {
		if n := utf8.RuneCountInString(tag); n > backlogTagRunes {
			return fmt.Errorf("backlog entry tag %q is %d runes, at most %d allowed", tag, n, backlogTagRunes)
		}
	}
	if len(links) > backlogLinkCount {
		return fmt.Errorf("backlog entry has %d links, at most %d allowed", len(links), backlogLinkCount)
	}
	for _, link := range links {
		if err := backlogCheckLink(link); err != nil {
			return err
		}
	}
	return nil
}

func backlogCheckLink(link BacklogLink) error {
	switch link.Kind {
	case backlogLinkIssue, backlogLinkPR, backlogLinkItem, backlogLinkFinding, backlogLinkEntry, backlogLinkURL:
	default:
		return fmt.Errorf("backlog link kind %q is not one of issue, pr, item, finding, entry, url", link.Kind)
	}
	if strings.TrimSpace(link.Ref) == "" {
		return fmt.Errorf("backlog %s link has no reference", link.Kind)
	}
	if n := utf8.RuneCountInString(link.Ref); n > backlogRefRunes {
		return fmt.Errorf("backlog %s link reference is %d runes, at most %d allowed", link.Kind, n, backlogRefRunes)
	}
	if link.Kind == backlogLinkURL {
		u, err := url.Parse(link.Ref)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
			return fmt.Errorf("backlog url link %q is not an https URL", link.Ref)
		}
	}
	return nil
}

// backlogCheckSource holds one entry's source to the kinds of caller spec §6.1
// allows: the person, an MCP client, or the bridge filing a review finding. A
// client source without its id cannot be attributed, so it is refused rather
// than stored anonymously.
func backlogCheckSource(source BacklogSource) error {
	switch source.Kind {
	case backlogSourcePerson, backlogSourceFactory:
		return nil
	case backlogSourceClient:
		if strings.TrimSpace(source.ClientID) == "" {
			return fmt.Errorf("backlog client source has no client id")
		}
		return nil
	default:
		return fmt.Errorf("backlog source kind %q is not one of person, client, factory", source.Kind)
	}
}

// backlogNormalizePriority answers the value an entry stores for a priority,
// with the queue's own vocabulary and normalisation: an empty priority and
// "normal" both mean normal and store as "", so an entry written before
// priorities existed keeps its bytes, and anything outside the four tiers is
// refused naming the field.
func backlogNormalizePriority(raw string) (string, error) {
	stored, _, err := factoryNormalizePriority(raw)
	if err != nil {
		return "", factoryInputRefusal("priority", err.Error())
	}
	return stored, nil
}

// backlogCheckEntry validates a whole stored entry, both on replay and after a
// mutation. It is what keeps a journal record from meaning something this
// version would never have written.
func backlogCheckEntry(e BacklogEntry) error {
	if err := backlogCheckContent(e.Title, e.Notes, e.Tags, e.Links); err != nil {
		return err
	}
	// The stored tier is canonical: normal is stored as "", never as "normal".
	if stored, _, err := factoryNormalizePriority(e.Priority); err != nil || stored != e.Priority {
		return fmt.Errorf("backlog entry priority %q is not one of urgent, high, normal or low, or not normalised", e.Priority)
	}
	if err := backlogCheckSource(e.Source); err != nil {
		return err
	}
	if e.Rank == "" || !factoryRankValid(e.Rank) {
		return fmt.Errorf("backlog entry rank %q is not a rank", e.Rank)
	}
	if e.Version == 0 {
		return fmt.Errorf("backlog entry has no version")
	}
	switch e.State {
	case backlogOpen, backlogDropped:
		if e.Started != nil {
			return fmt.Errorf("backlog entry is %s and still carries a start record", e.State)
		}
	case backlogStarted, backlogDone:
		if e.Started == nil {
			return fmt.Errorf("backlog entry is %s with no start record", e.State)
		}
	case backlogDeleted:
	default:
		return fmt.Errorf("backlog entry state %q is not one of open, started, done, dropped, deleted", e.State)
	}
	return nil
}

// backlogReopenable reports whether Update may move an entry from state. Only
// open and dropped are reachable from the edit surface: started and done are
// the reconciler's (spec §6.3).
func backlogReopenable(state string) bool {
	return state == backlogOpen || state == backlogDropped
}

// backlogStartEqual reports whether two start records describe the same work,
// so a reconciler that repeats itself writes nothing.
func backlogStartEqual(a, b *BacklogStart) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// OpenBacklogStore opens or creates the store in dir. A missing directory is
// created private to the user; a missing journal is an empty store. A journal
// that fails its checksum or schema version is reported as unavailable rather
// than replaced.
func OpenBacklogStore(dir string, now func() time.Time) (*BacklogStore, error) {
	if now == nil {
		now = time.Now
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, fmt.Errorf("%w: %v", ErrFactoryUnavailable, e)
	}
	lockPath := filepath.Join(dir, backlogLockName)
	l, e := acquireWorkingDraftLock(lockPath)
	if e != nil {
		if errors.Is(e, errWorkingDraftOwned) {
			return nil, fmt.Errorf("%w: %v", ErrFactoryLocked, e)
		}
		return nil, fmt.Errorf("%w: %v", ErrFactoryUnavailable, e)
	}
	s := &BacklogStore{lock: l, lockPath: lockPath, now: now, entries: map[string]BacklogEntry{}, requests: map[string]backlogRequestRecord{}}
	fail := func(e error) (*BacklogStore, error) {
		_ = s.Close()
		return nil, fmt.Errorf("%w: %v", ErrFactoryUnavailable, e)
	}
	token := make([]byte, 32)
	if _, e = rand.Read(token); e != nil {
		return fail(e)
	}
	if _, e = io.WriteString(l, workingDraftLockContent(os.Getpid(), token)); e != nil {
		return fail(e)
	}
	if e = l.Sync(); e != nil {
		return fail(e)
	}
	s.file, e = os.OpenFile(filepath.Join(dir, backlogJournalName), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return fail(e)
	}
	if e = s.replay(); e != nil {
		return fail(e)
	}
	if _, e = s.file.Seek(0, io.SeekEnd); e != nil {
		return fail(e)
	}
	// Persist the journal directory entry before acknowledging any mutation.
	d, err := os.Open(dir)
	if err != nil {
		return fail(err)
	}
	err = d.Sync()
	closeErr := d.Close()
	if err != nil {
		return fail(err)
	}
	if closeErr != nil {
		return fail(closeErr)
	}
	return s, nil
}

// replay rebuilds memory from the journal. Records are read in bounded chunks,
// so a corrupt or hostile journal cannot allocate without limit.
func (s *BacklogStore) replay() error {
	var line []byte
	buf := make([]byte, 32<<10)
	var offset int64
	for {
		n, e := s.file.Read(buf)
		for _, c := range buf[:n] {
			line = append(line, c)
			if len(line) > factoryRecordLimit {
				return errBacklogCorrupt
			}
			if c != '\n' {
				continue
			}
			if e := s.replayRecord(line[:len(line)-1]); e != nil {
				return e
			}
			offset += int64(len(line))
			line = nil
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	if len(line) > 0 {
		// An interrupted append: it was never acknowledged, so drop the fragment
		// rather than treating the whole journal as corrupt.
		if e := s.file.Truncate(offset); e != nil {
			return e
		}
		return s.file.Sync()
	}
	return nil
}

func (s *BacklogStore) replayRecord(line []byte) error {
	var r backlogRecord
	var p backlogPayload
	if json.Unmarshal(line, &r) != nil || factoryDigest(r.Payload) != r.Checksum || json.Unmarshal(r.Payload, &p) != nil {
		return errBacklogCorrupt
	}
	// Require the exact canonical encoding this store writes, so a record means
	// one thing only.
	canonical, e := json.Marshal(p)
	if e != nil || !bytes.Equal(canonical, r.Payload) || r.Schema != backlogJournalSchema || p.Sequence != s.seq+1 || p.RequestID == "" || p.Digest == "" {
		return errBacklogCorrupt
	}
	if _, ok := s.requests[p.RequestID]; ok {
		return errBacklogCorrupt
	}
	if e := s.apply(p); e != nil {
		return errBacklogCorrupt
	}
	s.seq = p.Sequence
	return nil
}

// apply validates one record's transition and installs it, both on replay and
// after a durable append.
func (s *BacklogStore) apply(p backlogPayload) error {
	e := p.Entry
	if e.ID == "" || e.ProjectRoot == "" {
		return errBacklogCorrupt
	}
	if err := backlogCheckEntry(e); err != nil {
		return errBacklogCorrupt
	}
	old, exists := s.entries[e.ID]
	next := func() bool {
		return exists && old.Version+1 == e.Version && old.ProjectRoot == e.ProjectRoot
	}
	switch p.Operation {
	case backlogOpCreate:
		if exists || e.Version != 1 || e.State != backlogOpen {
			return errBacklogCorrupt
		}
	case backlogOpUpdate:
		if !next() || old.State == backlogDeleted {
			return errBacklogCorrupt
		}
		// A state change happens only between open and dropped: started and done
		// are the reconciler's to set.
		if old.State != e.State && !(backlogReopenable(old.State) && backlogReopenable(e.State)) {
			return errBacklogCorrupt
		}
	case backlogOpDelete:
		if !next() || e.State != backlogDeleted || old.State == backlogDeleted {
			return errBacklogCorrupt
		}
	case backlogOpStart:
		if !next() || e.State != backlogStarted || old.State != backlogOpen {
			return errBacklogCorrupt
		}
	case backlogOpSettle:
		if !next() || !(e.State == backlogDone || e.State == backlogOpen || e.State == backlogStarted) {
			return errBacklogCorrupt
		}
		// A started entry settles; an open one is adopted by the item that
		// names it, which is the link a start that could not be recorded
		// leaves behind (backlogStore.Settle). Adoption is the narrow case:
		// the settle names an item and no draft, and it moves an entry that
		// carries no start record.
		if old.State != backlogStarted {
			if old.State != backlogOpen || e.Started == nil || e.Started.ItemID == "" || e.Started.DraftID != "" {
				return errBacklogCorrupt
			}
		}
	case backlogOpCheck:
		if !next() || old.State != backlogOpen || !backlogIsNote(old) || e.Check == nil {
			return errBacklogCorrupt
		}
		if e.State != backlogOpen && e.State != backlogDropped {
			return errBacklogCorrupt
		}
		// Replay holds the same invariants RecordCheck writes: the six answer
		// words, the two judgment words or none, and a dropped note only for
		// an answer the check may close with.
		if !backlogCheckAnswerValid(e.Check.Answer) {
			return errBacklogCorrupt
		}
		switch e.Check.Judged {
		case "", backlogCheckJudgedAgreed, backlogCheckJudgedRefused:
		default:
			return errBacklogCorrupt
		}
		if e.State == backlogDropped && backlogCheckCloseNote(*e.Check) == "" {
			return errBacklogCorrupt
		}
	default:
		return errBacklogCorrupt
	}
	stored := factoryCopy(e)
	s.entries[stored.ID] = stored
	s.requests[p.RequestID] = backlogRequestRecord{EntryID: stored.ID, Digest: p.Digest, Entry: stored}
	return nil
}

// Close is idempotent. It releases the journal and releases the ownership lock
// through the platform helper.
func (s *BacklogStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var e error
	if s.file != nil {
		e = s.file.Close()
	}
	if s.lock != nil {
		// On Unix the kernel's flock is the ownership and the lock file stays
		// in place: unlinking it is the race this store's lock exists to avoid.
		if x := releaseWorkingDraftLock(s.lock, s.lockPath); e == nil {
			e = x
		}
	}
	return e
}

func (s *BacklogStore) writable() error {
	if s.closed || s.unavailable {
		return ErrFactoryUnavailable
	}
	return nil
}

// readable still serves memory after a failed write, so a caller can show the
// last durably stored state; a closed store serves nothing.
func (s *BacklogStore) readable() error {
	if s.closed {
		return ErrFactoryUnavailable
	}
	return nil
}

// replayRequest resolves an operation identity before any version comparison.
// An identical retry returns the original result; a reused request ID with a
// different digest conflicts.
func (s *BacklogStore) replayRequest(requestID, id, digest string) (BacklogEntry, bool, error) {
	p, ok := s.requests[requestID]
	if !ok {
		return BacklogEntry{}, false, nil
	}
	if p.Digest != digest || (id != "" && p.EntryID != id) {
		return BacklogEntry{}, true, fmt.Errorf("%w: request id reused with a different payload", ErrFactoryConflict)
	}
	return factoryCopy(p.Entry), true, nil
}

// Get returns the entry including a deleted tombstone, so a client can compare
// its own copy with the recorded deletion. Project authorization happens at the
// service boundary.
func (s *BacklogStore) Get(id string) (BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.readable(); e != nil {
		return BacklogEntry{}, e
	}
	e, ok := s.entries[id]
	if !ok {
		return BacklogEntry{}, ErrFactoryNotFound
	}
	return factoryCopy(e), nil
}

// List returns the non-deleted entries of exactly one project root, in rank
// order: the rank bytewise, then the id so two entries that share a rank still
// list in a stable order.
func (s *BacklogStore) List(projectRoot string) ([]BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.readable(); e != nil {
		return nil, e
	}
	out := make([]BacklogEntry, 0, len(s.entries))
	for _, e := range s.entries {
		if e.State == backlogDeleted || e.ProjectRoot != projectRoot {
			continue
		}
		out = append(out, factoryCopy(e))
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Rank != out[b].Rank {
			return out[a].Rank < out[b].Rank
		}
		return out[a].ID < out[b].ID
	})
	return out, nil
}

// Create stores a new open entry at the bottom of its project's list. Project
// root is opaque here: registering and authorizing it is the service boundary's
// job.
func (s *BacklogStore) Create(c BacklogEntryCreate, source BacklogSource) (BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.writable(); e != nil {
		return BacklogEntry{}, e
	}
	if strings.TrimSpace(c.RequestID) == "" {
		return BacklogEntry{}, fmt.Errorf("requestId required")
	}
	if strings.TrimSpace(c.ProjectRoot) == "" {
		return BacklogEntry{}, fmt.Errorf("project root required")
	}
	raw, e := backlogContentBytes(c.Title, c.Notes, c.Tags, c.Links)
	if e != nil {
		return BacklogEntry{}, e
	}
	priority, e := backlogNormalizePriority(c.Priority)
	if e != nil {
		return BacklogEntry{}, e
	}
	if e = backlogCheckSource(source); e != nil {
		return BacklogEntry{}, e
	}
	// The project and the source are part of the create payload: the same
	// request ID cannot replay an entry into a different project or under a
	// different caller.
	identity, e := json.Marshal(struct {
		ProjectRoot string          `json:"projectRoot"`
		Content     json.RawMessage `json:"content"`
		Priority    string          `json:"priority"`
		Source      BacklogSource   `json:"source"`
	}{c.ProjectRoot, raw, priority, source})
	if e != nil {
		return BacklogEntry{}, e
	}
	digest := backlogDigest(backlogOpCreate, "", c.RequestID, identity)
	if replayed, ok, err := s.replayRequest(c.RequestID, "", digest); ok {
		return replayed, err
	}
	rank := factoryRankBetween(s.lastRank(c.ProjectRoot), "")
	if rank == "" {
		return BacklogEntry{}, fmt.Errorf("%w: the project's last rank %q has no room below it", ErrFactoryConflict, s.lastRank(c.ProjectRoot))
	}
	idBytes := make([]byte, 16)
	if _, e = rand.Read(idBytes); e != nil {
		return BacklogEntry{}, e
	}
	now := s.now().UTC()
	entry := BacklogEntry{
		ID: hex.EncodeToString(idBytes), ProjectRoot: c.ProjectRoot,
		Title: c.Title, Notes: c.Notes, Tags: c.Tags, Links: c.Links,
		Rank: rank, Priority: priority, State: backlogOpen, Source: source,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	return s.append(backlogPayload{Operation: backlogOpCreate, RequestID: c.RequestID, Digest: digest, Entry: entry})
}

// lastRank is the highest rank among one project's live entries, which is where
// a new entry goes. Ranks sort bytewise, so the highest one is the last entry
// List returns.
func (s *BacklogStore) lastRank(projectRoot string) string {
	last := ""
	for _, e := range s.entries {
		if e.State == backlogDeleted || e.ProjectRoot != projectRoot {
			continue
		}
		if e.Rank > last {
			last = e.Rank
		}
	}
	return last
}

// Update conditionally applies the given fields, the state change (only between
// open and dropped, and only from those) and a move.
func (s *BacklogStore) Update(id string, u BacklogEntryUpdate) (BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.writable(); e != nil {
		return BacklogEntry{}, e
	}
	if strings.TrimSpace(u.RequestID) == "" {
		return BacklogEntry{}, fmt.Errorf("requestId required")
	}
	if u.State != "" && !backlogReopenable(u.State) {
		return BacklogEntry{}, fmt.Errorf("backlog entry state %q is not one this call may set: open or dropped", u.State)
	}
	if u.Before != "" && u.Before == u.After {
		return BacklogEntry{}, fmt.Errorf("backlog move names %q as both before and after", u.Before)
	}
	if u.Priority != nil {
		if _, e := backlogNormalizePriority(*u.Priority); e != nil {
			return BacklogEntry{}, e
		}
	}
	// A reason says why the entry was dropped, so it is accepted only with the
	// drop itself. It joins the digest when present, so a request that has no
	// reason — one recorded before reasons existed — still replays.
	var note *string
	if u.Note != nil {
		if u.State != backlogDropped {
			return BacklogEntry{}, fmt.Errorf("backlog entry note is accepted only with state dropped")
		}
		trimmed := strings.TrimSpace(*u.Note)
		if n := utf8.RuneCountInString(trimmed); n > backlogNoteRunes {
			return BacklogEntry{}, fmt.Errorf("backlog entry note is %d runes, at most %d allowed", n, backlogNoteRunes)
		}
		note = &trimmed
	}
	raw, e := json.Marshal(struct {
		Title    *string        `json:"title,omitempty"`
		Notes    *string        `json:"notes,omitempty"`
		Tags     *[]string      `json:"tags,omitempty"`
		Links    *[]BacklogLink `json:"links,omitempty"`
		State    string         `json:"state,omitempty"`
		Before   string         `json:"before,omitempty"`
		After    string         `json:"after,omitempty"`
		Priority *string        `json:"priority,omitempty"`
		Note     *string        `json:"note,omitempty"`
	}{u.Title, u.Notes, u.Tags, u.Links, u.State, u.Before, u.After, u.Priority, note})
	if e != nil {
		return BacklogEntry{}, e
	}
	digest := backlogDigest(backlogOpUpdate, id, u.RequestID, raw)
	if replayed, ok, err := s.replayRequest(u.RequestID, id, digest); ok {
		return replayed, err
	}
	old, ok := s.entries[id]
	if !ok {
		return BacklogEntry{}, ErrFactoryNotFound
	}
	if old.State == backlogDeleted {
		return BacklogEntry{}, fmt.Errorf("%w: entry is deleted", ErrFactoryConflict)
	}
	if old.Version != u.ExpectedVersion {
		return BacklogEntry{}, fmt.Errorf("%w: expected version %d, have %d", ErrFactoryConflict, u.ExpectedVersion, old.Version)
	}
	if u.State != "" && old.State != u.State && !backlogReopenable(old.State) {
		return BacklogEntry{}, fmt.Errorf("%w: entry is %s; it returns to open through the reconciler", ErrFactoryConflict, old.State)
	}
	entry := old
	if u.Title != nil {
		entry.Title = *u.Title
	}
	if u.Notes != nil {
		entry.Notes = *u.Notes
	}
	if u.Tags != nil {
		entry.Tags = factoryCopy(*u.Tags)
	}
	if u.Links != nil {
		entry.Links = factoryCopy(*u.Links)
	}
	if u.Priority != nil {
		priority, e := backlogNormalizePriority(*u.Priority)
		if e != nil {
			return BacklogEntry{}, e
		}
		entry.Priority = priority
	}
	if u.State != "" {
		entry.State = u.State
		if entry.State == backlogDropped {
			if note != nil {
				entry.Note = *note
			}
		} else if old.State == backlogDropped {
			// Reopening clears the reason the drop carried. A no-op state on an
			// open entry leaves the note the reconciler wrote.
			entry.Note = ""
		}
		if entry.Check != nil && backlogIsNote(old) {
			check := *entry.Check
			if old.State == backlogOpen && entry.State == backlogDropped &&
				check.Judged == "" && check.Answer != backlogCheckAnswerStill && check.Answer != backlogCheckAnswerUnsure {
				check.Judged = backlogCheckJudgedAgreed
				entry.Check = &check
			}
			if old.State == backlogDropped && entry.State == backlogOpen &&
				check.Answer != backlogCheckAnswerStill && check.Answer != backlogCheckAnswerUnsure {
				check.Judged = backlogCheckJudgedRefused
				entry.Check = &check
			}
		}
	}
	if u.Before != "" || u.After != "" {
		rank, e := s.rankForMove(old, u.Before, u.After)
		if e != nil {
			return BacklogEntry{}, e
		}
		entry.Rank = rank
	}
	if e := backlogCheckContent(entry.Title, entry.Notes, entry.Tags, entry.Links); e != nil {
		return BacklogEntry{}, e
	}
	entry.Version = old.Version + 1
	entry.UpdatedAt = s.now().UTC()
	return s.append(backlogPayload{Operation: backlogOpUpdate, RequestID: u.RequestID, Digest: digest, Entry: entry})
}

// backlogCheckCloseNote is the note a check-closed review note carries: the
// answer's own words and its reason. A reason past the note limit is cut.
func backlogCheckCloseNote(check BacklogCheck) string {
	var prefix string
	switch check.Answer {
	case backlogCheckAnswerFixed:
		prefix = "Fixed: "
	case backlogCheckAnswerOutdated:
		prefix = "Out of date: "
	case backlogCheckAnswerDuplicate:
		prefix = "Duplicate: "
	case backlogCheckAnswerNotWorth:
		prefix = backlogClosedNotWorth + ": "
	default:
		return ""
	}
	note := []rune(prefix + strings.TrimSpace(check.Reason))
	if len(note) > backlogNoteRunes {
		note = note[:backlogNoteRunes]
	}
	return string(note)
}

// RecordCheck records the background check's answer about one open review note
// under its expected version. With close, the note is also dropped with a note
// made from the answer; an answer that is not fixed, outdated, duplicate or not
// worth doing leaves the note open.
func (s *BacklogStore) RecordCheck(id string, expectedVersion uint64, check BacklogCheck, close bool) (BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.writable(); e != nil {
		return BacklogEntry{}, e
	}
	switch check.Answer {
	case backlogCheckAnswerFixed, backlogCheckAnswerOutdated, backlogCheckAnswerDuplicate,
		backlogCheckAnswerNotWorth, backlogCheckAnswerStill, backlogCheckAnswerUnsure:
	default:
		return BacklogEntry{}, fmt.Errorf("backlog check answer %q is not one of fixed, outdated, duplicate, not_worth, still, unsure", check.Answer)
	}
	raw, e := json.Marshal(struct {
		Check BacklogCheck `json:"check"`
		Close bool         `json:"close"`
	}{check, close})
	if e != nil {
		return BacklogEntry{}, e
	}
	// The request ID names the version the caller expected, so an identical
	// retry replays before the version comparison rather than conflicting with
	// the entry its own first attempt wrote.
	requestID := fmt.Sprintf("check:%s@%d", id, expectedVersion)
	digest := backlogDigest(backlogOpCheck, id, requestID, raw)
	if replayed, ok, err := s.replayRequest(requestID, id, digest); ok {
		return replayed, err
	}
	old, ok := s.entries[id]
	if !ok {
		return BacklogEntry{}, ErrFactoryNotFound
	}
	if !backlogIsNote(old) || old.State != backlogOpen {
		return BacklogEntry{}, fmt.Errorf("%w: only an open review note can be checked", ErrFactoryConflict)
	}
	if old.Version != expectedVersion {
		return BacklogEntry{}, fmt.Errorf("%w: expected version %d, have %d", ErrFactoryConflict, expectedVersion, old.Version)
	}
	entry := old
	entry.Version = old.Version + 1
	entry.UpdatedAt = s.now().UTC()
	recorded := check
	entry.Check = &recorded
	if close {
		if note := backlogCheckCloseNote(check); note != "" {
			entry.State = backlogDropped
			entry.Note = note
		}
	}
	return s.append(backlogPayload{Operation: backlogOpCheck, RequestID: requestID, Digest: digest, Entry: entry})
}

// rankForMove answers the rank that puts entry beside the neighbour before or
// after names, among the project's other live entries. Neither names the
// bottom of the list. The moved entry is left out of its own neighbourhood, so
// a move never depends on where it is now.
func (s *BacklogStore) rankForMove(entry BacklogEntry, before, after string) (string, error) {
	live := make([]BacklogEntry, 0, len(s.entries))
	for _, e := range s.entries {
		if e.ID == entry.ID || e.State == backlogDeleted || e.ProjectRoot != entry.ProjectRoot {
			continue
		}
		live = append(live, e)
	}
	sort.Slice(live, func(a, b int) bool {
		if live[a].Rank != live[b].Rank {
			return live[a].Rank < live[b].Rank
		}
		return live[a].ID < live[b].ID
	})
	index := func(neighbour string) (int, error) {
		for i := range live {
			if live[i].ID == neighbour {
				return i, nil
			}
		}
		return 0, fmt.Errorf("%w: move names %q, which is not a live entry of this project", ErrFactoryNotFound, neighbour)
	}
	lower, upper := "", ""
	if after != "" {
		i, e := index(after)
		if e != nil {
			return "", e
		}
		lower = live[i].Rank
		if i+1 < len(live) {
			upper = live[i+1].Rank
		}
	}
	if before != "" {
		i, e := index(before)
		if e != nil {
			return "", e
		}
		upper = live[i].Rank
		if i > 0 && after == "" {
			lower = live[i-1].Rank
		}
	}
	if lower != "" && upper != "" && lower >= upper {
		return "", fmt.Errorf("%w: %q is not above %q, so there is no place between them", ErrFactoryConflict, before, after)
	}
	rank := factoryRankBetween(lower, upper)
	if rank == "" {
		return "", fmt.Errorf("%w: there is no rank between %q and %q", ErrFactoryConflict, lower, upper)
	}
	return rank, nil
}

// Delete records a tombstone. It never deletes the journal history, and a
// deleted entry is never resurrected.
func (s *BacklogStore) Delete(id, requestID string, expectedVersion uint64) (BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.writable(); e != nil {
		return BacklogEntry{}, e
	}
	if strings.TrimSpace(requestID) == "" {
		return BacklogEntry{}, fmt.Errorf("requestId required")
	}
	digest := backlogDigest(backlogOpDelete, id, requestID, nil)
	if replayed, ok, err := s.replayRequest(requestID, id, digest); ok {
		return replayed, err
	}
	old, ok := s.entries[id]
	if !ok {
		return BacklogEntry{}, ErrFactoryNotFound
	}
	if old.State == backlogDeleted {
		return BacklogEntry{}, fmt.Errorf("%w: entry is already deleted", ErrFactoryConflict)
	}
	if old.Version != expectedVersion {
		return BacklogEntry{}, fmt.Errorf("%w: expected version %d, have %d", ErrFactoryConflict, expectedVersion, old.Version)
	}
	entry := old
	entry.Version = old.Version + 1
	entry.State = backlogDeleted
	entry.UpdatedAt = s.now().UTC()
	return s.append(backlogPayload{Operation: backlogOpDelete, RequestID: requestID, Digest: digest, Entry: entry})
}

// Start records that an open entry became work. Only an open entry can be
// started; a started, done or dropped one refuses.
func (s *BacklogStore) Start(id, requestID string, expectedVersion uint64, start BacklogStart) (BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.writable(); e != nil {
		return BacklogEntry{}, e
	}
	if strings.TrimSpace(requestID) == "" {
		return BacklogEntry{}, fmt.Errorf("requestId required")
	}
	if start.DraftID == "" && start.ItemID == "" {
		return BacklogEntry{}, fmt.Errorf("a start record needs a draft id or an item id")
	}
	raw, e := json.Marshal(start)
	if e != nil {
		return BacklogEntry{}, e
	}
	digest := backlogDigest(backlogOpStart, id, requestID, raw)
	if replayed, ok, err := s.replayRequest(requestID, id, digest); ok {
		return replayed, err
	}
	old, ok := s.entries[id]
	if !ok {
		return BacklogEntry{}, ErrFactoryNotFound
	}
	if old.State != backlogOpen {
		return BacklogEntry{}, fmt.Errorf("%w: entry is %s, only an open entry can be started", ErrFactoryConflict, old.State)
	}
	if old.Version != expectedVersion {
		return BacklogEntry{}, fmt.Errorf("%w: expected version %d, have %d", ErrFactoryConflict, expectedVersion, old.Version)
	}
	entry := old
	entry.Version = old.Version + 1
	entry.State = backlogStarted
	started := start
	entry.Started = &started
	entry.UpdatedAt = s.now().UTC()
	return s.append(backlogPayload{Operation: backlogOpStart, RequestID: requestID, Digest: digest, Entry: entry})
}

// Settle is the reconciler's write: it corrects a started entry to done, moves
// its start record from the draft it became to the item, or returns it to open
// with a note. It is idempotent — a repeat of an outcome the entry already
// records writes nothing — so a reconciler that runs twice is harmless.
//
// It also adopts: an open entry an item names is settled to that item, which is
// the one transition an entry that never recorded its start accepts. A create
// writes its item and then records the start in the same admission, so a
// backlog write that lands between the two leaves the item written and the
// entry open; the item's own link is the durable record of what happened, and
// adopting it is what keeps the entry from being stranded (the reconciler's
// backlogAdopt). Adoption names an item and no draft, because a draft only
// exists for work that has not become an item yet.
func (s *BacklogStore) Settle(id string, start BacklogStart, state, note string) (BacklogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.writable(); e != nil {
		return BacklogEntry{}, e
	}
	if state != backlogOpen && state != backlogStarted && state != backlogDone {
		return BacklogEntry{}, fmt.Errorf("backlog entry cannot be settled to %q: open, started or done", state)
	}
	if state == backlogStarted || state == backlogDone {
		if start.DraftID == "" && start.ItemID == "" {
			return BacklogEntry{}, fmt.Errorf("settling to %s needs the draft or item the entry became", state)
		}
	}
	old, ok := s.entries[id]
	if !ok {
		return BacklogEntry{}, ErrFactoryNotFound
	}
	if old.State == backlogDeleted {
		return BacklogEntry{}, fmt.Errorf("%w: entry is deleted", ErrFactoryConflict)
	}
	// A settlement the entry already records writes nothing: the reconciler runs
	// on every item change, so a repeat is the normal case, not an error.
	if old.State == state && backlogStartEqual(old.Started, &start) && old.Note == note {
		return factoryCopy(old), nil
	}
	// An open entry is adoptable by the item that names it and by nothing else:
	// a settle that carries a draft is correcting work already started, so it
	// refuses here rather than inventing a start.
	if old.State != backlogStarted && !(old.State == backlogOpen && start.ItemID != "" && start.DraftID == "") {
		return BacklogEntry{}, fmt.Errorf("%w: entry is %s, only a started entry settles", ErrFactoryConflict, old.State)
	}
	raw, e := json.Marshal(struct {
		Start BacklogStart `json:"started"`
		State string       `json:"state"`
		Note  string       `json:"note"`
	}{start, state, note})
	if e != nil {
		return BacklogEntry{}, e
	}
	// The reconciler names no request ID, so the identity of one settlement is
	// the entry and the version it corrects: a repeat of the same intent at the
	// same version replays, and a later correction is a new operation.
	requestID := fmt.Sprintf("reconcile:%s@%d", id, old.Version)
	digest := backlogDigest(backlogOpSettle, id, requestID, raw)
	if replayed, ok, err := s.replayRequest(requestID, id, digest); ok {
		return replayed, err
	}
	entry := old
	entry.Version = old.Version + 1
	entry.State = state
	entry.Note = note
	if state == backlogOpen {
		// The entry is work again, so it has nothing it became.
		entry.Started = nil
	} else {
		started := start
		entry.Started = &started
	}
	entry.UpdatedAt = s.now().UTC()
	return s.append(backlogPayload{Operation: backlogOpSettle, RequestID: requestID, Digest: digest, Entry: entry})
}

// append durably writes one record and only then makes it observable. A failed
// write or sync leaves the previous state in memory and marks the store
// unavailable, so a caller is never told a mutation was saved when it was not.
func (s *BacklogStore) append(p backlogPayload) (BacklogEntry, error) {
	p.Sequence = s.seq + 1
	payload, e := json.Marshal(p)
	if e != nil {
		return BacklogEntry{}, e
	}
	line, e := json.Marshal(backlogRecord{backlogJournalSchema, payload, factoryDigest(payload)})
	if e != nil {
		return BacklogEntry{}, e
	}
	line = append(line, '\n')
	if len(line) > factoryRecordLimit {
		return BacklogEntry{}, fmt.Errorf("backlog journal record exceeds 16 MiB")
	}
	n, e := s.file.Write(line)
	if e == nil && n != len(line) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = s.file.Sync()
	}
	if e != nil {
		s.unavailable = true
		return BacklogEntry{}, fmt.Errorf("%w: %v", ErrFactoryUnavailable, e)
	}
	if e = s.apply(p); e != nil {
		s.unavailable = true
		return BacklogEntry{}, fmt.Errorf("%w: %v", ErrFactoryUnavailable, e)
	}
	s.seq = p.Sequence
	return factoryCopy(p.Entry), nil
}
