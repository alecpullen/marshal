package acp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
)

// DrainEnv names the drain a supervising process was already in when it
// started this one. A child created during a drain reads it at host
// construction, so its gate is closed before it exposes a viewer socket or
// answers a connection: the work it was created for joins the drain rather than
// starting on an open gate.
const DrainEnv = "MARSHAL_ACP_DRAIN_ID"

// drainGate is a process's admission gate (durable restart, plan 2 task 1): one
// gate per ACP process, shared by every connection and every session it serves.
// It is built with the host, before any listener is ready, and it outlives every
// connection.
//
// Admission, installation, enumeration and the final-empty acknowledgement all
// take g.mu, so an operation admitted as the fence goes in is either in the
// membership the draining report shows or refused by it — never unaccounted
// between them.
//
// A continuation (task 2) is minted through the same lock: the parent's
// reservation and the child's new member are one decision, so a child registers
// while its parent is still admitted and a child whose parent already finished is
// refused.
type drainGate struct {
	mu sync.Mutex

	// boot names this process generation: a supervisor invalidates an owner's
	// acknowledgement when it changes.
	boot string
	// epoch advances with every transition and every membership change.
	epoch uint64
	// id is the drain currently installed, "" while the gate is open.
	id string
	// thawed is the last drain this process withdrew, so a retried withdrawal
	// answers as the first one did.
	thawed string
	// nextSeq numbers admissions, so the membership is reported in the order
	// the operations were admitted.
	nextSeq uint64
	members map[uint64]acpwire.DrainMember
	// watches holds each armed watch's ownership, by session and watch name, so
	// a wake can be attributed to the watch that issued it (task 3).
	watches map[string]*watchHold
}

// newDrainGate builds a process's gate. A process started during a drain enters
// it here, before anything is served.
func newDrainGate() *drainGate {
	g := &drainGate{
		boot:    newDrainBootID(),
		members: make(map[uint64]acpwire.DrainMember),
		watches: make(map[string]*watchHold),
	}
	if id := os.Getenv(DrainEnv); id != "" {
		g.install(id)
	}
	return g
}

// newDrainBootID names one process generation.
func newDrainBootID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("boot-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// drainReservation is one admitted operation's place in the membership. It is
// released when the operation has crossed a safe boundary.
//
// It is also the process's answer to session.WorkReservation: a registration
// path adopts it for a root operation, mints a continuation's admission from it
// while it is live, and gives it back when the work it covers finishes. That is
// what carries one owner-minted identity from a submission through every
// continuation it starts — a delegated child, a managed command, a detached
// command that outlives the turn that launched it — so a drain's blockers and a
// project's work state name the same work.
type drainReservation struct {
	gate *drainGate
	seq  uint64
	// sessionID is the session the admitted operation was submitted on, carried
	// onto every continuation so a blocker names the right conversation.
	sessionID string
	// adopted marks a reservation a registered operation took over: the call that
	// admitted it no longer releases it, and the operation's own end gives it
	// back.
	adopted atomic.Bool
	once    sync.Once
	// wake is the watch wake this reservation was minted for, nil for a root
	// admission. A delivery that starts no run puts the wake back rather than
	// swallowing the fire it was issued for.
	wake *drainWake
}

// Adopt takes the reservation over for a registered root operation.
func (r *drainReservation) Adopt() {
	if r == nil {
		return
	}
	r.adopted.Store(true)
}

// Continue mints a descendant's admission from this one, as a member of the
// gate named by kind. It fails once this reservation has been released: a
// continuation can start only while its parent still holds a live admission.
func (r *drainReservation) Continue(kind string) (session.WorkReservation, error) {
	if r == nil || r.gate == nil {
		return nil, nil
	}
	g := r.gate
	g.mu.Lock()
	defer g.mu.Unlock()
	child, err := g.continueLocked(r, kind)
	if err != nil || child == nil {
		return nil, err
	}
	return child, nil
}

// continueLocked is Continue with the gate's lock already held, so a
// continuation can be minted inside the same critical section that decides
// something else about its parent.
func (g *drainGate) continueLocked(parent *drainReservation, kind string) (*drainReservation, error) {
	if _, live := g.members[parent.seq]; !live {
		return nil, fmt.Errorf("acp: the operation this work continues has already finished")
	}
	g.nextSeq++
	seq := g.nextSeq
	g.members[seq] = acpwire.DrainMember{Kind: kind, SessionID: parent.sessionID}
	g.epoch++
	return &drainReservation{gate: g, seq: seq, sessionID: parent.sessionID}, nil
}

// Release gives the admission back. It is idempotent.
func (r *drainReservation) Release() {
	r.release()
}

// releaseIfUnadopted is the submitting call's release: a reservation a
// registered operation adopted belongs to that work now, so the call that
// admitted the operation must not release it on return. A wake's reservation
// that no run adopted goes back to pending instead, so the fire it was issued
// for stays visible.
func (r *drainReservation) releaseIfUnadopted() {
	if r == nil || r.adopted.Load() {
		return
	}
	if r.wake != nil {
		r.gate.settleWake(r)
		return
	}
	r.release()
}

// release gives the reservation's place in the membership back. A nil
// reservation and a repeated release are no-ops.
//
// A wake's release also clears the watch's pending-wake slot: the run that
// adopted it has finished, so the next fire the watch issues mints a fresh wake
// rather than folding into one that is already spent.
func (r *drainReservation) release() {
	if r == nil || r.gate == nil {
		return
	}
	r.once.Do(func() {
		g := r.gate
		g.mu.Lock()
		defer g.mu.Unlock()
		if _, ok := g.members[r.seq]; !ok {
			return
		}
		delete(g.members, r.seq)
		g.epoch++
		if w := r.wake; w != nil {
			if h := w.hold; h != nil && h.wake == w {
				h.wake = nil
				g.forgetLocked(h)
			}
		}
	})
}

// admit reserves one independently submitted operation on the gate. It is
// called before the operation's first side effect: an admitted operation is in
// the membership a drain reports, and one refused here has started nothing and
// may be submitted again once the drain is withdrawn.
func (g *drainGate) admit(kind, sessionID string) (*drainReservation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.id != "" {
		return nil, acpwire.DrainRefusalError(g.id)
	}
	g.nextSeq++
	seq := g.nextSeq
	g.members[seq] = acpwire.DrainMember{Kind: kind, SessionID: sessionID}
	g.epoch++
	return &drainReservation{gate: g, seq: seq, sessionID: sessionID}, nil
}

// ── Watch ownership (task 3) ─────────────────────────────────────────────
//
// An armed watch is a member for as long as it is armed: a repeating watch can
// hold a drain open indefinitely, and the ordinary stop control is how an
// operator releases it. A resume-bearing fire mints a wake as a continuation of
// that admission, so the run the wake's delivery starts continues the same
// owner identity — and the wake keeps its own place once the watch that issued
// it has settled (a one-shot fire removes the watch before the delivery runs).

// watchHold is one armed watch's place in the membership: the reservation its
// registration won, and the wake it issued that no delivery has claimed yet.
type watchHold struct {
	sessionID string
	name      string
	watchID   string
	// res is the watch's own admission, nil once the watch has left active
	// membership (a one-shot fire, a stop, or a close).
	res *drainReservation
	// wake is the watch's one pending wake. A fire while a wake is pending or
	// being delivered folds into it, exactly as the session's resume latch is
	// replaced on write.
	wake *drainWake
}

// drainWake is one fired, still-undelivered wake: a continuation of the
// admission of the watch that issued it, claimed atomically by the delivery
// that runs it.
type drainWake struct {
	hold   *watchHold
	name   string
	repeat bool
	seq    uint64
	// taken marks a wake a delivery has claimed: the run it starts owns the
	// reservation from then on.
	taken bool
	res   *drainReservation
}

// watchKey names one watch's place in the gate: the session that owns it and the
// manager's (deduped) name for it, which is the name its fires and its
// deliveries carry.
func watchKey(sessionID, name string) string { return sessionID + "\x00" + name }

// holdWatch gives a watch's registration admission to the watch it armed. It is
// called before the watch is armed, so a fire the watch issues at once is still
// attributed to it.
func (g *drainGate) holdWatch(res *drainReservation, sessionID, name string) *watchHold {
	if g == nil || res == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	h := g.watches[watchKey(sessionID, name)]
	if h == nil {
		h = &watchHold{sessionID: sessionID}
		g.watches[watchKey(sessionID, name)] = h
	}
	h.name = name
	h.res = res
	// The watch's own lifetime owns the admission, not the call that admitted it.
	res.Adopt()
	return h
}

// dropWatch gives a registration's admission back when the watch it was for
// never armed.
func (g *drainGate) dropWatch(h *watchHold) {
	if g == nil || h == nil {
		return
	}
	g.mu.Lock()
	res := h.res
	h.res = nil
	g.forgetLocked(h)
	g.mu.Unlock()
	if res != nil {
		res.Release()
	}
}

// nameWatch binds the identity the watch manager assigned to the hold
// registered for it, so the watch's fires are attributed to the right place.
func (g *drainGate) nameWatch(h *watchHold, id, name string) {
	if g == nil || h == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if name != "" && name != h.name {
		if g.watches[watchKey(h.sessionID, h.name)] == h {
			delete(g.watches, watchKey(h.sessionID, h.name))
		}
		h.name = name
		g.watches[watchKey(h.sessionID, name)] = h
	}
	h.watchID = id
}

// watchEvent carries one watch event into the gate: a resume-bearing fire notes
// the wake its delivery runs, and a terminal transition gives the watch's own
// admission back while the wake it already issued keeps its place.
func (g *drainGate) watchEvent(sessionID, watchID, name string, resume, repeat, terminal bool) {
	if g == nil || (!resume && !terminal) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	h := g.findWatchLocked(sessionID, watchID, name)
	if h == nil {
		return
	}
	if resume {
		g.noteWakeLocked(h, repeat)
	}
	if terminal {
		g.settleWatchLocked(h)
	}
}

// noteWakeLocked records the wake a resume-bearing fire issued, as a
// continuation of the watch's own admission.
func (g *drainGate) noteWakeLocked(h *watchHold, repeat bool) {
	if h.wake != nil || h.res == nil {
		// One wake per watch, and a watch that already settled has nothing to
		// continue: a fire that finds either is folded into what is there.
		return
	}
	res, err := g.continueLocked(h.res, "a watch wake")
	if err != nil || res == nil {
		return
	}
	w := &drainWake{hold: h, name: h.name, repeat: repeat, seq: res.seq, res: res}
	res.wake = w
	h.wake = w
}

// settleWatchLocked gives the watch's own admission back when it leaves active
// membership. A wake it already issued keeps its own admission, so a one-shot
// watch's fire is still delivered after the watch itself is gone.
func (g *drainGate) settleWatchLocked(h *watchHold) {
	res := h.res
	h.res = nil
	if res != nil {
		delete(g.members, res.seq)
		g.epoch++
	}
	g.forgetLocked(h)
}

// forgetLocked drops a hold that no longer keeps anything the gate waits for.
// The gate's lock must be held.
func (g *drainGate) forgetLocked(h *watchHold) {
	if h == nil || h.res != nil {
		return
	}
	if h.wake != nil {
		if _, live := g.members[h.wake.seq]; live {
			return
		}
		h.wake = nil
	}
	if g.watches[watchKey(h.sessionID, h.name)] == h {
		delete(g.watches, watchKey(h.sessionID, h.name))
	}
}

// findWatchLocked resolves one watch's hold, by ID when the caller has one (a
// watch event) and by name otherwise (a client's claim, which names the watch).
// The gate's lock must be held.
func (g *drainGate) findWatchLocked(sessionID, watchID, name string) *watchHold {
	if watchID != "" {
		for _, h := range g.watches {
			if h.sessionID == sessionID && h.watchID == watchID {
				return h
			}
		}
	}
	if name != "" {
		return g.watches[watchKey(sessionID, name)]
	}
	return nil
}

// consumeWake atomically takes the pending wake one watch issued, so exactly one
// delivery runs one fire. A watch this process never armed has no wake, so a
// client that names it consumes nothing and is submitted as ordinary work —
// which is what "the viewer claims only a wake the owner issued" means.
func (g *drainGate) consumeWake(sessionID, name string) *drainReservation {
	if g == nil || name == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	h := g.findWatchLocked(sessionID, "", name)
	if h == nil || h.wake == nil || h.wake.taken {
		return nil
	}
	if _, live := g.members[h.wake.seq]; !live {
		return nil
	}
	h.wake.taken = true
	return h.wake.res
}

// armedWatch reports whether the gate holds a place for sessionID's named watch.
// A delivery that finds no wake to claim reads it to tell "another handler has
// already taken this fire" — in which case a second run would double-deliver it —
// from "no owner issued a wake at all", where ordinary admission applies.
func (g *drainGate) armedWatch(sessionID, name string) bool {
	if g == nil || name == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.findWatchLocked(sessionID, "", name) != nil
}

// settleWake settles a claimed wake's admission after the delivery it was
// claimed for: a run that adopted the reservation is the work's own and gives it
// back when it ends, and a delivery that started no run puts the wake back, so
// the fire it was issued for stays visible and is delivered later.
func (g *drainGate) settleWake(res *drainReservation) {
	if g == nil || res == nil || res.adopted.Load() {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	w := res.wake
	if w == nil {
		return
	}
	if h := w.hold; h != nil && h.wake == w {
		if _, live := g.members[w.seq]; live {
			w.taken = false
			return
		}
		h.wake = nil
		g.forgetLocked(h)
	}
}

// stopWatch gives an explicitly stopped watch up: its own admission and any wake
// nobody has delivered yet. The stop controls stay available during a drain, so
// this is how an operator releases a watch that would otherwise hold the process
// open indefinitely.
func (g *drainGate) stopWatch(sessionID, watchID, name string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	h := g.findWatchLocked(sessionID, watchID, name)
	if h == nil {
		g.mu.Unlock()
		return
	}
	res := h.res
	h.res = nil
	var wakeRes *drainReservation
	if h.wake != nil && !h.wake.taken {
		// A claimed wake belongs to the run it was consumed for; an undelivered
		// one goes with the watch the operator stopped.
		wakeRes = h.wake.res
		h.wake = nil
	}
	g.forgetLocked(h)
	g.mu.Unlock()
	if res != nil {
		res.Release()
	}
	if wakeRes != nil {
		wakeRes.Release()
	}
}

// closed reports whether a drain has the gate shut.
func (g *drainGate) closed() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.id != ""
}

// install closes the gate for id. Installing the gate's current drain again
// changes nothing; installing a different one replaces it, and the older ID can
// no longer withdraw the gate.
func (g *drainGate) install(id string) acpwire.DrainState {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.id != id {
		g.id = id
		g.epoch++
	}
	return g.stateLocked()
}

// state reports the gate as it stands.
func (g *drainGate) state() acpwire.DrainState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stateLocked()
}

// thaw withdraws the drain named by id, reopening admission. A repeat of a
// withdrawal this process already made answers as that one did; a withdrawal
// naming an older or unknown drain leaves the gate as it is.
func (g *drainGate) thaw(id string) acpwire.DrainThawResult {
	g.mu.Lock()
	defer g.mu.Unlock()
	thawed := false
	switch {
	case id == "":
		// An empty ID names no drain: there is nothing to withdraw.
	case g.id == id:
		g.id = ""
		g.thawed = id
		g.epoch++
		thawed = true
	case g.id == "" && g.thawed == id:
		// Already withdrawn: the retry is idempotent, and the answer is the
		// same one it gave the first time.
		thawed = true
	}
	return acpwire.DrainThawResult{State: g.stateLocked(), Thawed: thawed}
}

// stateLocked builds the report under g.mu.
func (g *drainGate) stateLocked() acpwire.DrainState {
	state := acpwire.DrainState{
		DrainID: g.id,
		BootID:  g.boot,
		Epoch:   g.epoch,
		Gate:    acpwire.DrainGateOpen,
	}
	if g.id != "" {
		state.Gate = acpwire.DrainGateDraining
	}
	seqs := make([]uint64, 0, len(g.members))
	for seq := range g.members {
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	for _, seq := range seqs {
		member := g.members[seq]
		state.Members = append(state.Members, member)
		state.Blockers = append(state.Blockers, drainBlocker(member))
	}
	if g.id != "" && len(state.Members) == 0 {
		// The final-empty acknowledgement: independent admission is closed and
		// everything admitted before the fence has finished.
		state.Gate = acpwire.DrainGateDrained
		state.Empty = true
	}
	return state
}

// drainBlocker is one admitted operation as the line an operator reads.
func drainBlocker(member acpwire.DrainMember) string {
	if member.SessionID == "" {
		return member.Kind
	}
	return member.Kind + " in " + member.SessionID
}

// registerDrainControl serves the three owner-control methods on this process's
// supervising connection. A viewer connection registers refusals for them
// instead (registerHandlers), and a container viewer's allowlist never carries
// them, so no attached viewer can drive the process's drain.
func (h *agentHost) registerDrainControl(srv *Server) {
	srv.Handle(acpwire.MethodDrainInstall, h.drainInstall)
	srv.Handle(acpwire.MethodDrainState, h.drainState)
	srv.Handle(acpwire.MethodDrainThaw, h.drainThaw)
}

// drainInstall serves daemon/drain_install.
func (h *agentHost) drainInstall(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.DrainInstallParams
	if err := decodeParams(params, &p, acpwire.MethodDrainInstall); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.DrainID == "" {
		return nil, invalidParamsError("drainId is required")
	}
	return h.drain.install(p.DrainID), nil
}

// drainState serves daemon/drain_state.
func (h *agentHost) drainState(context.Context, json.RawMessage) (any, error) {
	return h.drain.state(), nil
}

// drainThaw serves daemon/drain_thaw.
func (h *agentHost) drainThaw(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.DrainThawParams
	if err := decodeParams(params, &p, acpwire.MethodDrainThaw); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.DrainID == "" {
		return nil, invalidParamsError("drainId is required")
	}
	return h.drain.thaw(p.DrainID), nil
}

// registerDrainCapability advertises the drain control protocol in initialize's
// result, so a control client discovers during the handshake that this process
// can be drained. It wraps the handler registerInitialize installed: the
// handshake's own answer is unchanged apart from the capability.
func (h *agentHost) registerDrainCapability(srv *Server) {
	inner, ok := srv.handlers["initialize"]
	if !ok || inner == nil {
		return
	}
	srv.Handle("initialize", func(ctx context.Context, params json.RawMessage) (any, error) {
		res, err := inner(ctx, params)
		if err != nil {
			return nil, err
		}
		answer, ok := res.(map[string]any)
		if !ok {
			return res, nil
		}
		capabilities, ok := answer["agentCapabilities"].(map[string]any)
		if !ok {
			return res, nil
		}
		capabilities["drain"] = map[string]any{"version": acpwire.DrainProtocolVersion}
		return answer, nil
	})
}

// drainRootMethods are the process's independent operation roots: a submission
// to one of them starts work of its own, so each is decided at the gate before
// its first side effect, whichever handler serves it and whichever connection
// submitted it.
//
// Reads, session attach and reconnect, replies (a permission or gate answer) and
// explicit stops are deliberately absent: they act on work that already exists,
// and a drain must keep them available. A watch registration is a root — a watch
// armed after the fence would outlive it as work nothing admitted — while listing
// and stopping one are not.
var drainRootMethods = []string{
	acpwire.MethodSwarmStart,
	acpwire.MethodSDDStart,
	acpwire.MethodAgentRun,
	acpwire.MethodReview,
	acpwire.MethodSessionNew,
	methodWatchStart,
}

// registerDrainFence replaces the handlers registered for methods with ones
// that admit through the process's gate first. Admission is decided before the
// handler's first side effect, on every connection the host serves — a viewer,
// the supervising connection, or a client of the stdio path — so a submission
// after the fence is refused with the typed daemon_draining, and one admitted
// before it joins the drain's membership until it finishes.
//
// It fences the methods it is given, and every independent root the process
// serves (drainRootMethods), so wrapping the prompt alone still leaves no
// effectful entry point outside the gate.
func (h *agentHost) registerDrainFence(srv *Server, methods ...string) {
	fenced := make([]string, 0, len(methods)+len(drainRootMethods))
	fenced = append(fenced, methods...)
	fenced = append(fenced, drainRootMethods...)
	for _, method := range fenced {
		h.fenceDrainMethod(srv, method)
	}
}

// fenceDrainMethod fences one method's handler, if this host serves it.
//
// It is separate from registerDrainFence because a handler can be installed
// after the fence is first applied — session/command is registered with the
// browser handlers, late in a connection's setup — and re-running the whole
// fence would wrap the root methods a second time, admitting two reservations
// for one call. Callers fence a late-registered method exactly once, by name.
func (h *agentHost) fenceDrainMethod(srv *Server, method string) {
	inner, ok := srv.handlers[method]
	if !ok || inner == nil {
		return
	}
	srv.Handle(method, h.admitThroughDrain(method, inner))
}

// admitThroughDrain is one fenced handler: the gate's reservation is taken
// before inner runs and given back after it returns, and a closed gate refuses
// the call without running inner at all.
//
// The reservation travels on the context, so the work the operation registers —
// and every continuation it starts, through tools and delegated children — is
// admitted under the same owner-minted identity. A handler that registers a root
// operation adopts it; one that registers nothing leaves it to be released here.
//
// A prompt that claims a watch wake (its params carry watchResume) consumes that
// wake instead of admitting a new root: the run it starts continues the watch's
// own admission, so a pre-existing watch's fire is still delivered while the
// gate is closed (durable restart, plan 2 task 3). The claim is atomic, so
// exactly one handler runs one fire, and a client can claim only a wake the
// owner actually issued.
func (h *agentHost) admitThroughDrain(method string, inner Handler) Handler {
	kind := drainKind(method)
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		if wake := h.drain.consumePromptWake(params); wake != nil {
			out, err := inner(session.WithWorkReservation(ctx, wake), params)
			h.drain.settleWake(wake)
			return out, err
		}
		reservation, err := h.drain.admit(kind, drainSessionID(params))
		if err != nil {
			return nil, err
		}
		defer reservation.releaseIfUnadopted()
		return inner(session.WithWorkReservation(ctx, reservation), params)
	}
}

// consumePromptWake takes the pending wake a submission's params claim, if any.
// Only a resume prompt carries a claim, and a claim naming a watch this process
// never armed finds no wake: the submission is then ordinary work, refused on a
// closed gate.
func (g *drainGate) consumePromptWake(params json.RawMessage) *drainReservation {
	if g == nil || len(params) == 0 {
		return nil
	}
	var p struct {
		SessionID   string `json:"sessionId"`
		WatchResume *struct {
			Name string `json:"name"`
		} `json:"watchResume"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.WatchResume == nil {
		return nil
	}
	return g.consumeWake(p.SessionID, p.WatchResume.Name)
}

// drainKind names an admitted operation as the drain reports it.
func drainKind(method string) string {
	switch method {
	case acpwire.MethodPrompt:
		return "a turn"
	case acpwire.MethodSDDStart:
		return "a pipeline run"
	case acpwire.MethodSwarmStart:
		return "a swarm run"
	case acpwire.MethodAgentRun:
		return "an agent run"
	case acpwire.MethodReview:
		return "a review"
	case acpwire.MethodSessionNew:
		return "a session"
	case acpwire.MethodCommand:
		return "a command"
	case methodWatchStart:
		return "a watch"
	}
	return method
}

// drainSessionID is the session an admitted operation was submitted on, "" when
// it names none.
func drainSessionID(params json.RawMessage) string {
	if len(params) == 0 {
		return ""
	}
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return ""
	}
	return p.SessionID
}
