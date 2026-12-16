// Package drainstate persists one daemon instance's drain operation: the
// single durable record that survives the restart it describes.
//
// It is deliberately stdlib-only. The bridge owns the in-memory admission
// decision and writes every transition here; the launcher and the offline CLI
// read the same file when the socket is down, so the decision outlives the
// process that made it (docs/daemon/durable-restart-drain.md, "Durability and
// failed activation").
//
// A record is only ever replaced atomically: written 0600 in the instance's
// private directory, synced, renamed into place and committed by syncing the
// directory. A transition the store could not commit is reported as an error,
// never as an acceptance. Compare-and-replace is serialized across processes by
// a dedicated lock file beside the record, so of two competing writers exactly
// one advances a revision.
package drainstate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SchemaVersion is the record format this package reads and writes. A record
// carrying another version is a recovery error rather than a guess: a reader
// must not interpret fields it does not know, and a writer must never replace a
// newer daemon's record with an older shape.
const SchemaVersion = 1

// The phases a drain operation passes through. They are the recorded outcome,
// so a phase outside this set is never persisted.
const (
	// PhaseInstalling is the request saved before owners are asked for their
	// gates.
	PhaseInstalling = "installing"
	// PhaseDraining means every current owner has installed its gate.
	PhaseDraining = "draining"
	// PhaseTargetChanged holds the request because a different build appeared
	// at the installed path; it waits for an explicit retarget or withdrawal.
	PhaseTargetChanged = "target_changed"
	// PhaseWithdrawing is a withdrawal in flight: acknowledgements are being
	// invalidated and owners thawed.
	PhaseWithdrawing = "withdrawing"
	// PhaseWithdrawn is a committed withdrawal.
	PhaseWithdrawn = "withdrawn"
	// PhaseActivating is the final barrier: admission stays closed through
	// teardown.
	PhaseActivating = "activating"
	// PhaseActive is a committed activation.
	PhaseActive = "active"
	// PhaseFailed is an operation that cannot proceed without an operator.
	PhaseFailed = "failed"
	// PhaseOverridden records that an explicit force request overrode a drain.
	PhaseOverridden = "overridden"
)

// The errors a caller must tell apart. Every one of them is a refusal: a
// transition reported with any of them has not been acknowledged.
var (
	// ErrNoRecord means the instance has no drain recorded at all. It is the
	// only answer that means absence; anything unreadable is ErrRecovery, so a
	// damaged journal can never be mistaken for an idle daemon.
	ErrNoRecord = errors.New("drainstate: no drain record")
	// ErrRevisionConflict means another writer moved the record, or the
	// revision the caller named is not the one on disk. Nothing was written.
	ErrRevisionConflict = errors.New("drainstate: drain record revision changed")
	// ErrIndeterminate means the record was replaced but its durability could
	// not be confirmed: the replacement reached the installed name and the
	// directory sync failed. Admission stays closed until the committed
	// revision is reconciled, and the error names the revision to reconcile.
	ErrIndeterminate = errors.New("drainstate: drain record write is indeterminate")
	// ErrRecovery means the stored record cannot be read, decoded, or is of a
	// schema or phase this build does not know. It is an operator problem, not
	// an absent record, and it holds admission closed.
	ErrRecovery = errors.New("drainstate: drain record needs recovery")
)

// Pair identifies one deployed pair of artifacts: the bridge and the host
// marshal binary that go together. A version string alone is not an identity —
// two builds can carry the same version — so the executable digests are part of
// it.
type Pair struct {
	ID string `json:"id,omitempty"`
	// Version is the pair's reported version.
	Version string `json:"version,omitempty"`
	// Digest is the webbridge executable's content digest.
	Digest string `json:"digest,omitempty"`
	// HostDigest is the paired host marshal executable's content digest.
	HostDigest string `json:"hostDigest,omitempty"`
	// ControlLevel is the daemon–agent control level the pair's bridge reports,
	// and AcceptsControlLevel the oldest agent level it drives (fast restart,
	// R3). Both are zero for a pair staged before the levels existed, which is
	// read as "cannot hand over" rather than as compatible: a hand-over needs a
	// level it can compare, and silence is not one.
	//
	// They live on the pair rather than only on its artifacts because the
	// recorded target is what a waiting drain is decided against, including by
	// a process that restored the record and has no staging of its own to read.
	ControlLevel        int `json:"controlLevel,omitempty"`
	AcceptsControlLevel int `json:"acceptsControlLevel,omitempty"`
}

// Record is one daemon instance's drain operation.
//
// It holds no prompt, no credential and no transient ownership proof: only the
// identifiers and digests a restarted daemon needs to resume or refuse the
// operation, and the display-only facts a status line reads.
type Record struct {
	// Schema is the format version and Revision the durable sequence number of
	// this instance's drain state. Both are assigned by the store: a caller's
	// values are replaced, because the store is the one that knows what it
	// committed.
	Schema   int    `json:"schema"`
	Revision uint64 `json:"revision"`
	// InstanceID is the daemon instance this record belongs to. One store
	// serves one instance, and refuses to write another's record.
	InstanceID string `json:"instanceId"`
	// RequestID identifies this drain request, and PredecessorID the request it
	// follows, when an operator retries a repaired build. A retry is a new
	// request linked to the prior outcome, never a reuse of its ID.
	RequestID     string `json:"requestId,omitempty"`
	PredecessorID string `json:"predecessorId,omitempty"`
	// SourceBootID is the process generation that owns the request. An
	// acknowledgement from another generation is not this drain's.
	SourceBootID string `json:"sourceBootId,omitempty"`
	// Target is the pair being installed, and Previous the pair that was active
	// before it. Previous is what an operator recovers to.
	Target   Pair `json:"target,omitzero"`
	Previous Pair `json:"previous,omitzero"`
	// RequestedAt is when the operator asked, UpdatedAt when this revision was
	// written. Both come from the caller's clock.
	RequestedAt time.Time `json:"requestedAt,omitzero"`
	UpdatedAt   time.Time `json:"updatedAt,omitzero"`
	// Phase is the recorded state of the operation.
	Phase string `json:"phase,omitempty"`
	// LaunchAttempt is the single consumed launch attempt: a service manager
	// relaunch with this flag set and no readiness commit is operator recovery,
	// not another attempt.
	LaunchAttempt bool `json:"launchAttempt,omitempty"`
	// SuppressedTarget is an auto-activation target this instance must not pick
	// up again until a fresh explicit request or a different build.
	SuppressedTarget string `json:"suppressedTarget,omitempty"`
	// Error is the refusal or failure shown to the operator.
	Error string `json:"error,omitempty"`
	// ReachedBy says how an `active` record got there when it was not by the
	// drain's own activation: ReachedByExternalRestart is a start that found
	// itself running the requested pair after somebody else restarted the
	// service. Empty means the drain activated it.
	ReachedBy string `json:"reachedBy,omitempty"`
	// ActivatedAt is when the operation's activation committed — the moment the
	// wait ended, not the moment it was asked for. It is what makes a deploy's
	// cost measurable: RequestedAt to ActivatedAt is the time a restart held the
	// factory (R8).
	ActivatedAt time.Time `json:"activatedAt,omitzero"`
	// LongestBlocker is the work that held this operation longest, and for how
	// long. It is display-only: a snapshot of why the wait was as long as it
	// was, kept in the record so an offline reader can report it too.
	LongestBlocker *HeldBlocker `json:"longestBlocker,omitempty"`
	// SupersededFrom is the earlier target IDs this operation was retargeted
	// away from, newest last: a second build taking over a waiting drain leaves
	// this behind, so the one restart that installed three fixes can say what it
	// replaced (R7).
	SupersededFrom []string `json:"supersededFrom,omitempty"`
	// Kind is how this operation can end (fast restart, R3). KindHandover waits
	// only for work in the bridge process and leaves the agents running for the
	// next process to reattach to; KindFull waits for everything, as the first
	// version did. It is recomputed on every transition, so a pipe-served agent
	// starting during the wait turns a hand-over into a full drain.
	Kind string `json:"kind,omitempty"`
	// FullReason is why a full drain cannot hand over, in the operator's terms.
	// It is empty for a hand-over.
	FullReason string `json:"fullReason,omitempty"`
	// Yield is the operator's request that running Factory worker turns stop at
	// a safe point instead of being waited for (R5). It is set only by an
	// explicit request and never by a drain on its own, and it cannot be unset:
	// withdrawing the operation is the way to take it back. A settled record
	// therefore keeps reporting it — the request was made — while the phase says
	// whether anything is still waiting on it.
	Yield bool `json:"yield,omitempty"`
}

// The two kinds of drain (fast restart, R3), as the record and the status name
// them.
const (
	// KindHandover waits only for work that runs in the bridge process: its own
	// factory effects, management actions and terminals. An agent's turn, watch
	// or command does not hold it, because the next daemon reattaches to that
	// agent and the turn keeps running there.
	KindHandover = "handover"
	// KindFull waits for every owner, as the first version of the drain did.
	KindFull = "full"
)

// knownKind reports whether kind is one this build understands. An empty kind is
// a record written before the kinds existed, which reads as a full drain: the
// conservative reading, and the one that waits rather than activating over work.
func knownKind(kind string) bool {
	return kind == "" || kind == KindHandover || kind == KindFull
}

// HeldBlocker is the work that held one operation longest: what kind of hold it
// was, its name for a reader, and how many seconds it lasted.
//
// Kind is "owner" for a registered work owner, and the reservation's own kind
// ("root", "transfer", "bridge") for work the bridge admitted that has not
// reached an owner. It carries no path and no identifier a screen cannot show.
type HeldBlocker struct {
	Kind    string `json:"kind,omitempty"`
	Name    string `json:"name,omitempty"`
	Seconds int64  `json:"seconds,omitempty"`
}

// ReachedByExternalRestart marks an operation settled as `active` by a process
// that was started by something other than the drain — a service-manager
// restart, an operator's own command — and found the executables it runs to be
// exactly the pair the operation asked for.
const ReachedByExternalRestart = "external_restart"

// knownPhase reports whether phase is one this build can record. A phase it
// cannot name is never written, and one it cannot read is a recovery error.
func knownPhase(phase string) bool {
	switch phase {
	case PhaseInstalling, PhaseDraining, PhaseTargetChanged, PhaseWithdrawing,
		PhaseWithdrawn, PhaseActivating, PhaseActive, PhaseFailed, PhaseOverridden:
		return true
	}
	return false
}

// Store reads and replaces one daemon instance's drain record. It is safe for
// concurrent use: every write serializes on a dedicated lock file, so writers
// in this process and in another one are serialized alike.
type Store struct {
	dir        string
	instanceID string
	// ops is the file operations the store performs. Tests replace entries to
	// make a sync, a rename or a directory sync fail; a real store uses the
	// filesystem.
	ops ops
}

// New returns the store for one daemon instance's private state directory. The
// directory is created on the first write; nothing is created by reading.
func New(dir, instanceID string) *Store {
	return &Store{dir: dir, instanceID: instanceID, ops: systemOps()}
}

// recordPath is the file the record lives in. The instance ID is part of the
// name, so two instances sharing a state directory never read or replace each
// other's record.
func (s *Store) recordPath() string {
	return filepath.Join(s.dir, "drain-"+s.instanceID+".json")
}

// lockPath is the dedicated lock file that serializes compare-and-replace. It
// is private to this instance and holds nothing but the holder's token.
func (s *Store) lockPath() string {
	return filepath.Join(s.dir, "drain-"+s.instanceID+".lock")
}

// check rejects a store that cannot name a private file safely.
func (s *Store) check() error {
	switch {
	case s == nil:
		return errors.New("drainstate: nil store")
	case s.dir == "":
		return errors.New("drainstate: a store needs a state directory")
	case s.instanceID == "":
		return errors.New("drainstate: a store needs an instance id")
	case len(s.instanceID) > 128:
		return errors.New("drainstate: instance id is longer than 128 bytes")
	case s.instanceID == "." || s.instanceID == "..":
		return fmt.Errorf("drainstate: instance id %q is not a file name", s.instanceID)
	}
	for _, r := range s.instanceID {
		if r == '/' || r == '\\' || r == os.PathSeparator || r < 0x20 || r == 0x7f {
			return fmt.Errorf("drainstate: instance id %q is not a file name", s.instanceID)
		}
	}
	return nil
}

// Load returns the instance's drain record.
//
// Genuine absence is ErrNoRecord. A record that exists but cannot be read,
// decoded, or that carries an unknown schema, instance or phase is ErrRecovery:
// an operator has to look at it, and until they do the admission decision is
// unknown rather than open.
func (s *Store) Load() (Record, error) {
	if err := s.check(); err != nil {
		return Record{}, err
	}
	return s.load()
}

// load is Load without the store check, for callers that already ran it.
func (s *Store) load() (Record, error) {
	data, err := s.ops.readFile(s.recordPath())
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Record{}, ErrNoRecord
	case err != nil:
		return Record{}, fmt.Errorf("%w: read %s: %w", ErrRecovery, s.recordPath(), err)
	}
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		return Record{}, fmt.Errorf("%w: decode %s: %w", ErrRecovery, s.recordPath(), err)
	}
	if rec.Schema != SchemaVersion {
		return Record{}, fmt.Errorf("%w: %s carries schema %d, want %d", ErrRecovery, s.recordPath(), rec.Schema, SchemaVersion)
	}
	if rec.InstanceID != s.instanceID {
		return Record{}, fmt.Errorf("%w: %s belongs to instance %q, not %q", ErrRecovery, s.recordPath(), rec.InstanceID, s.instanceID)
	}
	if !knownPhase(rec.Phase) {
		return Record{}, fmt.Errorf("%w: %s records phase %q, which this build does not know", ErrRecovery, s.recordPath(), rec.Phase)
	}
	if !knownKind(rec.Kind) {
		return Record{}, fmt.Errorf("%w: %s records drain kind %q, which this build does not know", ErrRecovery, s.recordPath(), rec.Kind)
	}
	return rec, nil
}

// CompareAndSave commits next only while the stored record is still at
// previous, and reports nil only when the replacement is durable.
//
// previous is the revision the caller last read; 0 means "no record yet", and a
// record that exists then is a conflict rather than an overwrite. The store
// assigns Schema and Revision, so a writer cannot invent a revision the disk
// never held.
//
// An error is never an acceptance. ErrRevisionConflict and ErrRecovery mean
// nothing was written; ErrIndeterminate means the new record is installed but
// its durability is unconfirmed, so the caller keeps admission closed and
// reconciles the revision the error names. A failure anywhere before the rename
// leaves the committed record exactly as it was.
func (s *Store) CompareAndSave(previous uint64, next Record) error {
	if err := s.check(); err != nil {
		return err
	}
	if next.InstanceID != "" && next.InstanceID != s.instanceID {
		return fmt.Errorf("drainstate: record for instance %q cannot be written by %q's store", next.InstanceID, s.instanceID)
	}
	if !knownPhase(next.Phase) {
		return fmt.Errorf("drainstate: %q is not a drain phase", next.Phase)
	}
	if !knownKind(next.Kind) {
		return fmt.Errorf("drainstate: %q is not a drain kind", next.Kind)
	}

	release, err := s.acquire()
	if err != nil {
		return err
	}
	defer release()

	current, err := s.load()
	switch {
	case errors.Is(err, ErrNoRecord):
		if previous != 0 {
			return fmt.Errorf("%w: no record to advance from revision %d", ErrRevisionConflict, previous)
		}
	case err != nil:
		return err
	case current.Revision != previous:
		return fmt.Errorf("%w: stored revision %d, writer expects %d", ErrRevisionConflict, current.Revision, previous)
	}

	next.Schema = SchemaVersion
	next.InstanceID = s.instanceID
	next.Revision = previous + 1
	return s.replace(next)
}

// replace writes rec where no reader can see a partial one: a 0600 file in the
// same directory, synced, renamed over the record, and the directory synced.
func (s *Store) replace(rec Record) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("drainstate: encode record: %w", err)
	}
	data = append(data, '\n')
	if err := s.ops.mkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("drainstate: create state dir: %w", err)
	}
	tmp, err := s.ops.createTemp(s.dir, "."+filepath.Base(s.recordPath())+"-*.tmp")
	if err != nil {
		return fmt.Errorf("drainstate: create temp record: %w", err)
	}
	name := tmp.Name()
	defer s.ops.remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("drainstate: write temp record: %w", err)
	}
	if err := s.ops.syncFile(tmp); err != nil {
		tmp.Close()
		return fmt.Errorf("drainstate: sync temp record: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("drainstate: close temp record: %w", err)
	}
	if err := s.ops.rename(name, s.recordPath()); err != nil {
		return fmt.Errorf("drainstate: rename drain record: %w", err)
	}
	// Past the rename the record is installed under its final name, but until
	// the directory itself is synced the replacement may not survive a crash.
	// That is not something the caller can be told to accept: it keeps admission
	// closed and reconciles the revision named here.
	if err := s.ops.syncDir(s.dir); err != nil {
		if got, rerr := s.load(); rerr == nil && got.Revision == rec.Revision {
			return fmt.Errorf("%w: revision %d is installed but may not be durable: %w", ErrIndeterminate, rec.Revision, err)
		}
		return fmt.Errorf("%w: revision %d may or may not be committed: %w", ErrIndeterminate, rec.Revision, err)
	}
	return nil
}

// Lock timing. The critical section is one small file's read and replacement, so
// the wait only has to outlast another process doing the same. A lock older than
// lockStale is left over from a process that died holding it; without breaking
// it a crashed daemon could never write its record again — including the
// withdrawal that would release it.
const (
	lockWait  = 10 * time.Second
	lockPoll  = 2 * time.Millisecond
	lockStale = 30 * time.Second
)

// acquire takes the instance's dedicated lock file and returns its release.
//
// The file is created exclusively, so exactly one writer of this instance holds
// it, in this process or a peer. The holder's token is written into it and
// checked on release: a lock that was broken as stale and retaken is never
// removed by its original holder.
func (s *Store) acquire() (func(), error) {
	if err := s.ops.mkdirAll(s.dir, 0o700); err != nil {
		return nil, fmt.Errorf("drainstate: create state dir: %w", err)
	}
	token, err := lockToken()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		f, err := s.ops.openLock(s.lockPath(), 0o600)
		if err == nil {
			_, werr := f.WriteString(token)
			cerr := f.Close()
			if werr != nil {
				s.ops.remove(s.lockPath())
				return nil, fmt.Errorf("drainstate: write drain lock: %w", werr)
			}
			if cerr != nil {
				s.ops.remove(s.lockPath())
				return nil, fmt.Errorf("drainstate: close drain lock: %w", cerr)
			}
			return func() { s.release(token) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("drainstate: take drain lock: %w", err)
		}
		if info, serr := s.ops.stat(s.lockPath()); serr == nil && time.Since(info.ModTime()) > lockStale {
			s.ops.remove(s.lockPath())
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("drainstate: drain lock %s is held by another process", s.lockPath())
		}
		time.Sleep(lockPoll)
	}
}

// release removes the lock file this holder created, and only while the file still
// carries its token: a lock that was broken as stale and taken by another writer is
// never removed by the holder it was taken from.
//
// A lock file that cannot be read is left alone. Removing it on a read error — the
// ENOENT of a lock that was broken between the check and the removal, or an I/O
// error — would remove whatever is at the path, which may be the next holder's
// lock, and two writers would then hold the exclusion at once. Leaving a lock this
// holder cannot prove is its own makes the next writer break it as stale, which
// costs it a wait and never admits a second writer.
func (s *Store) release(token string) {
	data, err := s.ops.readFile(s.lockPath())
	if err != nil || strings.TrimSpace(string(data)) != token {
		return
	}
	s.ops.remove(s.lockPath())
}

// lockToken identifies one lock holder: the process that took it and 128 bits
// it cannot collide with.
func lockToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("drainstate: generate lock token: %w", err)
	}
	return fmt.Sprintf("%d-%s", os.Getpid(), hex.EncodeToString(b[:])), nil
}

// ops is the store's file operations, injectable so a test can make one step of
// a durable replacement fail. Production uses the filesystem.
type ops struct {
	readFile   func(string) ([]byte, error)
	mkdirAll   func(string, os.FileMode) error
	createTemp func(string, string) (*os.File, error)
	syncFile   func(*os.File) error
	rename     func(string, string) error
	syncDir    func(string) error
	openLock   func(string, os.FileMode) (*os.File, error)
	stat       func(string) (os.FileInfo, error)
	remove     func(string) error
}

func systemOps() ops {
	return ops{
		readFile:   os.ReadFile,
		mkdirAll:   os.MkdirAll,
		createTemp: os.CreateTemp,
		syncFile:   func(f *os.File) error { return f.Sync() },
		rename:     os.Rename,
		syncDir:    syncDir,
		openLock: func(name string, perm os.FileMode) (*os.File, error) {
			return os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		},
		stat:   os.Stat,
		remove: os.Remove,
	}
}

// syncDir makes the directory's own entry changes durable: a renamed record is
// committed by the directory sync, not by the rename.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	closeErr := d.Close()
	if err != nil {
		return err
	}
	return closeErr
}
