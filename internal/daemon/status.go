package daemon

import "marshal/web/bridge/contract/checks"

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
