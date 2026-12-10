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
	"time"

	"marshal/internal/acpwire"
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
}

// newDrainGate builds a process's gate. A process started during a drain enters
// it here, before anything is served.
func newDrainGate() *drainGate {
	g := &drainGate{
		boot:    newDrainBootID(),
		members: make(map[uint64]acpwire.DrainMember),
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
type drainReservation struct {
	gate *drainGate
	seq  uint64
	once sync.Once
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
	return &drainReservation{gate: g, seq: seq}, nil
}

// release gives the reservation back: the operation it stands for has finished.
// A nil reservation and a repeated release are no-ops.
func (r *drainReservation) release() {
	if r == nil || r.gate == nil {
		return
	}
	r.once.Do(func() {
		r.gate.mu.Lock()
		defer r.gate.mu.Unlock()
		if _, ok := r.gate.members[r.seq]; !ok {
			return
		}
		delete(r.gate.members, r.seq)
		r.gate.epoch++
	})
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

// registerDrainFence replaces the handlers registered for methods with ones
// that admit through the process's gate first. Admission is decided before the
// handler's first side effect, on every connection the host serves — a viewer,
// the supervising connection, or a client of the stdio path — so a submission
// after the fence is refused with the typed daemon_draining, and one admitted
// before it joins the drain's membership until it finishes.
func (h *agentHost) registerDrainFence(srv *Server, methods ...string) {
	for _, method := range methods {
		inner, ok := srv.handlers[method]
		if !ok || inner == nil {
			continue
		}
		srv.Handle(method, h.admitThroughDrain(method, inner))
	}
}

// admitThroughDrain is one fenced handler: the gate's reservation is taken
// before inner runs and given back after it returns, and a closed gate refuses
// the call without running inner at all.
func (h *agentHost) admitThroughDrain(method string, inner Handler) Handler {
	kind := drainKind(method)
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		reservation, err := h.drain.admit(kind, drainSessionID(params))
		if err != nil {
			return nil, err
		}
		defer reservation.release()
		return inner(ctx, params)
	}
}

// drainKind names an admitted operation as the drain reports it.
func drainKind(method string) string {
	if method == acpwire.MethodPrompt {
		return "a turn"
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
