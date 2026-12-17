package bridge

// receipts.go records ordinary sends — a prompt or a steer — under the
// caller's own request ID, and answers for them afterwards.
//
// Before this file, a prompt was checked for a turn in flight, acknowledged
// and dispatched, and nothing durable said which of those happened: a lost
// answer left the caller unable to tell a started turn from one that never
// ran, and two devices pressing Send on one idle session could both get an
// acknowledgement and both dispatch. A receipt is the durable record that
// makes those questions answerable. It is written before the acknowledgement
// and before the hand-off to the runtime, and each state it records means
// something the bridge can prove:
//
//   accepted    recorded here; not yet handed to the runtime
//   dispatched  the hand-off was recorded, so the runtime was (or was about
//               to be) given it, and the outcome is not in yet
//   completed   the runtime finished it, with the stop reason where it has one
//   refused     the runtime answered and declined, so nothing was applied
//   unknown     the bridge cannot prove what became of it
//
// The dispatch mark is written *before* the runtime call, and it is durable
// (the write is fsynced and renamed into place). That ordering is the whole
// point: a record still at accepted after a restart proves nothing was ever
// dispatched, so the same request ID may be resumed safely, while a record at
// dispatched proves the bridge committed to the hand-off but not what the
// agent did with it, which is reported as unknown rather than retried blind.
//
// Admission is serialized with the registry's own turn ownership. A prompt
// reserves the session's turn while it holds its admission, so two callers
// racing one idle session produce one accepted send and one conflict, and
// never two turns. A steer claims no turn — it aims at the one already
// running — but it is recorded all the same, so a steer whose turn ended
// before the agent saw it answers that it was refused instead of vanishing.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// sendReceiptsSubpath is where admitted sends live, under the daemon's
	// private state directory: a sibling of the coordinator store and the
	// factory journal, and private for the same reason — a receipt names what
	// the operator sent, so a world-readable file would leak it.
	sendReceiptsSubpath = "sends"
	// sendReceiptsName is the receipts document.
	sendReceiptsName = "receipts.json"
	// sendReceiptsVersion is the document's format. A document written by a
	// newer build is refused rather than guessed at.
	sendReceiptsVersion = 1
	// sendReceiptsKeep bounds the document. Receipts answer a lost answer,
	// which is a question asked within minutes; a bridge that has recorded
	// thousands of sends can drop the oldest finished ones without lying about
	// anything a caller is still asking.
	sendReceiptsKeep = 512

	// runtimePrompt and runtimeSteer name the runtime operations a recorded
	// send becomes, where the bridge can name one.
	runtimePrompt = "session/prompt"
	runtimeSteer  = "session/steer"

	// The codes a refused send answers with, so a caller tells them apart
	// without parsing prose.
	sendCodeConflict     = "send_request_conflict"
	sendCodeTurnInFlight = "turn_in_flight"
	sendCodeRefused      = "send_refused"
	sendCodeUnknown      = "send_outcome_unknown"
	sendCodeNoReceipt    = "no_send_receipt"

	// sendSurfacePrompt names the operation one prompt starts, for the drain
	// account: a turn of its own, which a client submitted. It is the surface
	// the typed refusal names, so an operator reading it can tell which launch
	// the drain held.
	sendSurfacePrompt = "prompt"
)

// errSendRequestConflict is one request ID reused for different text. It is a
// definite refusal — nothing was sent — so the caller may edit the draft and
// retry under a new ID.
var errSendRequestConflict = errors.New("bridge: this request id was already admitted with different text")

// errTurnInFlight is a prompt the session's turn cannot take because a turn
// already owns it.
var errTurnInFlight = errors.New("bridge: turn already in flight")

// sendRecord is one admitted send as the bridge keeps it: the receipt a caller
// sees, plus the epoch that recorded it. The epoch is private: it is how a
// send recorded by a process that died before dispatching is told from one
// this process is dispatching right now.
type sendRecord struct {
	contract.SendReceipt
	// Epoch is the admission that last wrote this record. A record left at
	// accepted by another epoch is resumable; one this epoch wrote is in
	// flight.
	Epoch string `json:"epoch,omitempty"`
}

// sendKey identifies one send. The operation is part of it because a prompt
// and a steer may legitimately share a request ID, and neither may answer for
// the other.
type sendKey struct {
	SessionID string
	Operation contract.SendOperation
	RequestID string
}

func (k sendKey) String() string {
	return k.SessionID + "\x00" + string(k.Operation) + "\x00" + k.RequestID
}

// sendDocument is the receipts file.
type sendDocument struct {
	Version int          `json:"version"`
	Records []sendRecord `json:"records"`
}

// sendReceipts is the durable record of admitted sends. It is safe for
// concurrent use.
type sendReceipts struct {
	mu      sync.Mutex
	dir     string // "" keeps receipts in memory only
	records map[sendKey]sendRecord
	order   []sendKey // admission order, oldest first, for the bound
	epoch   string    // this process's admission identity
	loaded  bool
	loadErr error

	// locksMu guards locks, the per-session admission mutexes.
	locksMu sync.Mutex
	locks   map[string]*sync.Mutex

	// now is the clock receipts are stamped with.
	now func() time.Time
}

// newSendReceipts is the store kept in dir, or in memory only when dir is
// empty. A bridge with no durable state keeps receipts for the life of the
// process and advertises no receipt capability, because it cannot answer for
// a send across a restart.
func newSendReceipts(dir string) *sendReceipts {
	return &sendReceipts{
		dir:     dir,
		records: map[sendKey]sendRecord{},
		epoch:   newAdmissionEpoch(),
		locks:   map[string]*sync.Mutex{},
		now:     func() time.Time { return time.Now().UTC() },
	}
}

// durable reports whether receipts survive a restart.
func (r *sendReceipts) durable() bool { return r != nil && r.dir != "" }

// receiptStore is the server's record of admitted sends. NewServer builds it
// with the fleet's state directory; a server a test seam assembled by hand
// gets one in memory on first use, so a route never has to check for nothing.
func (s *Server) receiptStore() *sendReceipts {
	if s.receipts == nil {
		s.receiptsOnce.Do(func() { s.receipts = newSendReceipts("") })
	}
	return s.receipts
}

// newAdmissionEpoch names one admission identity: a value no other process of
// this daemon will use, so a record loaded from disk is always another
// epoch's.
func newAdmissionEpoch() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// lockSession returns the release of one session's admission lock. Admission
// holds it across the turn reservation, the receipt write and the dispatch
// start, so two callers of one session admit in turn and the second sees what
// the first recorded.
//
// Entries are kept for the process lifetime: admissions are bounded by the
// sessions the daemon knows, and dropping a lock a waiter still holds would
// let a second admission run beside the first.
func (r *sendReceipts) lockSession(sessionID string) func() {
	r.locksMu.Lock()
	lock, ok := r.locks[sessionID]
	if !ok {
		lock = &sync.Mutex{}
		r.locks[sessionID] = lock
	}
	r.locksMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// lookup returns the receipt one send was recorded under.
func (r *sendReceipts) lookup(sessionID string, op contract.SendOperation, requestID string) (contract.SendReceipt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadLocked()
	rec, ok := r.records[sendKey{SessionID: sessionID, Operation: op, RequestID: requestID}]
	return rec.SendReceipt, ok
}

// admit records a send under its request ID, or answers the record it already
// has. The second result is whether this call created the record: false means
// the ID was already admitted, and the caller must not dispatch again.
//
// One ID with different text is errSendRequestConflict, whatever state the
// first send reached, because the ID would otherwise mean two things.
func (r *sendReceipts) admit(sessionID string, op contract.SendOperation, requestID, fingerprint string, actor *Actor) (sendRecord, bool, error) {
	if sessionID == "" || requestID == "" {
		return sendRecord{}, false, errors.New("bridge: a send receipt needs a session and a request id")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadLocked()
	if r.loadErr != nil {
		return sendRecord{}, false, r.loadErr
	}
	key := sendKey{SessionID: sessionID, Operation: op, RequestID: requestID}
	if existing, ok := r.records[key]; ok {
		if existing.Fingerprint != fingerprint {
			return existing, false, fmt.Errorf("%w: %s", errSendRequestConflict, requestID)
		}
		return existing, false, nil
	}
	at := r.now()
	rec := sendRecord{
		SendReceipt: contract.SendReceipt{
			SessionID:   sessionID,
			Operation:   op,
			RequestID:   requestID,
			Fingerprint: fingerprint,
			State:       contract.SendAccepted,
			AcceptedAt:  at.UnixMilli(),
			UpdatedAt:   at.UnixMilli(),
			Actor:       actor,
		},
		Epoch: r.epoch,
	}
	r.records[key] = rec
	r.order = append(r.order, key)
	r.trimLocked()
	if err := r.saveLocked(); err != nil {
		delete(r.records, key)
		r.order = r.order[:len(r.order)-1]
		return sendRecord{}, false, err
	}
	return rec, true, nil
}

// mark moves one recorded send to state, recording what the bridge or the
// runtime said about it. The write is durable before it returns, so the state
// a later process reads is the state this one proved.
func (r *sendReceipts) mark(sessionID string, op contract.SendOperation, requestID string, state contract.SendReceiptState, reason, stopReason, runtime string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadLocked()
	key := sendKey{SessionID: sessionID, Operation: op, RequestID: requestID}
	rec, ok := r.records[key]
	if !ok {
		return fmt.Errorf("bridge: no send receipt for %s", requestID)
	}
	previous := rec
	rec.State = state
	rec.Reason = reason
	rec.StopReason = stopReason
	rec.Runtime = runtime
	rec.UpdatedAt = r.now().UnixMilli()
	rec.Epoch = r.epoch
	r.records[key] = rec
	if err := r.saveLocked(); err != nil {
		r.records[key] = previous
		return err
	}
	return nil
}

// release forgets a send whose admission was refused before anything was
// recorded against it — a turn already in flight, a session that vanished — so
// the caller may reuse the ID for different text. Nothing was dispatched, so
// there is nothing to answer for.
func (r *sendReceipts) release(sessionID string, op contract.SendOperation, requestID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadLocked()
	key := sendKey{SessionID: sessionID, Operation: op, RequestID: requestID}
	if _, ok := r.records[key]; !ok {
		return
	}
	delete(r.records, key)
	for i, k := range r.order {
		if k == key {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	if err := r.saveLocked(); err != nil {
		slog.Default().Warn("webbridge: dropping a released send failed", "requestId", requestID, "err", err)
	}
}

// trimLocked bounds the document, dropping the oldest finished sends first: an
// unresolved one is what a caller may still be asking about.
func (r *sendReceipts) trimLocked() {
	if len(r.order) <= sendReceiptsKeep {
		return
	}
	drop := len(r.order) - sendReceiptsKeep
	kept := make([]sendKey, 0, len(r.order))
	for _, key := range r.order {
		rec := r.records[key]
		if drop > 0 && finishSendState(rec.State) {
			delete(r.records, key)
			drop--
			continue
		}
		kept = append(kept, key)
	}
	// Anything still over the bound goes oldest-first, resolved or not: the
	// file must not grow without limit, and the alternative — refusing new
	// sends — is worse than losing the oldest answer.
	for drop > 0 && len(kept) > 0 {
		delete(r.records, kept[0])
		kept = kept[1:]
		drop--
	}
	r.order = kept
}

// finishSendState reports whether a state is settled: nothing more will happen
// to a send that reached it, so its record may be dropped first.
func finishSendState(state contract.SendReceiptState) bool {
	switch state {
	case contract.SendCompleted, contract.SendRefused, contract.SendUnknown:
		return true
	}
	return false
}

// loadLocked reads the receipts document once. It is also where a send left
// mid-flight by another process is made truthful: the bridge that was
// dispatching it is gone, so whether the runtime took it cannot be proved, and
// the record is reported as unknown instead of being retried blind.
func (r *sendReceipts) loadLocked() {
	if r.loaded {
		return
	}
	r.loaded = true
	if r.dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(r.dir, sendReceiptsName))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			r.loadErr = fmt.Errorf("bridge: send receipts: %w", err)
		}
		return
	}
	var doc sendDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		r.loadErr = fmt.Errorf("bridge: send receipts: %w", err)
		return
	}
	if doc.Version > sendReceiptsVersion {
		r.loadErr = fmt.Errorf("bridge: send receipts: document version %d is newer than this build", doc.Version)
		return
	}
	changed := false
	for _, rec := range doc.Records {
		if rec.SessionID == "" || rec.RequestID == "" || rec.Operation == "" {
			continue
		}
		if rec.State == contract.SendDispatched {
			rec.State = contract.SendUnknown
			rec.Reason = "the bridge restarted while this send was in flight, so whether the agent received it cannot be proved"
			changed = true
		}
		key := sendKey{SessionID: rec.SessionID, Operation: rec.Operation, RequestID: rec.RequestID}
		r.records[key] = rec
		r.order = append(r.order, key)
	}
	r.trimLocked()
	if changed {
		if err := r.saveLocked(); err != nil {
			slog.Default().Warn("webbridge: recording an interrupted send failed", "err", err)
		}
	}
}

// saveLocked writes the receipts atomically: a fsynced temporary file renamed
// over the document, so a daemon that dies mid-write leaves the previous set
// intact rather than a truncated file.
func (r *sendReceipts) saveLocked() error {
	if r.dir == "" {
		return nil
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return fmt.Errorf("bridge: send receipts: %w", err)
	}
	keys := append([]sendKey(nil), r.order...)
	sort.SliceStable(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	doc := sendDocument{Version: sendReceiptsVersion, Records: make([]sendRecord, 0, len(keys))}
	for _, key := range keys {
		if rec, ok := r.records[key]; ok {
			doc.Records = append(doc.Records, rec)
		}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("bridge: send receipts: %w", err)
	}
	tmp, err := os.CreateTemp(r.dir, ".receipts-")
	if err != nil {
		return fmt.Errorf("bridge: send receipts: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("bridge: send receipts: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("bridge: send receipts: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("bridge: send receipts: %w", err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(r.dir, sendReceiptsName)); err != nil {
		return fmt.Errorf("bridge: send receipts: %w", err)
	}
	return nil
}

// sendReceiptsDir is where a server keeps admitted sends: beside the fleet's
// other private state, or nowhere when it keeps none.
func sendReceiptsDir(fleet *Fleet) string {
	if fleet == nil || fleet.stateDir == "" {
		return ""
	}
	return filepath.Join(fleet.stateDir, sendReceiptsSubpath)
}

// sendFingerprint is the digest of what one send names. It is what tells a
// retry of the same payload from a different payload reusing the ID, without
// the record having to keep the payload itself.
//
// It covers the whole prompt, not just its text: a send that mentions files or
// carries attachments is a different send from one with the same words and no
// files, so a request ID reused with unchanged text and a different payload
// must conflict rather than replay the earlier send and silently drop the new
// mentions (receipts_test.go's same-text/different-payload case).
//
// Every field is length-prefixed, so two payloads cannot hash alike by one
// field's end running into the next field's start.
func sendFingerprint(op contract.SendOperation, req contract.PromptRequest) string {
	h := sha256.New()
	write := func(s string) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(s)))
		h.Write(size[:])
		h.Write([]byte(s))
	}
	write(string(op))
	write(req.Text)
	for _, link := range req.Links {
		write(link.Path)
	}
	// A separator keeps a link named like an attachment out of the position
	// the attachment would hash to.
	h.Write([]byte{0})
	for _, file := range req.Attachments {
		write(file.Name)
		write(file.Text)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ---------------------------------------------------------------------------
// Admission: what a send carrying a request ID does before it is answered.

// sendAdmission is what one admission decided: the receipt to answer with,
// whether this answer replays a record the bridge already held, and the
// dispatch the caller still owes. dispatch is nil when nothing is to be sent.
type sendAdmission struct {
	receipt  contract.SendReceipt
	replay   bool
	dispatch func()
}

// sendDrainRefusal is admission's answer for one fresh prompt on this session:
// nil while the fleet admits, and the typed daemon_draining refusal once a
// drain holds admission.
//
// The code is the one an ACP owner's own fence answers the same decision with
// (acpwire.CodeDraining, repeated as intakeCodeDraining because web/ may not
// import it), so a client branches on one code whichever side of the wire
// refused the send. A bridge with no fleet, or one with no coordinator
// installed, admits exactly as it did before this gate existed.
func (s *Server) sendDrainRefusal() error {
	if s.fleet == nil {
		return nil
	}
	return s.fleet.drainOwners().admissionClosed(sendSurfacePrompt)
}

// ownerDrainRefusal reports whether err is the typed drain refusal an ACP
// owner's fence answers an independent submission with: the code and sentence
// its process put on the wire (acpwire.DrainRefusalError), read from the
// JSON-RPC error's data as the registry's coded refusals are.
//
// It is the owner answering the same decision the bridge's own gate does, and
// the refusal is the one an independently submitted send carries: nothing
// started, and the caller keeps its text.
func ownerDrainRefusal(err error) bool {
	var coded *childError
	if !errors.As(err, &coded) {
		return false
	}
	code, _, ok := coded.refusal()
	return ok && code == intakeCodeDraining
}

// admitPrompt records a prompt under its request ID and dispatches it once.
//
// The session's admission lock is held across the turn reservation, the
// receipt write and the dispatch start, which is what makes admission and
// turn ownership one step: the caller that reserves the turn is the caller
// that records the send, and the caller that finds the turn taken is refused
// before anything is written.
func (s *Server) admitPrompt(reg *Registry, sessionID string, body contract.PromptRequest, actor *Actor) (sendAdmission, error) {
	release := s.receipts.lockSession(sessionID)
	defer release()

	// A send this bridge already holds a receipt for is answered from it: what
	// became of the send that was made is a reconciliation, not a new start, so
	// a drain does not take that answer away. A fresh one starts a turn of its
	// own, and a drain that holds admission refuses it here — before the record
	// is written and before the turn is reserved — with the typed
	// daemon_draining the intake gate answers. Nothing is recorded for it: the
	// caller keeps its draft, and the same request succeeds once the drain
	// settles (docs/daemon/durable-restart-drain.md, "New interactive prompt").
	if _, held := s.receipts.lookup(sessionID, contract.SendOperationPrompt, body.RequestID); !held {
		if refusal := s.sendDrainRefusal(); refusal != nil {
			return sendAdmission{}, refusal
		}
	}

	fingerprint := sendFingerprint(contract.SendOperationPrompt, body)
	rec, created, err := s.receipts.admit(sessionID, contract.SendOperationPrompt, body.RequestID, fingerprint, actor)
	if err != nil {
		if errors.Is(err, errSendRequestConflict) {
			return sendAdmission{receipt: rec.SendReceipt}, err
		}
		return sendAdmission{}, err
	}
	if !created {
		return s.replaySend(reg, sessionID, contract.SendOperationPrompt, body, rec)
	}
	// A new admission: the turn is reserved before the answer is written, so a
	// second caller finds it taken rather than dispatching beside it.
	if err := reg.reserveTurn(sessionID); err != nil {
		// Nothing was dispatched, so the ID is free again: the caller may send
		// different text under it without being told it conflicts with a send
		// that never existed.
		s.receipts.release(sessionID, contract.SendOperationPrompt, body.RequestID)
		return sendAdmission{}, err
	}
	requestID, req := body.RequestID, body
	return sendAdmission{
		receipt: rec.SendReceipt,
		dispatch: func() {
			s.dispatchPrompt(reg, sessionID, requestID, req)
		},
	}, nil
}

// admitSteer records a steer under its request ID and applies it once. A steer
// claims no turn — it aims at the one already running — so it never refuses a
// prompt and is never refused by one; the runtime's own answer decides its
// outcome.
func (s *Server) admitSteer(reg *Registry, sessionID string, body contract.SteerRequest, actor *Actor) (sendAdmission, error) {
	release := s.receipts.lockSession(sessionID)
	defer release()

	fingerprint := sendFingerprint(contract.SendOperationSteer, contract.PromptRequest{Text: body.Text})
	rec, created, err := s.receipts.admit(sessionID, contract.SendOperationSteer, body.RequestID, fingerprint, actor)
	if err != nil {
		if errors.Is(err, errSendRequestConflict) {
			return sendAdmission{receipt: rec.SendReceipt}, err
		}
		return sendAdmission{}, err
	}
	if !created {
		return s.replaySend(reg, sessionID, contract.SendOperationSteer, contract.PromptRequest{Text: body.Text}, rec)
	}
	text, requestID := body.Text, body.RequestID
	return sendAdmission{
		receipt: rec.SendReceipt,
		dispatch: func() {
			s.dispatchSteer(reg, sessionID, requestID, text)
		},
	}, nil
}

// replaySend answers a request ID the bridge already admitted. It dispatches
// again only where it can prove nothing was dispatched before: a record left
// at accepted by another process. Every other state is answered as it stands,
// so a replay never makes a second send.
func (s *Server) replaySend(reg *Registry, sessionID string, op contract.SendOperation, body contract.PromptRequest, rec sendRecord) (sendAdmission, error) {
	answer := sendAdmission{receipt: rec.SendReceipt, replay: true}
	if rec.State != contract.SendAccepted || rec.Epoch == s.receipts.epoch {
		// Dispatched, settled, unresolved, or admitted by this process and
		// still on its way: answer what is recorded and send nothing.
		return answer, nil
	}
	// Another process admitted this and died before recording a dispatch, so
	// nothing reached the runtime and this retry is the send's one dispatch.
	if op == contract.SendOperationPrompt {
		if err := reg.reserveTurn(sessionID); err != nil {
			return answer, err
		}
		requestID := rec.RequestID
		answer.dispatch = func() { s.dispatchPrompt(reg, sessionID, requestID, body) }
		return answer, nil
	}
	requestID := rec.RequestID
	answer.dispatch = func() { s.dispatchSteer(reg, sessionID, requestID, body.Text) }
	return answer, nil
}

// dispatchPrompt hands one recorded prompt to the runtime and records what
// became of it.
//
// The dispatch mark is written before the hand-off and durably, so a record
// left at accepted proves nothing was dispatched while one left at dispatched
// says the bridge committed to the hand-off and cannot prove the outcome.
func (s *Server) dispatchPrompt(reg *Registry, sessionID, requestID string, body contract.PromptRequest) {
	mark := func(state contract.SendReceiptState, reason, stopReason string) {
		if err := s.receipts.mark(sessionID, contract.SendOperationPrompt, requestID, state, reason, stopReason, runtimePrompt); err != nil {
			slog.Default().Warn("webbridge: recording a prompt's outcome failed",
				"session", sessionID, "requestId", requestID, "state", state, "err", err)
		}
	}
	mark(contract.SendDispatched, "", "")
	res, err := reg.PromptRequest(context.Background(), sessionID, body)
	switch {
	case err == nil:
		mark(contract.SendCompleted, "", res.StopReason)
	case errors.Is(err, ErrUnknownSession):
		// The session vanished between the admission and the hand-off: nothing
		// was dispatched, and the reservation the admission took must not
		// leave the session looking busy for the rest of its life.
		reg.releaseTurn(sessionID)
		mark(contract.SendRefused, err.Error(), "")
	case ownerDrainRefusal(err):
		// The owner's fence refused the prompt before it ran anything: nothing
		// started, so nothing may be recorded as admitted. The record the
		// admission wrote is released instead, and the turn it reserved goes
		// back — the same request is a fresh admission, answered by the send
		// route's own gate with daemon_draining while the drain still holds and
		// dispatched once it settles. A retry that found a "refused" record here
		// would replay as send_refused forever, which is the refusal the drain
		// never meant: it is retryable, not final.
		reg.releaseTurn(sessionID)
		s.receipts.release(sessionID, contract.SendOperationPrompt, requestID)
		slog.Default().Info("webbridge: the owner's drain fence refused a prompt, so the send is not recorded",
			"session", sessionID, "requestId", requestID, "err", err)
	case isRuntimeRefusal(err):
		// The agent answered and declined, so nothing ran: the caller may send
		// it again.
		mark(contract.SendRefused, err.Error(), "")
	default:
		// The connection failed, or the prompt was refused before the runtime
		// could start a turn (promptBlocks refused a mention, for one):
		// whether the agent took the send cannot be proved from here. The
		// reservation the admission took is given back, so the session does
		// not stay busy with no timestamp to age out.
		reg.releaseTurn(sessionID)
		mark(contract.SendUnknown, err.Error(), "")
	}
}

// dispatchSteer applies one recorded steer and records the runtime's answer.
// It runs on the request's own goroutine: ACP's queued steer answers when the
// instruction is enqueued, so there is no turn to wait for.
func (s *Server) dispatchSteer(reg *Registry, sessionID, requestID, text string) {
	mark := func(state contract.SendReceiptState, reason string) {
		if err := s.receipts.mark(sessionID, contract.SendOperationSteer, requestID, state, reason, "", runtimeSteer); err != nil {
			slog.Default().Warn("webbridge: recording a steer's outcome failed",
				"session", sessionID, "requestId", requestID, "state", state, "err", err)
		}
	}
	mark(contract.SendDispatched, "")
	err := reg.Steer(context.Background(), sessionID, text)
	switch {
	case err == nil:
		mark(contract.SendCompleted, "")
	case isRuntimeRefusal(err):
		// An agent that had no turn left to steer answered and declined it, so
		// the instruction was not applied.
		mark(contract.SendRefused, err.Error())
	default:
		mark(contract.SendUnknown, err.Error())
	}
}

// isRuntimeRefusal reports whether err proves the send was not applied — the
// runtime answering and declining it (a JSON-RPC error from the agent), or the
// session being unknown before anything was handed over. Anything else is the
// connection failing, which leaves the outcome unproved.
func isRuntimeRefusal(err error) bool {
	var rpc *rpcError
	return errors.As(err, &rpc) || errors.Is(err, ErrUnknownSession)
}

// reserveTurn claims the session's turn for a prompt that is about to be
// dispatched, under the registry's own lock, so the check and the claim are
// one step.
//
// ReserveTurn is beginTurn's sibling: it claims before the goroutine that runs
// the turn exists, which is what makes two admissions of one idle session
// produce one turn. The turn's own beginTurn then restates the claim, and
// endTurn clears it however the turn ends.
func (r *Registry) reserveTurn(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, ok := r.sessions[id]
	if !ok {
		return ErrUnknownSession
	}
	if info.Busy {
		return errTurnInFlight
	}
	info.accepting = true
	info.Busy = true
	info.busySince = time.Now()
	info.ownTurn = true
	return nil
}

// releaseTurn gives back a reservation whose dispatch never happened, so a
// failure between the claim and the hand-off does not leave the session
// looking busy for the rest of its life.
func (r *Registry) releaseTurn(id string) {
	r.mu.Lock()
	info, ok := r.sessions[id]
	if ok && info.followedRun == "" {
		info.accepting = false
		info.Busy = false
		info.busySince = time.Time{}
		info.ownTurn = false
	}
	r.mu.Unlock()
}

// ---------------------------------------------------------------------------
// The HTTP answers.

// admissionRoutes registers the receipt lookup: one send's receipt, scoped to
// its session and its operation. It is a GET so a reconnect reconciles by
// reading: a caller asking what became of a send never dispatches another.
func (s *Server) admissionRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/receipts", s.sendReceipt)
}

// sendReceipt serves GET /api/sessions/{id}/receipts?operation=prompt&requestId=….
func (s *Server) sendReceipt(w http.ResponseWriter, r *http.Request) {
	_, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	op, ok := sendOperationParam(r.URL.Query().Get("operation"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "operation must be prompt or steer",
			"code":  "invalid_send_operation",
		})
		return
	}
	requestID := r.URL.Query().Get("requestId")
	if requestID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "requestId is required",
			"code":  "invalid_send_operation",
		})
		return
	}
	rec, found := s.receipts.lookup(sessionID, op, requestID)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error": "the bridge holds no receipt for that send",
			"code":  sendCodeNoReceipt,
		})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// sendOperationParam reads the operation a receipt lookup names.
func sendOperationParam(raw string) (contract.SendOperation, bool) {
	switch contract.SendOperation(raw) {
	case contract.SendOperationPrompt:
		return contract.SendOperationPrompt, true
	case contract.SendOperationSteer:
		return contract.SendOperationSteer, true
	}
	return "", false
}

// answerSend writes what an admission decided, and runs the dispatch it still
// owes. The dispatch runs after the answer is written for a prompt — a turn
// that blocks must not hold the HTTP round trip open — and on the caller's own
// goroutine for a steer, which is answered by the runtime and not by a turn.
//
// The status is the answer's meaning and the receipt is its detail: 202 while
// the send is the bridge's to dispatch, 200 once it is settled, and 409 when
// the send definitely did not apply or cannot be proved to have applied. A
// caller that reads only the status therefore never mistakes an unresolved
// send for a delivered one, which is the failure F12 records.
func (s *Server) answerSend(w http.ResponseWriter, admission sendAdmission, op contract.SendOperation, async bool) {
	if admission.dispatch != nil {
		if async {
			go admission.dispatch()
		} else {
			admission.dispatch()
			// The steer's dispatch wrote its outcome: answer with the record as
			// it now stands, so the caller learns whether it was applied.
			if rec, ok := s.receiptStore().lookup(admission.receipt.SessionID, op, admission.receipt.RequestID); ok {
				admission.receipt = rec
			}
		}
	}
	writeSendAnswer(w, admission.receipt, admission.replay)
}

// writeSendAnswer writes one receipt as the answer to a send. The two states a
// caller must not read as delivery — a refusal, and an outcome the bridge
// cannot prove — are conflicts carrying their receipt, so a caller branches on
// the code and still has the record to show.
func writeSendAnswer(w http.ResponseWriter, receipt contract.SendReceipt, replay bool) {
	switch receipt.State {
	case contract.SendRefused:
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   receipt.Reason,
			"code":    sendCodeRefused,
			"receipt": receipt,
		})
	case contract.SendUnknown:
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   receipt.Reason,
			"code":    sendCodeUnknown,
			"receipt": receipt,
		})
	case contract.SendCompleted:
		writeJSON(w, http.StatusOK, contract.SendAnswer{Replay: replay, Receipt: receipt})
	default: // accepted, dispatched
		writeJSON(w, http.StatusAccepted, contract.SendAnswer{Replay: replay, Receipt: receipt})
	}
}

// writeSendRefusal writes the answer to an admission that admitted nothing: a
// turn already in flight, an ID already carried by different text, or an
// independent send a drain's fence refused. Each is definite — nothing was
// dispatched and nothing was recorded — so the caller may edit and retry.
func writeSendRefusal(w http.ResponseWriter, err error, rec contract.SendReceipt) {
	switch {
	case errors.Is(err, errSendRequestConflict):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   err.Error(),
			"code":    sendCodeConflict,
			"receipt": rec,
		})
	case errors.Is(err, errTurnInFlight):
		// The body an older caller already knows, plus the code a receipted one
		// branches on.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "turn already in flight",
			"code":  sendCodeTurnInFlight,
		})
	case errors.Is(err, ErrIntakeDraining):
		// A drain holds the fleet's admission, so this send started nothing and
		// recorded nothing: the caller keeps its draft and the same request
		// succeeds once the drain settles. It answers the code an ACP owner's
		// own fence uses for the same decision (acpwire.CodeDraining, repeated
		// as intakeCodeDraining because web/ may not import it), in the
		// retryable shape the intake gate answers, and names the drain so a
		// composer can point its kept draft at that host's operation.
		body := map[string]any{"error": err.Error(), "code": intakeCodeDraining}
		var refusal *intakeRefusal
		if errors.As(err, &refusal) && refusal.DrainID != "" {
			body["drainId"] = refusal.DrainID
		}
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, body)
	case errors.Is(err, ErrUnknownSession):
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error": err.Error(),
			"code":  sendCodeNoReceipt,
		})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}
}

// ---------------------------------------------------------------------------
// Reading the body once, so the request ID can be seen before the busy check.

// readBoundedBody reads the request body within the bridge's bound, so the
// request ID a send names can be seen before the busy answer is decided. The
// body is not the bridge's to buffer twice: every handler that uses this reads
// it once and decodes from the bytes.
func readBoundedBody(r *http.Request) ([]byte, error) {
	return readBoundedBodyLimit(r, maxBodyBytes)
}

// readBoundedBodyLimit reads the body within one route's own bound. A prompt
// carries attachments and so has a larger one than the rest.
func readBoundedBodyLimit(r *http.Request, limit int64) ([]byte, error) {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("body exceeds the bridge's limit")
	}
	return raw, nil
}

// decodeInto applies decodeJSON's rules — one JSON value, nothing after it —
// to bytes a handler has already read.
func decodeInto(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("body must contain a single JSON value")
	}
	return nil
}
