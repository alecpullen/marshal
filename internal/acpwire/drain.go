package acpwire

import "encoding/json"

// The owner-control methods of a process's drain gate (durable restart, plan 2
// task 1). They are served on the supervising connection alone: a viewer
// connection, direct or container, is refused them.
const (
	// MethodDrainInstall asks the process to enter a drain: admission to
	// independent work closes, and the work already admitted there finishes.
	MethodDrainInstall = "daemon/drain_install"
	// MethodDrainState reads the gate: its drain ID, the process's boot ID, the
	// membership epoch, the gate's state, what still holds it and whether it is
	// finally empty.
	MethodDrainState = "daemon/drain_state"
	// MethodDrainThaw withdraws the drain the caller names, reopening
	// admission. It names the drain it withdraws, so an old ID cannot thaw a
	// newer gate.
	MethodDrainThaw = "daemon/drain_thaw"
)

// DrainProtocolVersion is the drain control protocol's version. It is
// advertised in initialize's agentCapabilities as "drain", so a control client
// discovers whether this process can be drained before it asks for one.
const DrainProtocolVersion = 1

// DrainCapability is agentCapabilities.drain in initialize's result.
type DrainCapability struct {
	Version int `json:"version"`
}

// DrainInstallParams is daemon/drain_install's params: the drain ID the process
// must enter. Repeating an install with the gate's current ID changes nothing.
type DrainInstallParams struct {
	DrainID string `json:"drainId"`
}

// DrainThawParams is daemon/drain_thaw's params: the drain the caller
// withdraws. A withdrawal naming another drain changes nothing.
type DrainThawParams struct {
	DrainID string `json:"drainId"`
}

// The gate's states, as DrainState.Gate reports them.
const (
	// DrainGateOpen means the process admits independent work as usual: no
	// drain is installed.
	DrainGateOpen = "open"
	// DrainGateDraining means the gate is closed and admitted work is still
	// finishing.
	DrainGateDraining = "draining"
	// DrainGateDrained means the gate is closed, everything admitted before it
	// has crossed a safe boundary, and it stays closed until withdrawal or
	// shutdown.
	DrainGateDrained = "drained"
)

// DrainMember is one independently submitted operation the process admitted,
// as the drain reports it.
type DrainMember struct {
	// Kind names the operation: "a turn" for a prompt, the method otherwise.
	Kind string `json:"kind"`
	// SessionID is the session the operation was submitted on, when it names
	// one.
	SessionID string `json:"sessionId,omitempty"`
}

// DrainState is what every drain method answers: the drain, the process it
// belongs to, its membership, what still holds it, and whether it is finally
// empty.
type DrainState struct {
	// DrainID is the drain installed on the process, "" while the gate is open.
	DrainID string `json:"drainId"`
	// BootID names this process generation: a supervisor invalidates an owner's
	// acknowledgement when it changes.
	BootID string `json:"bootId"`
	// Epoch advances with every transition and every membership change, so a
	// reader can tell one report from the next.
	Epoch uint64 `json:"epoch"`
	// Gate is DrainGateOpen, DrainGateDraining or DrainGateDrained.
	Gate string `json:"gate"`
	// Members are the operations admitted before the fence that have not
	// finished.
	Members []DrainMember `json:"members,omitempty"`
	// Blockers are the same operations as the lines an operator reads.
	Blockers []string `json:"blockers,omitempty"`
	// Empty is the final-empty acknowledgement: independent admission is
	// closed, everything admitted has crossed a safe boundary, and the gate
	// stays closed.
	Empty bool `json:"empty"`
}

// DrainThawResult is daemon/drain_thaw's reply: the state after the attempt and
// whether this call withdrew the drain it named. A withdrawal of an older drain,
// or of one this process never installed, changes nothing and reports Thawed
// false with the state it left.
type DrainThawResult struct {
	State  DrainState `json:"state"`
	Thawed bool       `json:"thawed"`
}

// CodeDraining is the refusal for an operation submitted to a process whose
// gate is closed: nothing has started, and the caller may submit again once the
// drain is withdrawn.
const CodeDraining ErrorCode = "daemon_draining"

// DrainRefusal is the data of a daemon_draining refusal: which drain refused
// the operation and whether a retry can succeed.
type DrainRefusal struct {
	DrainID   string `json:"drainId"`
	Retryable bool   `json:"retryable"`
}

// DrainRefusalError builds the typed refusal for drainID: the code plan 3's
// fleet, the Studio and the CLI branch on, carried as the data of the
// acpwire.Error.
func DrainRefusalError(drainID string) *Error {
	refusal := DrainRefusal{DrainID: drainID, Retryable: true}
	data, err := json.Marshal(refusal)
	if err != nil {
		data = nil
	}
	return &Error{
		Code:    CodeDraining,
		Message: "the process is draining: new work is refused until the drain is withdrawn",
		Data:    data,
	}
}
