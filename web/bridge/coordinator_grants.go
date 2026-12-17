package bridge

// coordinator_grants.go is the private, durable state of the daemon-to-daemon
// assignment interface: the grants a destination issued, the receipts it holds
// for the assignments an origin owns, and the credentials it holds as an origin.
//
// It follows the coordinator store's shape — one JSON document under the
// daemon's state directory, written atomically through a fsynced temporary file
// renamed into place, 0600 inside a 0700 directory — because it holds a
// credential in each direction: a grant's token hash (a destination) and a
// grant's token (an origin). Neither is ever on the wire after it is issued, and
// neither is ever logged.
//
// The document is private for the same reason the trust store and the client
// records are: a readable file must not yield working authority. A document this
// build cannot read is unavailable, never empty — an empty grant set would
// quietly refuse every peer, and an empty receipt set would let a retried
// submission start a second worker.

import (
	"crypto/sha256"
	"crypto/subtle"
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

	"marshal/web/bridge/contract"
)

const (
	// coordinatorPeerStateSubpath is where the peer half of the coordinator
	// keeps its state, under the daemon's state directory: a sibling of the
	// coordinator store, the factory journal and the host identity pins.
	coordinatorPeerStateSubpath = "coordinator/peers/v1"
	// coordinatorPeerDocumentName is the store's one document.
	coordinatorPeerDocumentName = "peers.json"
	// coordinatorPeerVersion is the document's format. A document written by a
	// newer build is refused rather than guessed at, and one written before a
	// kind of record existed loads with none of it.
	coordinatorPeerVersion = 1
	// coordinatorPeerDocumentLimit bounds the document this build will read, and
	// is the bound a mutation is refused at: a document this build could not read
	// back is never written, so a full store keeps serving what it has.
	coordinatorPeerDocumentLimit = 4 << 20
	// coordinatorPeerInstructionLimit bounds what one peer assignment may carry.
	// A receipt is rewritten whole on every observation, so one unbounded
	// instruction would make each rewrite cost whatever the origin chose to send.
	coordinatorPeerInstructionLimit = coordinatorInstructionLimit
	// coordinatorPeerIDLimit bounds the identities a peer names. They are stored,
	// compared and echoed in a refusal, so they are short, printable and
	// space-free.
	coordinatorPeerIDLimit  = coordinatorRequestIDLimit
	coordinatorPeerFileMode = coordinatorFileMode
	coordinatorPeerDirMode  = coordinatorDirMode
)

// The peer store's own refusals. Each maps onto one status in the transport, and
// none of them is ever reported as a successful receipt.
var (
	// errCoordinatorPeerNoGrant is a request whose credential names no live grant
	// for the origin, the project and the destination it asks about. It is one
	// opaque refusal: it never says which of the three was wrong.
	errCoordinatorPeerNoGrant = errors.New("bridge: no live coordinator grant for that origin and project")
	// errCoordinatorPeerWrongHost is a request addressed to a daemon that is not
	// the one it names.
	errCoordinatorPeerWrongHost = errors.New("bridge: that assignment names another daemon")
	// errCoordinatorPeerNoCredential is an origin that holds no credential for
	// the destination and project its assignment names.
	errCoordinatorPeerNoCredential = errors.New("bridge: no credential for that destination and project")
)

// coordinatorPeerGrantRecord is one issued grant as the store holds it: the
// grant, and the SHA-256 of the credential the origin was given.
//
// The hash is here rather than on the grant because it is the store's private
// half: the wire type is what an operator's surface reads, and it never carries
// anything a credential could be recognised by.
type coordinatorPeerGrantRecord struct {
	Grant contract.CoordinatorPeerGrant `json:"grant"`
	// TokenHash is the hash of the credential; the credential itself is shown
	// once, when the grant is issued, and stored only by the origin.
	TokenHash string `json:"tokenHash"`
	// RevokedAt is when the destination's owner revoked the grant, which the
	// release pass after the checkout grace measures from. A grant revoked
	// before it was recorded carries none.
	RevokedAt time.Time `json:"revokedAt,omitempty"`
}

// coordinatorPeerReceiptRecord is one owned assignment as the destination holds
// it: the origin's identities, the fingerprint of the payload they first named,
// and the receipt itself.
//
// The fingerprint is what makes a repeated request one assignment. The receipt is
// written before the assignment has any side effect, so a submission that dies
// halfway is answered by the receipt it left rather than by a second worker; the
// Prompted flag is written before an instruction is handed over, so a resume
// never sends one twice.
type coordinatorPeerReceiptRecord struct {
	Receipt     contract.CoordinatorPeerReceipt `json:"receipt"`
	Fingerprint string                          `json:"fingerprint"`
	// Prompted records that the assignment's instruction reached its target. It
	// is written before the delivery, so the one hand-off happens once however
	// many times the request is repeated.
	Prompted bool `json:"prompted,omitempty"`
	// IntakeExpiresAt is when the pending submission this assignment stored
	// lapses, so a submission that disappeared before then reads as withdrawn
	// rather than as expired.
	IntakeExpiresAt time.Time `json:"intakeExpiresAt,omitempty"`
	// ObservedDigest is the shape of the newest observed result. ResultRevision
	// advances only when this changes, so a quiet worker reads differently from a
	// receipt nobody has looked at.
	ObservedDigest string `json:"observedDigest,omitempty"`
	// Instruction is what the origin asked for. It is kept here rather than only
	// in the receipt so a resume after this daemon restarted can still start the
	// worker it recorded — the wire receipt is the origin's view, and this is what
	// the destination needs to act.
	Instruction string `json:"instruction,omitempty"`
	// Steer records that the assignment asks a linked thread to take on the
	// instruction. It is persisted so a resumed dispatch completes the delivery
	// the grant already admitted.
	Steer bool `json:"steer,omitempty"`
}

// coordinatorPeerCredentialRecord is one credential this daemon holds as an
// origin: the destination it belongs to, the project it covers, and the token to
// present there.
type coordinatorPeerCredentialRecord struct {
	Host      string    `json:"host"`
	ProjectID string    `json:"projectId"`
	Token     string    `json:"token"`
	CreatedAt time.Time `json:"createdAt"`
}

// coordinatorPeerDocument is the store's file.
type coordinatorPeerDocument struct {
	Version     int                               `json:"version"`
	Grants      []coordinatorPeerGrantRecord      `json:"grants,omitempty"`
	Receipts    []coordinatorPeerReceiptRecord    `json:"receipts,omitempty"`
	Credentials []coordinatorPeerCredentialRecord `json:"credentials,omitempty"`
}

// coordinatorPeerStore owns the peer state on disk. Every mutation is serialized
// under one mutex and is durable before it is observable in memory.
type coordinatorPeerStore struct {
	dir  string
	path string
	now  func() time.Time

	mu          sync.Mutex
	grants      map[string]coordinatorPeerGrantRecord      // grant id -> grant
	receipts    map[string]coordinatorPeerReceiptRecord    // key -> receipt
	credentials map[string]coordinatorPeerCredentialRecord // key -> credential
	closed      bool
}

// openCoordinatorPeerStore opens or creates the store in dir. A missing
// directory and a missing document are an empty store; a document this build
// cannot read is unavailable at every later call, never silently replaced.
func openCoordinatorPeerStore(dir string, now func() time.Time) (*coordinatorPeerStore, error) {
	if now == nil {
		now = time.Now
	}
	s := &coordinatorPeerStore{
		dir:         dir,
		path:        filepath.Join(dir, coordinatorPeerDocumentName),
		now:         now,
		grants:      map[string]coordinatorPeerGrantRecord{},
		receipts:    map[string]coordinatorPeerReceiptRecord{},
		credentials: map[string]coordinatorPeerCredentialRecord{},
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read coordinator peers: %v", ErrCoordinatorUnavailable, err)
	}
	if len(data) > coordinatorPeerDocumentLimit {
		return nil, fmt.Errorf("%w: coordinator peer document exceeds %d bytes", ErrCoordinatorUnavailable, coordinatorPeerDocumentLimit)
	}
	var doc coordinatorPeerDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: decode coordinator peers: %v", ErrCoordinatorUnavailable, err)
	}
	if doc.Version > coordinatorPeerVersion {
		return nil, fmt.Errorf("%w: coordinator peer document version %d is newer than %d", ErrCoordinatorUnavailable, doc.Version, coordinatorPeerVersion)
	}
	if doc.Version < 1 {
		return s, nil
	}
	for _, rec := range doc.Grants {
		if rec.Grant.ID == "" || rec.Grant.Host == "" || rec.Grant.Origin == "" || rec.Grant.ProjectID == "" {
			return nil, fmt.Errorf("%w: coordinator peer grant with no identity", ErrCoordinatorUnavailable)
		}
		if _, dup := s.grants[rec.Grant.ID]; dup {
			return nil, fmt.Errorf("%w: coordinator peer grant %s appears twice", ErrCoordinatorUnavailable, rec.Grant.ID)
		}
		s.grants[rec.Grant.ID] = rec
	}
	for _, rec := range doc.Receipts {
		key, err := coordinatorPeerKey(rec.Receipt.Origin, rec.Receipt.TaskID, rec.Receipt.AssignmentID)
		if err != nil {
			return nil, fmt.Errorf("%w: coordinator peer receipt with no identity", ErrCoordinatorUnavailable)
		}
		if _, dup := s.receipts[key]; dup {
			return nil, fmt.Errorf("%w: coordinator peer receipt %s appears twice", ErrCoordinatorUnavailable, key)
		}
		s.receipts[key] = rec
	}
	for _, rec := range doc.Credentials {
		key, err := coordinatorPeerCredentialKey(rec.Host, rec.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("%w: coordinator peer credential with no identity", ErrCoordinatorUnavailable)
		}
		if _, dup := s.credentials[key]; dup {
			return nil, fmt.Errorf("%w: coordinator peer credential %s appears twice", ErrCoordinatorUnavailable, key)
		}
		s.credentials[key] = rec
	}
	return s, nil
}

// Close is idempotent. The store holds no open file, so this only marks it
// unreadable; what is already durable stays on disk.
func (s *coordinatorPeerStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

func (s *coordinatorPeerStore) writable() error {
	if s == nil || s.closed {
		return ErrCoordinatorUnavailable
	}
	return nil
}

// coordinatorPeerKey is one owned assignment's key: the origin instance, the
// origin's task identity, and its assignment identity.
//
// The origin is part of the key on purpose: two homes may reuse one task ID and
// one assignment ID, and each of them is a different assignment on this
// destination, with its own receipt and its own worker.
func coordinatorPeerKey(origin, taskID, assignmentID string) (string, error) {
	origin = strings.TrimSpace(origin)
	taskID = strings.TrimSpace(taskID)
	assignmentID = strings.TrimSpace(assignmentID)
	for _, field := range []string{origin, taskID, assignmentID} {
		if !validCoordinatorRequestID(field) || len(field) > coordinatorPeerIDLimit {
			return "", fmt.Errorf("%w: a peer assignment needs an origin, a task and an assignment identity", ErrCoordinatorInput)
		}
	}
	return strings.Join([]string{origin, taskID, assignmentID}, "\x00"), nil
}

// coordinatorPeerCredentialKey is one origin credential's key: the destination
// instance and the project on it a grant covers.
func coordinatorPeerCredentialKey(host, projectID string) (string, error) {
	host = strings.TrimSpace(host)
	projectID = strings.TrimSpace(projectID)
	for _, field := range []string{host, projectID} {
		if !validCoordinatorRequestID(field) || len(field) > coordinatorPeerIDLimit {
			return "", fmt.Errorf("%w: a credential needs a host and a project identity", ErrCoordinatorInput)
		}
	}
	return host + "\x00" + projectID, nil
}

// coordinatorPeerFingerprint is the canonical identity of one peer assignment's
// content. The key is (origin, task, assignment); this is what that key must have
// been used for, so a request that reuses it with different content is refused
// rather than silently accepted as the first one.
func coordinatorPeerFingerprint(req contract.CoordinatorPeerAssignment) string {
	payload, _ := json.Marshal(struct {
		ProjectID    string                                     `json:"projectId"`
		Instruction  string                                     `json:"instruction,omitempty"`
		Relationship contract.CoordinatorAssignmentRelationship `json:"relationship"`
		ThreadID     string                                     `json:"threadId,omitempty"`
		Steer        bool                                       `json:"steer,omitempty"`
	}{req.ProjectID, req.Instruction, req.Relationship, req.ThreadID, req.Steer})
	return coordinatorDigestBytes(payload)
}

// IssueGrant mints one grant for an origin over one project and returns it with
// the credential the origin stores. The credential is shown once: only its hash
// is kept.
func (s *coordinatorPeerStore) IssueGrant(host string, req contract.CoordinatorPeerGrantRequest) (contract.CoordinatorPeerGrant, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return contract.CoordinatorPeerGrant{}, "", err
	}
	host = strings.TrimSpace(host)
	origin := strings.TrimSpace(req.Origin)
	projectID := strings.TrimSpace(req.ProjectID)
	for _, field := range []string{host, origin, projectID} {
		if !validCoordinatorRequestID(field) || len(field) > coordinatorPeerIDLimit {
			return contract.CoordinatorPeerGrant{}, "", fmt.Errorf("%w: a grant needs a host, an origin and a project", ErrCoordinatorInput)
		}
	}
	switch req.ApprovalAuthority {
	case contract.ApprovalAuthorityNone, contract.ApprovalAuthorityUserDirected, contract.ApprovalAuthorityStanding:
	default:
		return contract.CoordinatorPeerGrant{}, "", fmt.Errorf("%w: a grant names the approval authority it carries", ErrCoordinatorInput)
	}
	plain, hash, err := NewClientToken()
	if err != nil {
		return contract.CoordinatorPeerGrant{}, "", err
	}
	id, err := coordinatorRandomID()
	if err != nil {
		return contract.CoordinatorPeerGrant{}, "", err
	}
	grant := contract.CoordinatorPeerGrant{
		ID:                id,
		Host:              host,
		Origin:            origin,
		ProjectID:         projectID,
		CreateWorker:      req.CreateWorker,
		LinkThread:        req.LinkThread,
		SteerThread:       req.SteerThread,
		FactoryWorker:     req.FactoryWorker,
		ApprovalAuthority: req.ApprovalAuthority,
		CreatedAt:         s.now().UTC(),
	}
	rec := coordinatorPeerGrantRecord{Grant: grant, TokenHash: hash}
	// Write first, then publish: a grant that could not be made durable is never
	// reported as one that was.
	if err := s.persistLocked(func(doc *coordinatorPeerDocument) bool {
		doc.Grants = append(doc.Grants, rec)
		return true
	}); err != nil {
		return contract.CoordinatorPeerGrant{}, "", err
	}
	s.grants[grant.ID] = rec
	// The credential is the caller's one sight of it; nothing else ever holds it.
	return grant, plain, nil
}

// Grants returns every grant this daemon issued, oldest first, without their
// credential hashes.
func (s *coordinatorPeerStore) Grants() ([]contract.CoordinatorPeerGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s == nil || s.closed {
		return nil, ErrCoordinatorUnavailable
	}
	out := make([]contract.CoordinatorPeerGrant, 0, len(s.grants))
	for _, rec := range s.grants {
		out = append(out, rec.Grant)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// RevokeGrant revokes one grant, reporting whether there was one to revoke. A
// revoked grant admits no new dispatch and no detail read: the check is made on
// every request, so revocation needs no invalidation anywhere.
func (s *coordinatorPeerStore) RevokeGrant(id string) (contract.CoordinatorPeerGrant, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return contract.CoordinatorPeerGrant{}, false, err
	}
	rec, held := s.grants[id]
	if !held {
		return contract.CoordinatorPeerGrant{}, false, nil
	}
	if !rec.Grant.Revoked {
		rec.Grant.Revoked = true
		rec.RevokedAt = s.now().UTC()
		if err := s.persistLocked(func(doc *coordinatorPeerDocument) bool {
			for n := range doc.Grants {
				if doc.Grants[n].Grant.ID == id {
					doc.Grants[n] = rec
					return true
				}
			}
			return false
		}); err != nil {
			return contract.CoordinatorPeerGrant{}, false, err
		}
		s.grants[id] = rec
	}
	return rec.Grant, true, nil
}

// RevokedAt answers when one grant was revoked, or the zero time when it was
// not revoked (or was revoked before its time was recorded).
func (s *coordinatorPeerStore) RevokedAt(id string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return time.Time{}
	}
	rec, held := s.grants[id]
	if !held || !rec.Grant.Revoked {
		return time.Time{}
	}
	return rec.RevokedAt
}

// Grant resolves the live grant one credentialed credential names, without saying
// anything about what it is used for. It is how a detail read — one receipt the
// grant's origin already owns — is authenticated, and it never admits a revoked
// grant.
func (s *coordinatorPeerStore) Grant(presented string) (contract.CoordinatorPeerGrant, error) {
	if s == nil || strings.TrimSpace(presented) == "" {
		return contract.CoordinatorPeerGrant{}, errCoordinatorPeerNoGrant
	}
	want := []byte(HashToken(strings.TrimSpace(presented)))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return contract.CoordinatorPeerGrant{}, ErrCoordinatorUnavailable
	}
	var (
		found   contract.CoordinatorPeerGrant
		matched int
	)
	for _, rec := range s.grants {
		if subtle.ConstantTimeCompare([]byte(rec.TokenHash), want) == 1 {
			found = rec.Grant
			matched++
		}
	}
	if matched != 1 || found.Revoked {
		return contract.CoordinatorPeerGrant{}, errCoordinatorPeerNoGrant
	}
	return found, nil
}

// Authorize resolves the live grant one presented credential names, for one
// destination and one project.
//
// A claimed origin string alone carries no grant: the credential is the only
// thing that admits a peer request, and the grant's own origin and project must
// be the ones the request names. A revoked grant admits nothing, so revoking a
// project grant prevents new dispatch and unauthorized detail reads without any
// bookkeeping.
func (s *coordinatorPeerStore) Authorize(host, presented, origin, projectID string) (contract.CoordinatorPeerGrant, error) {
	found, err := s.Grant(presented)
	if err != nil {
		return contract.CoordinatorPeerGrant{}, err
	}
	if found.Host != strings.TrimSpace(host) ||
		found.Origin != strings.TrimSpace(origin) || found.ProjectID != strings.TrimSpace(projectID) {
		return contract.CoordinatorPeerGrant{}, errCoordinatorPeerNoGrant
	}
	return found, nil
}

// AuthorizeFactory resolves the live grant one presented credential names, for
// one destination and one project, and requires the FactoryWorker authority
// (multi-host factory design H4). The authority is independent of the three
// assignment authorities: a grant that carries CreateWorker, LinkThread or
// SteerThread alone admits no factory work, and one that carries FactoryWorker
// alone admits nothing of the assignment interface. The refusal is the same
// opaque refusal as a missing grant, so it never says which authority was
// missing.
func (s *coordinatorPeerStore) AuthorizeFactory(host, presented, origin, projectID string) (contract.CoordinatorPeerGrant, error) {
	grant, err := s.Authorize(host, presented, origin, projectID)
	if err != nil {
		return contract.CoordinatorPeerGrant{}, err
	}
	if !grant.FactoryWorker {
		return contract.CoordinatorPeerGrant{}, errCoordinatorPeerNoGrant
	}
	return grant, nil
}

// Receipt returns one owned assignment's receipt as the store holds it.
func (s *coordinatorPeerStore) Receipt(origin, taskID, assignmentID string) (coordinatorPeerReceiptRecord, bool, error) {
	key, err := coordinatorPeerKey(origin, taskID, assignmentID)
	if err != nil {
		return coordinatorPeerReceiptRecord{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s == nil || s.closed {
		return coordinatorPeerReceiptRecord{}, false, ErrCoordinatorUnavailable
	}
	rec, held := s.receipts[key]
	return rec, held, nil
}

// BeginReceipt persists one owned assignment's receipt before it has any side
// effect, and reports whether this call created it.
//
// A key that already has a receipt is the same assignment: the same fingerprint
// answers the receipt the first request wrote — the same status and the same
// worker — and a different one is a conflict, because the key would then name two
// different pieces of work.
func (s *coordinatorPeerStore) BeginReceipt(rec coordinatorPeerReceiptRecord, fingerprint string) (coordinatorPeerReceiptRecord, bool, error) {
	key, err := coordinatorPeerKey(rec.Receipt.Origin, rec.Receipt.TaskID, rec.Receipt.AssignmentID)
	if err != nil {
		return coordinatorPeerReceiptRecord{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return coordinatorPeerReceiptRecord{}, false, err
	}
	if existing, held := s.receipts[key]; held {
		if existing.Fingerprint != fingerprint {
			return existing, false, ErrCoordinatorConflict
		}
		return existing, false, nil
	}
	rec.Fingerprint = fingerprint
	if err := s.persistLocked(func(doc *coordinatorPeerDocument) bool {
		doc.Receipts = append(doc.Receipts, rec)
		return true
	}); err != nil {
		return coordinatorPeerReceiptRecord{}, false, err
	}
	s.receipts[key] = rec
	return rec, true, nil
}

// UpdateReceipt applies mutate to one owned assignment's receipt and writes it
// atomically. mutate reports whether it changed anything, so an observation that
// learned nothing new costs no disk write.
func (s *coordinatorPeerStore) UpdateReceipt(origin, taskID, assignmentID string, mutate func(*coordinatorPeerReceiptRecord) bool) (coordinatorPeerReceiptRecord, error) {
	key, err := coordinatorPeerKey(origin, taskID, assignmentID)
	if err != nil {
		return coordinatorPeerReceiptRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return coordinatorPeerReceiptRecord{}, err
	}
	rec, held := s.receipts[key]
	if !held {
		return coordinatorPeerReceiptRecord{}, ErrCoordinatorNotFound
	}
	previous := rec
	if mutate != nil && !mutate(&rec) {
		return previous, nil
	}
	rec.Receipt.UpdatedAt = s.now().UTC()
	if err := s.persistLocked(func(doc *coordinatorPeerDocument) bool {
		for n := range doc.Receipts {
			if sameReceipt(doc.Receipts[n].Receipt, origin, taskID, assignmentID) {
				doc.Receipts[n] = rec
				return true
			}
		}
		doc.Receipts = append(doc.Receipts, rec)
		return true
	}); err != nil {
		return previous, err
	}
	s.receipts[key] = rec
	return rec, nil
}

// sameReceipt reports whether one stored receipt is the key's.
func sameReceipt(rec contract.CoordinatorPeerReceipt, origin, taskID, assignmentID string) bool {
	return rec.Origin == origin && rec.TaskID == taskID && rec.AssignmentID == assignmentID
}

// PutCredential records one destination-issued credential this daemon holds as an
// origin, replacing whatever it held for the same destination and project. Only a
// destination and a project are stored with it: the token is the authority, and
// the store is private.
func (s *coordinatorPeerStore) PutCredential(host, projectID, token string) (contract.CoordinatorPeerCredential, error) {
	key, err := coordinatorPeerCredentialKey(host, projectID)
	if err != nil {
		return contract.CoordinatorPeerCredential{}, err
	}
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 256 {
		return contract.CoordinatorPeerCredential{}, fmt.Errorf("%w: a credential is a non-empty token", ErrCoordinatorInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return contract.CoordinatorPeerCredential{}, err
	}
	rec := coordinatorPeerCredentialRecord{
		Host:      strings.TrimSpace(host),
		ProjectID: strings.TrimSpace(projectID),
		Token:     token,
		CreatedAt: s.now().UTC(),
	}
	if previous, held := s.credentials[key]; held {
		// Re-recording a credential for the same destination and project replaces
		// it and keeps the first record's creation time, so the surface shows when
		// this origin was first granted rather than when it was last copied.
		rec.CreatedAt = previous.CreatedAt
	}
	if err := s.persistLocked(func(doc *coordinatorPeerDocument) bool {
		for n := range doc.Credentials {
			if doc.Credentials[n].Host == rec.Host && doc.Credentials[n].ProjectID == rec.ProjectID {
				doc.Credentials[n] = rec
				return true
			}
		}
		doc.Credentials = append(doc.Credentials, rec)
		return true
	}); err != nil {
		return contract.CoordinatorPeerCredential{}, err
	}
	s.credentials[key] = rec
	return contract.CoordinatorPeerCredential{Host: rec.Host, ProjectID: rec.ProjectID, CreatedAt: rec.CreatedAt}, nil
}

// Credential returns the credential this daemon holds for one destination and
// project.
func (s *coordinatorPeerStore) Credential(host, projectID string) (coordinatorPeerCredentialRecord, bool) {
	if s == nil {
		return coordinatorPeerCredentialRecord{}, false
	}
	key, err := coordinatorPeerCredentialKey(host, projectID)
	if err != nil {
		return coordinatorPeerCredentialRecord{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return coordinatorPeerCredentialRecord{}, false
	}
	rec, held := s.credentials[key]
	return rec, held
}

// Credentials returns every credential this daemon holds, without the tokens.
func (s *coordinatorPeerStore) Credentials() ([]contract.CoordinatorPeerCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s == nil || s.closed {
		return nil, ErrCoordinatorUnavailable
	}
	out := make([]contract.CoordinatorPeerCredential, 0, len(s.credentials))
	for _, rec := range s.credentials {
		out = append(out, contract.CoordinatorPeerCredential{Host: rec.Host, ProjectID: rec.ProjectID, CreatedAt: rec.CreatedAt})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		return out[i].ProjectID < out[j].ProjectID
	})
	return out, nil
}

// DeleteCredential forgets one credential, reporting whether there was one. It is
// how a revoked grant is removed on the origin's side: a dispatch to that
// destination then fails before it is sent.
func (s *coordinatorPeerStore) DeleteCredential(host, projectID string) (bool, error) {
	key, err := coordinatorPeerCredentialKey(host, projectID)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return false, err
	}
	if _, held := s.credentials[key]; !held {
		return false, nil
	}
	if err := s.persistLocked(func(doc *coordinatorPeerDocument) bool {
		kept := doc.Credentials[:0]
		for _, rec := range doc.Credentials {
			if rec.Host == strings.TrimSpace(host) && rec.ProjectID == strings.TrimSpace(projectID) {
				continue
			}
			kept = append(kept, rec)
		}
		doc.Credentials = kept
		return true
	}); err != nil {
		return false, err
	}
	delete(s.credentials, key)
	return true, nil
}

// persistLocked writes the document with mutate applied, atomically.
func (s *coordinatorPeerStore) persistLocked(mutate func(doc *coordinatorPeerDocument) bool) error {
	doc := coordinatorPeerDocument{
		Version:     coordinatorPeerVersion,
		Grants:      make([]coordinatorPeerGrantRecord, 0, len(s.grants)+1),
		Receipts:    make([]coordinatorPeerReceiptRecord, 0, len(s.receipts)+1),
		Credentials: make([]coordinatorPeerCredentialRecord, 0, len(s.credentials)+1),
	}
	for _, rec := range s.grants {
		doc.Grants = append(doc.Grants, rec)
	}
	sort.Slice(doc.Grants, func(i, j int) bool { return doc.Grants[i].Grant.ID < doc.Grants[j].Grant.ID })
	for _, rec := range s.receipts {
		doc.Receipts = append(doc.Receipts, rec)
	}
	sort.Slice(doc.Receipts, func(i, j int) bool {
		a, b := doc.Receipts[i].Receipt, doc.Receipts[j].Receipt
		return a.Origin+"\x00"+a.TaskID+"\x00"+a.AssignmentID < b.Origin+"\x00"+b.TaskID+"\x00"+b.AssignmentID
	})
	for _, rec := range s.credentials {
		doc.Credentials = append(doc.Credentials, rec)
	}
	sort.Slice(doc.Credentials, func(i, j int) bool {
		return doc.Credentials[i].Host+"\x00"+doc.Credentials[i].ProjectID <
			doc.Credentials[j].Host+"\x00"+doc.Credentials[j].ProjectID
	})
	if !mutate(&doc) {
		return nil
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("%w: encode coordinator peers: %v", ErrCoordinatorUnavailable, err)
	}
	if len(data) > coordinatorPeerDocumentLimit {
		// Refuse the mutation rather than write a document this build could no
		// longer read: the store keeps serving what it has.
		return ErrCoordinatorTooLarge
	}
	if err := os.MkdirAll(s.dir, coordinatorPeerDirMode); err != nil {
		return fmt.Errorf("%w: create coordinator peer directory: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(s.path, data)
}

// coordinatorDigestBytes is the lowercase hex SHA-256 of payload, which is what a
// peer assignment's fingerprint is compared by.
func coordinatorDigestBytes(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
