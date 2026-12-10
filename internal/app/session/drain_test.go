package session

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"marshal/internal/app/config"
)

// errTestParentReleased is what the test's gate answers a continuation whose
// parent has already crossed its safe boundary.
var errTestParentReleased = errors.New("test gate: the parent's admission is released")

// testGate is a process-scoped admission gate stand-in: it mints root
// reservations, mints a descendant's reservation from a live one, and reports
// which admissions are still held.
type testGate struct {
	mu    sync.Mutex
	next  int
	live  map[int]string
	roots int
}

func newTestGate() *testGate { return &testGate{live: make(map[int]string)} }

// admit mints a root admission, the way a process's own gate admits one
// independently submitted operation.
func (g *testGate) admit(kind string) *testReservation {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next++
	g.roots++
	g.live[g.next] = kind
	return &testReservation{gate: g, seq: g.next}
}

// held reports the kinds still admitted, in admission order.
func (g *testGate) held() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	seqs := make([]int, 0, len(g.live))
	for seq := range g.live {
		seqs = append(seqs, seq)
	}
	sort.Ints(seqs)
	out := make([]string, 0, len(seqs))
	for _, seq := range seqs {
		out = append(out, g.live[seq])
	}
	return out
}

// testReservation is one admission in the test's gate.
type testReservation struct {
	gate    *testGate
	seq     int
	adopted bool
	once    sync.Once
}

func (r *testReservation) Adopt() { r.adopted = true }

func (r *testReservation) Continue(kind string) (WorkReservation, error) {
	r.gate.mu.Lock()
	defer r.gate.mu.Unlock()
	if _, ok := r.gate.live[r.seq]; !ok {
		return nil, errTestParentReleased
	}
	r.gate.next++
	r.gate.live[r.gate.next] = kind
	return &testReservation{gate: r.gate, seq: r.gate.next}, nil
}

func (r *testReservation) Release() {
	r.once.Do(func() {
		r.gate.mu.Lock()
		defer r.gate.mu.Unlock()
		delete(r.gate.live, r.seq)
	})
}

func newDrainTestState(t *testing.T) *State {
	t.Helper()
	return New(config.Default(), t.TempDir(), time.Unix(100, 0), Persistence{SessionID: "sess_a"})
}

// TestDrainRootRegistrationAdoptsItsReservation pins the root constructor's half
// of the registration path (durable restart, plan 2 task 2): a root operation
// registers under the admission its submission won, adopts it — so the
// submitting call no longer releases it — and gives it back when the operation's
// work ends.
func TestDrainRootRegistrationAdoptsItsReservation(t *testing.T) {
	state := newDrainTestState(t)
	gate := newTestGate()
	res := gate.admit("a turn")

	if err := state.BeginRootWorkCancelable(res, nil); err != nil {
		t.Fatalf("BeginRootWorkCancelable: %v", err)
	}
	if !res.adopted {
		t.Fatal("the root registration did not adopt the admission it was given")
	}
	if held := gate.held(); len(held) != 1 || held[0] != "a turn" {
		t.Fatalf("gate held %v, want the turn admitted", held)
	}
	if len(state.WorkMembership().Items) != 1 {
		t.Fatalf("membership = %+v, want the turn's own item", state.WorkMembership().Items)
	}

	state.EndWork()
	if held := gate.held(); len(held) != 0 {
		t.Fatalf("gate held %v after the turn's work ended, want nothing", held)
	}
}

// TestDrainDescendantRegistersBeforeItsParentReleases pins the descendant
// constructor: a delegated child mints its own admission from the parent's
// while the parent still holds it, so the child outlives the parent's release —
// which is what keeps a drain waiting for work the parent left running.
func TestDrainDescendantRegistersBeforeItsParentReleases(t *testing.T) {
	state := newDrainTestState(t)
	gate := newTestGate()
	res := gate.admit("a turn")
	if err := state.BeginRootWorkCancelable(res, nil); err != nil {
		t.Fatalf("BeginRootWorkCancelable: %v", err)
	}

	child, err := state.EnterSubagentWork()
	if err != nil {
		t.Fatalf("EnterSubagentWork: %v", err)
	}
	if held := gate.held(); len(held) != 2 {
		t.Fatalf("gate held %v, want the turn and its child", held)
	}

	// The parent finishes first. Its own admission is released; the child's is
	// not, because it was minted before the release and belongs to the child.
	state.EndWork()
	if held := gate.held(); len(held) != 1 || held[0] != "a subagent" {
		t.Fatalf("gate held %v after the parent finished, want the child's admission alone", held)
	}

	state.ExitSubagentWork(child)
	if held := gate.held(); len(held) != 0 {
		t.Fatalf("gate held %v after the child exited, want nothing", held)
	}
}

// TestDrainManagedCommandContinuesItsTurn pins the command path: a command
// admitted for a turn continues that turn's admission, so a detached command
// keeps the process blocked until its exit is recorded even though the turn that
// launched it finished first.
func TestDrainManagedCommandContinuesItsTurn(t *testing.T) {
	state := newDrainTestState(t)
	gate := newTestGate()
	res := gate.admit("a turn")
	if err := state.BeginRootWorkCancelable(res, nil); err != nil {
		t.Fatalf("BeginRootWorkCancelable: %v", err)
	}
	token, _ := state.BeginTurnStop("")

	lease, err := state.AdmitWork(WorkAdmissionRequest{
		ExecutionID: "exec-1",
		DisplayID:   "job-1",
		Command:     "sleep 30",
		TurnID:      token.TurnID(),
		Reservation: res,
	})
	if err != nil {
		t.Fatalf("AdmitWork: %v", err)
	}
	if held := gate.held(); len(held) != 2 {
		t.Fatalf("gate held %v, want the turn and its command", held)
	}

	state.EndWork()
	if held := gate.held(); len(held) != 1 {
		t.Fatalf("gate held %v after the turn finished, want the detached command alone", held)
	}

	// The command's admission belongs to its settlement, not to the turn.
	lease.Release()
	if held := gate.held(); len(held) != 0 {
		t.Fatalf("gate held %v after the command settled, want nothing", held)
	}
}

// TestDrainContinuationAfterReleaseIsRefused pins the ownership rule: a
// continuation can start only while its parent still holds a live admission, so a
// command submitted against a released operation is refused rather than starting
// unaccounted work.
func TestDrainContinuationAfterReleaseIsRefused(t *testing.T) {
	state := newDrainTestState(t)
	gate := newTestGate()
	res := gate.admit("a turn")
	if err := state.BeginRootWorkCancelable(res, nil); err != nil {
		t.Fatalf("BeginRootWorkCancelable: %v", err)
	}
	state.EndWork()

	if _, err := state.AdmitWork(WorkAdmissionRequest{
		ExecutionID: "exec-late",
		DisplayID:   "job-late",
		Command:     "sleep 30",
		Reservation: res,
	}); !errors.Is(err, errTestParentReleased) {
		t.Fatalf("a command continuing a released operation = %v, want the gate's refusal", err)
	}
	if held := gate.held(); len(held) != 0 {
		t.Fatalf("gate held %v after a refused continuation, want nothing", held)
	}
}

// TestDrainOrdinaryAdmissionWithoutAGate pins that a conversation with no work
// owner — an embedded session without a daemon — registers and releases exactly
// as it did before, so nothing depends on a reservation being present.
func TestDrainOrdinaryAdmissionWithoutAGate(t *testing.T) {
	state := newDrainTestState(t)
	if err := state.BeginWork(); err != nil {
		t.Fatalf("BeginWork: %v", err)
	}
	if _, err := state.EnterSubagentWork(); err != nil {
		t.Fatalf("EnterSubagentWork: %v", err)
	}
	if _, err := state.AdmitWork(WorkAdmissionRequest{ExecutionID: "exec-1", Command: "true"}); err != nil {
		t.Fatalf("AdmitWork: %v", err)
	}
	state.ExitSubagent()
	state.EndWork()
}

// TestDrainRequestFieldsCannotMintMembership pins that a caller-supplied field is
// never membership identity: a registration that names a session or a parent
// without carrying an admission registers no process-scoped work, so a viewer
// cannot create work on a closed gate by filling in a request.
func TestDrainRequestFieldsCannotMintMembership(t *testing.T) {
	state := newDrainTestState(t)
	gate := newTestGate()
	res := gate.admit("a turn")
	if err := state.BeginRootWorkCancelable(res, nil); err != nil {
		t.Fatalf("BeginRootWorkCancelable: %v", err)
	}

	// A request names the conversation and the turn it claims to belong to. It
	// carries no admission, so it mints none — the only way to continue a
	// parent's admission is to hold it.
	token, _ := state.BeginTurnStop("")
	lease, err := state.AdmitWork(WorkAdmissionRequest{
		ExecutionID: "exec-forged",
		DisplayID:   "job-forged",
		Command:     "true",
		TurnID:      token.TurnID(),
	})
	if err != nil {
		t.Fatalf("AdmitWork with no reservation: %v", err)
	}
	lease.Release()
	if held := gate.held(); len(held) != 1 {
		t.Fatalf("gate held %v, want only the turn's own admission", held)
	}

	// The conversation's reservation travels on the context, so an operation
	// holding it mints a continuation; one that does not, cannot.
	ctx := WithWorkReservation(context.Background(), res)
	if got := WorkReservationFromContext(ctx); got == nil {
		t.Fatal("the reservation did not travel on the context")
	}
	if got := WorkReservationFromContext(context.Background()); got != nil {
		t.Fatal("a context with no reservation reported one")
	}
}
