package bridge

// threads.go is the daemon's threads: one talk with Marshal about one piece of
// work, kept durably by thread_store.go and given an agent session only while
// it needs one (T35).
//
// A person's first message creates the thread and waits for delivery. The
// delivery pass on the coordinator worker starts the thread's child, resumes or
// opens its session, hands the waiting message to the agent exactly once and
// clears it from the store. A restart loses nothing: the message, the session
// and the recent messages are all on disk, and the same admission makes a
// retried send resolve the send already made.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/threadnotice"
)

// threadIdleTimeout is how long a thread's session lives after its last turn (T35).
const threadIdleTimeout = 10 * time.Minute

// threadRetryBase and threadRetryMax bound the wait before a failed thread
// delivery is tried again: five seconds, doubling to five minutes.
const (
	threadRetryBase = 5 * time.Second
	threadRetryMax  = 5 * time.Minute
)

// threadRestartNotice is the line put in front of the first message after a
// lost session, so the agent knows its earlier turns are gone.
const threadRestartNotice = threadnotice.Restart

// composeThreadNotice builds the body of the first message after a session
// restart: the notice, the person's recent messages and the message itself.
func composeThreadNotice(recent []string, text string, hasDocuments bool) string {
	return threadnotice.Compose(recent, text, hasDocuments)
}

// composeThreadUpdateNotice is composeThreadNotice for a follow update: the
// update's first line stays first so a client draws the turn as an update
// (contract.ThreadUpdatePrefix), and the restart notice follows it, in front of
// the rest of the prompt.
func composeThreadUpdateNotice(recent []string, text string, hasDocuments bool) string {
	prefix, rest, ok := strings.Cut(text, "\n")
	if !ok || !strings.HasPrefix(prefix, contract.ThreadUpdatePrefix) {
		return composeThreadNotice(recent, text, hasDocuments)
	}
	return prefix + "\n" + threadnotice.Compose(recent, rest, hasDocuments)
}

// threadRetry is one thread's delivery backoff after a failed attempt.
type threadRetry struct {
	failures int
	next     time.Time
}

// threadService is the daemon's threads: the store and one lock per thread.
type threadService struct {
	fleet   *Fleet
	store   *threadStore
	openErr error
	// issuePlans is the issue-planning records (issue_plan_store.go), opened
	// beside the thread store. issuePlansErr is why it could not be opened.
	issuePlans    *issuePlanStore
	issuePlansErr error
	now           func() time.Time
	// onChange announces on the fleet stream that the threads changed.
	onChange func()
	// onTurnEnd is told a thread's session changed in a way that may have
	// freed the turn for a waiting message.
	onTurnEnd func(sessionID string)

	mu      sync.Mutex
	locks   map[string]*sync.Mutex
	retries map[string]*threadRetry

	// items keeps each thread's work items between reads, and itemsSent is the
	// revision the client was last told about, used only by threadFollowPass.
	items     threadItemCache
	itemsSent uint64

	// openingMu guards opening, the threads whose session is being opened
	// right now, so the enrollment the agent makes during session/new binds to
	// its own thread while its stored session id is still empty.
	openingMu sync.Mutex
	opening   map[string]bool

	// pendingDoc remembers, per thread, the plan document a factory_create_draft
	// call is being made from, so the item it makes is recorded on that
	// document.
	pendingDocMu sync.Mutex
	pendingDoc   map[string]string

	// titleReqMu guards titleReq, the pending request ID a thread's generated
	// title was last taken for while the request waited, so one request is not
	// read from the session listing at every pass.
	titleReqMu sync.Mutex
	titleReq   map[string]string

	// sources keeps the clean copies of projects that threads read.
	sources *threadSources
}

// titleTakenFor reports whether one thread's generated title was already taken
// for this pending request ID.
func (svc *threadService) titleTakenFor(threadID, requestID string) bool {
	svc.titleReqMu.Lock()
	defer svc.titleReqMu.Unlock()
	return svc.titleReq[threadID] == requestID
}

// markTitleTaken records the request ID a thread's generated title was taken
// for while it waited.
func (svc *threadService) markTitleTaken(threadID, requestID string) {
	svc.titleReqMu.Lock()
	if svc.titleReq == nil {
		svc.titleReq = map[string]string{}
	}
	svc.titleReq[threadID] = requestID
	svc.titleReqMu.Unlock()
}

// forgetTitleRequest drops the remembered request ID for one thread.
func (svc *threadService) forgetTitleRequest(threadID string) {
	svc.titleReqMu.Lock()
	delete(svc.titleReq, threadID)
	svc.titleReqMu.Unlock()
}

// setPendingDoc records the plan document a create call is being made from.
func (svc *threadService) setPendingDoc(threadID, docID string) {
	svc.pendingDocMu.Lock()
	if svc.pendingDoc == nil {
		svc.pendingDoc = map[string]string{}
	}
	svc.pendingDoc[threadID] = docID
	svc.pendingDocMu.Unlock()
}

// takePendingDoc answers and clears the plan document a create call was made
// from.
func (svc *threadService) takePendingDoc(threadID string) (string, bool) {
	svc.pendingDocMu.Lock()
	defer svc.pendingDocMu.Unlock()
	docID, ok := svc.pendingDoc[threadID]
	if ok {
		delete(svc.pendingDoc, threadID)
	}
	return docID, ok
}

// clearPendingDoc drops the plan document a create call was made from, so a
// failed call or a dry run leaves nothing behind for the next create.
func (svc *threadService) clearPendingDoc(threadID string) {
	svc.pendingDocMu.Lock()
	delete(svc.pendingDoc, threadID)
	svc.pendingDocMu.Unlock()
}

func newThreadService(fleet *Fleet, stateDir string, now func() time.Time) *threadService {
	if now == nil {
		now = time.Now
	}
	svc := &threadService{
		fleet:   fleet,
		now:     now,
		locks:   map[string]*sync.Mutex{},
		retries: map[string]*threadRetry{},
	}
	store, err := openThreadStore(stateDir, now)
	if err != nil {
		svc.openErr = err
		return svc
	}
	svc.store = store
	svc.sources = newThreadSources(fleet)
	return svc
}

// beginOpening marks one thread's session as being opened and returns the
// release that clears the mark.
func (svc *threadService) beginOpening(threadID string) func() {
	svc.openingMu.Lock()
	if svc.opening == nil {
		svc.opening = map[string]bool{}
	}
	svc.opening[threadID] = true
	svc.openingMu.Unlock()
	return func() {
		svc.openingMu.Lock()
		delete(svc.opening, threadID)
		svc.openingMu.Unlock()
	}
}

// isOpening reports whether one thread's session is being opened.
func (svc *threadService) isOpening(threadID string) bool {
	svc.openingMu.Lock()
	defer svc.openingMu.Unlock()
	return svc.opening[threadID]
}

// lockThread serializes thread delivery and mutations per thread.
func (svc *threadService) lockThread(id string) func() {
	svc.mu.Lock()
	lock, ok := svc.locks[id]
	if !ok {
		lock = &sync.Mutex{}
		svc.locks[id] = lock
	}
	svc.mu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// changed announces that a store record changed.
func (svc *threadService) changed() {
	if svc != nil && svc.onChange != nil {
		svc.onChange()
	}
}

func (svc *threadService) failed(id string, now time.Time) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	retry := svc.retries[id]
	if retry == nil {
		retry = &threadRetry{}
		svc.retries[id] = retry
	}
	retry.failures++
	delay := threadRetryBase
	for i := 1; i < retry.failures && delay < threadRetryMax; i++ {
		delay *= 2
	}
	if delay > threadRetryMax {
		delay = threadRetryMax
	}
	retry.next = now.Add(delay)
}

func (svc *threadService) reset(id string) {
	svc.mu.Lock()
	delete(svc.retries, id)
	svc.mu.Unlock()
}

func (svc *threadService) due(id string, now time.Time) bool {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	retry := svc.retries[id]
	if retry == nil || retry.next.IsZero() {
		return true
	}
	return !now.Before(retry.next)
}

// threadSetup opens the thread store beside the coordinator store and registers
// the thread routes. Only a daemon with a fleet state directory keeps threads.
func (s *Server) threadSetup(fleet *Fleet) {
	if fleet == nil || fleet.stateDir == "" {
		return
	}
	svc := newThreadService(fleet, fleet.stateDir, fleet.now)
	if plans, err := openIssuePlanStore(fleet.stateDir); err != nil {
		svc.issuePlansErr = err
	} else {
		svc.issuePlans = plans
	}
	svc.onChange = func() {
		if s.fleet != nil {
			s.fleet.emit(contract.ThreadsDelta{Kind: contract.DeltaThreads})
		}
	}
	svc.onTurnEnd = s.threadSessionTurnEnded
	s.threads = svc
	fleet.threads.Store(svc)
	if s.factoryAuth != nil && svc.store != nil {
		store := svc.store
		s.factoryAuth.threadOpen = func(threadID string) bool {
			rec, err := store.Get(threadID)
			return err == nil && !rec.Closed
		}
	}
	s.threadRoutes()
}

// threadAvailable reports the service and its store, or why it cannot answer.
func (s *Server) threadAvailable() (*threadService, error) {
	if s == nil || s.threads == nil {
		return nil, ErrCoordinatorUnavailable
	}
	if s.threads.openErr != nil {
		return nil, s.threads.openErr
	}
	if s.threads.store == nil {
		return nil, ErrCoordinatorUnavailable
	}
	return s.threads, nil
}

// threadUpdated announces a thread store change on the fleet stream.
func (s *Server) threadUpdated() {
	if s != nil && s.threads != nil {
		s.threads.changed()
	}
}

// threadWake asks the worker for a pass so a waiting message is delivered now
// rather than on its next tick.
func (s *Server) threadWake() {
	s.coordinatorWake()
}

// threadSessionTurnEnded finds the thread a session belongs to and asks for its
// waiting message to be delivered on a goroutine of its own.
func (s *Server) threadSessionTurnEnded(sessionID string) {
	svc, err := s.threadAvailable()
	if err != nil || sessionID == "" {
		return
	}
	for _, rec := range svc.store.List() {
		if rec.SessionID == sessionID {
			svc.reset(rec.ID)
			go s.threadDeliver(context.Background(), rec.ID)
			return
		}
	}
}

// threadServing reports the registry of a live child that already serves rec's
// session, without starting anything.
func (s *Server) threadServing(rec threadRecord, workDir string) (*Registry, bool) {
	if s.fleet == nil || rec.SessionID == "" {
		return nil, false
	}
	pc := s.fleet.projectChild(workDir)
	if pc == nil {
		return nil, false
	}
	pc.mu.Lock()
	ready, reg, child := pc.ready, pc.reg, pc.child
	pc.mu.Unlock()
	if !ready || reg == nil || child == nil || child.ended() {
		return nil, false
	}
	if !reg.tracked(rec.SessionID) {
		return nil, false
	}
	return reg, true
}

// threadRegistry reports the registry of rec's live child, if one is ready. It
// never starts a child.
func (s *Server) threadRegistry(rec threadRecord) (*Registry, bool) {
	if s == nil || s.fleet == nil || rec.SessionID == "" {
		return nil, false
	}
	svc, err := s.threadAvailable()
	if err != nil {
		return nil, false
	}
	pc := s.fleet.projectChild(svc.store.WorkDir(rec.ID))
	if pc == nil {
		return nil, false
	}
	pc.mu.Lock()
	ready, reg, child := pc.ready, pc.reg, pc.child
	pc.mu.Unlock()
	if !ready || reg == nil || child == nil || child.ended() {
		return nil, false
	}
	return reg, true
}

// applyThreadOptions applies the thread's first choices of model and effort to a
// new session, model before anything else, and clears them from the record. An
// option the agent refuses is recorded as the thread's failure.
func (s *Server) applyThreadOptions(ctx context.Context, reg *Registry, rec threadRecord) threadRecord {
	if len(rec.Options) == 0 || rec.SessionID == "" {
		return rec
	}
	svc, err := s.threadAvailable()
	if err != nil {
		return rec
	}
	keys := make([]string, 0, len(rec.Options))
	for key := range rec.Options {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "model" {
			return true
		}
		if keys[j] == "model" {
			return false
		}
		return keys[i] < keys[j]
	})
	failure := rec.Failure
	refused := false
	for _, key := range keys {
		value := rec.Options[key]
		if _, err := reg.SetAgentOption(ctx, rec.SessionID, key, value); err != nil {
			failure = fmt.Sprintf("%s is not available: %s", value, err.Error())
			refused = true
			break
		}
	}
	updated, uerr := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		changed := false
		// An issue's thread must never fall back to another model than the one
		// chosen: keep the options the agent refused beside the failure it
		// records, so the thread stays waiting instead of sending the message
		// on a default model.
		if len(r.Options) > 0 && !(r.Issue != nil && refused) {
			r.Options = nil
			changed = true
		}
		if failure != "" && r.Failure != failure {
			r.Failure = failure
			changed = true
		}
		return changed
	})
	if uerr != nil {
		return rec
	}
	if len(updated.Options) == 0 || failure != rec.Failure {
		s.threadUpdated()
	}
	return updated
}

// threadEnsure makes the thread's session live: it starts the child and resumes
// or opens the session. It runs no turn. The caller holds the thread's lock.
func (s *Server) threadEnsure(ctx context.Context, rec threadRecord) (*Registry, threadRecord, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return nil, rec, err
	}
	if s.fleet == nil {
		return nil, rec, ErrCoordinatorUnavailable
	}
	current, err := svc.store.Get(rec.ID)
	if err != nil {
		return nil, rec, err
	}
	if current.Closed {
		return nil, current, errThreadClosed
	}
	releaseOpen := svc.beginOpening(current.ID)
	defer releaseOpen()
	workDir := svc.store.WorkDir(current.ID)
	if reg, ok := s.threadServing(current, workDir); ok {
		return reg, current, nil
	}
	recordFailure := func(cause error) threadRecord {
		// A cancelled start or a draining daemon says nothing about the
		// thread: the message simply waits for the next pass.
		if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, ErrIntakeDraining) {
			return current
		}
		updated, uerr := svc.store.Update(current.ID, func(r *threadRecord) bool {
			if r.Failure == cause.Error() {
				return false
			}
			r.Failure = cause.Error()
			return true
		})
		if uerr != nil {
			return current
		}
		return updated
	}
	// Empty projectIds means every project registered on this daemon.
	projectIDs := s.threadProjectIDs(current.ProjectIDs)
	additional := s.projectRootsForSession(projectIDs)
	runner := strings.TrimSpace(current.Runner)
	// A Marshal thread reads clean copies of its projects' code, prepared
	// after the serving early return so a running agent's folders never change
	// under it. A thread on an outside agent keeps the project folders: the
	// person's permission for that agent names them.
	if runner == "" && svc.sources != nil && len(additional) > 0 {
		mapped := make([]string, len(additional))
		for i, root := range additional {
			projectID, _ := s.fleet.ws.ProjectID(root)
			mapped[i] = svc.sources.rootFor(ctx, projectID, root)
		}
		additional = mapped
	}
	// The child starts after the copies are made. It has no session yet, so its
	// idle timer runs from here, and a long first clone would let the timer stop
	// it before the session opens.
	pc, err := s.fleet.projectChildFor(ctx, workDir)
	if err != nil {
		return nil, recordFailure(err), err
	}
	// openNew opens a new session on the thread's child. A thread run by an
	// external agent sends the agent and its first options on session/new,
	// after checking the child advertises the capability, as Fleet's spawn
	// does; a thread run by Marshal opens an ordinary session.
	openNew := func(options map[string]string) (string, error) {
		if runner == "" {
			return pc.reg.NewWithAdditionalDirectories(ctx, AgentPath(workDir), "", additional)
		}
		if !threadChildRunsExternalAgents(pc) {
			return "", fmt.Errorf("This daemon's marshal cannot run external agents yet.")
		}
		return pc.reg.NewThread(ctx, AgentPath(workDir), additional, runner, options)
	}
	if current.SessionID != "" {
		err := pc.reg.ResumeWithAdditionalDirectories(ctx, AgentPath(workDir), current.SessionID, additional)
		if err == nil {
			current = s.threadStoreSources(svc, current, additional)
			s.pruneThreadSources(svc)
			updated := s.applyThreadOptions(ctx, pc.reg, current)
			return pc.reg, updated, nil
		}
		if !isCoordinatorUnknownSession(err) {
			return nil, recordFailure(err), err
		}
		replacement, nerr := openNew(current.Options)
		if nerr != nil {
			return nil, recordFailure(nerr), nerr
		}
		now := svc.now().UTC()
		updated, uerr := svc.store.Update(current.ID, func(r *threadRecord) bool {
			r.SessionID = replacement
			r.Sources = append([]string(nil), additional...)
			r.RestartedAt = &now
			r.NoticeRequestID = ""
			r.NoticeText = ""
			r.NoticeSource = ""
			if runner != "" {
				r.Options = nil
			}
			return true
		})
		if uerr != nil {
			return nil, current, uerr
		}
		s.pruneThreadSources(svc)
		slog.Default().Warn("webbridge: thread session was unknown, opened a replacement",
			"thread", current.ID, "session", current.SessionID, "replacement", replacement)
		updated = s.applyThreadOptions(ctx, pc.reg, updated)
		return pc.reg, updated, nil
	}
	sessionID, err := openNew(current.Options)
	if err != nil {
		return nil, recordFailure(err), err
	}
	updated, uerr := svc.store.Update(current.ID, func(r *threadRecord) bool {
		r.SessionID = sessionID
		r.Sources = append([]string(nil), additional...)
		if runner != "" {
			// A thread on an external agent sent its first options on
			// session/new: plan 1's SetAgentOption step has nothing left to do.
			r.Options = nil
		}
		return true
	})
	if uerr != nil {
		return nil, current, uerr
	}
	s.pruneThreadSources(svc)
	updated = s.applyThreadOptions(ctx, pc.reg, updated)
	return pc.reg, updated, nil
}

// threadStoreSources records the folders the thread's session is open on, so a
// copy still being read is not pruned.
func (s *Server) threadStoreSources(svc *threadService, rec threadRecord, sources []string) threadRecord {
	same := len(rec.Sources) == len(sources)
	if same {
		for i := range sources {
			if rec.Sources[i] != sources[i] {
				same = false
				break
			}
		}
	}
	if same {
		return rec
	}
	updated, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Sources = append([]string(nil), sources...)
		return true
	})
	if err != nil {
		slog.Default().Warn("webbridge: thread sources could not be recorded", "thread", rec.ID, "err", err)
		return rec
	}
	return updated
}

// pruneThreadSources removes old copies no open thread still reads. A failure
// is logged by prune and never fails the thread.
func (s *Server) pruneThreadSources(svc *threadService) {
	if svc == nil || svc.sources == nil {
		return
	}
	keep := map[string]bool{}
	for _, rec := range svc.store.List() {
		if rec.Closed {
			continue
		}
		for _, source := range rec.Sources {
			if source != "" {
				keep[source] = true
			}
		}
	}
	svc.sources.prune(keep)
}

// threadChildRunsExternalAgents reports whether a thread's child advertised
// the externalAgents capability at its handshake.
func threadChildRunsExternalAgents(pc *projectChild) bool {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	return pc.caps["externalAgents"]
}

// threadDeliver hands the thread's waiting message to its agent, starting the
// agent first when needed. A thread with nothing waiting is not touched.
func (s *Server) threadDeliver(ctx context.Context, id string) {
	svc, err := s.threadAvailable()
	if err != nil || s.fleet == nil {
		return
	}
	release := svc.lockThread(id)
	defer release()
	now := svc.now()
	if !svc.due(id, now) {
		return
	}
	rec, err := svc.store.Get(id)
	if err != nil || rec.Closed {
		return
	}
	msg, ok, err := svc.store.Pending(id)
	if err != nil || !ok {
		return
	}
	update := threadIsUpdateID(msg.RequestID)
	reg, current, err := s.threadEnsure(ctx, rec)
	if err != nil {
		// A cancelled start or a draining daemon is not a failed attempt; the
		// message waits for the next pass without a backoff.
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrIntakeDraining) {
			svc.failed(id, now)
			if update {
				// The thread cannot take its update: drop it so it does not
				// keep trying in place of Factory watch.
				if derr := svc.store.DropPending(id, msg.RequestID); derr != nil {
					slog.Default().Warn("webbridge: a thread update could not be dropped", "thread", id, "err", derr)
				}
				svc.reset(id)
			}
		}
		s.threadUpdated()
		return
	}
	if current.Issue != nil && len(current.Options) > 0 {
		// The agent refused the issue thread's chosen model, so the message
		// stays waiting rather than being sent to another model. The failure
		// is already on the thread.
		svc.failed(id, now)
		s.threadUpdated()
		return
	}
	source := sendFingerprint(contract.SendOperationPrompt, msg)
	body := msg
	switch {
	case current.NoticeRequestID == msg.RequestID && current.NoticeSource == source && current.NoticeText != "":
		// This request ID was already sent with the restart notice: send the
		// stored body again so the receipt answers it as a replay.
		body.Text = current.NoticeText
	case current.NoticeRequestID == msg.RequestID && current.NoticeSource != "":
		// The same request ID with different content: send the message as it
		// is and leave the stored fields alone; admission answers the conflict.
	case current.RestartedAt != nil && current.NoticeRequestID == "":
		// The first message after the restart carries the restart notice. The
		// notice marker is what proves none has been sent yet: comparing
		// ActiveAt with RestartedAt races the previous turn's end, which can
		// record its activity at the same instant as the restart.
		recent, rerr := svc.store.Recent(id)
		if rerr != nil {
			// The restart notice must reach the agent, and the body cannot be
			// rebuilt without the recent messages. Leave the message waiting
			// for the next pass, with the reason visible.
			reason := rerr.Error()
			if _, uerr := svc.store.Update(id, func(r *threadRecord) bool {
				if r.Closed || r.Failure == reason {
					return false
				}
				r.Failure = reason
				return true
			}); uerr != nil {
				slog.Default().Warn("webbridge: thread failure could not be recorded", "thread", id, "err", uerr)
			}
			svc.failed(id, now)
			s.threadUpdated()
			return
		}
		hasDocuments := false
		if docs, derr := svc.store.Documents(id); derr == nil && len(docs) > 0 {
			hasDocuments = true
		}
		if update {
			body.Text = composeThreadUpdateNotice(recent, msg.Text, hasDocuments)
		} else {
			body.Text = composeThreadNotice(recent, msg.Text, hasDocuments)
		}
		text := body.Text
		// Store the whole composed text and the person's own fingerprint before
		// the send, and never rewrite them for this request ID. If the write
		// fails, do not send: the message waits for the next pass.
		updated, uerr := svc.store.Update(id, func(r *threadRecord) bool {
			if r.Closed || r.NoticeRequestID == msg.RequestID {
				return false
			}
			r.NoticeRequestID = msg.RequestID
			r.NoticeText = text
			r.NoticeSource = source
			return true
		})
		if uerr != nil {
			slog.Default().Warn("webbridge: thread notice could not be recorded", "thread", id, "err", uerr)
			svc.failed(id, now)
			s.threadUpdated()
			return
		}
		current.NoticeRequestID = updated.NoticeRequestID
		current.NoticeText = updated.NoticeText
		current.NoticeSource = updated.NoticeSource
	}
	admission, err := s.admitPrompt(reg, current.SessionID, body, current.StartedBy)
	if err != nil {
		switch {
		case errors.Is(err, errSendRequestConflict):
			if update {
				// The same questions were already sent under this ID: the
				// receipt proves it, so drop the waiting message and record no
				// failure.
				s.threadMarkTold(id, msg.RequestID)
				if derr := svc.store.DropPending(id, msg.RequestID); derr != nil {
					slog.Default().Warn("webbridge: a thread update could not be dropped", "thread", id, "err", derr)
				}
				svc.reset(id)
				s.threadUpdated()
				return
			}
			// A receipt already holds this request ID for different content, so
			// nothing proves this message was sent. Record why, then drop the
			// pending message without adding its text to the recent list.
			reason := fmt.Sprintf("request %s was already used for a different message", msg.RequestID)
			if _, uerr := svc.store.Update(id, func(r *threadRecord) bool {
				if r.Closed || r.Failure == reason {
					return false
				}
				r.Failure = reason
				return true
			}); uerr != nil {
				slog.Default().Warn("webbridge: thread failure could not be recorded", "thread", id, "err", uerr)
			}
			if derr := svc.store.DropPending(id, msg.RequestID); derr != nil {
				slog.Default().Warn("webbridge: thread message could not be dropped", "thread", id, "err", derr)
			}
			svc.reset(id)
			s.threadUpdated()
			return
		case errors.Is(err, errTurnInFlight), errors.Is(err, ErrIntakeDraining):
			// A turn in flight or a draining daemon leaves the message waiting;
			// the turn's end or the daemon's next pass delivers it.
			return
		default:
			reason := err.Error()
			if _, uerr := svc.store.Update(id, func(r *threadRecord) bool {
				if r.Closed || r.Failure == reason {
					return false
				}
				r.Failure = reason
				return true
			}); uerr != nil {
				slog.Default().Warn("webbridge: thread failure could not be recorded", "thread", id, "err", uerr)
			}
			svc.failed(id, now)
			if update {
				// The update cannot be delivered: drop it after the failure is
				// recorded, so the thread does not keep trying in place of
				// Factory watch.
				if derr := svc.store.DropPending(id, msg.RequestID); derr != nil {
					slog.Default().Warn("webbridge: a thread update could not be dropped", "thread", id, "err", derr)
				}
				svc.reset(id)
			}
			s.threadUpdated()
			return
		}
	}
	// The earlier failure is cleared before the turn starts, so a turn that is refused
	// at once cannot have its own failure cleared behind it. The message is still pending
	// here, so a crash before the dispatch sends it again.
	failure := ""
	if admission.dispatch == nil {
		// A replay runs nothing: what became of the send is already in its receipt.
		failure = s.threadSendFailure(current.SessionID, msg.RequestID)
	}
	if _, uerr := svc.store.Update(id, func(r *threadRecord) bool {
		if r.Closed {
			return false
		}
		changed := false
		if r.Failure != failure {
			r.Failure = failure
			changed = true
		}
		r.ActiveAt = svc.now().UTC()
		changed = true
		return changed
	}); uerr != nil {
		slog.Default().Warn("webbridge: thread activity could not be recorded", "thread", id, "err", uerr)
	}
	if failure != "" {
		s.threadKeepUnsent(svc, id, current.SessionID, msg)
	} else if uerr := svc.store.ClearUnsent(id); uerr != nil {
		slog.Default().Warn("webbridge: thread failed message could not be cleared", "thread", id, "err", uerr)
	}
	if admission.dispatch != nil {
		requestID := msg.RequestID
		go func() {
			admission.dispatch()
			s.threadKeepUnsent(svc, id, current.SessionID, msg)
			s.threadTurnEnded(id, current.SessionID, requestID)
		}()
	}
	if update {
		// Record that the update was handed to the thread before the pending
		// message is cleared: a crash between the two sends the same ID again,
		// and its receipt answers it.
		s.threadMarkTold(id, msg.RequestID)
	}
	if admission.replay {
		// A replay of a message already in a receipt must not add its text to
		// the recent list a second time.
		if err := svc.store.ResolveDeliveredPending(id, msg.RequestID); err != nil {
			slog.Default().Warn("webbridge: thread message could not be resolved", "thread", id, "err", err)
		}
	} else if err := svc.store.ClearPending(id, msg.RequestID); err != nil {
		slog.Default().Warn("webbridge: thread message could not be cleared", "thread", id, "err", err)
	}
	svc.reset(id)
	s.threadUpdated()
}

// threadFailureWords is a failure's reason without the transport's own words: it removes a
// leading "jsonrpc error <code>: ", "server error: " and "turn failed: ", in that order,
// each only when it is there. Anything else is answered as it is.
func threadFailureWords(reason string) string {
	s := reason
	if rest, ok := strings.CutPrefix(s, "jsonrpc error "); ok {
		if idx := strings.Index(rest, ": "); idx >= 0 && isThreadErrorCode(rest[:idx]) {
			s = rest[idx+2:]
		}
	}
	s = strings.TrimPrefix(s, "server error: ")
	s = strings.TrimPrefix(s, "turn failed: ")
	return s
}

// isThreadErrorCode reports whether s is a JSON-RPC error code: an optional minus and digits.
func isThreadErrorCode(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '-' {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// threadSendFailure is why the send's receipt says it failed, "" when it did not or when
// there is no receipt.
func (s *Server) threadSendFailure(sessionID, requestID string) string {
	if s == nil || sessionID == "" || requestID == "" {
		return ""
	}
	receipt, ok := s.receipts.lookup(sessionID, contract.SendOperationPrompt, requestID)
	if !ok {
		return ""
	}
	switch receipt.State {
	case contract.SendRefused, contract.SendUnknown:
		return receipt.Reason
	}
	return ""
}

// threadKeepUnsent keeps msg as the thread's failed message when its receipt says it
// failed. A write that fails is logged.
func (s *Server) threadKeepUnsent(svc *threadService, id, sessionID string, msg contract.PromptRequest) {
	if s.threadSendFailure(sessionID, msg.RequestID) == "" {
		return
	}
	if err := svc.store.PutUnsent(id, msg); err != nil {
		slog.Default().Warn("webbridge: thread failed message could not be kept", "thread", id, "err", err)
	}
}

// threadUnsent is the failed message a view shows: the person's message still waiting for
// an agent that did not start, else the kept one. nil unless rec has a Failure and is open.
func (s *Server) threadUnsent(rec threadRecord) *contract.ThreadUnsent {
	if rec.Closed || rec.Failure == "" {
		return nil
	}
	svc, err := s.threadAvailable()
	if err != nil {
		return nil
	}
	if pending, ok, err := svc.store.Pending(rec.ID); err == nil && ok && !threadIsUpdateID(pending.RequestID) {
		return threadUnsentView(pending)
	}
	if msg, ok, err := svc.store.Unsent(rec.ID); err == nil && ok {
		return threadUnsentView(msg)
	}
	return nil
}

// threadUnsentView is a message as the wire shows the failed one.
func threadUnsentView(msg contract.PromptRequest) *contract.ThreadUnsent {
	return &contract.ThreadUnsent{
		Text:        truncateThreadText(msg.Text, threadRecentLimit),
		Attachments: len(msg.Attachments),
	}
}

// threadTurnEnded records what the send's receipt says and the thread's new
// activity, takes the generated session title when the person has not named the
// thread, and wakes delivery for a message waiting behind the turn.
func (s *Server) threadTurnEnded(id, sessionID, requestID string) {
	svc, err := s.threadAvailable()
	if err != nil {
		return
	}
	failure := s.threadSendFailure(sessionID, requestID)
	title := ""
	if rec, gerr := svc.store.Get(id); gerr == nil && !rec.TitleByUser {
		rec.SessionID = sessionID
		title = s.threadSessionTitle(context.Background(), svc, rec)
	}
	now := svc.now().UTC()
	changed := false
	_, uerr := svc.store.Update(id, func(r *threadRecord) bool {
		if r.Closed {
			return false
		}
		changed = false
		if failure != "" && r.Failure != failure {
			r.Failure = failure
			changed = true
		}
		if !r.ActiveAt.Equal(now) {
			r.ActiveAt = now
			changed = true
		}
		if title != "" && !r.TitleByUser && r.Title != title {
			r.Title = title
			changed = true
		}
		return changed
	})
	if uerr == nil && changed {
		s.threadUpdated()
	}
	if err := s.threadSendAnswers(id); err != nil {
		slog.Default().Warn("webbridge: thread answers could not be sent", "thread", id, "err", err)
	}
	go s.threadDeliver(context.Background(), id)
}

// threadSessionTitle reads the generated title of the thread's session from
// the session listing, within a ten second limit. It answers empty when the
// person named the thread or no title is known.
func (s *Server) threadSessionTitle(ctx context.Context, svc *threadService, rec threadRecord) string {
	if rec.TitleByUser || rec.SessionID == "" || s.fleet == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := s.fleet.listRoot(ctx, svc.store.WorkDir(rec.ID))
	if err != nil {
		return ""
	}
	for _, row := range rows {
		if row.SessionID == rec.SessionID && strings.TrimSpace(row.Title) != "" {
			return strings.TrimSpace(row.Title)
		}
	}
	return ""
}

// threadTakeTitleWhileAsking stores the generated title of a thread whose
// session is waiting on a pending request. It reads once for each request ID,
// and a request whose title is not generated yet is asked again on a later
// pass.
func (s *Server) threadTakeTitleWhileAsking(ctx context.Context, svc *threadService, rec threadRecord) {
	if rec.SessionID == "" || rec.TitleByUser {
		return
	}
	reg, ok := s.threadRegistry(rec)
	if !ok {
		return
	}
	req, ok := reg.PendingRequest(rec.SessionID)
	if !ok {
		svc.forgetTitleRequest(rec.ID)
		return
	}
	if svc.titleTakenFor(rec.ID, req.ID) {
		return
	}
	title := s.threadSessionTitle(ctx, svc, rec)
	if title == "" {
		return
	}
	svc.markTitleTaken(rec.ID, req.ID)
	changed := false
	if _, uerr := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		if r.Closed || r.TitleByUser || r.Title == title {
			return false
		}
		r.Title = title
		changed = true
		return true
	}); uerr != nil {
		return
	}
	if changed {
		s.threadUpdated()
	}
}

// threadPass delivers every waiting message no turn is in the way of, and
// takes a generated title for a thread waiting on a pending request.
func (s *Server) threadPass(ctx context.Context) {
	svc, err := s.threadAvailable()
	if err != nil {
		return
	}
	for _, rec := range svc.store.List() {
		if ctx.Err() != nil {
			return
		}
		if rec.Closed {
			continue
		}
		if err := s.threadSendAnswers(rec.ID); err != nil {
			slog.Default().Warn("webbridge: thread answers could not be sent", "thread", rec.ID, "err", err)
		}
		if !svc.due(rec.ID, svc.now()) {
			continue
		}
		s.threadTakeTitleWhileAsking(ctx, svc, rec)
		if _, ok, err := svc.store.Pending(rec.ID); err != nil || !ok {
			continue
		}
		s.threadDeliver(ctx, rec.ID)
	}
}

// threadView is a record as the wire shows it, with its state worked out now.
// It never starts a child.
func (s *Server) threadView(rec threadRecord) contract.Thread {
	view := contract.Thread{
		ID:          rec.ID,
		Title:       rec.Title,
		ProjectIDs:  append([]string{}, rec.ProjectIDs...),
		Runner:      rec.Runner,
		SessionID:   rec.SessionID,
		RestartedAt: rec.RestartedAt,
		StartedBy:   rec.StartedBy,
		Host:        s.coordinatorHost(),
		Revision:    rec.Revision,
		CreatedAt:   rec.CreatedAt,
		ActiveAt:    rec.ActiveAt,
		ItemIDs:     append([]string(nil), rec.ItemIDs...),
	}
	view.Issue = factoryCloneIssue(rec.Issue)
	if view.ProjectIDs == nil {
		view.ProjectIDs = []string{}
	}
	if svc, err := s.threadAvailable(); err == nil {
		if docs, derr := svc.store.Documents(rec.ID); derr == nil {
			view.Documents = len(docs)
		}
		if !rec.Closed {
			if stored, qerr := svc.store.Questions(rec.ID); qerr == nil && stored.Open != nil {
				open := *stored.Open
				view.Questions = &open
			}
		}
	}
	view.Ready = s.threadReadyView(rec)
	items := s.threadItemsFor(rec.ID)
	if len(items) > 0 {
		view.Items = make([]contract.ThreadItem, 0, len(items))
		for _, item := range items {
			view.Items = append(view.Items, item.view)
		}
		view.Done = threadItemsDone(items)
	}
	view.State, view.Line = s.threadState(rec)
	view.Unsent = s.threadUnsent(rec)
	if view.State == contract.ThreadAsking {
		if reg, ok := s.threadRegistry(rec); ok {
			if req, ok := reg.PendingRequest(rec.SessionID); ok {
				view.Pending = &req
			}
		}
	}
	return view
}

// threadState works out where a thread stands from its record and its live
// session: closed, then a pending ask, then a failure, then a running turn or a
// waiting message, else idle.
func (s *Server) threadState(rec threadRecord) (contract.ThreadState, string) {
	if rec.Closed {
		return contract.ThreadClosed, "Closed"
	}
	if rec.SessionID != "" {
		if reg, ok := s.threadRegistry(rec); ok {
			if req, ok := reg.PendingRequest(rec.SessionID); ok {
				if req.Kind == contract.PendingQuestion {
					if line := threadQuestionLine(req.Params); line != "" {
						return contract.ThreadAsking, line
					}
					return contract.ThreadAsking, "Waiting for your reply"
				}
				return contract.ThreadAsking, "Waiting for your approval"
			}
		}
	}
	if svc, err := s.threadAvailable(); err == nil {
		if stored, qerr := svc.store.Questions(rec.ID); qerr == nil && stored.Open != nil {
			n := len(stored.Open.Questions)
			if n == 1 {
				return contract.ThreadAsking, "1 question for you"
			}
			return contract.ThreadAsking, fmt.Sprintf("%d questions for you", n)
		}
	}
	if rec.Failure != "" {
		return contract.ThreadFailed, threadFailureWords(rec.Failure)
	}
	if svc, err := s.threadAvailable(); err == nil {
		if _, ok, err := svc.store.Pending(rec.ID); err == nil && ok {
			return contract.ThreadWorking, "Working"
		}
	}
	if rec.SessionID != "" {
		if reg, ok := s.threadRegistry(rec); ok {
			if info, tracked := reg.lookup(rec.SessionID); tracked && info.Busy {
				return contract.ThreadWorking, "Working"
			}
		}
	}
	if card := s.threadReadyView(rec); card != nil {
		switch card.State {
		case contract.ThreadReadyOpen:
			line := fmt.Sprintf("%d plans ready for you", len(card.Plans))
			if len(card.Plans) == 1 {
				line = "1 plan ready for you"
			}
			return contract.ThreadPlansReady, line
		case contract.ThreadReadyChanged:
			return contract.ThreadPlansReady, "The plans changed since they were shown"
		case contract.ThreadReadyPartial:
			submitted := 0
			for _, plan := range card.Plans {
				if plan.ItemID != "" {
					submitted++
				}
			}
			return contract.ThreadPlansReady, fmt.Sprintf("%d of %d plans submitted", submitted, len(card.Plans))
		case contract.ThreadReadyDone:
			if line := threadItemsLine(s.threadItemsFor(rec.ID)); line != "" {
				return contract.ThreadIdle, line
			}
			started := 0
			for _, plan := range card.Plans {
				if plan.Started || plan.Problem == threadReadyEditedDraft {
					started++
				}
			}
			if card.Press == contract.ThreadPressStart {
				return contract.ThreadIdle, fmt.Sprintf("Started %d items", started)
			}
			return contract.ThreadIdle, fmt.Sprintf("Created %d drafts", len(card.Plans))
		}
	}
	if line := threadItemsLine(s.threadItemsFor(rec.ID)); line != "" {
		return contract.ThreadIdle, line
	}
	return contract.ThreadIdle, "Waiting for your reply"
}

// threadQuestionLine is the first line of a question request, cut to 120 runes.
func threadQuestionLine(params json.RawMessage) string {
	if len(params) == 0 {
		return ""
	}
	var payload struct {
		Questions []struct {
			Question string `json:"question"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(params, &payload); err != nil {
		return ""
	}
	for _, question := range payload.Questions {
		text := strings.TrimSpace(question.Question)
		if text == "" {
			continue
		}
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = strings.TrimSpace(text[:idx])
		}
		return truncateThreadRunes(text, 120)
	}
	return ""
}

func truncateThreadRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// threadRoutes registers the thread endpoints.
func (s *Server) threadRoutes() {
	s.mux.HandleFunc("GET /api/threads", s.threadList)
	s.mux.HandleFunc("POST /api/threads", s.threadCreate)
	s.mux.HandleFunc("GET /api/threads/{id}", s.threadGet)
	s.mux.HandleFunc("PATCH /api/threads/{id}", s.threadRename)
	s.mux.HandleFunc("GET /api/threads/{id}/documents", s.threadDocumentsList)
	s.mux.HandleFunc("GET /api/threads/{id}/progress", s.threadProgress)
	s.mux.HandleFunc("GET /api/threads/{id}/documents/{document}", s.threadDocumentGet)
	s.mux.HandleFunc("POST /api/threads/{id}/messages", s.threadMessage)
	s.mux.HandleFunc("POST /api/threads/{id}/questions/{set}/answers", s.threadAnswersRoute)
	s.mux.HandleFunc("POST /api/threads/{id}/resend", s.threadResend)
	s.mux.HandleFunc("POST /api/threads/{id}/open", s.threadOpen)
	s.mux.HandleFunc("POST /api/threads/{id}/close", s.threadClose)
	s.mux.HandleFunc("DELETE /api/threads/{id}", s.threadDelete)
	s.mux.HandleFunc("POST /api/threads/{id}/ready/{card}/press", s.threadReadyPressRoute)
	s.mux.HandleFunc("POST /api/threads/{id}/ready/{card}/crew", s.threadReadyCrewRoute)
	s.mux.HandleFunc("POST /api/threads/{id}/ready/{card}/close", s.threadReadyCloseRoute)
	s.mux.HandleFunc("GET /api/issue-plans", s.issuePlanList)
	s.mux.HandleFunc("POST /api/issue-plans", s.issuePlanStart)
	s.mux.HandleFunc("POST /api/issue-plans/drop", s.issuePlanDrop)
}

// threadRunnerRefusal refuses a thread's runner with the reason in words.
type threadRunnerRefusal struct{ message string }

func (e threadRunnerRefusal) Error() string { return e.message }
func (e threadRunnerRefusal) Unwrap() error { return errThreadUnsupportedRunner }

// validateThreadRunner answers whether runner can run a thread on this host:
// it must be configured and Marshal must have proved it can be limited.
func (s *Server) validateThreadRunner(ctx context.Context, runner string) error {
	if s.fleet == nil {
		return ErrCoordinatorUnavailable
	}
	raw, err := s.fleet.controlCall(ctx, "config/external_agents", map[string]any{}, false)
	if err != nil {
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			return threadRunnerRefusal{message: "This daemon's marshal cannot run external agents yet."}
		}
		// The control agent is not answering, rather than refusing this
		// runner: a client distinguishes it from a bad runner.
		return fmt.Errorf("%w: %v", ErrCoordinatorUnavailable, err)
	}
	var answer contract.ExternalAgents
	if err := json.Unmarshal(raw, &answer); err != nil {
		// Decoding the control agent's answer failed, not the runner choice.
		return fmt.Errorf("%w: decode the external agents answer: %v", ErrCoordinatorUnavailable, err)
	}
	entry, ok := answer.Agents[runner]
	if !ok {
		return threadRunnerRefusal{message: runner + " is not configured."}
	}
	if !entry.Plans {
		message := entry.PlansProblem
		if message == "" {
			message = "Marshal has not tested planning with this agent yet."
		}
		return threadRunnerRefusal{message: message}
	}
	return nil
}

// writeThreadError maps a thread error onto the statuses a client distinguishes.
func writeThreadError(w http.ResponseWriter, err error) {
	status, code := http.StatusBadRequest, "invalid_input"
	var accountOwner ErrAccountOwner
	var threadPermission ErrThreadPermission
	var unsupported ErrUnsupported
	switch {
	case errors.As(err, &accountOwner):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": accountOwner.Error(), "code": "account_owner"})
		return
	case errors.As(err, &threadPermission):
		writeJSON(w, http.StatusForbidden, contract.ThreadPermissionRefusal{
			Error:    threadPermission.Error(),
			Code:     contract.SpawnAgentNotAllowed,
			Agent:    threadPermission.Title,
			Projects: threadPermission.Roots,
		})
		return
	case errors.As(err, &unsupported) && unsupported.Feature == "external_agents":
		// The control agent cannot answer the external agents list (an older
		// marshal), as validateThreadRunner reports the same case. Any other
		// unsupported feature keeps its own answer below.
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "unsupported_runner",
			"message": "This daemon's marshal cannot run external agents yet.",
		})
		return
	case errors.Is(err, errThreadNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, errThreadConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, errThreadClosed):
		status, code = http.StatusConflict, "closed"
	case errors.Is(err, errThreadBusy):
		status, code = http.StatusConflict, "busy"
	case errors.Is(err, errThreadUnknownProject):
		status, code = http.StatusBadRequest, "unknown_project"
	case errors.Is(err, errThreadUnsupportedRunner):
		status, code = http.StatusBadRequest, "unsupported_runner"
	case errors.Is(err, errThreadDocumentUnknown):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, errThreadDocumentStale):
		status, code = http.StatusConflict, "stale"
	case errors.Is(err, errThreadSubmitted):
		status, code = http.StatusConflict, "submitted"
	case errors.Is(err, errThreadReadyUnknown):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, errThreadReadyChanged):
		status, code = http.StatusConflict, "changed"
	case errors.Is(err, errThreadReadyPressed):
		status, code = http.StatusConflict, "pressed"
	case errors.Is(err, errThreadDocument):
		status, code = http.StatusBadRequest, "invalid_document"
	case errors.Is(err, ErrCoordinatorUnavailable):
		status, code = http.StatusServiceUnavailable, "unavailable"
	}
	body := map[string]string{"error": code}
	if errors.Is(err, errThreadUnsupportedRunner) && err != errThreadUnsupportedRunner {
		body["message"] = err.Error()
	}
	writeJSON(w, status, body)
}

func (s *Server) threadList(w http.ResponseWriter, _ *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	recs := svc.store.List()
	out := contract.ThreadList{Threads: make([]contract.Thread, 0, len(recs)), Host: s.coordinatorHost(), Watch: s.watchAsk()}
	for _, rec := range recs {
		// A thread of unlisted projects is not shown; a Factory watch thread
		// names no project and is always listed (remove-project R4).
		if !s.threadListed(rec) {
			continue
		}
		out.Threads = append(out.Threads, s.threadView(rec))
	}
	sort.SliceStable(out.Threads, func(i, j int) bool {
		if !out.Threads[i].ActiveAt.Equal(out.Threads[j].ActiveAt) {
			return out.Threads[i].ActiveAt.After(out.Threads[j].ActiveAt)
		}
		return out.Threads[i].ID < out.Threads[j].ID
	})
	writeJSON(w, http.StatusOK, out)
}

// watchAsk returns the request the host's primary conversation is parked on,
// or nil when there is no such conversation, its child is not running, or it
// waits for nothing. It starts nothing.
func (s *Server) watchAsk() *contract.WatchAsk {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return nil
	}
	tasks, err := svc.store.List()
	if err != nil {
		return nil
	}
	for _, task := range tasks {
		if !task.Primary || task.SessionID == "" {
			continue
		}
		workDir, err := svc.store.WorkDir(task.ID)
		if err != nil || workDir == "" {
			return nil
		}
		pc := s.fleet.projectChild(workDir)
		if pc == nil {
			return nil
		}
		pc.mu.Lock()
		reg := pc.reg
		pc.mu.Unlock()
		if reg == nil {
			return nil
		}
		pending, ok := reg.PendingRequest(task.SessionID)
		if !ok {
			return nil
		}
		return &contract.WatchAsk{SessionID: task.SessionID, Pending: pending}
	}
	return nil
}

func (s *Server) threadCreate(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	var body contract.ThreadCreateRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if runner := strings.TrimSpace(body.Runner); runner != "" {
		if err := s.validateThreadRunner(r.Context(), runner); err != nil {
			writeThreadError(w, err)
			return
		}
		body.Runner = runner
	}
	if projectID := strings.TrimSpace(body.ProjectID); projectID != "" {
		if s.fleet == nil || s.fleet.ws == nil {
			writeThreadError(w, errThreadUnknownProject)
			return
		}
		if _, ok := s.fleet.ws.ProjectRootByID(projectID); !ok {
			writeThreadError(w, errThreadUnknownProject)
			return
		}
	}
	// A thread starts with a message, so its account's owner and the projects'
	// permission are asked before the thread is stored, as threadMessage asks
	// for every later one (T8).
	var projectIDs []string
	if projectID := strings.TrimSpace(body.ProjectID); projectID != "" {
		projectIDs = []string{projectID}
	}
	if err := s.checkThreadSender(r.Context(), body.Runner, projectIDs, requestActor(r.Context())); err != nil {
		writeThreadError(w, err)
		return
	}
	rec, created, err := svc.store.Create(body, requestActor(r.Context()))
	if err != nil {
		writeThreadError(w, err)
		return
	}
	svc.reset(rec.ID)
	s.threadUpdated()
	s.threadWake()
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, s.threadView(rec))
}

func (s *Server) threadGet(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	rec, err := svc.store.Get(r.PathValue("id"))
	if err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.threadView(rec))
}

func (s *Server) threadRename(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	var body contract.ThreadRenameRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" || len([]rune(title)) > threadTitleLimit {
		writeThreadError(w, fmt.Errorf("%w: title is required and at most %d characters", errThreadInput, threadTitleLimit))
		return
	}
	rec, err := svc.store.Update(r.PathValue("id"), func(rec *threadRecord) bool {
		if rec.Title == title && rec.TitleByUser {
			return false
		}
		rec.Title = title
		rec.TitleByUser = true
		return true
	})
	if err != nil {
		writeThreadError(w, err)
		return
	}
	s.threadUpdated()
	writeJSON(w, http.StatusOK, s.threadView(rec))
}

func (s *Server) threadMessage(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	raw, readErr := readBoundedBodyLimit(r, maxPromptBodyBytes)
	var msg contract.PromptRequest
	if readErr != nil || decodeInto(raw, &msg) != nil {
		writeThreadError(w, fmt.Errorf("%w: invalid JSON body", errThreadInput))
		return
	}
	if !validCoordinatorRequestID(strings.TrimSpace(msg.RequestID)) {
		writeThreadError(w, fmt.Errorf("%w: requestId is required", errThreadInput))
		return
	}
	if strings.TrimSpace(msg.Text) == "" {
		writeThreadError(w, fmt.Errorf("%w: text is required", errThreadInput))
		return
	}
	id := r.PathValue("id")
	// A thread's runner is fixed at creation, so whose account it uses and the
	// projects' permission can be checked before the per-thread lock: the
	// control-agent reads must not stall this thread's delivery while they run.
	pre, preErr := svc.store.Get(id)
	var senderErr error
	if preErr == nil {
		senderErr = s.checkThreadSender(r.Context(), pre.Runner, pre.ProjectIDs, requestActor(r.Context()))
	}
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	if rec.Closed {
		writeThreadError(w, errThreadClosed)
		return
	}
	if senderErr == nil && preErr != nil {
		senderErr = s.checkThreadSender(r.Context(), rec.Runner, rec.ProjectIDs, requestActor(r.Context()))
	}
	if senderErr != nil {
		writeThreadError(w, senderErr)
		return
	}
	if err := svc.store.PutPending(id, msg); err != nil {
		writeThreadError(w, err)
		return
	}
	svc.reset(id)
	s.threadUpdated()
	s.threadWake()
	if rec, err = svc.store.Get(id); err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.threadView(rec))
}

// threadResend is POST /api/threads/{id}/resend.
func (s *Server) threadResend(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	raw, readErr := readBoundedBodyLimit(r, maxPromptBodyBytes)
	var body contract.ThreadResendRequest
	if readErr != nil || decodeInto(raw, &body) != nil {
		writeThreadError(w, fmt.Errorf("%w: invalid JSON body", errThreadInput))
		return
	}
	requestID := strings.TrimSpace(body.RequestID)
	if !validCoordinatorRequestID(requestID) {
		writeThreadError(w, fmt.Errorf("%w: requestId is required", errThreadInput))
		return
	}
	id := r.PathValue("id")
	pre, preErr := svc.store.Get(id)
	var senderErr error
	if preErr == nil {
		senderErr = s.checkThreadSender(r.Context(), pre.Runner, pre.ProjectIDs, requestActor(r.Context()))
	}
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	if rec.Closed {
		writeThreadError(w, errThreadClosed)
		return
	}
	if senderErr == nil && preErr != nil {
		senderErr = s.checkThreadSender(r.Context(), rec.Runner, rec.ProjectIDs, requestActor(r.Context()))
	}
	if senderErr != nil {
		writeThreadError(w, senderErr)
		return
	}
	pending, hasPending, err := svc.store.Pending(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	if hasPending && !threadIsUpdateID(pending.RequestID) {
		// A person's message is still pending: leave it there.
	} else if msg, ok, uerr := svc.store.Unsent(id); uerr != nil {
		writeThreadError(w, uerr)
		return
	} else if ok {
		msg.RequestID = requestID
		if err := svc.store.PutPending(id, msg); err != nil {
			writeThreadError(w, err)
			return
		}
		if err := svc.store.ClearUnsent(id); err != nil {
			writeThreadError(w, err)
			return
		}
	} else {
		// Nothing to send: a repeated press is safe.
		if rec, err = svc.store.Get(id); err != nil {
			writeThreadError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.threadView(rec))
		return
	}
	if rec, err = svc.store.Update(id, func(r *threadRecord) bool {
		if r.Closed || r.Failure == "" {
			return false
		}
		r.Failure = ""
		return true
	}); err != nil {
		writeThreadError(w, err)
		return
	}
	svc.reset(id)
	s.threadUpdated()
	s.threadWake()
	writeJSON(w, http.StatusAccepted, s.threadView(rec))
}

func (s *Server) threadOpen(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	id := r.PathValue("id")
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	if !rec.Closed {
		_, updated, _ := s.threadEnsure(r.Context(), rec)
		rec = updated
		s.threadUpdated()
	}
	writeJSON(w, http.StatusOK, s.threadView(rec))
}

func (s *Server) threadClose(w http.ResponseWriter, r *http.Request) {
	rec, err := s.threadCloseNow(r.PathValue("id"))
	if err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.threadView(rec))
}

// threadCloseNow closes an open thread for good, with its card and its access.
// The caller does not hold the thread's lock.
func (s *Server) threadCloseNow(id string) (threadRecord, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return threadRecord{}, err
	}
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		return threadRecord{}, err
	}
	if !rec.Closed {
		updated, uerr := svc.store.Update(id, func(rec *threadRecord) bool {
			if rec.Closed {
				return false
			}
			rec.Closed = true
			rec.Failure = ""
			return true
		})
		if uerr != nil {
			return threadRecord{}, uerr
		}
		rec = updated
		s.threadUpdated()
		s.threadCancelAndClose(rec)
	}
	if stored, ok, rerr := svc.store.Ready(id); rerr == nil && ok && !stored.Closed && stored.Card.Press == "" {
		stored.Closed = true
		if perr := svc.store.PutReady(id, stored); perr == nil {
			s.threadUpdated()
		}
	}
	s.revokeThreadAccess(id)
	return rec, nil
}

// threadCancelAndClose cancels a running turn and closes the thread's session
// when its child is live.
func (s *Server) threadCancelAndClose(rec threadRecord) {
	reg, ok := s.threadRegistry(rec)
	if !ok || rec.SessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if info, tracked := reg.lookup(rec.SessionID); tracked && info.Busy {
		if err := reg.Cancel(ctx, rec.SessionID); err != nil && !errors.Is(err, ErrUnknownSession) {
			slog.Default().Warn("webbridge: cancel a closed thread's turn", "thread", rec.ID, "err", err)
		}
	}
	if err := reg.Close(ctx, rec.SessionID); err != nil && !errors.Is(err, ErrUnknownSession) {
		slog.Default().Warn("webbridge: close a closed thread's session", "thread", rec.ID, "err", err)
	}
}

func (s *Server) threadDelete(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	id := r.PathValue("id")
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	// A thread is refused deletion only while an item it submitted is still
	// open: once every one is closed or discarded it can go (remove-project
	// R10). An item the factory cannot read is refused rather than assumed
	// finished, so work that may still be open keeps its thread.
	if len(rec.ItemIDs) > 0 && s.factory == nil {
		writeThreadError(w, errThreadSubmitted)
		return
	}
	for _, itemID := range rec.ItemIDs {
		item, ierr := s.factory.Get(itemID)
		if errors.Is(ierr, ErrFactoryNotFound) {
			continue
		}
		if ierr != nil {
			slog.Default().Warn("webbridge: read a thread's submitted item", "thread", id, "item", itemID, "err", ierr)
			writeThreadError(w, errThreadSubmitted)
			return
		}
		if item.State != "closed" && item.State != "discarded" {
			writeThreadError(w, errThreadSubmitted)
			return
		}
	}
	if stored, ok, rerr := svc.store.Ready(id); rerr == nil && ok && stored.Card.Press != "" {
		writeThreadError(w, errThreadSubmitted)
		return
	}
	if !rec.Closed {
		if updated, uerr := svc.store.Update(id, func(rec *threadRecord) bool {
			if rec.Closed {
				return false
			}
			rec.Closed = true
			return true
		}); uerr == nil {
			rec = updated
		}
	}
	s.revokeThreadAccess(id)
	if s.fleet != nil {
		workDir := svc.store.WorkDir(id)
		if pc := s.fleet.projectChild(workDir); pc != nil {
			pc.mu.Lock()
			ready, reg, child := pc.ready, pc.reg, pc.child
			pc.mu.Unlock()
			if ready && reg != nil && child != nil && !child.ended() && rec.SessionID != "" && reg.tracked(rec.SessionID) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				if derr := reg.Delete(ctx, rec.SessionID); derr != nil && !errors.Is(derr, ErrUnknownSession) {
					slog.Default().Warn("webbridge: delete a thread's session", "thread", id, "err", derr)
				}
				cancel()
			}
			pc.stop()
			s.fleet.forgetProjectChild(pc)
		}
	}
	if err := svc.store.Delete(id); err != nil {
		writeThreadError(w, err)
		return
	}
	svc.reset(id)
	s.threadUpdated()
	w.WriteHeader(http.StatusNoContent)
}
