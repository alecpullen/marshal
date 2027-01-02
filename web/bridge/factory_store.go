package bridge

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	factoryRequestLimit = 2 << 20
	factoryImportLimit  = 1 << 20
	factoryRecordLimit  = 16 << 20
	// factoryLivePendingLimit is how many distinct items may be coalesced
	// before the live change sink asks readers to reconcile instead.
	factoryLivePendingLimit = 256
)

var (
	ErrFactoryConflict    = errors.New("factory conflict")
	ErrFactoryLocked      = errors.New("factory store already owned; confirm previous bridge stopped before removing owner.lock")
	ErrFactoryCorrupt     = errors.New("factory journal corrupt")
	ErrFactoryUnavailable = errors.New("factory store unavailable")
	ErrFactoryNotFound    = errors.New("factory item not found")
)

// factoryLockPIDPrefix starts the ownership lock's note, whose first line names
// the process that took it. On Unix the kernel's flock is the ownership and the
// note is informational only; on other platforms exclusive creation is the
// ownership and the note is left for an operator, never consulted.
const factoryLockPIDPrefix = "pid:"

// factoryLockContent is what the ownership lock records: the writing process and
// a random token. On Unix the kernel's flock is the ownership and this is only a
// note; on other platforms the exclusive file is the ownership, and a lock left
// by a dead process is not reclaimed automatically.
func factoryLockContent(pid int, token []byte) string {
	return fmt.Sprintf("%s%d\n%s\n", factoryLockPIDPrefix, pid, hex.EncodeToString(token))
}

type factoryPayload struct {
	Format      uint64      `json:"format"`
	Sequence    uint64      `json:"sequence"`
	RequestID   string      `json:"requestId"`
	ItemID      string      `json:"itemId"`
	CommandHash string      `json:"commandHash"`
	Item        FactoryItem `json:"item"`
	// Kind, Base and Index are format 2's own fields, and are omitted from a
	// format 1 record, so every record written before compaction existed still
	// re-encodes to exactly the bytes it was written with.
	Kind  string              `json:"kind,omitempty"`
	Base  *factoryCompactBase `json:"base,omitempty"`
	Index []factoryIndexEntry `json:"index,omitempty"`
}
type factoryRecord struct {
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// The journal's formats. Format 1 is an ordinary record: one request, one item
// version, whole. Format 2 is a compacted journal's preamble: a base, then one
// snapshot per item, then the request index, then ordinary records as before.
const (
	factoryFormatOrdinary  = 1
	factoryFormatCompacted = 2

	factoryKindBase     = "base"
	factoryKindSnapshot = "snapshot"
	factoryKindIndex    = "index"
)

// factoryCompactBase is the first record of a format 2 journal: the sequence
// the compacted journal continues from (the last the old file reached), when it
// was written, and the previous file's size and record count.
type factoryCompactBase struct {
	WrittenAt time.Time `json:"writtenAt"`
	PrevSize  int64     `json:"previousSize"`
	PrevCount uint64    `json:"previousRecords"`
}

// factoryIndexEntry is one request's entry in a format 2 journal's index: the
// identity a retry is checked against and the version the request produced.
// The record that version was read from no longer exists once the journal has
// been compacted, so an index entry carries no offset.
type factoryIndexEntry struct {
	RequestID   string `json:"requestId"`
	ItemID      string `json:"itemId"`
	CommandHash string `json:"commandHash"`
	Version     uint64 `json:"version"`
}

// factoryRequestEntry is what the request index keeps for one journalled
// request: the identity a retry is checked against, and where the record that
// request wrote is.
//
// The journal already holds every record; the index holds no item, only where
// one is, so a store with thousands of requests costs a few hundred bytes each
// in memory instead of a copy of the item the request produced. A retried
// request reads its one record back (readRecordAt). The entry carries the
// version the request produced as well, so the record it reads is checked to be
// the one the index described.
type factoryRequestEntry struct {
	ItemID      string
	CommandHash string
	Version     uint64
	Offset      int64
	Length      int64
}

// FactoryStore is the factory's journal and the state it serves: the items the
// journal holds, and a small index of the requests that wrote it.
//
// The journal keeps every record — an item's each version, whole — because a
// record is what the store replays and what a retried request is answered from.
// Memory deliberately does not follow it: `items` holds each item's latest
// version, and `requests` holds one factoryRequestEntry per request id — where
// that request's record is, not the item it carries — so a retried request
// reads its own record back and a store of thousands of records costs the size
// of the items it serves.
//
// Compaction bounds the file itself. When a journal is over 64 MiB and over
// four times the bytes of its latest record per item, open rewrites it before
// serving as a format 2 journal: one base record naming the sequence it
// continues from, one snapshot per item at its current version, then an index
// of every request the store has seen. Ordinary records follow as before. The
// new file is written beside the old one, synced and replayed in memory to
// check it gives the same items and requests; then the old file is renamed to
// `journal.<UTC timestamp>.jsonl` and the new one renamed into place, and only
// one previous journal is kept. A crash at any point leaves one complete
// journal under the name the store opens. A request whose record compaction
// removed answers the item at its current version.

// factoryArchiveAfter is how long a finished item stays in the hot list: a
// closed or discarded item whose last write is older than this before the
// store's clock is archived, and List leaves it out. It is computed when read,
// so nothing is journalled and no file format changes (spec D2).
const factoryArchiveAfter = 24 * time.Hour

// factoryArchived reports whether an item is archived: finished, and last
// written more than factoryArchiveAfter before now.
func factoryArchived(i FactoryItem, now time.Time) bool {
	if i.State != "closed" && i.State != "discarded" {
		return false
	}
	return now.Sub(i.UpdatedAt) > factoryArchiveAfter
}

type FactoryStore struct {
	mu       sync.Mutex
	dir      string
	file     *os.File
	lock     *os.File
	lockPath string
	// blobs is the content-addressed store of the full CI logs that no longer
	// fit inline in a stored item. It sits beside the journal's directory.
	blobs factoryBlobs
	// pictures is the content-addressed store of the pictures a draft carries
	// and of the rendered screens a round leaves behind (pictures P1–P4). It
	// sits inside the journal's directory, so a test's temporary store keeps
	// its own pictures.
	pictures factoryPictureStore
	items    map[string]FactoryItem
	requests map[string]factoryRequestEntry
	// itemJSON is the stored item's canonical JSON, kept with items, so a
	// format 3 record's patch is diffed against the bytes the journal already
	// holds rather than re-marshalling the old item on every append.
	itemJSON map[string][]byte
	// patchChain counts the patch records an item has had since its last full
	// record, so an item's chain is bounded (design D3).
	patchChain map[string]int
	seq        uint64
	// hostKnown answers whether a host name is one the home knows (its local
	// host or a peer host a grant covers). A nil resolver accepts only the
	// local host and "any" (multi-host factory design H5, decision 4).
	hostKnown func(name string) bool
	// itemSeq is the last sequence that touched each item, so a cursor read
	// answers which items changed since without re-reading the journal
	// (factory-manager design D9). It is derived on replay and on every append,
	// and nothing new is journalled for it.
	itemSeq map[string]uint64
	// lastAt is the bridge time of the record at seq, which is the time a
	// cursor carries beside the sequence.
	lastAt      time.Time
	unavailable bool
	closed      bool
	// liveWake and livePending carry committed changes to the host's fleet
	// stream. Both are installed only when a sink attaches; liveDone closes
	// when the one drain goroutine exits.
	liveWake    chan struct{}
	livePending map[string]uint64
	liveResync  bool
	liveDone    chan struct{}
	// size is the journal's length after the last append that was written and
	// synced, or after replay: the only length the in-memory state describes.
	size int64
	// attempt is the record the last failed append tried to write, kept so a
	// partial tail can be recognised as that record's own bytes before it is cut.
	attempt []byte
	write   func([]byte) (int, error)
	sync    func() error
	// records is how many records the current file holds, so the base record a
	// compaction writes can report the count it replaced.
	records uint64
	// phase is where replay is in a compacted journal's preamble: base, then
	// snapshots, then the index, then ordinary records as before.
	phase factoryReplayPhase
	// live, while replay runs, is the length of each item's latest record, so
	// the bytes the journal must keep can be compared with its size. It is nil
	// once open has decided whether to compact.
	live map[string]int64
	// rename and remove are the swap's filesystem operations. They are fields
	// so a test can fail one and leave the state a crash would.
	rename func(string, string) error
	remove func(string) error
	// compactFloor overrides the 64 MiB size below which compaction is not
	// worth it, for a test that cannot write a journal that large.
	compactFloor int64
	// now is the store's clock, which the hot list's archive cutoff is
	// measured from. It defaults to time.Now, and a test sets it.
	now func() time.Time
	// submissionSizes counts each submission's members that were not
	// discarded, kept up to date on replay and on every append, so a read
	// counts them without copying an item (spec D3).
	submissionSizes map[string]int
	// listCalls and listAllCalls count the hot and full list reads, so a test
	// can prove an item read does not list the journal.
	listCalls, listAllCalls int
}

// clock is the store's time, defaulting to the wall clock for a store a test
// built without one.
func (s *FactoryStore) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// attachLiveSink installs the one live-change sink a store serves. Repeated
// registration is ignored, so a store never starts a second drain.
func (s *FactoryStore) attachLiveSink(sink func(any)) {
	if sink == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.liveWake != nil {
		return
	}
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	s.liveWake = wake
	s.livePending = make(map[string]uint64)
	s.liveResync = false
	s.liveDone = done
	go s.drainLive(sink, wake, done)
}

// enqueueLive records one committed change. The caller holds s.mu and has
// already installed the record and the request index entry.
func (s *FactoryStore) enqueueLive(id string, version uint64) {
	if s.liveWake == nil || s.closed || s.liveResync {
		return
	}
	if _, ok := s.livePending[id]; !ok && len(s.livePending) >= factoryLivePendingLimit {
		s.livePending = make(map[string]uint64)
		s.liveResync = true
	} else if previous, ok := s.livePending[id]; !ok || version > previous {
		s.livePending[id] = version
	}
	select {
	case s.liveWake <- struct{}{}:
	default:
	}
}

// drainLive publishes what the journal committed. It swaps the pending set
// under the store lock and calls the sink only after unlocking, so a slow
// reader can never stall a write. Closing the wake channel terminates it.
func (s *FactoryStore) drainLive(sink func(any), wake <-chan struct{}, done chan struct{}) {
	defer close(done)
	for range wake {
		s.mu.Lock()
		pending := s.livePending
		resync := s.liveResync
		s.livePending = make(map[string]uint64)
		s.liveResync = false
		s.mu.Unlock()
		if resync {
			sink(contract.FactoryItemDelta{Kind: contract.DeltaFactoryItem, Resync: true})
			continue
		}
		ids := make([]string, 0, len(pending))
		for id := range pending {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			sink(contract.FactoryItemDelta{Kind: contract.DeltaFactoryItem, ItemID: id, Version: pending[id]})
		}
	}
}

// factoryReplayPhase is how far replay has moved through a compacted journal's
// preamble. A format 2 record is only legal before the first ordinary one, and
// base, snapshots and index only in that order.
type factoryReplayPhase int

const (
	factoryPhaseStart factoryReplayPhase = iota
	factoryPhaseSnapshots
	factoryPhaseIndex
	factoryPhaseOrdinary
)

func factoryCopy[T any](v T) T      { return factoryDeepCopy(v) }
func factoryDigest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// factoryScopedRequestID namespaces a client-supplied request identity. The
// journal keys replay by request ID, so two clients naming one ID must be two
// operations; what the client sent survives only in provenance.
func factoryScopedRequestID(clientID, requestID string) string {
	h := sha256.Sum256([]byte(clientID + "\x00" + requestID))
	return "mcp:" + hex.EncodeToString(h[:])
}
func factoryPlanHash(plan, spec string) string {
	var b bytes.Buffer
	for _, s := range []string{plan, spec} {
		_ = binary.Write(&b, binary.BigEndian, uint64(len(s)))
		b.WriteString(s)
	}
	return factoryDigest(b.Bytes())
}

// factoryDigestPattern is the shape of one SHA-256 hex digest. A selected
// file's hashes are checked against it because ContentSHA256 names a blob: a
// value that is not a digest is a path, and a path must never reach the store.
var factoryDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// factorySnapshotFileLimit matches the capture limit: an approval that selects
// more files than a capture can hold is refused rather than half-applied.
const factorySnapshotFileLimit = 100

// factoryApprovalHash binds one approval to exactly what was approved: the
// plan and specification bytes and, when the approval carries one, the
// reviewed selection's own digest.
//
// An approval without a snapshot keeps the digest it has always had, so every
// journal written before snapshots existed still validates and replays byte
// for byte. A snapshot-bearing approval uses an explicitly versioned digest,
// which is what keeps the two forms from ever being mistaken for each other.
func factoryApprovalHash(plan, spec string, snap *EditSnapshot) string {
	if snap == nil {
		return FactoryPlanHash(plan, spec)
	}
	// The field order here is the digest's definition, not an accident: a
	// verifier hashes this exact JSON.
	canonical, _ := json.Marshal(struct {
		Version            int    `json:"version"`
		Plan               string `json:"plan"`
		Spec               string `json:"spec"`
		EditSnapshotSHA256 string `json:"editSnapshotSha256"`
	}{Version: 2, Plan: plan, Spec: spec, EditSnapshotSHA256: snap.SHA256})
	return factoryDigest(canonical)
}

// factoryAcceptanceCriteriaDigest is the digest over one resolved criteria
// list, in order: what an approval freezes beside the criteria themselves. An
// empty list has no digest, so an approval that froze none keeps the digest it
// always had.
func factoryAcceptanceCriteriaDigest(criteria []FactoryResolvedAcceptanceCriterion) string {
	if len(criteria) == 0 {
		return ""
	}
	raw, _ := json.Marshal(criteria)
	return "sha256:" + factoryDigest(raw)
}

// factoryApprovalHashWithCriteria is factoryApprovalHash for a revision that
// froze acceptance criteria: a distinct, explicitly versioned digest that binds
// the criteria digest beside the plan, spec and selection. A revision can
// therefore never lower or change approved criteria while keeping the same
// PlanHash, and an approval without criteria keeps its historical digest.
func factoryApprovalHashWithCriteria(plan, spec string, snap *EditSnapshot, criteriaDigest string) string {
	if criteriaDigest == "" {
		return factoryApprovalHash(plan, spec, snap)
	}
	snapshotSHA := ""
	if snap != nil {
		snapshotSHA = snap.SHA256
	}
	canonical, _ := json.Marshal(struct {
		Version                  int    `json:"version"`
		Plan                     string `json:"plan"`
		Spec                     string `json:"spec"`
		EditSnapshotSHA256       string `json:"editSnapshotSha256"`
		AcceptanceCriteriaDigest string `json:"acceptanceCriteriaDigest"`
	}{Version: 3, Plan: plan, Spec: spec, EditSnapshotSHA256: snapshotSHA, AcceptanceCriteriaDigest: criteriaDigest})
	return factoryDigest(canonical)
}

// factoryPicturesDigest is the digest over one approval's pictures, or "" when
// there are none. It covers the name, description, digest and size of each
// picture in order, so a changed picture is a changed approval (P1).
func factoryPicturesDigest(pictures []FactoryPicture) string {
	if len(pictures) == 0 {
		return ""
	}
	raw, _ := json.Marshal(pictures)
	return "sha256:" + factoryDigest(raw)
}

// factoryApprovalHashFor is factoryApprovalHashWithCriteria for a revision
// that carries pictures: a distinct, explicitly versioned digest that binds the
// pictures beside the plan, spec, selection and criteria digest. An approval
// without pictures keeps exactly the digest it had, so every journal written
// before pictures existed still validates and replays byte for byte.
func factoryApprovalHashFor(plan, spec string, snap *EditSnapshot, criteriaDigest string, pictures []FactoryPicture) string {
	picturesDigest := factoryPicturesDigest(pictures)
	if picturesDigest == "" {
		return factoryApprovalHashWithCriteria(plan, spec, snap, criteriaDigest)
	}
	snapshotSHA := ""
	if snap != nil {
		snapshotSHA = snap.SHA256
	}
	canonical, _ := json.Marshal(struct {
		Version                  int    `json:"version"`
		Plan                     string `json:"plan"`
		Spec                     string `json:"spec"`
		EditSnapshotSHA256       string `json:"editSnapshotSha256"`
		AcceptanceCriteriaDigest string `json:"acceptanceCriteriaDigest"`
		PicturesDigest           string `json:"picturesDigest"`
	}{Version: 4, Plan: plan, Spec: spec, EditSnapshotSHA256: snapshotSHA, AcceptanceCriteriaDigest: criteriaDigest, PicturesDigest: picturesDigest})
	return factoryDigest(canonical)
}

// factoryCloneSnapshot returns a snapshot that shares no backing array with s.
// A draft, an approval and a request body routinely hold the same snapshot in
// one process, and none of them may mutate another's selection.
func factoryCloneSnapshot(s *EditSnapshot) *EditSnapshot {
	if s == nil {
		return nil
	}
	out := &EditSnapshot{BaseCommit: s.BaseCommit, SHA256: s.SHA256}
	if s.Files != nil {
		out.Files = append([]SelectedFile(nil), s.Files...)
	}
	return out
}

// factoryValidateSnapshot refuses a selection a seed could not apply exactly.
// Every rule here is one the seed depends on: a base commit it can resolve, a
// blob name that is a digest, a path that stays inside the repository, and an
// operation whose hashes say what it must verify before writing.
//
// Each refusal is a factoryRefusal whose field is the selection's own JSON path
// — editSnapshot.files[2].path — so a create or replace refused here answers
// with a reason and the field the caller has to change, exactly as the rest of
// the create path does.
func factoryValidateSnapshot(s *EditSnapshot) error {
	if s == nil {
		return nil
	}
	if !plannerCommitPattern.MatchString(s.BaseCommit) {
		return factoryInputRefusal("editSnapshot.baseCommit", "edit snapshot base commit is not a commit id")
	}
	if !factoryDigestPattern.MatchString(s.SHA256) {
		return factoryInputRefusal("editSnapshot.sha256", "edit snapshot digest is not a SHA-256")
	}
	// The recorded digest must describe this selection. A client that supplies
	// its own EditSnapshot is not trusted to have hashed what it sent, and the
	// approval digest binds this string, not the file list behind it.
	if digest, err := plannerSnapshotDigest(*s); err != nil {
		// The encoder's own text is not a sentence this bridge wrote, so the
		// reason says only what failed and the cause goes to the log.
		slog.Default().Warn("webbridge: factory edit snapshot digest unavailable", "err", err)
		return factoryInputRefusal("editSnapshot.sha256", "edit snapshot digest unavailable")
	} else if digest != s.SHA256 {
		return factoryInputRefusal("editSnapshot.sha256", "edit snapshot does not match its recorded digest")
	}
	if len(s.Files) > factorySnapshotFileLimit {
		return factoryInputRefusal("editSnapshot.files",
			fmt.Sprintf("an edit snapshot holds at most %d files", factorySnapshotFileLimit))
	}
	seen := make(map[string]bool, len(s.Files))
	// field names one value of the selection the caller sent, so a refusal
	// points at the file it is about rather than at the selection as a whole.
	field := func(at int, name string) string {
		return fmt.Sprintf("editSnapshot.files[%d].%s", at, name)
	}
	for at, file := range s.Files {
		if problem := factorySnapshotPathProblem(file.Path); problem != "" {
			return factoryInputRefusal(field(at, "path"), fmt.Sprintf("selected path %q %s", file.Path, problem))
		}
		if seen[file.Path] {
			return factoryInputRefusal(field(at, "path"), fmt.Sprintf("selected path %q appears twice", file.Path))
		}
		seen[file.Path] = true
		switch file.Operation {
		case plannerFileCreate:
			if file.BaseSHA256 != "" {
				return factoryInputRefusal(field(at, "baseSha256"), fmt.Sprintf("create of %q carries a base hash", file.Path))
			}
			if !factoryDigestPattern.MatchString(file.ContentSHA256) {
				return factoryInputRefusal(field(at, "contentSha256"), fmt.Sprintf("create of %q has no content hash", file.Path))
			}
		case plannerFileModify:
			if !factoryDigestPattern.MatchString(file.BaseSHA256) {
				return factoryInputRefusal(field(at, "baseSha256"), fmt.Sprintf("modify of %q needs both hashes", file.Path))
			}
			if !factoryDigestPattern.MatchString(file.ContentSHA256) {
				return factoryInputRefusal(field(at, "contentSha256"), fmt.Sprintf("modify of %q needs both hashes", file.Path))
			}
		case plannerFileDelete:
			if !factoryDigestPattern.MatchString(file.BaseSHA256) {
				return factoryInputRefusal(field(at, "baseSha256"), fmt.Sprintf("delete of %q has no base hash", file.Path))
			}
			if file.ContentSHA256 != "" {
				return factoryInputRefusal(field(at, "contentSha256"), fmt.Sprintf("delete of %q carries a content hash", file.Path))
			}
		default:
			return factoryInputRefusal(field(at, "operation"),
				fmt.Sprintf("selected path %q has operation %q, not create, modify or delete", file.Path, file.Operation))
		}
	}
	// A selection that nests one path inside another cannot be applied in any
	// order: the seed would write the parent as a file and then fail to make a
	// directory of it, leaving a half-applied checkout.
	for at, file := range s.Files {
		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			if seen[parent] {
				return factoryInputRefusal(field(at, "path"),
					fmt.Sprintf("selected path %q is inside selected path %q", file.Path, parent))
			}
		}
	}
	return nil
}

// factorySnapshotPathProblem explains why a selected path is not one a seed
// may touch, or returns "" when it is. A path is repository-relative and names
// no element of the repository's own metadata: writing through ".git" would
// change the repository rather than the work.
func factorySnapshotPathProblem(p string) string {
	switch {
	case p == "":
		return "is empty"
	case strings.HasPrefix(p, "/"):
		return "is absolute"
	case strings.ContainsRune(p, '\\'):
		return "is not a slash path"
	case strings.HasPrefix(p, ":"):
		// git reads a leading ':' as pathspec magic even after "--", so this
		// path would stage a different file than the one selected.
		return "names git pathspec magic"
	}
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "":
			return "has an empty element"
		case ".", "..":
			return "is not a clean relative path"
		case ".git":
			return "names repository metadata"
		}
	}
	return ""
}
func factoryCanonical(b []byte) ([]byte, error) {
	return factoryCanonicalUpTo(b, factoryRequestLimit)
}

// factoryCanonicalUpTo is factoryCanonical with an explicit size limit: a
// draft's create or replace identity carries its picture uploads, so those two
// requests allow what the pictures add (pictures P1).
func factoryCanonicalUpTo(b []byte, limit int) ([]byte, error) {
	if len(b) > limit {
		return nil, fmt.Errorf("request exceeds its body limit")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if e := d.Decode(&v); e != nil {
		return nil, e
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		return nil, fmt.Errorf("trailing command data")
	}
	return json.Marshal(v)
}

// factoryStoreOptions carries the two seams a test needs: the swap's
// filesystem operations, which a test fails to leave the state a crash would,
// and a lower compaction floor than 64 MiB, which a test cannot afford to
// write.
type factoryStoreOptions struct {
	rename       func(string, string) error
	remove       func(string) error
	compactFloor int64
}

func OpenFactoryStore(dir string) (*FactoryStore, error) {
	return openFactoryStore(dir, factoryStoreOptions{})
}

func openFactoryStore(dir string, opts factoryStoreOptions) (*FactoryStore, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	p := filepath.Join(dir, "owner.lock")
	l, e := acquireFactoryLock(p)
	if e != nil {
		return nil, e
	}
	s := &FactoryStore{dir: dir, lock: l, lockPath: p, blobs: factoryBlobs{dir: filepath.Join(filepath.Dir(dir), "blobs")}, pictures: factoryPictureStore{dir: filepath.Join(dir, "pictures")}, items: map[string]FactoryItem{}, requests: map[string]factoryRequestEntry{}, itemSeq: map[string]uint64{}, rename: opts.rename, remove: opts.remove, compactFloor: opts.compactFloor, now: time.Now, submissionSizes: map[string]int{}}
	if s.rename == nil {
		s.rename = os.Rename
	}
	if s.remove == nil {
		s.remove = os.Remove
	}
	fail := func(e error) (*FactoryStore, error) { s.Close(); return nil, e }
	token := make([]byte, 32)
	if _, e = rand.Read(token); e != nil {
		return fail(e)
	}
	if _, e = io.WriteString(l, factoryLockContent(os.Getpid(), token)); e != nil {
		return fail(e)
	}
	if e = l.Sync(); e != nil {
		return fail(e)
	}
	journal := filepath.Join(dir, "journal.jsonl")
	// A previous swap may have been cut short. Settle what the journal's name
	// holds before opening it.
	if e = s.recoverSwap(journal); e != nil {
		return fail(e)
	}
	s.file, e = os.OpenFile(journal, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return fail(e)
	}
	live, e := s.replay()
	if e != nil {
		return fail(e)
	}
	if s.size, e = s.file.Seek(0, io.SeekEnd); e != nil {
		return fail(e)
	}
	// Compaction happens here, before the store serves: the lock is held, so no
	// other process has the file, and replay has just said how large the live
	// records are.
	if s.compactAllowed(live) {
		if e := s.compact(); e != nil {
			// A failed swap is not a failed journal. If the file the store
			// opened is still the one under the journal's name, it is complete
			// and is served as before; otherwise there is nothing to serve.
			if !s.journalIntact(journal) {
				return fail(e)
			}
			slog.Default().Warn("webbridge: factory journal compaction failed; keeping the journal", "dir", dir, "err", e)
		}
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
	s.write = s.file.Write
	s.sync = s.file.Sync
	return s, nil
}

// factoryCompactFloor is the size below which compaction is never worth it, and
// factoryCompactRatio is how many times the live records the journal must have
// grown past before it is rewritten.
const (
	factoryCompactFloor = 64 << 20
	factoryCompactRatio = 4
)

// factoryCompactNeeded reports whether a journal of size bytes, whose latest
// record per item is live bytes, has grown well past the records it must keep.
func factoryCompactNeeded(size, live int64) bool {
	return compactNeeded(size, live, 0)
}

func compactNeeded(size, live, floor int64) bool {
	if floor <= 0 {
		floor = factoryCompactFloor
	}
	return size > floor && size > factoryCompactRatio*live
}

// compactAllowed answers whether this open should rewrite the journal:
// the threshold by default, never or always when an operator or a test says so.
func (s *FactoryStore) compactAllowed(live int64) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MARSHAL_FACTORY_COMPACT"))) {
	case "never":
		return false
	case "always":
		return s.size > 0
	default:
		return compactNeeded(s.size, live, s.compactFloor)
	}
}

// patchAllowed answers whether this append may write a format 3 patch record:
// on by default, and off when an operator or a test says never, so an older
// build can still read the journal (design D7).
func (s *FactoryStore) patchAllowed() bool {
	return strings.ToLower(strings.TrimSpace(os.Getenv("MARSHAL_FACTORY_PATCH"))) != "never"
}

// journalIntact reports whether the file the store opened is the one under the
// journal's name: a failed swap that renamed it away leaves this false.
func (s *FactoryStore) journalIntact(journal string) bool {
	if s.file == nil {
		return false
	}
	open, e := s.file.Stat()
	if e != nil {
		return false
	}
	named, e := os.Stat(journal)
	return e == nil && os.SameFile(open, named)
}

// recoverSwap settles the journal's name after a swap that may have been cut
// short. A temporary file beside a complete journal is debris and goes. A
// journal that is missing is a swap interrupted after the old file was renamed
// away: the temporary file was written and synced first, so it is a complete
// journal and is promoted; if it is gone, the old journal is still under its
// kept name.
//
// A missing journal with neither file beside it is not necessarily a crash: a
// journal removed by hand takes this path too, and the store then serves the
// newest kept journal's state rather than starting empty. That is the intended
// recovery — the kept journal is the last complete state the store wrote — but
// it is a restore, not a fresh start.
func (s *FactoryStore) recoverSwap(journal string) error {
	tmp := filepath.Join(s.dir, "journal.compact.tmp")
	if _, e := os.Stat(journal); e == nil {
		if e := s.remove(tmp); e != nil && !os.IsNotExist(e) {
			return e
		}
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	if _, e := os.Stat(tmp); e == nil {
		return s.rename(tmp, journal)
	}
	kept, e := s.keptJournals()
	if e != nil {
		return e
	}
	if len(kept) > 0 {
		return s.rename(kept[len(kept)-1], journal)
	}
	return nil
}

// keptJournals lists the previous journals a compaction has kept, oldest first.
// The timestamp in each name sorts, so the last is the most recent.
func (s *FactoryStore) keptJournals() ([]string, error) {
	entries, e := os.ReadDir(s.dir)
	if e != nil {
		return nil, e
	}
	var kept []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == "journal.jsonl" ||
			!strings.HasPrefix(name, "journal.") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		kept = append(kept, filepath.Join(s.dir, name))
	}
	sort.Strings(kept)
	return kept, nil
}

// factoryEncodePayload is one journal line: the payload's checksum and bytes,
// newline included, refused if it would near the record limit. It takes any
// payload value, so a format 3 record is wrapped and checksummed exactly as a
// format 1 one is.
func factoryEncodePayload(p any) ([]byte, error) {
	payload, e := json.Marshal(p)
	if e != nil {
		return nil, e
	}
	line, e := json.Marshal(factoryRecord{Payload: payload, Checksum: factoryDigest(payload)})
	if e != nil {
		return nil, e
	}
	line = append(line, '\n')
	if len(line) > factoryRecordLimit {
		return nil, fmt.Errorf("journal record exceeds 16 MiB")
	}
	return line, nil
}

// factoryEncodeRecord is factoryEncodePayload for a format 1 or 2 payload.
func factoryEncodeRecord(p factoryPayload) ([]byte, error) { return factoryEncodePayload(p) }

// factoryIndexChunkBytes bounds one index record: the design lets the index be
// split across several records so none nears the journal's record limit.
const factoryIndexChunkBytes = 1 << 20

// compact rewrites the journal to its live records: a base, a snapshot per
// item, the request index, then no ordinary records until the next append. The
// old journal is kept once, for an operator; the swap is ordered so a crash
// leaves one complete journal under the name the store opens.
func (s *FactoryStore) compact() error {
	started := time.Now()
	dir := s.dir
	journal := filepath.Join(dir, "journal.jsonl")
	tmp := filepath.Join(dir, "journal.compact.tmp")
	before, beforeRecords := s.size, s.records

	f, e := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	records, e := s.writeCompacted(f)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		s.remove(tmp)
		return e
	}
	// The new journal is only swapped in once it is shown to describe the same
	// items and requests the store already holds.
	if e := s.verifyCompacted(tmp); e != nil {
		s.remove(tmp)
		return e
	}

	kept := filepath.Join(dir, "journal."+time.Now().UTC().Format("20060102T150405.000000000Z")+".jsonl")
	if e := s.rename(journal, kept); e != nil {
		s.remove(tmp)
		return e
	}
	if e := s.rename(tmp, journal); e != nil {
		// The old journal is complete under its kept name. Put it back so the
		// store keeps serving it, and drop the temporary file: it never reached
		// the journal's name, so it is debris.
		if r := s.rename(kept, journal); r != nil {
			return fmt.Errorf("renaming the compacted journal into place: %v; restoring the old journal: %v", e, r)
		}
		s.remove(tmp)
		return e
	}
	// The swap is done. The directory entry must be durable before the store
	// trusts it, and the new file is opened for appending.
	if d, e := os.Open(dir); e == nil {
		if e := d.Sync(); e != nil {
			slog.Default().Warn("webbridge: syncing the journal directory after compaction", "dir", dir, "err", e)
		}
		d.Close()
	} else {
		slog.Default().Warn("webbridge: opening the journal directory after compaction", "dir", dir, "err", e)
	}
	nf, e := os.OpenFile(journal, os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	old := s.file
	s.file = nf
	if s.size, e = nf.Seek(0, io.SeekEnd); e != nil {
		return e
	}
	s.records = records
	// Compaction kept each request's identity, not the offset of its record. A
	// retry now answers the item at its current version.
	for request, entry := range s.requests {
		entry.Offset, entry.Length = 0, 0
		s.requests[request] = entry
	}
	// The new preamble holds a full snapshot of every item, so each item's
	// patch chain starts again.
	s.patchChain = make(map[string]int)
	if e := old.Close(); e != nil {
		slog.Default().Warn("webbridge: closing the journal a compaction replaced", "dir", dir, "err", e)
	}
	// One previous journal is kept for an operator to inspect; an older one
	// goes.
	s.removeOlderJournals(kept)
	slog.Default().Info("webbridge: compacted the factory journal",
		"dir", dir,
		"before", before, "after", s.size,
		"recordsBefore", beforeRecords, "recordsAfter", s.records,
		"took", time.Since(started))
	// Blobs no item references any more are collected, once they are older
	// than factoryBlobGCMinAge: a blob written for an append in flight is
	// never removed (design D4). The referenced set is read under the lock;
	// the filesystem work is done after releasing it.
	s.mu.Lock()
	referenced := make(map[string]bool)
	referencedPictures := make(map[string]bool)
	itemIDs := make([]string, 0, len(s.items))
	for id, item := range s.items {
		itemIDs = append(itemIDs, id)
		for _, picture := range item.Draft.Pictures {
			referencedPictures[picture.SHA256] = true
		}
		for _, approval := range item.Approvals {
			for _, picture := range approval.Pictures {
				referencedPictures[picture.SHA256] = true
			}
		}
		for _, round := range item.Rounds {
			if round.CI == nil {
				continue
			}
			for _, check := range round.CI.Checks {
				if check.LogRef != "" {
					referenced[check.LogRef] = true
				}
			}
		}
	}
	s.mu.Unlock()
	// A round's record names the screens its shots kept, so those pictures are
	// referenced too; the records are read after the lock is released.
	for _, id := range itemIDs {
		if _, shots, e := factoryReadShots(&s.pictures, id); e == nil {
			for _, shot := range shots {
				if shot.Before != "" {
					referencedPictures[shot.Before] = true
				}
				if shot.After != "" {
					referencedPictures[shot.After] = true
				}
			}
		}
	}
	if removed, e := s.blobs.gc(referenced, time.Now()); e != nil {
		slog.Default().Warn("webbridge: collecting factory log blobs", "dir", s.blobs.dir, "err", e)
	} else if removed > 0 {
		slog.Default().Info("webbridge: collected factory log blobs", "dir", s.blobs.dir, "removed", removed)
	}
	// Pictures no draft, approval or round record names any more go with the
	// other stored evidence (pictures P4).
	if removed, e := s.pictures.gc(referencedPictures, time.Now()); e != nil {
		slog.Default().Warn("webbridge: collecting factory pictures", "dir", s.pictures.dir, "err", e)
	} else if removed > 0 {
		slog.Default().Info("webbridge: collected factory pictures", "dir", s.pictures.dir, "removed", removed)
	}
	// The picture review records of items the store no longer lists go with the
	// pictures they describe, and so do the second-look records beside them.
	factoryPictureReviewSweep(filepath.Join(dir, "picture-reviews"), itemIDs)
	factorySecondLookSweep(dir, itemIDs)
	return nil
}

// writeCompacted writes the new journal's preamble: one base, a snapshot per
// item in id order, then the request index in as many records as it takes.
func (s *FactoryStore) writeCompacted(f *os.File) (uint64, error) {
	var records uint64
	write := func(p factoryPayload) error {
		line, e := factoryEncodeRecord(p)
		if e != nil {
			return e
		}
		if _, e := f.Write(line); e != nil {
			return e
		}
		records++
		return nil
	}
	if e := write(factoryPayload{
		Format: factoryFormatCompacted, Sequence: s.seq, Kind: factoryKindBase,
		Base: &factoryCompactBase{WrittenAt: time.Now().UTC(), PrevSize: s.size, PrevCount: s.records},
	}); e != nil {
		return 0, e
	}
	ids := make([]string, 0, len(s.items))
	for id := range s.items {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if e := write(factoryPayload{
			Format: factoryFormatCompacted, Kind: factoryKindSnapshot,
			ItemID: id, Item: s.items[id],
		}); e != nil {
			return 0, e
		}
	}
	requests := make([]string, 0, len(s.requests))
	for request := range s.requests {
		requests = append(requests, request)
	}
	sort.Strings(requests)
	var chunk []factoryIndexEntry
	size := 0
	flush := func() error {
		if len(chunk) == 0 {
			return nil
		}
		if e := write(factoryPayload{Format: factoryFormatCompacted, Kind: factoryKindIndex, Index: chunk}); e != nil {
			return e
		}
		chunk, size = nil, 0
		return nil
	}
	for _, request := range requests {
		entry := s.requests[request]
		index := factoryIndexEntry{RequestID: request, ItemID: entry.ItemID, CommandHash: entry.CommandHash, Version: entry.Version}
		b, e := json.Marshal(index)
		if e != nil {
			return 0, e
		}
		if size+len(b) > factoryIndexChunkBytes && len(chunk) > 0 {
			if e := flush(); e != nil {
				return 0, e
			}
		}
		chunk = append(chunk, index)
		size += len(b)
	}
	if e := flush(); e != nil {
		return 0, e
	}
	return records, nil
}

// verifyCompacted replays the new journal in memory and checks it gives the
// same items, request identities and sequence the store holds. Offsets are not
// compared: compaction keeps a request's identity, not where its record was.
func (s *FactoryStore) verifyCompacted(path string) error {
	f, e := os.OpenFile(path, os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	t := &FactoryStore{
		dir: s.dir, file: f,
		items:    make(map[string]FactoryItem, len(s.items)),
		requests: make(map[string]factoryRequestEntry, len(s.requests)),
		// Replay derives the per-item sequence as it reads, so the scratch store
		// needs the map the real one keeps: the new journal must report the same
		// sequence for every item, not only the same items.
		itemSeq: make(map[string]uint64, len(s.items)),
	}
	if _, e := t.replay(); e != nil {
		return fmt.Errorf("replaying the compacted journal: %w", e)
	}
	if t.seq != s.seq {
		return fmt.Errorf("compacted journal continues from sequence %d, want %d", t.seq, s.seq)
	}
	if len(t.items) != len(s.items) {
		return fmt.Errorf("compacted journal holds %d items, want %d", len(t.items), len(s.items))
	}
	for id, want := range s.items {
		got, ok := t.items[id]
		if !ok {
			return fmt.Errorf("compacted journal lost item %s", id)
		}
		a, e := json.Marshal(got)
		if e != nil {
			return e
		}
		b, e := json.Marshal(want)
		if e != nil {
			return e
		}
		if !bytes.Equal(a, b) {
			return fmt.Errorf("compacted journal changed item %s", id)
		}
	}
	if len(t.requests) != len(s.requests) {
		return fmt.Errorf("compacted journal holds %d requests, want %d", len(t.requests), len(s.requests))
	}
	for request, want := range s.requests {
		got, ok := t.requests[request]
		if !ok {
			return fmt.Errorf("compacted journal lost request %s", request)
		}
		if got.ItemID != want.ItemID || got.CommandHash != want.CommandHash || got.Version != want.Version {
			return fmt.Errorf("compacted journal changed request %s", request)
		}
	}
	return nil
}

// removeOlderJournals keeps the one previous journal a compaction just made and
// removes any older one, so the directory does not grow a journal per swap.
func (s *FactoryStore) removeOlderJournals(keep string) {
	kept, e := s.keptJournals()
	if e != nil {
		slog.Default().Warn("webbridge: listing previous factory journals", "dir", s.dir, "err", e)
		return
	}
	for _, path := range kept {
		if path == keep {
			continue
		}
		if e := s.remove(path); e != nil && !os.IsNotExist(e) {
			slog.Default().Warn("webbridge: removing a previous factory journal", "path", path, "err", e)
		}
	}
}

// refused reports whether the store cannot take a write now. A store that
// failed an append is unavailable only until the journal is shown to be as the
// last good append left it; the caller holds s.mu.
func (s *FactoryStore) refused() bool {
	if s.closed {
		return true
	}
	if s.unavailable && s.recover() != nil {
		return true
	}
	return s.unavailable
}

// recover clears a failed append when the journal can be made to match the
// state in memory, and otherwise leaves the store unavailable.
//
// A failed append may have left nothing, a partial record, or a whole record
// whose sync failed; none of them was acknowledged, so none may stay. The file
// must be the one the store opened, no shorter than the last good append, and
// anything beyond that length must be a prefix of the record that failed. Only
// then is the tail cut back to the last good length and the cut made durable.
// Anything else — a replaced file, a shorter one, bytes the store did not
// write — is not something to repair, and the store stays unavailable.
func (s *FactoryStore) recover() error {
	if s.file == nil {
		return ErrFactoryUnavailable
	}
	open, e := s.file.Stat()
	if e != nil {
		return e
	}
	named, e := os.Stat(filepath.Join(s.dir, "journal.jsonl"))
	if e != nil {
		return e
	}
	if !os.SameFile(open, named) || open.Size() < s.size {
		return ErrFactoryCorrupt
	}
	if tail := open.Size() - s.size; tail > 0 {
		if tail > int64(len(s.attempt)) {
			return ErrFactoryCorrupt
		}
		got := make([]byte, tail)
		if _, e := s.file.ReadAt(got, s.size); e != nil {
			return e
		}
		if !bytes.Equal(got, s.attempt[:tail]) {
			return ErrFactoryCorrupt
		}
		if e := s.file.Truncate(s.size); e != nil {
			return e
		}
		if e := s.sync(); e != nil {
			return e
		}
	}
	if _, e := s.file.Seek(s.size, io.SeekStart); e != nil {
		return e
	}
	s.unavailable, s.attempt = false, nil
	return nil
}

// replay reads the journal and returns the bytes of the latest record per
// item: what a compacted journal would have to keep.
func (s *FactoryStore) replay() (int64, error) {
	// Read bounded records, so a corrupt or hostile journal cannot allocate without limit.
	var line []byte
	buf := make([]byte, 32<<10)
	var offset int64
	s.live = make(map[string]int64, len(s.items))
	s.itemJSON = make(map[string][]byte, len(s.items))
	s.patchChain = make(map[string]int, len(s.items))
	var live int64
	for {
		n, e := s.file.Read(buf)
		for _, c := range buf[:n] {
			line = append(line, c)
			if len(line) > factoryRecordLimit {
				return 0, ErrFactoryCorrupt
			}
			if c != '\n' {
				continue
			}
			if e := s.replayRecord(line[:len(line)-1], offset, int64(len(line))); e != nil {
				return 0, e
			}
			offset += int64(len(line))
			line = nil
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return 0, e
		}
	}
	// The file's tail, if any, is a record a crash cut short. No acknowledged
	// append left it, so it is cut, exactly as before.
	if len(line) > 0 {
		if e := s.file.Truncate(offset); e != nil {
			return 0, e
		}
		if e := s.file.Sync(); e != nil {
			return 0, e
		}
	}
	for _, n := range s.live {
		live += n
	}
	s.live = nil
	// The submission index is derived here, over the items replay has just
	// read, exactly as factorySubmissionSizes counts them: members that were
	// not discarded.
	sizes := make(map[string]int, len(s.submissionSizes))
	for _, i := range s.items {
		if i.Submission == nil || i.State == "discarded" {
			continue
		}
		sizes[i.Submission.ID]++
	}
	s.submissionSizes = sizes
	return live, nil
}

func (s *FactoryStore) replayRecord(line []byte, offset, length int64) error {
	var r factoryRecord
	if json.Unmarshal(line, &r) != nil || factoryDigest(r.Payload) != r.Checksum {
		return ErrFactoryCorrupt
	}
	// A record is what it says it is: the payload re-encodes to the bytes that
	// were written, whichever format it is. Format 3 carries a patch payload
	// with fields format 1 does not have, so only the format is read first.
	var head struct {
		Format uint64 `json:"format"`
	}
	if json.Unmarshal(r.Payload, &head) != nil {
		return ErrFactoryCorrupt
	}
	if head.Format == factoryFormatPatch {
		var p factoryPatchPayload
		if json.Unmarshal(r.Payload, &p) != nil {
			return ErrFactoryCorrupt
		}
		canonical, e := json.Marshal(p)
		if e != nil || !bytes.Equal(canonical, r.Payload) {
			return ErrFactoryCorrupt
		}
		return s.replayPatch(p, offset, length)
	}
	var p factoryPayload
	if json.Unmarshal(r.Payload, &p) != nil {
		return ErrFactoryCorrupt
	}
	// Format 1 is checked further below; a format 2 record is only legal in a
	// compacted journal's preamble.
	canonical, e := json.Marshal(p)
	if e != nil || !bytes.Equal(canonical, r.Payload) {
		return ErrFactoryCorrupt
	}
	switch p.Format {
	case factoryFormatOrdinary:
		return s.replayOrdinary(p, offset, length)
	case factoryFormatCompacted:
		return s.replayCompacted(p, length)
	default:
		return ErrFactoryCorrupt
	}
}

// replayOrdinary applies one format 1 record under the rules the journal has
// always had: one sequence above the last, one request id, an item version one
// above the item's last, and an item the store accepts. The first ordinary
// record after a compacted preamble ends that preamble for good.
func (s *FactoryStore) replayOrdinary(p factoryPayload, offset, length int64) error {
	if p.Kind != "" || p.Base != nil || p.Index != nil {
		return ErrFactoryCorrupt
	}
	s.phase = factoryPhaseOrdinary
	if p.Sequence != s.seq+1 || p.RequestID == "" || p.ItemID != p.Item.ID || p.ItemID == "" {
		return ErrFactoryCorrupt
	}
	if _, ok := s.requests[p.RequestID]; ok {
		return ErrFactoryCorrupt
	}
	old := s.items[p.ItemID]
	factoryBoundCheckLogs(&p.Item)
	// A journal written before ForgeID existed carries only the node id, which
	// is the forge's own identity for that pull request. It is filled here,
	// after the record's bytes have been proven canonical, so the item every
	// reader sees is keyed the same way whether it was written before or after.
	factoryNormalizeForgeIDs(&p.Item)
	if p.Item.Version != old.Version+1 || validateFactoryItem(p.Item) != nil {
		return ErrFactoryCorrupt
	}
	s.items[p.ItemID] = p.Item
	// An older record may hold a log tail longer than the excerpt: externalize
	// it in place so memory holds the small item, without rewriting the
	// journal; the next compaction writes the small item.
	item := s.items[p.ItemID]
	delete(s.items, p.ItemID)
	s.externalizeLogs(&item)
	s.items[p.ItemID] = item
	raw, e := json.Marshal(item)
	if e != nil {
		return ErrFactoryCorrupt
	}
	s.itemJSON[p.ItemID] = raw
	// The request's own record stays where it is; the index keeps only where.
	s.requests[p.RequestID] = factoryRequestEntry{ItemID: p.ItemID, CommandHash: p.CommandHash, Version: p.Item.Version, Offset: offset, Length: length}
	s.seq = p.Sequence
	s.itemSeq[p.ItemID] = p.Sequence
	s.lastAt = p.Item.UpdatedAt
	s.records++
	// A format 1 record is whole: the item's patch chain starts again.
	s.patchChain[p.ItemID] = 0
	if s.live != nil {
		s.live[p.ItemID] = length
	}
	return nil
}

// replayCompacted applies one format 2 record: a base, then a snapshot per
// item in any order, then index records, then ordinary records. Anything out
// of that order is corruption, and so is a format 2 record after the first
// ordinary one.
func (s *FactoryStore) replayCompacted(p factoryPayload, length int64) error {
	if s.phase == factoryPhaseOrdinary {
		return ErrFactoryCorrupt
	}
	switch p.Kind {
	case factoryKindBase:
		if s.phase != factoryPhaseStart || p.Base == nil || p.Index != nil ||
			p.RequestID != "" || p.ItemID != "" || p.CommandHash != "" {
			return ErrFactoryCorrupt
		}
		// The base names the sequence the old file reached; the ordinary
		// records that follow continue one above it.
		s.seq = p.Sequence
		s.lastAt = p.Base.WrittenAt
		s.phase = factoryPhaseSnapshots
	case factoryKindSnapshot:
		if s.phase != factoryPhaseSnapshots || p.Base != nil || p.Index != nil ||
			p.RequestID != "" || p.CommandHash != "" || p.Sequence != 0 ||
			p.ItemID == "" || p.Item.ID != p.ItemID {
			return ErrFactoryCorrupt
		}
		if _, ok := s.items[p.ItemID]; ok {
			return ErrFactoryCorrupt
		}
		factoryBoundCheckLogs(&p.Item)
		if p.Item.Version == 0 || validateFactoryItem(p.Item) != nil {
			return ErrFactoryCorrupt
		}
		s.items[p.ItemID] = p.Item
		// An older record may hold a log tail longer than the excerpt:
		// externalize it in place so memory holds the small item, without
		// rewriting the journal.
		item := s.items[p.ItemID]
		delete(s.items, p.ItemID)
		s.externalizeLogs(&item)
		s.items[p.ItemID] = item
		raw, e := json.Marshal(item)
		if e != nil {
			return ErrFactoryCorrupt
		}
		s.itemJSON[p.ItemID] = raw
		// A snapshot is whole: the item's patch chain starts again.
		s.patchChain[p.ItemID] = 0
		// A snapshot carries no sequence of its own: compaction wrote it at the
		// sequence the old file had reached, so that is the last sequence known
		// to have touched the item. A cursor from before it reports the item
		// again, which over-reports rather than loses a change.
		s.itemSeq[p.ItemID] = s.seq
		if s.live != nil {
			s.live[p.ItemID] = length
		}
	case factoryKindIndex:
		if (s.phase != factoryPhaseSnapshots && s.phase != factoryPhaseIndex) ||
			p.Base != nil || len(p.Index) == 0 || p.RequestID != "" || p.ItemID != "" ||
			p.CommandHash != "" || p.Sequence != 0 {
			return ErrFactoryCorrupt
		}
		for _, entry := range p.Index {
			if entry.RequestID == "" || entry.ItemID == "" || entry.CommandHash == "" || entry.Version == 0 {
				return ErrFactoryCorrupt
			}
			if _, ok := s.requests[entry.RequestID]; ok {
				return ErrFactoryCorrupt
			}
			if _, ok := s.items[entry.ItemID]; !ok {
				return ErrFactoryCorrupt
			}
			// Commpaction kept the request's identity, not its record: the
			// entry names an item and a version, and no offset.
			s.requests[entry.RequestID] = factoryRequestEntry{ItemID: entry.ItemID, CommandHash: entry.CommandHash, Version: entry.Version}
		}
		s.phase = factoryPhaseIndex
	default:
		return ErrFactoryCorrupt
	}
	s.records++
	return nil
}

// replayPatch applies one format 3 record: a patch from the item's previous
// JSON to its new one. The record ends any compacted preamble, as an ordinary
// record does, and is checked as an ordinary record is once the patch has been
// applied: the sequence, the request, the version and the item the store accepts.
// A patch on an item the store does not hold is corruption (design D4).
func (s *FactoryStore) replayPatch(p factoryPatchPayload, offset, length int64) error {
	s.phase = factoryPhaseOrdinary
	if p.Sequence != s.seq+1 || p.RequestID == "" || p.ItemID == "" {
		return ErrFactoryCorrupt
	}
	if _, ok := s.requests[p.RequestID]; ok {
		return ErrFactoryCorrupt
	}
	old, ok := s.items[p.ItemID]
	if !ok || p.Version != old.Version+1 {
		return ErrFactoryCorrupt
	}
	oldJSON, ok := s.itemJSON[p.ItemID]
	if !ok {
		return ErrFactoryCorrupt
	}
	newJSON, e := factoryJSONApply(oldJSON, p.Patch)
	if e != nil {
		return ErrFactoryCorrupt
	}
	var item FactoryItem
	if json.Unmarshal(newJSON, &item) != nil {
		return ErrFactoryCorrupt
	}
	factoryBoundCheckLogs(&item)
	factoryNormalizeForgeIDs(&item)
	if item.Version != p.Version || item.ID != p.ItemID || validateFactoryItem(item) != nil {
		return ErrFactoryCorrupt
	}
	// The stored JSON is the item after normalization, which is the bytes the
	// next patch is diffed against.
	raw, e := json.Marshal(item)
	if e != nil {
		return ErrFactoryCorrupt
	}
	s.items[p.ItemID] = item
	s.itemJSON[p.ItemID] = raw
	// The request's record is a patch: the index keeps the item's identity and
	// version and no offset, so a retry answers the item at its current
	// version (design D5).
	s.requests[p.RequestID] = factoryRequestEntry{ItemID: p.ItemID, CommandHash: p.CommandHash, Version: p.Version}
	s.seq = p.Sequence
	s.itemSeq[p.ItemID] = p.Sequence
	s.lastAt = item.UpdatedAt
	s.records++
	// A patch record adds its bytes to the live count, so compaction compares
	// like with like (design D6).
	if s.live != nil {
		s.live[p.ItemID] += length
	}
	s.patchChain[p.ItemID]++
	return nil
}

// readRecordAt reads the one journal record that starts at offset and is
// length bytes long, trailing newline included, with a positioned read.
//
// A positioned read leaves the file's own offset — the append position —
// alone, so answering a retry cannot disturb a write. The bytes are checked
// exactly as replay checks a record it read in sequence: an unreadable or
// altered record is the store's corruption error, not a miss, because the
// index says the record is there.
func (s *FactoryStore) readRecordAt(offset, length int64) (factoryPayload, error) {
	if s.file == nil || offset < 0 || length < 2 || length > factoryRecordLimit {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	line := make([]byte, length)
	if _, e := s.file.ReadAt(line, offset); e != nil {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	if line[length-1] != '\n' {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	var r factoryRecord
	var p factoryPayload
	if json.Unmarshal(line[:length-1], &r) != nil || factoryDigest(r.Payload) != r.Checksum || json.Unmarshal(r.Payload, &p) != nil {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	canonical, e := json.Marshal(p)
	if e != nil || !bytes.Equal(canonical, r.Payload) || p.Format != 1 || p.RequestID == "" || p.ItemID != p.Item.ID || p.ItemID == "" {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	// Filled after the bytes are proven canonical, exactly as replay does, so a
	// record answered by offset carries the same identities it would have if
	// the journal had been replayed in sequence.
	factoryNormalizeForgeIDs(&p.Item)
	return p, nil
}

// itemForEntry answers the item an index entry names. An entry that names a
// record — one an ordinary append wrote — is read back and checked against the
// entry. An entry compaction kept has no record any more: the request's answer
// is the item at its current version, a later version than the one the entry
// names, which is what the version itself says.
func (s *FactoryStore) itemForEntry(entry factoryRequestEntry) (FactoryItem, error) {
	if entry.Length == 0 {
		i, ok := s.items[entry.ItemID]
		if !ok {
			return FactoryItem{}, ErrFactoryCorrupt
		}
		return factoryCopy(i), nil
	}
	p, e := s.readRecordAt(entry.Offset, entry.Length)
	if e != nil {
		return FactoryItem{}, e
	}
	if p.ItemID != entry.ItemID || p.CommandHash != entry.CommandHash || p.Item.Version != entry.Version {
		return FactoryItem{}, ErrFactoryCorrupt
	}
	return factoryCopy(p.Item), nil
}
func (s *FactoryStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.liveWake != nil {
		close(s.liveWake)
	}
	var e error
	if s.file != nil {
		e = s.file.Close()
	}
	if s.lock != nil {
		if x := releaseFactoryLock(s.lock, s.lockPath); e == nil {
			e = x
		}
	}
	return e
}
func (s *FactoryStore) Get(id string) (FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.items[id]
	if !ok {
		return FactoryItem{}, ErrFactoryNotFound
	}
	return factoryCopy(i), nil
}

// GetWithSizes answers one item together with a copy of the submission-size
// index, read under one lock.
//
// A reader that must count the item's submission needs both, and reading them
// in two calls would let the count describe a journal the item had already
// left. One lock, one copy of the index, so the two always agree, and no item
// is copied, so an item read never lists the journal.
func (s *FactoryStore) GetWithSizes(id string) (FactoryItem, map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.items[id]
	if !ok {
		return FactoryItem{}, nil, ErrFactoryNotFound
	}
	sizes := make(map[string]int, len(s.submissionSizes))
	for submission, n := range s.submissionSizes {
		sizes[submission] = n
	}
	return factoryCopy(found), sizes, nil
}

// SubmissionSizes returns a copy of the index of each submission's members
// that were not discarded: the same count factorySubmissionSizes answers over
// the whole journal, with no item copied to count it.
func (s *FactoryStore) SubmissionSizes() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int, len(s.submissionSizes))
	for id, n := range s.submissionSizes {
		out[id] = n
	}
	return out
}

// List returns the live items: every item the journal holds except an
// archived one, sorted by ID. A closed or discarded item is archived once
// its last write is more than factoryArchiveAfter old, so it is left out of
// the hot list and answered by ListAll() or Get(id) (spec D2).
func (s *FactoryStore) List() []FactoryItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listCalls++
	now := s.clock()
	out := make([]FactoryItem, 0, len(s.items))
	for _, i := range s.items {
		if factoryArchived(i, now) {
			continue
		}
		out = append(out, factoryCopy(i))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

// ListAll returns every item the journal holds, archived ones included,
// sorted by ID: the list List() answered before the hot set existed.
func (s *FactoryStore) ListAll() []FactoryItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listAllCalls++
	out := make([]FactoryItem, 0, len(s.items))
	for _, i := range s.items {
		out = append(out, factoryCopy(i))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

// ChangedSince answers the items whose last write is above seq, in the order the
// journal recorded them, together with the sequence and bridge time a caller's
// next cursor is made of (factory-manager design D9).
//
// The order is the journal's append order, not a sort over the items: "what
// changed, oldest first" is the order a person reads a catch-up in, and it is
// the only order the sequence itself can justify.
func (s *FactoryStore) ChangedSince(seq uint64) ([]FactoryItem, uint64, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]FactoryItem, 0, len(s.items))
	for id, i := range s.items {
		if at := s.itemSeq[id]; at > seq {
			out = append(out, factoryCopy(i))
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if as, bs := s.itemSeq[out[a].ID], s.itemSeq[out[b].ID]; as != bs {
			return as < bs
		}
		return out[a].ID < out[b].ID
	})
	return out, s.seq, s.lastAt
}

// factoryCursor is what a changes cursor carries: the sequence the reader has
// seen up to, and the bridge time of the record at it. It is encoded rather than
// served as fields so a client cannot read a meaning into it, and one written
// before a restart still resumes (factory-manager design D9).
type factoryCursor struct {
	Seq uint64    `json:"seq"`
	At  time.Time `json:"at"`
}

// factoryCursorEncode is the opaque cursor a changes answer carries.
func factoryCursorEncode(seq uint64, at time.Time) string {
	if seq == 0 {
		return ""
	}
	raw, e := json.Marshal(factoryCursor{Seq: seq, At: at.UTC()})
	if e != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// factoryCursorDecode reads a cursor back. A cursor the store did not write —
// malformed, or from another bridge — is an input error, not a miss: a caller
// that sent one meant to resume from it.
func factoryCursorDecode(cursor string) (uint64, time.Time, error) {
	if strings.TrimSpace(cursor) == "" {
		return 0, time.Time{}, nil
	}
	raw, e := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if e != nil {
		return 0, time.Time{}, fmt.Errorf("%w: the cursor is not one this bridge wrote", errFactoryInput)
	}
	var c factoryCursor
	if e := json.Unmarshal(raw, &c); e != nil {
		return 0, time.Time{}, fmt.Errorf("%w: the cursor is not one this bridge wrote", errFactoryInput)
	}
	if c.Seq == 0 {
		return 0, time.Time{}, fmt.Errorf("%w: the cursor names no sequence", errFactoryInput)
	}
	return c.Seq, c.At, nil
}

// factoryHostSettingsFile holds a host's factory settings beside the journal.
// They are the host's, not a work item's history, so they are not journalled:
// the file is the record, replaced whole and read with an ETag.
const factoryHostSettingsFile = "host-settings.json"

// factoryDefaultHostSettings is what a host that never wrote its settings runs:
// one lane, which is what the factory did before lanes existed. The grace and
// the floor are absent, so the host runs their defaults (see
// factoryCheckoutGrace and factoryDiskFloor).
var factoryDefaultHostSettings = FactoryHostSettings{Lanes: 1}

// factoryValidateHostSettings refuses settings the factory cannot run. It is
// applied on the way in, so a host cannot store a value the scheduler would
// have to reinterpret, and on the way out of a hand-edited file, so corruption
// is named where it is read.
func factoryValidateHostSettings(v FactoryHostSettings) error {
	if v.Lanes < 0 {
		return fmt.Errorf("host settings lanes %d", v.Lanes)
	}
	if v.Lanes < 1 && len(v.HostLanes) == 0 {
		return fmt.Errorf("host settings lanes %d", v.Lanes)
	}
	for host, lanes := range v.HostLanes {
		if strings.TrimSpace(host) == "" {
			return fmt.Errorf("host settings hostLanes names no host")
		}
		if lanes < 1 {
			return fmt.Errorf("host settings hostLanes[%s] lanes %d", host, lanes)
		}
	}
	if v.MemoryFloor < 0 {
		return fmt.Errorf("host settings memory floor %d", v.MemoryFloor)
	}
	if v.CheckoutGrace != nil && *v.CheckoutGrace < 0 {
		return fmt.Errorf("host settings checkout grace %d", *v.CheckoutGrace)
	}
	// Absent is the default of 30 minutes, and -1 is "never" (multi-host
	// factory design H7, decision 3). A lesser negative is no answer at all.
	if v.HostLossGrace != nil && *v.HostLossGrace < 0 && *v.HostLossGrace != factoryHostLossNever {
		return fmt.Errorf("host settings host loss grace %d", *v.HostLossGrace)
	}
	if _, err := factoryParseDiskFloor(v.DiskFloor); err != nil {
		return fmt.Errorf("host settings disk floor %q: %w", v.DiskFloor, err)
	}
	// Absent (0) is the default bundle limit. A negative limit is not a size
	// any transfer could be held to.
	if v.BundleLimit < 0 {
		return fmt.Errorf("host settings bundle limit %d", v.BundleLimit)
	}
	// Absent (0) is the default threshold. A stored value below 50 would hold
	// turns on a provider with room to spare, and one above 100 is not a
	// percentage: both are values the scheduler would have to reinterpret
	// (subscription usage design U6, plan 4 decision 3).
	if v.ProviderLimitPercent != 0 &&
		(v.ProviderLimitPercent < factoryProviderLimitMinPercent || v.ProviderLimitPercent > factoryProviderLimitMaxPercent) {
		return fmt.Errorf("host settings provider limit percent %d, want %d to %d", v.ProviderLimitPercent, factoryProviderLimitMinPercent, factoryProviderLimitMaxPercent)
	}
	// Absent (0) is the default of 50 percent. A stored value below 0 or above
	// 100 is not a percentage the scheduler could compare a window to.
	if v.ProviderSpillPercent < 0 || v.ProviderSpillPercent > 100 {
		return fmt.Errorf("host settings provider spill percent %d, want 0 to 100", v.ProviderSpillPercent)
	}
	if err := factoryValidateModelGroups(v); err != nil {
		return err
	}
	if err := factoryValidateProviderPools(v.ProviderPools); err != nil {
		return err
	}
	if err := factoryValidateProviderBudgets(v.ProviderBudgets); err != nil {
		return err
	}
	if err := factoryValidateProviderPoolCoverage(v.ProviderPools, v.ProviderBudgets); err != nil {
		return err
	}
	if bc := v.BacklogCheck; bc != nil {
		if bc.Model != strings.TrimSpace(bc.Model) {
			return fmt.Errorf("host settings backlog check model %q has surrounding whitespace", bc.Model)
		}
		provided, _, ok := parseBridgeModelRef(bc.Model)
		if !ok {
			return fmt.Errorf("host settings backlog check model %q is not <provider>/<model>", bc.Model)
		}
		if !factoryThinkingValid(bc.Thinking) {
			return fmt.Errorf("host settings backlog check thinking %q has whitespace", bc.Thinking)
		}
		budget, ok := v.ProviderBudgets[provided]
		if !ok || budget.Kind != contract.FactoryProviderUnlimited {
			return fmt.Errorf("host settings backlog check model %q is not on an unlimited provider", bc.Model)
		}
		if bc.Daily != 0 && (bc.Daily < 1 || bc.Daily > 2000) {
			return fmt.Errorf("host settings backlog check daily %d, want 1 to 2000", bc.Daily)
		}
	}
	if qd := v.QuickDecisions; qd != nil {
		if qd.Model != strings.TrimSpace(qd.Model) {
			return fmt.Errorf("host settings quick decisions model %q has surrounding whitespace", qd.Model)
		}
		if _, _, ok := parseBridgeModelRef(qd.Model); !ok {
			return fmt.Errorf("host settings quick decisions model %q is not <provider>/<model>", qd.Model)
		}
		if qd.Fallback != "" {
			if qd.Fallback != strings.TrimSpace(qd.Fallback) {
				return fmt.Errorf("host settings quick decisions fallback %q has surrounding whitespace", qd.Fallback)
			}
			if _, _, ok := parseBridgeModelRef(qd.Fallback); !ok {
				return fmt.Errorf("host settings quick decisions fallback %q is not <provider>/<model>", qd.Fallback)
			}
			if qd.Fallback == qd.Model {
				return fmt.Errorf("host settings quick decisions fallback %q is the same as the model", qd.Fallback)
			}
		}
	}
	// Absent (0) keeps every slot available for backfill. A negative reserve
	// is not a count of slots any host could keep free.
	if v.ReserveSlotsForPriority < 0 {
		return fmt.Errorf("host settings reserve slots for priority %d", v.ReserveSlotsForPriority)
	}
	if err := factoryValidateWorkerEnv(v.WorkerEnv); err != nil {
		return err
	}
	return nil
}

// factoryHostSettingsPath is the settings file's path in this store's
// directory.
func (s *FactoryStore) factoryHostSettingsPath() string {
	return filepath.Join(s.dir, factoryHostSettingsFile)
}

// HostSettings reads the host's factory settings and the ETag naming exactly
// the bytes it read. A missing file is the default, and its ETag is the digest
// of the default's own bytes, so a client that has never written a setting
// holds a tag it can condition a first write on.
func (s *FactoryStore) HostSettings() (FactoryHostSettings, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostSettings()
}

// hostSettings is HostSettings under the store's lock.
func (s *FactoryStore) hostSettings() (FactoryHostSettings, string, error) {
	raw, e := os.ReadFile(s.factoryHostSettingsPath())
	if os.IsNotExist(e) {
		// The default is marshalled once, so the tag a reader gets before the
		// first write is the tag the default's own bytes hash to.
		b, me := json.Marshal(factoryDefaultHostSettings)
		if me != nil {
			return FactoryHostSettings{}, "", me
		}
		return factoryCloneHostSettings(factoryDefaultHostSettings), factoryDigest(b), nil
	}
	if e != nil {
		return FactoryHostSettings{}, "", e
	}
	var v FactoryHostSettings
	if e := json.Unmarshal(raw, &v); e != nil {
		return FactoryHostSettings{}, "", fmt.Errorf("%w: host settings: %v", ErrFactoryCorrupt, e)
	}
	if e := factoryValidateHostSettings(v); e != nil {
		// The store never writes one of these, so a file that holds one was
		// edited by hand into a value the factory cannot run.
		return FactoryHostSettings{}, "", fmt.Errorf("%w: %v", ErrFactoryCorrupt, e)
	}
	return v, factoryDigest(raw), nil
}

// PutHostSettings stores the host's factory settings, refusing a stale ifMatch
// and a lane count below one. An empty ifMatch is the unconditional write the
// bridge's other settings writes allow, and it is the only way to write a host
// that has never had a setting.
//
// The new file is written beside the old one and renamed onto it, so a reader
// sees one complete value or the other and never a half-written file. The
// returned tag names the bytes just written, never a later read.
func (s *FactoryStore) PutHostSettings(v FactoryHostSettings, ifMatch string) (FactoryHostSettings, string, error) {
	_, next, etag, err := s.putHostSettings(v, ifMatch)
	return next, etag, err
}

// putHostSettings is PutHostSettings returning the settings the write replaced,
// read under the same lock that wrote them. A handler compares that value with
// the written one, so the fields a record names are the write's own and not a
// prior read another writer could race (who-did-what D8).
func (s *FactoryStore) putHostSettings(v FactoryHostSettings, ifMatch string) (FactoryHostSettings, FactoryHostSettings, string, error) {
	v = factoryCloneHostSettings(v)
	if v.Lanes < 1 && len(v.HostLanes) == 0 {
		return FactoryHostSettings{}, FactoryHostSettings{}, "", fmt.Errorf("%w: host settings need at least one lane", errFactoryInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryHostSettings{}, FactoryHostSettings{}, "", ErrFactoryUnavailable
	}
	prev, current, e := s.hostSettings()
	if e != nil {
		return FactoryHostSettings{}, FactoryHostSettings{}, "", e
	}
	// A pool that names model groups has its routes and orders written from
	// them before validation, against the settings this write replaces.
	v = factoryApplyModelGroups(v, prev)
	if e := factoryValidateHostSettings(v); e != nil {
		return FactoryHostSettings{}, FactoryHostSettings{}, "", fmt.Errorf("%w: %v", errFactoryInput, e)
	}
	// A settings edit never starts or ends a pause. The pause is a person's
	// decision, and this route must not be able to resume a halted factory by
	// omission — it is also where a client's stale-ETag retry lands.
	v.Paused, v.PausedAt, v.PausedBy, v.PausedReason = prev.Paused, prev.PausedAt, prev.PausedBy, prev.PausedReason
	if ifMatch != "" && ifMatch != current {
		return FactoryHostSettings{}, FactoryHostSettings{}, current, ErrFactoryConflict
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return FactoryHostSettings{}, FactoryHostSettings{}, "", e
	}
	if e := factoryWriteFileAtomic(s.factoryHostSettingsPath(), raw); e != nil {
		return FactoryHostSettings{}, FactoryHostSettings{}, "", e
	}
	return prev, v, factoryDigest(raw), nil
}

// SetFactoryPause writes the host's pause as one unconditional durable write.
//
// It is a decision, not an edit of a record a client read first, so it takes no
// If-Match: last writer wins, which is the right semantics for two people
// reaching for the same switch. The file is replaced atomically by
// factoryWriteFileAtomic, so a reader sees the old pause or the new one.
func (s *FactoryStore) SetFactoryPause(paused bool, by, reason string) (FactoryHostSettings, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryHostSettings{}, "", ErrFactoryUnavailable
	}
	cur, _, err := s.hostSettings()
	if err != nil {
		return FactoryHostSettings{}, "", err
	}
	cur.Paused = paused
	cur.PausedAt, cur.PausedBy, cur.PausedReason = "", "", ""
	if paused {
		cur.PausedAt = time.Now().UTC().Format(time.RFC3339)
		cur.PausedBy = strings.TrimSpace(by)
		if cur.PausedBy == "" {
			cur.PausedBy = "operator"
		}
		cur.PausedReason = strings.TrimSpace(reason)
	}
	raw, err := json.Marshal(cur)
	if err != nil {
		return FactoryHostSettings{}, "", err
	}
	if err := factoryWriteFileAtomic(s.factoryHostSettingsPath(), raw); err != nil {
		return FactoryHostSettings{}, "", err
	}
	return cur, factoryDigest(raw), nil
}

// factoryWriteFileAtomic replaces path with raw by writing a temporary file in
// the same directory, syncing it, and renaming it into place, so a reader or a
// crash sees the old content or the new and never a partial file.
func factoryWriteFileAtomic(path string, raw []byte) error {
	dir, name := filepath.Split(path)
	tmp, e := os.CreateTemp(dir, name+".tmp*")
	if e != nil {
		return e
	}
	tmpName := tmp.Name()
	fail := func(e error) error { tmp.Close(); os.Remove(tmpName); return e }
	if _, e := tmp.Write(raw); e != nil {
		return fail(e)
	}
	if e := tmp.Sync(); e != nil {
		return fail(e)
	}
	if e := tmp.Close(); e != nil {
		os.Remove(tmpName)
		return e
	}
	if e := os.Rename(tmpName, path); e != nil {
		os.Remove(tmpName)
		return e
	}
	// Persist the directory entry before acknowledging the write, as the
	// journal's own append does.
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	err := d.Sync()
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	return err
}

func factoryNormalize(r *FactoryCreate) error {
	// The required fields are refused one at a time, in the order a reader
	// expects them, so the answer names the field that is missing instead of
	// listing every field that is not.
	for _, required := range []struct{ value, field, reason string }{
		{r.RequestID, "requestId", "requestId required"},
		{r.Title, "title", "title required"},
		{r.Plan, "plan", "plan required"},
		{r.Config.RepoID, "config.repoId", "repository required"},
	} {
		if strings.TrimSpace(required.value) == "" {
			return factoryInputRefusal(required.field, required.reason)
		}
	}
	if len(r.Plan)+len(r.Spec) > factoryImportLimit {
		return factoryInputRefusal("plan", "plan and spec together exceed 1 MiB")
	}
	// The snapshot is copied before it is checked, so the caller's value and
	// the normalized one never share a selection even when nothing changes.
	r.EditSnapshot = factoryCloneSnapshot(r.EditSnapshot)
	if err := factoryValidateSnapshot(r.EditSnapshot); err != nil {
		return err
	}
	brief, err := factoryNormalizeBrief(r.Brief)
	if err != nil {
		return err
	}
	// Normalising sets every source to assumed. A decision the daemon marked
	// as a person's answer — only a thread's answers do — is set back, so an
	// agent's own words are always assumptions.
	if brief != nil && len(r.BriefAnswered) > 0 {
		answered := make(map[string]bool, len(r.BriefAnswered))
		for _, id := range r.BriefAnswered {
			answered[strings.TrimSpace(id)] = true
		}
		for n := range brief.Decisions {
			if answered[brief.Decisions[n].ID] {
				brief.Decisions[n].Source = FactoryBriefAnswered
			}
		}
	}
	r.Brief = brief
	c := &r.Config
	if c.Native && c.Workspace != "" {
		return factoryInputRefusal("config.workspace", "native and workspace are mutually exclusive")
	}
	if c.HostID == "" {
		c.HostID = factoryHostAny
	}
	if strings.TrimSpace(c.HostID) == "" {
		return factoryInputRefusal("config.hostId", "config.hostId must be any, local or a host name")
	}
	// The limits are refused one at a time, so the answer names the limit the
	// request set below zero rather than a fixed first one of the three.
	for _, limit := range []struct {
		value int
		field string
	}{
		{c.MaxRounds, "config.maxRounds"},
		{c.MaxMerges, "config.maxMerges"},
		{c.CIPollSeconds, "config.ciPollSeconds"},
		{c.CIWaitSeconds, "config.ciWaitSeconds"},
	} {
		if limit.value < 0 {
			return factoryInputRefusal(limit.field, "limits must be positive")
		}
	}
	if c.MaxRounds == 0 {
		c.MaxRounds = 5
	}
	if c.MaxMerges == 0 {
		c.MaxMerges = 6
	}
	if c.CIPollSeconds == 0 {
		c.CIPollSeconds = 15
	}
	if c.CIWaitSeconds == 0 {
		c.CIWaitSeconds = 1800
	}
	for _, k := range c.ExpectedChecks {
		if k.Name == "" || (k.Kind != "check_run" && k.Kind != "commit_status") || (k.Kind == "check_run" && k.AppID <= 0) || (k.Kind == "commit_status" && k.AppID != 0) {
			return factoryInputRefusal("config.expectedChecks", "invalid check identity")
		}
	}
	if err := factoryValidatePrePushCheck(c.PrePushCheck); err != nil {
		return err
	}
	touches, err := factoryNormalizeTouches(c.Touches)
	if err != nil {
		return factoryInputRefusal("config.touches", err.Error())
	}
	c.Touches = touches
	if c.PrePublishProfile != "" {
		if c.PrePushCheck != nil {
			return factoryInputRefusal("config.prePublishProfile", "select either prePushCheck or prePublishProfile, not both")
		}
		if err := factoryValidatePrePublishProfileName(c.PrePublishProfile); err != nil {
			return factoryInputRefusal("config.prePublishProfile", err.Error())
		}
	}
	if err := factoryNormalizeOCRConfig(c.OCR); err != nil {
		return factoryInputRefusal("config.ocr", err.Error())
	}
	// The issue the draft was planned from, when it names one, is trimmed and
	// held to the draft's own repository.
	issue, issueErr := factoryNormalizeIssue(r.Issue, c.RepoID)
	if issueErr != nil {
		return issueErr
	}
	r.Issue = issue
	// The edges are normalized here, where a draft is made, so a sorted and
	// de-duplicated list is what the journal stores. Whether an edge may exist
	// at all is a question about the journal's other items, which only the
	// store can answer under its own lock: factoryCheckEdges does that.
	r.Needs = factoryEdges(r.Needs)
	r.NotAlongside = factoryEdges(r.NotAlongside)
	// The priority is stored sparsely, so an item authored at normal keeps the
	// bytes of one written before priorities existed: "" is normal, and an
	// unknown tier is refused by name rather than coerced to a neighbour.
	priority, _, e := factoryNormalizePriority(r.Priority)
	if e != nil {
		return factoryInputRefusal("priority", e.Error())
	}
	r.Priority = priority
	// The criteria are normalized and bounded here, where a draft is made. An
	// absent list stays nil, so a prose-only plan keeps the bytes it always
	// had; a list that is present must name 1 to 8 well-formed criteria.
	if e := factoryNormalizeAcceptanceCriteria(r.AcceptanceCriteria); e != nil {
		return e
	}
	// A draft's pictures are validated here, before anything is written: up to
	// six PNG or JPEG uploads within the size limit (pictures P1), and the
	// stored descriptions a journal replay carries.
	if e := factoryNormalizePictureUploads(r.PictureUploads); e != nil {
		return e
	}
	if len(r.Pictures) > 0 {
		if e := factoryNormalizeStoredPictures(r.Pictures); e != nil {
			return e
		}
	}
	return nil
}

// factoryAcceptanceIDPattern is the shape of a criterion's stable ID: one
// bounded token a client can refer to and a refusal can name.
var factoryAcceptanceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// factoryAcceptanceAssertionLimit bounds one criterion's assertion text: a
// short observable statement, not a document.
const factoryAcceptanceAssertionLimit = 240

// factoryNormalizeAcceptanceCriteria validates a draft's criteria list and
// returns it normalized. A nil or empty list is left nil (a prose-only plan);
// a present list must hold 1..8 criteria with unique stable IDs, bounded
// assertions, profile names that can be catalog tokens, stable case IDs and a
// known mode. Profile, case and capability resolution against the host catalog
// is preflight's to answer; this is the transport-independent shape every
// create, replace and journal replay is held to.
func factoryNormalizeAcceptanceCriteria(criteria []FactoryAcceptanceCriterion) error {
	if criteria == nil {
		return nil
	}
	if len(criteria) == 0 {
		return factoryInputRefusal("acceptanceCriteria", "acceptanceCriteria needs between 1 and 8 criteria when present")
	}
	if len(criteria) > FactoryAcceptanceMaxCriteria {
		return factoryInputRefusal("acceptanceCriteria", fmt.Sprintf("acceptanceCriteria holds %d criteria, and at most %d are allowed", len(criteria), FactoryAcceptanceMaxCriteria))
	}
	seen := make(map[string]bool, len(criteria))
	for n := range criteria {
		c := &criteria[n]
		prefix := fmt.Sprintf("acceptanceCriteria[%d]", n)
		if !factoryAcceptanceIDPattern.MatchString(c.ID) {
			return factoryInputRefusal(prefix+".id", "criterion id must be 1-64 characters of letters, digits, dot, underscore or dash, starting with a letter or digit")
		}
		if seen[c.ID] {
			return factoryInputRefusal(prefix+".id", fmt.Sprintf("criterion id %q is used more than once", c.ID))
		}
		seen[c.ID] = true
		assertion := strings.TrimSpace(c.Assertion)
		if assertion == "" || len([]rune(assertion)) > factoryAcceptanceAssertionLimit {
			return factoryInputRefusal(prefix+".assertion", fmt.Sprintf("an assertion is required and must be at most %d characters", factoryAcceptanceAssertionLimit))
		}
		if hasControlChars(assertion) {
			return factoryInputRefusal(prefix+".assertion", "assertion holds a control character")
		}
		c.Assertion = assertion
		if err := factoryValidatePrePublishProfileName(c.Profile); err != nil {
			return factoryInputRefusal(prefix+".profile", err.Error())
		}
		if !validAcceptanceCaseID(c.CaseID) {
			return factoryInputRefusal(prefix+".caseId", "caseId must be 1-128 characters of letters, digits, dot, underscore, dash or colon")
		}
		if c.Mode != FactoryAcceptanceModeObserve && c.Mode != FactoryAcceptanceModeRequired {
			return factoryInputRefusal(prefix+".mode", "mode must be observe or required")
		}
	}
	return nil
}

// validAcceptanceCaseID reports whether id is a stable case identifier a
// profile may define and a criterion may name. It mirrors the agent's
// verification.ValidCaseID rule without importing it (web/ is stdlib-only).
func validAcceptanceCaseID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-', r == ':':
		default:
			return false
		}
	}
	return true
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// factoryCloneAcceptanceCriteria copies a draft's criteria so no two records
// share a backing array.
func factoryCloneAcceptanceCriteria(criteria []FactoryAcceptanceCriterion) []FactoryAcceptanceCriterion {
	if criteria == nil {
		return nil
	}
	out := make([]FactoryAcceptanceCriterion, len(criteria))
	copy(out, criteria)
	return out
}

// factoryCloneResolvedCriteria copies an approval's resolved criteria.
func factoryCloneResolvedCriteria(criteria []FactoryResolvedAcceptanceCriterion) []FactoryResolvedAcceptanceCriterion {
	if criteria == nil {
		return nil
	}
	out := make([]FactoryResolvedAcceptanceCriterion, len(criteria))
	copy(out, criteria)
	return out
}

// factoryResolvedCriteriaInput converts frozen criteria back to the input shape
// a revision or approval names, dropping the resolved digest.
func factoryResolvedCriteriaInput(criteria []FactoryResolvedAcceptanceCriterion) []FactoryAcceptanceCriterion {
	if criteria == nil {
		return nil
	}
	out := make([]FactoryAcceptanceCriterion, len(criteria))
	for n, c := range criteria {
		out[n] = FactoryAcceptanceCriterion{ID: c.ID, Assertion: c.Assertion, Profile: c.Profile, CaseID: c.CaseID, Mode: c.Mode}
	}
	return out
}

// factoryValidateResolvedAcceptanceCriteria validates an approval's frozen
// criteria and their digest. An approval without criteria carries neither; an
// approval with criteria must carry well-formed resolved entries whose digest
// is the one that binds them, so a silent criteria edit is corrupt rather than
// approved.
func factoryValidateResolvedAcceptanceCriteria(a FactoryApproval) error {
	if len(a.AcceptanceCriteria) == 0 {
		if a.AcceptanceCriteriaDigest != "" {
			return fmt.Errorf("invalid approval acceptance criteria")
		}
		return nil
	}
	if a.AcceptanceCriteriaDigest == "" || a.AcceptanceCriteriaDigest != factoryAcceptanceCriteriaDigest(a.AcceptanceCriteria) {
		return fmt.Errorf("invalid approval acceptance criteria digest")
	}
	input := factoryResolvedCriteriaInput(a.AcceptanceCriteria)
	if err := factoryNormalizeAcceptanceCriteria(input); err != nil {
		return fmt.Errorf("invalid approval acceptance criteria")
	}
	for _, c := range a.AcceptanceCriteria {
		if strings.TrimSpace(c.ProfileDigest) == "" {
			return fmt.Errorf("invalid approval acceptance criteria profile digest")
		}
	}
	return nil
}

// factoryBoundCheckLogs brings every stored check log to valid UTF-8 within
// checkLogLimit. CheckLog already returns such a tail, so this changes nothing
// for a log written now. It exists for the two places a log can be otherwise:
// an item that carries one a caller built by hand, and a record an earlier
// build journalled after the store's JSON copy had grown a byte-cut log past
// the limit (each invalid byte became a three-byte U+FFFD). Bounding the tail
// repairs that item where it stands; the validator still refuses a log that
// is over the limit once this has run.
func factoryBoundCheckLogs(i *FactoryItem) {
	for n := range i.Rounds {
		ci := i.Rounds[n].CI
		if ci == nil {
			continue
		}
		for k := range ci.Checks {
			if len(ci.Checks[k].LogTail) > 0 {
				ci.Checks[k].LogTail = tailString(ci.Checks[k].LogTail, checkLogLimit)
			}
		}
	}
}

// externalizeLogs moves every check log longer than factoryLogExcerpt out of
// the item and into the blob store: LogTail becomes factoryCheckLogExcerpt's
// choice of at most factoryLogExcerpt bytes, naming what failed, and LogRef
// names the blob holding the whole log. A blob write that fails leaves the
// check unchanged, which the old limit still accepts, and is logged once, so
// the factory keeps working and a worker only gets less context (design D3).
func (s *FactoryStore) externalizeLogs(i *FactoryItem) {
	if s.blobs.dir == "" {
		return
	}
	failed := false
	for n := range i.Rounds {
		ci := i.Rounds[n].CI
		if ci == nil {
			continue
		}
		for k := range ci.Checks {
			c := &ci.Checks[k]
			if len(c.LogTail) <= factoryLogExcerpt || c.LogRef != "" {
				continue
			}
			ref, err := s.blobs.put(c.LogTail)
			if err != nil {
				if !failed {
					slog.Default().Warn("webbridge: storing a factory check log", "dir", s.blobs.dir, "err", err)
					failed = true
				}
				continue
			}
			c.LogRef = ref
			c.LogTail = factoryCheckLogExcerpt(c.LogTail, factoryLogExcerpt)
		}
	}
}

// CheckLog answers the check's full log tail: the blob's text when LogRef
// names one that exists, and otherwise the inline excerpt. It takes no store
// lock, because blobs are immutable files.
func (s *FactoryStore) CheckLog(c FactoryCheck) string {
	if c.LogRef != "" {
		if text, ok := s.blobs.get(c.LogRef); ok {
			return text
		}
	}
	return c.LogTail
}

// HydrateCheckLogs answers the caller's copy of the item with full check logs
// for the newest round that has check results, and their LogRef cleared, so a
// prompt is built from the whole log. That is the round before the one a repair
// has just opened, or the newest round when it has results of its own. Older
// rounds stay as stored. It takes no store lock, because blobs are immutable.
func (s *FactoryStore) HydrateCheckLogs(i FactoryItem) FactoryItem {
	for n := len(i.Rounds) - 1; n >= 0; n-- {
		if i.Rounds[n].CI == nil {
			continue
		}
		// Copy the rounds slice, the round's CI and its checks before writing,
		// so a caller's item is never changed through a shared pointer.
		rounds := append([]FactoryRound(nil), i.Rounds...)
		ci := *rounds[n].CI
		ci.Checks = append([]FactoryCheck(nil), ci.Checks...)
		for k := range ci.Checks {
			c := &ci.Checks[k]
			c.LogTail = s.CheckLog(*c)
			c.LogRef = ""
		}
		rounds[n].CI = &ci
		i.Rounds = rounds
		return i
	}
	return i
}

func validateFactoryItem(i FactoryItem) error {
	switch i.State {
	case "draft", "queued", "preparing", "implementing", "checking", "reviewing", "repairing", "needs_input", "stopping", "stopped", "recovering", "ready", "closed", "discarded":
	default:
		return fmt.Errorf("invalid state")
	}
	r := i.Draft
	if e := factoryNormalize(&r); e != nil {
		return e
	}
	// The item's own priority is validated but never rewritten here: a journal
	// that holds a tier outside the vocabulary is corrupt, so it is refused
	// rather than silently read as normal when the queue schedules it.
	if _, _, e := factoryNormalizePriority(i.Priority); e != nil {
		return fmt.Errorf("invalid priority")
	}
	if e := validateFactoryHold(i.Hold); e != nil {
		return e
	}
	unsettled := 0
	for _, e := range i.Effects {
		switch e.Status {
		case "prepared", "dispatched", "uncertain":
			unsettled++
		case "completed", "yielded":
			// A yielded step is settled without being completed or failed: the
			// operator paused it for a daemon update and it resumes in the same
			// round (fast restart 5, R5 decision 4).
		default:
			return fmt.Errorf("invalid effect status")
		}
		// A stored direct CI repair payload is bounded wherever stored effects
		// are validated: its identifiers are the only log-derived data a repair
		// prompt is given (direct CI repair D2).
		if e.DirectCIRepair != nil {
			if err := validateFactoryDirectCIRepair(*e.DirectCIRepair); err != nil {
				return err
			}
		}
	}
	if unsettled > 1 {
		return fmt.Errorf("multiple unsettled effects")
	}
	for n, a := range i.Approvals {
		if a.Revision != uint64(n+1) || strings.TrimSpace(a.Plan) == "" {
			return fmt.Errorf("invalid approval revision/plan")
		}
		ar := FactoryCreate{RequestID: "approval", Title: i.Title, Plan: a.Plan, Spec: a.Spec, Config: a.Config, EditSnapshot: a.EditSnapshot}
		if e := factoryNormalize(&ar); e != nil {
			return e
		}
		if !factoryChecksSettled(a.Config) {
			return fmt.Errorf("expected checks or explicit no-required-CI acknowledgement required")
		}
		if e := factoryValidateResolvedAcceptanceCriteria(a); e != nil {
			return e
		}
		if e := factoryNormalizeStoredPictures(a.Pictures); e != nil {
			return e
		}
		if len(a.Plan)+len(a.Spec) > factoryImportLimit || a.PlanHash != factoryApprovalHashFor(a.Plan, a.Spec, a.EditSnapshot, a.AcceptanceCriteriaDigest, a.Pictures) {
			return fmt.Errorf("invalid approval")
		}
		// A frozen subagent cap is validated, never clamped, so a stored value
		// outside the enforceable range is corruption rather than a setting.
		// Zero stays legal: an approval journalled before subagent settings
		// existed carries the zero value and keeps replaying unchanged.
		for _, role := range []FactorySubagentSettings{a.ImplementerSubagents, a.ReviewerSubagents} {
			if role.Concurrency != 0 && !factorySubagentConcurrencySupported(role.Concurrency) {
				return fmt.Errorf("invalid approval subagent concurrency")
			}
		}
		// An approval that selects a verification profile must carry the
		// descriptor that was frozen for it, and the descriptor must name the
		// profile the configuration selected with a digest. An approval that
		// selects none carries none, so a journal written before profiles
		// existed keeps replaying unchanged.
		if a.Config.PrePublishProfile != "" {
			if a.PrePublish == nil || a.PrePublish.Name != a.Config.PrePublishProfile || a.PrePublish.Digest == "" {
				return fmt.Errorf("invalid approval verification profile")
			}
		} else if a.PrePublish != nil {
			return fmt.Errorf("invalid approval verification profile")
		}
	}
	for _, r := range i.Rounds {
		if r.CI != nil {
			for _, c := range r.CI.Checks {
				if len(c.LogTail) > checkLogLimit {
					return fmt.Errorf("check log exceeds limit")
				}
			}
		}
		if err := factoryOCRRunValidate(r.OCRRun); err != nil {
			return fmt.Errorf("invalid ocr run: %w", err)
		}
	}
	unresolved := 0
	seenProposals := make(map[string]bool, len(i.Proposals))
	for _, p := range i.Proposals {
		if e := validateFactoryRevisionProposal(p); e != nil {
			return e
		}
		if seenProposals[p.ID] {
			return fmt.Errorf("duplicate proposal id")
		}
		seenProposals[p.ID] = true
		// A proposal's base names the approval it was written against, and both
		// sides are immutable, so the binding is checkable here as well as by the
		// controller. A record naming an approval that does not exist, or a hash
		// that is not that approval's, is corrupt rather than merely stale.
		if p.BaseRevision > uint64(len(i.Approvals)) {
			return fmt.Errorf("proposal names an approval that does not exist")
		}
		if i.Approvals[p.BaseRevision-1].PlanHash != p.BaseHash {
			return fmt.Errorf("proposal base hash does not match its approval")
		}
		if factoryRevisionUnresolved(p.Status) {
			unresolved++
		}
	}
	if unresolved > 1 {
		return fmt.Errorf("multiple unresolved proposals")
	}
	return validateFactoryCompletion(i)
}

// factoryCompletionStates are the values FactoryCompletion.Status accepts.
// The empty status is not here because it is not stored: it is the same "open"
// a missing record is, and an item that carries one is read as open rather
// than rewritten.
var factoryCompletionStates = map[string]bool{"open": true, "complete": true}

var factoryCompletionStopStates = map[string]bool{"requested": true, "stopped": true, "failed": true, "unknown": true}

var factoryAssessmentStates = map[string]bool{"pending": true, "available": true, "failed": true, "unavailable": true}

var factoryLinkOrigins = map[string]bool{"factory": true, "user": true}

var factoryMergeBatchStates = map[string]bool{"active": true, "stopped": true, "complete": true}

var factoryMergeStepStates = map[string]bool{"unattempted": true, "prepared": true, "dispatched": true, "confirmed": true, "failed": true, "uncertain": true}

// validateFactoryCompletion checks the business completion record the journal
// stores. It is absent on every item journalled before completion existed, so
// a nil record validates, and so does a record whose status is empty: both are
// open, and neither is rewritten to say so.
//
// What is checked is the evidence a surface switches on — the statuses, the
// stop state, the merge batch and its steps, and the origin of every PR link —
// plus the record identities, which are the keys a later reopen or merge batch
// names. A value no surface can render is corrupt rather than merely
// unfamiliar.
func validateFactoryCompletion(i FactoryItem) error {
	c := i.Completion
	if c == nil {
		return nil
	}
	if c.Status != "" && !factoryCompletionStates[c.Status] {
		return fmt.Errorf("invalid completion status")
	}
	if c.StopState != "" && !factoryCompletionStopStates[c.StopState] {
		return fmt.Errorf("invalid completion stop state")
	}
	if e := validateFactoryAssessment(c.Assessment); e != nil {
		return e
	}
	if e := validateFactoryPRLinks(c.Links); e != nil {
		return e
	}
	seen := make(map[string]bool, len(c.Records))
	for _, r := range c.Records {
		if strings.TrimSpace(r.ID) == "" || r.At.IsZero() || strings.TrimSpace(r.Actor) == "" {
			return fmt.Errorf("invalid completion record identity")
		}
		if seen[r.ID] {
			return fmt.Errorf("duplicate completion record id")
		}
		seen[r.ID] = true
		if e := validateFactoryRunChoice(r.RunChoice); e != nil {
			return e
		}
		if e := validateFactoryAssessment(r.Assessment); e != nil {
			return e
		}
		if e := validateFactoryPRLinks(r.Links); e != nil {
			return e
		}
	}
	b := c.Batch
	if b == nil {
		return nil
	}
	if strings.TrimSpace(b.ID) == "" || strings.TrimSpace(b.RequestID) == "" || !factoryMergeBatchStates[b.State] {
		return fmt.Errorf("invalid merge batch")
	}
	if e := validateFactoryRunChoice(b.RunChoice); e != nil {
		return e
	}
	// A batch is the reviewed, ordered set the user authorized: one entry per
	// pull request, not two attempts at the same one.
	seenSteps := make(map[string]bool, len(b.Steps))
	for _, s := range b.Steps {
		if !factoryMergeStepStates[s.State] {
			return fmt.Errorf("invalid merge step state")
		}
		// A step names the reviewed pull request a merge is sent for, so a
		// step without that identity — or with a strategy no forge applies —
		// is corrupt rather than merely unfamiliar: no surface could render it
		// and no batch could drive it. The identity is the forge's own id, and
		// a step journalled before ForgeID existed carries it as the node id.
		if id := factoryMergeStepID(s); strings.TrimSpace(s.RepoID) == "" || s.Number <= 0 || id == "" || strings.TrimSpace(s.HeadSHA) == "" || strings.TrimSpace(s.BaseRef) == "" {
			return fmt.Errorf("invalid merge step identity")
		}
		key := s.RepoID + "\x00" + factoryMergeStepID(s)
		if seenSteps[key] {
			return fmt.Errorf("duplicate merge step")
		}
		seenSteps[key] = true
		if !factoryMergeStrategies[s.Strategy] {
			return fmt.Errorf("invalid merge step strategy")
		}
	}
	return nil
}

// validateFactoryRunChoice checks the decision a completion or a merge batch
// records about the run that follows it.
func validateFactoryRunChoice(choice string) error {
	if choice != "" && choice != "continue" && choice != "request_stop" {
		return fmt.Errorf("invalid completion run choice")
	}
	return nil
}

// validateFactoryAssessment checks one piece of completion evidence. Its status
// is what a surface renders in place of the summary, so it is required.
func validateFactoryAssessment(a *FactoryAssessment) error {
	if a == nil {
		return nil
	}
	if !factoryAssessmentStates[a.Status] {
		return fmt.Errorf("invalid completion assessment status")
	}
	return nil
}

// validateFactoryPRLinks checks the pull requests a completion or an
// assessment is about. The origin is optional, because a link observed before
// it recorded who opened the PR still names a real PR, and the empty origin
// says exactly that.
//
// The identity is not optional. A link without a repository or node ID is one
// no command can observe again — link_pr would append a second, correct entry
// beside it and leave the broken one stale for ever — so it is corrupt rather
// than merely unfamiliar, and so is a second entry for the same identity.
func validateFactoryPRLinks(links []FactoryPRLink) error {
	seen := make(map[string]bool, len(links))
	for _, l := range links {
		if l.Origin != "" && !factoryLinkOrigins[l.Origin] {
			return fmt.Errorf("invalid pr link origin")
		}
		if strings.TrimSpace(l.RepoID) == "" || factoryForgeID(l.PR) == "" || l.PR.Number <= 0 || l.ObservedAt.IsZero() {
			return fmt.Errorf("invalid pr link identity")
		}
		key := l.RepoID + "\x00" + factoryForgeID(l.PR)
		if seen[key] {
			return fmt.Errorf("duplicate pr link identity")
		}
		seen[key] = true
	}
	return nil
}

// validateFactoryRevisionProposal checks one proposal as the journal stores it.
// A proposal's candidate, base and authorship are immutable content; its state
// moves, and a state that names an attempt must name one.
func validateFactoryRevisionProposal(p FactoryRevisionProposal) error {
	if strings.TrimSpace(p.ID) == "" || p.Version == 0 || p.BaseRevision == 0 || strings.TrimSpace(p.BaseHash) == "" {
		return fmt.Errorf("invalid proposal identity")
	}
	if strings.TrimSpace(p.Plan) == "" || len(p.Plan)+len(p.Spec) > factoryImportLimit || p.CandidateHash != factoryPlanHash(p.Plan, p.Spec) {
		return fmt.Errorf("invalid proposal content")
	}
	if !factoryRevisionProposalStates[p.Status] || !factoryRevisionAssessmentStates[p.AssessmentState] {
		return fmt.Errorf("invalid proposal state")
	}
	if p.CreatedAt.IsZero() || p.UpdatedAt.IsZero() || p.UpdatedAt.Before(p.CreatedAt) {
		return fmt.Errorf("invalid proposal timestamp")
	}
	if (p.AssessmentState == "pending" || p.AssessmentState == "assessing") && strings.TrimSpace(p.AssessmentAttemptID) == "" {
		return fmt.Errorf("invalid proposal assessment attempt")
	}
	if a := p.Assessment; a != nil {
		if !factoryRevisionClassifications[a.Classification] || !factoryRevisionRoutings[a.Recommendation] || !factoryRevisionStrategies[a.Strategy] || strings.TrimSpace(a.AssessorID) == "" || a.CandidateHash != p.CandidateHash || a.BaseRevision != p.BaseRevision {
			return fmt.Errorf("invalid proposal assessment")
		}
	}
	if d := p.Delivery; d != nil {
		if !factoryRevisionStrategies[d.Strategy] || !factoryRevisionDeliveryStates[d.State] || d.CandidateHash != p.CandidateHash {
			return fmt.Errorf("invalid proposal delivery")
		}
	}
	if p.Routing != "" && !factoryRevisionRoutings[p.Routing] {
		return fmt.Errorf("invalid proposal routing")
	}
	if p.PauseState != "" && !factoryRevisionPauseStates[p.PauseState] {
		return fmt.Errorf("invalid proposal pause state")
	}
	if len(p.AcceptanceCriteria) > 0 {
		if p.AcceptanceCriteriaDigest == "" || p.AcceptanceCriteriaDigest != factoryAcceptanceCriteriaDigest(p.AcceptanceCriteria) {
			return fmt.Errorf("invalid proposal acceptance criteria digest")
		}
		input := factoryResolvedCriteriaInput(p.AcceptanceCriteria)
		if err := factoryNormalizeAcceptanceCriteria(input); err != nil {
			return fmt.Errorf("invalid proposal acceptance criteria")
		}
		for _, c := range p.AcceptanceCriteria {
			if strings.TrimSpace(c.ProfileDigest) == "" {
				return fmt.Errorf("invalid proposal acceptance criteria profile digest")
			}
		}
	} else if p.AcceptanceCriteriaDigest != "" {
		return fmt.Errorf("invalid proposal acceptance criteria digest")
	}
	return nil
}

// factoryRevisionCarryOver checks one stored proposal against the update that
// carried it forward. Everything but its state, assessment, authority and
// delivery is journal history, and its version moves at most one step per
// mutation, so a caller writing from a stale read conflicts.
func factoryRevisionCarryOver(a, b FactoryRevisionProposal) error {
	if a.ID != b.ID || a.BaseRevision != b.BaseRevision || a.BaseHash != b.BaseHash || a.Plan != b.Plan || a.Spec != b.Spec || a.CandidateHash != b.CandidateHash || a.CreatedBy != b.CreatedBy || a.AutoAssess != b.AutoAssess || !a.CreatedAt.Equal(b.CreatedAt) ||
		a.AcceptanceCriteriaDigest != b.AcceptanceCriteriaDigest || !bytes.Equal(mustMarshalCriteria(a.AcceptanceCriteria), mustMarshalCriteria(b.AcceptanceCriteria)) {
		return fmt.Errorf("immutable proposal content")
	}
	if b.Version < a.Version || b.Version > a.Version+1 {
		return fmt.Errorf("invalid proposal version")
	}
	// A state that moved has to say so in the version. Without this, two item
	// versions could carry the same proposal version with different states, and
	// the ProposalVersion guard would admit a command written from the older
	// read: the promise in FactoryRevisionProposal's comment would rest on
	// caller discipline instead of on the layer that makes it.
	if !bytes.Equal(factoryRevisionState(a), factoryRevisionState(b)) && b.Version != a.Version+1 {
		return fmt.Errorf("proposal state moved without a version step")
	}
	return nil
}

// mustMarshalCriteria renders a criteria list for equality checks inside the
// store; it is only ever compared, never stored.
func mustMarshalCriteria(c []FactoryResolvedAcceptanceCriterion) []byte {
	raw, _ := json.Marshal(c)
	return raw
}

// factoryRevisionState projects the fields a mutation may move, so the store
// can tell a proposal carried forward unchanged from one that advanced.
// Everything absent here is immutable history, checked by factoryRevisionCarryOver.
func factoryRevisionState(p FactoryRevisionProposal) []byte {
	b, _ := json.Marshal(struct {
		Status              string                     `json:"status"`
		AssessmentState     string                     `json:"assessmentState"`
		AssessmentAttemptID string                     `json:"assessmentAttemptId"`
		Assessment          *FactoryRevisionAssessment `json:"assessment"`
		AuthorizedBy        string                     `json:"authorizedBy"`
		Authority           string                     `json:"authority"`
		Routing             string                     `json:"routing"`
		PauseState          string                     `json:"pauseState"`
		PauseRequestID      string                     `json:"pauseRequestId"`
		Delivery            *FactoryRevisionDelivery   `json:"delivery"`
		FollowUpRequestID   string                     `json:"followUpRequestId"`
		FollowUpItemID      string                     `json:"followUpItemId"`
		UpdatedAt           time.Time                  `json:"updatedAt"`
	}{p.Status, p.AssessmentState, p.AssessmentAttemptID, p.Assessment, p.AuthorizedBy,
		p.Authority, p.Routing, p.PauseState, p.PauseRequestID, p.Delivery,
		p.FollowUpRequestID, p.FollowUpItemID, p.UpdatedAt})
	return b
}

// factoryStaleError is the refusal of a command made against a version the item
// has moved past. It is a conflict that says what the person's screen can act
// on — the version the item is at now — and a caller can tell it from a rule's
// refusal, which a stale version never is.
type factoryStaleError struct{ current, expected uint64 }

func (e *factoryStaleError) Error() string {
	return fmt.Sprintf("%s: the item moved on: it is at version %d, and the command was made against version %d", ErrFactoryConflict.Error(), e.current, e.expected)
}

func (e *factoryStaleError) Is(target error) bool { return target == ErrFactoryConflict }

// replayRequest resolves a request's journal identity before anything is
// written, and answers what the request already produced. The caller holds the
// store's lock.
//
// A conflict is decided from the index alone: a request id reused for another
// item or another command is refused without reading the record, because the
// entry already says so. Only a request that is genuinely being retried reads
// its record back.
func (s *FactoryStore) replayRequest(request, id, hash string) (FactoryItem, bool, error) {
	entry, ok := s.requests[request]
	if !ok {
		return FactoryItem{}, false, nil
	}
	if entry.ItemID != id && id != "" || entry.CommandHash != hash {
		return FactoryItem{}, true, fmt.Errorf("%w: the request id was already used for a different command", ErrFactoryConflict)
	}
	i, e := s.itemForEntry(entry)
	if e != nil {
		return FactoryItem{}, true, e
	}
	return i, true, nil
}

// ItemForRequest returns the item a journaled request produced, so a durable
// intent whose association was lost can be reconciled with the record the same
// request already created instead of creating a second one. It answers under
// the store's lock, as a retry does: a request whose record compaction removed
// answers the item at its current version rather than the item that request
// produced.
//
// A record the index names but cannot read answers false: there is no item to
// reconcile with, and the failure is logged. A caller that goes on to create an
// item under that same request id is refused there by replayRequest, which
// reports the corruption, so a second item cannot be made under it.
func (s *FactoryStore) ItemForRequest(request string) (FactoryItem, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(request) == "" {
		return FactoryItem{}, false
	}
	entry, ok := s.requests[request]
	if !ok {
		return FactoryItem{}, false
	}
	i, e := s.itemForEntry(entry)
	if e != nil {
		slog.Default().Error("webbridge: factory request record unreadable", "request", request, "item", entry.ItemID, "err", e)
		return FactoryItem{}, false
	}
	return i, true
}

// Create stores a handoff whose replay identity and content are both the
// request it received.
func (s *FactoryStore) Create(req FactoryCreate, now time.Time) (FactoryItem, error) {
	return s.CreateResolved(req, req, now)
}

// CreateResolved stores a handoff whose replay identity is the operator's
// request but whose content is the resolved configuration.
//
// The two are kept apart on purpose: a client retrying an unchanged create
// after the project's defaults moved on must receive the original work item,
// so the identity is hashed over what the operator sent, never over the
// resolved result.
func (s *FactoryStore) CreateResolved(req, resolved FactoryCreate, now time.Time) (FactoryItem, error) {
	return s.createResolved(req, resolved, nil, now)
}

// CreateResolvedFrom stores a draft journalled under the actor its request was
// attributed to (who-did-what D3). The actor is attribution only: the replay
// identity is still req, so a retry of the same request answers the same item.
func (s *FactoryStore) CreateResolvedFrom(req, resolved FactoryCreate, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	return s.createResolved(req, resolved, p, now)
}

// CreateAuthorized stores a handoff an authenticated MCP client proposed,
// journaling its provenance in the same append that creates the item: there is
// no second audit write that could succeed behind a failed create, or fail
// behind a successful one.
//
// It performs local validation and the append only. The caller holds the
// policy lock and has already resolved, normalized and preflighted the
// candidate, and a request that already committed replays its original item
// before resolved is read at all.
func (s *FactoryStore) CreateAuthorized(req, resolved FactoryCreate, p factoryPrincipal, now time.Time) (FactoryItem, error) {
	return s.createResolved(req, resolved, &p, now)
}

func (s *FactoryStore) createResolved(req, resolved FactoryCreate, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	raw, e := json.Marshal(req)
	if e != nil {
		return FactoryItem{}, e
	}
	canonical, e := factoryCanonicalUpTo(raw, factoryCreateBodyLimit)
	if e != nil {
		return FactoryItem{}, e
	}
	hash := factoryDigest(append([]byte("create:"), canonical...))
	if i, ok, e := s.replayRequest(req.RequestID, "", hash); ok {
		return i, e
	}
	if e = factoryNormalize(&resolved); e != nil {
		return FactoryItem{}, e
	}
	idBytes := make([]byte, 16)
	if _, e = rand.Read(idBytes); e != nil {
		return FactoryItem{}, e
	}
	return s.appendDraft(req, resolved, hex.EncodeToString(idBytes), hash, p, now)
}

// CreateHandOver stores the draft a delivery hand_over starts from one item's
// work, under the id and the request identity the item's close already named
// (factoryHandOverID, factoryHandOverRequestID). The caller holds the candidate
// the closed item yields, which is the same on every attempt, so the hash the
// request index binds the request to is too: a repeat of the command after a
// failure between the close and this create replays the draft the first
// landing made, and lands no second one.
//
// The id is the store's own shape, but it is derived rather than drawn, so the
// draft is refused — never overwritten — if an item already holds it without
// the request that made it.
func (s *FactoryStore) CreateHandOver(req FactoryCreate, id, requestID string, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(requestID) == "" {
		return FactoryItem{}, fmt.Errorf("%w: a handed-over draft needs the id and the request its close named", ErrFactoryConflict)
	}
	// The request identity travels in the record, as an operator's does, so
	// the bytes the hash is taken over are the bytes the journal holds.
	req.RequestID = requestID
	raw, e := json.Marshal(req)
	if e != nil {
		return FactoryItem{}, e
	}
	canonical, e := factoryCanonicalUpTo(raw, factoryCreateBodyLimit)
	if e != nil {
		return FactoryItem{}, e
	}
	hash := factoryDigest(append([]byte("create:"), canonical...))
	if i, ok, e := s.replayRequest(requestID, "", hash); ok {
		return i, e
	}
	if _, taken := s.items[id]; taken {
		return FactoryItem{}, fmt.Errorf("%w: draft %s already exists, so the hand-over cannot land it again", ErrFactoryConflict, id)
	}
	if e = factoryNormalize(&req); e != nil {
		return FactoryItem{}, e
	}
	return s.appendDraft(req, req, id, hash, p, now)
}

// appendDraft journals one new draft under id, in the shape every create
// gives an item. The caller holds the store's lock, has normalized resolved
// and has already settled replay for request against hash, which is what the
// request index binds the request to.
func (s *FactoryStore) appendDraft(req, resolved FactoryCreate, id, hash string, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	now = now.UTC()
	if e := s.validateHostKnown(resolved.Config.HostID); e != nil {
		return FactoryItem{}, e
	}
	// The journal keeps the request-only source fields out of the draft: what a
	// draft holds is the text they named and the record of where it came from.
	draft := factoryStoredDraft(resolved)
	// A draft's pictures must be pictures the store holds: a client that quotes
	// a digest the bridge never stored is refused rather than journalled
	// (pictures P1).
	if e := factoryVerifyStoredPictures(&s.pictures, draft.Pictures); e != nil {
		return FactoryItem{}, e
	}
	i := FactoryItem{ID: id, Title: resolved.Title, State: "draft", Version: 1, Draft: draft, RepoID: resolved.Config.RepoID, ProjectRoot: resolved.Config.ProjectRoot, HostID: factoryLegacyHostID(resolved.Config.HostID), Branch: "marshal/factory/" + id, CreatedAt: now, UpdatedAt: now}
	// The drafted tier is copied onto the item: the draft is what the authoring
	// surface edits, the item is what the scheduler reads, and the two are one
	// value reported twice.
	i.Priority = resolved.Priority
	// A choice made before the draft existed travels onto the item beside the
	// tier: the journal's draft carries none of it.
	i.CrewChoice = resolved.CrewChoice
	// A create that names a submission joins it as its last member: the ref is
	// taken under this lock, so no other write can slip between the position this
	// draft is given and the member it follows (spec 4 D5).
	if submissionID := strings.TrimSpace(resolved.SubmissionID); submissionID != "" {
		ref, e := s.factorySubmissionJoin(submissionID, resolved.Config.ProjectRoot)
		if e != nil {
			return FactoryItem{}, e
		}
		i.Submission = ref
	}
	// A draft's edges are checked against the journal under the lock that
	// admits it, so a create cannot name an item that does not exist, one in
	// another repository, or one that would close a cycle — and it copies them
	// onto the item, which is what the scheduler reads.
	view, _ := s.factoryViews()
	if e := factoryCheckEdges(view, i, resolved.Needs, resolved.NotAlongside); e != nil {
		return FactoryItem{}, e
	}
	i.Needs, i.NotAlongside = factoryEdges(resolved.Needs), factoryEdges(resolved.NotAlongside)
	// The backlog entry that started this work is copied onto the item, as the
	// edges are: the field is what a client reads the link from, and an item
	// journalled before it existed replays with none (queue spec §2.1).
	i.BacklogEntryID = resolved.BacklogEntryID
	if p != nil {
		// The attribution rides the append that creates the item, so a create
		// that committed is never missing its provenance and a create that
		// failed leaves nothing behind.
		i.History = append(i.History, p.event("create", "draft created", "", now))
	}
	return s.append(req.RequestID, hash, i)
}

// Update runs mutate under the store mutex. The callback must not perform I/O or reenter the store.
func (s *FactoryStore) Update(id, requestID string, expectedVersion uint64, command json.RawMessage, mutate func(*FactoryItem) error, now time.Time) (FactoryItem, error) {
	return s.update(id, requestID, expectedVersion, command, func(i *FactoryItem, _ factoryItemView, _ factoryItems) error {
		if mutate == nil {
			return fmt.Errorf("mutation required")
		}
		return mutate(i)
	}, now)
}

// UpdateWithView is Update for a mutation that must see the journal's other
// items: a rule that spans two items — an edge, a need, where the queue ends —
// cannot be checked against the item alone, and checking it outside this lock
// would race the write it is about.
//
// The view answers one item by id and the items answer every one of them, both
// read from the map this store already holds the lock over and both copies, so
// a mutation can neither reach the store's own values nor the journal's. The
// items are read when the mutation asks for them, so an update that asks
// nothing pays nothing.
//
// The callback must not perform I/O or reenter the store.
func (s *FactoryStore) UpdateWithView(id, requestID string, expectedVersion uint64, command json.RawMessage, mutate func(*FactoryItem, factoryItemView, factoryItems) error, now time.Time) (FactoryItem, error) {
	return s.update(id, requestID, expectedVersion, command, mutate, now)
}

// UpdateCommand is Update for a command whose reconciliation runs before the
// journal append: writeVersion is the version the append is made against, and
// replayVersion is the version the caller named, which is the journal's replay
// identity. A retried command is answered by the item the first one produced
// instead of a conflict against the version its reconciliation moved on from.
func (s *FactoryStore) UpdateCommand(id, requestID string, writeVersion, replayVersion uint64, command json.RawMessage, mutate func(*FactoryItem) error, now time.Time) (FactoryItem, error) {
	return s.updateVersioned(id, requestID, writeVersion, replayVersion, command, func(i *FactoryItem, _ factoryItemView, _ factoryItems) error {
		if mutate == nil {
			return fmt.Errorf("mutation required")
		}
		return mutate(i)
	}, now)
}

// ReplayCommand answers whether requestID already journalled this exact
// command, computed over replayVersion as UpdateCommand records it, so a caller
// that reconciles before appending can replay a retried request before it
// checks the item's version.
func (s *FactoryStore) ReplayCommand(id, requestID string, replayVersion uint64, command json.RawMessage) (FactoryItem, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryItem{}, false, ErrFactoryUnavailable
	}
	if strings.TrimSpace(requestID) == "" {
		return FactoryItem{}, false, fmt.Errorf("requestId required")
	}
	b, e := factoryCanonicalUpTo(command, factoryCreateBodyLimit)
	if e != nil {
		return FactoryItem{}, false, e
	}
	identity, _ := json.Marshal(struct {
		ID      string
		Version uint64
		Command json.RawMessage
	}{id, replayVersion, b})
	return s.replayRequest(requestID, id, factoryDigest(identity))
}

// factoryViews answers the journal's items as one locked mutation sees them: the
// view answers one item by id and the items answer every one, both copies, both
// read from the map this store already holds the lock over. It is called with
// s.mu held — by update, and by a create that checks a draft's edges before it
// appends. The items are read when the mutation asks for them, so an update that
// asks nothing pays nothing.
func (s *FactoryStore) factoryViews() (factoryItemView, factoryItems) {
	view := func(id string) (FactoryItem, bool) {
		found, ok := s.items[id]
		if !ok {
			return FactoryItem{}, false
		}
		return factoryCopy(found), true
	}
	items := func() []FactoryItem {
		all := make([]FactoryItem, 0, len(s.items))
		for _, found := range s.items {
			all = append(all, factoryCopy(found))
		}
		return all
	}
	return view, items
}

// update is the body Update and UpdateWithView share. Its mutate is never nil
// and sees the journal as it stands under the lock, before this item's own
// mutation is applied.
func (s *FactoryStore) update(id, requestID string, expectedVersion uint64, command json.RawMessage, mutate func(*FactoryItem, factoryItemView, factoryItems) error, now time.Time) (FactoryItem, error) {
	return s.updateVersioned(id, requestID, expectedVersion, expectedVersion, command, mutate, now)
}

// updateVersioned is update with the journal's replay identity taken against
// replayVersion separately from the version the write is made against.
func (s *FactoryStore) updateVersioned(id, requestID string, expectedVersion, replayVersion uint64, command json.RawMessage, mutate func(*FactoryItem, factoryItemView, factoryItems) error, now time.Time) (FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(requestID) == "" {
		return FactoryItem{}, fmt.Errorf("requestId required")
	}
	b, e := factoryCanonicalUpTo(command, factoryCreateBodyLimit)
	if e != nil {
		return FactoryItem{}, e
	}
	identity, _ := json.Marshal(struct {
		ID      string
		Version uint64
		Command json.RawMessage
	}{id, replayVersion, b})
	hash := factoryDigest(identity)
	if i, ok, e := s.replayRequest(requestID, id, hash); ok {
		return i, e
	}
	old, ok := s.items[id]
	if !ok {
		return FactoryItem{}, ErrFactoryNotFound
	}
	if old.Version != expectedVersion {
		return FactoryItem{}, &factoryStaleError{current: old.Version, expected: expectedVersion}
	}
	i := factoryCopy(old)
	if mutate == nil {
		return FactoryItem{}, fmt.Errorf("mutation required")
	}
	// The view and the items read the map under the lock already held, so the
	// mutation sees one journal: the same state its own item was copied from.
	view, items := s.factoryViews()
	if e = mutate(&i, view, items); e != nil {
		return FactoryItem{}, e
	}
	if i.ID != old.ID || i.Version != old.Version {
		return FactoryItem{}, fmt.Errorf("immutable identity/version")
	}
	// Published approval and allowance history is append-only.
	if len(i.Approvals) < len(old.Approvals) || len(i.Grants) < len(old.Grants) {
		return FactoryItem{}, fmt.Errorf("immutable approval/grant history")
	}
	for n := range old.Approvals {
		a, _ := json.Marshal(i.Approvals[n])
		b, _ := json.Marshal(old.Approvals[n])
		if !bytes.Equal(a, b) {
			return FactoryItem{}, fmt.Errorf("immutable approval history")
		}
	}
	for n := range old.Grants {
		a, _ := json.Marshal(i.Grants[n])
		b, _ := json.Marshal(old.Grants[n])
		if !bytes.Equal(a, b) {
			return FactoryItem{}, fmt.Errorf("immutable grant history")
		}
	}
	// Proposed revisions are journal history too: a stored proposal is
	// carried forward, never rewritten, and only its state moves.
	if len(i.Proposals) < len(old.Proposals) {
		return FactoryItem{}, fmt.Errorf("immutable proposal history")
	}
	for n := range old.Proposals {
		if e := factoryRevisionCarryOver(old.Proposals[n], i.Proposals[n]); e != nil {
			return FactoryItem{}, e
		}
	}
	i.Version++
	i.UpdatedAt = now.UTC()
	factoryBoundCheckLogs(&i)
	if e = validateFactoryItem(i); e != nil {
		return FactoryItem{}, e
	}
	return s.append(requestID, hash, i)
}

// factoryReplaceIdentity is the journal's replay identity for a draft
// replacement: the version it was made against, the request as the client sent
// it — sources and all, before they were read and before the candidate was
// normalised — and the authority it was admitted under.
type factoryReplaceIdentity struct {
	Kind      string        `json:"kind"`
	Version   uint64        `json:"expectedVersion"`
	Candidate FactoryCreate `json:"candidate"`
	ClientID  string        `json:"clientId"`
	ProjectID string        `json:"projectId"`
	Action    string        `json:"action"`
	Authority string        `json:"authority,omitempty"`
}

// ReplaceDraft replaces an unapproved draft's content in one journal append.
//
// The state, the identity and the version are checked here, under the store
// lock, so a draft that was approved between the caller's read and this commit
// is refused rather than overwritten: an approval is a frozen snapshot and
// stays one. Only the title, the plan, the spec and the configuration move;
// every earlier event, approval, grant, round, effect and every immutable
// identity field is carried over untouched, and the replacement's attribution
// is part of the same append.
//
// req is the request as the client sent it and resolved is the same request
// with its sources read and its configuration resolved. The identity is hashed
// over req, exactly as a create's is: a replacement that named a source is
// replayed by what it sent, so a repeat after the branch moved is answered with
// the item the first call made instead of a conflict (spec 4 D3).
//
// submission is the submission the replacement moves the draft to: nil leaves
// the ref where it is, "" takes the draft out of its submission, and an id moves
// it to that submission's next position (spec 4 D5). It is a request option
// outside the hashed identity, so a repeat of one request id is answered by the
// item the first call made whether or not it names a submission.
func (s *FactoryStore) ReplaceDraft(id, requestID string, expectedVersion uint64, req, resolved FactoryCreate, submission *string, p factoryPrincipal, now time.Time) (FactoryItem, error) {
	// The request names the journal's request identity, so two clients that
	// sent one request ID are two operations, and the version the caller read
	// is part of what is hashed.
	sent := req
	sent.RequestID = requestID
	// A create's submission id is part of its request and its identity; a
	// replacement's is a request option, so it is kept out of the bytes the
	// hash is taken over (decision 4).
	sent.SubmissionID = ""
	c := resolved
	c.RequestID = requestID
	c.SubmissionID = ""
	// The identity is hashed before the candidate is normalised, exactly as a
	// create's is: a request that already committed is answered by what it sent,
	// so a retry is replayed without the text a source would have to be read
	// again for (spec 4 D3).
	command, e := json.Marshal(factoryReplaceIdentity{
		Kind: "replace", Version: expectedVersion, Candidate: sent,
		ClientID: p.ClientID, ProjectID: p.ProjectID, Action: p.Action, Authority: p.Authority,
	})
	if e != nil {
		return FactoryItem{}, e
	}
	return s.UpdateWithView(id, requestID, expectedVersion, command, func(i *FactoryItem, view factoryItemView, _ factoryItems) error {
		// The candidate is normalised here, inside the append that writes it and
		// never on a replay, so a repeat whose request named a source does not
		// need that source's text at all.
		if e := factoryNormalize(&c); e != nil {
			return e
		}
		if e := s.validateHostKnown(c.Config.HostID); e != nil {
			return e
		}
		// The request-only source fields stay out of the journal, exactly as a
		// create's do: the replacement stores the text and the record of where
		// it came from.
		draft := factoryStoredDraft(c)
		// Only a draft moves between submissions, and the refusal says so: an
		// approved item stays where it was approved (decision 4).
		if i.State != "draft" {
			if submission != nil {
				return fmt.Errorf("%w: only a draft can move between submissions", ErrFactoryConflict)
			}
			return fmt.Errorf("%w: the item is %s, and only a draft can be edited", ErrFactoryConflict, i.State)
		}
		if err := factoryHoldAdmits(*i, FactoryCommand{Kind: "edit_draft"}, &p, now); err != nil {
			// A held draft is edited by its owner alone (D6), and this route
			// reaches the store without the controller's command path.
			return err
		}
		// What the work item is about, and which project and repository it
		// belongs to, cannot move: an edit replaces the content of one draft.
		if c.Config.RepoID != i.RepoID || c.Config.ProjectRoot != i.ProjectRoot || factoryLegacyHostID(c.Config.HostID) != i.HostID {
			return fmt.Errorf("%w: an edit cannot move a draft to another host, project or repository", ErrFactoryConflict)
		}
		// The replacement states the draft's edges, so they are checked against
		// the journal in the same append that writes them, and copied onto the
		// item: the item's fields are what the scheduler reads.
		if e := factoryCheckEdges(view, *i, c.Needs, c.NotAlongside); e != nil {
			return e
		}
		// A rewrite keeps the decisions a person made: the carried brief is
		// settled before any field of the item is written, so a refusal leaves
		// the draft exactly as it was.
		brief, e := factoryBriefCarried(i.Draft.Brief, draft.Brief)
		if e != nil {
			return e
		}
		// The submission ref moves in the same append as the content, so a draft
		// never reads with one and not the other. An id this project does not
		// hold is refused as not found, as an append to it would be.
		if submission != nil {
			if strings.TrimSpace(*submission) == "" {
				i.Submission = nil
			} else {
				ref, e := s.factorySubmissionJoin(strings.TrimSpace(*submission), i.ProjectRoot)
				if e != nil {
					return e
				}
				i.Submission = ref
			}
		}
		// The item's title and its draft's title are one field reported
		// twice, so a replacement moves both: a stale Draft.Title would be
		// projected beside the new title and read as a contradiction.
		i.Title = draft.Title
		i.Draft.Title = draft.Title
		i.Draft.Plan = draft.Plan
		i.Draft.Spec = draft.Spec
		// The record of where the text came from moves with the text: a
		// replacement that read nothing carries none, so a stale record can
		// never sit beside text it does not describe.
		i.Draft.PlanFrom = draft.PlanFrom
		i.Draft.SpecFrom = draft.SpecFrom
		i.Draft.AcceptanceCriteria = factoryCloneAcceptanceCriteria(draft.AcceptanceCriteria)
		i.Draft.Brief = brief
		// The replace mutation does not name the issue reference, so a rewrite
		// keeps the draft's own reference: the draft stays planned from the
		// issue it was planned from, even when the rewrite carries none.
		// A replacement that sends pictures replaces the draft's; one that
		// leaves the field out keeps the pictures the draft already carries,
		// and an empty list removes them (pictures P1).
		if c.PictureUploads != nil {
			if e := factoryVerifyStoredPictures(&s.pictures, draft.Pictures); e != nil {
				return e
			}
			i.Draft.Pictures = factoryClonePictures(draft.Pictures)
		}
		crew := draft.Config
		if i.CrewChoice != nil {
			crew = factoryCrewCopy(crew, i.Draft.Config, i.CrewChoice.Implementer, i.CrewChoice.Reviewer)
		}
		i.Draft.Config = crew
		i.Draft.Needs = factoryEdges(draft.Needs)
		i.Draft.NotAlongside = factoryEdges(draft.NotAlongside)
		// The priority is one value reported twice, like the title: a
		// replacement states the draft's tier, so the item carries it too and a
		// stale Draft.Priority can never sit beside the item's own.
		i.Draft.Priority = draft.Priority
		i.Priority = draft.Priority
		i.Needs, i.NotAlongside = factoryEdges(draft.Needs), factoryEdges(draft.NotAlongside)
		i.History = append(i.History, p.event("replace", "draft replaced", "", now))
		return nil
	}, now)
}

// RefreshDraftSources writes the text a draft's recorded sources now hold
// (factory-authoring 4 D2). refreshed is the draft the reads produced: the same
// item with the plan and the spec replaced where their files moved, and the
// record of where each came from moved with them.
//
// The identity is the refresh itself — the item, the version the caller read and
// nothing else — and not the text the files hold. A retry after a branch moved
// again therefore replays the append the first call made, instead of writing a
// second replacement the caller never saw (spec 4 D3). The text that was read is
// not part of what the request said, so it cannot be part of what identifies it.
func (s *FactoryStore) RefreshDraftSources(id, requestID string, expectedVersion uint64, refreshed FactoryCreate, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	c := refreshed
	c.RequestID = requestID
	command, e := json.Marshal(struct {
		Kind    string
		Version uint64
	}{Kind: "sources_refresh", Version: expectedVersion})
	if e != nil {
		return FactoryItem{}, e
	}
	return s.UpdateWithView(id, requestID, expectedVersion, command, func(i *FactoryItem, _ factoryItemView, _ factoryItems) error {
		// The request-only source fields stay out of the journal, exactly as a
		// create's and a replacement's do.
		draft := factoryStoredDraft(c)
		if i.State != "draft" {
			return fmt.Errorf("%w: the item is %s, and only a draft can be refreshed", ErrFactoryConflict, i.State)
		}
		if err := factoryHoldAdmits(*i, FactoryCommand{Kind: "sources_refresh"}, p, now); err != nil {
			// A held draft's sources are refreshed by its owner alone (D6),
			// and this route reaches the store without the controller's
			// command path.
			return err
		}
		// Only the text and the record of where it came from move: a refresh
		// reads the files the draft already names and changes nothing else
		// about it, so its title, configuration and edges stay as they were.
		i.Draft.Plan = draft.Plan
		i.Draft.Spec = draft.Spec
		i.Draft.PlanFrom = draft.PlanFrom
		i.Draft.SpecFrom = draft.SpecFrom
		i.History = append(i.History, p.event("sources", "sources refreshed", "", now))
		return nil
	}, now)
}

// RefreshDraftSourcesReplays reports whether requestID already names this
// refresh — the same item and the same expected version — so a retry reaches
// the store and replays the append instead of being refused as stale by the
// route. The route's stale precondition runs before the repository is read,
// and a retry of a refresh that already succeeded is not stale: it is the same
// call again (factory-polish R11).
func (s *FactoryStore) RefreshDraftSourcesReplays(id, requestID string, expectedVersion uint64) bool {
	command, err := json.Marshal(struct {
		Kind    string
		Version uint64
	}{Kind: "sources_refresh", Version: expectedVersion})
	if err != nil {
		return false
	}
	canonical, err := factoryCanonical(command)
	if err != nil {
		return false
	}
	identity, err := json.Marshal(struct {
		ID      string
		Version uint64
		Command json.RawMessage
	}{id, expectedVersion, canonical})
	if err != nil {
		return false
	}
	hash := factoryDigest(identity)
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.requests[requestID]
	if !ok {
		return false
	}
	return entry.ItemID == id && entry.CommandHash == hash
}

func (s *FactoryStore) append(request, hash string, i FactoryItem) (FactoryItem, error) {
	// The journal holds exactly what the store will hold: a log bounded here
	// is the same after the copy below, so replay never meets one it refuses,
	// and a forge identity filled here is the one replay reads back.
	factoryBoundCheckLogs(&i)
	// A log tail longer than the excerpt is written once to the blob store
	// before the record that references it is journalled, so the record carries
	// only the excerpt and the blob's ref (design D2).
	s.externalizeLogs(&i)
	factoryNormalizeForgeIDs(&i)
	newJSON, e := json.Marshal(i)
	if e != nil {
		return FactoryItem{}, e
	}
	sequence := s.seq + 1
	var p any
	patch := false
	if oldJSON, ok := s.itemJSON[i.ID]; ok && s.patchAllowed() && s.patchChain[i.ID] < factoryPatchChain {
		delta, e := factoryJSONDiff(oldJSON, newJSON)
		if e != nil {
			return FactoryItem{}, e
		}
		// A patch is written only when it is smaller than half the item, so a
		// record that changes most of an item stays whole (design D3).
		if len(delta) < len(newJSON)/2 {
			p = factoryPatchPayload{Format: factoryFormatPatch, Sequence: sequence, RequestID: request, ItemID: i.ID, CommandHash: hash, Version: i.Version, Patch: delta}
			patch = true
		}
	}
	if !patch {
		p = factoryPayload{Format: factoryFormatOrdinary, Sequence: sequence, RequestID: request, ItemID: i.ID, CommandHash: hash, Item: i}
	}
	line, e := factoryEncodePayload(p)
	if e != nil {
		return FactoryItem{}, e
	}
	// A record is written where the journal ends, so its offset is the store's
	// length before the write: the index records that, not the item.
	at := s.size
	n, e := s.write(line)
	if e == nil && n != len(line) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = s.sync()
	}
	if e != nil {
		s.unavailable = true
		s.attempt = line
		return FactoryItem{}, fmt.Errorf("%w: %v", ErrFactoryUnavailable, e)
	}
	s.size += int64(len(line))
	s.records++
	s.seq = sequence
	// The sequence and the bridge time a cursor is made of are the record's own:
	// append order is the only order a cursor can name.
	s.itemSeq[i.ID] = sequence
	s.lastAt = i.UpdatedAt
	old, had := s.items[i.ID]
	s.items[i.ID] = factoryCopy(i)
	s.itemJSON[i.ID] = newJSON
	// The index moves with the item: the previous version's contribution is
	// taken back and this one's added, exactly as a count over the journal
	// would answer.
	if had && old.Submission != nil && old.State != "discarded" {
		s.submissionSizes[old.Submission.ID]--
		if s.submissionSizes[old.Submission.ID] <= 0 {
			delete(s.submissionSizes, old.Submission.ID)
		}
	}
	if i.Submission != nil && i.State != "discarded" {
		s.submissionSizes[i.Submission.ID]++
	}
	if patch {
		s.patchChain[i.ID]++
		// A patch record names no offset: the index answers it with the item
		// at its current version (design D5).
		s.requests[request] = factoryRequestEntry{ItemID: i.ID, CommandHash: hash, Version: i.Version}
	} else {
		s.patchChain[i.ID] = 0
		s.requests[request] = factoryRequestEntry{ItemID: i.ID, CommandHash: hash, Version: i.Version, Offset: at, Length: int64(len(line))}
	}
	s.enqueueLive(i.ID, i.Version)
	return factoryCopy(i), nil
}
