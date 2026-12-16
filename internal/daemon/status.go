package daemon

import (
	"errors"
	"os"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/contract/checks"
	"marshal/web/bridge/drainstate"
)

// StatusSchema is the version of the daemon status document. A consumer
// refuses a version it does not know.
const StatusSchema = 1

// CheckSchema is the version of the setup-check document `marshal daemon
// check --json` writes. It is separate from StatusSchema because the two
// documents change for different reasons.
const CheckSchema = 1

// Status is the `marshal daemon status --json` document. Linger is always
// present, with Supported false on macOS, so a consumer has one code path.
type Status struct {
	SchemaVersion int          `json:"schemaVersion"`
	Answering     bool         `json:"answering"`
	Service       ServiceState `json:"service"`
	Linger        LingerState  `json:"linger"`
	// Instance names the daemon this document is about; it is omitted for
	// the default daemon, so a document from a daemon installed before
	// named instances is byte-for-byte what it was.
	Instance string `json:"instance,omitempty"`
	Daemon   *Info  `json:"daemon,omitempty"`
	// Checks is the server setup report, present when the caller asked for it
	// (`status --checks`) and omitted otherwise. An older consumer reads the
	// document it always read.
	Checks checks.Checks `json:"checks,omitempty"`
	// Drain is the instance's durable restart intent: the daemon's own answer
	// when the socket answers, and the private record's projection when it does
	// not (DrainFromGeneration). It is absent on a daemon that serves no durable
	// restart and on one that never staged a pair, so an older consumer reads
	// the document it always read.
	Drain *contract.DrainStatus `json:"drain,omitempty"`
	// PendingArgs are the service flags the next restart changes: the installed
	// unit's values against the running daemon's (fast-restart R9). It is
	// absent when the unit matches the process, when the unit cannot be read,
	// and on a daemon older than DaemonInfo.ServiceArgs, so an operator sees a
	// line only where there is something for the next restart to apply.
	PendingArgs []PendingArg `json:"pendingArgs,omitempty"`
}

// PendingArg is one service flag the installed unit sets differently from the
// running daemon: the flag, what the process is running with, and what the unit
// asks for. An empty side means the flag is absent there, or — for a bare flag
// like --tunnels — that it carries no value; Dropped is what tells the two
// apart when both sides are empty.
type PendingArg struct {
	Flag      string `json:"flag"`
	Running   string `json:"running"`
	Installed string `json:"installed"`
	// Dropped is set when the unit no longer names the flag at all, so the next
	// restart runs without it. A bare flag the unit adds instead has no value on
	// either side, and only this says which of the two happened.
	Dropped bool `json:"dropped,omitempty"`
}

// DrainFromGeneration projects the instance's private generation state into the
// drain status a consumer reads, for the socket that does not answer.
//
// It is the offline failure state: the phase the record holds, the pair it was
// for, the pair that ran before it, the failure an operator has to act on and
// the recovery command that follows it. It is evidence and nothing else: the
// caller reads it to decide, and starting a live owner stays the service
// manager's call.
func DrainFromGeneration(state GenerationState) *contract.DrainStatus {
	if !state.RecordPresent && state.Selected.ID == "" && state.Active.ID == "" {
		return nil
	}
	st := &contract.DrainStatus{InstanceID: state.Record.InstanceID, Revision: state.Record.Revision}
	if state.RecordPresent {
		st.OperationID = state.Record.RequestID
		st.Phase = contract.DrainPhase(state.RecordPhase)
		st.Target = drainPairOf(state.Record.Target)
		st.Reason = state.Record.Error
		st.Yield = state.Record.Yield
		if !state.Record.UpdatedAt.IsZero() {
			st.ObservedAt = state.Record.UpdatedAt.UnixMilli()
		}
		if !state.Record.RequestedAt.IsZero() {
			st.RequestedAt = state.Record.RequestedAt.UnixMilli()
		}
		if !state.Record.ActivatedAt.IsZero() {
			st.ActivatedAt = state.Record.ActivatedAt.UnixMilli()
		}
		switch {
		case st.Phase == contract.DrainPhaseActivating && state.Record.LaunchAttempt:
			st.Action = "marshal daemon recover --drain " + state.Record.RequestID + " --target PAIR_ID"
		case st.Phase == contract.DrainPhaseFailed:
			st.Action = "marshal daemon recover --drain " + state.Record.RequestID + " --target PAIR_ID"
		}
	}
	st.Running = drainPairOf(state.Active)
	st.Staged = drainPairOf(state.Selected.Pair)
	return st
}

// drainPairOf is one pair as the contract reports it, or nil when the state
// holds no such pair.
func drainPairOf(p drainstate.Pair) *contract.DrainPair {
	if p.ID == "" {
		return nil
	}
	return &contract.DrainPair{ID: p.ID, Version: p.Version}
}

// CheckReport is the `marshal daemon check --json` document: the server setup
// checks, and how the report as a whole stands.
//
// It is a document of its own rather than a Status field because it is the
// answer to a different question: `status` says whether the daemon runs, and
// `check` says whether a browser on another device can use it.
type CheckReport struct {
	SchemaVersion int    `json:"schemaVersion"`
	Instance      string `json:"instance,omitempty"`
	// Checks is one entry per check, in runbook order.
	Checks checks.Checks `json:"checks"`
	// Overall is the report's own state: fail if any check failed, else warn,
	// else unknown, else unverified, else ok.
	Overall checks.CheckStatus `json:"overall"`
}

// GenerationState is what the instance's private state says while the socket is
// down: the stable launcher, the staged and running pairs, and the drain record
// that decided between them.
//
// It is evidence, never permission. Reading it is how an operator finds out why
// a daemon will not start and which verified pair it could serve; starting a
// live owner stays the service manager's call.
type GenerationState struct {
	// Launcher is the installed stable entry point, and LauncherErr why it is
	// not usable.
	Launcher    string
	LauncherErr string
	// Catalog is false when no pair has been staged yet, which is absence and
	// not damage; CatalogErr says when the catalog cannot be read.
	Catalog    bool
	CatalogErr string
	Selected   drainstate.Target
	Previous   drainstate.Target
	Active     drainstate.Pair
	// RecordPresent is false when the instance has no drain record at all;
	// RecordErr says when it exists but needs recovery.
	RecordPresent bool
	Record        drainstate.Record
	RecordPhase   string
	RecordErr     string
}

// ReadGenerationState reads the private generation state offline. Every error
// is recorded in the result rather than returned: a status that cannot read one
// file must still report the others.
func ReadGenerationState(paths Paths) GenerationState {
	state := GenerationState{}
	if launcher, err := FindLauncher(paths.Dir); err == nil {
		state.Launcher = launcher
	} else {
		state.LauncherErr = err.Error()
	}
	catalog, err := drainstate.LoadCatalog(paths.StateDir)
	switch {
	case err == nil:
		state.Catalog = true
		state.Selected, state.Previous, state.Active = catalog.Selected, catalog.Previous, catalog.Active
	case errors.Is(err, drainstate.ErrNoCatalog):
		// Nothing staged yet: absence, not damage.
	default:
		state.CatalogErr = err.Error()
	}
	id, err := readInstanceID(paths.StateDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			state.RecordErr = err.Error()
		}
		return state
	}
	rec, err := drainstate.New(paths.StateDir, id).Load()
	switch {
	case errors.Is(err, drainstate.ErrNoRecord):
	case err != nil:
		state.RecordErr = err.Error()
	default:
		state.RecordPresent, state.Record, state.RecordPhase = true, rec, rec.Phase
	}
	return state
}
